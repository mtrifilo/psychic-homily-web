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
	"strconv"
	"time"
)

const (
	// discordTimeout covers one send, waits and repeats included. Railway's
	// webhook test gives up after 10 seconds and a real delivery after 30, so
	// the relay answers before either.
	discordTimeout = 8 * time.Second

	// minRateLimitWait applies when Discord answers 429 without a usable
	// Retry-After.
	minRateLimitWait = 500 * time.Millisecond
)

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
	url     string
	client  *http.Client
	timeout time.Duration
}

func newDiscordWebhook(url string, client *http.Client) discordWebhook {
	return discordWebhook{url: url, client: client, timeout: discordTimeout}
}

func newDiscordClient() *http.Client {
	return &http.Client{
		// Following a redirect would hand the webhook URL, which is a
		// credential, to another host in the Referer header.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// webhookRefusedError means Discord does not accept the webhook itself: it was
// deleted, or its URL is wrong. Sending again cannot succeed.
type webhookRefusedError struct {
	status int
}

func (e webhookRefusedError) Error() string {
	return fmt.Sprintf("status %d from Discord, which refuses the webhook", e.status)
}

// send returns nil only when Discord confirms the message. Its errors are
// logged, so they never hold the URL, the message or Discord's answer.
//
// A rate limit is waited out when the time allows: an outage sends many alerts
// at once, and Railway repeats each one only a few times.
func (w discordWebhook) send(ctx context.Context, content string) error {
	body, err := json.Marshal(discordMessage{
		Content:         content,
		AllowedMentions: allowedMentions{Parse: []string{}},
	})
	if err != nil {
		return errors.New("could not encode the message")
	}

	ctx, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	for {
		rateLimitWait, err := w.post(ctx, body)
		if rateLimitWait == 0 || time.Until(deadline) <= rateLimitWait {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(rateLimitWait):
		}
	}
}

// post makes one attempt. A non-zero wait comes with an error and says when
// Discord's rate limit allows the next attempt.
func (w discordWebhook) post(ctx context.Context, body []byte) (rateLimitWait time.Duration, err error) {
	// Without wait=true Discord answers before it has stored the message, and
	// does not report a failure to store it.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url+"?wait=true", bytes.NewReader(body))
	if err != nil {
		return 0, errors.New("could not build the request")
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := w.client.Do(req)
	if err != nil {
		return 0, errors.New(describeTransportError(err))
	}
	defer func() { _ = resp.Body.Close() }()
	// Reading the answer lets the connection be reused. The status alone
	// decides the outcome.
	_, _ = io.CopyN(io.Discard, resp.Body, 64<<10)

	switch status := resp.StatusCode; {
	case status >= 200 && status <= 299:
		return 0, nil
	case status == http.StatusUnauthorized, status == http.StatusForbidden, status == http.StatusNotFound:
		return 0, webhookRefusedError{status}
	case status == http.StatusTooManyRequests:
		return parseRetryAfter(resp.Header.Get("Retry-After")), errors.New("status 429 from Discord")
	default:
		return 0, fmt.Errorf("status %d from Discord", status)
	}
}

// parseRetryAfter reads a Retry-After header given in seconds.
func parseRetryAfter(header string) time.Duration {
	seconds, err := strconv.Atoi(header)
	if err != nil || seconds < 1 {
		return minRateLimitWait
	}
	// A wait past the timeout is never used; the cap avoids an overflow.
	return time.Duration(min(seconds, 3600)) * time.Second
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
