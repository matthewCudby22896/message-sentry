package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/matthewCudby22896/message-sentry/v2/internal/client"
	"github.com/matthewCudby22896/message-sentry/v2/internal/common"
	"github.com/matthewCudby22896/message-sentry/v2/internal/db"
	"github.com/matthewCudby22896/message-sentry/v2/internal/types"
)

func main() {
	log.Logger = zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr}).
		Level(zerolog.DebugLevel).
		With().Timestamp().Logger()

	ctx := context.Background()

	db, err := db.Open(filepath.Join(common.ProgramDirectory(), "message-sentry.db"))
	if err != nil {
		log.Fatal().Msgf("opening database: %s", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Error().Msgf("closing database: %s", err)
		}
	}()

	username, password := getUserCredentials()

	client := client.NewPersistentClient(username, password, printMessage)

	err = client.Authenticate(ctx)
	if err != nil {
		log.Fatal().Msg(err.Error())
	}

	client.Connect(ctx)
}

// printMessage is a message handler that prints each message to stdout.
func printMessage(_ context.Context, msg types.Message) error {
	fmt.Printf("%s  %s: %s\n", msg.SentAt.Local().Format("02 Jan 15:04"), msg.SenderName, msg.Content)
	return nil
}

func getUserCredentials() (string, string) {
	username := os.Getenv("IG_USERNAME")
	if username == "" {
		log.Fatal().Msg("IG_USERNAME is not set")
	}
	password := os.Getenv("IG_PASSWORD")
	if password == "" {
		log.Fatal().Msg("IG_PASSWORD is not set")
	}
	return username, password
}
