// Package instagramclient provides an Instagram client that saves its session between runs.
package instagramclient

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/matthewCudby22896/message-sentry/internal/common"
	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"

	"go.mau.fi/mautrix-meta/pkg/instameow"
	"go.mau.fi/mautrix-meta/pkg/instameow/slidetypes"
	"go.mau.fi/mautrix-meta/pkg/messagix/cookies"
	"go.mau.fi/mautrix-meta/pkg/messagix/httpclient"
	metatypes "go.mau.fi/mautrix-meta/pkg/messagix/types"
	"go.mau.fi/util/ptr"
)

const pageDelay = 2 * time.Second

type PersistentClient struct {
	username       string
	password       string
	client         *instameow.Client
	ownID          int64 // set by Authenticate
	handleMsg      func(context.Context, types.Message) error
	handleReaction func(context.Context, types.Reaction) error
}

func NewPersistentClient(username, password string) *PersistentClient {
	c := &PersistentClient{
		username: username,
		password: password,
	}

	params := defaultClientParams()
	params.EventHandler = c.handleEvent
	c.client = instameow.NewClient(params)
	return c
}

// handleEvent passes on new messages and reactions, ignoring all other events.
func (c *PersistentClient) handleEvent(ctx context.Context, event slidetypes.ClientEvent) error {
	delta, ok := event.(*slidetypes.Delta)
	if !ok || c.handleMsg == nil || c.handleReaction == nil {
		return nil
	}

	switch e := delta.Data.(type) {
	case *slidetypes.NewMessageEvent:
		if e.Message == nil {
			return nil
		}
		// These are the same ID, but the first is sometimes empty.
		threadID := cmp.Or(delta.ThreadIGID, e.Message.ThreadFBID)
		return c.handleMsg(ctx, toMessage(e.Message, threadID, c.ownID))

	case *slidetypes.CreateReactionEvent:
		return c.handleReaction(ctx, toReaction(e, c.ownID))
	}
	return nil
}

func (c *PersistentClient) Authenticate(ctx context.Context) error {
	if err := c.loadSession(); err != nil {
		return fmt.Errorf("loading session: %w", err)
	}

	// This only means it has a session cookie; the session could be expired.
	if !c.client.GetCookies().IsLoggedIn() {
		if err := c.authenticate(ctx); err != nil {
			return fmt.Errorf("authenticating: %w", err)
		}
	}

	_, _, err := c.client.LoadIndex(ctx)
	if err != nil {
		if errors.Is(err, httpclient.ErrTokenInvalidated) || errors.Is(err, metatypes.ErrPleaseLogIn) {
			if err := c.authenticate(ctx); err != nil {
				return fmt.Errorf("authenticating: %w", err)
			}
			_, _, err := c.client.LoadIndex(ctx)
			if err != nil {
				return fmt.Errorf("loading index (attempt 2): %w", err)
			}
		} else {
			return fmt.Errorf("loading index: %w", err)
		}
	}

	c.ownID = c.client.GetOwnFBID()
	if c.ownID == 0 {
		return errors.New("own user ID is unknown")
	}
	return nil
}

func (c *PersistentClient) authenticate(ctx context.Context) error {
	challenge, err := c.client.CreateInstagramWebSession(ctx, c.username, c.password)
	if err != nil {
		if errors.Is(err, instameow.ErrInstagramWebCookieConsentRequired) {
			challenge, err = c.client.ContinueInstagramWebSessionAfterCookieConsent(ctx, c.username, c.password)
			if err != nil {
				return fmt.Errorf("continuing Instagram web session after cookie consent: %w", err)
			}
		} else {
			return fmt.Errorf("creating Instagram web session: %w", err)
		}
	}

	if challenge != nil {
		return fmt.Errorf("challenge issued by Instagram: method=%q, url=%q", challenge.Method, challenge.ChallengeURL)
	}

	if err := c.saveCurrentSession(); err != nil {
		return fmt.Errorf("saving session to file: %w", err)
	}

	return nil
}

// getSessionPath returns the path (unique to the user) to which a session should be written to
// or loaded from.
func (c *PersistentClient) getSessionPath() string {
	hash := sha256.Sum256([]byte(strings.ToLower(c.username)))

	return filepath.Join(common.ProgramDirectory(), fmt.Sprintf("%x.json", hash))
}

// loadSession loads a saved session into [PersistentClient.client.Cookies].
func (c *PersistentClient) loadSession() error {
	path := c.getSessionPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("reading session: %w", err)
	}

	if err := json.Unmarshal(data, c.client.GetCookies()); err != nil {
		return fmt.Errorf("unmarshalling session: %w", err)
	}

	log.Debug().Msgf("loaded session from %q", path)

	return nil
}

// saveCurrentSession saves the current session in [PersistentClient.client.Cookies] to
// the program directory.
func (c *PersistentClient) saveCurrentSession() error {
	data, err := json.Marshal(c.client.GetCookies())
	if err != nil {
		return fmt.Errorf("marshalling session: %w", err)
	}

	ownerOnlyAccess := os.FileMode(0o600)
	if err := os.WriteFile(c.getSessionPath(), data, ownerOnlyAccess); err != nil {
		return fmt.Errorf("writing session: %w", err)
	}
	return nil
}

// Connect passes each new message to onMessage, and each new reaction to onReaction. It blocks until
// ctx is cancelled or the connection can't be resumed.
func (c *PersistentClient) Connect(ctx context.Context, onMessage func(context.Context, types.Message) error, onReaction func(context.Context, types.Reaction) error) {
	c.handleMsg = onMessage
	c.handleReaction = onReaction
	c.client.Connect(ctx)
}

// LoadMessagesSince loads the messages sent at or after since, from every chat in the main inbox,
// oldest first.
func (c *PersistentClient) LoadMessagesSince(ctx context.Context, since time.Time) ([]types.Message, error) {
	threads, err := c.listChatsSince(ctx, since)
	if err != nil {
		return nil, fmt.Errorf("listing chats: %w", err)
	}

	var messages []types.Message
	for _, thread := range threads {
		chatMessages, err := c.loadChatMessagesSince(ctx, thread.ID, since)
		if err != nil {
			return nil, fmt.Errorf("loading messages for chat %s: %w", thread.ID, err)
		}
		messages = append(messages, chatMessages...)
	}
	slices.SortFunc(messages, func(a, b types.Message) int { return a.SentAt.Compare(b.SentAt) })
	return messages, nil
}

// listChatsSince lists the chats that have been active since the given time. The preview messages
// included with each chat are incomplete, so use [PersistentClient.loadChatMessagesSince] instead.
func (c *PersistentClient) listChatsSince(ctx context.Context, since time.Time) ([]*slidetypes.ThreadInfo, error) {
	resp, err := c.client.GetMailbox(ctx)
	if err != nil {
		return nil, fmt.Errorf("getting mailbox: %w", err)
	}

	var threads []*slidetypes.ThreadInfo
	page := resp.Mailbox.ThreadsByFolder
	for {
		// Chats are ordered by most recently active.
		for _, edge := range page.Edges {
			thread := edge.Node.AsIGDirectThread
			if thread == nil {
				continue
			}
			if thread.LastActivityTimestampMS.Before(since) {
				if ptr.Val(thread.IsPin) {
					continue // pinned chats may be out of order.
				}
				return threads, nil
			}
			threads = append(threads, thread)
		}
		if !page.PageInfo.HasNextPage {
			return threads, nil
		}

		time.Sleep(pageDelay)
		req := slidetypes.MakePaginateMailboxRequest(c.client.GetOwnFBID(), page.PageInfo.EndCursor, "INBOX", nil)
		resp, err := c.client.PaginateMailbox(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("paginating mailbox: %w", err)
		}
		page = resp.Mailbox.ThreadsByFolder
	}
}

// loadChatMessagesSince loads a chat's messages sent at or after since, newest first.
func (c *PersistentClient) loadChatMessagesSince(ctx context.Context, chatID string, since time.Time) ([]types.Message, error) {
	var messages []types.Message
	var cursor *string // nil starts from the newest message.
	for {
		time.Sleep(pageDelay)
		resp, err := c.client.PaginateMessages(ctx, &slidetypes.PaginateMessagesRequest{
			AfterCursor:             cursor,
			ThreadID:                chatID,
			FirstN:                  20,
			InitialMessagePageCount: 20,
		})
		if err != nil {
			return nil, fmt.Errorf("paginating messages: %w", err)
		}
		thread := resp.ThreadInfo.AsIGDirectThread
		if thread == nil || thread.Messages == nil {
			return nil, errors.New("no messages in response")
		}

		for _, edge := range thread.Messages.Edges {
			if edge.Node.TimestampMS.Before(since) {
				return messages, nil
			}
			// Skip notices such as "X named the group", as we do for live messages.
			if _, ok := edge.Node.Content.Content.(*slidetypes.MessageContentAdminText); ok {
				continue
			}
			messages = append(messages, toMessage(edge.Node, chatID, c.ownID))
		}
		if n := len(messages); n > 0 {
			log.Debug().Msgf("chat %s: %d messages, back to %s", chatID, n, messages[n-1].SentAt.Local().Format("02 Jan 15:04"))
		}
		if !thread.Messages.PageInfo.HasNextPage {
			return messages, nil
		}
		cursor = &thread.Messages.PageInfo.EndCursor
	}
}

func defaultClientParams() instameow.ClientParams {
	defaultHandler := func(_ context.Context, evt slidetypes.ClientEvent) error {
		eventType := fmt.Sprintf("%T", evt)
		log.Info().Str("event_type", eventType).Msg("received client event")
		return nil
	}

	return instameow.ClientParams{
		Cookies:       &cookies.Cookies{Platform: metatypes.Instagram},
		Log:           log.Logger,
		DisableTyping: true,
		EventHandler:  defaultHandler,
	}
}
