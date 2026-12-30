package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	"psychic-homily-backend/internal/api/middleware"
	"psychic-homily-backend/internal/config"
	autherrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

// deleteAccountRecorder records which of the two deletions the handler asked
// the service for, and with what.
type deleteAccountRecorder struct {
	withPassword int
	passwordless int
	userID       uint
	reason       *string
	stamp        *time.Time
	err          error
}

func (r *deleteAccountRecorder) handler() *AuthHandler {
	return authHandler(func(ah *AuthHandler) {
		ah.config = setPasswordConfig()
		ah.userService = &testhelpers.MockUserService{
			VerifyPasswordFn: func(_, password string) error {
				if password != "correct-password" {
					return errors.New("mismatch")
				}
				return nil
			},
			SoftDeleteAccountFn: func(userID uint, reason *string) error {
				r.withPassword++
				r.userID, r.reason = userID, reason
				return r.err
			},
			SoftDeletePasswordlessAccountFn: func(userID uint, reason *string, stamp *time.Time) error {
				r.passwordless++
				r.userID, r.reason, r.stamp = userID, reason, stamp
				return r.err
			},
		}
	})
}

func (r *deleteAccountRecorder) requireNothingDeleted(t *testing.T) {
	t.Helper()
	if r.withPassword+r.passwordless != 0 {
		t.Fatalf("a refused request reached the service: %d with a password, %d without", r.withPassword, r.passwordless)
	}
}

// deleteFromFrontend is a deletion request from the frontend for
// passwordlessUser's account, with no password.
func deleteFromFrontend() *DeleteAccountRequest {
	input := &DeleteAccountRequest{Origin: setPasswordFrontend}
	input.Body.AccountID = passwordlessUser().ID
	return input
}

func freshCookieSession(user *authm.User) context.Context {
	return testhelpers.CtxWithCookieSession(user, time.Now().Add(-time.Minute), time.Now())
}

func assertDeleteRefused(t *testing.T, resp *DeleteAccountResponse, code, message string) {
	t.Helper()
	if resp.Body.Success || resp.Body.ErrorCode != code || resp.Body.Message != message {
		t.Errorf("got success=%v %s %q, want a %s refusal saying %q",
			resp.Body.Success, resp.Body.ErrorCode, resp.Body.Message, code, message)
	}
	if resp.SetCookie.Name != "" {
		t.Error("a refusal must leave the session cookie alone")
	}
}

// An absent or empty hash is no password, so a recent session closes either.
func TestDeleteAccountHandler_PasswordlessFreshSessionDeletes(t *testing.T) {
	for name, hash := range map[string]*string{"absent hash": nil, "empty hash": strPtr("")} {
		t.Run(name, func(t *testing.T) {
			rec := &deleteAccountRecorder{}
			user := passwordlessUser()
			user.PasswordHash = hash
			input := deleteFromFrontend()
			input.Body.Reason = strPtr("moving on")

			resp, err := rec.handler().DeleteAccountHandler(freshCookieSession(user), input)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !resp.Body.Success || resp.Body.GracePeriodDays != 30 || resp.Body.DeletionDate == "" {
				t.Errorf("got %+v, want a scheduled deletion", resp.Body)
			}
			if rec.passwordless != 1 || rec.withPassword != 0 {
				t.Fatalf("service calls: %d passwordless, %d with a password, want the passwordless one", rec.passwordless, rec.withPassword)
			}
			if rec.userID != user.ID || rec.reason == nil || *rec.reason != "moving on" {
				t.Errorf("service got user=%d reason=%v", rec.userID, rec.reason)
			}
			// The stamp the session was validated against, so the service can
			// refuse a session revoked since.
			if rec.stamp != user.SessionsValidAfter {
				t.Errorf("service got stamp %v, want the session's %v", rec.stamp, user.SessionsValidAfter)
			}
			if resp.SetCookie.Name != config.AuthCookieName || resp.SetCookie.Value != "" || resp.SetCookie.MaxAge != -1 {
				t.Errorf("cookie = %+v, want the auth cookie cleared", resp.SetCookie)
			}
		})
	}
}

// A password sent for an account that has none is not evidence of anything.
func TestDeleteAccountHandler_PasswordlessStaleSessionRefusedForReauth(t *testing.T) {
	for name, authAt := range map[string]time.Time{
		"stale session":                 time.Now().Add(-middleware.RecentSessionWindow - time.Minute),
		"no authentication time at all": {},
	} {
		t.Run(name, func(t *testing.T) {
			rec := &deleteAccountRecorder{}
			input := deleteFromFrontend()
			input.Body.Password = "correct-password"

			// Minted now: a renewal is no evidence of a recent sign-in.
			ctx := testhelpers.CtxWithCookieSession(passwordlessUser(), authAt, time.Now())
			_, err := rec.handler().DeleteAccountHandler(ctx, input)

			var refusal *middleware.ReauthRequiredError
			if !errors.As(err, &refusal) {
				t.Fatalf("expected a re-authentication refusal, got %v", err)
			}
			if refusal.GetStatus() != http.StatusForbidden || refusal.ErrorCode != autherrors.CodeReauthRequired {
				t.Errorf("refusal = %d %s, want 403 %s", refusal.GetStatus(), refusal.ErrorCode, autherrors.CodeReauthRequired)
			}
			rec.requireNothingDeleted(t)
		})
	}
}

func TestDeleteAccountHandler_PasswordlessAPITokenRefused(t *testing.T) {
	rec := &deleteAccountRecorder{}
	_, err := rec.handler().DeleteAccountHandler(testhelpers.CtxWithAPIToken(passwordlessUser()), deleteFromFrontend())

	var refusal *middleware.SessionCredentialRequiredError
	if !errors.As(err, &refusal) {
		t.Fatalf("expected a session-credential refusal, got %v", err)
	}
	if refusal.GetStatus() != http.StatusForbidden || refusal.ErrorCode != autherrors.CodeSessionCredentialRequired {
		t.Errorf("refusal = %d %s, want 403 %s", refusal.GetStatus(), refusal.ErrorCode, autherrors.CodeSessionCredentialRequired)
	}
	rec.requireNothingDeleted(t)
}

// A cookie session is honored only from the frontend; a session the caller put
// in the Authorization header needs no origin. A session of unknown source is
// held to the cookie's rule.
func TestDeleteAccountHandler_PasswordlessOriginGate(t *testing.T) {
	fresh := time.Now()
	cookie := testhelpers.CtxWithCookieSession(passwordlessUser(), fresh, fresh)
	header := testhelpers.CtxWithBearerSession(passwordlessUser(), fresh, fresh)
	unknown := testhelpers.CtxWithSession(passwordlessUser(), fresh)

	cases := []struct {
		name            string
		ctx             context.Context
		origin, referer string
		wantDeleted     bool
	}{
		{"cookie from the www Origin", cookie, "https://www.psychichomily.com", "", true},
		{"cookie with our Referer alone", cookie, "", "https://psychichomily.com/profile", true},
		{"cookie from a foreign Origin", cookie, "https://evil.example", "", false},
		{"cookie from a same-site subdomain", cookie, "https://stage.psychichomily.com", "", false},
		{"cookie with no Origin or Referer", cookie, "", "", false},
		{"header with no Origin or Referer", header, "", "", true},
		{"unknown source with no Origin or Referer", unknown, "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &deleteAccountRecorder{}
			input := deleteFromFrontend()
			input.Origin, input.Referer = tc.origin, tc.referer
			resp, err := rec.handler().DeleteAccountHandler(tc.ctx, input)
			if tc.wantDeleted {
				if err != nil || !resp.Body.Success || rec.passwordless != 1 {
					t.Fatalf("want the account deleted: resp=%+v err=%v calls=%d", resp, err, rec.passwordless)
				}
				return
			}
			testhelpers.AssertHumaErrorWithDetail(t, err, http.StatusForbidden, deleteAccountOriginRefusal)
			rec.requireNothingDeleted(t)
		})
	}
}

// A recent session never stands in for a password the account has.
func TestDeleteAccountHandler_PasswordAccountNeedsItsPasswordHoweverFresh(t *testing.T) {
	hash := "$2a$not-a-real-hash"
	for password, want := range map[string]struct{ code, message string }{
		"":      {autherrors.CodeValidationFailed, "Password is required"},
		"wrong": {autherrors.CodeInvalidCredentials, "Password is incorrect"},
	} {
		t.Run(want.code, func(t *testing.T) {
			rec := &deleteAccountRecorder{}
			user := passwordlessUser()
			user.PasswordHash = &hash
			input := deleteFromFrontend()
			input.Body.Password = password

			resp, err := rec.handler().DeleteAccountHandler(freshCookieSession(user), input)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			assertDeleteRefused(t, resp, want.code, want.message)
			rec.requireNothingDeleted(t)
		})
	}
}

// The password is the whole confirmation: neither a recent sign-in, a session
// credential nor an origin is asked of an account that sent it.
func TestDeleteAccountHandler_PasswordAccountNeedsNothingElse(t *testing.T) {
	hash := "$2a$not-a-real-hash"
	user := passwordlessUser()
	user.PasswordHash = &hash
	for name, ctx := range map[string]context.Context{
		"stale session": testhelpers.CtxWithCookieSession(user, time.Now().Add(-48*time.Hour), time.Now()),
		"API token":     testhelpers.CtxWithAPIToken(user),
	} {
		t.Run(name, func(t *testing.T) {
			rec := &deleteAccountRecorder{}
			input := &DeleteAccountRequest{}
			input.Body.Password = "correct-password"

			resp, err := rec.handler().DeleteAccountHandler(ctx, input)
			if err != nil || !resp.Body.Success {
				t.Fatalf("want the account deleted: resp=%+v err=%v", resp, err)
			}
			if rec.withPassword != 1 || rec.passwordless != 0 {
				t.Errorf("service calls: %d with a password, %d passwordless", rec.withPassword, rec.passwordless)
			}
		})
	}
}

// What the service finds under the row lock, after the session was validated.
func TestDeleteAccountHandler_PasswordlessServiceRefusals(t *testing.T) {
	t.Run("a password set meanwhile is asked for", func(t *testing.T) {
		rec := &deleteAccountRecorder{err: autherrors.ErrPasswordRequired()}
		resp, err := rec.handler().DeleteAccountHandler(freshCookieSession(passwordlessUser()), deleteFromFrontend())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		assertDeleteRefused(t, resp, autherrors.CodeValidationFailed, "Password is required")
	})

	t.Run("an account closed meanwhile", func(t *testing.T) {
		closed := autherrors.ErrAccountInactive()
		rec := &deleteAccountRecorder{err: closed}
		resp, err := rec.handler().DeleteAccountHandler(freshCookieSession(passwordlessUser()), deleteFromFrontend())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		assertDeleteRefused(t, resp, autherrors.CodeAccountInactive, closed.Message)
	})

	t.Run("a session revoked meanwhile is signed out", func(t *testing.T) {
		rec := &deleteAccountRecorder{err: autherrors.ErrTokenInvalid(fmt.Errorf("user 42: %w", shared.ErrSessionRevoked))}
		_, err := rec.handler().DeleteAccountHandler(freshCookieSession(passwordlessUser()), deleteFromFrontend())

		var refusal *middleware.SessionRefusedError
		if !errors.As(err, &refusal) || refusal.GetStatus() != http.StatusUnauthorized || refusal.ErrorCode != autherrors.CodeTokenInvalid {
			t.Fatalf("got %v, want a 401 %s", err, autherrors.CodeTokenInvalid)
		}
		var headers huma.HeadersError
		if !errors.As(err, &headers) || !strings.Contains(headers.GetHeaders().Get("Set-Cookie"), config.AuthCookieName+"=;") {
			t.Error("the refusal must clear the auth cookie")
		}
	})

	t.Run("a failure is a 5xx and keeps the cookie", func(t *testing.T) {
		rec := &deleteAccountRecorder{err: errors.New("db error")}
		resp, err := rec.handler().DeleteAccountHandler(freshCookieSession(passwordlessUser()), deleteFromFrontend())
		var authErr *autherrors.AuthError
		if !errors.As(err, &authErr) || authErr.Code != autherrors.CodeServiceUnavailable {
			t.Fatalf("got %v, want %s", err, autherrors.CodeServiceUnavailable)
		}
		assertDeleteRefused(t, resp, autherrors.CodeServiceUnavailable, autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable))
	})
}

// The summary tells the person beforehand what the delete route will say about
// the age of their sign-in, so each session is put to both.
func TestGetDeletionSummaryHandler_RecentSignInMatchesTheDeleteRoute(t *testing.T) {
	for name, tc := range map[string]struct {
		ctx  context.Context
		want bool
	}{
		"fresh session":                      {freshCookieSession(passwordlessUser()), true},
		"stale session":                      {testhelpers.CtxWithCookieSession(passwordlessUser(), time.Now().Add(-middleware.RecentSessionWindow-time.Minute), time.Now()), false},
		"renewed session of unknown sign-in": {testhelpers.CtxWithCookieSession(passwordlessUser(), time.Time{}, time.Now()), false},
		"API token":                          {testhelpers.CtxWithAPIToken(passwordlessUser()), false},
	} {
		t.Run(name, func(t *testing.T) {
			rec := &deleteAccountRecorder{}
			h := rec.handler()
			h.userService.(*testhelpers.MockUserService).GetDeletionSummaryFn = func(uint) (*contracts.DeletionSummary, error) {
				return &contracts.DeletionSummary{CommentsCount: 3, HasEdits: true}, nil
			}

			summary, err := h.GetDeletionSummaryHandler(tc.ctx, &struct{}{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if summary.Body.RecentSignIn != tc.want {
				t.Errorf("recent_sign_in = %v, want %v", summary.Body.RecentSignIn, tc.want)
			}
			if summary.Body.CommentsCount != 3 || !summary.Body.HasEdits {
				t.Errorf("comments_count = %d, has_edits = %v, want the service's 3 and true", summary.Body.CommentsCount, summary.Body.HasEdits)
			}

			_, err = h.DeleteAccountHandler(tc.ctx, deleteFromFrontend())
			if deleted := err == nil && rec.passwordless == 1; deleted != tc.want {
				t.Errorf("the delete route deleted = %v (err %v), but the summary said %v", deleted, err, tc.want)
			}
		})
	}
}

// A confirmation given for one account must not delete the one the browser has
// signed in to since. The password is right in every case, so nothing but the
// account id refuses.
func TestDeleteAccountHandler_RefusesAnotherAccount(t *testing.T) {
	hash := "$2a$not-a-real-hash"
	withPassword := passwordlessUser()
	withPassword.PasswordHash = &hash

	for name, tc := range map[string]struct {
		user      *authm.User
		accountID uint
		refused   bool
	}{
		"no password, its own account":  {passwordlessUser(), passwordlessUser().ID, false},
		"no password, another account":  {passwordlessUser(), passwordlessUser().ID + 1, true},
		"no password, no account named": {passwordlessUser(), 0, true},
		"password, its own account":     {withPassword, withPassword.ID, false},
		"password, another account":     {withPassword, withPassword.ID + 1, true},
		"password, no account named":    {withPassword, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			rec := &deleteAccountRecorder{}
			input := deleteFromFrontend()
			input.Body.AccountID = tc.accountID
			input.Body.Password = "correct-password"

			resp, err := rec.handler().DeleteAccountHandler(freshCookieSession(tc.user), input)
			if !tc.refused {
				if err != nil || !resp.Body.Success || rec.userID != tc.user.ID {
					t.Fatalf("want account %d deleted: resp=%+v err=%v service got %d", tc.user.ID, resp, err, rec.userID)
				}
				return
			}
			var refusal *middleware.AccountMismatchError
			if !errors.As(err, &refusal) || refusal.GetStatus() != http.StatusForbidden || refusal.ErrorCode != autherrors.CodeAccountMismatch {
				t.Fatalf("got %v, want a 403 %s", err, autherrors.CodeAccountMismatch)
			}
			rec.requireNothingDeleted(t)
		})
	}
}

// The id the dialog sends back and the address it shows come from one answer.
func TestGetDeletionSummaryHandler_NamesTheAccount(t *testing.T) {
	for name, email := range map[string]*string{"with an address": strPtr("me@example.com"), "with none": nil} {
		t.Run(name, func(t *testing.T) {
			h := (&deleteAccountRecorder{}).handler()
			h.userService.(*testhelpers.MockUserService).GetDeletionSummaryFn = func(uint) (*contracts.DeletionSummary, error) {
				return &contracts.DeletionSummary{}, nil
			}
			user := passwordlessUser()
			user.Email = email
			want := ""
			if email != nil {
				want = *email
			}

			summary, err := h.GetDeletionSummaryHandler(freshCookieSession(user), &struct{}{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if summary.Body.AccountID != user.ID || summary.Body.Email != want {
				t.Errorf("summary names account %d %q, want %d %q", summary.Body.AccountID, summary.Body.Email, user.ID, want)
			}
		})
	}
}
