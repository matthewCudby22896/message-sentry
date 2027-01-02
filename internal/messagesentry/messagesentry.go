// Package messagesentry saves messages from chat apps and flags chats that are waiting for a reply.
package messagesentry

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/sync/errgroup"

	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/alertdispatcher"
	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/threadwatcher"
	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"
)

const maxHistory = 14 * 24 * time.Hour

type Service struct {
	clients         map[types.App]ChatClient
	db              Database
	notifier        Notifier
	threadwatcher   *threadwatcher.ThreadWatcher
	alertdispatcher *alertdispatcher.AlertDispatcher
}

type ChatClient interface {
	// Link makes sure we're signed in, and returns any old messages that came with it.
	Link(ctx context.Context, since time.Time) ([]types.Message, []types.Reaction, error)

	// CatchUp returns the messages and reactions missed while the program was off.
	CatchUp(ctx context.Context, since time.Time) ([]types.Message, []types.Reaction, error)

	// Connect passes on new messages and reactions, reconnecting if the connection drops. It blocks
	// until ctx is cancelled or it can't reconnect, and always returns an error.
	Connect(ctx context.Context, onMessage func(context.Context, types.Message) error, onReaction func(context.Context, types.Reaction) error) error
}

type Database interface {
	InsertThread(ctx context.Context, thread types.Thread) error
	InsertMessage(ctx context.Context, msg types.Message) error
	MarkReactedTo(ctx context.Context, app types.App, messageID string) error

	// Alert Dispatcher:
	ListThreadParticipants(ctx context.Context, threadID string) ([]string, error)
	ListAlerts(ctx context.Context) ([]types.Alert, error)
	UpdateAlert(ctx context.Context, alert types.Alert) error

	// Thread Watcher:
	ListThreads(ctx context.Context) ([]types.Thread, error)
	GetMostRecentUserThreadMessage(ctx context.Context, threadID, userID string) (types.Message, error)
	GetFirstMessageNotFromUserAfterT(ctx context.Context, threadID, userID string, t time.Time) (types.Message, error)
	InsertAlert(ctx context.Context, alert types.Alert) error
	DeleteAlert(ctx context.Context, threadID string) error
}

type Notifier interface {
	Notify(ctx context.Context, text, url, urlTitle string) error
}

func NewService(clients map[types.App]ChatClient, db Database, notifier Notifier) *Service {
	return &Service{
		clients:         clients,
		db:              db,
		notifier:        notifier,
		threadwatcher:   threadwatcher.NewThreadWatcher(db),
		alertdispatcher: alertdispatcher.NewAlertDispatcher(db, notifier),
	}
}

func (s *Service) Start(ctx context.Context) error {
	// Link()
	for app, client := range s.clients {
		if err := s.link(ctx, app, client); err != nil {
			return fmt.Errorf("linking %s: %w", app, err)
		}
	}

	// CatchUp()
	for app, client := range s.clients {
		if err := s.sync(ctx, app, client); err != nil {
			return fmt.Errorf("syncing %s: %w", app, err)
		}
	}

	// Connect()
	// If any goroutine returns an error, ctx is cancelled, which stops the others.
	g, ctx := errgroup.WithContext(ctx)
	for app, client := range s.clients {
		g.Go(func() error {
			err := client.Connect(ctx, s.handleLiveMessage, s.saveReaction)
			if ctx.Err() != nil && errors.Is(err, context.Canceled) {
				return nil // we were asked to stop.
			}
			return fmt.Errorf("%s: Connect() unexpectedly returned: %w", app, err)
		})
	}

	g.Go(func() error { return s.threadwatcher.Start(ctx) })

	g.Go(func() error { return s.alertdispatcher.Start(ctx) })

	return g.Wait()
}

func (s *Service) link(ctx context.Context, app types.App, client ChatClient) error {
	log.Debug().Msgf("%s link running", app)
	messages, reactions, err := client.Link(ctx, time.Now().Add(-maxHistory))
	if err != nil {
		return err
	}

	err = s.insertMessagesAndReactions(ctx, messages, reactions)
	if err != nil {
		return fmt.Errorf("inserting messages & reactions: %w", err)
	}

	log.Debug().Msgf("%s linking complete", app)
	return nil
}

func (s *Service) sync(ctx context.Context, app types.App, client ChatClient) error {
	log.Debug().Msgf("%s sync running", app)
	messages, reactions, err := client.CatchUp(ctx, time.Now().Add(-maxHistory))
	if err != nil {
		return err
	}

	err = s.insertMessagesAndReactions(ctx, messages, reactions)
	if err != nil {
		return fmt.Errorf("inserting messages & reactions: %w", err)
	}

	log.Debug().Msgf("%s sync complete", app)
	return nil
}

// insertMessagesAndReactions saves the messages first, as a reaction can only be saved if its message is.
func (s *Service) insertMessagesAndReactions(ctx context.Context, messages []types.Message, reactions []types.Reaction) error {
	for _, msg := range messages {
		if err := s.saveMessage(ctx, msg); err != nil {
			return err
		}
	}

	for _, reaction := range reactions {
		if err := s.saveReaction(ctx, reaction); err != nil {
			return err
		}
	}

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
	return s.db.InsertMessage(ctx, msg)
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
