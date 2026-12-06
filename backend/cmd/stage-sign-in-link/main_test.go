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
	"psychic-homily-backend/internal/testutil"
)

const (
	testSigningKey   = "test-signing-key-0123456789abcdef"
	testDBPassword   = "test-db-password"
	stageTestDBURL   = "postgres://postgres:" + testDBPassword + "@stage-db.example.test:34056/railway"
	backendTestDBURL = "postgres://postgres:" + testDBPassword + "@postgres.railway.internal:5432/railway"
	prodTestDBURL    = "postgres://postgres:" + testDBPassword + "@shuttle.proxy.rlwy.net:24983/railway"
	testPrivateHost  = "postgres.railway.internal"
)

// Every valid test account here shares this mailbox.
const (
	testMailbox = "someone"
	testDomain  = "example.com"
)

func strPtr(s string) *string { return &s }

func stageTarget() target {
	return target{
		environment:                "stage",
		backendRailwayEnvironment:  "stage",
		databaseRailwayEnvironment: "stage",
		frontendURL:                stageFrontendURL,
		databaseURL:                stageTestDBURL,
		backendDatabaseURL:         backendTestDBURL,
		databasePrivateHost:        testPrivateHost,
	}
}

func TestCheckTarget_AcceptsStage(t *testing.T) {
	assert.NoError(t, checkTarget(stageTarget()))
}

func TestCheckTarget_RefusesNonStage(t *testing.T) {
	cases := map[string]func(*target){
		"backend says production":          func(t *target) { t.environment = "production" },
		"backend environment unset":        func(t *target) { t.environment = "" },
		"backend from production railway":  func(t *target) { t.backendRailwayEnvironment = "production" },
		"database from production railway": func(t *target) { t.databaseRailwayEnvironment = "production" },
		"frontend is production":           func(t *target) { t.frontendURL = "https://www.psychichomily.com" },
		"frontend unset":                   func(t *target) { t.frontendURL = "" },
		"backend uses another database": func(t *target) {
			t.backendDatabaseURL = "postgres://u:p@other.railway.internal:5432/railway"
		},
		"database private host unset": func(t *target) { t.databasePrivateHost = "" },
		"backend database url unset":  func(t *target) { t.backendDatabaseURL = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			tgt := stageTarget()
			mutate(&tgt)
			assert.Error(t, checkTarget(tgt))
		})
	}
}

// The production host is refused on any port and in any spelling, even when
// every environment name claims stage.
func TestCheckTarget_RefusesProductionDatabaseHost(t *testing.T) {
	for _, raw := range []string{
		prodTestDBURL,
		"postgres://u:p@shuttle.proxy.rlwy.net:5432/railway",
		"postgres://u:p@SHUTTLE.PROXY.RLWY.NET:24983/railway",
		"postgres://u:p@shuttle.proxy.rlwy.net.:24983/railway",
	} {
		tgt := stageTarget()
		tgt.databaseURL = raw
		err := checkTarget(tgt)
		require.Error(t, err, raw)
		assert.Contains(t, err.Error(), "production")
	}
}

func TestCheckTarget_RefusesUnparseableDatabaseURL(t *testing.T) {
	for _, raw := range []string{"", "not a url", "host=shuttle.proxy.rlwy.net port=24983"} {
		tgt := stageTarget()
		tgt.databaseURL = raw
		assert.Error(t, checkTarget(tgt), raw)
	}
}

func validAccount(role string) *authm.User {
	acct := testAccounts[role]
	return &authm.User{
		ID:            4,
		Email:         strPtr(testMailbox + acct.tag + "@" + testDomain),
		IsActive:      true,
		IsAdmin:       acct.admin,
		EmailVerified: true,
	}
}

func validAnchor() *authm.User {
	anchor := validAccount(anchorRole)
	anchor.ID = 5
	return anchor
}

func TestMayMintFor_AllowsBothTestAccounts(t *testing.T) {
	assert.NoError(t, mayMintFor("user", validAccount("user"), validAnchor()))
	anchor := validAnchor()
	assert.NoError(t, mayMintFor(anchorRole, anchor, anchor))

	upper := validAccount("user")
	upper.Email = strPtr("Someone+PSY-Stage-User@Example.com")
	assert.NoError(t, mayMintFor("user", upper, validAnchor()), "the address is matched without case")
}

func TestMayMintFor_RefusesRoleNotAllowed(t *testing.T) {
	for _, role := range []string{"", "owner", "Admin", "USER", "superadmin", "user "} {
		err := mayMintFor(role, validAccount("user"), validAnchor())
		require.Error(t, err, "role %q", role)
		assert.Contains(t, err.Error(), "not allowed")
	}
}

func TestMayMintFor_RefusesAccountWithoutPlusTag(t *testing.T) {
	for _, email := range []string{
		"someone@example.com",
		"someone+psy-stage-admin@example.com", // the other role's tag
		"someone+psy-stage-user-x@example.com",
		"someone+psy-stage-userx@example.com",
		"psy-stage-user@example.com",
		"someone@psy-stage-user.example.com",
		"someone@example.com+psy-stage-user@",
		`"a+psy-stage-user@b"@example.com`,
		"someone+psy-stage-user",
	} {
		u := validAccount("user")
		u.Email = strPtr(email)
		assert.Error(t, mayMintFor("user", u, validAnchor()), email)
	}
	noEmail := validAccount("user")
	noEmail.Email = nil
	assert.Error(t, mayMintFor("user", noEmail, validAnchor()))
	assert.Error(t, mayMintFor("user", nil, validAnchor()))
}

// Stage accepts public sign-ups, so a tagged address at another mailbox is a
// stranger's account; only the admin account's own mailbox is accepted.
func TestMayMintFor_RefusesTaggedAccountAtAnotherMailbox(t *testing.T) {
	for _, email := range []string{
		"stranger+psy-stage-user@example.com",
		"someone+psy-stage-user@stranger.example",
		"someone+psy-stage-user@example.com.stranger.example",
		"xsomeone+psy-stage-user@example.com",
	} {
		u := validAccount("user")
		u.Email = strPtr(email)
		err := mayMintFor("user", u, validAnchor())
		require.Error(t, err, email)
		assert.Contains(t, err.Error(), "mailbox")
	}
}

func TestMayMintFor_RefusesWithoutAnAdminAnchor(t *testing.T) {
	assert.Error(t, mayMintFor("user", validAccount("user"), nil))

	unflagged := validAnchor()
	unflagged.IsAdmin = false
	assert.Error(t, mayMintFor("user", validAccount("user"), unflagged), "a tagged sign-up without the admin flag is no anchor")

	untagged := validAnchor()
	untagged.Email = strPtr("someone@example.com")
	assert.Error(t, mayMintFor("user", validAccount("user"), untagged))

	asAdmin := validAccount("user")
	asAdmin.IsAdmin = true
	assert.Error(t, mayMintFor(anchorRole, asAdmin, validAnchor()), "the admin role mints only for the anchor's own address")
}

func TestMayMintFor_RefusesAdminFlagMismatch(t *testing.T) {
	promoted := validAccount("user")
	promoted.IsAdmin = true
	assert.Error(t, mayMintFor("user", promoted, validAnchor()), "the user role never signs in as an admin")
}

func TestMayMintFor_RefusesUnverifiedInactiveOrDeleted(t *testing.T) {
	unverified := validAccount("user")
	unverified.EmailVerified = false
	assert.Error(t, mayMintFor("user", unverified, validAnchor()))

	inactive := validAccount("user")
	inactive.IsActive = false
	assert.Error(t, mayMintFor("user", inactive, validAnchor()))

	deletedAt := time.Now()
	deleted := validAccount("user")
	deleted.DeletedAt = &deletedAt
	assert.Error(t, mayMintFor("user", deleted, validAnchor()))

	deletedAnchor := validAnchor()
	deletedAnchor.IsActive = false
	deletedAnchor.DeletedAt = &deletedAt
	assert.Error(t, mayMintFor(anchorRole, deletedAnchor, deletedAnchor))
}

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
			err := run(args, &bytes.Buffer{}, &bytes.Buffer{}, failingVariables(t), failingOpener(t))
			assert.Error(t, err)
		})
	}
	_, err := parseOptions([]string{"--role", "admin", "--dry-run"}, &bytes.Buffer{})
	assert.NoError(t, err, "a dry run needs no output")
}

func failingVariables(t *testing.T) variableSource {
	return func(string) (map[string]string, error) {
		t.Fatal("Railway must not be read")
		return nil, nil
	}
}

func failingOpener(t *testing.T) databaseOpener {
	return func(string) (*gorm.DB, error) {
		t.Fatal("the database must not be opened")
		return nil, nil
	}
}

func fakeVariables(backend, database map[string]string) variableSource {
	return func(service string) (map[string]string, error) {
		switch service {
		case backendService:
			return backend, nil
		case databaseService:
			return database, nil
		}
		return nil, errors.New("unknown service")
	}
}

func stageVariables() (map[string]string, map[string]string) {
	backend := map[string]string{
		config.EnvEnvironment:     "stage",
		railwayEnvironmentNameVar: "stage",
		config.EnvFrontendURL:     stageFrontendURL,
		config.EnvJWTSecretKey:    testSigningKey,
		config.EnvDatabaseURL:     backendTestDBURL,
	}
	database := map[string]string{
		railwayEnvironmentNameVar: "stage",
		databasePublicURLVar:      stageTestDBURL,
		railwayPrivateDomainVar:   testPrivateHost,
	}
	return backend, database
}

// A refused target stops the run before the database is opened, and the
// refusal carries no secret.
func TestRun_RefusesProductionBeforeOpeningDatabase(t *testing.T) {
	cases := map[string]func(backend, database map[string]string){
		"production database host": func(_, d map[string]string) { d[databasePublicURLVar] = prodTestDBURL },
		"production environment":   func(b, _ map[string]string) { b[config.EnvEnvironment] = "production" },
		"production railway": func(b, d map[string]string) {
			b[railwayEnvironmentNameVar] = "production"
			d[railwayEnvironmentNameVar] = "production"
		},
		"backend on another database": func(b, _ map[string]string) {
			b[config.EnvDatabaseURL] = "postgres://u:" + testDBPassword + "@other.railway.internal:5432/railway"
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			backend, database := stageVariables()
			mutate(backend, database)
			var stdout, stderr bytes.Buffer
			err := run([]string{"--role", "admin", "--stdout"}, &stdout, &stderr, fakeVariables(backend, database), failingOpener(t))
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
	err := run([]string{"--role", "user", "--dry-run"}, &bytes.Buffer{}, &bytes.Buffer{}, fakeVariables(backend, database), opener)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), testSigningKey)
	assert.NotContains(t, err.Error(), testDBPassword)
}

// The link carries a token the backend's own validator accepts under the same
// key, for the right account, with no destination, expiring within the
// tool's limit.
func TestMintLink_BackendAcceptsToken(t *testing.T) {
	user := validAccount("user")
	link, expires, err := mintLink(testSigningKey, user)
	require.NoError(t, err)

	prefix := stageFrontendURL + "/auth/magic-link?token="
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

// findAccounts against a real users table: tagged public sign-ups at other
// mailboxes, and tagged accounts without the admin flag, are never chosen and
// never block the lookup; two admin-flagged anchors do block it. The user
// lookup cannot match twice: users_lower_email_uniq makes the address unique
// without case.
func TestFindAccounts_PinsToTheAdminMailbox(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	testDB := testutil.SetupTestPostgres(t)
	defer testDB.Cleanup()
	conn := testDB.DB

	create := func(email string, admin bool) *authm.User {
		u := &authm.User{Email: strPtr(email), IsActive: true, EmailVerified: true}
		require.NoError(t, conn.Create(u).Error)
		if admin {
			require.NoError(t, conn.Model(u).Update("is_admin", true).Error)
			u.IsAdmin = true
		}
		return u
	}

	_, _, err := findAccounts(conn, "user")
	require.Error(t, err, "no admin anchor yet")

	create("stranger+psy-stage-admin@stranger.example", false)
	create("stranger+psy-stage-user@stranger.example", false)
	_, _, err = findAccounts(conn, "user")
	require.Error(t, err, "a tagged sign-up without the admin flag is no anchor")

	anchor := create("someone+psy-stage-admin@example.com", true)
	_, _, err = findAccounts(conn, "user")
	require.Error(t, err, "the anchor's mailbox has no user account yet")

	user := create("someone+psy-stage-user@example.com", false)
	got, gotAnchor, err := findAccounts(conn, "user")
	require.NoError(t, err)
	assert.Equal(t, user.ID, got.ID)
	assert.Equal(t, anchor.ID, gotAnchor.ID)
	require.NoError(t, mayMintFor("user", got, gotAnchor))

	got, gotAnchor, err = findAccounts(conn, anchorRole)
	require.NoError(t, err)
	assert.Equal(t, anchor.ID, got.ID)
	assert.Equal(t, anchor.ID, gotAnchor.ID)

	deletedAt := time.Now()
	require.NoError(t, conn.Model(anchor).Updates(map[string]any{"is_active": false, "deleted_at": deletedAt}).Error)
	got, gotAnchor, err = findAccounts(conn, anchorRole)
	require.NoError(t, err, "a soft-deleted anchor is still found")
	assert.Error(t, mayMintFor(anchorRole, got, gotAnchor), "and then refused")

	create("other+psy-stage-admin@example.org", true)
	_, _, err = findAccounts(conn, "user")
	require.Error(t, err, "two admin-flagged anchors are ambiguous")
	assert.Contains(t, err.Error(), "more than one")
}
