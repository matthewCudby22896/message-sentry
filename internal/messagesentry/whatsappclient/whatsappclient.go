// Package whatsappclient provides a WhatsApp client that joins the user's account as a linked device.
// It only reads messages, and never sends any.
package whatsappclient

import (
	"cmp"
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
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/store/sqlstore"
	watypes "go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

const (
	missedEventsTimeout = 5 * time.Minute  // how long to wait for WhatsApp to send missed events
	oldChatsQuietPeriod = 1 * time.Minute  // once linked, old chats are complete if none arrive for this long
	contactsTimeout     = 30 * time.Second // once linked, how long old chats wait for the user's contacts
)

type Client struct {
	wa       *whatsmeow.Client
	sessions *sqlstore.Container
	since    time.Time     // ignore messages from old chats sent before this, set by Link
	caughtUp chan struct{} // receives a value once missed events have been sent
	stopped  chan error    // receives an error if WhatsApp ends the session

	contactsReady     chan struct{} // closed once the user's contacts have loaded, or we give up on them
	markContactsReady func()        // closes contactsReady, and can be called more than once

	mu             sync.Mutex // guards the fields below
	handleMsg      func(context.Context, types.Message) error
	handleReaction func(context.Context, types.Reaction) error
	messages       []types.Message  // held until handleMsg is set
	reactions      []types.Reaction // held until handleReaction is set
	lastOldChats   time.Time        // when old chats last arrived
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
		sessions: sessions,
		caughtUp: make(chan struct{}, 1),
		stopped:  make(chan error, 1),

		contactsReady: make(chan struct{}),
	}
	c.markContactsReady = sync.OnceFunc(func() { close(c.contactsReady) })
	if device.ID != nil {
		c.markContactsReady() // they're only sent in full when the account is linked.
	}
	// Only acknowledge a message once it's been handled, so that it's sent again if saving it fails.
	// Before [Client.Connect] is called, it's acknowledged once it's held.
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

// Link links the account if it isn't already, and returns the messages from old chats sent at or
// after since, any new messages that arrive meanwhile, and the reactions to them. If it's already
// linked, it returns nothing. It returns [types.ErrAuthentication] if no QR code is scanned in time. The
// connection it makes closes for good if ctx is cancelled.
func (c *Client) Link(ctx context.Context, since time.Time) ([]types.Message, []types.Reaction, error) {
	c.since = since
	if c.wa.Store.ID != nil {
		return nil, nil, nil
	}

	codes, err := c.wa.GetQRChannel(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("getting QR codes: %w", err)
	}
	if err := c.wa.ConnectContext(ctx); err != nil {
		return nil, nil, fmt.Errorf("connecting: %w", err)
	}
	if err := showQRCodes(codes); err != nil {
		c.wa.Disconnect()
		return nil, nil, fmt.Errorf("%w: linking account: %w", types.ErrAuthentication, err)
	}

	c.restartQuietPeriod() // none may have arrived yet, so start the wait from now.
	if err := c.waitForOldChats(ctx); err != nil {
		return nil, nil, fmt.Errorf("waiting for old chats: %w", err)
	}
	messages, reactions := c.takeHeld()
	return messages, reactions, nil
}

// CatchUp returns the messages and reactions missed while disconnected, and any from old chats that
// arrived too late for [Client.Link], which must be called first. It ignores since, as WhatsApp only
// sends what was missed. The connection it makes closes for good if ctx is cancelled.
func (c *Client) CatchUp(ctx context.Context, _ time.Time) ([]types.Message, []types.Reaction, error) {
	// It's already connected if the account has just been linked.
	if err := c.wa.ConnectContext(ctx); err != nil && !errors.Is(err, whatsmeow.ErrAlreadyConnected) {
		return nil, nil, fmt.Errorf("connecting: %w", err)
	}
	select {
	case <-c.caughtUp:
	case err := <-c.stopped:
		return nil, nil, err
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	case <-time.After(missedEventsTimeout):
		// WhatsApp won't resend what we've received so far, so keep it. The rest will go to Connect.
		log.Warn().Msg("timed out waiting for missed WhatsApp messages")
	}
	messages, reactions := c.takeHeld()
	return messages, reactions, nil
}

// Connect passes each new message to onMessage, and each new reaction to onReaction. It reconnects if
// the connection drops, and blocks until ctx is cancelled or WhatsApp ends the session. It always
// returns an error. [Client.CatchUp] must be called first.
func (c *Client) Connect(ctx context.Context, onMessage func(context.Context, types.Message) error, onReaction func(context.Context, types.Reaction) error) error {
	defer c.wa.Disconnect()

	if err := c.startHandling(ctx, onMessage, onReaction); err != nil {
		return fmt.Errorf("handling held messages and reactions: %w", err)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-c.stopped:
		return fmt.Errorf("session ended: %w", err)
	}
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

// restartQuietPeriod makes waitForOldChats wait for another full quiet period.
func (c *Client) restartQuietPeriod() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastOldChats = time.Now()
}

// waitForContacts waits for the user's contacts to load, as old chats don't include the names of the
// people in them. It gives up after a while, as numbers are better than no messages.
func (c *Client) waitForContacts() {
	select {
	case <-c.contactsReady:
	case <-time.After(contactsTimeout):
		log.Warn().Msg("WhatsApp contacts haven't loaded, so some names may be missing")
		c.markContactsReady() // don't make every batch wait.
	}
}

// takeHeld returns the messages and reactions held so far, and stops holding them.
func (c *Client) takeHeld() ([]types.Message, []types.Reaction) {
	c.mu.Lock()
	defer c.mu.Unlock()
	messages, reactions := c.messages, c.reactions
	c.messages, c.reactions = nil, nil
	return messages, reactions
}

// startHandling passes on any messages and reactions still held, then sets the handlers for new ones.
func (c *Client) startHandling(ctx context.Context, onMessage func(context.Context, types.Message) error, onReaction func(context.Context, types.Reaction) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, msg := range c.messages {
		if err := onMessage(ctx, msg); err != nil {
			return err
		}
	}
	// These come last, as a message must be saved before its reactions.
	for _, reaction := range c.reactions {
		if err := onReaction(ctx, reaction); err != nil {
			return err
		}
	}
	c.messages, c.reactions = nil, nil
	c.handleMsg, c.handleReaction = onMessage, onReaction
	return nil
}

// deliverMessage passes on a message, or holds it if [Client.Connect] hasn't been called yet.
func (c *Client) deliverMessage(ctx context.Context, msg types.Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handleMsg == nil {
		c.messages = append(c.messages, msg)
		return nil
	}
	return c.handleMsg(ctx, msg)
}

// deliverReaction passes on a reaction, or holds it if [Client.Connect] hasn't been called yet.
func (c *Client) deliverReaction(ctx context.Context, reaction types.Reaction) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handleReaction == nil {
		c.reactions = append(c.reactions, reaction)
		return nil
	}
	return c.handleReaction(ctx, reaction)
}

func (c *Client) handleEvent(ctx context.Context, event any) error {
	switch event := event.(type) {
	case *events.Message:
		if event.IsEdit {
			return nil
		}
		if reaction := event.Message.GetReactionMessage(); reaction != nil {
			return c.handleNewReaction(ctx, event.Info, reaction.GetKey().GetID(), reaction.GetText())
		}
		event.Info.ID = toMessageID(event)
		return c.handleNewMessage(ctx, event.Info, toContent(event.Message))
	case *events.UndecryptableMessage:
		if event.DecryptFailMode == events.DecryptFailHide {
			return nil // not a message the user would see, such as a reaction.
		}
		return c.handleNewMessage(ctx, event.Info, "[unreadable]")
	case *events.HistorySync:
		c.handleOldChats(ctx, event.Data)
	case *events.AppStateSyncComplete:
		if event.Name == appstate.WAPatchCriticalUnblockLow { // the user's contacts.
			c.markContactsReady()
		}
	case *events.OfflineSyncCompleted:
		select {
		case c.caughtUp <- struct{}{}:
		default: // the last value hasn't been read yet.
		}
	case events.PermanentDisconnect:
		if _, ok := event.(*events.LoggedOut); ok {
			if err := c.deleteSession(ctx); err != nil {
				log.Error().Msgf("deleting WhatsApp session: %s", err)
			}
		}
		select {
		case c.stopped <- errors.New(event.PermanentDisconnectDescription()):
		default: // already stopped.
		}
	}
	return nil
}

// deleteSession deletes the saved session, so that the account is linked again next time. The library
// does this too, but the program could stop before it's finished.
func (c *Client) deleteSession(ctx context.Context) error {
	devices, err := c.sessions.GetAllDevices(ctx)
	if err != nil {
		return err
	}
	for _, device := range devices {
		if err := c.sessions.DeleteDevice(ctx, device); err != nil {
			return err
		}
	}
	return nil
}

// handleNewMessage converts and delivers a message, ignoring it if content is empty, it isn't from a
// one-to-one chat, or it's an answer from Meta AI in someone else's chat.
func (c *Client) handleNewMessage(ctx context.Context, info watypes.MessageInfo, content string) error {
	if info.IsIncomingBroadcast() && !info.IsFromMe {
		info.Chat = info.Sender.ToNonAD() // it appears in the sender's chat, not the list's.
	}
	if content == "" || !isDirectChat(info.Chat) || info.Sender.IsBot() {
		return nil
	}
	msg, err := c.toMessage(ctx, info, content, "")
	if err != nil {
		return err
	}
	return c.deliverMessage(ctx, msg)
}

// handleNewReaction converts and delivers a reaction, ignoring it if it's been removed (so has no
// emoji) or it isn't from a one-to-one chat.
func (c *Client) handleNewReaction(ctx context.Context, info watypes.MessageInfo, messageID, emoji string) error {
	if emoji == "" || !isDirectChat(info.Chat) {
		return nil
	}
	reaction, err := c.toReaction(ctx, info.Chat, messageID, info.IsFromMe)
	if err != nil {
		return err
	}
	return c.deliverReaction(ctx, reaction)
}

// handleOldChats converts and delivers the messages in a batch of old chats, and the reactions to them.
// It skips any chat that fails, as WhatsApp won't send the batch again.
func (c *Client) handleOldChats(ctx context.Context, batch *waHistorySync.HistorySync) {
	// This can take longer than what's left of the quiet period, so restart it before and after.
	c.restartQuietPeriod()
	defer c.restartQuietPeriod()
	c.waitForContacts()

	// The library saves these too, but in the background, and toThreadID needs them now.
	for _, mapping := range batch.GetPhoneNumberToLidMappings() {
		c.saveIDPair(ctx, mapping.GetPnJID(), mapping.GetLidJID())
	}

	for _, chat := range batch.GetConversations() {
		if err := c.handleOldChat(ctx, chat); err != nil {
			log.Error().Msgf("skipping old WhatsApp chat: %s", err)
		}
	}
}

func (c *Client) handleOldChat(ctx context.Context, chat *waHistorySync.Conversation) error {
	chatID, err := watypes.ParseJID(chat.GetID())
	if err != nil {
		return fmt.Errorf("parsing chat ID: %w", err)
	}
	if !isDirectChat(chatID) {
		return nil
	}
	c.saveIDPair(ctx, chat.GetPnJID(), chat.GetID())
	c.saveIDPair(ctx, chat.GetID(), chat.GetLidJID())

	for _, item := range chat.GetMessages() {
		event, err := c.wa.ParseWebMessage(chatID, item.GetMessage())
		if err != nil {
			log.Warn().Msgf("skipping old WhatsApp message: %s", err)
			continue
		}
		// Unlike a live edit, an edited message may be the only copy we're sent. It has the original's ID.
		event.Info.ID = toMessageID(event)
		content := toContent(event.Message)
		if content == "" || event.Info.Timestamp.Before(c.since) {
			continue
		}
		msg, err := c.toMessage(ctx, event.Info, content, cmp.Or(chat.GetDisplayName(), chat.GetName()))
		if err != nil {
			return err
		}
		if err := c.deliverMessage(ctx, msg); err != nil {
			return err
		}

		for _, attached := range item.GetMessage().GetReactions() {
			if attached.GetText() == "" {
				continue // it's been removed.
			}
			reaction, err := c.toReaction(ctx, chatID, msg.ID, attached.GetKey().GetFromMe())
			if err != nil {
				return err
			}
			if err := c.deliverReaction(ctx, reaction); err != nil {
				return err
			}
		}
	}
	return nil
}

// saveIDPair saves that a phone number and hidden ID are the same person, doing nothing if they
// aren't one of each.
func (c *Client) saveIDPair(ctx context.Context, phoneNumber, hiddenID string) {
	pn, pnErr := watypes.ParseJID(phoneNumber)
	lid, lidErr := watypes.ParseJID(hiddenID)
	if pn.Server == watypes.LegacyUserServer {
		pn.Server = watypes.DefaultUserServer
	}
	if pnErr == nil && lidErr == nil {
		c.wa.StoreLIDPNMapping(ctx, pn, lid)
	}
}
