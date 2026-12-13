package main

import (
	"bytes"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"psychic-homily-backend/internal/config"
	authm "psychic-homily-backend/internal/models/auth"
	authsvc "psychic-homily-backend/internal/services/auth"
	"psychic-homily-backend/internal/stageguard"
)

// The target and account rules are tested in internal/stageguard; these tests
// cover what this command adds: its options, that a refusal happens before the
// database is opened, secret scrubbing, the link and the link file.

const (
	testSigningKey   = "test-signing-key-0123456789abcdef"
	testDBPassword   = "test-db-password"
	stageTestDBURL   = "postgres://postgres:" + testDBPassword + "@stage-db.example.test:34056/railway"
	backendTestDBURL = "postgres://postgres:" + testDBPassword + "@postgres.railway.internal:5432/railway"
	prodTestDBURL    = "postgres://postgres:" + testDBPassword + "@shuttle.proxy.rlwy.net:24983/railway"
	testPrivateHost  = "postgres.railway.internal"
)

func strPtr(s string) *string { return &s }

func TestOptions_RefuseBeforeReadingRailway(t *testing.T) {
	out := filepath.Join(t.TempDir(), "link.txt")
	cases := map[string][]string{
		"role not allowed":      {"--role", "owner", "--out", out},
		"role missing":          {"--out", out},
		"out and stdout":        {"--role", "user", "--out", out, "--stdout"},
		"no output chosen":      {"--role", "user"},
		"relative out path":     {"--role", "user", "--out", "link.txt"},
		"stray positional args": {"--role", "user", "--stdout", "extra"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			err := run(args, &bytes.Buffer{}, &bytes.Buffer{}, offline(t, failingVariables(t), failingOpener(t)))
			assert.Error(t, err)
		})
	}
	_, err := parseOptions([]string{"--role", "admin", "--dry-run"}, &bytes.Buffer{})
	assert.NoError(t, err, "a dry run needs no output")
}

// offline is an environment whose sign-up must never be called.
func offline(t *testing.T, variables stageguard.VariableSource, opener stageguard.DatabaseOpener) environment {
	return environment{
		variables:    variables,
		openDatabase: opener,
		register: func(string, string) error {
			t.Fatal("the sign-up must not be called")
			return nil
		},
		now: func() time.Time { return testNow },
	}
}

func failingVariables(t *testing.T) stageguard.VariableSource {
	return func(string) (map[string]string, error) {
		t.Fatal("Railway must not be read")
		return nil, nil
	}
}

func failingOpener(t *testing.T) stageguard.DatabaseOpener {
	return func(string) (*gorm.DB, error) {
		t.Fatal("the database must not be opened")
		return nil, nil
	}
}

func fakeVariables(backend, database map[string]string) stageguard.VariableSource {
	return func(service string) (map[string]string, error) {
		switch service {
		case stageguard.BackendService:
			return backend, nil
		case stageguard.DatabaseService:
			return database, nil
		}
		return nil, errors.New("unknown service")
	}
}

func stageVariables() (map[string]string, map[string]string) {
	backend := map[string]string{
		config.EnvEnvironment:                "stage",
		stageguard.RailwayEnvironmentNameVar: "stage",
		config.EnvFrontendURL:                stageguard.StageFrontendURL,
		config.EnvJWTSecretKey:               testSigningKey,
		config.EnvDatabaseURL:                backendTestDBURL,
	}
	database := map[string]string{
		stageguard.RailwayEnvironmentNameVar: "stage",
		stageguard.DatabasePublicURLVar:      stageTestDBURL,
		stageguard.RailwayPrivateDomainVar:   testPrivateHost,
		stageguard.TCPProxyDomainVar:         "stage-db.example.test",
		stageguard.TCPProxyPortVar:           "34056",
	}
	return backend, database
}

// A refused target stops the run before the database is opened, and the
// refusal carries no secret.
func TestRun_RefusesProductionBeforeOpeningDatabase(t *testing.T) {
	cases := map[string]func(backend, database map[string]string){
		"production database host": func(_, d map[string]string) { d[stageguard.DatabasePublicURLVar] = prodTestDBURL },
		"production environment":   func(b, _ map[string]string) { b[config.EnvEnvironment] = "production" },
		"production railway": func(b, d map[string]string) {
			b[stageguard.RailwayEnvironmentNameVar] = "production"
			d[stageguard.RailwayEnvironmentNameVar] = "production"
		},
		"backend on another database": func(b, _ map[string]string) {
			b[config.EnvDatabaseURL] = "postgres://u:" + testDBPassword + "@other.railway.internal:5432/railway"
		},
		"no signing key": func(b, _ map[string]string) { delete(b, config.EnvJWTSecretKey) },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			backend, database := stageVariables()
			mutate(backend, database)
			var stdout, stderr bytes.Buffer
			err := run([]string{"--role", "admin", "--stdout"}, &stdout, &stderr, offline(t, fakeVariables(backend, database), failingOpener(t)))
			require.Error(t, err)
			assert.Contains(t, err.Error(), "refusing")
			for _, secret := range []string{testSigningKey, testDBPassword} {
				assert.NotContains(t, err.Error(), secret)
				assert.NotContains(t, stderr.String(), secret)
			}
			assert.Empty(t, stdout.String())
		})
	}
}

func TestRun_ScrubsSecretsFromErrors(t *testing.T) {
	backend, database := stageVariables()
	opener := func(string) (*gorm.DB, error) {
		return nil, errors.New("dial " + stageTestDBURL + " and " + backendTestDBURL + " with key " + testSigningKey)
	}
	err := run([]string{"--role", "user", "--dry-run"}, &bytes.Buffer{}, &bytes.Buffer{}, offline(t, fakeVariables(backend, database), opener))
	require.Error(t, err)
	assert.NotContains(t, err.Error(), testSigningKey)
	assert.NotContains(t, err.Error(), testDBPassword)
}

// The link carries a token the backend's own validator accepts under the same
// key, for the right account, with no destination, expiring within the
// tool's limit.
func TestMintLink_BackendAcceptsToken(t *testing.T) {
	user := &authm.User{ID: 4, Email: strPtr("someone+psy-stage-user@example.com"), IsActive: true, EmailVerified: true}
	link, expires, err := mintLink(testSigningKey, user)
	require.NoError(t, err)

	prefix := stageguard.StageFrontendURL + "/auth/magic-link?token="
	require.True(t, strings.HasPrefix(link, prefix))
	parsed, err := url.Parse(link)
	require.NoError(t, err)
	token := parsed.Query().Get("token")

	validator := authsvc.NewJWTService(nil, &config.Config{JWT: config.JWTConfig{SecretKey: testSigningKey}}, nil)
	claims, err := validator.ValidateMagicLinkToken(token)
	require.NoError(t, err)
	assert.Equal(t, user.ID, claims.UserID)
	assert.Equal(t, *user.Email, claims.Email)
	assert.Zero(t, claims.DestinationRef)
	require.NotNil(t, claims.ExpiresAt)
	assert.LessOrEqual(t, time.Until(claims.ExpiresAt.Time), maxLinkLifetime)
	assert.WithinDuration(t, claims.ExpiresAt.Time, expires, 2*time.Second)

	other := authsvc.NewJWTService(nil, &config.Config{JWT: config.JWTConfig{SecretKey: "another-key-0123456789abcdef0123"}}, nil)
	_, err = other.ValidateMagicLinkToken(token)
	assert.Error(t, err, "a different key must not validate the token")
}

func TestWriteLinkFile_Mode600AndNoSymlink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "link.txt")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o644))
	require.NoError(t, writeLinkFile(path, "https://example.test/link"))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, "https://example.test/link\n", string(got))

	victim := filepath.Join(dir, "victim.txt")
	require.NoError(t, os.WriteFile(victim, []byte("keep"), 0o644))
	link := filepath.Join(dir, "symlink.txt")
	require.NoError(t, os.Symlink(victim, link))
	assert.Error(t, writeLinkFile(link, "https://example.test/link"))
	kept, err := os.ReadFile(victim)
	require.NoError(t, err)
	assert.Equal(t, "keep", string(kept))
}

// A FIFO at the path is refused without hanging the open.
func TestWriteLinkFile_RefusesFIFO(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "fifo")
	require.NoError(t, syscall.Mkfifo(fifo, 0o600))
	done := make(chan error, 1)
	go func() { done <- writeLinkFile(fifo, "https://example.test/link") }()
	select {
	case err := <-done:
		assert.Error(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("writeLinkFile blocked on a FIFO")
	}
}
