package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/matthewCudby22896/message-sentry/v2/internal/common"

	"go.mau.fi/mautrix-meta/pkg/instameow"
	"go.mau.fi/mautrix-meta/pkg/instameow/slidetypes"
	"go.mau.fi/mautrix-meta/pkg/messagix/cookies"
	"go.mau.fi/mautrix-meta/pkg/messagix/httpclient"
	"go.mau.fi/mautrix-meta/pkg/messagix/types"
)

func main() {
	log.Logger = zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr}).
		Level(zerolog.DebugLevel).
		With().Timestamp().Logger()

	ctx := context.Background()

	username, password := getUserCredentials()

	client := NewPersistentClient(username, password)

	err := client.Authenticate(ctx)
	if err != nil {
		log.Fatal().Msg(err.Error())
	}
}

type PersistentClient struct {
	username string
	password string
	client   *instameow.Client
}

func NewPersistentClient(username, password string) *PersistentClient {
	params := defaultClientParams()
	client := instameow.NewClient(params)
	return &PersistentClient{
		username,
		password,
		client,
	}
}

func (c *PersistentClient) Authenticate(ctx context.Context) error {
	if err := c.loadSession(); err != nil {
		return fmt.Errorf("loading session: %w", err)
	}

	// This only means it has a session cookie, the session could be expired.
	if !c.client.GetCookies().IsLoggedIn() {
		if err := c.authenticate(ctx); err != nil {
			return fmt.Errorf("authenticating: %w", err)
		}
	}

	_, _, err := c.client.LoadIndex(ctx)
	if err != nil {
		if errors.Is(err, httpclient.ErrTokenInvalidated) || errors.Is(err, types.ErrPleaseLogIn) {
			if err := c.authenticate(ctx); err != nil {
				return fmt.Errorf("authenticating: %w", err)
			}
			_, _, err := c.client.LoadIndex(ctx)
			if err != nil {
				return fmt.Errorf("loading index (attempt 2): %w", err)
			}
		} else {
			return fmt.Errorf("loading index: %w", err)
		}
	}

	return nil
}

func (c *PersistentClient) LoadAllMessages() {
}

func (c *PersistentClient) authenticate(ctx context.Context) error {
	challenge, err := c.client.CreateInstagramWebSession(ctx, c.username, c.password)
	if err != nil {
		if errors.Is(err, instameow.ErrInstagramWebCookieConsentRequired) {
			challenge, err = c.client.ContinueInstagramWebSessionAfterCookieConsent(ctx, c.username, c.password)
			if err != nil {
				return fmt.Errorf("continuing instagram web session after cookie consent: %w", err)
			}
		} else {
			return fmt.Errorf("creating instagram web session: %w", err)
		}
	}

	if challenge != nil {
		return fmt.Errorf("issued challenge: method=%q, url=%q", challenge.Method, challenge.ChallengeURL)
	}

	if err := c.saveCurrentSession(); err != nil {
		return fmt.Errorf("saving session to file: %w", err)
	}

	return nil
}

// getSessionPath returns the path (unique to the user) to which a session should be written to
// or loaded from.
func (c *PersistentClient) getSessionPath() string {
	hash := sha256.Sum256([]byte(strings.ToLower(c.username)))

	return filepath.Join(common.ProgramDirectory(), fmt.Sprintf("%x.json", hash))
}

// loadSession loads a saved session into [PersistentClient.client.Cookies].
func (c *PersistentClient) loadSession() error {
	path := c.getSessionPath()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := json.Unmarshal(data, c.client.GetCookies()); err != nil {
		return fmt.Errorf("unmarshalling session: %w", err)
	}

	log.Debug().Msgf("loaded session @ %q", path)

	return nil
}

// saveCurrentSession saves the current session in [PersistentClient.client.Cookies] to
// program directory.
func (c *PersistentClient) saveCurrentSession() error {
	data, err := json.Marshal(c.client.GetCookies())
	if err != nil {
		return fmt.Errorf("marshalling session: %w", err)
	}

	ownerOnlyAccess := os.FileMode(0o600)
	if err := os.WriteFile(c.getSessionPath(), data, ownerOnlyAccess); err != nil {
		return fmt.Errorf("writing session: %w", err)
	}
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

func defaultClientParams() instameow.ClientParams {
	defaultHandler := func(_ context.Context, evt slidetypes.ClientEvent) error {
		eventType := fmt.Sprintf("%T", evt)
		log.Info().Str("event_type", eventType).Msg("Received client event")
		return nil
	}

	return instameow.ClientParams{
		Cookies:       &cookies.Cookies{Platform: types.Instagram},
		Log:           log.Logger,
		DisableTyping: true,
		EventHandler:  defaultHandler,
	}
}
