// Package db stores messages in a SQLite database.
package db

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"time"

	_ "github.com/mattn/go-sqlite3" // registers the "sqlite3" driver.

	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"
)

//go:embed schema.sql
var schema string

// DB is a connection to the message database.
type DB struct {
	conn *sql.DB
}

// Open opens the database at path, creating the file and its tables if they don't exist.
func Open(path string) (*DB, error) {
	conn, err := sql.Open("sqlite3", path+"?_foreign_keys=on")
	if err != nil {
		return nil, err
	}
	if _, err := conn.Exec(schema); err != nil {
		conn.Close()
		return nil, fmt.Errorf("running migration: %w", err)
	}
	return &DB{conn}, nil
}

// Close closes the database.
func (db *DB) Close() error {
	return db.conn.Close()
}

// InsertThread saves a thread, doing nothing if it's already saved.
func (db *DB) InsertThread(ctx context.Context, thread types.Thread) error {
	_, err := db.conn.ExecContext(ctx, `INSERT INTO threads (id) VALUES (?) ON CONFLICT (id) DO NOTHING`, thread.ID)
	if err != nil {
		return fmt.Errorf("inserting thread %s: %w", thread.ID, err)
	}
	return nil
}

// InsertMessage saves a message, doing nothing if it's already saved. Its thread must be saved first.
func (db *DB) InsertMessage(ctx context.Context, msg types.Message) error {
	_, err := db.conn.ExecContext(ctx, `
		INSERT INTO messages (id, thread_id, sender_id, sender_name, content, sent_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO NOTHING`,
		msg.ID, msg.ThreadID, msg.SenderID, msg.SenderName, msg.Content, msg.SentAt.Unix())
	if err != nil {
		return fmt.Errorf("inserting message %s: %w", msg.ID, err)
	}
	return nil
}

// ListMessages lists the n most recently sent messages, newest first.
func (db *DB) ListMessages(ctx context.Context, n int) ([]types.Message, error) {
	rows, err := db.conn.QueryContext(ctx, `
		SELECT id, thread_id, sender_id, sender_name, content, sent_at
		FROM messages
		ORDER BY sent_at DESC
		LIMIT ?`, n)
	if err != nil {
		return nil, fmt.Errorf("querying messages: %w", err)
	}
	defer rows.Close()

	var messages []types.Message
	for rows.Next() {
		var msg types.Message
		var sentAt int64
		if err := rows.Scan(&msg.ID, &msg.ThreadID, &msg.SenderID, &msg.SenderName, &msg.Content, &sentAt); err != nil {
			return nil, fmt.Errorf("scanning message: %w", err)
		}
		msg.SentAt = time.Unix(sentAt, 0)
		messages = append(messages, msg)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading messages: %w", err)
	}
	return messages, nil
}

// ListThreads lists every saved thread.
func (db *DB) ListThreads(ctx context.Context) ([]types.Thread, error) {
	rows, err := db.conn.QueryContext(ctx, `SELECT id FROM threads`)
	if err != nil {
		return nil, fmt.Errorf("querying threads: %w", err)
	}
	defer rows.Close()

	var threads []types.Thread
	for rows.Next() {
		var thread types.Thread
		if err := rows.Scan(&thread.ID); err != nil {
			return nil, fmt.Errorf("scanning thread: %w", err)
		}
		threads = append(threads, thread)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading threads: %w", err)
	}
	return threads, nil
}

// ListThreadParticipants lists everyone who has sent a saved message in a thread, ordered by name.
func (db *DB) ListThreadParticipants(ctx context.Context, threadID string) ([]types.Participant, error) {
	rows, err := db.conn.QueryContext(ctx, `
		SELECT DISTINCT sender_id, sender_name
		FROM messages
		WHERE thread_id = ?
		ORDER BY sender_name`, threadID)
	if err != nil {
		return nil, fmt.Errorf("querying participants of thread %s: %w", threadID, err)
	}
	defer rows.Close()

	var participants []types.Participant
	for rows.Next() {
		var participant types.Participant
		if err := rows.Scan(&participant.ID, &participant.Name); err != nil {
			return nil, fmt.Errorf("scanning participant of thread %s: %w", threadID, err)
		}
		participants = append(participants, participant)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading participants of thread %s: %w", threadID, err)
	}
	return participants, nil
}

// GetLastMessageFrom returns the newest message in a thread from the given sender. It returns
// false if there isn't one.
func (db *DB) GetLastMessageFrom(ctx context.Context, threadID, senderID string) (types.Message, bool, error) {
	msg, found, err := db.getMessage(ctx, `
		SELECT id, thread_id, sender_id, sender_name, content, sent_at
		FROM messages
		WHERE thread_id = ? AND sender_id = ?
		ORDER BY sent_at DESC
		LIMIT 1`, threadID, senderID)
	if err != nil {
		return types.Message{}, false, fmt.Errorf("getting last message from %s in thread %s: %w", senderID, threadID, err)
	}
	return msg, found, nil
}

// GetFirstMessageNotFromXAfterY returns the oldest message in a thread that was sent after time y by
// anyone other than sender x. It returns false if there isn't one.
func (db *DB) GetFirstMessageNotFromXAfterY(ctx context.Context, threadID, x string, y time.Time) (types.Message, bool, error) {
	msg, found, err := db.getMessage(ctx, `
		SELECT id, thread_id, sender_id, sender_name, content, sent_at
		FROM messages
		WHERE thread_id = ? AND sender_id != ? AND sent_at > ?
		ORDER BY sent_at ASC
		LIMIT 1`, threadID, x, y.Unix())
	if err != nil {
		return types.Message{}, false, fmt.Errorf("getting first message not from %s in thread %s: %w", x, threadID, err)
	}
	return msg, found, nil
}

// InsertAlert saves an alert, doing nothing if its thread already has one. Its thread must be saved first.
func (db *DB) InsertAlert(ctx context.Context, alert types.Alert) error {
	notifiedAt := sql.NullInt64{Int64: alert.NotifiedAtTimestamp.Unix(), Valid: !alert.NotifiedAtTimestamp.IsZero()}
	_, err := db.conn.ExecContext(ctx, `
		INSERT INTO alerts (thread_id, oldest_missed_message_timestamp, notified_at_timestamp, notified_count)
		VALUES (?, ?, ?, ?)
		ON CONFLICT (thread_id) DO NOTHING`,
		alert.ThreadID, alert.OldestMissedMessageTimestamp.Unix(), notifiedAt, alert.NotifiedCount)
	if err != nil {
		return fmt.Errorf("inserting alert for thread %s: %w", alert.ThreadID, err)
	}
	return nil
}

// DeleteAnsweredAlert deletes a thread's alert if its oldest missed message was sent at or before
// repliedAt, doing nothing otherwise.
func (db *DB) DeleteAnsweredAlert(ctx context.Context, threadID string, repliedAt time.Time) error {
	_, err := db.conn.ExecContext(ctx, `
		DELETE FROM alerts
		WHERE thread_id = ? AND oldest_missed_message_timestamp <= ?`,
		threadID, repliedAt.Unix())
	if err != nil {
		return fmt.Errorf("deleting answered alert for thread %s: %w", threadID, err)
	}
	return nil
}

// ListAlerts lists every alert.
func (db *DB) ListAlerts(ctx context.Context) ([]types.Alert, error) {
	rows, err := db.conn.QueryContext(ctx, `
		SELECT thread_id, oldest_missed_message_timestamp, notified_at_timestamp, notified_count
		FROM alerts`)
	if err != nil {
		return nil, fmt.Errorf("querying alerts: %w", err)
	}
	defer rows.Close()

	var alerts []types.Alert
	for rows.Next() {
		var alert types.Alert
		var oldest int64
		var notifiedAt sql.NullInt64
		if err := rows.Scan(&alert.ThreadID, &oldest, &notifiedAt, &alert.NotifiedCount); err != nil {
			return nil, fmt.Errorf("scanning alert: %w", err)
		}
		alert.OldestMissedMessageTimestamp = time.Unix(oldest, 0)
		if notifiedAt.Valid {
			alert.NotifiedAtTimestamp = time.Unix(notifiedAt.Int64, 0)
		}
		alerts = append(alerts, alert)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading alerts: %w", err)
	}
	return alerts, nil
}

// UpdateAlert saves an alert's reminder time and count, doing nothing if the alert no longer exists.
func (db *DB) UpdateAlert(ctx context.Context, alert types.Alert) error {
	notifiedAt := sql.NullInt64{Int64: alert.NotifiedAtTimestamp.Unix(), Valid: !alert.NotifiedAtTimestamp.IsZero()}
	_, err := db.conn.ExecContext(ctx, `
		UPDATE alerts
		SET notified_at_timestamp = ?, notified_count = ?
		WHERE thread_id = ?`,
		notifiedAt, alert.NotifiedCount, alert.ThreadID)
	if err != nil {
		return fmt.Errorf("updating alert for thread %s: %w", alert.ThreadID, err)
	}
	return nil
}

// getMessage runs a query for a single message. It returns false if there are no results.
func (db *DB) getMessage(ctx context.Context, query string, args ...any) (types.Message, bool, error) {
	var msg types.Message
	var sentAt int64
	err := db.conn.QueryRowContext(ctx, query, args...).
		Scan(&msg.ID, &msg.ThreadID, &msg.SenderID, &msg.SenderName, &msg.Content, &sentAt)
	if errors.Is(err, sql.ErrNoRows) {
		return types.Message{}, false, nil
	}
	if err != nil {
		return types.Message{}, false, err
	}
	msg.SentAt = time.Unix(sentAt, 0)
	return msg, true, nil
}
