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
	GetMostRecentUserThreadMessageTime(ctx context.Context, threadID, userID string) (time.Time, error)
	GetMostRecentUserThreadReactedToMessageTime(ctx context.Context, threadID string) (time.Time, error)
	GetFirstMessageTimeNotFromUserAfterT(ctx context.Context, threadID, userID string, t time.Time) (time.Time, error)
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
			if err := w.RefreshAlerts(ctx); err != nil {
				if ctx.Err() != nil && errors.Is(err, context.Canceled) {
					return nil
				}
				return err
			}
		}
	}
}

// RefreshAlerts adds an alert for each chat that's waited too long for a reply, and deletes the alerts of
// all other chats.
func (w *ThreadWatcher) RefreshAlerts(ctx context.Context) error {
	threads, err := w.db.ListThreads(ctx)
	if err != nil {
		return fmt.Errorf("listing threads: %w", err)
	}

	for _, thread := range threads {
		responseTime, err := w.getLastResponseTime(ctx, thread.ID)
		if err != nil {
			return err
		}

		missedTime, found, err := w.getOldestNonUserMessageTimeAfterT(ctx, thread.ID, responseTime)
		if err != nil {
			return err
		}

		if found && time.Since(missedTime) > w.cfg.threshold {
			if err := w.insertAlert(ctx, thread.ID, missedTime); err != nil {
				return err
			}
		} else {
			if err := w.db.DeleteAlert(ctx, thread.ID); err != nil {
				return err
			}
		}
	}

	return nil
}

func (w *ThreadWatcher) getOldestNonUserMessageTimeAfterT(ctx context.Context, threadID string, t time.Time) (time.Time, bool, error) {
	sentAt, err := w.db.GetFirstMessageTimeNotFromUserAfterT(ctx, threadID, types.OwnID, t)
	if err != nil {
		if errors.Is(err, types.ErrNotFound) {
			return time.Time{}, false, nil
		}
		return time.Time{}, false, err
	}

	return sentAt, true, nil
}

func (w *ThreadWatcher) getLastResponseTime(ctx context.Context, threadID string) (time.Time, error) {
	lastResponse, err := w.db.GetMostRecentUserThreadMessageTime(ctx, threadID, types.OwnID)
	if err != nil && !errors.Is(err, types.ErrNotFound) {
		return time.Time{}, err
	}

	lastReactedTo, err := w.db.GetMostRecentUserThreadReactedToMessageTime(ctx, threadID)
	if err != nil && !errors.Is(err, types.ErrNotFound) {
		return time.Time{}, err
	}
	return time.Unix(max(lastResponse.Unix(), lastReactedTo.Unix()), 0), nil
}

func (w *ThreadWatcher) insertAlert(ctx context.Context, threadID string, missedTime time.Time) error {
	alert := types.Alert{
		ThreadID:          threadID,
		MissedMessageTime: missedTime,
		NextAlertTime:     time.Now(),
	}
	return w.db.InsertAlert(ctx, alert)
}
