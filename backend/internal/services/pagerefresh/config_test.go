package pagerefresh

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Test values are built at runtime so no literal resembling a secret sits in
// the source.
var (
	testSecret = strings.Repeat("s", 40)
	testBypass = strings.Repeat("b", 32)
)

func envMap(m map[string]string) func(string) string {
	return func(key string) string { return m[key] }
}

func TestSettingsFromEnv_UsableSettingsSend(t *testing.T) {
	s, standDown := settingsFromEnv(envMap(map[string]string{
		TargetURLEnvVar: " https://psychichomily.com/ ",
		SecretEnvVar:    testSecret,
	}))
	require.Empty(t, standDown)
	assert.Equal(t, "https://psychichomily.com/api/internal/revalidate", s.endpoint)
	assert.Equal(t, testSecret, s.secret)
	assert.Empty(t, s.bypass, "the bypass header is not sent when its variable is unset")
}

func TestSettingsFromEnv_BypassIsCarriedWhenSet(t *testing.T) {
	s, standDown := settingsFromEnv(envMap(map[string]string{
		TargetURLEnvVar:    "https://stage.psychichomily.com",
		SecretEnvVar:       testSecret,
		VercelBypassEnvVar: testBypass,
	}))
	require.Empty(t, standDown)
	assert.Equal(t, testBypass, s.bypass)
}

func TestSettingsFromEnv_StandsDownAndNamesEveryReason(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"nothing set", map[string]string{},
			[]string{TargetURLEnvVar + " is not set", SecretEnvVar + " is not set"}},
		{"target unset", map[string]string{SecretEnvVar: testSecret},
			[]string{TargetURLEnvVar + " is not set"}},
		{"secret unset", map[string]string{TargetURLEnvVar: "https://psychichomily.com"},
			[]string{SecretEnvVar + " is not set"}},
		{"secret one under the floor", map[string]string{
			TargetURLEnvVar: "https://psychichomily.com", SecretEnvVar: strings.Repeat("s", 31)},
			[]string{SecretEnvVar + " is shorter than 32 characters"}},
		{"secret with a trailing newline", map[string]string{
			TargetURLEnvVar: "https://psychichomily.com", SecretEnvVar: testSecret + "\n"},
			[]string{SecretEnvVar + " holds a character outside visible ASCII"}},
		{"secret with a space", map[string]string{
			TargetURLEnvVar: "https://psychichomily.com", SecretEnvVar: testSecret + " x"},
			[]string{SecretEnvVar + " holds a character outside visible ASCII"}},
		{"bypass with a control character", map[string]string{
			TargetURLEnvVar: "https://psychichomily.com", SecretEnvVar: testSecret, VercelBypassEnvVar: "a\tb"},
			[]string{VercelBypassEnvVar + " holds a character outside visible ASCII"}},
		{"target with a path", map[string]string{
			TargetURLEnvVar: "https://psychichomily.com/api", SecretEnvVar: testSecret},
			[]string{TargetURLEnvVar + " is not an origin"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, standDown := settingsFromEnv(envMap(tc.env))
			assert.Equal(t, settings{}, s, "a standing-down sender has no settings")
			for _, want := range tc.want {
				assert.Contains(t, standDown, want)
			}
			for key, value := range tc.env {
				if key != TargetURLEnvVar && strings.TrimSpace(value) != "" {
					assert.NotContains(t, standDown, strings.TrimSpace(value), "the reason never carries %s's value", key)
				}
			}
		})
	}
}

func TestSettingsFromEnv_SecretAtTheFloorIsUsable(t *testing.T) {
	_, standDown := settingsFromEnv(envMap(map[string]string{
		TargetURLEnvVar: "https://psychichomily.com",
		SecretEnvVar:    strings.Repeat("s", 32),
	}))
	assert.Empty(t, standDown)
}

func TestTargetOrigin(t *testing.T) {
	accepted := map[string]string{
		"https://psychichomily.com":      "https://psychichomily.com",
		"https://psychichomily.com/":     "https://psychichomily.com",
		"HTTPS://psychichomily.com":      "https://psychichomily.com",
		"https://stage.example.com:8443": "https://stage.example.com:8443",
		"http://localhost:3000":          "http://localhost:3000",
		"http://127.0.0.1:3000/":         "http://127.0.0.1:3000",
		"http://[::1]:3000":              "http://[::1]:3000",
	}
	for raw, want := range accepted {
		got, ok := targetOrigin(raw)
		assert.True(t, ok, raw)
		assert.Equal(t, want, got, raw)
	}

	for _, raw := range []string{
		"psychichomily.com",
		"//psychichomily.com",
		"http://psychichomily.com",
		"ftp://psychichomily.com",
		"https://psychichomily.com/api/internal/revalidate",
		"https://psychichomily.com/x",
		"https://psychichomily.com?x=1",
		"https://psychichomily.com/?",
		"https://psychichomily.com#frag",
		"https://user:pw@psychichomily.com",
		"https://user@psychichomily.com",
		"https://",
		"https://:443",
		"mailto:someone@psychichomily.com",
		"https://psychichomily.com:notaport",
	} {
		_, ok := targetOrigin(raw)
		assert.False(t, ok, raw)
	}
}

// DISABLE_PAGE_REFRESH switches the loop off only when it is "1", like every
// other DISABLE_* flag.
func TestDisabled(t *testing.T) {
	assert.Equal(t, "DISABLE_PAGE_REFRESH", DisableEnvVar)
	for value, want := range map[string]bool{"1": true, " 1 ": true, "": false, "0": false, "true": false, "yes": false} {
		t.Run("value="+value, func(t *testing.T) {
			t.Setenv(DisableEnvVar, value)
			assert.Equal(t, want, Disabled())
		})
	}
}
