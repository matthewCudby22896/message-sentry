package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"go.mau.fi/mautrix-meta/pkg/instameow"
	"go.mau.fi/mautrix-meta/pkg/instameow/slidetypes"
	"go.mau.fi/mautrix-meta/pkg/messagix/cookies"
	"go.mau.fi/mautrix-meta/pkg/messagix/types"
)

var logger = zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr}).With().Timestamp().Logger()

func main() {
	ctx := context.Background()
	client := NewClient()

	username, password := os.Getenv("IG_USERNAME"), os.Getenv("IG_PASSWORD")
	if username == "" {
		logger.Fatal().Msg("IG_USERNAME is not set")
	}
	if password == "" {
		logger.Fatal().Msg("IG_PASSWORD is not set")
	}

	challenge, err := client.CreateInstagramWebSession(ctx, username, password)
	if errors.Is(err, instameow.ErrInstagramWebCookieConsentRequired) {
		challenge, err = client.ContinueInstagramWebSessionAfterCookieConsent(ctx, username, password)
	}
	if err != nil {
		logger.Fatal().Msgf("creating instagram web session: %s", err)
	}

	if challenge != nil {
		logger.Info().Msg("challenge issued")
	}
}

// NewClient builds a logged-out Instagram client.
func NewClient() *instameow.Client {
	params := defaultClientParams()

	return instameow.NewClient(params)
}

func defaultClientParams() instameow.ClientParams {
	defaultHandler := func(_ context.Context, evt slidetypes.ClientEvent) error {
		eventType := fmt.Sprintf("%T", evt)
		log.Info().Str("event_type", eventType).Msg("Received client event")
		return nil
	}

	return instameow.ClientParams{
		Cookies:       &cookies.Cookies{Platform: types.Instagram},
		Log:           logger,
		DisableTyping: true,
		EventHandler:  defaultHandler,
	}
}
