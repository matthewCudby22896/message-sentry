// Package pushover sends notifications to a phone through pushover.net.
package pushover

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	messagesURL = "https://api.pushover.net/1/messages.json"
	timeout     = 10 * time.Second
)

// Client sends notifications to a single Pushover user.
type Client struct {
	apiToken string
	userKey  string
	http     http.Client
}

// NewClient returns a client that sends notifications from the application with the given token to
// the user with the given key.
func NewClient(apiToken, userKey string) *Client {
	return &Client{apiToken: apiToken, userKey: userKey, http: http.Client{Timeout: timeout}}
}

// Notify sends a notification containing text, with a link to url below it, shown as urlTitle. There's no
// link if url is empty.
func (c *Client) Notify(ctx context.Context, text, url, urlTitle string) error {
	fields := map[string]string{
		"token":   c.apiToken,
		"user":    c.userKey,
		"message": text,
	}
	if url != "" {
		fields["url"] = url
		fields["url_title"] = urlTitle
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return fmt.Errorf("marshalling notification: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, messagesURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("sending notification: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		// The body says what was wrong, such as an invalid token.
		reason, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("sending notification: unexpected status %s: %s", resp.Status, reason)
	}
	return nil
}
