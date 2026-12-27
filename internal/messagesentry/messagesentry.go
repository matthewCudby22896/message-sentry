// Package messagesentry saves messages from chat apps and flags chats that are waiting for a reply.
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

const maxHistory = 14 * 24 * time.Hour

type Service struct {
	clients  map[types.App]ChatClient
	db       Database
	notifier Notifier
}

type ChatClient interface {
	Authenticate(ctx context.Context) error
	Connect(ctx context.Context, onMessage func(context.Context, types.Message) error, onReaction func(context.Context, types.Reaction) error)
	LoadMessagesSince(ctx context.Context, since time.Time) ([]types.Message, error)
}

type Database interface {
	InsertThread(ctx context.Context, thread types.Thread) error
	InsertMessage(ctx context.Context, msg types.Message) error
	MarkReactedTo(ctx context.Context, app types.App, messageID string) error
	ListThreads(ctx context.Context) ([]types.Thread, error)
	ListThreadParticipants(ctx context.Context, thread types.Thread) ([]types.Participant, error)
	GetLastUserResponseTime(ctx context.Context, thread types.Thread) (time.Time, error)
	GetFirstMessageNotFromXAfterY(ctx context.Context, thread types.Thread, x string, y time.Time) (types.Message, bool, error)
	InsertAlert(ctx context.Context, alert types.Alert) error
	ListAlerts(ctx context.Context) ([]types.Alert, error)
	UpdateAlert(ctx context.Context, alert types.Alert) error
	DeleteAnsweredAlert(ctx context.Context, thread types.Thread, repliedAt time.Time) error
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
			client.Connect(ctx, s.handleLiveMessage, s.saveReaction)
			if ctx.Err() != nil {
				return nil // we were asked to stop.
			}
			return fmt.Errorf("%s: Connect() unexpectedly returned", app)
		})
	}

	g.Go(func() error { return s.pollUnanswered(ctx) })

	return g.Wait()
}

// sync fetches and saves an app's recent messages. It always goes back the full maxHistory, as the
// user may have reacted to a message that's already saved.
func (s *Service) sync(ctx context.Context, app types.App, client ChatClient) error {
	log.Debug().Msgf("%s sync running", app)
	messages, err := client.LoadMessagesSince(ctx, time.Now().Add(-maxHistory))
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

// handleLiveMessage logs and saves a message received while running.
func (s *Service) handleLiveMessage(ctx context.Context, msg types.Message) error {
	log.Debug().Msgf("received %s message %s from %s in thread %s", msg.App, msg.ID, msg.SenderID, msg.ThreadID)
	return s.saveMessage(ctx, msg)
}

// saveMessage saves a message and the thread it belongs to.
func (s *Service) saveMessage(ctx context.Context, msg types.Message) error {
	if err := s.db.InsertThread(ctx, types.Thread{App: msg.App, ID: msg.ThreadID}); err != nil {
		return err
	}
	if err := s.db.InsertMessage(ctx, msg); err != nil {
		return err
	}
	if msg.ReactedTo {
		// The message may have been saved before the user reacted to it.
		if err := s.db.MarkReactedTo(ctx, msg.App, msg.ID); err != nil {
			return err
		}
	}
	return nil
}

// saveReaction marks a message as reacted to. Only the user's own reactions count as replies, so
// it ignores everyone else's.
func (s *Service) saveReaction(ctx context.Context, reaction types.Reaction) error {
	if reaction.SenderID != types.OwnID {
		return nil
	}
	err := s.db.MarkReactedTo(ctx, reaction.App, reaction.MessageID)
	if errors.Is(err, types.ErrNotFound) {
		log.Debug().Msgf("ignoring %s reaction: %s", reaction.App, err)
		return nil
	}
	return err
}
