package main

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/matthewCudby22896/message-sentry/v2/internal/client"
	"github.com/matthewCudby22896/message-sentry/v2/internal/db"

	"go.mau.fi/mautrix-meta/pkg/instameow/slidetypes"
)

func main() {
	log.Logger = zerolog.New(zerolog.ConsoleWriter{Out: os.Stderr}).
		Level(zerolog.DebugLevel).
		With().Timestamp().Logger()

	ctx := context.Background()

	db, err := db.Open()
	if err != nil {
		log.Fatal().Msgf("opening database: %s", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			log.Error().Msgf("closing database: %s", err)
		}
	}()

	username, password := getUserCredentials()

	client := client.NewPersistentClient(username, password, printNewMessages)

	err = client.Authenticate(ctx)
	if err != nil {
		log.Fatal().Msg(err.Error())
	}

	client.Connect(ctx)

	// oneMonthAgo := time.Now().AddDate(0, -1, 0)
	// chats, err := client.LoadMessagesSince(ctx, oneMonthAgo)
	// if err != nil {
	// 	log.Fatal().Msgf("loading messages: %s", err)
	// }
	//
	// for _, chat := range chats {
	// 	printChat(chat)
	// }
}

// printNewMessages is an event handler that prints new messages and ignores all other events.
func printNewMessages(_ context.Context, evt slidetypes.ClientEvent) error {
	delta, ok := evt.(*slidetypes.Delta)
	if !ok {
		return nil
	}
	if e, ok := delta.Data.(*slidetypes.NewMessageEvent); ok && e.Message != nil {
		printMessage(e.Message)
	}
	return nil
}

// printChat prints a chat's messages to stdout, oldest first.
func printChat(chat client.Chat) {
	fmt.Printf("\n=== %s ===\n", chat.Info.ThreadTitle)
	for _, msg := range slices.Backward(chat.Messages) {
		printMessage(msg)
	}
}

func printMessage(msg *slidetypes.Message) {
	sender := "unknown"
	if msg.Sender != nil {
		sender = msg.Sender.Name
	}
	// Photos and so on have no text, so show the type instead.
	text := cmp.Or(msg.TextBody, "["+msg.ContentType+"]")
	fmt.Printf("%s  %s: %s\n", msg.TimestampMS.Local().Format("02 Jan 15:04"), sender, text)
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
