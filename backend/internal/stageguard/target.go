// Package stageguard is the one place that decides whether a command is
// pointed at stage and whether an account is one of the stage test accounts.
// Every command that reads or writes stage on an agent's behalf resolves its
// target and its accounts here, so the rules cannot drift between commands.
package stageguard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
)

const (
	// railwayEnvironment is the only Railway environment these commands read.
	// It is passed to every Railway call, and checkTarget asserts that both
	// services' RAILWAY_ENVIRONMENT_NAME match it. The backend's own
	// ENVIRONMENT is checked separately against config.EnvStage.
	railwayEnvironment = "stage"

	// StageFrontendURL is stage's frontend origin. The backend service's
	// FRONTEND_URL must equal it, so a sign-in link can never send a stage
	// token to another site.
	StageFrontendURL = "https://stage.psychichomily.com"

	// productionDatabaseHost is production's public database proxy. It is
	// refused on any port: a Railway proxy host is shared, and refusing too
	// much fails closed.
	productionDatabaseHost = "shuttle.proxy.rlwy.net"

	// StageAPIOrigin is stage's public API, the only API a command calls.
	// Stage's backend derives the same origin from StageFrontendURL
	// (config.ResolveBackendOrigin), which a test asserts.
	StageAPIOrigin = "https://stage.api.psychichomily.com"

	// productionDomain is production's registered domain. An API host is
	// refused when it is this domain or under it, except stage's own hosts.
	productionDomain = "psychichomily.com"
)

// Railway service names in the stage environment. Service names differ
// between environments (passionate-art is the stage backend's generated name),
// so these are not reusable for any other environment.
const (
	BackendService  = "passionate-art"
	DatabaseService = "Postgres"
)

// Variable names read from Railway that config does not name.
const (
	RailwayEnvironmentNameVar = "RAILWAY_ENVIRONMENT_NAME"
	RailwayPrivateDomainVar   = "RAILWAY_PRIVATE_DOMAIN"
	DatabasePublicURLVar      = "DATABASE_PUBLIC_URL"
	TCPProxyDomainVar         = "RAILWAY_TCP_PROXY_DOMAIN"
	TCPProxyPortVar           = "RAILWAY_TCP_PROXY_PORT"
)

// Target is what Railway reported for the environment a command is about to
// use.
type Target struct {
	// Environment is the backend service's ENVIRONMENT variable.
	Environment string
	// BackendRailwayEnvironment and DatabaseRailwayEnvironment are each
	// service's RAILWAY_ENVIRONMENT_NAME. Every Railway call already names
	// the stage environment; checking what came back catches a CLI that
	// resolved a different one anyway.
	BackendRailwayEnvironment  string
	DatabaseRailwayEnvironment string
	FrontendURL                string
	// DatabaseURL is the database service's public URL, the one a command
	// connects to.
	DatabaseURL string
	// BackendDatabaseURL is the backend's own DATABASE_URL and
	// DatabasePrivateHost the database service's private host name. They must
	// agree, so the rows a command reads or writes are in the database the
	// stage backend serves.
	BackendDatabaseURL  string
	DatabasePrivateHost string
	// DatabaseProxyHost and DatabaseProxyPort are the database service's own
	// public TCP proxy. DatabaseURL must dial exactly them, so the database a
	// command opens is the stage service Railway described, not whatever host
	// the URL happens to name.
	DatabaseProxyHost string
	DatabaseProxyPort string
}

// checkTarget refuses anything but stage: the backend must call itself stage,
// both services must come from the stage Railway environment, the frontend
// must be stage's, the database service must be the backend's database, the
// URL must dial that service's own proxy, and it must not dial production's.
func checkTarget(t Target) error {
	if t.Environment != config.EnvStage {
		return fmt.Errorf("backend ENVIRONMENT is %q, not %q", t.Environment, config.EnvStage)
	}
	if t.BackendRailwayEnvironment != railwayEnvironment || t.DatabaseRailwayEnvironment != railwayEnvironment {
		return fmt.Errorf("railway reported environments %q (backend) and %q (database), not %q",
			t.BackendRailwayEnvironment, t.DatabaseRailwayEnvironment, railwayEnvironment)
	}
	if t.FrontendURL != StageFrontendURL {
		return fmt.Errorf("backend FRONTEND_URL is %q, not %q", t.FrontendURL, StageFrontendURL)
	}
	backendHost, err := databaseHost(t.BackendDatabaseURL)
	if err != nil {
		return fmt.Errorf("backend DATABASE_URL: %w", err)
	}
	if t.DatabasePrivateHost == "" || backendHost != strings.ToLower(t.DatabasePrivateHost) {
		return fmt.Errorf("the backend's database host %s is not the database service's %q", backendHost, t.DatabasePrivateHost)
	}
	if err := checkNotProduction(t.DatabaseURL); err != nil {
		return err
	}
	host, port, err := dialTarget(t.DatabaseURL)
	if err != nil {
		return err
	}
	proxyHost := strings.TrimSuffix(strings.ToLower(t.DatabaseProxyHost), ".")
	if proxyHost == "" || host != proxyHost || strconv.Itoa(int(port)) != t.DatabaseProxyPort {
		return fmt.Errorf("the database URL dials %s:%d, not the database service's proxy %s:%s",
			host, port, t.DatabaseProxyHost, t.DatabaseProxyPort)
	}
	return nil
}

// checkNotProduction refuses a database URL that has no host or that dials
// production's. checkTarget calls it on the resolved target, and OpenDatabase
// calls it again on the exact URL it is about to open.
func checkNotProduction(databaseURL string) error {
	host, _, err := dialTarget(databaseURL)
	if err != nil {
		return err
	}
	if host == productionDatabaseHost {
		return fmt.Errorf("database host %s is production's", host)
	}
	return nil
}

// CheckAPIOrigin refuses an API origin a command must not call: anything but
// a bare http(s) origin, and any host on production's domain other than
// stage's API. A command calls StageAPIOrigin; tests pass a loopback server.
func CheckAPIOrigin(origin string) error {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" ||
		u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("refusing: the API origin is not a bare http(s) origin")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	stageHost := strings.TrimPrefix(StageAPIOrigin, "https://")
	if host == stageHost {
		if origin != StageAPIOrigin {
			return fmt.Errorf("refusing: stage's API is reached only at %s", StageAPIOrigin)
		}
		return nil
	}
	if host == productionDomain || strings.HasSuffix(host, "."+productionDomain) {
		return fmt.Errorf("refusing: API host %s is not stage's", host)
	}
	return nil
}

// dialTarget is the one host and port the driver will dial for a database
// URL, read with the driver's own parser. The URL's authority is not enough:
// pgx honours a host in the query string over it, and a comma-separated host
// list becomes fallbacks dialled in turn. A URL whose fallbacks name any other
// host or port is refused; same-host fallbacks are how pgx retries without TLS.
func dialTarget(databaseURL string) (string, uint16, error) {
	if _, err := databaseHost(databaseURL); err != nil {
		return "", 0, err
	}
	cfg, err := pgconn.ParseConfig(databaseURL)
	if err != nil {
		// The parser's error can quote the URL, so it is not wrapped.
		return "", 0, errors.New("database URL does not parse as a connection string")
	}
	host := strings.TrimSuffix(strings.ToLower(cfg.Host), ".")
	for _, f := range cfg.Fallbacks {
		if strings.TrimSuffix(strings.ToLower(f.Host), ".") != host || f.Port != cfg.Port {
			return "", 0, errors.New("database URL names more than one host")
		}
	}
	return host, cfg.Port, nil
}

// databaseHost returns the lower-case host name of a database URL, without
// port or credentials.
func databaseHost(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", errors.New("database URL has no host")
	}
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), "."), nil
}

// databaseHostPort is host:port of a database URL, for printing the target.
// It never includes credentials.
func databaseHostPort(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "<unparseable>"
	}
	return u.Host
}

// VariableSource returns one Railway service's variables in the stage
// environment.
type VariableSource func(service string) (map[string]string, error)

// Stage is a resolved stage environment: the target Railway describes and
// the backend's variables, which hold secrets and are never printed.
type Stage struct {
	Target  Target
	backend map[string]string
}

// SigningKey is the stage backend's token signing key.
func (s Stage) SigningKey() string {
	return s.backend[config.EnvJWTSecretKey]
}

// APIOrigin is the API origin a command may call on this stage: StageAPIOrigin,
// and only when stage's backend resolves its own public origin to it from the
// variables it reads (config.ResolveBackendOrigin).
func (s Stage) APIOrigin() (string, error) {
	resolved := config.ResolveBackendOrigin(s.Target.FrontendURL, s.backend[config.EnvBackendPublicURL], "")
	if resolved != StageAPIOrigin {
		return "", fmt.Errorf("refusing: the stage backend resolves its API origin to %q, not %s", resolved, StageAPIOrigin)
	}
	return StageAPIOrigin, CheckAPIOrigin(StageAPIOrigin)
}

// Resolve reads both services' variables and checks the target they describe.
// On a refusal it still returns what it read, so the caller can scrub every
// secret from the error before printing it.
func Resolve(variables VariableSource) (Stage, error) {
	backend, err := variables(BackendService)
	if err != nil {
		return Stage{}, err
	}
	database, err := variables(DatabaseService)
	if err != nil {
		return Stage{backend: backend}, err
	}
	s := Stage{
		backend: backend,
		Target: Target{
			Environment:                backend[config.EnvEnvironment],
			BackendRailwayEnvironment:  backend[RailwayEnvironmentNameVar],
			DatabaseRailwayEnvironment: database[RailwayEnvironmentNameVar],
			FrontendURL:                strings.TrimSuffix(backend[config.EnvFrontendURL], "/"),
			DatabaseURL:                database[DatabasePublicURLVar],
			BackendDatabaseURL:         backend[config.EnvDatabaseURL],
			DatabasePrivateHost:        database[RailwayPrivateDomainVar],
			DatabaseProxyHost:          database[TCPProxyDomainVar],
			DatabaseProxyPort:          database[TCPProxyPortVar],
		},
	}
	if err := checkTarget(s.Target); err != nil {
		return s, fmt.Errorf("refusing: %w", err)
	}
	return s, nil
}

// Secrets is every value read from Railway that must never be printed: the
// signing key and both database URLs with their passwords.
func (s Stage) Secrets() []string {
	secrets := []string{s.SigningKey()}
	secrets = append(secrets, urlSecrets(s.Target.DatabaseURL)...)
	return append(secrets, urlSecrets(s.backend[config.EnvDatabaseURL])...)
}

// Describe is the one-line target summary a command prints before it acts. It
// carries no secret.
func (s Stage) Describe() string {
	return fmt.Sprintf("ENVIRONMENT=%s railway=%s db=%s frontend=%s",
		s.Target.Environment, s.Target.BackendRailwayEnvironment, databaseHostPort(s.Target.DatabaseURL), s.Target.FrontendURL)
}

// RailwayVariables reads one service's variables from the stage environment
// with the Railway CLI. The CLI's stdout carries secrets and is never
// included in an error.
func RailwayVariables(service string) (map[string]string, error) {
	cmd := exec.Command("railway", "variables", "--json", "-s", service, "-e", railwayEnvironment)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("railway variables for %s in %s failed (run from backend/, where the CLI is linked): %w: %s",
			service, railwayEnvironment, err, strings.TrimSpace(stderr.String()))
	}
	var vars map[string]string
	if err := json.Unmarshal(out, &vars); err != nil {
		return nil, fmt.Errorf("railway variables for %s: output is not a JSON object of strings", service)
	}
	return vars, nil
}

// DatabaseOpener connects to the database at a URL checkTarget has accepted.
type DatabaseOpener func(databaseURL string) (*gorm.DB, error)

// OpenDatabase connects with SQL logging off, so no query text reaches the
// terminal. It refuses production's host itself, so no caller can open it by
// skipping checkTarget.
func OpenDatabase(databaseURL string) (*gorm.DB, error) {
	if err := checkNotProduction(databaseURL); err != nil {
		return nil, fmt.Errorf("refusing: %w", err)
	}
	cfg := &config.Config{Database: config.DatabaseConfig{
		URL:             databaseURL,
		MaxOpenConns:    1,
		MaxIdleConns:    1,
		ConnMaxLifetime: time.Minute,
	}}
	if err := db.Connect(cfg); err != nil {
		return nil, fmt.Errorf("connect to the stage database at %s: %w", databaseHostPort(databaseURL), err)
	}
	return db.GetDB().Session(&gorm.Session{Logger: gormlogger.Default.LogMode(gormlogger.Silent)}), nil
}

// CloseDatabase releases the connection pool; nil is allowed for tests that
// stub the opener.
func CloseDatabase(conn *gorm.DB) {
	if conn == nil {
		return
	}
	if sqlDB, err := conn.DB(); err == nil {
		_ = sqlDB.Close()
	}
}

// urlSecrets returns a database URL and its password, the parts of it that
// must never be printed.
func urlSecrets(raw string) []string {
	secrets := []string{raw}
	if u, err := url.Parse(raw); err == nil && u.User != nil {
		if password, ok := u.User.Password(); ok {
			secrets = append(secrets, password)
		}
	}
	return secrets
}

// Scrub replaces every non-empty secret in msg.
func Scrub(msg string, secrets []string) string {
	for _, s := range secrets {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, "<redacted>")
		}
	}
	return msg
}
