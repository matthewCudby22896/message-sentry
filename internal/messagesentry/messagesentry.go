// Package messagesentry saves messages from chat apps and flags chats that are waiting for a reply.
package messagesentry

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/sync/errgroup"

	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/alertdispatcher"
	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/disabledappalerter"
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
	// Link makes sure we're signed in, and returns any old messages that came with it. It returns
	// [types.ErrAuthentication] if signing in fails.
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
	GetThread(ctx context.Context, id string) (types.Thread, error)
	ListThreadParticipants(ctx context.Context, threadID string) ([]string, error)
	ListAlerts(ctx context.Context) ([]types.Alert, error)
	UpdateAlert(ctx context.Context, alert types.Alert) error

	// Thread Watcher:
	ListThreads(ctx context.Context) ([]types.Thread, error)
	GetMostRecentUserThreadMessageTime(ctx context.Context, threadID, userID string) (time.Time, error)
	GetMostRecentUserThreadReactedToMessageTime(ctx context.Context, threadID string) (time.Time, error)
	GetFirstMessageTimeNotFromUserAfterT(ctx context.Context, threadID, userID string, t time.Time) (time.Time, error)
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
	g, ctx := errgroup.WithContext(ctx)

	// Link.
	for app, client := range s.clients {
		failedLogins, err := getFailedLogins(app)
		if err != nil {
			return fmt.Errorf("linking %s: %w", app, err)
		}
		if failedLogins >= maxFailedLogins {
			log.Error().Msgf("%s is disabled after %d failed logins, delete %q to enable it", app, failedLogins, failedLoginsPath(app))
			delete(s.clients, app)
			g.Go(func() error { return disabledappalerter.NewDisabledAppAlerter(app, s.notifier).Start(ctx) })
			continue
		}
		if err := s.link(ctx, app, client); err != nil {
			return fmt.Errorf("linking %s: %w", app, err)
		}
	}

	// Sync.
	for app, client := range s.clients {
		if err := s.sync(ctx, app, client); err != nil {
			return fmt.Errorf("syncing %s: %w", app, err)
		}
	}

	// Clear alerts for chats answered while the program was off, before any reminders are sent.
	if err := s.threadwatcher.RefreshAlerts(ctx); err != nil {
		return fmt.Errorf("refreshing alerts: %w", err)
	}

	// Connect.
	for app, client := range s.clients {
		g.Go(func() error {
			err := client.Connect(ctx, s.handleLiveMessage, s.saveReaction)
			if ctx.Err() != nil && errors.Is(err, context.Canceled) {
				return nil
			}
			return fmt.Errorf("%s: Connect() unexpectedly returned: %w", app, err)
		})
	}

	g.Go(func() error { return s.threadwatcher.Start(ctx) })

	activeApps := slices.Collect(maps.Keys(s.clients))
	g.Go(func() error { return s.alertdispatcher.Start(ctx, activeApps) })

	return g.Wait()
}

func (s *Service) link(ctx context.Context, app types.App, client ChatClient) error {
	log.Debug().Msgf("%s link running", app)
	messages, reactions, err := client.Link(ctx, time.Now().Add(-maxHistory))
	if err != nil {
		if errors.Is(err, types.ErrAuthentication) {
			return errors.Join(err, incrementFailedLogins(app))
		}
		return err
	}
	if err := clearFailedLogins(app); err != nil {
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

func (s *Service) handleLiveMessage(ctx context.Context, msg types.Message) error {
	log.Debug().Msgf("received %s message %s from %s in thread %s", msg.App, msg.ID, msg.SenderID, msg.AppThreadID)
	return s.saveMessage(ctx, msg)
}

func (s *Service) saveMessage(ctx context.Context, msg types.Message) error {
	thread := types.NewThread(msg.App, msg.AppThreadID)
	if err := s.db.InsertThread(ctx, thread); err != nil {
		return err
	}
	return s.db.InsertMessage(ctx, msg)
}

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
