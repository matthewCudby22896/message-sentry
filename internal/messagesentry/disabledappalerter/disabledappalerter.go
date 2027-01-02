// Package disabledappalerter tells the user that an app is disabled.
package disabledappalerter

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"
)

const interval = 1 * time.Hour

type Notifier interface {
	Notify(ctx context.Context, text, url, urlTitle string) error
}

type DisabledAppAlerter struct {
	app      types.App
	notifier Notifier
}

func NewDisabledAppAlerter(app types.App, notifier Notifier) *DisabledAppAlerter {
	return &DisabledAppAlerter{app: app, notifier: notifier}
}

// Start sends a notification straight away, then every hour until ctx is cancelled.
func (a *DisabledAppAlerter) Start(ctx context.Context) error {
	text := fmt.Sprintf("%s is disabled after too many failed logins\nYou won't get reminders for it until it's turned back on. See the log for how.", a.app)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		if err := a.notifier.Notify(ctx, text, "", ""); err != nil {
			log.Error().Msgf("sending disabled alert for %s: %s", a.app, err)
		}

		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
