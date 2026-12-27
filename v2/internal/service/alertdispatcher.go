package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/matthewCudby22896/message-sentry/v2/internal/types"
)

const renotifyInterval = time.Hour

// dispatchAlerts sends a reminder for each alert that hasn't had one recently.
func (s *Service) dispatchAlerts(ctx context.Context, ownID string) error {
	alerts, err := s.db.ListAlerts(ctx)
	if err != nil {
		return fmt.Errorf("listing alerts: %w", err)
	}

	for _, alert := range alerts {
		// If there's been no reminder, this is the zero time, which is always long enough ago.
		if time.Since(alert.NotifiedAtTimestamp) < renotifyInterval {
			continue
		}

		participants, err := s.db.ListThreadParticipants(ctx, alert.ThreadID)
		if err != nil {
			return err
		}
		var names []string
		for _, participant := range participants {
			if participant.ID != ownID {
				names = append(names, participant.Name)
			}
		}

		alert.NotifiedCount++
		log.Debug().Msgf("sending reminder %d for thread %s", alert.NotifiedCount, alert.ThreadID)
		chatURL := fmt.Sprintf("https://www.instagram.com/direct/t/%s/", alert.ThreadID)
		if err := s.notifier.Notify(ctx, alertText(alert, names), chatURL, "Open chat"); err != nil {
			// Not recorded as sent, so it's tried again on the next check.
			log.Error().Msgf("sending alert for thread %s: %s", alert.ThreadID, err)
			continue
		}

		alert.NotifiedAtTimestamp = time.Now()
		if err := s.db.UpdateAlert(ctx, alert); err != nil {
			return err
		}
	}
	return nil
}

// alertText returns the text of the reminder for an alert, where names are the people waiting for a reply.
func alertText(alert types.Alert, names []string) string {
	oldest := alert.OldestMissedMessageTimestamp
	return fmt.Sprintf("No reply to %s\nOldest missed message: %s (%s ago)\nReminder %d",
		strings.Join(names, ", "), oldest.Local().Format("02 Jan 15:04"), time.Since(oldest).Round(time.Minute), alert.NotifiedCount)
}
