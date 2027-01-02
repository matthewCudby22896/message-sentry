package instagramclient

import (
	"cmp"
	"strconv"

	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"

	"go.mau.fi/mautrix-meta/pkg/instameow/slidetypes"
	"go.mau.fi/util/ptr"
)

func toMessage(msg *slidetypes.Message, threadID string, ownID int64) types.Message {
	thread := types.NewThread(types.Instagram, threadID)
	return types.Message{
		App:         thread.App,
		ID:          msg.ID,
		ThreadID:    thread.ID,
		AppThreadID: thread.AppThreadID,
		SenderID:    toSenderID(msg.SenderFBID, ownID),
		SenderName:  cmp.Or(ptr.Val(msg.Sender).Name, "unknown"),
		Content:     cmp.Or(msg.TextBody, "["+msg.ContentType+"]"),
		SentAt:      msg.TimestampMS.Time,
	}
}

func toReaction(messageID string, reaction *slidetypes.Reaction, ownID int64) types.Reaction {
	return types.Reaction{
		App:       types.Instagram,
		MessageID: messageID,
		SenderID:  toSenderID(reaction.SenderFBID, ownID),
	}
}

// toSenderID converts an Instagram user ID to a sender ID, which is [types.OwnID] for the user.
func toSenderID(userID, ownID int64) string {
	if userID == ownID {
		return types.OwnID
	}
	return strconv.FormatInt(userID, 10)
}
