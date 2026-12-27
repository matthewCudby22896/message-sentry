// Package ntfy sends notifications to a phone through ntfy.sh.
package ntfy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

const (
	serverURL = "https://ntfy.sh"
	timeout   = 10 * time.Second
)

// Client sends notifications to a single topic.
type Client struct {
	topic string
	http  http.Client
}

// NewClient returns a client for the given topic.
func NewClient(topic string) *Client {
	return &Client{topic: topic, http: http.Client{Timeout: timeout}}
}

// Notify sends a notification containing text.
func (c *Client) Notify(ctx context.Context, text string) error {
	body, err := json.Marshal(map[string]string{"topic": c.topic, "message": text})
	if err != nil {
		return fmt.Errorf("marshalling notification: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, serverURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("creating request: %w", err)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("sending notification: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("sending notification: unexpected status %s", resp.Status)
	}
	return nil
}
