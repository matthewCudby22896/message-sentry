package messagesentry

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"
)

const (
	pollInterval     = 5 * time.Second // how often to check for overdue chats
	maxReplyTime     = 1 * time.Minute // how long before a chat is overdue
	renotifyInterval = time.Hour       // how long between reminders for the same chat
)

func (s *Service) pollUnanswered(ctx context.Context) error {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := s.updateAndDispatchAlerts(ctx); err != nil {
				if ctx.Err() != nil && errors.Is(err, context.Canceled) {
					return nil
				}
				return err
			}
		}
	}
}

// updateAndDispatchAlerts updates the alerts, then sends any reminders that are due.
func (s *Service) updateAndDispatchAlerts(ctx context.Context) error {
	if err := s.flagUnanswered(ctx); err != nil {
		return fmt.Errorf("flagging unanswered messages: %w", err)
	}
	if err := s.dispatchAlerts(ctx); err != nil {
		return fmt.Errorf("dispatching alerts: %w", err)
	}
	return nil
}

func (s *Service) flagUnanswered(ctx context.Context) error {
	threads, err := s.db.ListThreads(ctx)
	if err != nil {
		return fmt.Errorf("listing threads: %w", err)
	}

	for _, thread := range threads {
		lastResponse, err := s.db.GetLastUserResponseTime(ctx, thread)
		if err != nil {
			return err
		}
		if err := s.db.DeleteAnsweredAlert(ctx, thread, lastResponse); err != nil {
			return err
		}

		firstMessageAfterFinalReply, found, err := s.db.GetFirstMessageNotFromXAfterY(ctx, thread, types.OwnID, lastResponse)
		if err != nil {
			return err
		}
		if !found || time.Since(firstMessageAfterFinalReply.SentAt) <= maxReplyTime {
			// Either the user was the last to reply, or a reply is not yet overdue.
			continue
		}

		if err := s.db.InsertAlert(ctx, types.Alert{
			App:                          thread.App,
			ThreadID:                     thread.ID,
			OldestMissedMessageTimestamp: firstMessageAfterFinalReply.SentAt,
		}); err != nil {
			return err
		}
	}

	return nil
}

// dispatchAlerts sends a reminder for each alert that hasn't had one recently.
func (s *Service) dispatchAlerts(ctx context.Context) error {
	alerts, err := s.db.ListAlerts(ctx)
	if err != nil {
		return fmt.Errorf("listing alerts: %w", err)
	}

	for _, alert := range alerts {
		if _, enabled := s.clients[alert.App]; !enabled {
			continue // we wouldn't know if it's been answered.
		}
		// If there's been no reminder, this is the zero time, which is always long enough ago.
		if time.Since(alert.NotifiedAtTimestamp) < renotifyInterval {
			continue
		}

		thread := types.Thread{App: alert.App, ID: alert.ThreadID}
		participants, err := s.db.ListThreadParticipants(ctx, thread)
		if err != nil {
			return err
		}
		var names []string
		for _, participant := range participants {
			if participant.ID != types.OwnID {
				names = append(names, participant.Name)
			}
		}

		alert.NotifiedCount++
		log.Debug().Msgf("sending reminder %d for thread %s", alert.NotifiedCount, alert.ThreadID)
		if err := s.notifier.Notify(ctx, alertText(alert, names), chatURL(thread), "Open chat"); err != nil {
			// Not recorded as sent, so it's tried again on the next check.
			log.Error().Msgf("sending reminder for thread %s: %s", alert.ThreadID, err)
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
	return fmt.Sprintf("No reply to %s on %s\nOldest missed message: %s (%s ago)\nReminder %d",
		strings.Join(names, ", "), alert.App, oldest.Local().Format("02 Jan 15:04"), time.Since(oldest).Round(time.Minute), alert.NotifiedCount)
}

// chatURL returns a link that opens a chat in its app.
func chatURL(thread types.Thread) string {
	if thread.App == types.Instagram {
		return fmt.Sprintf("https://www.instagram.com/direct/t/%s/", thread.ID)
	}
	number, found := strings.CutSuffix(thread.ID, "@s.whatsapp.net")
	if !found {
		return "whatsapp://" // their number is hidden, so this only opens the app.
	}
	return "https://wa.me/" + number
}
