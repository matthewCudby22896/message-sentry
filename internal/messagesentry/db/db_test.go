package db_test

import (
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/db"
	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"
)

func TestGetLastUserResponseTime(t *testing.T) {
	sam := types.Thread{App: types.Instagram, ID: "sam"}
	alex := types.Thread{App: types.Instagram, ID: "alex"}
	samOnWhatsApp := types.Thread{App: types.WhatsApp, ID: "sam"}

	testCases := []struct {
		name     string
		messages []testMessage // in the order they're saved.
		want     time.Time     // for Sam's Instagram chat.
	}{
		{
			name:     "NoResponseReturnsZeroTime",
			messages: []testMessage{newMessage(sam, "sam", at(0))},
			want:     time.Time{},
		},
		{
			name: "ReplyNewerThanReaction",
			messages: []testMessage{
				newMessage(sam, "sam", at(0), withReaction),
				newMessage(sam, types.OwnID, at(5)),
			},
			want: at(5),
		},
		{
			name: "ReactionNewerThanReply",
			messages: []testMessage{
				newMessage(sam, types.OwnID, at(0)),
				newMessage(sam, "sam", at(5), withReaction),
			},
			want: at(5),
		},
		{
			name: "ReactionDoesNotCoverNewerMessages",
			messages: []testMessage{
				newMessage(sam, "sam", at(0)),
				newMessage(sam, "sam", at(5), withReaction),
				newMessage(sam, "sam", at(10)),
			},
			want: at(5),
		},
		{
			name: "MessagesSavedOutOfOrder",
			messages: []testMessage{
				newMessage(sam, types.OwnID, at(10)),
				newMessage(sam, types.OwnID, at(0)),
			},
			want: at(10),
		},
		{
			name: "ChatIsolation",
			messages: []testMessage{
				newMessage(sam, "sam", at(0)),
				newMessage(alex, types.OwnID, at(5)),
				newMessage(alex, "alex", at(10), withReaction),
			},
			want: time.Time{},
		},
		{
			name: "AppIsolation",
			messages: []testMessage{
				newMessage(sam, "sam", at(0)),
				newMessage(samOnWhatsApp, types.OwnID, at(5)),
				newMessage(samOnWhatsApp, "sam", at(10), withReaction),
			},
			want: time.Time{},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			testDB := openTestDB(t)
			saveMessages(t, testDB, tc.messages)

			got, err := testDB.GetLastUserResponseTime(t.Context(), sam)

			require.NoError(t, err)
			assert.WithinDuration(t, tc.want, got, 0) // unlike Equal, this ignores time zones.
		})
	}
}

// openTestDB opens a new database, which is deleted when the test ends.
func openTestDB(t *testing.T) *db.DB {
	t.Helper()
	testDB, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, testDB.Close()) })
	return testDB
}

type testMessage struct {
	types.Message
	reactedTo bool
}

// saveMessages saves messages, the threads they belong to and the user's reactions to them, giving
// each message a unique ID.
func saveMessages(t *testing.T, testDB *db.DB, messages []testMessage) {
	t.Helper()
	for i, msg := range messages {
		msg.ID = strconv.Itoa(i) // a message with a repeated ID wouldn't be saved.
		require.NoError(t, testDB.InsertThread(t.Context(), types.Thread{App: msg.App, ID: msg.ThreadID}))
		require.NoError(t, testDB.InsertMessage(t.Context(), msg.Message))
		if msg.reactedTo {
			require.NoError(t, testDB.MarkReactedTo(t.Context(), msg.App, msg.ID))
		}
	}
}

type messageOption func(*testMessage)

func newMessage(thread types.Thread, senderID string, sentAt time.Time, opts ...messageOption) testMessage {
	msg := testMessage{Message: types.Message{App: thread.App, ThreadID: thread.ID, SenderID: senderID, SentAt: sentAt}}
	for _, opt := range opts {
		opt(&msg)
	}
	return msg
}

func withReaction(msg *testMessage) {
	msg.reactedTo = true
}

// at returns the time a number of minutes after 10:00 on a fixed day.
func at(minutes int) time.Time {
	return time.Date(2026, time.January, 1, 10, minutes, 0, 0, time.UTC)
}
