// Package sentrywatch reads Sentry's API on a schedule, on production only,
// and posts a Discord notice when a problem is new, when a resolved problem
// is back, and when a known problem spikes. A notice carries Sentry's IDs, a
// count and the issue's link: no error text leaves Sentry.
package sentrywatch

import (
	"fmt"
	"strings"

	"psychic-homily-backend/internal/config"
)

const (
	// TokenEnvVar holds the read-only Sentry token the watch authenticates
	// with. Unset, the watch is off.
	TokenEnvVar = "SENTRY_READ_TOKEN"

	// sentryAPIBase is the only host the token is sent to.
	sentryAPIBase = "https://sentry.io"

	// organizationSlug is the Sentry organization the watch reads.
	organizationSlug = "psychic-homily"
)

// offReason returns why the watch must stay off, or "" when it may run: it
// runs only with ENVIRONMENT=production, a usable token and Discord notices
// configured. The reason names variables and rules, never a value.
func offReason(getenv func(string) string, discordConfigured bool) string {
	var reasons []string
	if env := getenv(config.EnvEnvironment); env != config.EnvProduction {
		reasons = append(reasons, fmt.Sprintf("%s is %q, not %q", config.EnvEnvironment, env, config.EnvProduction))
	}
	switch token := getenv(TokenEnvVar); {
	case token == "":
		reasons = append(reasons, TokenEnvVar+" is not set")
	case !visibleASCII(token):
		reasons = append(reasons, TokenEnvVar+" holds a character outside visible ASCII")
	}
	if !discordConfigured {
		reasons = append(reasons, "Discord notices are not configured")
	}
	return strings.Join(reasons, "; ")
}

// visibleASCII reports whether s holds only the printable ASCII characters
// '!' through '~', the set an HTTP header value carries unchanged.
func visibleASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '!' || s[i] > '~' {
			return false
		}
	}
	return true
}
