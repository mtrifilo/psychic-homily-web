package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const (
	testSecret      = "test-relay-secret"
	productionToken = "production-token"
	stageToken      = "stage-token"
	productionPath  = "/api/webhooks/111/" + productionToken
	stagePath       = "/api/webhooks/222/" + stageToken
)

// received is one request the fake Discord got.
type received struct {
	path  string
	query string
	body  map[string]any
}

func (r received) content() string {
	content, _ := r.body["content"].(string)
	return content
}

// fakeDiscord records every request and answers with status.
type fakeDiscord struct {
	*httptest.Server
	status int

	mu       sync.Mutex
	requests []received
}

func newFakeDiscord(t *testing.T, status int) *fakeDiscord {
	t.Helper()
	fake := &fakeDiscord{status: status}
	fake.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := map[string]any{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("fake Discord got a body that is not JSON: %v", err)
		}
		fake.mu.Lock()
		fake.requests = append(fake.requests, received{r.URL.Path, r.URL.RawQuery, body})
		fake.mu.Unlock()
		if fake.status >= 300 && fake.status < 400 {
			w.Header().Set("Location", "/redirected")
		}
		w.WriteHeader(fake.status)
	}))
	t.Cleanup(fake.Close)
	return fake
}

func (f *fakeDiscord) got() []received {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]received(nil), f.requests...)
}

// testRelay is a relay whose webhooks point at a fake Discord.
type testRelay struct {
	*relay
	logs *bytes.Buffer
}

func newTestRelay(discordURL string) testRelay {
	logs := &bytes.Buffer{}
	client := newDiscordClient()
	return testRelay{
		relay: newRelay(testSecret,
			discordWebhook{url: discordURL + productionPath, client: client},
			discordWebhook{url: discordURL + stagePath, client: client},
			slog.New(slog.NewJSONHandler(logs, nil))),
		logs: logs,
	}
}

func (r testRelay) post(body io.Reader) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/railway", body)
	req.Header.Set(secretHeader, testSecret)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func (r testRelay) postText(body string) *httptest.ResponseRecorder {
	return r.post(strings.NewReader(body))
}

// deploymentPayload is Railway's documented deployment example.
func deploymentPayload(environment string) string {
	return `{
		"type": "Deployment.failed",
		"details": {"id": "d-1", "source": "GitHub", "branch": "main", "commitHash": "abc123",
			"commitAuthor": "octocat", "commitMessage": "Fix the build\n\nLonger text"},
		"resource": {
			"workspace": {"id": "w-1", "name": "Example workspace"},
			"project": {"id": "p-1", "name": "Example project"},
			"environment": {"id": "e-1", "name": "` + environment + `", "isEphemeral": false},
			"service": {"id": "s-1", "name": "api"},
			"deployment": {"id": "dep-1"}},
		"severity": "WARNING",
		"timestamp": "2025-11-21T23:48:42.311Z"}`
}

func mustParse(t *testing.T, body string) payload {
	t.Helper()
	p, err := parsePayload([]byte(body))
	if err != nil {
		t.Fatalf("parsePayload: %v", err)
	}
	return p
}
