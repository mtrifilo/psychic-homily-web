package config

import (
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	EnvProduction  = "production"
	EnvStage       = "stage"
	EnvDevelopment = "development"
)

// Environment variable constants
const (
	// Core
	EnvEnvironment = "ENVIRONMENT"

	// Server
	EnvAPIAddr = "API_ADDR"

	// Database
	EnvDatabaseURL              = "DATABASE_URL"
	EnvDBMaxOpenConns           = "DB_MAX_OPEN_CONNS"
	EnvDBMaxIdleConns           = "DB_MAX_IDLE_CONNS"
	EnvDBConnMaxLifetimeMinutes = "DB_CONN_MAX_LIFETIME_MINUTES"

	// OAuth
	EnvGoogleClientID     = "GOOGLE_CLIENT_ID"
	EnvGoogleClientSecret = "GOOGLE_CLIENT_SECRET"
	EnvGoogleCallbackURL  = "GOOGLE_CALLBACK_URL"
	EnvGitHubClientID     = "GITHUB_CLIENT_ID"
	EnvGitHubClientSecret = "GITHUB_CLIENT_SECRET"
	EnvGitHubCallbackURL  = "GITHUB_CALLBACK_URL"
	EnvOAuthSecretKey     = "OAUTH_SECRET_KEY"

	// JWT
	EnvJWTSecretKey   = "JWT_SECRET_KEY"
	EnvJWTExpiryHours = "JWT_EXPIRY_HOURS"

	// Session
	EnvSessionPath     = "SESSION_PATH"
	EnvSessionDomain   = "SESSION_DOMAIN"
	EnvSessionMaxAge   = "SESSION_MAX_AGE"
	EnvSessionHTTPOnly = "SESSION_HTTP_ONLY"
	EnvSessionSecure   = "SESSION_SECURE"
	EnvSessionSameSite = "SESSION_SAME_SITE"

	// CORS
	EnvCORSAllowedOrigins = "CORS_ALLOWED_ORIGINS"

	// Email (Resend)
	// RESEND_API_KEY: Your Resend API key (e.g., "re_123abc...")
	// FROM_EMAIL: Sender email address (e.g., "noreply@psychichomily.com")
	// FRONTEND_URL: Base URL for email links (e.g., "http://localhost:3000" or "https://psychichomily.com")
	EnvResendAPIKey = "RESEND_API_KEY"
	EnvFromEmail    = "FROM_EMAIL"
	EnvFrontendURL  = "FRONTEND_URL"

	// BACKEND_PUBLIC_URL: the origin browsers and OAuth providers reach this
	// backend at (e.g. "http://localhost:61001"). When set it is the origin
	// of every backend-hosted URL; see ResolveBackendOrigin.
	EnvBackendPublicURL = "BACKEND_PUBLIC_URL"

	// Discord
	EnvDiscordWebhookURL = "DISCORD_WEBHOOK_URL"
	EnvDiscordEnabled    = "DISCORD_NOTIFICATIONS_ENABLED"

	// Music Discovery
	EnvInternalAPISecret     = "INTERNAL_API_SECRET"
	EnvMusicDiscoveryEnabled = "MUSIC_DISCOVERY_ENABLED"

	// WebAuthn / Passkeys
	EnvWebAuthnRPID          = "WEBAUTHN_RP_ID"
	EnvWebAuthnRPDisplayName = "WEBAUTHN_RP_NAME"
	EnvWebAuthnRPOrigins     = "WEBAUTHN_RP_ORIGINS"

	// Apple Sign In
	EnvAppleBundleID = "APPLE_BUNDLE_ID"

	// Anthropic AI
	EnvAnthropicAPIKey = "ANTHROPIC_API_KEY"

	// Spotify (image enrichment — client-credentials flow; PSY-1185)
	EnvSpotifyClientID     = "SPOTIFY_CLIENT_ID"
	EnvSpotifyClientSecret = "SPOTIFY_CLIENT_SECRET"

	// Discogs (image enrichment — token auth; PSY-1216)
	EnvDiscogsToken = "DISCOGS_TOKEN"

	// SeatGeek (show enrichment, client id only)
	EnvSeatGeekClientID = "SEATGEEK_CLIENT_ID"

	// Personal calendar and follows feeds
	EnvCalendarRetiredLinkNoticeEnabled = "CALENDAR_RETIRED_LINK_NOTICE_ENABLED"

	// Hidden features: built, switched off until there is demand. The
	// frontend reads NEXT_PUBLIC_ variables of the same names.
	EnvDiscussionsEnabled = "DISCUSSIONS_ENABLED"
	EnvFieldNotesEnabled  = "FIELD_NOTES_ENABLED"
)

// Config holds all configuration for the application
type Config struct {
	// sessionLifetimeErr is why JWT_EXPIRY_HOURS was unusable, for Validate;
	// nil when the variable is unset or valid.
	sessionLifetimeErr error

	Server         ServerConfig
	CORS           CORSConfig
	OAuth          OAuthConfig
	Database       DatabaseConfig
	JWT            JWTConfig
	Session        SessionConfig
	Email          EmailConfig
	Discord        DiscordConfig
	MusicDiscovery MusicDiscoveryConfig
	WebAuthn       WebAuthnConfig
	Apple          AppleConfig
	Anthropic      AnthropicConfig
	Spotify        SpotifyConfig
	Discogs        DiscogsConfig
	SeatGeek       SeatGeekConfig
	Calendar       CalendarConfig
	Features       FeaturesConfig
}

// FeaturesConfig holds the switches for features that are built but hidden.
// Each is off unless its variable is set to a true value, so a deploy that
// never heard of a switch hides its feature. Off means the feature's public
// read and write routes answer 404; its admin moderation routes stay.
type FeaturesConfig struct {
	// Discussions is the comment thread on entity pages.
	Discussions bool
	// FieldNotes is show reviews, listed on the show, its venue and the
	// author's profile.
	FieldNotes bool
}

// CalendarConfig holds configuration for the personal calendar and follows
// feeds.
type CalendarConfig struct {
	// RetiredLinkNoticeEnabled makes a retired feed address answer 200 with a
	// notice (a calendar with one dated note, or an Atom feed with one entry)
	// saying why the link stopped, in place of the 401 an address the site
	// does not know gets. Off by default: retired addresses are remembered
	// either way, and the switch decides only how they are answered.
	RetiredLinkNoticeEnabled bool
}

// AppleConfig holds Sign in with Apple configuration
type AppleConfig struct {
	BundleID string // iOS app bundle ID for audience validation
}

// AnthropicConfig holds Anthropic API configuration
type AnthropicConfig struct {
	APIKey string
}

// SpotifyConfig holds Spotify Web API credentials for the client-credentials
// (app-only) flow used by the image-enrichment backfill (PSY-1185). Empty in
// local dev / CI; the backfill cmd fails fast at runtime when they're unset.
// The server itself does not call Spotify, so Validate() deliberately does NOT
// enforce these — adding them as a server-startup requirement would couple every
// deploy to a credential the running service never uses.
type SpotifyConfig struct {
	ClientID     string
	ClientSecret string
}

// DiscogsConfig holds the Discogs token used by the cover-art enrichment backfill
// (PSY-1216) for token-authed search + image fields. Empty in local dev / CI; the
// backfill cmd runs CAA-only when it is unset. Like SpotifyConfig, the server
// never calls Discogs, so Validate() deliberately does NOT enforce it.
type DiscogsConfig struct {
	Token string
}

// SeatGeekConfig holds the SeatGeek client id used by show enrichment. It is
// optional: enrichment skips SeatGeek when it is empty, so Validate does not
// require it.
type SeatGeekConfig struct {
	ClientID string
}

// DiscordConfig holds Discord webhook configuration for admin notifications
type DiscordConfig struct {
	WebhookURL string
	Enabled    bool
}

// MusicDiscoveryConfig holds configuration for automatic music discovery
type MusicDiscoveryConfig struct {
	InternalAPISecret string
	Enabled           bool
	FrontendURL       string
}

// WebAuthnConfig holds WebAuthn/passkey configuration
type WebAuthnConfig struct {
	RPID          string   // Relying Party ID (e.g., "localhost" or "psychichomily.com")
	RPDisplayName string   // Relying Party display name (e.g., "Psychic Homily")
	RPOrigins     []string // Allowed origins for WebAuthn (e.g., ["https://psychichomily.com"])
}

// EmailConfig holds email-related configuration (Resend)
type EmailConfig struct {
	ResendAPIKey string
	FromEmail    string
	FrontendURL  string
}

// ServerConfig holds server-related configuration
type ServerConfig struct {
	Addr     string
	LogLevel string
	// BackendPublicURL is BACKEND_PUBLIC_URL as set, blank when unset; read
	// it through Config.BackendOrigin.
	BackendPublicURL string
}

// CORSConfig holds CORS-related configuration
type CORSConfig struct {
	AllowedOrigins   []string
	AllowedMethods   []string
	AllowedHeaders   []string
	AllowCredentials bool
}

// OAuthConfig holds OAuth-related configuration
type OAuthConfig struct {
	GoogleClientID     string `env:"GOOGLE_CLIENT_ID"`
	GoogleClientSecret string `env:"GOOGLE_CLIENT_SECRET"`
	GoogleCallbackURL  string `env:"GOOGLE_CALLBACK_URL"`
	GitHubClientID     string `env:"GITHUB_CLIENT_ID"`
	GitHubClientSecret string `env:"GITHUB_CLIENT_SECRET"`
	GitHubCallbackURL  string `env:"GITHUB_CALLBACK_URL"`
	SecretKey          string `env:"OAUTH_SECRET_KEY" envDefault:"your-secret-key-change-in-production"`
}

// Pool defaults. These are a share of a Postgres connection ceiling this
// process does not own and cannot read, which is why every one of them is an
// env var: a deployment-topology fact belongs in config, so a correction is a
// variable change rather than a deploy.
//
// PostgreSQL's own default max_connections is 100. Sizing against that leaves
// the API a fifth of it and 80 connections for everything else that shares the
// instance: the migration runner on every deploy, the CLIs, and a human's psql
// session during an incident. Raise DB_MAX_OPEN_CONNS once the deployed
// ceiling has been read, not before.
//
// A pool that is too small queues; a pool that is too large refuses. Queuing is
// the failure this picks.
const (
	// DefaultDBMaxOpenConns is the ceiling on connections this process holds
	// open at once, counting in-use and idle.
	DefaultDBMaxOpenConns = 20

	// DefaultDBMaxIdleConns is how many of those stay open when unused. Idle
	// connections are what make a burst cheap, so this is half the open ceiling
	// rather than the database/sql default of 2, which would have a burst open
	// and close a connection per unit of work.
	DefaultDBMaxIdleConns = 10

	// DefaultDBConnMaxLifetimeMinutes retires a connection on a fixed schedule.
	// A pooled connection sits behind a proxy that can drop it without either
	// end noticing, and a long-lived server otherwise keeps handing out sockets
	// that are already dead.
	DefaultDBConnMaxLifetimeMinutes = 30
)

// DatabaseConfig holds database-related configuration
type DatabaseConfig struct {
	URL string

	// MaxOpenConns, MaxIdleConns and ConnMaxLifetime are applied to the
	// database/sql pool behind GORM by db.applyPoolBounds, whose doc carries the
	// argument for bounding it at all.
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
}

// DefaultSessionLifetimeHours is the session lifetime when JWT_EXPIRY_HOURS
// is unset: 60 days.
const DefaultSessionLifetimeHours = 60 * 24

// MaxSessionLifetimeHours is the longest lifetime JWT_EXPIRY_HOURS may set:
// 400 days, the most a browser keeps a cookie (RFC 6265bis, Chromium). Past it
// the cookie would expire before the token it carries.
const MaxSessionLifetimeHours = 400 * 24

// JWTConfig holds JWT-related configuration
type JWTConfig struct {
	SecretKey string `env:"JWT_SECRET_KEY"`
	// Expiry is the session lifetime in hours; Load defaults it to
	// DefaultSessionLifetimeHours. The session JWT's exp and the auth cookie's
	// Expires are both derived from it through SessionLifetime, so the two
	// cannot disagree.
	Expiry int64 `env:"JWT_EXPIRY_HOURS"`
}

// SessionLifetime is how long a session lasts, as a duration.
func (j JWTConfig) SessionLifetime() time.Duration {
	return time.Duration(j.Expiry) * time.Hour
}

// SessionLifetimeSeconds is SessionLifetime in whole seconds, the unit
// expires_in is reported in.
func (j JWTConfig) SessionLifetimeSeconds() int {
	return int(j.SessionLifetime() / time.Second)
}

// sessionRenewalAfterCeiling is the most a session ages before the profile
// asks the client to renew it.
const sessionRenewalAfterCeiling = 24 * time.Hour

// SessionRenewalAfter is how old a session is before the profile asks the
// client to renew it: a day, or half the lifetime when that is shorter, so a
// short lifetime on a test stack still renews before it expires. It bounds two
// things against each other: a returning viewer costs at most one renewal
// request a day, and the session's sliding clock lags their last visit by
// less than that.
func (j JWTConfig) SessionRenewalAfter() time.Duration {
	if half := j.SessionLifetime() / 2; half < sessionRenewalAfterCeiling {
		return half
	}
	return sessionRenewalAfterCeiling
}

// SessionConfig holds session-related configuration
type SessionConfig struct {
	Path   string `env:"SESSION_PATH" envDefault:"/"`
	Domain string `env:"SESSION_DOMAIN" envDefault:""`
	// MaxAge bounds the OAuth handshake cookie store (internal/auth/goth.go),
	// not the signed-in session; that is JWTConfig.Expiry.
	MaxAge   int    `env:"SESSION_MAX_AGE" envDefault:"86400"`
	HttpOnly bool   `env:"SESSION_HTTP_ONLY" envDefault:"true"`
	Secure   bool   `env:"SESSION_SECURE" envDefault:"false"`
	SameSite string `env:"SESSION_SAME_SITE" envDefault:"lax"`
}

// GetSameSite returns the http.SameSite value for the session configuration.
func (s SessionConfig) GetSameSite() http.SameSite {
	switch strings.ToLower(s.SameSite) {
	case "strict":
		return http.SameSiteStrictMode
	case "none":
		return http.SameSiteNoneMode
	default:
		return http.SameSiteLaxMode
	}
}

// AuthCookieName is the name of the authentication cookie
const AuthCookieName = "auth_token"

// NewSessionCookie is the auth cookie carrying token. It expires when the
// token does: both lifetimes are JWT.SessionLifetime, and no caller can pass
// another. SessionConfig.ClearAuthCookie is its counterpart: a browser drops
// the cookie only when the clearing cookie's Path and Domain match these.
func (c *Config) NewSessionCookie(token string) http.Cookie {
	return http.Cookie{
		Name:     AuthCookieName,
		Value:    token,
		Path:     c.Session.Path,
		Domain:   c.Session.Domain,
		HttpOnly: c.Session.HttpOnly,
		Secure:   c.Session.Secure,
		SameSite: c.Session.GetSameSite(),
		Expires:  time.Now().Add(c.JWT.SessionLifetime()),
	}
}

// ClearAuthCookie creates a cookie that clears the authentication token set by
// Config.NewSessionCookie; Path and Domain must stay identical to that cookie's
// or the browser keeps the session.
func (s SessionConfig) ClearAuthCookie() http.Cookie {
	return http.Cookie{
		Name:     AuthCookieName,
		Value:    "",
		Path:     s.Path,
		Domain:   s.Domain,
		HttpOnly: s.HttpOnly,
		Secure:   s.Secure,
		SameSite: http.SameSiteStrictMode,
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
	}
}

// Update your Load() function to make CORS configurable
func Load() (*Config, error) {
	// Debug: Check if OAUTH_SECRET_KEY is being loaded
	oauthSecretKey := GetEnv(EnvOAuthSecretKey, "your-secret-key-here")

	// Get CORS origins from environment or use defaults
	corsOrigins := getCORSOrigins()
	serverAddr := serverAddrFromEnv()
	backendPublicURL := os.Getenv(EnvBackendPublicURL)
	frontendURL := getFrontendURL()
	backendURL := ResolveBackendOrigin(frontendURL, backendPublicURL, serverAddr)

	sessionHours, sessionHoursErr := sessionLifetimeHoursFromEnv()

	cfg := &Config{
		Server: ServerConfig{
			Addr:             serverAddr,
			BackendPublicURL: backendPublicURL,
		},
		CORS: CORSConfig{
			AllowedOrigins:   corsOrigins,
			AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
			AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-Requested-With", "Origin", "Access-Control-Request-Method", "Access-Control-Request-Headers"},
			AllowCredentials: true,
		},
		OAuth: OAuthConfig{
			GoogleClientID:     GetEnv(EnvGoogleClientID, ""),
			GoogleClientSecret: GetEnv(EnvGoogleClientSecret, ""),
			GoogleCallbackURL:  GetEnv(EnvGoogleCallbackURL, backendURL+"/auth/callback/google"),
			GitHubClientID:     GetEnv(EnvGitHubClientID, ""),
			GitHubClientSecret: GetEnv(EnvGitHubClientSecret, ""),
			GitHubCallbackURL:  GetEnv(EnvGitHubCallbackURL, backendURL+"/auth/callback/github"),
			SecretKey:          oauthSecretKey,
		},
		Database: databaseConfigFromEnv(),
		JWT: JWTConfig{
			SecretKey: GetEnv(EnvJWTSecretKey, "your-super-secret-jwt-key-32-chars-minimum"),
			Expiry:    sessionHours,
		},
		Session: SessionConfig{
			Path:     GetEnv(EnvSessionPath, "/"),
			Domain:   GetEnv(EnvSessionDomain, ""),
			MaxAge:   getEnvAsInt(EnvSessionMaxAge, 86400),
			HttpOnly: getEnvAsBool(EnvSessionHTTPOnly, true),
			Secure:   getEnvAsBool(EnvSessionSecure, false),
			SameSite: GetEnv(EnvSessionSameSite, "lax"),
		},
		Email: EmailConfig{
			ResendAPIKey: GetEnv(EnvResendAPIKey, ""),
			FromEmail:    GetEnv(EnvFromEmail, "noreply@psychichomily.com"),
			FrontendURL:  frontendURL,
		},
		Discord: DiscordConfig{
			WebhookURL: GetEnv(EnvDiscordWebhookURL, ""),
			Enabled:    getEnvAsBool(EnvDiscordEnabled, false),
		},
		MusicDiscovery: MusicDiscoveryConfig{
			InternalAPISecret: GetEnv(EnvInternalAPISecret, ""),
			Enabled:           getEnvAsBool(EnvMusicDiscoveryEnabled, false),
			FrontendURL:       frontendURL,
		},
		WebAuthn: WebAuthnConfig{
			RPID:          getWebAuthnRPID(),
			RPDisplayName: GetEnv(EnvWebAuthnRPDisplayName, "Psychic Homily"),
			RPOrigins:     getWebAuthnOrigins(),
		},
		Apple: AppleConfig{
			BundleID: GetEnv(EnvAppleBundleID, "com.psychichomily.ios"),
		},
		Anthropic: AnthropicConfig{
			APIKey: GetEnv(EnvAnthropicAPIKey, ""),
		},
		Spotify: SpotifyConfig{
			ClientID:     GetEnv(EnvSpotifyClientID, ""),
			ClientSecret: GetEnv(EnvSpotifyClientSecret, ""),
		},
		Discogs: DiscogsConfig{
			Token: GetEnv(EnvDiscogsToken, ""),
		},
		SeatGeek: SeatGeekConfig{
			ClientID: GetEnv(EnvSeatGeekClientID, ""),
		},
		Calendar: CalendarConfig{
			RetiredLinkNoticeEnabled: getEnvAsBool(EnvCalendarRetiredLinkNoticeEnabled, false),
		},
		Features: FeaturesConfig{
			Discussions: getEnvAsBool(EnvDiscussionsEnabled, false),
			FieldNotes:  getEnvAsBool(EnvFieldNotesEnabled, false),
		},
	}
	cfg.sessionLifetimeErr = sessionHoursErr

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("configuration validation failed: %w", err)
	}

	return cfg, nil
}

// getFrontendURL returns FRONTEND_URL without surrounding whitespace or
// trailing slashes, or the environment's default frontend when it is blank.
func getFrontendURL() string {
	if frontendURL := normalizeURL(os.Getenv(EnvFrontendURL)); frontendURL != "" {
		return frontendURL
	}

	env := os.Getenv(EnvEnvironment)
	switch env {
	case EnvProduction:
		return "https://psychichomily.com"
	case EnvStage:
		return "https://stage.psychichomily.com"
	default:
		return "http://localhost:3000"
	}
}

// getCORSOrigins returns CORS_ALLOWED_ORIGINS verbatim when it is set.
// Otherwise it returns the environment's default origins plus the frontend
// URL's origin, so a frontend on any port is allowed without listing it twice.
func getCORSOrigins() []string {
	if corsEnv := os.Getenv(EnvCORSAllowedOrigins); corsEnv != "" {
		return strings.Split(corsEnv, ",")
	}

	origins := defaultCORSOrigins()
	if origin, ok := URLOrigin(getFrontendURL()); ok && !slices.Contains(origins, origin) {
		origins = append(origins, origin)
	}
	return origins
}

// URLOrigin returns the scheme://host[:port] origin of rawURL, the form a
// browser sends in the Origin header. ok is false when rawURL has no scheme
// or host. Scheme and host are returned as parsed, without case or port
// normalisation: the OAuth link origin check compares a Referer through it.
func URLOrigin(rawURL string) (origin string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", false
	}
	return u.Scheme + "://" + u.Host, true
}

// defaultCORSOrigins returns the allowed origins for the current ENVIRONMENT
// when CORS_ALLOWED_ORIGINS is unset.
func defaultCORSOrigins() []string {
	env := os.Getenv(EnvEnvironment)
	if env == EnvProduction {
		return []string{
			"https://psychichomily.com",
			"https://www.psychichomily.com",
		}
	}

	if env == EnvStage {
		return []string{
			"https://stage.psychichomily.com",
			"https://www.stage.psychichomily.com",
		}
	}

	if env == EnvDevelopment {
		return []string{
			"http://localhost:3000",
			"http://localhost:5173",
			"http://localhost:1313", // Hugo dev server
		}
	}

	// Development defaults
	return []string{
		"https://psychichomily.com",
		"https://www.psychichomily.com",
		"http://localhost:3000",
		"http://localhost:5173",
		"http://localhost:1313", // Hugo dev server
	}
}

// LighthouseBypassHeader is the Vercel SSO automation-bypass header the
// /explore Lighthouse perf gate (.github/workflows/lighthouse-explore.yml)
// injects into EVERY request via Lighthouse extraHeaders — including the
// cross-origin calls to the stage API. Without it in the CORS allowlist
// those calls fail preflight, the client retries, and the network never
// goes quiet so TTI blows the budget (PSY-929).
const LighthouseBypassHeader = "X-Vercel-Protection-Bypass"

// CORSAllowedHeaders returns the configured CORS request headers, adding
// the Lighthouse bypass header in NON-production only. Production stays
// tight — real clients never send that header, so it must not widen the
// prod allowlist (mirrors the !isProduction `.vercel.app` origin guard in
// cmd/server/main.go). Does not mutate base.
func CORSAllowedHeaders(base []string, isProduction bool) []string {
	if isProduction {
		return base
	}
	out := make([]string, len(base), len(base)+1)
	copy(out, base)
	return append(out, LighthouseBypassHeader)
}

// CORSExposedHeaders returns the response headers a cross-origin browser may
// read beyond the CORS-safelisted set. Retry-After is the only entry: it tells
// a rate-limited client when to retry. Every other
// non-safelisted response header stays unreadable cross-origin. Returns a new
// slice on each call so no caller can mutate the shared list.
func CORSExposedHeaders() []string {
	return []string{"Retry-After"}
}

// getWebAuthnRPID returns the WebAuthn Relying Party ID based on environment
func getWebAuthnRPID() string {
	if rpID := os.Getenv(EnvWebAuthnRPID); rpID != "" {
		return rpID
	}

	env := os.Getenv(EnvEnvironment)
	switch env {
	case EnvProduction:
		return "psychichomily.com"
	case EnvStage:
		return "stage.psychichomily.com"
	default:
		return "localhost"
	}
}

// getWebAuthnOrigins returns the allowed WebAuthn origins based on environment
func getWebAuthnOrigins() []string {
	if origins := os.Getenv(EnvWebAuthnRPOrigins); origins != "" {
		return strings.Split(origins, ",")
	}

	// Default to frontend URL
	return []string{getFrontendURL()}
}

// placeholderSecrets contains default placeholder values that must not be used in production.
var placeholderSecrets = []string{
	"your-secret-key-here",
	"your-secret-key-change-in-production",
	"your-super-secret-jwt-key-32-chars-minimum",
}

// MinInternalSecretLength is the shortest secret this backend accepts for a
// credential that authenticates a call between its own services.
const MinInternalSecretLength = 32

// minInternalAPISecretLength is the minimum length required for INTERNAL_API_SECRET
// in deployed environments. It guards the admin-bypass path on the artist
// Bandcamp/Spotify mutation endpoints against weak or unset secrets.
const minInternalAPISecretLength = MinInternalSecretLength

// Validate checks that security-critical secrets are not placeholder defaults.
// Skips validation only for explicit "development" environment or local database URLs.
func (c *Config) Validate() error {
	env := os.Getenv(EnvEnvironment)

	// Explicit development mode — skip validation
	if env == EnvDevelopment {
		return nil
	}

	// ENVIRONMENT not set: check if we appear to be in a deployed context.
	// A non-localhost DATABASE_URL without an explicit ENVIRONMENT is a misconfiguration.
	if env == "" {
		dbURL := os.Getenv(EnvDatabaseURL)
		if dbURL == "" || strings.Contains(dbURL, "localhost") || strings.Contains(dbURL, "127.0.0.1") {
			return nil // Appears to be local development
		}
		return fmt.Errorf("ENVIRONMENT is not set but DATABASE_URL points to a remote host; set ENVIRONMENT explicitly (production, stage, or development)")
	}

	// A deployed environment with an unusable session lifetime refuses to
	// start rather than run on the default: the operator asked for a lifetime,
	// and quietly getting 60 days fails open.
	if (env == EnvProduction || env == EnvStage) && c.sessionLifetimeErr != nil {
		return fmt.Errorf("%w; set it or unset it for %s", c.sessionLifetimeErr, env)
	}

	// For production/stage, ensure secrets are not placeholders
	for _, placeholder := range placeholderSecrets {
		if c.JWT.SecretKey == placeholder {
			return fmt.Errorf("JWT_SECRET_KEY is using a placeholder default; set a unique secret for %s", env)
		}
		if c.OAuth.SecretKey == placeholder {
			return fmt.Errorf("OAUTH_SECRET_KEY is using a placeholder default; set a unique secret for %s", env)
		}
	}

	// The internal API secret bypasses the admin requirement on the artist
	// Bandcamp/Spotify mutation paths, so a weak or unset value is a privilege
	// escalation risk in a real deployment. Only enforce for production/stage:
	// test/CI run with the bypass disabled (an empty secret never matches in
	// the constant-time compare), so they need not supply it.
	if env == EnvProduction || env == EnvStage {
		if len(c.MusicDiscovery.InternalAPISecret) < minInternalAPISecretLength {
			return fmt.Errorf(
				"INTERNAL_API_SECRET must be set and at least %d characters for %s",
				minInternalAPISecretLength, env,
			)
		}
	}

	return nil
}

// GetEnv returns the value of an environment variable, or the default if unset.
// Default values are not logged to avoid leaking secrets.
func GetEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

// getEnvAsInt safely parses an environment variable as an integer.
// Returns the parsed integer if the env var exists and is valid,
// otherwise returns the provided default value.
func getEnvAsInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		intValue, err := strconv.Atoi(value)
		if err == nil {
			return intValue
		}
		log.Printf("Environment variable %s has invalid integer value, using default", key)
	}
	return defaultValue
}

// sessionLifetimeHoursFromEnv reads JWT_EXPIRY_HOURS. Unset means the
// default. A set value that is not an integer, is below 1 (every session would
// be expired as it is minted) or is above MaxSessionLifetimeHours also yields
// the default, plus the reason: Validate refuses to boot a deployed
// environment on it, as it does on a placeholder secret, so a typo cannot
// quietly turn the lifetime an operator asked for into the default.
func sessionLifetimeHoursFromEnv() (int64, error) {
	raw := os.Getenv(EnvJWTExpiryHours)
	if raw == "" {
		return DefaultSessionLifetimeHours, nil
	}
	hours, err := strconv.Atoi(raw)
	if err != nil || hours < 1 || hours > MaxSessionLifetimeHours {
		log.Printf("Environment variable %s must be an integer between 1 and %d (hours), using default %d",
			EnvJWTExpiryHours, MaxSessionLifetimeHours, DefaultSessionLifetimeHours)
		return DefaultSessionLifetimeHours, fmt.Errorf("%s must be an integer between 1 and %d (hours), got %q",
			EnvJWTExpiryHours, MaxSessionLifetimeHours, raw)
	}
	return int64(hours), nil
}

// databaseConfigFromEnv reads the connection string and the pool bounds.
//
// Every clamp exists for the same reason: for all three of these settings, a
// value database/sql treats as "no limit" is spelled with a number that looks
// like a small one. Zero or less max-open is UNLIMITED, zero or less lifetime is
// NEVER RETIRE, and a minutes value large enough to overflow the multiplication
// into a Duration wraps negative and lands on that same never-retire. Each of
// those is the state the setting exists to leave, so a value that would reach it
// falls back to the default and says so, rather than silently disabling the
// bound an operator was trying to tune.
//
// Idle is the exception and clamps rather than falls back: zero idle connections
// is a legitimate ask, and idle above open is reduced because database/sql
// reduces it silently, which would leave the logged pool shape describing a
// different pool from the one in effect.
func databaseConfigFromEnv() DatabaseConfig {
	maxOpen := getEnvAsInt(EnvDBMaxOpenConns, DefaultDBMaxOpenConns)
	if maxOpen < 1 {
		log.Printf("Environment variable %s must be at least 1 (0 or less means an unlimited pool), using default %d",
			EnvDBMaxOpenConns, DefaultDBMaxOpenConns)
		maxOpen = DefaultDBMaxOpenConns
	}

	maxIdle := getEnvAsInt(EnvDBMaxIdleConns, DefaultDBMaxIdleConns)
	if maxIdle < 0 {
		log.Printf("Environment variable %s cannot be negative, using 0 (retain no idle connections)",
			EnvDBMaxIdleConns)
		maxIdle = 0
	}
	if maxIdle > maxOpen {
		log.Printf("Environment variable %s (%d) exceeds %s (%d); using %d, which is what database/sql would enforce anyway",
			EnvDBMaxIdleConns, maxIdle, EnvDBMaxOpenConns, maxOpen, maxOpen)
		maxIdle = maxOpen
	}

	lifetimeMinutes := getEnvAsInt(EnvDBConnMaxLifetimeMinutes, DefaultDBConnMaxLifetimeMinutes)
	maxLifetimeMinutes := int(math.MaxInt64 / int64(time.Minute))
	if lifetimeMinutes < 1 || lifetimeMinutes > maxLifetimeMinutes {
		log.Printf("Environment variable %s must be between 1 and %d (outside that range means connections are never retired), using default %d",
			EnvDBConnMaxLifetimeMinutes, maxLifetimeMinutes, DefaultDBConnMaxLifetimeMinutes)
		lifetimeMinutes = DefaultDBConnMaxLifetimeMinutes
	}

	return DatabaseConfig{
		URL:             GetEnv(EnvDatabaseURL, "postgres://psychicadmin:secretpassword@localhost:5432/psychicdb?sslmode=disable"),
		MaxOpenConns:    maxOpen,
		MaxIdleConns:    maxIdle,
		ConnMaxLifetime: time.Duration(lifetimeMinutes) * time.Minute,
	}
}

// getEnvAsBool safely parses an environment variable as a boolean.
// Returns the parsed boolean if the env var exists and is valid,
// otherwise returns the provided default value.
func getEnvAsBool(key string, defaultValue bool) bool {
	if value := os.Getenv(key); value != "" {
		boolValue, err := strconv.ParseBool(value)
		if err == nil {
			return boolValue
		}
		log.Printf("Environment variable %s has invalid boolean value, using default", key)
	}
	return defaultValue
}
