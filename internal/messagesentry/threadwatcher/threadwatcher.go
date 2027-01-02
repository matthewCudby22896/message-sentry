// Package threadwatcher handles the creation and deletion of alerts.
package threadwatcher

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"
)

const (
	defaultThreshold    = 2 * time.Hour
	defaultPollInterval = 5 * time.Second
)

type DB interface {
	ListThreads(ctx context.Context) ([]types.Thread, error)
	GetMostRecentUserThreadMessage(ctx context.Context, threadID, userID string) (types.Message, error)
	GetMostRecentUserThreadReactedToMessage(ctx context.Context, threadID, userID string) (types.Message, error)
	GetFirstMessageNotFromUserAfterT(ctx context.Context, threadID, userID string, t time.Time) (types.Message, error)
	InsertAlert(ctx context.Context, alert types.Alert) error
	DeleteAlert(ctx context.Context, threadID string) error
}

type Cfg struct {
	pollInterval time.Duration
	threshold    time.Duration
}

func defaultCfg() *Cfg {
	return &Cfg{
		pollInterval: defaultPollInterval,
		threshold:    defaultThreshold,
	}
}

type ThreadWatcher struct {
	cfg Cfg
	db  DB
}

func NewThreadWatcher(db DB, opts ...func(*Cfg)) *ThreadWatcher {
	cfg := defaultCfg()
	for _, opt := range opts {
		opt(cfg)
	}
	return &ThreadWatcher{
		db:  db,
		cfg: *cfg,
	}
}

func (w *ThreadWatcher) Start(ctx context.Context) error {
	ticker := time.NewTicker(w.cfg.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := w.flagUnanswered(ctx); err != nil {
				if ctx.Err() != nil && errors.Is(err, context.Canceled) {
					return nil
				}
				return err
			}
		}
	}
}

func (w *ThreadWatcher) flagUnanswered(ctx context.Context) error {
	threads, err := w.db.ListThreads(ctx)
	if err != nil {
		return fmt.Errorf("listing threads: %w", err)
	}

	for _, thread := range threads {
		responseTime, err := w.getLastResponseTime(ctx, thread.ID)
		if err != nil {
			return err
		}

		msg, found, err := w.getOldestNonUserMessageAfterT(ctx, thread.ID, responseTime)
		if err != nil {
			return err
		}

		if found && time.Since(msg.SentAt) > w.cfg.threshold {
			if err := w.insertAlert(ctx, thread, msg); err != nil {
				return err
			}
		} else {
			// NOTE: Expected to be no-op if the alert doesn't exist.
			if err := w.db.DeleteAlert(ctx, thread.ID); err != nil {
				return err
			}
		}
	}

	return nil
}

func (w *ThreadWatcher) getOldestNonUserMessageAfterT(ctx context.Context, threadID string, t time.Time) (types.Message, bool, error) {
	msg, err := w.db.GetFirstMessageNotFromUserAfterT(ctx, threadID, types.OwnID, t)
	if err != nil {
		if errors.Is(err, types.ErrNotFound) {
			return types.Message{}, false, nil
		}
		return types.Message{}, false, err
	}

	return msg, true, nil
}

func (w *ThreadWatcher) getLastResponseTime(ctx context.Context, threadID string) (time.Time, error) {
	lastResponse, err := w.db.GetMostRecentUserThreadMessage(ctx, threadID, types.OwnID)
	if err != nil && !errors.Is(err, types.ErrNotFound) {
		return time.Time{}, err
	}

	lastReactedTo, err := w.db.GetMostRecentUserThreadReactedToMessage(ctx, threadID, types.OwnID)
	if err != nil && !errors.Is(err, types.ErrNotFound) {
		return time.Time{}, err
	}
	return time.Unix(max(lastResponse.SentAt.Unix(), lastReactedTo.SentAt.Unix()), 0), nil
}

func (w *ThreadWatcher) insertAlert(ctx context.Context, thread types.Thread, msg types.Message) error {
	alert := types.Alert{
		App:               thread.App,
		ThreadID:          thread.ID,
		MissedMessageTime: msg.SentAt,
	}
	return w.db.InsertAlert(ctx, alert)
}
