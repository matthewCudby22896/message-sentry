// Package messagesentry saves messages from chat apps and flags chats that are waiting for a reply.
package messagesentry

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/sync/errgroup"

	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"
)

const maxHistory = 14 * 24 * time.Hour // how far back to load messages on an app's first run

type Service struct {
	clients  map[types.App]ChatClient
	db       Database
	notifier Notifier
}

type ChatClient interface {
	Authenticate(ctx context.Context) error
	Connect(ctx context.Context, f func(context.Context, types.Message) error)
	LoadMessagesSince(ctx context.Context, since time.Time) ([]types.Message, error)
}

type Database interface {
	InsertThread(ctx context.Context, thread types.Thread) error
	InsertMessage(ctx context.Context, msg types.Message) error
	ListMessages(ctx context.Context, app types.App, n int) ([]types.Message, error)
	ListThreads(ctx context.Context) ([]types.Thread, error)
	ListThreadParticipants(ctx context.Context, thread types.Thread) ([]types.Participant, error)
	GetLastMessageFrom(ctx context.Context, thread types.Thread, senderID string) (types.Message, bool, error)
	GetFirstMessageNotFromXAfterY(ctx context.Context, thread types.Thread, x string, y time.Time) (types.Message, bool, error)
	InsertAlert(ctx context.Context, alert types.Alert) error
	DeleteAnsweredAlert(ctx context.Context, thread types.Thread, repliedAt time.Time) error
	ListAlerts(ctx context.Context) ([]types.Alert, error)
	UpdateAlert(ctx context.Context, alert types.Alert) error
}

type Notifier interface {
	Notify(ctx context.Context, text, url, urlTitle string) error
}

func NewService(clients map[types.App]ChatClient, db Database, notifier Notifier) *Service {
	return &Service{clients: clients, db: db, notifier: notifier}
}

func (s *Service) Start(ctx context.Context) error {
	for app, client := range s.clients {
		if err := client.Authenticate(ctx); err != nil {
			return fmt.Errorf("authenticating with %s: %w", app, err)
		}
		if err := s.sync(ctx, app, client); err != nil {
			return fmt.Errorf("syncing %s: %w", app, err)
		}
	}

	// If any goroutine returns an error, ctx is cancelled, which stops the others.
	g, ctx := errgroup.WithContext(ctx)

	for app, client := range s.clients {
		g.Go(func() error {
			client.Connect(ctx, s.saveMessage)
			if ctx.Err() != nil {
				return nil // we were asked to stop.
			}
			return fmt.Errorf("%s: Connect() unexpectedly returned", app)
		})
	}

	g.Go(func() error { return s.pollUnanswered(ctx) })

	return g.Wait()
}

// sync fetches and saves any of an app's messages that are missing from the database.
func (s *Service) sync(ctx context.Context, app types.App, client ChatClient) error {
	log.Debug().Msgf("%s sync running", app)
	since, err := s.getSyncStart(ctx, app)
	if err != nil {
		return fmt.Errorf("getting sync start: %w", err)
	}

	messages, err := client.LoadMessagesSince(ctx, since)
	if err != nil {
		return fmt.Errorf("loading messages: %w", err)
	}

	for _, msg := range messages {
		if err := s.saveMessage(ctx, msg); err != nil {
			return err
		}
	}
	log.Debug().Msgf("%s sync complete", app)
	return nil
}

// saveMessage saves a message and the thread it belongs to.
func (s *Service) saveMessage(ctx context.Context, msg types.Message) error {
	if err := s.db.InsertThread(ctx, types.Thread{App: msg.App, ID: msg.ThreadID}); err != nil {
		return err
	}
	return s.db.InsertMessage(ctx, msg)
}

// getSyncStart returns when to load an app's messages from: a day before its most recent saved
// message, in case an earlier one failed to save, or maxHistory ago if it has none.
func (s *Service) getSyncStart(ctx context.Context, app types.App) (time.Time, error) {
	messages, err := s.db.ListMessages(ctx, app, 1)
	if err != nil {
		return time.Time{}, fmt.Errorf("listing messages: %w", err)
	}
	if len(messages) == 0 {
		return time.Now().Add(-maxHistory), nil
	}
	return messages[0].SentAt.AddDate(0, 0, -1), nil
}
