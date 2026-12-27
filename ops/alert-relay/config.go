package main

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

const (
	envRelaySecret       = "RELAY_SECRET"
	envProductionWebhook = "DISCORD_PRODUCTION_WEBHOOK"
	envStageWebhook      = "DISCORD_STAGE_WEBHOOK"
	envPort              = "PORT"

	defaultPort = "8080"
)

// webhookPath is the path of a Discord webhook URL: a numeric id, then a token.
var webhookPath = regexp.MustCompile(`^/api/webhooks/([0-9]+)/[A-Za-z0-9_-]+$`)

type config struct {
	port              string
	relaySecret       string
	productionWebhook string
	stageWebhook      string
}

// loadConfig reads and checks every variable. Its errors name variables and
// never repeat a value, because they are logged.
func loadConfig(getenv func(string) string) (config, error) {
	cfg := config{
		port:              getenv(envPort),
		relaySecret:       getenv(envRelaySecret),
		productionWebhook: getenv(envProductionWebhook),
		stageWebhook:      getenv(envStageWebhook),
	}
	if cfg.port == "" {
		cfg.port = defaultPort
	}

	var problems []error
	switch {
	case strings.TrimSpace(cfg.relaySecret) == "":
		problems = append(problems, fmt.Errorf("%s is missing", envRelaySecret))
	case strings.TrimSpace(cfg.relaySecret) != cfg.relaySecret:
		// HTTP strips the space around a header value, so this secret could
		// never match and every alert would be refused.
		problems = append(problems, fmt.Errorf("%s starts or ends with white space", envRelaySecret))
	}

	productionID, err := webhookID(envProductionWebhook, cfg.productionWebhook)
	if err != nil {
		problems = append(problems, err)
	}
	stageID, err := webhookID(envStageWebhook, cfg.stageWebhook)
	if err != nil {
		problems = append(problems, err)
	}
	// The id decides which channel receives a message, so two spellings of one
	// webhook count as equal.
	if productionID != "" && productionID == stageID {
		problems = append(problems, fmt.Errorf("%s and %s are the same webhook", envProductionWebhook, envStageWebhook))
	}

	if len(problems) > 0 {
		return config{}, errors.Join(problems...)
	}
	return cfg, nil
}

// webhookID checks that raw is a Discord webhook URL and returns its id.
func webhookID(name, raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("%s is missing", name)
	}
	invalid := fmt.Errorf("%s is not an https discord.com or discordapp.com /api/webhooks/ URL", name)

	// url.Parse does not report a bare trailing "?" or "#", but either would
	// break the query that discordWebhook.post appends.
	if strings.ContainsAny(raw, "?#") {
		return "", invalid
	}
	// The parse error is dropped because its text holds the URL.
	u, err := url.Parse(raw)
	if err != nil {
		return "", invalid
	}
	host := strings.ToLower(u.Host)
	if u.Scheme != "https" || (host != "discord.com" && host != "discordapp.com") {
		return "", invalid
	}
	if u.User != nil {
		return "", invalid
	}
	match := webhookPath.FindStringSubmatch(u.EscapedPath())
	if match == nil {
		return "", invalid
	}
	return match[1], nil
}
