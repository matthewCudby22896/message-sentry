package instagramclient

import (
	"cmp"
	"strconv"

	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"

	"go.mau.fi/mautrix-meta/pkg/instameow/slidetypes"
)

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

	// These are the same ID, but the first is sometimes empty.
	threadID := cmp.Or(delta.ThreadIGID, e.Message.ThreadFBID)
	return toMessage(e.Message, threadID), true
}

func toMessage(msg *slidetypes.Message, threadID string) types.Message {
	senderName := "unknown"
	if msg.Sender != nil {
		senderName = msg.Sender.Name
	}
	return types.Message{
		ID:         msg.ID,
		ThreadID:   threadID,
		SenderID:   strconv.FormatInt(msg.SenderFBID, 10),
		SenderName: senderName,
		Content:    cmp.Or(msg.TextBody, "["+msg.ContentType+"]"),
		SentAt:     msg.TimestampMS.Time,
	}
}
