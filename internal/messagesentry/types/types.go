// Package types contains types shared between packages.
package types

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrNotFound is returned when something isn't in the database.
var ErrNotFound = errors.New("not found")

// ErrAuthentication is returned when an app won't sign us in.
var ErrAuthentication = errors.New("authentication failed")

// OwnID is the sender ID of the user's own messages, whichever app they're from.
const OwnID = "me"

// App is the app a chat is from.
type App string

const (
	Instagram App = "Instagram"
	WhatsApp  App = "WhatsApp"
)

// threadNamespace is used to derive thread IDs. It must never change, as every thread would get a new ID.
var threadNamespace = uuid.MustParse("99936512-5a1c-4d87-9a11-1aaacb23f0e2")

// Thread is a chat, either a direct message or a group. Create one with [NewThread].
type Thread struct {
	ID          string // UUID derived from App and AppThreadID
	App         App
	AppThreadID string // the app's own ID for the chat
}

// NewThread returns a thread with its ID filled in, which is always the same for the same app and appThreadID.
func NewThread(app App, appThreadID string) Thread {
	id := uuid.NewSHA1(threadNamespace, []byte(string(app)+":"+appThreadID))
	return Thread{ID: id.String(), App: app, AppThreadID: appThreadID}
}

// Message is a message sent in a chat.
type Message struct {
	App         App
	ID          string // unique within the app
	ThreadID    string // the thread's ID in the database, see [NewThread]
	AppThreadID string // the app's own ID for the chat
	SenderID    string // OwnID if sent by the user
	SenderName  string
	Content     string // text, or a placeholder such as "[photo]"
	SentAt      time.Time
}

// Reaction is a reaction to a message.
type Reaction struct {
	App       App
	MessageID string
	SenderID  string // OwnID if made by the user
}

// Alert marks a thread that is overdue a reply.
type Alert struct {
	MissedMessageTime time.Time
	ThreadID          string
	LastAlertTime     time.Time
	NextAlertTime     time.Time
	NotifiedCount     int // number of reminders sent
}
