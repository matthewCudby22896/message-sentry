// service ...
package service

import (
	"context"
	"os"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/matthewCudby22896/message-sentry/v2/internal/client"
	"github.com/matthewCudby22896/message-sentry/v2/internal/types"
)

type Service struct {
	client InstagramClient
}

type InstagramClient interface {
	Connect(ctx context.Context)
	LoadMessagesSince(ctx context.Context, since time.Time) ([]types.Message, error)
}

func Start(ctx context.Context) {
	username, password := getUserCredentials()

	client := client.NewPersistentClient(username, password)

	err := client.Authenticate(ctx)
	if err != nil {
		log.Fatal().Msg(err.Error())
	}
}

func (s *Service) onMessage(ctx context.Context, msg types.Message) {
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
