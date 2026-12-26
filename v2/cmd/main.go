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

	"go.mau.fi/mautrix-meta/pkg/instameow"
	"go.mau.fi/mautrix-meta/pkg/instameow/slidetypes"
	"go.mau.fi/mautrix-meta/pkg/messagix/cookies"
	"go.mau.fi/mautrix-meta/pkg/messagix/types"
)

var logger = zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr}).With().Timestamp().Logger()

var programDir = ""

func main() {
	ctx := context.Background()
	programDir = requireGetProgramDirectory()

	username, password := getUserCredentials()

	client, err := NewPersistentClient(username, password)
	jar := client.GetCookies()

	path := sessionPath(username)

	// Attempts to load the session into jar.
	if err := loadSession(path, client.GetCookies()); err != nil {
		logger.Fatal().Msgf("loading session: %s", err)
	}
	if jar.IsLoggedIn() {
		logger.Info().Msg("using saved session")
		return
	}

	challenge, err := client.CreateInstagramWebSession(ctx, username, password)
	if errors.Is(err, instameow.ErrInstagramWebCookieConsentRequired) {
		challenge, err = client.ContinueInstagramWebSessionAfterCookieConsent(ctx, username, password)
	}

	if err != nil {
		logger.Fatal().Msgf("creating instagram web session: %s", err)
	}

	if challenge != nil {
		logger.Fatal().Msgf("challenge issued: %s", challenge.ChallengeURL)
	}
	if !jar.IsLoggedIn() {
		logger.Fatal().Msg("login finished without a session cookie")
	}

	if err := saveSession(path, jar); err != nil {
		logger.Fatal().Msgf("saving session: %s", err)
	}
	logger.Info().Msg("logged in and saved session")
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

func (c *PersistentClient) Authenticate() {
	if err := c.loadSession(); err != nil {
		logger.Error().Msgf("loading session: %s", err)
	}

	if !c.client.GetCookies().IsLoggedIn() {
		c.login()
	}
}

func (c *PersistentClient) login() {
}

// getSessionPath returns the path (unique to the user) to which a session should be written to
// or loaded from.
func (c *PersistentClient) getSessionPath() string {
	hash := sha256.Sum256([]byte(strings.ToLower(c.username)))

	return filepath.Join(programDir, fmt.Sprintf("%x.json", hash))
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
		logger.Fatal().Msg("IG_USERNAME is not set")
	}
	password := os.Getenv("IG_PASSWORD")
	if password == "" {
		logger.Fatal().Msg("IG_PASSWORD is not set")
	}
	return username, password
}

func getProgramDirectory() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("finding home directory: %w", err)
	}

	dir := filepath.Join(home, ".local", "share", "message-sentry")

	ownerOnlyAcess := 0o700
	if err := os.MkdirAll(dir, os.FileMode(ownerOnlyAcess)); err != nil {
		return "", fmt.Errorf("creating program directory: %w", err)
	}
	return dir, nil
}

func requireGetProgramDirectory() string {
	dir, err := getProgramDirectory()
	if err != nil {
		log.Fatal().Msgf("getting program directory: %s", err)
	}
	return dir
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
