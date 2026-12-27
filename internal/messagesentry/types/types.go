// Package types contains types shared between packages.
package types

import (
	"errors"
	"time"
)

// ErrNotFound is returned when something isn't in the database.
var ErrNotFound = errors.New("not found")

// OwnID is the sender ID of the user's own messages, whichever app they're from.
const OwnID = "me"

// App is the app a chat is from.
type App string

const (
	Instagram App = "Instagram"
	WhatsApp  App = "WhatsApp"
)

// Thread is a chat, either a direct message or a group.
type Thread struct {
	App App
	ID  string // unique within the app
}

// Participant is someone who has sent a message in a thread.
type Participant struct {
	ID   string
	Name string
}

// Message is a message sent in a chat.
type Message struct {
	App        App
	ID         string // unique within the app
	ThreadID   string
	SenderID   string // OwnID if sent by the user
	SenderName string
	Content    string // text, or a placeholder such as "[photo]"
	SentAt     time.Time
	ReactedTo  bool // whether the user has reacted to it
}

// Reaction is a reaction to a message.
type Reaction struct {
	App       App
	MessageID string
	SenderID  string // OwnID if made by the user
}

// Alert marks a thread that is overdue a reply.
type Alert struct {
	App                          App
	ThreadID                     string
	OldestMissedMessageTimestamp time.Time
	NotifiedAtTimestamp          time.Time // when the last reminder was sent, zero if none
	NotifiedCount                int       // number of reminders sent
}
