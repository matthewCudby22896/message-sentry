package instagramclient

import (
	"cmp"
	"strconv"

	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"

	"go.mau.fi/mautrix-meta/pkg/instameow/slidetypes"
)

// clientEventToMessage converts a new message event to a [types.Message]. It returns false for
// all other events.
func clientEventToMessage(event slidetypes.ClientEvent, ownID int64) (types.Message, bool) {
	delta, ok := event.(*slidetypes.Delta)
	if !ok {
		return types.Message{}, false
	}
	e, ok := delta.Data.(*slidetypes.NewMessageEvent)
	if !ok || e.Message == nil {
		return types.Message{}, false
	}

	// These are the same ID, but the first is sometimes empty.
	threadID := cmp.Or(delta.ThreadIGID, e.Message.ThreadFBID)
	return toMessage(e.Message, threadID, ownID), true
}

func toMessage(msg *slidetypes.Message, threadID string, ownID int64) types.Message {
	senderID := strconv.FormatInt(msg.SenderFBID, 10)
	if msg.SenderFBID == ownID {
		senderID = types.OwnID
	}
	senderName := "unknown"
	if msg.Sender != nil {
		senderName = msg.Sender.Name
	}
	return types.Message{
		App:        types.Instagram,
		ID:         msg.ID,
		ThreadID:   threadID,
		SenderID:   senderID,
		SenderName: senderName,
		Content:    cmp.Or(msg.TextBody, "["+msg.ContentType+"]"),
		SentAt:     msg.TimestampMS.Time,
	}
}
