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
	"github.com/matthewCudby22896/message-sentry/v2/internal/ntfy"
	"github.com/matthewCudby22896/message-sentry/v2/internal/service"
)

func main() {
	log.Logger = zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr}).
		Level(zerolog.DebugLevel).
		With().Timestamp().Logger()

	ctx := context.Background()

	username, password := getUserCredentials()
	client := client.NewPersistentClient(username, password)
	notifier := ntfy.NewClient(getNtfyTopic())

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

func getNtfyTopic() string {
	topic := os.Getenv("NTFY_TOPIC")
	if topic == "" {
		log.Fatal().Msg("NTFY_TOPIC is not set")
	}
	return topic
}
