// Package types contains types shared between packages.
package types

import "time"

// Thread is a chat, either a direct message or a group.
type Thread struct {
	ID string
}

// Participant is someone who has sent a message in a thread.
type Participant struct {
	ID   string
	Name string
}

// Message is a message sent in a chat.
type Message struct {
	ID         string
	ThreadID   string
	SenderID   string
	SenderName string
	Content    string // text, or a placeholder such as "[photo]"
	SentAt     time.Time
}

// Alert marks a thread that is overdue a reply.
type Alert struct {
	ThreadID                     string
	OldestMissedMessageTimestamp time.Time
	NotifiedAtTimestamp          time.Time // when the last reminder was sent, zero if none
	NotifiedCount                int       // number of reminders sent
}
