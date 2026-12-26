// Package db stores messages in a SQLite database.
package db

import (
	"database/sql"
	_ "embed"
	"fmt"
	"path/filepath"

	_ "github.com/mattn/go-sqlite3" // registers the "sqlite3" driver.
	"github.com/rs/zerolog/log"

	"github.com/matthewCudby22896/message-sentry/v2/internal/common"
)

//go:embed schema.sql
var schema string

// Open opens the database, creating the file and its tables if they don't exist.
func Open() (*sql.DB, error) {
	path := filepath.Join(common.ProgramDirectory(), "message-sentry.db")

	db, err := sql.Open("sqlite3", path+"?_foreign_keys=on")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		defer func() {
			if err := db.Close(); err != nil {
				log.Error().Msgf("closing database: %s", err)
			}
		}()
		return nil, fmt.Errorf("running migration: %w", err)
	}
	return db, nil
}
