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
	_, err := db.conn.ExecContext(ctx, `
		INSERT INTO threads (id, app, app_thread_id)
		VALUES (?, ?, ?)
		ON CONFLICT (id) DO NOTHING`, thread.ID, thread.App, thread.AppThreadID)
	if err != nil {
		return fmt.Errorf("inserting thread %s: %w", thread.ID, err)
	}
	return nil
}

// InsertMessage saves a message, doing nothing if it's already saved. Its thread must be saved first.
func (db *DB) InsertMessage(ctx context.Context, msg types.Message) error {
	_, err := db.conn.ExecContext(ctx, `
		INSERT INTO messages (app, id, thread_id, sender_id, sender_name, content, sent_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (app, id) DO NOTHING`,
		msg.App, msg.ID, msg.ThreadID, msg.SenderID, msg.SenderName, msg.Content, msg.SentAt.Unix())
	if err != nil {
		return fmt.Errorf("inserting message %s: %w", msg.ID, err)
	}
	return nil
}

// MarkReactedTo marks a message as reacted to by the user. It returns [types.ErrNotFound] if the
// message isn't saved.
func (db *DB) MarkReactedTo(ctx context.Context, app types.App, messageID string) error {
	result, err := db.conn.ExecContext(ctx, `
		UPDATE messages
		SET reacted_to = 1
		WHERE app = ? AND id = ?`, app, messageID)
	if err != nil {
		return fmt.Errorf("marking message %s as reacted to: %w", messageID, err)
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("counting updated messages: %w", err)
	}
	if updated == 0 {
		return fmt.Errorf("marking message %s as reacted to: %w", messageID, types.ErrNotFound)
	}
	return nil
}

// GetThread returns a thread. It returns [types.ErrNotFound] if it isn't saved.
func (db *DB) GetThread(ctx context.Context, id string) (types.Thread, error) {
	var thread types.Thread
	err := db.conn.QueryRowContext(ctx, `
		SELECT id, app, app_thread_id
		FROM threads
		WHERE id = ?`, id).Scan(&thread.ID, &thread.App, &thread.AppThreadID)
	if errors.Is(err, sql.ErrNoRows) {
		err = types.ErrNotFound
	}
	if err != nil {
		return types.Thread{}, fmt.Errorf("getting thread %s: %w", id, err)
	}
	return thread, nil
}

// ListThreads lists every saved thread.
func (db *DB) ListThreads(ctx context.Context) ([]types.Thread, error) {
	rows, err := db.conn.QueryContext(ctx, `SELECT id, app, app_thread_id FROM threads`)
	if err != nil {
		return nil, fmt.Errorf("querying threads: %w", err)
	}
	defer rows.Close()

	var threads []types.Thread
	for rows.Next() {
		var thread types.Thread
		if err := rows.Scan(&thread.ID, &thread.App, &thread.AppThreadID); err != nil {
			return nil, fmt.Errorf("scanning thread: %w", err)
		}
		threads = append(threads, thread)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading threads: %w", err)
	}
	return threads, nil
}

// ListThreadParticipants lists the names of everyone except a user who has sent a saved message in a
// thread, in order. If someone's name has changed, it returns their latest one.
func (db *DB) ListThreadParticipants(ctx context.Context, threadID, userID string) ([]string, error) {
	rows, err := db.conn.QueryContext(ctx, `
		SELECT sender_name, MAX(sent_at) -- SQLite takes the name from the row with the MAX.
		FROM messages
		WHERE thread_id = ? AND sender_id != ?
		GROUP BY sender_id
		ORDER BY sender_name`, threadID, userID)
	if err != nil {
		return nil, fmt.Errorf("querying participants of thread %s: %w", threadID, err)
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		var lastSentAt int64
		if err := rows.Scan(&name, &lastSentAt); err != nil {
			return nil, fmt.Errorf("scanning participant of thread %s: %w", threadID, err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading participants of thread %s: %w", threadID, err)
	}
	return names, nil
}

// GetMostRecentUserThreadMessageTime returns when a user's newest message in a thread was sent. It returns
// [types.ErrNotFound] if there isn't one.
func (db *DB) GetMostRecentUserThreadMessageTime(ctx context.Context, threadID, userID string) (time.Time, error) {
	sentAt, err := db.getMessageTime(ctx, `
		SELECT sent_at
		FROM messages
		WHERE thread_id = ? AND sender_id = ?
		ORDER BY sent_at DESC
		LIMIT 1`, threadID, userID)
	if err != nil {
		return time.Time{}, fmt.Errorf("getting time of newest message from %s in thread %s: %w", userID, threadID, err)
	}
	return sentAt, nil
}

// GetMostRecentUserThreadReactedToMessageTime returns when the newest message in a thread that the user has
// reacted to was sent, not when they reacted. It returns [types.ErrNotFound] if there isn't one.
func (db *DB) GetMostRecentUserThreadReactedToMessageTime(ctx context.Context, threadID string) (time.Time, error) {
	sentAt, err := db.getMessageTime(ctx, `
		SELECT sent_at
		FROM messages
		WHERE thread_id = ? AND reacted_to = 1
		ORDER BY sent_at DESC
		LIMIT 1`, threadID)
	if err != nil {
		return time.Time{}, fmt.Errorf("getting time of newest message reacted to in thread %s: %w", threadID, err)
	}
	return sentAt, nil
}

// GetFirstMessageTimeNotFromUserAfterT returns when the oldest message in a thread from after t, by anyone
// other than a user, was sent. It returns [types.ErrNotFound] if there isn't one.
func (db *DB) GetFirstMessageTimeNotFromUserAfterT(ctx context.Context, threadID, userID string, t time.Time) (time.Time, error) {
	sentAt, err := db.getMessageTime(ctx, `
		SELECT sent_at
		FROM messages
		WHERE thread_id = ? AND sender_id != ? AND sent_at > ?
		ORDER BY sent_at ASC
		LIMIT 1`, threadID, userID, t.Unix())
	if err != nil {
		return time.Time{}, fmt.Errorf("getting time of first message not from %s in thread %s: %w", userID, threadID, err)
	}
	return sentAt, nil
}

// InsertAlert saves a new alert, which has had no reminders, doing nothing if its thread already has
// one. Its thread must be saved first.
func (db *DB) InsertAlert(ctx context.Context, alert types.Alert) error {
	_, err := db.conn.ExecContext(ctx, `
		INSERT INTO alerts (thread_id, missed_message_timestamp, next_reminder_timestamp)
		VALUES (?, ?, ?)
		ON CONFLICT (thread_id) DO NOTHING`,
		alert.ThreadID, alert.MissedMessageTime.Unix(), alert.NextAlertTime.Unix())
	if err != nil {
		return fmt.Errorf("inserting alert for thread %s: %w", alert.ThreadID, err)
	}
	return nil
}

// DeleteAlert deletes a thread's alert, doing nothing if it doesn't have one.
func (db *DB) DeleteAlert(ctx context.Context, threadID string) error {
	_, err := db.conn.ExecContext(ctx, `
		DELETE FROM alerts
		WHERE thread_id = ?`, threadID)
	if err != nil {
		return fmt.Errorf("deleting alert for thread %s: %w", threadID, err)
	}
	return nil
}

// ListAlerts lists every alert. If one has had no reminders, its last reminder time is zero.
func (db *DB) ListAlerts(ctx context.Context) ([]types.Alert, error) {
	rows, err := db.conn.QueryContext(ctx, `
		SELECT thread_id, missed_message_timestamp, last_reminder_timestamp, next_reminder_timestamp, notified_count
		FROM alerts`)
	if err != nil {
		return nil, fmt.Errorf("querying alerts: %w", err)
	}
	defer rows.Close()

	var alerts []types.Alert
	for rows.Next() {
		var alert types.Alert
		var missed, next int64
		var last sql.NullInt64
		if err := rows.Scan(&alert.ThreadID, &missed, &last, &next, &alert.NotifiedCount); err != nil {
			return nil, fmt.Errorf("scanning alert: %w", err)
		}
		alert.MissedMessageTime = time.Unix(missed, 0)
		alert.NextAlertTime = time.Unix(next, 0)
		if last.Valid {
			alert.LastAlertTime = time.Unix(last.Int64, 0)
		}
		alerts = append(alerts, alert)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading alerts: %w", err)
	}
	return alerts, nil
}

// UpdateAlert saves an alert's reminder times and count after a reminder is sent, doing nothing if the
// alert no longer exists.
func (db *DB) UpdateAlert(ctx context.Context, alert types.Alert) error {
	_, err := db.conn.ExecContext(ctx, `
		UPDATE alerts
		SET last_reminder_timestamp = ?, next_reminder_timestamp = ?, notified_count = ?
		WHERE thread_id = ?`,
		alert.LastAlertTime.Unix(), alert.NextAlertTime.Unix(), alert.NotifiedCount, alert.ThreadID)
	if err != nil {
		return fmt.Errorf("updating alert for thread %s: %w", alert.ThreadID, err)
	}
	return nil
}

// getMessageTime runs a query for when a single message was sent. It returns [types.ErrNotFound] if there
// are no results.
func (db *DB) getMessageTime(ctx context.Context, query string, args ...any) (time.Time, error) {
	var sentAt int64
	err := db.conn.QueryRowContext(ctx, query, args...).Scan(&sentAt)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, types.ErrNotFound
	}
	if err != nil {
		return time.Time{}, err
	}
	return time.Unix(sentAt, 0), nil
}
