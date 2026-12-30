package middleware

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"psychic-homily-backend/internal/config"
	autherrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/logger"
)

// This rule lives beside the session-credential readers it asks, and NOT in
// api/handlers/shared, which is where a handler helper would otherwise go.
// That package must not import this one: this package imports services/admin,
// and services/admin's internal tests import handlers/shared, so an import of
// middleware there closes a cycle in the admin test binary. The same
// constraint is stated on ShowSubResourceVisible in that package.
//
// Issuing a credential, or attaching a new way to sign in, is the kind of
// change a stolen session must not be able to make on its own. The caller has
// to have proven the account recently.
//
// The exception is a credential any session can already read back, the
// personal feed token: rotating it grants a session nothing it could not
// already read, so it asks only RequireSessionCredential (below). The sites
// that take this exception are listed in sessionCredentialMints
// (api/handlers/shared/mint_gate_test.go).
//
// Deleting an account that has no password asks the same question, because
// nothing else in that request proves the account. An account that has one
// confirms with it, and a recent session does not stand in for it.
//
// Removing a credential (a passkey, a provider identity, a feed token, an API
// token) is not gated: revocation has to stay available to someone who has
// just realised a credential leaked, and whether the downgrade side deserves
// its own rule is a separate decision.
//
// RecentSessionWindow is what "recently" means. A user who just signed in and
// walked to Settings is inside it; a week-old cookie riding in a browser
// someone else is sitting at is not.
//
// The window an account actually gets is this plus whatever future stamp the
// claim reader still believes (maxAuthTimeSkew, internal/services/auth/jwt.go):
// this value bounds the past, not the total.
const RecentSessionWindow = 10 * time.Minute

// ReauthFactor is what the caller must present before the operation is allowed.
//
// It is a LOG LABEL. Every non-satisfied value takes the same path, and the
// passkey case is not resolved (see the KNOWN GAP below), so rendering one as
// user-facing copy would tell a passkey-only account to check its email.
type ReauthFactor string

const (
	// ReauthAlreadySatisfied: the session's own authentication is recent
	// enough to count.
	ReauthAlreadySatisfied ReauthFactor = "recent_session"
	ReauthPassword         ReauthFactor = "password"
	ReauthPasskey          ReauthFactor = "passkey"
	ReauthMagicLink        ReauthFactor = "magic_link"
)

// ReauthFactorFor decides what a caller must present to add a credential to an
// account, or to delete one that has no password. It is the one place that
// DECISION is made: RequireRecentSessionAuth asks it for every gated API call,
// and the OAuth link path asks it directly because its refusal is a browser
// redirect rather than a 403. Two refusals, one rule; a third caller answers
// the question here or it is a second rule.
//
// The rule:
//
//   - a session authenticated within RecentSessionWindow counts on its own
//   - otherwise the account's own factor: its password if one is set, else a
//     passkey if one is registered, else a magic-link confirmation
//
// The fallback order is by what the account actually holds, not by preference:
// an OAuth-only account has no password and need not have a passkey, and
// demanding one it does not hold would lock exactly those users out.
//
// The facts are parameters rather than a *User because the principal the JWT
// middleware supplies is loaded without its passkey relation, so a version
// that read the model would silently answer magic_link for every passkey
// account. Callers state what they know.
//
// KNOWN GAP: no caller resolves hasPasskey, so a passkey-only account is
// reported as magic_link. Every non-satisfied factor takes the same path, so
// this changes the log label, not the decision.
//
// sessionAuthenticatedAt is when an authentication factor last completed for
// the session credential, from the token's auth_at claim rather than from its
// issue time: a renewal moves the issue time with no factor behind it. A zero
// value establishes no authentication time and is not evidence of freshness,
// which is also what an API-token principal presents.
//
// A slightly future sessionAuthenticatedAt counts as fresh: the stamping clock
// and the reading clock need not agree to the second. The reader that supplies
// this value bounds how far ahead it may sit.
func ReauthFactorFor(hasPassword, hasPasskey bool, sessionAuthenticatedAt, now time.Time) ReauthFactor {
	if !sessionAuthenticatedAt.IsZero() && now.Sub(sessionAuthenticatedAt) < RecentSessionWindow {
		return ReauthAlreadySatisfied
	}
	if hasPassword {
		return ReauthPassword
	}
	if hasPasskey {
		return ReauthPasskey
	}
	return ReauthMagicLink
}

// ReauthRequiredError is the refusal a gated operation answers with when the
// request's session did not authenticate recently enough.
//
// 403 rather than the browser redirect the OAuth link path uses: these are API
// calls made by fetch and by the CLI, and neither can follow a redirect to a
// sign-in page.
//
// The body is JWTErrorResponse, the shape this package's other auth denials
// already write, so the frontend parses one envelope for every such refusal.
// Embedding it rather than restating its fields is what keeps that true.
// Success is left at its zero value, which is the false the envelope means.
type ReauthRequiredError struct {
	JWTErrorResponse
}

func (e *ReauthRequiredError) Error() string { return e.Message }

// GetStatus satisfies huma.StatusError, which is what makes huma serialize
// this value as the response body rather than wrapping it in an ErrorModel.
func (e *ReauthRequiredError) GetStatus() int { return http.StatusForbidden }

// reauthFactorFromContext is ReauthFactorFor asked of the request's principal
// and session, now.
func reauthFactorFromContext(ctx context.Context) ReauthFactor {
	// hasPasskey is false: see the KNOWN GAP on ReauthFactorFor.
	return ReauthFactorFor(
		GetUserFromContext(ctx).HasPassword(),
		false,
		GetSessionAuthTimeFromContext(ctx),
		time.Now(),
	)
}

// HasRecentSessionAuth reports whether RequireRecentSessionAuth would let the
// request through at this moment. It is for telling a person in advance that
// they will have to sign in again; it refuses nothing, so an operation that
// needs a recent sign-in still calls RequireRecentSessionAuth.
func HasRecentSessionAuth(ctx context.Context) bool {
	return reauthFactorFromContext(ctx) == ReauthAlreadySatisfied
}

// RequireRecentSessionAuth returns nil when the request's session authenticated
// recently enough to add a credential to the account, or to delete an account
// that has no password, and a *ReauthRequiredError when it did not.
//
// A recent session satisfies it whether or not the account has a password, so
// an operation that must have the password checks that itself.
//
// It reads the principal and the authentication time from the request context
// (reauthFactorFromContext), so every gated operation asks the same question
// of the same facts. operation names the one that was refused, in the log,
// whose event name says credential mint for all of them.
func RequireRecentSessionAuth(ctx context.Context, operation string) error {
	factor := reauthFactorFromContext(ctx)
	if factor == ReauthAlreadySatisfied {
		return nil
	}

	var userID uint
	if user := GetUserFromContext(ctx); user != nil {
		userID = user.ID
	}
	logger.AuthWarn(ctx, "credential_mint_refused_stale_session",
		"operation", operation,
		"user_id", userID,
		"required_factor", string(factor),
	)

	return &ReauthRequiredError{JWTErrorResponse: JWTErrorResponse{
		Message:   autherrors.ToExternalMessage(autherrors.CodeReauthRequired),
		ErrorCode: autherrors.CodeReauthRequired,
		RequestID: logger.GetRequestID(ctx),
	}}
}

// SessionCredentialRequiredError is the refusal an operation answers with
// when the request's principal was established by an API token: 403
// SESSION_CREDENTIAL_REQUIRED in the JWTErrorResponse envelope. Not
// ReauthRequiredError, whose remedy (sign in again) does nothing for a
// token.
type SessionCredentialRequiredError struct {
	JWTErrorResponse
}

func (e *SessionCredentialRequiredError) Error() string { return e.Message }

// GetStatus satisfies huma.StatusError, so huma writes this value as the body.
func (e *SessionCredentialRequiredError) GetStatus() int { return http.StatusForbidden }

// RequireSessionCredential returns nil when the request's principal was
// established by a session JWT (a CLI token is one), and a
// *SessionCredentialRequiredError when it was established by an API token
// (phk_). The protected group admits both, so an
// operation a token must not perform asks this. It says nothing about how
// recently the session authenticated (RequireRecentSessionAuth). operation
// names the one that was refused, in the log.
func RequireSessionCredential(ctx context.Context, operation string) error {
	if IsSessionCredentialFromContext(ctx) {
		return nil
	}

	var userID uint
	if user := GetUserFromContext(ctx); user != nil {
		userID = user.ID
	}
	logger.AuthWarn(ctx, "operation_refused_not_a_session",
		"operation", operation,
		"user_id", userID,
	)

	return &SessionCredentialRequiredError{JWTErrorResponse: JWTErrorResponse{
		Message:   autherrors.ToExternalMessage(autherrors.CodeSessionCredentialRequired),
		ErrorCode: autherrors.CodeSessionCredentialRequired,
		RequestID: logger.GetRequestID(ctx),
	}}
}

// AccountMismatchError is the body and status of the refusal
// RefuseAccountMismatch returns: 403 ACCOUNT_MISMATCH in the JWTErrorResponse
// envelope.
type AccountMismatchError struct {
	JWTErrorResponse
}

func (e *AccountMismatchError) Error() string { return e.Message }

// GetStatus satisfies huma.StatusError, so huma writes this value as the body.
func (e *AccountMismatchError) GetStatus() int { return http.StatusForbidden }

// RefuseAccountMismatch is the answer to a request that names an account other
// than its session's, or names none where one is required. It leaves the
// session and its cookie alone. operation names the one that was refused, in
// the log.
func RefuseAccountMismatch(ctx context.Context, operation string) error {
	var userID uint
	if user := GetUserFromContext(ctx); user != nil {
		userID = user.ID
	}
	logger.AuthWarn(ctx, "operation_refused_account_mismatch",
		"operation", operation,
		"user_id", userID,
	)
	return &AccountMismatchError{JWTErrorResponse: JWTErrorResponse{
		Message:   autherrors.ToExternalMessage(autherrors.CodeAccountMismatch),
		ErrorCode: autherrors.CodeAccountMismatch,
		RequestID: logger.GetRequestID(ctx),
	}}
}

// SessionRefusedError is the body and status of the refusal RefuseSession
// returns: 401 TOKEN_INVALID in the JWTErrorResponse envelope.
type SessionRefusedError struct {
	JWTErrorResponse
}

func (e *SessionRefusedError) Error() string { return e.Message }

// GetStatus satisfies huma.StatusError, so huma writes this value as the body.
func (e *SessionRefusedError) GetStatus() int { return http.StatusUnauthorized }

// RefuseSession is the answer of a JSON credential mint (a write, or the
// session refresh), or of a passwordless account deletion, whose read of the
// account, locked or not, found the request's session revoked after session
// validation (HumaJWTMiddleware, or LenientHumaJWTMiddleware for the refresh)
// accepted it
// (shared.ErrSessionRevoked): the code and message validation gives that
// session next, as a 401 TOKEN_INVALID that also clears the auth cookie
// session describes, as HumaJWTMiddleware does. It logs the refusal of
// operation for the request's principal, with cause.
//
// An operation whose response already has its own envelope for a closed account
// (ACCOUNT_INACTIVE) keeps it; RefuseSession is for the revoked session, and
// for a closed account only where the operation has no such envelope.
func RefuseSession(ctx context.Context, operation string, cause error, session config.SessionConfig) error {
	var userID uint
	if user := GetUserFromContext(ctx); user != nil {
		userID = user.ID
	}
	logger.AuthWarn(ctx, "credential_mint_refused_session_no_longer_valid",
		"operation", operation,
		"user_id", userID,
		"error", cause.Error(),
	)
	clear := session.ClearAuthCookie()
	return huma.ErrorWithHeaders(&SessionRefusedError{JWTErrorResponse: JWTErrorResponse{
		Message:   invalidTokenMessage,
		ErrorCode: autherrors.CodeTokenInvalid,
		RequestID: logger.GetRequestID(ctx),
	}}, http.Header{"Set-Cookie": {clear.String()}})
}
