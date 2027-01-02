// Package alertdispatcher watches the alerts table and dispatches alerts to the user.
package alertdispatcher

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"
	"github.com/rs/zerolog/log"
)

const (
	defaultPollInterval  = 5 * time.Second
	defaultAlertInterval = 1 * time.Hour
)

type Cfg struct {
	pollInterval  time.Duration
	alertInterval time.Duration
}

func defaultCfg() *Cfg {
	return &Cfg{
		pollInterval:  defaultPollInterval,
		alertInterval: defaultAlertInterval,
	}
}

type DB interface {
	GetThread(ctx context.Context, id string) (types.Thread, error)
	ListThreadParticipants(ctx context.Context, threadID, userID string) ([]string, error)
	ListAlerts(ctx context.Context) ([]types.Alert, error)
	UpdateAlert(ctx context.Context, alert types.Alert) error
}

type Notifier interface {
	Notify(ctx context.Context, text, url, urlTitle string) error
}

type AlertDispatcher struct {
	cfg     Cfg
	db      DB
	notifer Notifier
}

func NewAlertDispatcher(db DB, notifier Notifier, opts ...func(*Cfg)) *AlertDispatcher {
	cfg := defaultCfg()
	for _, opt := range opts {
		opt(cfg)
	}
	return &AlertDispatcher{
		cfg:     *cfg,
		db:      db,
		notifer: notifier,
	}
}

// Start sends reminders for chats in the active apps until ctx is cancelled. It skips other apps, as we
// wouldn't know if the user has replied.
func (d *AlertDispatcher) Start(ctx context.Context, activeApps []types.App) error {
	ticker := time.NewTicker(d.cfg.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := d.dispatchAlerts(ctx, activeApps); err != nil {
				if ctx.Err() != nil && errors.Is(err, context.Canceled) {
					return nil
				}
				return err
			}
		}
	}
}

func (d *AlertDispatcher) dispatchAlerts(ctx context.Context, activeApps []types.App) error {
	alerts, err := d.db.ListAlerts(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, alert := range alerts {
		if alert.NextAlertTime.Before(now) {
			if err := d.dispatchAlert(ctx, alert, activeApps); err != nil {
				return err
			}
		}
	}

	return nil
}

func (d *AlertDispatcher) dispatchAlert(ctx context.Context, alert types.Alert, activeApps []types.App) error {
	thread, err := d.db.GetThread(ctx, alert.ThreadID)
	if err != nil {
		return err
	}

	if !slices.Contains(activeApps, thread.App) {
		return nil
	}

	names, err := d.db.ListThreadParticipants(ctx, thread.ID, types.OwnID)
	if err != nil {
		return err
	}

	text := d.alertText(alert, thread, names)

	url := d.chatURL(thread)

	if err = d.notifer.Notify(ctx, text, url, "Open Chat"); err != nil {
		log.Error().Msgf("sending reminder for %s thread %s: %s", thread.App, thread.AppThreadID, err)
		return nil
	}

	now := time.Now()
	alert.NotifiedCount++
	alert.LastAlertTime = now
	alert.NextAlertTime = now.Add(d.cfg.alertInterval)

	return d.db.UpdateAlert(ctx, alert)
}

func (d *AlertDispatcher) alertText(alert types.Alert, thread types.Thread, names []string) string {
	oldest := alert.MissedMessageTime
	return fmt.Sprintf("No reply to %s on %s\nOldest missed message: %s (%s ago)\nReminder %d", strings.Join(names, ", "), thread.App, oldest.Local().Format("02 Jan 15:04"), time.Since(oldest).Round(time.Minute), alert.NotifiedCount+1)
}

func (d *AlertDispatcher) chatURL(thread types.Thread) string {
	switch thread.App {
	case types.Instagram:
		return fmt.Sprintf("https://www.instagram.com/direct/t/%s/", thread.AppThreadID)
	case types.WhatsApp:
		number, found := strings.CutSuffix(thread.AppThreadID, "@s.whatsapp.net")
		if !found {
			return "whatsapp://" // no number available, so this only opens the app.
		}
		return "https://wa.me/" + number
	default:
		return ""
	}
}
