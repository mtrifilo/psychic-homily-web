// Package pagerefresh drains page_refresh_queue: on a short schedule it claims
// the "this entity changed" facts the database triggers record, maps them to
// the frontend's out-of-band revalidation contract, and posts them to
// POST /api/internal/revalidate so cached pages re-render.
package pagerefresh

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"psychic-homily-backend/internal/config"
)

const (
	// TargetURLEnvVar holds the frontend origin the sender posts to.
	TargetURLEnvVar = "PAGE_REFRESH_TARGET_URL"

	// SecretEnvVar holds the value sent in secretHeader.
	SecretEnvVar = "PAGE_REFRESH_SECRET"

	// VercelBypassEnvVar holds an optional Vercel deployment-protection bypass
	// value, sent in vercelBypassHeader only when set.
	VercelBypassEnvVar = "PAGE_REFRESH_VERCEL_BYPASS"

	// DisableEnvVar set to "1" keeps the loop from starting at all: no sends,
	// no expiry and no pruning.
	DisableEnvVar = "DISABLE_PAGE_REFRESH"

	// revalidatePath is the receiver's route, appended to the target origin.
	revalidatePath = "/api/internal/revalidate"
)

// settings is what a run needs to send. The zero value sends nothing.
type settings struct {
	// endpoint is the target origin plus revalidatePath.
	endpoint string
	secret   string
	// bypass is empty when VercelBypassEnvVar is unset.
	bypass string
}

// settingsFromEnv reads the sender's settings. It returns a non-empty
// standDown when the loop must send nothing; the reason names variables and
// rules, never a value. Neither secret is trimmed: the receiver compares the
// header with its own copy as stored, so the backend sends the value exactly
// as configured, and a value with a character outside visible ASCII (a
// trailing newline from a paste, for example) cannot travel in a header and
// is refused here instead of failing every request.
func settingsFromEnv(getenv func(string) string) (s settings, standDown string) {
	var reasons []string

	target := strings.TrimSpace(getenv(TargetURLEnvVar))
	origin := ""
	switch {
	case target == "":
		reasons = append(reasons, TargetURLEnvVar+" is not set")
	default:
		var ok bool
		if origin, ok = targetOrigin(target); !ok {
			reasons = append(reasons, TargetURLEnvVar+" is not an origin: it must be https://host[:port] "+
				"(http only for a loopback host), with no path, query, fragment or user info")
		}
	}

	secret := getenv(SecretEnvVar)
	switch {
	case secret == "":
		reasons = append(reasons, SecretEnvVar+" is not set")
	case len(secret) < config.MinInternalSecretLength:
		reasons = append(reasons, fmt.Sprintf("%s is shorter than %d characters", SecretEnvVar, config.MinInternalSecretLength))
	case !visibleASCII(secret):
		reasons = append(reasons, SecretEnvVar+" holds a character outside visible ASCII")
	}

	bypass := getenv(VercelBypassEnvVar)
	if bypass != "" && !visibleASCII(bypass) {
		reasons = append(reasons, VercelBypassEnvVar+" holds a character outside visible ASCII")
	}

	if len(reasons) > 0 {
		return settings{}, strings.Join(reasons, "; ")
	}
	return settings{endpoint: origin + revalidatePath, secret: secret, bypass: bypass}, ""
}

// targetOrigin returns raw as scheme://host[:port] when it is an https origin,
// or an http origin on a loopback host, with nothing after the host but an
// optional trailing slash. Anything else is refused rather than repaired, so a
// value that names a path or carries credentials never becomes a request.
func targetOrigin(raw string) (string, bool) {
	if strings.ContainsAny(raw, "#?") {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil || u.Host == "" || u.Hostname() == "" {
		return "", false
	}
	if u.Path != "" && u.Path != "/" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	switch {
	case scheme == "https":
	case scheme == "http" && isLoopbackHost(u.Hostname()):
	default:
		return "", false
	}
	return scheme + "://" + u.Host, true
}

// isLoopbackHost reports whether host is localhost or a loopback address.
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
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
