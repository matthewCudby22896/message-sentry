package whatsappclient

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	watypes "go.mau.fi/whatsmeow/types"
)

// handleMessage converts a new message and passes it on, ignoring it if content is empty or it isn't
// from a one-to-one chat.
func (c *Client) handleMessage(ctx context.Context, info watypes.MessageInfo, content string) error {
	if content == "" || !isDirectChat(info.Chat) {
		return nil
	}
	msg, err := c.toMessage(ctx, info, content, "")
	if err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handleMsg == nil {
		c.missed = append(c.missed, msg)
		return nil
	}
	return c.handleMsg(ctx, msg)
}

// handleReactionMessage converts a new reaction and passes it on, ignoring it if it's a removal or it
// isn't from a one-to-one chat.
func (c *Client) handleReactionMessage(ctx context.Context, info watypes.MessageInfo, msg *waE2E.ReactionMessage) error {
	if msg.GetText() == "" || !isDirectChat(info.Chat) {
		return nil
	}
	reaction := toReaction(info, msg)

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handleReaction == nil {
		c.missedReactions = append(c.missedReactions, reaction)
		return nil
	}
	return c.handleReaction(ctx, reaction)
}

// handleOldChats converts the messages in a batch of old chats and passes them on.
func (c *Client) handleOldChats(ctx context.Context, batch *waHistorySync.HistorySync) error {
	// The library saves these too, but in the background, and toMessage needs them now.
	for _, mapping := range batch.GetPhoneNumberToLidMappings() {
		c.saveIDPair(ctx, mapping.GetPnJID(), mapping.GetLidJID())
	}

	var messages []types.Message
	for _, chat := range batch.GetConversations() {
		chatID, err := watypes.ParseJID(chat.GetID())
		if err != nil {
			return fmt.Errorf("parsing chat ID: %w", err)
		}
		if !isDirectChat(chatID) {
			continue
		}
		c.saveIDPair(ctx, chat.GetPnJID(), chat.GetID())
		c.saveIDPair(ctx, chat.GetID(), chat.GetLidJID())

		for _, item := range chat.GetMessages() {
			event, err := c.wa.ParseWebMessage(chatID, item.GetMessage())
			if err != nil {
				log.Warn().Msgf("skipping old WhatsApp message: %s", err)
				continue
			}
			content := toContent(event.Message)
			if content == "" || event.IsEdit {
				continue
			}
			msg, err := c.toMessage(ctx, event.Info, content, cmp.Or(chat.GetDisplayName(), chat.GetName()))
			if err != nil {
				return err
			}
			msg.ReactedTo = slices.ContainsFunc(item.GetMessage().GetReactions(), func(reaction *waWeb.Reaction) bool {
				return reaction.GetKey().GetFromMe() && reaction.GetText() != ""
			})
			messages = append(messages, msg)
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastOldChats = time.Now()
	for _, msg := range messages {
		if msg.SentAt.Before(c.oldSince) {
			continue
		}
		if c.handleMsg == nil {
			c.old = append(c.old, msg)
			continue
		}
		if err := c.handleMsg(ctx, msg); err != nil {
			return err
		}
	}
	return nil
}

// saveIDPair saves that a phone number and hidden ID are the same person, doing nothing if they
// aren't one of each.
func (c *Client) saveIDPair(ctx context.Context, phoneNumber, hiddenID string) {
	pn, pnErr := watypes.ParseJID(phoneNumber)
	lid, lidErr := watypes.ParseJID(hiddenID)
	if pnErr == nil && lidErr == nil {
		c.wa.StoreLIDPNMapping(ctx, pn, lid)
	}
}

// toMessage converts a message from a one-to-one chat. chatName is used if the sender's name is unknown.
func (c *Client) toMessage(ctx context.Context, info watypes.MessageInfo, content, chatName string) (types.Message, error) {
	// The same person can appear under a phone number or a hidden ID, so use the number if it's known.
	chatID := info.Chat.ToNonAD()
	if chatID.Server == watypes.HiddenUserServer {
		number, err := c.wa.Store.LIDs.GetPNForLID(ctx, chatID)
		if err != nil {
			return types.Message{}, fmt.Errorf("getting phone number: %w", err)
		}
		if !number.IsEmpty() {
			chatID = number.ToNonAD()
		}
	}

	msg := types.Message{
		App:      types.WhatsApp,
		ID:       info.ID,
		ThreadID: chatID.String(),
		Content:  content,
		SentAt:   info.Timestamp,
	}
	if info.IsFromMe {
		msg.SenderID, msg.SenderName = types.OwnID, cmp.Or(info.PushName, "me")
		return msg, nil
	}
	contact, err := c.wa.Store.Contacts.GetContact(ctx, chatID)
	if err != nil {
		return types.Message{}, fmt.Errorf("getting contact: %w", err)
	}
	msg.SenderID = msg.ThreadID
	msg.SenderName = cmp.Or(contact.FullName, info.PushName, contact.PushName, contact.BusinessName, chatName, chatID.User)
	return msg, nil
}

func toReaction(info watypes.MessageInfo, msg *waE2E.ReactionMessage) types.Reaction {
	senderID := info.Sender.ToNonAD().String()
	if info.IsFromMe {
		senderID = types.OwnID
	}
	return types.Reaction{App: types.WhatsApp, MessageID: msg.GetKey().GetID(), SenderID: senderID}
}

// isDirectChat reports whether a chat is with one other person, who can be replied to.
func isDirectChat(chat watypes.JID) bool {
	isPerson := chat.Server == watypes.DefaultUserServer || chat.Server == watypes.HiddenUserServer
	return isPerson && !chat.IsBot() && chat.ToNonAD() != watypes.PSAJID // WhatsApp's own announcements.
}

// notMessages are the fields of [waE2E.Message] that don't appear as a new message in a chat.
var notMessages = map[protoreflect.Name]bool{
	"messageContextInfo":           true,
	"senderKeyDistributionMessage": true,
	"protocolMessage":              true, // deletions and settings.
	"reactionMessage":              true,
	"encReactionMessage":           true,
	"pollUpdateMessage":            true, // votes.
	"encEventResponseMessage":      true,
	"keepInChatMessage":            true,
	"pinInChatMessage":             true,
	"editedMessage":                true,
	"secretEncryptedMessage":       true, // edits.
	"scheduledCallEditMessage":     true,
	"stickerSyncRmrMessage":        true,
	"limitSharingMessage":          true,
	"messageHistoryBundle":         true,
	"messageHistoryNotice":         true,
	"rootSecretDistributeMessage":  true,
	"groupRootKeyShare":            true,
}

// toContent returns a message's text, or a placeholder such as "[image]". It returns "" if it isn't
// something that appears as a new message, such as a reaction.
func toContent(msg *waE2E.Message) string {
	text := cmp.Or(
		msg.GetConversation(),
		msg.GetExtendedTextMessage().GetText(),
		msg.GetImageMessage().GetCaption(),
		msg.GetVideoMessage().GetCaption(),
		msg.GetDocumentMessage().GetCaption(),
	)
	if text != "" {
		return text
	}

	placeholder := ""
	msg.ProtoReflect().Range(func(field protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
		if notMessages[field.Name()] {
			return true
		}
		placeholder = "[" + strings.TrimSuffix(string(field.Name()), "Message") + "]"
		return false
	})
	return placeholder
}
