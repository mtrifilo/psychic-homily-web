package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

// discordTimeout covers one whole Discord call. Railway's webhook test gives
// up after 10 seconds and a real delivery after 30, so the relay answers
// before either.
const discordTimeout = 8 * time.Second

// discordMessage is the body of Discord's Execute Webhook call.
type discordMessage struct {
	Content         string          `json:"content"`
	AllowedMentions allowedMentions `json:"allowed_mentions"`
}

// allowedMentions with an empty, non-null Parse list stops every mention.
type allowedMentions struct {
	Parse []string `json:"parse"`
}

// discordWebhook posts messages to one Discord channel.
type discordWebhook struct {
	url    string
	client *http.Client
}

func newDiscordClient() *http.Client {
	return &http.Client{
		Timeout: discordTimeout,
		// Following a redirect would hand the webhook URL, which is a
		// credential, to another host in the Referer header.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// send returns nil only when Discord confirms the message. Its errors are
// logged, so they never hold the URL, the message or Discord's answer.
func (w discordWebhook) send(ctx context.Context, content string) error {
	body, err := json.Marshal(discordMessage{
		Content:         content,
		AllowedMentions: allowedMentions{Parse: []string{}},
	})
	if err != nil {
		return errors.New("could not encode the message")
	}

	// Without wait=true Discord answers before it has stored the message, and
	// does not report a failure to store it.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url+"?wait=true", bytes.NewReader(body))
	if err != nil {
		return errors.New("could not build the request")
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := w.client.Do(req)
	if err != nil {
		return errors.New(describeTransportError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	// Reading the answer lets the connection be reused. The status alone
	// decides the outcome.
	_, _ = io.CopyN(io.Discard, resp.Body, 64<<10)

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("status %d from Discord", resp.StatusCode)
	}
	return nil
}

// describeTransportError names the kind of failure without the error's text,
// because the text of a url.Error holds the URL.
func describeTransportError(err error) string {
	var netErr net.Error
	var dnsErr *net.DNSError
	switch {
	case errors.Is(err, context.Canceled):
		return "the caller went away before Discord answered"
	case errors.As(err, &netErr) && netErr.Timeout():
		return "Discord did not answer in time"
	case errors.As(err, &dnsErr):
		return "could not resolve Discord's address"
	default:
		return "could not reach Discord"
	}
}
