package main

import (
	"context"
	"os"
	"path/filepath"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/matthewCudby22896/message-sentry/internal/common"
	"github.com/matthewCudby22896/message-sentry/internal/messagesentry"
	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/db"
	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/instagramclient"
	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/pushover"
	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/types"
	"github.com/matthewCudby22896/message-sentry/internal/messagesentry/whatsappclient"
)

func main() {
	log.Logger = zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr}).
		Level(zerolog.DebugLevel).
		With().Timestamp().Logger()

	ctx := context.Background()

	username, password := getUserCredentials()
	whatsapp, err := whatsappclient.NewClient(ctx, filepath.Join(common.ProgramDirectory(), "whatsapp.db"))
	if err != nil {
		log.Fatal().Msgf("creating WhatsApp client: %s", err)
	}
	clients := map[types.App]messagesentry.ChatClient{
		types.Instagram: instagramclient.NewPersistentClient(username, password),
		types.WhatsApp:  whatsapp,
	}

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

	if err := messagesentry.NewService(clients, db, notifier).Start(ctx); err != nil {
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
