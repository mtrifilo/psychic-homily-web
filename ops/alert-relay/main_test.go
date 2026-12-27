package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The webhook variables reach the channels they are named for, through the same
// checks and wiring as in production. No request leaves the process.
func TestConfiguredWebhooksReceiveTheirAlerts(t *testing.T) {
	env := validEnv()
	cfg, err := loadConfig(func(name string) string { return env[name] })
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	var sentTo string
	client := newDiscordClient()
	client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sentTo = r.URL.String()
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: r}, nil
	})
	relay := testRelay{relay: newRelayFromConfig(cfg, client, slog.New(slog.NewJSONHandler(io.Discard, nil)))}

	for environment, variable := range map[string]string{
		"stage":      envStageWebhook,
		"production": envProductionWebhook,
	} {
		if rec := relay.postText(deploymentPayload(environment)); rec.Code != http.StatusNoContent {
			t.Errorf("%s: status = %d, want 204", environment, rec.Code)
		}
		if want := env[variable] + "?wait=true"; sentTo != want {
			t.Errorf("%s alert sent to %s, want %s", environment, sentTo, want)
		}
	}
}

func TestServerListensOnConfiguredPort(t *testing.T) {
	if got := newServer("9999", nil).Addr; got != ":9999" {
		t.Errorf("Addr = %q, want :9999", got)
	}
}

func TestMisdirectedAlertsAreLogged(t *testing.T) {
	for _, tt := range []struct {
		method, path, secret string
		wantLog              bool
	}{
		{http.MethodPost, "/", testSecret, true},
		{http.MethodPost, "/railway/", testSecret, true},
		{http.MethodPut, "/railway", testSecret, true},
		{http.MethodGet, "/wp-login.php", "", false},
	} {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			relay := newTestRelay("http://unused.invalid")
			req := httptest.NewRequest(tt.method, tt.path, nil)
			req.Header.Set(secretHeader, tt.secret)
			relay.ServeHTTP(httptest.NewRecorder(), req)
			if got := strings.Contains(relay.logs.String(), "alert refused: wrong path or method"); got != tt.wantLog {
				t.Errorf("logged = %t, want %t: %s", got, tt.wantLog, relay.logs)
			}
		})
	}
}
