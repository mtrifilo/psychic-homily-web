package sentrywatch

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/services/notification"
)

func envOf(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestOffReason(t *testing.T) {
	cases := []struct {
		name    string
		env     map[string]string
		discord bool
		want    string
	}{
		{"production with a token and Discord", map[string]string{"ENVIRONMENT": "production", TokenEnvVar: testToken}, true, ""},
		{"no token", map[string]string{"ENVIRONMENT": "production"}, true, "SENTRY_READ_TOKEN is not set"},
		{"stage", map[string]string{"ENVIRONMENT": "stage", TokenEnvVar: testToken}, true, `ENVIRONMENT is "stage", not "production"`},
		{"unset environment", map[string]string{TokenEnvVar: testToken}, true, `ENVIRONMENT is "", not "production"`},
		{"Discord off", map[string]string{"ENVIRONMENT": "production", TokenEnvVar: testToken}, false, "Discord notices are not configured"},
		{"token with a newline", map[string]string{"ENVIRONMENT": "production", TokenEnvVar: testToken + "\n"}, true,
			"SENTRY_READ_TOKEN holds a character outside visible ASCII"},
		{"stage and no token", map[string]string{"ENVIRONMENT": "stage"}, true,
			`ENVIRONMENT is "stage", not "production"; SENTRY_READ_TOKEN is not set`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := offReason(envOf(tc.env), tc.discord)
			assert.Equal(t, tc.want, got)
			assert.NotContains(t, got, testToken, "the reason never carries the token")
		})
	}
}

func discordFor(t *testing.T, webhook string) *notification.DiscordService {
	t.Helper()
	return notification.NewDiscordService(&config.Config{Discord: config.DiscordConfig{WebhookURL: webhook, Enabled: webhook != ""}})
}

// New builds no watch, so nothing is read and no loop starts, unless it is
// production with a token and Discord notices configured. A built watch
// reads only Sentry's API host; it is not started here.
func TestNew_OffUnlessProductionWithAToken(t *testing.T) {
	discord := discordFor(t, "http://127.0.0.1:1/webhook")

	t.Setenv("ENVIRONMENT", "production")
	t.Setenv(TokenEnvVar, "")
	w, reason := New(nil, discord)
	assert.Nil(t, w)
	assert.Equal(t, "SENTRY_READ_TOKEN is not set", reason)

	t.Setenv("ENVIRONMENT", "stage")
	t.Setenv(TokenEnvVar, testToken)
	w, reason = New(nil, discord)
	assert.Nil(t, w)
	assert.Equal(t, `ENVIRONMENT is "stage", not "production"`, reason)

	t.Setenv("ENVIRONMENT", "production")
	w, reason = New(nil, discordFor(t, ""))
	assert.Nil(t, w)
	assert.Equal(t, "Discord notices are not configured", reason)

	w, reason = New(nil, discord)
	require.NotNil(t, w)
	assert.Empty(t, reason)
	assert.Equal(t, "https://sentry.io", w.client.base)
}

// The boot lines: one when the watch is off, naming why, and one when it
// starts. Neither carries the token.
func TestBootLines(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))

	LogOff(logger, offReason(envOf(map[string]string{"ENVIRONMENT": "production"}), true))
	LogOff(logger, offReason(envOf(map[string]string{"ENVIRONMENT": "stage", TokenEnvVar: testToken}), true))

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	require.Len(t, lines, 2)
	assert.Contains(t, lines[0], `msg="sentry problem watch off: it reads nothing from Sentry and sends no Sentry notices" reason="SENTRY_READ_TOKEN is not set"`)
	assert.Contains(t, lines[1], `reason="ENVIRONMENT is \"stage\", not \"production\""`)
	assert.NotContains(t, buf.String(), testToken)
}
