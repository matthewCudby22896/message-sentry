// Package client provides an Instagram client that saves its session between runs.
package client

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
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/matthewCudby22896/message-sentry/v2/internal/common"
	"github.com/matthewCudby22896/message-sentry/v2/internal/types"

	"go.mau.fi/mautrix-meta/pkg/instameow"
	"go.mau.fi/mautrix-meta/pkg/instameow/slidetypes"
	"go.mau.fi/mautrix-meta/pkg/messagix/cookies"
	"go.mau.fi/mautrix-meta/pkg/messagix/httpclient"
	metatypes "go.mau.fi/mautrix-meta/pkg/messagix/types"
	"go.mau.fi/util/ptr"
)

const pageDelay = 2 * time.Second

// Chat represents either a Direct Message or a Group Chat.
type Chat struct {
	Info     *slidetypes.ThreadInfo
	Messages []*slidetypes.Message
}

type PersistentClient struct {
	username string
	password string
	client   *instameow.Client
}

func NewPersistentClient(username, password string, f func(ctx context.Context, msg types.Message) error) *PersistentClient {
	handler := func(ctx context.Context, event slidetypes.ClientEvent) error {
		msg, ok := clientEventToMessage(event)
		if !ok {
			return nil
		}
		return f(ctx, msg)
	}

	params := defaultClientParams()
	params.EventHandler = handler
	client := instameow.NewClient(params)
	return &PersistentClient{
		username,
		password,
		client,
	}
}

// clientEventToMessage converts a new message event to a [types.Message]. It returns false for
// all other events.
func clientEventToMessage(event slidetypes.ClientEvent) (types.Message, bool) {
	delta, ok := event.(*slidetypes.Delta)
	if !ok {
		return types.Message{}, false
	}
	e, ok := delta.Data.(*slidetypes.NewMessageEvent)
	if !ok || e.Message == nil {
		return types.Message{}, false
	}

	msg := e.Message
	senderName := "unknown"
	if msg.Sender != nil {
		senderName = msg.Sender.Name
	}
	return types.Message{
		ID:         msg.ID,
		ThreadID:   cmp.Or(delta.ThreadIGID, msg.ThreadFBID), // some events only set the latter.
		SenderID:   strconv.FormatInt(msg.SenderFBID, 10),
		SenderName: senderName,
		Content:    cmp.Or(msg.TextBody, "["+msg.ContentType+"]"),
		SentAt:     msg.TimestampMS.Time,
	}, true
}

func (c *PersistentClient) Authenticate(ctx context.Context) error {
	if err := c.loadSession(); err != nil {
		return fmt.Errorf("loading session: %w", err)
	}

	// This only means it has a session cookie, the session could be expired.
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

	return nil
}

// Connect listens for events, passing each one to the event handler. It blocks until ctx is
// cancelled or the connection can't be resumed. [PersistentClient.Authenticate] must be called first.
func (c *PersistentClient) Connect(ctx context.Context) {
	c.client.Connect(ctx)
}

// LoadMessagesSince loads the messages sent at or after since, from every chat in the main inbox.
func (c *PersistentClient) LoadMessagesSince(ctx context.Context, since time.Time) ([]Chat, error) {
	threads, err := c.listChatsSince(ctx, since)
	if err != nil {
		return nil, fmt.Errorf("listing chats: %w", err)
	}

	var chats []Chat
	for _, thread := range threads {
		messages, err := c.loadChatMessagesSince(ctx, thread.ID, since)
		if err != nil {
			return nil, fmt.Errorf("loading messages for chat %s: %w", thread.ID, err)
		}
		chats = append(chats, Chat{thread, messages})
	}
	return chats, nil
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
func (c *PersistentClient) loadChatMessagesSince(ctx context.Context, chatID string, since time.Time) ([]*slidetypes.Message, error) {
	var messages []*slidetypes.Message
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
			messages = append(messages, edge.Node)
		}
		if n := len(messages); n > 0 {
			log.Debug().Msgf("chat %s: %d messages, back to %s", chatID, n, messages[n-1].TimestampMS.Local().Format("02 Jan 15:04"))
		}
		if !thread.Messages.PageInfo.HasNextPage {
			return messages, nil
		}
		cursor = &thread.Messages.PageInfo.EndCursor
	}
}

func (c *PersistentClient) authenticate(ctx context.Context) error {
	challenge, err := c.client.CreateInstagramWebSession(ctx, c.username, c.password)
	if err != nil {
		if errors.Is(err, instameow.ErrInstagramWebCookieConsentRequired) {
			challenge, err = c.client.ContinueInstagramWebSessionAfterCookieConsent(ctx, c.username, c.password)
			if err != nil {
				return fmt.Errorf("continuing instagram web session after cookie consent: %w", err)
			}
		} else {
			return fmt.Errorf("creating instagram web session: %w", err)
		}
	}

	if challenge != nil {
		return fmt.Errorf("issued challenge: method=%q, url=%q", challenge.Method, challenge.ChallengeURL)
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

	log.Debug().Msgf("loaded session @ %q", path)

	return nil
}

// saveCurrentSession saves the current session in [PersistentClient.client.Cookies] to
// program directory.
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

func defaultClientParams() instameow.ClientParams {
	defaultHandler := func(_ context.Context, evt slidetypes.ClientEvent) error {
		eventType := fmt.Sprintf("%T", evt)
		log.Info().Str("event_type", eventType).Msg("Received client event")
		return nil
	}

	return instameow.ClientParams{
		Cookies:       &cookies.Cookies{Platform: metatypes.Instagram},
		Log:           log.Logger,
		DisableTyping: true,
		EventHandler:  defaultHandler,
	}
}
