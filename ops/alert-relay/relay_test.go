package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
)

func TestRouting(t *testing.T) {
	tests := []struct {
		name, body, wantPath string
	}{
		{"stage", deploymentPayload("stage"), stagePath},
		{"production", deploymentPayload("production"), productionPath},
		{"unknown environment", deploymentPayload("pr-12"), productionPath},
		{"other case", deploymentPayload("Stage"), productionPath},
		{"stage with a space", deploymentPayload("stage "), productionPath},
		{"stage as a prefix", deploymentPayload("stage-2"), productionPath},
		{"empty environment", deploymentPayload(""), productionPath},
		{"environment is a string", `{"resource":{"environment":"stage"}}`, productionPath},
		{"environment name is a number", `{"resource":{"environment":{"name":1}}}`, productionPath},
		{"stage elsewhere in the payload", `{"environment":{"name":"stage"}}`, productionPath},
		{"other key case", `{"resource":{"Environment":{"name":"stage"}}}`, productionPath},
		{"no resource", `{"type":"Monitor.triggered"}`, productionPath},
		{"empty object", `{}`, productionPath},
		{"JSON null", `null`, productionPath},
		{"JSON array", `[1]`, productionPath},
		{"not JSON", `disk is full`, productionPath},
		{"cut off", `{"resource":{"environment":{"name":"stage"}}`, productionPath},
		{"data after the object", deploymentPayload("stage") + `{}`, productionPath},
		{"empty body", ``, productionPath},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			discord := newFakeDiscord(t, http.StatusOK)
			rec := newTestRelay(discord.URL).postText(tt.body)

			if rec.Code != http.StatusNoContent {
				t.Errorf("status = %d, want 204", rec.Code)
			}
			got := discord.got()
			if len(got) != 1 {
				t.Fatalf("Discord got %d requests, want 1", len(got))
			}
			if got[0].path != tt.wantPath {
				t.Errorf("sent to %s, want %s", got[0].path, tt.wantPath)
			}
			if got[0].content() == "" {
				t.Error("the message is empty")
			}
		})
	}
}

func TestMessageCannotMentionAnyone(t *testing.T) {
	discord := newFakeDiscord(t, http.StatusOK)
	newTestRelay(discord.URL).postText(deploymentPayload("@everyone"))

	got := discord.got()[0]
	want := map[string]any{"parse": []any{}}
	if !reflect.DeepEqual(got.body["allowed_mentions"], want) {
		t.Errorf("allowed_mentions = %v, want an empty parse list", got.body["allowed_mentions"])
	}
	if got.query != "wait=true" {
		t.Errorf("query = %q, want wait=true", got.query)
	}
}

func TestSecretIsRequired(t *testing.T) {
	for name, header := range map[string][]string{
		"missing":   nil,
		"empty":     {""},
		"wrong":     {"wrong"},
		"prefix":    {testSecret[:4]},
		"longer":    {testSecret + "x"},
		"two given": {"wrong", testSecret},
	} {
		t.Run(name, func(t *testing.T) {
			discord := newFakeDiscord(t, http.StatusOK)
			req := httptest.NewRequest(http.MethodPost, "/railway", strings.NewReader(deploymentPayload("stage")))
			req.Header[secretHeader] = header
			rec := httptest.NewRecorder()
			newTestRelay(discord.URL).ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401", rec.Code)
			}
			if len(discord.got()) != 0 {
				t.Error("the alert reached Discord")
			}
		})
	}
}

func TestBodySizeLimit(t *testing.T) {
	discord := newFakeDiscord(t, http.StatusOK)
	relay := newTestRelay(discord.URL)

	if rec := relay.postText(strings.Repeat("x", maxBodyBytes)); rec.Code != http.StatusNoContent {
		t.Errorf("at the limit: status = %d, want 204", rec.Code)
	}
	if rec := relay.postText(strings.Repeat("x", maxBodyBytes+1)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("over the limit: status = %d, want 413", rec.Code)
	}
	if len(discord.got()) != 1 {
		t.Errorf("Discord got %d requests, want 1", len(discord.got()))
	}
}

func TestBodyThatCannotBeReadIsRefused(t *testing.T) {
	discord := newFakeDiscord(t, http.StatusOK)
	rec := newTestRelay(discord.URL).post(iotest.ErrReader(errors.New("connection lost")))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	if len(discord.got()) != 0 {
		t.Error("a partial alert reached Discord")
	}
}

func TestPathsAndMethods(t *testing.T) {
	tests := []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/health", http.StatusOK},
		{http.MethodHead, "/health", http.StatusOK},
		{http.MethodPost, "/health", http.StatusMethodNotAllowed},
		{http.MethodGet, "/railway", http.StatusMethodNotAllowed},
		{http.MethodPut, "/railway", http.StatusMethodNotAllowed},
		{http.MethodPost, "/", http.StatusNotFound},
		// A redirect here would count as delivered.
		{http.MethodPost, "//railway", http.StatusNotFound},
		{http.MethodPost, "/railway/", http.StatusNotFound},
		{http.MethodPost, "/x/../railway", http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			discord := newFakeDiscord(t, http.StatusOK)
			req := httptest.NewRequest(tt.method, "http://relay.test"+tt.path, strings.NewReader("{}"))
			req.Header.Set(secretHeader, testSecret)
			rec := httptest.NewRecorder()
			newTestRelay(discord.URL).ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
			if len(discord.got()) != 0 {
				t.Error("a message reached Discord")
			}
		})
	}
}

func TestAnswerIs502WhenDiscordDoesNotConfirm(t *testing.T) {
	for environment, statuses := range map[string][]int{
		"stage":      {302, 307, 400, 500, 503},
		"production": {302, 307, 400, 401, 403, 404, 500, 503},
	} {
		for _, status := range statuses {
			t.Run(fmt.Sprintf("%s %d", environment, status), func(t *testing.T) {
				discord := newFakeDiscord(t, status)
				relay := newTestRelay(discord.URL)
				if rec := relay.postText(deploymentPayload(environment)); rec.Code != http.StatusBadGateway {
					t.Errorf("status = %d, want 502", rec.Code)
				}
				if len(discord.got()) != 1 {
					t.Errorf("Discord got %d requests, want 1 and no followed redirect", len(discord.got()))
				}
				if !strings.Contains(relay.logs.String(), "alert not delivered") {
					t.Errorf("the failure is not logged: %s", relay.logs)
				}
			})
		}
	}
}

// A 502 here would count toward the pause that also stops production alerts.
func TestRefusedStageWebhookDropsTheAlert(t *testing.T) {
	for _, status := range []int{401, 403, 404} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			discord := newFakeDiscord(t, status)
			relay := newTestRelay(discord.URL)
			if rec := relay.postText(deploymentPayload("stage")); rec.Code != http.StatusOK {
				t.Errorf("status = %d, want 200", rec.Code)
			}
			got := discord.got()
			if len(got) != 1 || got[0].path != stagePath {
				t.Errorf("Discord got %v, want one request to the stage webhook", got)
			}
			logs := relay.logs.String()
			if !strings.Contains(logs, `"level":"ERROR","msg":"stage webhook refused: alert dropped"`) ||
				!strings.Contains(logs, fmt.Sprintf("status %d", status)) {
				t.Errorf("the dropped alert is not logged: %s", logs)
			}
			checkNoSecrets(t, logs)
		})
	}
}

func TestAnswerIs502WhenDiscordIsUnreachable(t *testing.T) {
	discord := newFakeDiscord(t, http.StatusOK)
	relay := newTestRelay(discord.URL)
	discord.Close()

	if rec := relay.postText(deploymentPayload("stage")); rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", rec.Code)
	}
	checkNoSecrets(t, relay.logs.String())
}

func TestAnswerIs502WhenDiscordHangs(t *testing.T) {
	release := make(chan struct{})
	hanging := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer hanging.Close()
	defer close(release)

	webhook := newDiscordWebhook(hanging.URL+stagePath, newDiscordClient())
	webhook.timeout = 50 * time.Millisecond
	relay := newTestRelay(hanging.URL)
	relay.stage = webhook

	if rec := relay.postText(deploymentPayload("stage")); rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", rec.Code)
	}
	if !strings.Contains(relay.logs.String(), "did not answer in time") {
		t.Errorf("the timeout is not named: %s", relay.logs)
	}
	checkNoSecrets(t, relay.logs.String())
}

// The slowest read plus the slowest Discord call must end inside Railway's 30
// second limit, and before the server gives up on its own answer.
func TestTimeoutsFitInsideRailwaysLimit(t *testing.T) {
	const railwayTimeout = 30 * time.Second
	server := newServer("0", nil)
	slowest := server.ReadTimeout + newDiscordWebhook("", nil).timeout
	if slowest >= server.WriteTimeout {
		t.Errorf("a call may take %s, but the server stops writing after %s", slowest, server.WriteTimeout)
	}
	if server.WriteTimeout >= railwayTimeout {
		t.Errorf("WriteTimeout %s is not inside %s", server.WriteTimeout, railwayTimeout)
	}
}

func TestMissingEnvironmentLogsKeyPathsOnly(t *testing.T) {
	discord := newFakeDiscord(t, http.StatusOK)
	relay := newTestRelay(discord.URL)
	relay.postText(`{"type":"Monitor.triggered","details":{"list":[{"inner":"value-one"},{"inner":"value-two"}],
		"value three@example.com":4},"resource":{"project":{"name":"value-five"},"empty":{}}}`)

	var entry struct {
		Msg       string   `json:"msg"`
		EventType string   `json:"event_type"`
		KeyPaths  []string `json:"key_paths"`
	}
	firstLine, _, _ := strings.Cut(relay.logs.String(), "\n")
	if err := json.Unmarshal([]byte(firstLine), &entry); err != nil {
		t.Fatalf("log line %q: %v", firstLine, err)
	}
	if entry.Msg != "payload has no environment name" || entry.EventType != "Monitor.triggered" {
		t.Errorf("log line = %q", firstLine)
	}
	want := []string{"details.list[].inner", "details.(key)", "resource.empty", "resource.project.name", "type"}
	if !reflect.DeepEqual(entry.KeyPaths, want) {
		t.Errorf("key_paths = %v, want %v", entry.KeyPaths, want)
	}
	if strings.Contains(relay.logs.String(), "value") {
		t.Errorf("the log holds a payload value: %s", relay.logs)
	}
}

func TestKeyPathsAreBounded(t *testing.T) {
	deep := strings.Repeat(`{"a":`, 5000) + `1` + strings.Repeat(`}`, 5000)
	paths := mustParse(t, deep).keyPaths()
	if want := []string{strings.TrimSuffix(strings.Repeat("a.", maxPayloadDepth), ".")}; !reflect.DeepEqual(paths, want) {
		t.Errorf("paths = %v, want %v", paths, want)
	}

	wide := map[string]any{}
	for _, first := range "abcdefghijklmnopqrstuvwxyz" {
		for _, second := range "abcdefghij" {
			wide[string(first)+string(second)] = 1
		}
	}
	if count := len(payload(wide).keyPaths()); count != maxLoggedKeyPaths {
		t.Errorf("%d paths, want %d", count, maxLoggedKeyPaths)
	}
}

func TestLogsHoldNoSecretsOrPayloadValues(t *testing.T) {
	bodies := map[string]string{
		"stage":            deploymentPayload("stage"),
		"production":       deploymentPayload("secret-environment"),
		"no environment":   `{"type":"Deployment.failed","details":{"commitMessage":"Fix the build"}}`,
		"odd event type":   `{"type":"Fix the build","resource":{"environment":{"name":"production"}}}`,
		"unreadable":       `Fix the build`,
		"over the limit":   strings.Repeat("Fix the build", maxBodyBytes/10),
		"secret as a type": `{"type":"` + testSecret + `"}`,
		"word as a type":   `{"type":"octocat"}`,
	}
	for name, body := range bodies {
		for _, status := range []int{http.StatusOK, http.StatusInternalServerError, http.StatusFound} {
			t.Run(name+" "+http.StatusText(status), func(t *testing.T) {
				relay := newTestRelay(newFakeDiscord(t, status).URL)
				relay.postText(body)

				wrongSecret := httptest.NewRequest(http.MethodPost, "/railway", strings.NewReader(body))
				wrongSecret.Header.Set(secretHeader, "wrong-secret-value")
				relay.ServeHTTP(httptest.NewRecorder(), wrongSecret)

				if relay.logs.Len() == 0 {
					t.Fatal("nothing was logged")
				}
				checkNoSecrets(t, relay.logs.String())
			})
		}
	}
}

func checkNoSecrets(t *testing.T, logs string) {
	t.Helper()
	for _, value := range []string{
		testSecret, "wrong-secret-value", productionToken, stageToken, "webhooks", "127.0.0.1",
		"Fix the build", "secret-environment", "octocat", "abc123", "Example",
	} {
		if strings.Contains(logs, value) {
			t.Errorf("the log holds %q: %s", value, logs)
		}
	}
}

func TestSendStopsWhenTheCallerLeaves(t *testing.T) {
	discord := newFakeDiscord(t, http.StatusOK)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := newDiscordWebhook(discord.URL+stagePath, newDiscordClient()).send(ctx, "x")
	if err == nil || !strings.Contains(err.Error(), "caller went away") {
		t.Errorf("err = %v", err)
	}
}

// rateLimitedDiscord answers 429 to the first limited requests, then 200.
func rateLimitedDiscord(t *testing.T, limited int32, retryAfter string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) <= limited {
			w.Header().Set("Retry-After", retryAfter)
			w.WriteHeader(http.StatusTooManyRequests)
		}
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

func TestShortRateLimitIsWaitedOut(t *testing.T) {
	for _, retryAfter := range []string{"", "0", "1"} {
		t.Run("Retry-After "+retryAfter, func(t *testing.T) {
			server, requests := rateLimitedDiscord(t, 1, retryAfter)
			if rec := newTestRelay(server.URL).postText(deploymentPayload("stage")); rec.Code != http.StatusNoContent {
				t.Errorf("status = %d, want 204", rec.Code)
			}
			if got := requests.Load(); got != 2 {
				t.Errorf("Discord got %d requests, want 2", got)
			}
		})
	}
}

func TestLongRateLimitFailsAtOnce(t *testing.T) {
	for _, retryAfter := range []string{"60", "9223372036854775807"} {
		t.Run("Retry-After "+retryAfter, func(t *testing.T) {
			server, requests := rateLimitedDiscord(t, 1, retryAfter)
			relay := newTestRelay(server.URL)
			if rec := relay.postText(deploymentPayload("stage")); rec.Code != http.StatusBadGateway {
				t.Errorf("status = %d, want 502", rec.Code)
			}
			if got := requests.Load(); got != 1 {
				t.Errorf("Discord got %d requests, want 1", got)
			}
			if !strings.Contains(relay.logs.String(), "status 429 from Discord") {
				t.Errorf("the rate limit is not logged: %s", relay.logs)
			}
		})
	}
}

func TestEndlessRateLimitStopsAtTheTimeout(t *testing.T) {
	server, _ := rateLimitedDiscord(t, 1000, "0")
	webhook := newDiscordWebhook(server.URL+stagePath, newDiscordClient())
	webhook.timeout = 2 * minRateLimitWait

	start := time.Now()
	if err := webhook.send(context.Background(), "x"); err == nil {
		t.Error("send reported success")
	}
	if took := time.Since(start); took > webhook.timeout+time.Second {
		t.Errorf("send took %s, timeout %s", took, webhook.timeout)
	}
}
