package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/matthewCudby22896/message-sentry/v2/internal/types"
)

const (
	pollInterval = 5 * time.Second
	maxReplyTime = 1 * time.Minute
)

func (s *Service) pollUnanswered(ctx context.Context, ownID string) error {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := s.updateAndDispatchAlerts(ctx, ownID); err != nil {
				if ctx.Err() != nil && errors.Is(err, context.Canceled) {
					return nil
				}
				return err
			}
		}
	}
}

// updateAndDispatchAlerts updates the alerts, then sends any reminders that are due.
func (s *Service) updateAndDispatchAlerts(ctx context.Context, ownID string) error {
	if err := s.flagUnanswered(ctx, ownID); err != nil {
		return fmt.Errorf("flagging unanswered messages: %w", err)
	}
	if err := s.dispatchAlerts(ctx, ownID); err != nil {
		return fmt.Errorf("dispatching alerts: %w", err)
	}
	return nil
}

func (s *Service) flagUnanswered(ctx context.Context, ownID string) error {
	threads, err := s.db.ListThreads(ctx)
	if err != nil {
		return fmt.Errorf("listing threads: %w", err)
	}

	for _, thread := range threads {
		lastReply, found, err := s.db.GetLastMessageFrom(ctx, thread.ID, ownID)
		if err != nil {
			return err
		}

		sentAt := time.Unix(0, 0)
		if found {
			sentAt = lastReply.SentAt
			if err := s.db.DeleteAnsweredAlert(ctx, thread.ID, sentAt); err != nil {
				return err
			}
		}

		firstMessageAfterFinalReply, found, err := s.db.GetFirstMessageNotFromXAfterY(ctx, thread.ID, ownID, sentAt)
		if err != nil {
			return err
		}
		if !found || time.Since(firstMessageAfterFinalReply.SentAt) <= maxReplyTime {
			// Either user is most recent reply, or a reply is not yet overdue.
			continue
		}

		if err := s.db.InsertAlert(ctx, types.Alert{
			ThreadID:                     thread.ID,
			OldestMissedMessageTimestamp: firstMessageAfterFinalReply.SentAt,
		}); err != nil {
			return err
		}
	}

	return nil
}
