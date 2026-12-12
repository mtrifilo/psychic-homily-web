package pagerefresh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const (
	// requestTimeout bounds one POST, connection to last byte.
	requestTimeout = 10 * time.Second

	// maxResponseBytes bounds how much of an answer is read. The receiver's
	// answer is a few dozen bytes of counts.
	maxResponseBytes = 4 << 10

	// secretHeader carries SecretEnvVar's value; the receiver's SECRET_HEADER.
	secretHeader = "x-internal-secret"

	// vercelBypassHeader carries VercelBypassEnvVar's value.
	vercelBypassHeader = "x-vercel-protection-bypass"

	userAgent = "psychic-homily-backend page-refresh"
)

// receiverSummary is the receiver's 2xx answer. A 2xx whose body does not
// parse still counts as delivered; the counts are then zero.
type receiverSummary struct {
	Accepted int `json:"accepted"`
	Skipped  int `json:"skipped"`
	Paths    int `json:"paths"`
}

// deliveryError is a request that did not get a 2xx. Its text is the status,
// a fixed description, or the transport's error, which names the host and
// never a header, so no header value reaches a log line, a row or a run trace
// through it.
type deliveryError struct {
	// status is the HTTP status, 0 when no answer arrived.
	status int
	reason string
}

func (e *deliveryError) Error() string {
	if e.status != 0 {
		return fmt.Sprintf("HTTP %d", e.status)
	}
	return e.reason
}

// client posts entries to one endpoint.
type client struct {
	http     *http.Client
	settings settings
}

// newClient returns a client that follows no redirect: a 3xx is answered as
// the response it is, so the secret headers never leave for a host the answer
// names.
func newClient(s settings) *client {
	return &client{
		http: &http.Client{
			Timeout: requestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		settings: s,
	}
}

// post sends one request. It returns the receiver's summary on a 2xx, a
// *deliveryError for any other answer or for no answer, and ctx's error when
// ctx ended first.
func (c *client) post(ctx context.Context, entries []entry) (receiverSummary, error) {
	payload, err := json.Marshal(struct {
		Entities []entry `json:"entities"`
	}{entries})
	if err != nil {
		return receiverSummary{}, &deliveryError{reason: "could not encode the request body"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.settings.endpoint, bytes.NewReader(payload))
	if err != nil {
		return receiverSummary{}, &deliveryError{reason: "could not build the request"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set(secretHeader, c.settings.secret)
	if c.settings.bypass != "" {
		req.Header.Set(vercelBypassHeader, c.settings.bypass)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return receiverSummary{}, ctxErr
		}
		var netErr interface{ Timeout() bool }
		if errors.As(err, &netErr) && netErr.Timeout() {
			return receiverSummary{}, &deliveryError{reason: "no answer within " + requestTimeout.String()}
		}
		// The transport's own error (a dial or TLS failure) names the host and
		// never a header; *url.Error's wrapper, which adds the URL, is dropped.
		cause := err
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			cause = urlErr.Err
		}
		return receiverSummary{}, &deliveryError{reason: "no answer: " + cause.Error()}
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return receiverSummary{}, &deliveryError{status: resp.StatusCode}
	}
	var summary receiverSummary
	_ = json.Unmarshal(body, &summary)
	return summary, nil
}
