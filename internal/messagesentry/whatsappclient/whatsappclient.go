// Package whatsappclient provides a WhatsApp client that joins the user's account as a linked device.
// It only reads messages, and never sends any.
package whatsappclient

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3" // registers the "sqlite3" driver.
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/skip2/go-qrcode"

	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

const (
	missedMessagesTimeout = 5 * time.Minute // how long to wait for WhatsApp to send missed messages
	oldChatsQuietPeriod   = 1 * time.Minute // once linked, old chats are complete if none arrive for this long
)

type Client struct {
	wa         *whatsmeow.Client
	justLinked bool
	caughtUp   chan struct{} // receives a value once missed messages have been sent
	stopped    chan error    // receives an error if WhatsApp ends the session

	mu              sync.Mutex // guards the fields below
	handleMsg       func(context.Context, types.Message) error
	handleReaction  func(context.Context, types.Reaction) error
	missed          []types.Message  // received before handleMsg was set
	missedReactions []types.Reaction // received before handleReaction was set
	old             []types.Message  // from old chats, received before handleMsg was set
	oldSince        time.Time        // ignore messages from old chats sent before this, once set
	lastOldChats    time.Time        // when old chats last arrived
}

// NewClient returns a client that saves its session in a database at sessionPath.
func NewClient(ctx context.Context, sessionPath string) (*Client, error) {
	// The library's debug logs include QR codes, phone numbers and names.
	logger := waLog.Zerolog(log.Logger.Level(zerolog.InfoLevel))

	// Without _txlock=immediate, two transactions writing at once can fail instead of waiting.
	sessions, err := sqlstore.New(ctx, "sqlite3", "file:"+sessionPath+"?_foreign_keys=on&_txlock=immediate", logger)
	if err != nil {
		return nil, fmt.Errorf("opening session database: %w", err)
	}
	device, err := sessions.GetFirstDevice(ctx)
	if err != nil {
		return nil, fmt.Errorf("loading session: %w", err)
	}

	c := &Client{
		wa:       whatsmeow.NewClient(device, logger),
		caughtUp: make(chan struct{}, 1),
		stopped:  make(chan error, 1),
	}
	// Only acknowledge a message once it's been handled, so that it's sent again if saving it fails.
	c.wa.SynchronousAck = true
	c.wa.EnableDecryptedEventBuffer = true
	c.wa.AddEventHandlerWithSuccessStatus(func(event any) bool {
		if err := c.handleEvent(ctx, event); err != nil {
			log.Error().Msgf("handling WhatsApp event: %s", err)
			return false
		}
		return true
	})
	return c, nil
}

// Authenticate connects to WhatsApp, first linking the account if needed.
func (c *Client) Authenticate(ctx context.Context) error {
	if c.wa.Store.ID != nil {
		return c.wa.ConnectContext(ctx)
	}

	codes, err := c.wa.GetQRChannel(ctx)
	if err != nil {
		return fmt.Errorf("getting QR codes: %w", err)
	}
	if err := c.wa.ConnectContext(ctx); err != nil {
		return err
	}
	if err := showQRCodes(codes); err != nil {
		c.wa.Disconnect()
		return fmt.Errorf("linking account: %w", err)
	}
	c.justLinked = true
	c.mu.Lock()
	c.lastOldChats = time.Now()
	c.mu.Unlock()
	return nil
}

// showQRCodes prints each QR code until one is scanned.
func showQRCodes(codes <-chan whatsmeow.QRChannelItem) error {
	for item := range codes {
		switch {
		case item.Event == whatsmeow.QRChannelEventCode:
			qr, err := qrcode.New(item.Code, qrcode.Low)
			if err != nil {
				return fmt.Errorf("creating QR code: %w", err)
			}
			fmt.Fprintf(os.Stderr, "%s\nScan this in WhatsApp, under Settings > Linked devices.\n", qr.ToSmallString(false))
		case item == whatsmeow.QRChannelSuccess:
			return nil
		case item.Error != nil:
			return item.Error
		default:
			return errors.New(item.Event)
		}
	}
	return errors.New("stopped before a QR code was scanned")
}

// LoadMessagesSince waits for WhatsApp to send the messages missed while disconnected, and returns them.
// If the account has just been linked, it also returns messages from old chats sent at or after since.
func (c *Client) LoadMessagesSince(ctx context.Context, since time.Time) ([]types.Message, error) {
	select {
	case <-c.caughtUp:
	case err := <-c.stopped:
		return nil, err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(missedMessagesTimeout):
		return nil, errors.New("timed out waiting for missed messages")
	}
	if c.justLinked {
		if err := c.waitForOldChats(ctx); err != nil {
			return nil, fmt.Errorf("waiting for old chats: %w", err)
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	messages := c.missed
	for _, msg := range c.old {
		if !msg.SentAt.Before(since) {
			messages = append(messages, msg)
		}
	}
	c.missed, c.old, c.oldSince = nil, nil, since
	return messages, nil
}

// waitForOldChats waits until no old chats have arrived for a while, as they're sent in several batches.
func (c *Client) waitForOldChats(ctx context.Context) error {
	log.Info().Msg("waiting for WhatsApp to send old chats, which can take a few minutes")
	for {
		c.mu.Lock()
		wait := time.Until(c.lastOldChats.Add(oldChatsQuietPeriod))
		c.mu.Unlock()
		if wait <= 0 {
			return nil
		}
		select {
		case <-time.After(wait):
		case err := <-c.stopped:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Connect passes each new message to onMessage, and each new reaction to onReaction. It blocks until
// ctx is cancelled or WhatsApp ends the session. [Client.LoadMessagesSince] must be called first.
func (c *Client) Connect(ctx context.Context, onMessage func(context.Context, types.Message) error, onReaction func(context.Context, types.Reaction) error) {
	defer c.wa.Disconnect()

	if err := c.startHandling(ctx, onMessage, onReaction); err != nil {
		log.Error().Msgf("handling missed WhatsApp messages and reactions: %s", err)
		return
	}
	select {
	case <-ctx.Done():
	case err := <-c.stopped:
		log.Error().Msgf("WhatsApp ended the session: %s", err)
	}
}

// startHandling passes on any messages and reactions that haven't been handled yet, then sets the
// handlers for new ones.
func (c *Client) startHandling(ctx context.Context, onMessage func(context.Context, types.Message) error, onReaction func(context.Context, types.Reaction) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, msg := range append(c.missed, c.old...) {
		if err := onMessage(ctx, msg); err != nil {
			return err
		}
	}
	// These come last, as a message must be saved before it can be marked as reacted to.
	for _, reaction := range c.missedReactions {
		if err := onReaction(ctx, reaction); err != nil {
			return err
		}
	}
	c.missed, c.old, c.missedReactions = nil, nil, nil
	c.handleMsg, c.handleReaction = onMessage, onReaction
	return nil
}

func (c *Client) handleEvent(ctx context.Context, event any) error {
	switch event := event.(type) {
	case *events.Message:
		if event.IsEdit {
			return nil
		}
		if reaction := event.Message.GetReactionMessage(); reaction != nil {
			return c.handleReactionMessage(ctx, event.Info, reaction)
		}
		return c.handleMessage(ctx, event.Info, toContent(event.Message))
	case *events.UndecryptableMessage:
		if event.DecryptFailMode == events.DecryptFailHide {
			return nil // not a message the user would see, such as a reaction.
		}
		return c.handleMessage(ctx, event.Info, "[unreadable]")
	case *events.HistorySync:
		return c.handleOldChats(ctx, event.Data)
	case *events.OfflineSyncCompleted:
		select {
		case c.caughtUp <- struct{}{}:
		default: // already caught up once.
		}
	case events.PermanentDisconnect:
		select {
		case c.stopped <- errors.New(event.PermanentDisconnectDescription()):
		default: // already stopped.
		}
	}
	return nil
}
