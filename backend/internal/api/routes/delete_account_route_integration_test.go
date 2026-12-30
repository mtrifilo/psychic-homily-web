package routes

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	autherrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
)

// POST /auth/account/delete driven through the ROUTER: the body's optional
// password, the header binding and the refusals' status and body are all
// decided outside the handler function.

const deleteAccountPath = "/auth/account/delete"

// sendCookieDelete posts to the delete route as the browser does, with the
// session in the auth cookie. An empty origin sends no Origin header.
func (f *setPasswordFixture) sendCookieDelete(body, origin, ip, session string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, deleteAccountPath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	req.AddCookie(&http.Cookie{Name: config.AuthCookieName, Value: session})
	req.RemoteAddr = ip
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	return w
}

// passwordlessDelete is the body that asks for the fixture account's deletion.
func (f *setPasswordFixture) passwordlessDelete() string {
	return fmt.Sprintf(`{"account_id":%d}`, f.user.ID)
}

func (f *setPasswordFixture) requireAccountOpen(t *testing.T) {
	t.Helper()
	var stored authm.User
	if err := f.td.DB.First(&stored, f.user.ID).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !stored.IsActive || stored.DeletedAt != nil {
		t.Fatal("a refused request closed the account")
	}
}

func TestDeleteAccountRoute_PasswordlessAccount(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Setenv(DisableAuthRateLimitsEnvVar, "1")
	f := newSetPasswordFixture(t, "delete-passwordless-route@test.com")
	const ip = "203.0.113.191:1234"
	fresh := f.session(t, time.Now())

	requireForbidden := func(t *testing.T, w *httptest.ResponseRecorder, code string) {
		t.Helper()
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403; body %s", w.Code, w.Body.String())
		}
		if reply := decodeSetPasswordReply(t, w.Body.String()); reply.ErrorCode != code {
			t.Errorf("error_code = %q, want %q", reply.ErrorCode, code)
		}
		if cookie := w.Header().Get("Set-Cookie"); cookie != "" {
			t.Errorf("a refusal sent Set-Cookie %q", cookie)
		}
		f.requireAccountOpen(t)
	}

	t.Run("a stale session is asked to sign in again", func(t *testing.T) {
		stale := f.session(t, time.Now().Add(-2*time.Hour))
		requireForbidden(t, f.sendCookieDelete(f.passwordlessDelete(), setPasswordFrontend, ip, stale), autherrors.CodeReauthRequired)
	})

	for name, origin := range map[string]string{"foreign Origin": "https://evil.example", "no Origin": ""} {
		t.Run("a cookie request with "+name+" is refused", func(t *testing.T) {
			w := f.sendCookieDelete(f.passwordlessDelete(), origin, ip, fresh)
			if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "Delete your account from Settings") {
				t.Fatalf("got %d %s, want the 403 origin refusal", w.Code, w.Body.String())
			}
			f.requireAccountOpen(t)
		})
	}

	// The empty body is what a client that predates account_id sends.
	for name, body := range map[string]string{
		"another account":  fmt.Sprintf(`{"account_id":%d}`, f.user.ID+1),
		"no account named": `{}`,
	} {
		t.Run("a request for "+name+" is refused", func(t *testing.T) {
			requireForbidden(t, f.sendCookieDelete(body, setPasswordFrontend, ip, fresh), autherrors.CodeAccountMismatch)
		})
	}

	t.Run("a fresh session closes the account and clears the cookie", func(t *testing.T) {
		w := f.sendCookieDelete(f.passwordlessDelete(), setPasswordFrontend, ip, fresh)
		if reply := decodeSetPasswordReply(t, w.Body.String()); w.Code != http.StatusOK || !reply.Success {
			t.Fatalf("got %d %s, want success", w.Code, w.Body.String())
		}
		cookie := w.Header().Get("Set-Cookie")
		if !strings.HasPrefix(cookie, config.AuthCookieName+"=;") || !strings.Contains(cookie, "Max-Age=0") {
			t.Errorf("Set-Cookie = %q, want the auth cookie cleared", cookie)
		}
		var stored authm.User
		if err := f.td.DB.First(&stored, f.user.ID).Error; err != nil {
			t.Fatalf("reload: %v", err)
		}
		if stored.IsActive || stored.DeletedAt == nil {
			t.Error("the account is still open")
		}
		if w := f.sendCookieDelete(f.passwordlessDelete(), setPasswordFrontend, ip, fresh); w.Code != http.StatusUnauthorized {
			t.Errorf("the closed account's session answered %d, want 401", w.Code)
		}
	})
}

// An API token cannot close an account that has no password, and the account's
// own session can: the refusal is about the credential, not the account.
func TestDeleteAccountRoute_PasswordlessAPITokenRefused(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Setenv(DisableAuthRateLimitsEnvVar, "1")
	f := newSetPasswordFixture(t, "delete-api-token-route@test.com")
	const ip = "203.0.113.194:1234"

	// API tokens validate only for an admin owner, on the process-wide handle
	// the middleware reads when the router is built.
	if err := f.td.DB.Model(f.user).Update("is_admin", true).Error; err != nil {
		t.Fatalf("make the account an admin: %v", err)
	}
	prev := db.DB
	db.DB = f.td.DB
	t.Cleanup(func() { db.DB = prev })
	cfg := testConfig()
	cfg.Email.FrontendURL = setPasswordFrontend
	router := chi.NewRouter()
	SetupRoutes(router, f.sc, cfg)

	apiToken, err := f.sc.APIToken.CreateToken(f.user.ID, nil, 1)
	if err != nil {
		t.Fatalf("mint API token: %v", err)
	}
	w := sendAuthed(t, router, http.MethodPost, deleteAccountPath, f.passwordlessDelete(), ip, apiToken.Token)
	reply := decodeSetPasswordReply(t, w.Body.String())
	if w.Code != http.StatusForbidden || reply.ErrorCode != autherrors.CodeSessionCredentialRequired {
		t.Fatalf("got %d %s, want 403 %s", w.Code, w.Body.String(), autherrors.CodeSessionCredentialRequired)
	}
	f.requireAccountOpen(t)

	// In the Authorization header, so no Origin is asked for.
	w = sendAuthed(t, router, http.MethodPost, deleteAccountPath, f.passwordlessDelete(), ip, f.session(t, time.Now()))
	if reply := decodeSetPasswordReply(t, w.Body.String()); w.Code != http.StatusOK || !reply.Success {
		t.Fatalf("a bearer session: got %d %s, want success", w.Code, w.Body.String())
	}
}

// An account with a password is asked for it however recently it signed in,
// and leaving the field out reaches the handler rather than failing the schema.
func TestDeleteAccountRoute_PasswordAccountNeedsItsPassword(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Setenv(DisableAuthRateLimitsEnvVar, "1")
	f := newSetPasswordFixture(t, "delete-password-route@test.com")
	const ip = "203.0.113.192:1234"
	const password = "a-new-strong-password-1!"
	if err := f.sc.User.SetPassword(f.user.ID, password, nil); err != nil {
		t.Fatalf("set password: %v", err)
	}
	fresh := f.session(t, time.Now())

	for _, body := range []string{`{}`, `{"password":""}`} {
		w := f.sendCookieDelete(body, setPasswordFrontend, ip, fresh)
		reply := decodeSetPasswordReply(t, w.Body.String())
		if w.Code != http.StatusOK || reply.Success || reply.ErrorCode != autherrors.CodeValidationFailed || reply.Message != "Password is required" {
			t.Fatalf("%s: got %d %s, want a 200 VALIDATION_FAILED refusal", body, w.Code, w.Body.String())
		}
		f.requireAccountOpen(t)
	}

	w := f.sendCookieDelete(`{"password":"`+password+`"}`, setPasswordFrontend, ip, f.session(t, time.Now().Add(-2*time.Hour)))
	if reply := decodeSetPasswordReply(t, w.Body.String()); w.Code != http.StatusOK || !reply.Success {
		t.Fatalf("the password from a stale session: got %d %s, want success", w.Code, w.Body.String())
	}
}

// One counter meters the route for both kinds of account, refusals included.
func TestDeleteAccountRoute_PasswordlessSpendsThePasswordConfirmBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Setenv(DisableAuthRateLimitsEnvVar, "")
	f := newSetPasswordFixture(t, "delete-passwordless-budget@test.com")
	const ip = "203.0.113.193:1234"
	stale := f.session(t, time.Now().Add(-2*time.Hour))

	for i := 0; i < PasswordConfirmAttemptsPerMinute; i++ {
		if w := f.sendCookieDelete(f.passwordlessDelete(), setPasswordFrontend, ip, stale); w.Code != http.StatusForbidden {
			t.Fatalf("attempt %d = %d %s, want 403", i+1, w.Code, w.Body.String())
		}
	}
	w := f.sendCookieDelete(f.passwordlessDelete(), setPasswordFrontend, ip, stale)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "60" {
		t.Fatalf("past the budget: %d, Retry-After %q, want 429 and 60", w.Code, w.Header().Get("Retry-After"))
	}
}

// The summary answers for the session that asks, and for nobody without one.
func TestDeletionSummaryRoute_AnswersTheSessionsOwnAccount(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	t.Setenv(DisableAuthRateLimitsEnvVar, "1")
	f := newSetPasswordFixture(t, "deletion-summary-route@test.com")
	const path = "/auth/account/deletion-summary"
	const ip = "203.0.113.195:1234"

	for name, tc := range map[string]struct {
		authAt time.Time
		want   bool
	}{
		"fresh": {time.Now(), true},
		"stale": {time.Now().Add(-2 * time.Hour), false},
	} {
		t.Run(name, func(t *testing.T) {
			w := sendAuthed(t, f.router, http.MethodGet, path, "", ip, f.session(t, tc.authAt))
			var body struct {
				RecentSignIn  *bool  `json:"recent_sign_in"`
				CommentsCount *int64 `json:"comments_count"`
				HasEdits      *bool  `json:"has_edits"`
				AccountID     uint   `json:"account_id"`
				Email         string `json:"email"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusOK {
				t.Fatalf("got %d %s (%v)", w.Code, w.Body.String(), err)
			}
			if body.RecentSignIn == nil || *body.RecentSignIn != tc.want {
				t.Errorf("recent_sign_in in %s, want %v", w.Body.String(), tc.want)
			}
			if body.AccountID != f.user.ID || body.Email != "deletion-summary-route@test.com" {
				t.Errorf("the summary names another account: %s", w.Body.String())
			}
			if body.CommentsCount == nil || body.HasEdits == nil {
				t.Errorf("comments_count or has_edits missing from %s", w.Body.String())
			}
		})
	}

	t.Run("no session", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = ip
		w := httptest.NewRecorder()
		f.router.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "comments_count") {
			t.Fatalf("got %d %s, want 401 and no counts", w.Code, w.Body.String())
		}
	})
}
