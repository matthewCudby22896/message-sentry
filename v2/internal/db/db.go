// Package db stores messages in a SQLite database.
package db

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"time"

	_ "github.com/mattn/go-sqlite3" // registers the "sqlite3" driver.
	"github.com/rs/zerolog/log"

	"github.com/matthewCudby22896/message-sentry/v2/internal/types"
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
		defer func() {
			if err := conn.Close(); err != nil {
				log.Error().Msgf("closing database: %s", err)
			}
		}()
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
		msg.ID, msg.ThreadID, msg.SenderID, msg.SenderName, msg.Content, msg.SentAt.UnixMilli())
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
		msg.SentAt = time.UnixMilli(sentAt)
		messages = append(messages, msg)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading messages: %w", err)
	}
	return messages, nil
}
