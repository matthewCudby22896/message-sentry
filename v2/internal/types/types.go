// Package types contains types shared between packages.
package types

import "time"

// Thread is a chat, either a direct message or a group.
type Thread struct {
	ID string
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
