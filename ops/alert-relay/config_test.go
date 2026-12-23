package main

import (
	"strings"
	"testing"
)

func validEnv() map[string]string {
	return map[string]string{
		envRelaySecret:       testSecret,
		envProductionWebhook: "https://discord.com/api/webhooks/111/production-token",
		envStageWebhook:      "https://discordapp.com/api/webhooks/222/stage-token",
	}
}

func TestLoadConfigAcceptsValidVariables(t *testing.T) {
	env := validEnv()
	cfg, err := loadConfig(func(name string) string { return env[name] })
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.port != defaultPort {
		t.Errorf("port = %q, want the default %q", cfg.port, defaultPort)
	}

	env[envPort] = "9999"
	cfg, err = loadConfig(func(name string) string { return env[name] })
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.port != "9999" {
		t.Errorf("port = %q, want 9999", cfg.port)
	}
}

func TestLoadConfigRefuses(t *testing.T) {
	tests := []struct {
		name, variable, value string
	}{
		{"missing secret", envRelaySecret, ""},
		{"blank secret", envRelaySecret, "  "},
		{"secret with a trailing newline", envRelaySecret, "hush-value\n"},
		{"missing production webhook", envProductionWebhook, ""},
		{"missing stage webhook", envStageWebhook, ""},
		{"http", envStageWebhook, "http://discord.com/api/webhooks/222/hush-value"},
		{"other host", envStageWebhook, "https://example.com/api/webhooks/222/hush-value"},
		{"host suffix", envStageWebhook, "https://discord.com.example.com/api/webhooks/222/hush-value"},
		{"host prefix", envStageWebhook, "https://evildiscord.com/api/webhooks/222/hush-value"},
		{"port", envStageWebhook, "https://discord.com:8443/api/webhooks/222/hush-value"},
		{"user info", envStageWebhook, "https://discord.com@example.com/api/webhooks/222/hush-value"},
		{"user info on Discord", envStageWebhook, "https://user@discord.com/api/webhooks/222/hush-value"},
		{"other path", envStageWebhook, "https://discord.com/api/users/222/hush-value"},
		{"no token", envStageWebhook, "https://discord.com/api/webhooks/222"},
		{"path traversal", envStageWebhook, "https://discord.com/api/webhooks/222/../hush-value"},
		{"escaped slash", envStageWebhook, "https://discord.com/api/webhooks/222/hush-value%2Fx"},
		{"query", envStageWebhook, "https://discord.com/api/webhooks/222/hush-value?wait=false"},
		{"bare question mark", envStageWebhook, "https://discord.com/api/webhooks/222/hush-value?"},
		{"bare hash", envStageWebhook, "https://discord.com/api/webhooks/222/hush-value#"},
		{"does not parse", envStageWebhook, "https://discord.com/api/webhooks/222/hush-value\x7f"},
		{"same webhook on the other host", envStageWebhook, "https://discordapp.com/api/webhooks/111/hush-value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := validEnv()
			env[tt.variable] = tt.value
			_, err := loadConfig(func(name string) string { return env[name] })
			if err == nil {
				t.Fatal("loadConfig accepted the value")
			}
			if !strings.Contains(err.Error(), tt.variable) {
				t.Errorf("error %q does not name %s", err, tt.variable)
			}
			for _, value := range []string{"hush-value", testSecret, productionToken, stageToken, "api/webhooks/2", "api/webhooks/1"} {
				if strings.Contains(err.Error(), value) {
					t.Errorf("error %q holds a value", err)
				}
			}
		})
	}
}

func TestLoadConfigReportsEveryProblem(t *testing.T) {
	_, err := loadConfig(func(string) string { return "" })
	if err == nil {
		t.Fatal("loadConfig accepted no variables")
	}
	for _, name := range []string{envRelaySecret, envProductionWebhook, envStageWebhook} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
}
