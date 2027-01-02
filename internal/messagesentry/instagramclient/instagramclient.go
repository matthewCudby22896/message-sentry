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
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/matthewCudby22896/message-sentry/internal/common"
	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"

	"go.mau.fi/mautrix-meta/pkg/instameow"
	"go.mau.fi/mautrix-meta/pkg/instameow/slidetypes"
	"go.mau.fi/mautrix-meta/pkg/messagix/cookies"
	"go.mau.fi/mautrix-meta/pkg/messagix/dgw"
	"go.mau.fi/mautrix-meta/pkg/messagix/httpclient"
	metatypes "go.mau.fi/mautrix-meta/pkg/messagix/types"
	"go.mau.fi/util/ptr"
)

const pageDelay = 2 * time.Second

type Client struct {
	username       string
	password       string
	ig             *instameow.Client
	ownID          int64 // set by Link
	handleMsg      func(context.Context, types.Message) error
	handleReaction func(context.Context, types.Reaction) error
	stopReason     error // why the connection can't be resumed, set by handleEvent
}

func NewClient(username, password string) *Client {
	c := &Client{
		username: username,
		password: password,
	}
	c.ig = instameow.NewClient(instameow.ClientParams{
		Cookies:       &cookies.Cookies{Platform: metatypes.Instagram},
		Log:           log.Logger,
		DisableTyping: true,
		EventHandler:  c.handleEvent,
	})
	return c
}

// Link logs in if there's no saved session, or it's expired, returning [types.ErrAuthentication] if that
// fails. It never returns any messages, as Instagram doesn't send any when logging in.
func (c *Client) Link(ctx context.Context, _ time.Time) ([]types.Message, []types.Reaction, error) {
	if err := c.loadSession(); err != nil {
		return nil, nil, fmt.Errorf("loading session: %w", err)
	}

	_, _, err := c.ig.LoadIndex(ctx)
	if errors.Is(err, httpclient.ErrTokenInvalidated) ||
		errors.Is(err, metatypes.ErrPleaseLogIn) ||
		errors.Is(err, instameow.ErrInboxMissingViewer) { // the page loaded, but we're not logged in.
		if err := c.logIn(ctx); err != nil {
			return nil, nil, fmt.Errorf("%w: %w", types.ErrAuthentication, err)
		}
		if _, _, err = c.ig.LoadIndex(ctx); err != nil { // the new session doesn't work.
			return nil, nil, fmt.Errorf("%w: loading index: %w", types.ErrAuthentication, err)
		}
	}
	if err != nil {
		return nil, nil, fmt.Errorf("loading index: %w", err)
	}

	c.ownID = c.ig.GetOwnFBID()
	if c.ownID == 0 {
		return nil, nil, errors.New("own user ID is unknown")
	}
	return nil, nil, nil
}

// CatchUp returns the messages sent at or after since, from every chat in the main inbox, and the
// reactions to them. [Client.Link] must be called first.
func (c *Client) CatchUp(ctx context.Context, since time.Time) ([]types.Message, []types.Reaction, error) {
	threads, err := c.listChatsSince(ctx, since)
	if err != nil {
		return nil, nil, fmt.Errorf("listing chats: %w", err)
	}

	var messages []types.Message
	var reactions []types.Reaction
	for _, thread := range threads {
		chatMessages, chatReactions, err := c.loadChatSince(ctx, thread.ID, since)
		if err != nil {
			return nil, nil, fmt.Errorf("loading chat %s: %w", thread.ID, err)
		}
		messages = append(messages, chatMessages...)
		reactions = append(reactions, chatReactions...)
	}
	return messages, reactions, nil
}

// Connect passes each new message to onMessage, and each new reaction to onReaction. It reconnects if
// the connection drops, and blocks until ctx is cancelled or it can't reconnect. It always returns an
// error. [Client.Link] must be called first.
func (c *Client) Connect(ctx context.Context, onMessage func(context.Context, types.Message) error, onReaction func(context.Context, types.Reaction) error) error {
	c.handleMsg = onMessage
	c.handleReaction = onReaction
	c.ig.Connect(ctx)
	return cmp.Or(ctx.Err(), c.stopReason, errors.New("connection closed"))
}

// handleEvent passes on new messages and reactions, and stops the library from reconnecting if
// Instagram has refused the session. It ignores all other events.
func (c *Client) handleEvent(ctx context.Context, event slidetypes.ClientEvent) error {
	switch e := event.(type) {
	case *slidetypes.Delta:
		return c.handleDelta(ctx, e)

	case *slidetypes.Disconnected:
		if dgw.IsUnauthorized(e.Error) || errors.Is(e.Error, instameow.ErrMainStreamRejected) {
			c.stopReason = fmt.Errorf("session refused: %w", e.Error)
			return c.stopReason // the library only stops reconnecting if this returns an error.
		}

	case *slidetypes.ResnapshotRequired:
		// The library stops by itself after this.
		c.stopReason = errors.New("can't resume, need to catch up again")
	}
	return nil
}

func (c *Client) handleDelta(ctx context.Context, delta *slidetypes.Delta) error {
	if c.handleMsg == nil || c.handleReaction == nil {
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
		return c.handleReaction(ctx, toReaction(e.MessageID, &e.Reaction, c.ownID))
	}
	return nil
}

// logIn logs in with the username and password, and saves the new session. If Instagram asks for an identity
// check, the user completes it in the terminal.
func (c *Client) logIn(ctx context.Context) error {
	challenge, err := c.ig.CreateInstagramWebSession(ctx, c.username, c.password)
	if errors.Is(err, instameow.ErrInstagramWebCookieConsentRequired) {
		challenge, err = c.ig.ContinueInstagramWebSessionAfterCookieConsent(ctx, c.username, c.password)
	}
	if err != nil {
		return fmt.Errorf("creating Instagram web session: %w", err)
	}
	if challenge != nil {
		if !challenge.AuthPlatform {
			return fmt.Errorf("unsupported challenge issued by Instagram: method=%q, url=%q", challenge.Method, challenge.ChallengeURL)
		}
		if err := c.verifyIdentity(ctx); err != nil {
			return fmt.Errorf("verifying identity: %w", err)
		}
	}

	if err := c.saveCurrentSession(); err != nil {
		return fmt.Errorf("saving session to file: %w", err)
	}

	return nil
}

// getSessionPath returns the path (unique to the user) to which a session should be written to
// or loaded from.
func (c *Client) getSessionPath() string {
	hash := sha256.Sum256([]byte(strings.ToLower(c.username)))

	return filepath.Join(common.ProgramDirectory(), fmt.Sprintf("%x.json", hash))
}

// loadSession loads the saved session's cookies, doing nothing if there isn't one.
func (c *Client) loadSession() error {
	path := c.getSessionPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("reading session: %w", err)
	}

	if err := json.Unmarshal(data, c.ig.GetCookies()); err != nil {
		return fmt.Errorf("unmarshalling session: %w", err)
	}

	log.Debug().Msgf("loaded session from %q", path)

	return nil
}

// saveCurrentSession saves the current session's cookies to the program directory.
func (c *Client) saveCurrentSession() error {
	data, err := json.Marshal(c.ig.GetCookies())
	if err != nil {
		return fmt.Errorf("marshalling session: %w", err)
	}

	ownerOnlyAccess := os.FileMode(0o600)
	if err := os.WriteFile(c.getSessionPath(), data, ownerOnlyAccess); err != nil {
		return fmt.Errorf("writing session: %w", err)
	}
	return nil
}

// listChatsSince lists the chats that have been active since the given time. The preview messages
// included with each chat are incomplete, so use [Client.loadChatSince] instead.
func (c *Client) listChatsSince(ctx context.Context, since time.Time) ([]*slidetypes.ThreadInfo, error) {
	resp, err := c.ig.GetMailbox(ctx)
	if err != nil {
		return nil, fmt.Errorf("getting mailbox: %w", err)
	}
	if resp == nil || resp.Mailbox == nil {
		return nil, instameow.ErrMailboxMissing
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
		req := slidetypes.MakePaginateMailboxRequest(c.ig.GetOwnFBID(), page.PageInfo.EndCursor, "INBOX", nil)
		resp, err := c.ig.PaginateMailbox(ctx, req)
		if err != nil {
			return nil, fmt.Errorf("paginating mailbox: %w", err)
		}
		if resp == nil || resp.Mailbox == nil {
			return nil, instameow.ErrMailboxMissing
		}
		page = resp.Mailbox.ThreadsByFolder
	}
}

// loadChatSince loads a chat's messages sent at or after since, newest first, and the reactions to them.
func (c *Client) loadChatSince(ctx context.Context, chatID string, since time.Time) ([]types.Message, []types.Reaction, error) {
	var messages []types.Message
	var reactions []types.Reaction
	var cursor *string // nil starts from the newest message.
	for {
		time.Sleep(pageDelay)
		resp, err := c.ig.PaginateMessages(ctx, &slidetypes.PaginateMessagesRequest{
			AfterCursor:             cursor,
			ThreadID:                chatID,
			FirstN:                  20,
			InitialMessagePageCount: 20,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("paginating messages: %w", err)
		}
		thread := ptr.Val(resp).ThreadInfo.AsIGDirectThread
		if thread == nil || thread.Messages == nil {
			return nil, nil, errors.New("no messages in response")
		}

		for _, edge := range thread.Messages.Edges {
			msg := edge.Node
			if msg.TimestampMS.Before(since) {
				return messages, reactions, nil
			}
			// Skip notices such as "X named the group", as we do for live messages.
			if _, ok := msg.Content.Content.(*slidetypes.MessageContentAdminText); ok {
				continue
			}
			messages = append(messages, toMessage(msg, chatID, c.ownID))
			for _, reaction := range msg.Reactions {
				reactions = append(reactions, toReaction(msg.ID, reaction, c.ownID))
			}
		}
		if n := len(messages); n > 0 {
			log.Debug().Msgf("chat %s: %d messages, back to %s", chatID, n, messages[n-1].SentAt.Local().Format("02 Jan 15:04"))
		}
		if !thread.Messages.PageInfo.HasNextPage {
			return messages, reactions, nil
		}
		cursor = &thread.Messages.PageInfo.EndCursor
	}
}
