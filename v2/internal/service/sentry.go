package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	pollInterval = time.Minute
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
			if err := s.flagUnanswered(ctx, ownID); err != nil {
				if ctx.Err() != nil && errors.Is(err, context.Canceled) {
					return nil
				}
				return fmt.Errorf("flagging unanswered messages: %w", err)
			}
		}
	}
}

func (s *Service) flagUnanswered(ctx context.Context, ownID string) error {
	threads, err := s.db.ListThreads(ctx)
	if err != nil {
		return fmt.Errorf("listing threads: %w", err)
	}

	for _, thread := range threads {
		// Get the last message sent by the user.
		lastReply, found, err := s.db.GetLastMessageFrom(ctx, thread.ID, ownID)
		if err != nil {
			return err
		}

		sentAt := time.Unix(0, 0)
		if found {
			sentAt = lastReply.SentAt
		}

		// Get the oldest not sent by the user.
		firstMessageAfterFinalReply, found, err := s.db.GetFirstMessageNotFromXAfterY(ctx, thread.ID, ownID, sentAt)
		if err != nil {
			return err
		}
		if !found {
			// User replied the most recently.
			continue

			// TODO: Del the corresponding alert from the `alerts` table if there is one.
		}

		if time.Since(firstMessageAfterFinalReply.SentAt) > maxReplyTime {
			log.Info().Msgf("no reply to %s since %s", firstMessageAfterFinalReply.SenderName, firstMessageAfterFinalReply.SentAt.Local().Format("02 Jan 15:04"))

			// TODO: Create an alert in the `alerts` table for the thread if there isn't one.

			// NOTE: Another poller will watch the alerts table and handle the dispatch of  reply reminders to the user.
		}
	}

	return nil
}
