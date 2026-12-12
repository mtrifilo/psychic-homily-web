// Package stageguard is the one place that decides whether a command is
// pointed at stage and whether an account is one of the two stage test
// accounts. Every command that reads or writes stage on an agent's behalf
// resolves its target and its accounts here, so the rules cannot drift
// between commands.
package stageguard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
	"time"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
)

const (
	// RailwayEnvironment is the only Railway environment these commands read.
	// It is passed to every Railway call, and CheckTarget asserts that both
	// services' RAILWAY_ENVIRONMENT_NAME match it. The backend's own
	// ENVIRONMENT is checked separately against config.EnvStage.
	RailwayEnvironment = "stage"

	// StageFrontendURL is stage's frontend origin. The backend service's
	// FRONTEND_URL must equal it, so a sign-in link can never send a stage
	// token to another site.
	StageFrontendURL = "https://stage.psychichomily.com"

	// ProductionDatabaseHost is production's public database proxy. It is
	// refused on any port: a Railway proxy host is shared, and refusing too
	// much fails closed.
	ProductionDatabaseHost = "shuttle.proxy.rlwy.net"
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
}

// CheckTarget refuses anything but stage: the backend must call itself stage,
// both services must come from the stage Railway environment, the frontend
// must be stage's, the database service must be the backend's database, and
// its public host must not be production's.
func CheckTarget(t Target) error {
	if t.Environment != config.EnvStage {
		return fmt.Errorf("backend ENVIRONMENT is %q, not %q", t.Environment, config.EnvStage)
	}
	if t.BackendRailwayEnvironment != RailwayEnvironment || t.DatabaseRailwayEnvironment != RailwayEnvironment {
		return fmt.Errorf("railway reported environments %q (backend) and %q (database), not %q",
			t.BackendRailwayEnvironment, t.DatabaseRailwayEnvironment, RailwayEnvironment)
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
	return CheckNotProduction(t.DatabaseURL)
}

// CheckNotProduction refuses a database URL that has no host or whose host is
// production's. CheckTarget calls it; a command calls it again on the exact
// URL it is about to open, so no later change of variable can slip past.
func CheckNotProduction(databaseURL string) error {
	host, err := databaseHost(databaseURL)
	if err != nil {
		return err
	}
	if host == ProductionDatabaseHost {
		return fmt.Errorf("database host %s is production's", host)
	}
	return nil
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

// DatabaseHostPort is host:port of a database URL, for printing the target.
// It never includes credentials.
func DatabaseHostPort(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "<unparseable>"
	}
	return u.Host
}

// VariableSource returns one Railway service's variables in the stage
// environment.
type VariableSource func(service string) (map[string]string, error)

// Stage is a resolved stage environment: both services' variables and the
// target they describe. Its variables hold secrets and are never printed.
type Stage struct {
	Backend  map[string]string
	Database map[string]string
	Target   Target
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
		return Stage{Backend: backend}, err
	}
	s := Stage{
		Backend:  backend,
		Database: database,
		Target: Target{
			Environment:                backend[config.EnvEnvironment],
			BackendRailwayEnvironment:  backend[RailwayEnvironmentNameVar],
			DatabaseRailwayEnvironment: database[RailwayEnvironmentNameVar],
			FrontendURL:                strings.TrimSuffix(backend[config.EnvFrontendURL], "/"),
			DatabaseURL:                database[DatabasePublicURLVar],
			BackendDatabaseURL:         backend[config.EnvDatabaseURL],
			DatabasePrivateHost:        database[RailwayPrivateDomainVar],
		},
	}
	if err := CheckTarget(s.Target); err != nil {
		return s, fmt.Errorf("refusing: %w", err)
	}
	return s, nil
}

// Secrets is every value read from Railway that must never be printed: the
// signing key and both database URLs with their passwords.
func (s Stage) Secrets() []string {
	secrets := []string{s.Backend[config.EnvJWTSecretKey]}
	secrets = append(secrets, URLSecrets(s.Database[DatabasePublicURLVar])...)
	return append(secrets, URLSecrets(s.Backend[config.EnvDatabaseURL])...)
}

// Describe is the one-line target summary a command prints before it acts. It
// carries no secret.
func (s Stage) Describe() string {
	return fmt.Sprintf("ENVIRONMENT=%s railway=%s db=%s frontend=%s",
		s.Target.Environment, s.Target.BackendRailwayEnvironment, DatabaseHostPort(s.Target.DatabaseURL), s.Target.FrontendURL)
}

// RailwayVariables reads one service's variables from the stage environment
// with the Railway CLI. The CLI's stdout carries secrets and is never
// included in an error.
func RailwayVariables(service string) (map[string]string, error) {
	cmd := exec.Command("railway", "variables", "--json", "-s", service, "-e", RailwayEnvironment)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("railway variables for %s in %s failed (run from backend/, where the CLI is linked): %w: %s",
			service, RailwayEnvironment, err, strings.TrimSpace(stderr.String()))
	}
	var vars map[string]string
	if err := json.Unmarshal(out, &vars); err != nil {
		return nil, fmt.Errorf("railway variables for %s: output is not a JSON object of strings", service)
	}
	return vars, nil
}

// DatabaseOpener connects to the database at a URL CheckTarget has accepted.
type DatabaseOpener func(databaseURL string) (*gorm.DB, error)

// OpenDatabase connects with SQL logging off, so no query text reaches the
// terminal. It refuses production's host itself, so no caller can open it by
// skipping CheckTarget.
func OpenDatabase(databaseURL string) (*gorm.DB, error) {
	if err := CheckNotProduction(databaseURL); err != nil {
		return nil, fmt.Errorf("refusing: %w", err)
	}
	cfg := &config.Config{Database: config.DatabaseConfig{
		URL:             databaseURL,
		MaxOpenConns:    1,
		MaxIdleConns:    1,
		ConnMaxLifetime: time.Minute,
	}}
	if err := db.Connect(cfg); err != nil {
		return nil, fmt.Errorf("connect to the stage database at %s: %w", DatabaseHostPort(databaseURL), err)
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

// URLSecrets returns a database URL and its password, the parts of it that
// must never be printed.
func URLSecrets(raw string) []string {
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
