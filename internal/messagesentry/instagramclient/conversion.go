package instagramclient

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"

	"go.mau.fi/mautrix-meta/pkg/instameow/slidetypes"
)

func toMessage(msg *slidetypes.Message, threadID string, ownID int64) types.Message {
	senderName := "unknown"
	if msg.Sender != nil {
		senderName = msg.Sender.Name
	}
	return types.Message{
		App:        types.Instagram,
		ID:         msg.ID,
		ThreadID:   threadID,
		SenderID:   toSenderID(msg.SenderFBID, ownID),
		SenderName: senderName,
		Content:    cmp.Or(msg.TextBody, "["+msg.ContentType+"]"),
		SentAt:     msg.TimestampMS.Time,
		ReactedTo: slices.ContainsFunc(msg.Reactions, func(reaction *slidetypes.Reaction) bool {
			return reaction.SenderFBID == ownID
		}),
	}
}

func toReaction(event *slidetypes.CreateReactionEvent, ownID int64) types.Reaction {
	return types.Reaction{
		App:       types.Instagram,
		MessageID: event.MessageID,
		SenderID:  toSenderID(event.Reaction.SenderFBID, ownID),
	}
}

// toSenderID converts an Instagram user ID to a sender ID, which is [types.OwnID] for the user.
func toSenderID(userID, ownID int64) string {
	if userID == ownID {
		return types.OwnID
	}
	return strconv.FormatInt(userID, 10)
}
