package whatsappclient

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"

	"go.mau.fi/whatsmeow/proto/waE2E"
	watypes "go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// toMessage converts a message from a one-to-one chat. chatName is used if the sender's name is unknown.
func (c *Client) toMessage(ctx context.Context, info watypes.MessageInfo, content, chatName string) (types.Message, error) {
	threadID, err := c.toThreadID(ctx, info.Chat)
	if err != nil {
		return types.Message{}, err
	}

	thread := types.NewThread(types.WhatsApp, threadID.String())
	msg := types.Message{
		App:         thread.App,
		ID:          info.ID,
		ThreadID:    thread.ID,
		AppThreadID: thread.AppThreadID,
		Content:     content,
		SentAt:      info.Timestamp,
	}
	if info.IsFromMe {
		msg.SenderID, msg.SenderName = types.OwnID, cmp.Or(info.PushName, "me")
		return msg, nil
	}
	contact, err := c.wa.Store.Contacts.GetContact(ctx, threadID)
	if err != nil {
		return types.Message{}, fmt.Errorf("getting contact: %w", err)
	}
	msg.SenderID = msg.AppThreadID
	msg.SenderName = cmp.Or(contact.FullName, info.PushName, contact.PushName, contact.BusinessName, chatName, threadID.User)
	return msg, nil
}

// toReaction converts a reaction in a one-to-one chat, where anyone but the user is the other person.
func (c *Client) toReaction(ctx context.Context, chat watypes.JID, messageID string, fromMe bool) (types.Reaction, error) {
	reaction := types.Reaction{App: types.WhatsApp, MessageID: messageID, SenderID: types.OwnID}
	if fromMe {
		return reaction, nil
	}
	threadID, err := c.toThreadID(ctx, chat)
	if err != nil {
		return types.Reaction{}, err
	}
	reaction.SenderID = threadID.String()
	return reaction, nil
}

// toMessageID returns the ID to save a message under. The HD copy of a photo or video, and the video in a
// motion photo, are sent as extra messages, so they get the original's ID to count as the same message.
func toMessageID(event *events.Message) string {
	association := event.Message.GetMessageContextInfo().GetMessageAssociation()
	kind := association.GetAssociationType()
	if kind == waE2E.MessageAssociation_MOTION_PHOTO || strings.HasSuffix(kind.String(), "_DUAL_UPLOAD") {
		return cmp.Or(association.GetParentMessageKey().GetID(), event.Info.ID)
	}
	return event.Info.ID
}

// toThreadID returns WhatsApp's own ID for a one-to-one chat. The same person can appear under a phone
// number or a hidden ID, so it uses the number if it's known.
func (c *Client) toThreadID(ctx context.Context, chat watypes.JID) (watypes.JID, error) {
	chat = chat.ToNonAD()
	if chat.Server != watypes.HiddenUserServer {
		return chat, nil
	}
	number, err := c.wa.Store.LIDs.GetPNForLID(ctx, chat)
	if err != nil {
		return watypes.JID{}, fmt.Errorf("getting phone number: %w", err)
	}
	if number.IsEmpty() {
		return chat, nil
	}
	return number.ToNonAD(), nil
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
