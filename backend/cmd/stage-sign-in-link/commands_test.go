package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	authh "psychic-homily-backend/internal/api/handlers/auth"
	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/legal"
	authm "psychic-homily-backend/internal/models/auth"
	authsvc "psychic-homily-backend/internal/services/auth"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/user"
	"psychic-homily-backend/internal/stageguard"
	"psychic-homily-backend/internal/testutil"
)

// testNow is a whole second, as revocation instants are.
var testNow = time.Date(2026, 12, 13, 7, 0, 0, 0, time.UTC)

// Fixture addresses are made up; every test account shares this mailbox.
const (
	fixtureMailbox = "someone"
	fixtureDomain  = "example.test"
)

// testAPIOrigin is the origin create hands its registrar in these tests.
const testAPIOrigin = "http://127.0.0.1:1"

func fixtureAddress(role string) string {
	acct, _ := stageguard.AccountFor(role)
	return fixtureMailbox + acct.Tag + "@" + fixtureDomain
}

// ─── Without a database ──────────────────────────────────────────────────────

func TestCommands_RefuseBeforeReadingRailway(t *testing.T) {
	cases := map[string][]string{
		"unknown command":             {"revok", "--role", "user"},
		"command in capitals":         {"Create", "--role", "user2"},
		"revoke without a role":       {"revoke"},
		"revoke role and all":         {"revoke", "--role", "user", "--all"},
		"revoke role not allowed":     {"revoke", "--role", "owner"},
		"revoke confirm and dry run":  {"revoke", "--all", "--confirm", "--dry-run"},
		"revoke stray argument":       {"revoke", "--all", "extra"},
		"create without a role":       {"create"},
		"create the user account":     {"create", "--role", "user"},
		"create the admin account":    {"create", "--role", "admin"},
		"create role not allowed":     {"create", "--role", "owner"},
		"create confirm and dry run":  {"create", "--role", "user2", "--confirm", "--dry-run"},
		"create with a mint flag":     {"create", "--role", "user2", "--out", "/tmp/x"},
		"mint with a command's flag":  {"--role", "user", "--confirm"},
		"mint with --all":             {"--all", "--dry-run"},
		"revoke with a mint-only out": {"revoke", "--role", "user", "--stdout"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			err := run(args, &bytes.Buffer{}, &bytes.Buffer{}, offline(t, failingVariables(t), failingOpener(t)))
			assert.Error(t, err)
		})
	}
}

func TestParseCommands(t *testing.T) {
	j, err := parseRevoke([]string{"--all"}, &bytes.Buffer{})
	require.NoError(t, err)
	assert.Equal(t, stageguard.Roles(), j.roles)
	assert.True(t, j.all)
	assert.True(t, j.dryRun, "a run without --confirm is a dry run")

	j, err = parseRevoke([]string{"--role", "unverified", "--confirm"}, &bytes.Buffer{})
	require.NoError(t, err)
	assert.Equal(t, []string{"unverified"}, j.roles)
	assert.False(t, j.dryRun)

	c, err := parseCreate([]string{"--role", "user2"}, &bytes.Buffer{})
	require.NoError(t, err)
	assert.Equal(t, createJob{role: "user2", dryRun: true}, c)
	c, err = parseCreate([]string{"--role", "unverified", "--confirm"}, &bytes.Buffer{})
	require.NoError(t, err)
	assert.Equal(t, createJob{role: "unverified", dryRun: false}, c)
	assert.Equal(t, []string{"unverified", "user2"}, creatableRoles())

	for _, role := range stageguard.Roles() {
		_, err := parseOptions([]string{"--role", role, "--dry-run"}, &bytes.Buffer{})
		assert.NoError(t, err, "every role can mint: %s", role)
	}
}

// create refuses a stage whose backend says its API is elsewhere, before the
// database is opened.
func TestRunCreate_RefusesAnotherAPIOrigin(t *testing.T) {
	backend, database := stageVariables()
	backend[config.EnvBackendPublicURL] = "https://api.psychichomily.com"
	err := run([]string{"create", "--role", "user2", "--confirm"}, &bytes.Buffer{}, &bytes.Buffer{},
		offline(t, fakeVariables(backend, database), failingOpener(t)))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "API origin")
}

// ─── The sign-up request ─────────────────────────────────────────────────────

func TestStageRegistrar_PostsTheProductSignUp(t *testing.T) {
	var passwords []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/auth/register", r.URL.Path)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(t, fixtureAddress("user2"), body["email"])
		assert.Equal(t, true, body["terms_accepted"])
		assert.Equal(t, legal.CurrentTermsVersion, body["terms_version"])
		assert.Equal(t, legal.CurrentPrivacyVersion, body["privacy_version"])
		assert.Equal(t, registerDateOfBirth, body["date_of_birth"])
		password, _ := body["password"].(string)
		assert.Len(t, password, 43)
		passwords = append(passwords, password)
		http.SetCookie(w, &http.Cookie{Name: "auth_token", Value: "session-from-sign-up"})
		_, _ = w.Write([]byte(`{"success":true,"token":"session-from-sign-up","user":{"id":9}}`))
	}))
	defer server.Close()

	register := stageRegistrar(registerClient())
	require.NoError(t, register(server.URL, fixtureAddress("user2")))
	require.NoError(t, register(server.URL, fixtureAddress("user2")))
	require.Len(t, passwords, 2)
	assert.NotEqual(t, passwords[0], passwords[1], "each sign-up gets its own random password")
}

func TestStageRegistrar_Refusals(t *testing.T) {
	answer := func(status int, body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
	}
	cases := map[string]struct {
		server *httptest.Server
		want   string
	}{
		"refused":       {answer(http.StatusOK, `{"success":false,"error_code":"VALIDATION_FAILED","message":"x"}`), "VALIDATION_FAILED"},
		"address taken": {answer(http.StatusOK, `{"success":false,"error_code":"USER_EXISTS","message":"x"}`), "already exists"},
		"server error":  {answer(http.StatusServiceUnavailable, `{}`), "HTTP 503"},
		"not JSON":      {answer(http.StatusOK, `<html>`), "not JSON"},
		"empty success": {answer(http.StatusOK, `{}`), "error_code"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			defer c.server.Close()
			err := stageRegistrar(registerClient())(c.server.URL, fixtureAddress("user2"))
			require.Error(t, err)
			assert.Contains(t, err.Error(), c.want)
			assert.NotContains(t, err.Error(), fixtureAddress("user2"))
		})
	}
}

// The sign-up body this command sends is the body the register handler reads:
// every field lands, and none is unknown to it.
func TestRegisterRequest_MatchesTheSignUpHandler(t *testing.T) {
	sent := registerRequest{
		Email: fixtureAddress("user2"), Password: "p", TermsAccepted: true,
		TermsVersion: legal.CurrentTermsVersion, PrivacyVersion: legal.CurrentPrivacyVersion, DateOfBirth: registerDateOfBirth,
	}
	raw, err := json.Marshal(sent)
	require.NoError(t, err)
	var got authh.RegisterRequest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	require.NoError(t, decoder.Decode(&got.Body))
	assert.Equal(t, sent.Email, got.Body.Email)
	assert.Equal(t, sent.Password, got.Body.Password)
	assert.True(t, got.Body.TermsAccepted)
	assert.Equal(t, sent.TermsVersion, got.Body.TermsVersion)
	assert.Equal(t, sent.PrivacyVersion, got.Body.PrivacyVersion)
	assert.Equal(t, sent.DateOfBirth, got.Body.DateOfBirth)
}

// A redirect is not followed, so the body never reaches its target.
func TestStageRegistrar_DoesNotFollowRedirects(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the redirect was followed")
	}))
	defer elsewhere.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/auth/register", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	err := stageRegistrar(registerClient())(server.URL, fixtureAddress("user2"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "HTTP 307")
}

type failingTransport struct{ t *testing.T }

func (f failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	f.t.Error("no request may be sent")
	return nil, errors.New("refused by the test")
}

func TestStageRegistrar_RefusesProductionBeforeSending(t *testing.T) {
	client := &http.Client{Transport: failingTransport{t}}
	for _, origin := range []string{"https://api.psychichomily.com", "https://psychichomily.com", "https://stage.psychichomily.com"} {
		err := stageRegistrar(client)(origin, fixtureAddress("user2"))
		require.Error(t, err, origin)
		assert.Contains(t, err.Error(), "refusing")
	}
}

// ─── Against a migrated database ─────────────────────────────────────────────

// fixture is a migrated database holding the admin anchor, the user account
// and one stranger's tagged sign-up.
type fixture struct {
	conn     *gorm.DB
	anchor   *authm.User
	user     *authm.User
	stranger *authm.User
	jwt      *authsvc.JWTService
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	testDB := testutil.SetupTestPostgres(t)
	t.Cleanup(testDB.Cleanup)
	f := &fixture{conn: testDB.DB}
	f.anchor = f.addUser(t, fixtureAddress("admin"), true, true)
	f.user = f.addUser(t, fixtureAddress("user"), false, true)
	f.stranger = f.addUser(t, "stranger+psy-stage-user2@"+fixtureDomain, false, true)
	f.jwt = authsvc.NewJWTService(nil, &config.Config{JWT: config.JWTConfig{SecretKey: testSigningKey, Expiry: 24}}, user.NewUserService(f.conn))
	return f
}

func (f *fixture) addUser(t *testing.T, email string, admin, verified bool) *authm.User {
	t.Helper()
	u := &authm.User{Email: strPtr(email), IsActive: true}
	require.NoError(t, f.conn.Create(u).Error)
	require.NoError(t, f.conn.Model(u).Updates(map[string]any{"is_admin": admin, "email_verified": verified}).Error)
	return f.reload(t, u.ID)
}

func (f *fixture) reload(t *testing.T, id uint) *authm.User {
	t.Helper()
	var u authm.User
	require.NoError(t, f.conn.First(&u, id).Error)
	return &u
}

// session mints a session for the account as the database holds it now, the
// way a sign-in does.
func (f *fixture) session(t *testing.T, id uint) string {
	t.Helper()
	token, err := f.jwt.CreateToken(f.reload(t, id))
	require.NoError(t, err)
	return token
}

func (f *fixture) honoured(token string) bool {
	_, err := f.jwt.ValidateToken(token)
	return err == nil
}

func TestRevoke_EndsOnlyTheNamedAccountsSessions(t *testing.T) {
	f := newFixture(t)
	userSession := f.session(t, f.user.ID)
	adminSession := f.session(t, f.anchor.ID)
	strangerSession := f.session(t, f.stranger.ID)
	require.True(t, f.honoured(userSession))

	var out bytes.Buffer
	require.NoError(t, revoke(f.conn, &out, revokeJob{roles: []string{"user"}, dryRun: true}, testNow))
	assert.Contains(t, out.String(), "Would revoke: role=user id=")
	assert.True(t, f.honoured(userSession), "a dry run ends nothing")
	assert.Nil(t, f.reload(t, f.user.ID).SessionsValidAfter)

	out.Reset()
	require.NoError(t, revoke(f.conn, &out, revokeJob{roles: []string{"user"}}, testNow))
	assert.Contains(t, out.String(), "Revoked: role=user id=")
	assert.Contains(t, out.String(), testNow.Format(time.RFC3339))
	assert.NotContains(t, out.String(), "@"+fixtureDomain)
	assert.False(t, f.honoured(userSession), "a session minted before the revoke is refused")
	assert.True(t, f.honoured(f.session(t, f.user.ID)), "a session minted after it is honoured")
	assert.True(t, f.honoured(adminSession), "the admin account is untouched")
	assert.True(t, f.honoured(strangerSession), "a stranger's tagged account is untouched")
	assert.Nil(t, f.reload(t, f.anchor.ID).SessionsValidAfter)
	assert.Nil(t, f.reload(t, f.stranger.ID).SessionsValidAfter)

	// --all ends every existing test account's sessions and skips the roles
	// with no account yet; a named missing role is refused.
	userSession = f.session(t, f.user.ID)
	out.Reset()
	require.NoError(t, revoke(f.conn, &out, revokeJob{roles: stageguard.Roles(), all: true}, testNow))
	assert.Contains(t, out.String(), "Skipped: role=user2 has no account yet.")
	assert.Contains(t, out.String(), "Skipped: role=unverified has no account yet.")
	assert.Contains(t, out.String(), "Accounts whose sessions ended: 2.")
	assert.Contains(t, out.String(), "still signs in until it expires", "revoke says a leaked link outlives it")
	assert.Contains(t, out.String(), testNow.Add(contracts.MagicLinkTokenTTL).Format(time.RFC3339), "the latest expiry, to the second")
	assert.Contains(t, out.String(), "Untouched: API tokens")
	assert.False(t, f.honoured(userSession))
	assert.False(t, f.honoured(adminSession))
	assert.True(t, f.honoured(strangerSession))
	assert.True(t, f.reload(t, f.user.ID).SessionsValidAfter.After(testNow), "two revocations never share an instant")

	err := revoke(f.conn, &bytes.Buffer{}, revokeJob{roles: []string{"user2"}}, testNow)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not exist")

	// An account that fails its identity check stops the whole run: the admin
	// account, revoked earlier in the same run, is rolled back, and no
	// "Revoked" line is printed for it.
	before := f.reload(t, f.user.ID).SessionsValidAfter
	adminBefore := f.reload(t, f.anchor.ID).SessionsValidAfter
	unverified := f.addUser(t, fixtureAddress("unverified"), true, false)
	out.Reset()
	err = revoke(f.conn, &out, revokeJob{roles: stageguard.Roles(), all: true}, testNow)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is_admin")
	assert.NotContains(t, out.String(), "Revoked")
	assert.Equal(t, before, f.reload(t, f.user.ID).SessionsValidAfter)
	assert.Equal(t, adminBefore, f.reload(t, f.anchor.ID).SessionsValidAfter)
	require.NoError(t, f.conn.Model(unverified).Update("is_admin", false).Error)

	// The unverified account's sessions end whatever its verified state.
	require.NoError(t, f.conn.Model(unverified).Update("email_verified", true).Error)
	out.Reset()
	require.NoError(t, revoke(f.conn, &out, revokeJob{roles: []string{"unverified"}}, testNow))
	assert.Contains(t, out.String(), "Revoked: role=unverified id=")

	// A second admin-flagged anchor is ambiguous: nothing is revoked.
	f.addUser(t, "other+psy-stage-admin@other.example.test", true, true)
	err = revoke(f.conn, &bytes.Buffer{}, revokeJob{roles: []string{"user"}}, testNow)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "more than one")
}

// fakeSignUp stands in for stage's sign-up: it records each address and
// creates the row the product would, unverified.
type fakeSignUp struct {
	t         *testing.T
	f         *fixture
	addresses []string
	createRow bool
}

func (s *fakeSignUp) register(apiOrigin, address string) error {
	assert.Equal(s.t, testAPIOrigin, apiOrigin)
	s.addresses = append(s.addresses, address)
	if s.createRow {
		s.f.addUser(s.t, address, false, false)
	}
	return nil
}

func TestCreate_RegistersRestoresAndIsIdempotent(t *testing.T) {
	f := newFixture(t)
	signUp := &fakeSignUp{t: t, f: f, createRow: true}
	var secrets []string
	var out bytes.Buffer

	// A dry run of a missing account plans the sign-up and makes none.
	require.NoError(t, create(f.conn, &out, createJob{role: "unverified", dryRun: true}, signUp.register, testAPIOrigin, &secrets))
	assert.Contains(t, out.String(), "Would register")
	assert.Empty(t, signUp.addresses)

	out.Reset()
	require.NoError(t, create(f.conn, &out, createJob{role: "unverified"}, signUp.register, testAPIOrigin, &secrets))
	assert.Equal(t, []string{fixtureAddress("unverified")}, signUp.addresses, "the sign-up goes to the anchor's mailbox with the role's tag")
	assert.Contains(t, secrets, fixtureAddress("unverified"), "the address is scrubbed from any error")
	assert.Contains(t, out.String(), "Registered by this run. The unverified account is in the state its role requires")
	assert.NotContains(t, out.String(), "@"+fixtureDomain)
	resolved, err := stageguard.ResolveAccount(f.conn, "unverified")
	require.NoError(t, err, "the new account can mint at once")

	// A second run writes nothing.
	updatedAt := f.reload(t, resolved.ID).UpdatedAt
	out.Reset()
	require.NoError(t, create(f.conn, &out, createJob{role: "unverified"}, signUp.register, testAPIOrigin, &secrets))
	assert.Contains(t, out.String(), "No changes")
	assert.Len(t, signUp.addresses, 1)
	assert.Equal(t, updatedAt, f.reload(t, resolved.ID).UpdatedAt)

	// Verified by any path, the unverified account is restored, and only by a
	// confirmed run.
	require.NoError(t, f.conn.Model(&authm.User{}).Where("id = ?", resolved.ID).Update("email_verified", true).Error)
	out.Reset()
	require.NoError(t, create(f.conn, &out, createJob{role: "unverified", dryRun: true}, signUp.register, testAPIOrigin, &secrets))
	assert.Contains(t, out.String(), "Would restore")
	assert.True(t, f.reload(t, resolved.ID).EmailVerified)
	out.Reset()
	require.NoError(t, create(f.conn, &out, createJob{role: "unverified"}, signUp.register, testAPIOrigin, &secrets))
	assert.Contains(t, out.String(), "Restored")
	assert.False(t, f.reload(t, resolved.ID).EmailVerified)
	assert.True(t, f.reload(t, f.user.ID).EmailVerified, "no other account changes")
	assert.True(t, f.reload(t, f.anchor.ID).EmailVerified)
	assert.Len(t, signUp.addresses, 1)

	// user2 is registered and left for the product's email to verify.
	out.Reset()
	require.NoError(t, create(f.conn, &out, createJob{role: "user2"}, signUp.register, testAPIOrigin, &secrets))
	assert.Equal(t, fixtureAddress("user2"), signUp.addresses[1])
	assert.Contains(t, out.String(), "not verified yet")
	assert.Contains(t, out.String(), "never verifies an address")
	user2, _, err := stageguard.FindManagedAccount(f.conn, "user2")
	require.NoError(t, err)
	assert.False(t, user2.EmailVerified)
	assert.NotEqual(t, f.stranger.ID, user2.ID, "the stranger's tagged sign-up is neither chosen nor in the way")
	out.Reset()
	require.NoError(t, create(f.conn, &out, createJob{role: "user2"}, signUp.register, testAPIOrigin, &secrets))
	assert.Contains(t, out.String(), "No changes")
	assert.Contains(t, out.String(), "Existing account: registered")
	assert.Contains(t, out.String(), "this run did not register it", "an account this run did not register is never called safe to verify")
	assert.Contains(t, out.String(), "otherwise tell the owner")
	assert.Len(t, signUp.addresses, 2)
	require.NoError(t, f.conn.Model(user2).Update("email_verified", true).Error)
	out.Reset()
	require.NoError(t, create(f.conn, &out, createJob{role: "user2"}, signUp.register, testAPIOrigin, &secrets))
	assert.Contains(t, out.String(), "No changes. The user2 account is in the state its role requires")
	assert.True(t, f.reload(t, user2.ID).EmailVerified, "create never un-verifies a verified role")
}

func TestCreate_Refusals(t *testing.T) {
	f := newFixture(t)
	var secrets []string

	// The roles create does not make are refused even if called directly.
	for _, role := range []string{"user", "admin", "owner"} {
		err := create(f.conn, &bytes.Buffer{}, createJob{role: role}, nil, testAPIOrigin, &secrets)
		require.Error(t, err, role)
	}

	// A sign-up that answers success but leaves no account is an error.
	silent := &fakeSignUp{t: t, f: f}
	err := create(f.conn, &bytes.Buffer{}, createJob{role: "user2"}, silent.register, testAPIOrigin, &secrets)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no account has the address")

	// A failed sign-up's error is scrubbed of the address by run.
	failing := func(_, address string) error { return errors.New("sign-up for " + address + " failed") }
	err = create(f.conn, &bytes.Buffer{}, createJob{role: "user2"}, failing, testAPIOrigin, &secrets)
	require.Error(t, err)
	assert.NotContains(t, stageguard.Scrub(err.Error(), secrets), fixtureAddress("user2"))
	assert.Contains(t, err.Error(), "do not verify or use it", "after a failed sign-up the account is never called safe")

	// A sign-up answered USER_EXISTS means someone else registered the
	// address after this run's check.
	taken := func(string, string) error { return errAddressTaken }
	err = create(f.conn, &bytes.Buffer{}, createJob{role: "user2"}, taken, testAPIOrigin, &secrets)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "someone else registered")

	// An existing account that may not sign in is not reopened.
	closed := f.addUser(t, fixtureAddress("unverified"), false, true)
	require.NoError(t, f.conn.Model(closed).Update("is_active", false).Error)
	err = create(f.conn, &bytes.Buffer{}, createJob{role: "unverified"}, failing, testAPIOrigin, &secrets)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not reopen")
	assert.True(t, f.reload(t, closed.ID).EmailVerified)

	// An admin-flagged account at the role's address is refused, not restored.
	require.NoError(t, f.conn.Model(closed).Updates(map[string]any{"is_active": true, "is_admin": true}).Error)
	err = create(f.conn, &bytes.Buffer{}, createJob{role: "unverified"}, failing, testAPIOrigin, &secrets)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is_admin")
	assert.True(t, f.reload(t, closed.ID).EmailVerified)

	// An account holding a credential create never makes (a stranger's
	// sign-up with a passkey or a provider) is neither adopted, restored nor
	// signed in as.
	require.NoError(t, f.conn.Model(closed).Update("is_admin", false).Error)
	require.NoError(t, f.conn.Create(&authm.OAuthAccount{UserID: closed.ID, Provider: "google", ProviderUserID: "stranger-1"}).Error)
	var out bytes.Buffer
	err = create(f.conn, &out, createJob{role: "unverified"}, failing, testAPIOrigin, &secrets)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create never makes")
	assert.NotContains(t, out.String(), "Account:", "nothing from a refused run is printed")
	assert.True(t, f.reload(t, closed.ID).EmailVerified, "not restored")
	require.NoError(t, f.conn.Model(closed).Update("email_verified", false).Error)
	_, err = stageguard.ResolveAccount(f.conn, "unverified")
	require.Error(t, err, "and not signed in as")
	assert.Contains(t, err.Error(), "create never makes")
	require.NoError(t, f.conn.Where("user_id = ?", closed.ID).Delete(&authm.OAuthAccount{}).Error)
	_, err = stageguard.ResolveAccount(f.conn, "unverified")
	require.NoError(t, err)

	// A missing creatable account, and a verified role awaiting its email,
	// are refused with the next step.
	_, err = stageguard.ResolveAccount(f.conn, "user2")
	require.Error(t, err)
	assert.Contains(t, err.Error(), stageguard.CreateCommand("user2"))
	pending := f.addUser(t, fixtureAddress("user2"), false, false)
	_, err = stageguard.ResolveAccount(f.conn, "user2")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "verification email")
	require.NoError(t, f.conn.Delete(pending).Error)

	// Without the anchor there is no address to register.
	require.NoError(t, f.conn.Model(f.anchor).Update("is_admin", false).Error)
	err = create(f.conn, &bytes.Buffer{}, createJob{role: "user2"}, failing, testAPIOrigin, &secrets)
	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "no stage admin-flagged account"), err.Error())
}
