// Package messagesentry saves Instagram messages and flags chats that are waiting for a reply.
package messagesentry

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/sync/errgroup"

	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"
)

type Service struct {
	client   InstagramClient
	db       Database
	notifier Notifier
}

type InstagramClient interface {
	Authenticate(ctx context.Context) error
	GetOwnID() (string, error)
	Connect(ctx context.Context, f func(context.Context, types.Message) error)
	LoadMessagesSince(ctx context.Context, since time.Time) ([]types.Message, error)
}

type Database interface {
	InsertThread(ctx context.Context, thread types.Thread) error
	InsertMessage(ctx context.Context, msg types.Message) error
	ListMessages(ctx context.Context, n int) ([]types.Message, error)
	ListThreads(ctx context.Context) ([]types.Thread, error)
	ListThreadParticipants(ctx context.Context, threadID string) ([]types.Participant, error)
	GetLastMessageFrom(ctx context.Context, threadID, senderID string) (types.Message, bool, error)
	GetFirstMessageNotFromXAfterY(ctx context.Context, threadID, x string, y time.Time) (types.Message, bool, error)
	InsertAlert(ctx context.Context, alert types.Alert) error
	DeleteAnsweredAlert(ctx context.Context, threadID string, repliedAt time.Time) error
	ListAlerts(ctx context.Context) ([]types.Alert, error)
	UpdateAlert(ctx context.Context, alert types.Alert) error
}

type Notifier interface {
	Notify(ctx context.Context, text, url, urlTitle string) error
}

func NewService(client InstagramClient, db Database, notifier Notifier) *Service {
	return &Service{client: client, db: db, notifier: notifier}
}

func (s *Service) Start(ctx context.Context) error {
	err := s.client.Authenticate(ctx)
	if err != nil {
		log.Fatal().Msg(err.Error())
	}

	if err := s.sync(ctx); err != nil {
		return err
	}

	ownID, err := s.client.GetOwnID()
	if err != nil {
		return fmt.Errorf("getting own ID: %w", err)
	}

	// If either goroutine returns an error, ctx is cancelled, which stops the other.
	g, ctx := errgroup.WithContext(ctx)

	g.Go(func() error {
		s.client.Connect(ctx, s.onMessage)
		if ctx.Err() != nil {
			return nil // we were asked to stop.
		}
		return errors.New("Connect() unexpectedly returned")
	})

	g.Go(func() error { return s.pollUnanswered(ctx, ownID) })

	return g.Wait()
}

func (s *Service) onMessage(ctx context.Context, msg types.Message) error {
	return s.saveMessage(ctx, msg)
}

// sync fetches and saves any messages missing from the database.
func (s *Service) sync(ctx context.Context) error {
	log.Debug().Msg("sync running")
	since, err := s.getMostRecentMessageTS(ctx)
	if err != nil {
		return fmt.Errorf("getting most recent message time: %w", err)
	}

	// Go back an extra day, in case an earlier message failed to save.
	messages, err := s.client.LoadMessagesSince(ctx, since.AddDate(0, 0, -1))
	if err != nil {
		return fmt.Errorf("loading messages: %w", err)
	}

	for _, msg := range messages {
		if err := s.saveMessage(ctx, msg); err != nil {
			return err
		}
	}
	log.Debug().Msg("sync complete")
	return nil
}

// saveMessage saves a message and the thread it belongs to.
func (s *Service) saveMessage(ctx context.Context, msg types.Message) error {
	if err := s.db.InsertThread(ctx, types.Thread{ID: msg.ThreadID}); err != nil {
		return err
	}
	return s.db.InsertMessage(ctx, msg)
}

// getMostRecentMessageTS returns when the most recent saved message was sent, or one month ago if
// there are no saved messages.
func (s *Service) getMostRecentMessageTS(ctx context.Context) (time.Time, error) {
	messages, err := s.db.ListMessages(ctx, 1)
	if err != nil {
		return time.Time{}, fmt.Errorf("listing messages: %w", err)
	}
	if len(messages) == 0 {
		return time.Now().AddDate(0, -1, 0), nil
	}
	return messages[0].SentAt, nil
}
