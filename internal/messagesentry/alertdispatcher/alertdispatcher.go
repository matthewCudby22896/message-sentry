// Package alertdispatcher watches the alerts table and dispatches alerts to the user.
package alertdispatcher

import (
	"context"
	"errors"
	"fmt"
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
	ListThreadParticipants(ctx context.Context, threadID string) ([]string, error)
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

func (d *AlertDispatcher) Start(ctx context.Context) error {
	ticker := time.NewTicker(d.cfg.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := d.dispatchAlerts(ctx); err != nil {
				if ctx.Err() != nil && errors.Is(err, context.Canceled) {
					return nil
				}
				return err
			}
		}
	}
}

func (d *AlertDispatcher) dispatchAlerts(ctx context.Context) error {
	alerts, err := d.db.ListAlerts(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, alert := range alerts {
		if alert.NextAlertTime.Before(now) {
			if err := d.dispatchAlert(ctx, alert); err != nil {
				return err
			}
		}
	}

	return nil
}

func (d *AlertDispatcher) dispatchAlert(ctx context.Context, alert types.Alert) error {
	names, err := d.db.ListThreadParticipants(ctx, alert.ThreadID)
	if err != nil {
		return err
	}

	text := d.alertText(alert, names)

	url := d.chatURL(alert.App, alert.ThreadID)

	if err = d.notifer.Notify(ctx, text, url, "Open Chat"); err != nil {
		log.Error().Msgf("sending reminder for thread %s: %s", alert.ThreadID, err)
		return nil
	}

	now := time.Now()
	alert.NotifiedCount++
	alert.LastAlertTime = now
	alert.NextAlertTime = now.Add(d.cfg.alertInterval)

	return d.db.UpdateAlert(ctx, alert)
}

func (d *AlertDispatcher) alertText(alert types.Alert, names []string) string {
	oldest := alert.MissedMessageTime
	return fmt.Sprintf("No reply to %s on %s\nOldest missed message: %s (%s ago)\nReminder %d", strings.Join(names, ", "), alert.App, oldest.Local().Format("02 Jan 15:04"), time.Since(oldest).Round(time.Minute), alert.NotifiedCount+1)
}

func (d *AlertDispatcher) chatURL(app types.App, threadID string) string {
	switch app {
	case types.Instagram:
		return fmt.Sprintf("https://www.instagram.com/direct/t/%s/", threadID)
	case types.WhatsApp:
		number, found := strings.CutSuffix(threadID, "@s.whatsapp.net")
		if !found {
			return "whatsapp://" // no number available, so this only opens the app.
		}
		return "https://wa.me/" + number
	default:
		return ""
	}
}
