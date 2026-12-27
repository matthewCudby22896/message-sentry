package main

import (
	"context"
	"os"
	"path/filepath"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/matthewCudby22896/message-sentry/v2/internal/client"
	"github.com/matthewCudby22896/message-sentry/v2/internal/common"
	"github.com/matthewCudby22896/message-sentry/v2/internal/db"
	"github.com/matthewCudby22896/message-sentry/v2/internal/pushover"
	"github.com/matthewCudby22896/message-sentry/v2/internal/service"
)

func main() {
	log.Logger = zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr}).
		Level(zerolog.DebugLevel).
		With().Timestamp().Logger()

	ctx := context.Background()

	username, password := getUserCredentials()
	client := client.NewPersistentClient(username, password)
	notifier := pushover.NewClient(getPushoverCredentials())

	db, err := db.Open(filepath.Join(common.ProgramDirectory(), "message-sentry.db"))
	if err != nil {
		log.Fatal().Msgf("opening database: %s", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Error().Msgf("closing database: %s", err)
		}
	}()

	if err := service.NewService(client, db, notifier).Start(ctx); err != nil {
		log.Fatal().Msgf("running service: %s", err)
	}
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

func getPushoverCredentials() (string, string) {
	apiToken := os.Getenv("PUSHOVER_API_TOKEN")
	if apiToken == "" {
		log.Fatal().Msg("PUSHOVER_API_TOKEN is not set")
	}
	userKey := os.Getenv("PUSHOVER_USER_KEY")
	if userKey == "" {
		log.Fatal().Msg("PUSHOVER_USER_KEY is not set")
	}
	return apiToken, userKey
}
