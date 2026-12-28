// Package errors provides custom error types for the application.
package errors

import (
	"fmt"
	"net/http"

	"psychic-homily-backend/internal/legal"
	"psychic-homily-backend/internal/logger"
)

// Auth error codes
const (
	// CodeInvalidCredentials indicates wrong email or password
	CodeInvalidCredentials = "INVALID_CREDENTIALS"
	// CodeUserNotFound indicates email doesn't exist (internal use, maps to INVALID_CREDENTIALS externally)
	CodeUserNotFound = "USER_NOT_FOUND"
	// CodeTokenExpired indicates the JWT token has expired
	CodeTokenExpired = "TOKEN_EXPIRED"
	// CodeTokenInvalid indicates the JWT is malformed or has an invalid signature
	CodeTokenInvalid = "TOKEN_INVALID"
	// CodeTokenMissing indicates no token was provided
	CodeTokenMissing = "TOKEN_MISSING"
	// CodeServiceUnavailable indicates the database or a service is down
	CodeServiceUnavailable = "SERVICE_UNAVAILABLE"
	// CodeUserExists indicates an email is already registered
	CodeUserExists = "USER_EXISTS"
	// CodeValidationFailed indicates request validation failed
	CodeValidationFailed = "VALIDATION_FAILED"
	// CodeUnauthorized indicates the user is not authorized for the action
	CodeUnauthorized = "UNAUTHORIZED"
	// CodeUnknown indicates an unknown error occurred
	CodeUnknown = "UNKNOWN"
	// CodeAccountLocked indicates the account is locked due to too many failed attempts
	CodeAccountLocked = "ACCOUNT_LOCKED"
	// CodeAccountInactive indicates the account exists but may not sign in
	// (authm.User.CanSignIn: deactivated or soft-deleted). Distinct from
	// CodeInvalidCredentials so the frontend can special-case the copy. It is
	// returned only after the caller has proved the credential (a password, a
	// provider-authenticated identity, a verified passkey assertion, or, on an
	// OAuth link, a signed session for the account being linked), so it is not
	// an enumeration oracle beyond what sign-in already exposes.
	CodeAccountInactive = "ACCOUNT_INACTIVE"
	// CodeAccountRecoverable indicates the account may not sign in because it
	// was deleted and is still inside its recovery window, so the caller can
	// restore it through account recovery. It takes the place of
	// CodeAccountInactive for that one state and for no other: a deactivated
	// account, or a deleted one past its window, gets CodeAccountInactive.
	//
	// It names the deletion, which CodeAccountInactive does not, so it goes
	// only to a caller who may already learn it: one who proved the account's
	// credential, or an OAuth sign-in whose provider vouches for the address
	// of an account whose address is verified. Account recovery answers that
	// mailbox's holder with a recovery email exactly when the account is
	// recoverable. An account with no address cannot be recovered there and
	// keeps CodeAccountInactive.
	CodeAccountRecoverable = "ACCOUNT_RECOVERABLE"
	// CodeNoPasswordSet indicates the user has no password (OAuth-only account)
	CodeNoPasswordSet = "NO_PASSWORD_SET"
	// CodePasswordAlreadySet indicates a request to set a first password found
	// the account already holding one: set by a concurrent request, or held all
	// along. Changing an existing password goes through change-password, which
	// asks for the current one.
	CodePasswordAlreadySet = "PASSWORD_ALREADY_SET"
	// CodeTermsAcceptanceRequired indicates a sign-up arrived without an
	// acceptance of a Terms of Service and Privacy Policy version an account
	// may be created with: none at all, or one naming a version
	// legal.AcceptedVersions refuses.
	CodeTermsAcceptanceRequired = "TERMS_ACCEPTANCE_REQUIRED"
	// CodeAgeConfirmationRequired indicates a sign-up gave no date of birth, or
	// one under legal.MinSignupAge, or came from a browser refused for its age.
	CodeAgeConfirmationRequired = "AGE_CONFIRMATION_REQUIRED"
	// CodeInvalidReplyPermission indicates an unrecognized default-reply-permission value.
	CodeInvalidReplyPermission = "INVALID_REPLY_PERMISSION"
	// CodeUsernameTaken indicates a username unique-constraint violation on profile update.
	CodeUsernameTaken = "USERNAME_TAKEN"
	// CodeOAuthLinkRefused indicates an OAuth sign-in whose address already
	// belongs to an account was refused the link. Distinct from CodeUserExists,
	// which means a signup collided: this refusal has a remediation path and
	// says so, and retuning the signup copy must not retune this one.
	CodeOAuthLinkRefused = "OAUTH_LINK_REFUSED"
	// CodeOAuthIdentityInUse indicates the provider identity a signed-in user
	// tried to attach is already attached to a different account.
	CodeOAuthIdentityInUse = "OAUTH_IDENTITY_IN_USE"
	// CodeOAuthProviderAlreadyLinked indicates the signed-in user's account
	// already holds a different identity from the same provider.
	CodeOAuthProviderAlreadyLinked = "OAUTH_PROVIDER_ALREADY_LINKED"
	// CodeOAuthLinkExpired indicates a link attempt arrived at the callback
	// without a live link intent, so the account to attach to is unknown.
	CodeOAuthLinkExpired = "OAUTH_LINK_EXPIRED"
	// CodeOAuthSignupExpired indicates the "Create your account" step named a
	// pending sign-up that is gone: expired, already used, or never issued to
	// this browser. One code for all three, so a caller learns nothing about
	// which.
	CodeOAuthSignupExpired = "OAUTH_SIGNUP_EXPIRED"
	// CodeOAuthLinkPendingExpired indicates a pending link that is gone:
	// expired, already used by the other proof, or never issued to this
	// browser. One code for all three, as with CodeOAuthSignupExpired.
	CodeOAuthLinkPendingExpired = "OAUTH_LINK_PENDING_EXPIRED"
	// CodeReauthRequired indicates that a change the session alone would
	// authorize (adding a credential to the account, or deleting an account
	// that has no password) was refused because the request's session did not
	// authenticate recently enough. Distinct from CodeUnauthorized: the caller IS the account owner
	// and the session IS valid, so a surface that reads this must offer a fresh
	// sign-in rather than report a permission failure or clear the session.
	CodeReauthRequired = "REAUTH_REQUIRED"
	// CodeSessionCredentialRequired indicates an operation refused because the
	// request authenticated with an API token rather than a signed-in session.
	// Distinct from CodeReauthRequired: signing in again does not help the
	// caller, which has to use the website instead of the token.
	CodeSessionCredentialRequired = "SESSION_CREDENTIAL_REQUIRED"
	// CodeAccountMismatch indicates an operation refused because the account it
	// names is not the one the request's session belongs to, or because it had
	// to name one and did not. The session is valid: the surface that sent the
	// request was showing another account.
	CodeAccountMismatch = "ACCOUNT_MISMATCH"
	// CodeEmailVerificationRequired indicates that an operation for the
	// signed-in account was refused because the account has no verified
	// address. It carries two refusals: connecting a provider identity
	// (ErrEmailVerificationRequired, authm.User.MayConnectProvider) and
	// sending the calendar steps email (ErrCalendarStepsAddressUnverified).
	// The caller IS the account owner; the remedy is verifying the address,
	// then trying again. Each refusal's message travels on its AuthError;
	// ToExternalMessage gives only the provider one, so a surface keys its
	// copy on the operation as well as the code.
	CodeEmailVerificationRequired = "EMAIL_VERIFICATION_REQUIRED"
	// CodeUnknownHomeMetro indicates a home-area metro code that does not resolve
	// in the CBSA dataset venue and artist metros are drawn from. Typed so the
	// handler can tell a rejected value from a failed write, which must not both
	// report "your input was invalid".
	CodeUnknownHomeMetro = "UNKNOWN_HOME_METRO"
)

// AuthError represents an authentication-related error with additional context.
type AuthError struct {
	Code      string // Error code (e.g., "INVALID_CREDENTIALS")
	Message   string // User-facing message
	Internal  error  // Original error (logged, not exposed to client)
	RequestID string // Request ID for correlation
	Minutes   int    // Lock duration in minutes (used with CodeAccountLocked)
}

// Error implements the error interface.
func (e *AuthError) Error() string {
	if e.Internal != nil {
		return fmt.Sprintf("%s: %s (internal: %v)", e.Code, e.Message, e.Internal)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Unwrap returns the internal error for errors.Is/As compatibility.
func (e *AuthError) Unwrap() error {
	return e.Internal
}

// UserMessage returns the user-safe message (without internal details).
func (e *AuthError) UserMessage() string {
	return e.Message
}

// authCodeHTTPStatus is the HTTP status each code answers with when an
// AuthError reaches the client as a handler error. A code missing here answers
// 500 (see HTTPStatus); the errors package tests fail when a declared code is
// missing, so adding a code means choosing its status here.
var authCodeHTTPStatus = map[string]int{
	CodeInvalidCredentials: http.StatusUnauthorized,
	// Answers as INVALID_CREDENTIALS does (ToExternalCode), so the status must
	// match it too or the status alone tells an unknown address from a wrong
	// password.
	CodeUserNotFound:       http.StatusUnauthorized,
	CodeTokenExpired:       http.StatusUnauthorized,
	CodeTokenInvalid:       http.StatusUnauthorized,
	CodeTokenMissing:       http.StatusUnauthorized,
	CodeServiceUnavailable: http.StatusServiceUnavailable,
	CodeUserExists:         http.StatusConflict,
	CodeValidationFailed:   http.StatusBadRequest,
	// 403, not 401: the frontend reads every 401 as "no session" and signs the
	// viewer out, which is wrong for a caller who is signed in but refused.
	CodeUnauthorized:               http.StatusForbidden,
	CodeUnknown:                    http.StatusInternalServerError,
	CodeAccountLocked:              http.StatusLocked,
	CodeAccountInactive:            http.StatusForbidden,
	CodeAccountRecoverable:         http.StatusForbidden,
	CodeNoPasswordSet:              http.StatusConflict,
	CodePasswordAlreadySet:         http.StatusConflict,
	CodeTermsAcceptanceRequired:    http.StatusUnprocessableEntity,
	CodeAgeConfirmationRequired:    http.StatusUnprocessableEntity,
	CodeInvalidReplyPermission:     http.StatusBadRequest,
	CodeUsernameTaken:              http.StatusConflict,
	CodeOAuthLinkRefused:           http.StatusConflict,
	CodeOAuthIdentityInUse:         http.StatusConflict,
	CodeOAuthProviderAlreadyLinked: http.StatusConflict,
	CodeOAuthLinkExpired:           http.StatusBadRequest,
	CodeOAuthSignupExpired:         http.StatusBadRequest,
	CodeOAuthLinkPendingExpired:    http.StatusBadRequest,
	CodeReauthRequired:             http.StatusForbidden,
	CodeSessionCredentialRequired:  http.StatusForbidden,
	CodeAccountMismatch:            http.StatusForbidden,
	CodeEmailVerificationRequired:  http.StatusForbidden,
	CodeUnknownHomeMetro:           http.StatusUnprocessableEntity,
}

// HTTPStatus reports the HTTP status for the error's code.
//
// Deliberately not named GetStatus: that would make AuthError a
// huma.StatusError, and huma marshals a returned StatusError as the response
// body, so every exported field, Internal included, would reach the client.
// The API layer reads this status when it builds the response instead.
func (e *AuthError) HTTPStatus() int {
	if status, ok := authCodeHTTPStatus[e.Code]; ok {
		return status
	}
	return http.StatusInternalServerError
}

// ExternalMessage is the message a client may see: UserMessage, unless
// ToExternalCode rewrites the code, in which case the rewritten code's message,
// so the message cannot say what the rewritten code conceals.
func (e *AuthError) ExternalMessage() string {
	if code := ToExternalCode(e.Code); code != e.Code {
		return ToExternalMessage(code)
	}
	return e.UserMessage()
}

// WithRequestID returns a copy of the error with the request ID set.
func (e *AuthError) WithRequestID(requestID string) *AuthError {
	return &AuthError{
		Code:      e.Code,
		Message:   e.Message,
		Internal:  e.Internal,
		RequestID: requestID,
		Minutes:   e.Minutes,
	}
}

// NewAuthError creates a new AuthError with the given parameters.
func NewAuthError(code, message string, internal error) *AuthError {
	return &AuthError{
		Code:     code,
		Message:  message,
		Internal: internal,
	}
}

// Predefined error constructors for common auth errors

// ErrInvalidCredentials creates an invalid credentials error.
func ErrInvalidCredentials(internal error) *AuthError {
	return NewAuthError(CodeInvalidCredentials, "Invalid email or password", internal)
}

// ErrUserNotFound creates a user not found error.
// Note: For security, this should be mapped to INVALID_CREDENTIALS in responses.
func ErrUserNotFound(email string) *AuthError {
	return NewAuthError(CodeUserNotFound, "User not found", fmt.Errorf("no user with email: %s", email))
}

// ErrUserNotFoundByID creates a user-not-found error for the by-ID lookup
// case (session refresh after the principal was hard- or soft-deleted).
//
// Distinct from ErrUserNotFound(email) because the by-ID lookup does NOT have
// the enumeration-safety concern that maps CodeUserNotFound to
// CodeInvalidCredentials externally — the user already proved possession of
// a token signed for this userID, so there is no email-enumeration oracle to
// protect. Routes that need "this session principal is gone" semantics
// (RefreshTokenHandler, eventually GetProfileHandler) inspect the typed
// AuthError and emit HTTP 401 + CodeUnauthorized so the client clears the
// session and redirects to login rather than retrying against a 5xx.
func ErrUserNotFoundByID(userID uint, internal error) *AuthError {
	return NewAuthError(CodeUserNotFound, "User not found", fmt.Errorf("no user with id %d: %w", userID, internal))
}

// ErrTokenExpired creates a token expired error.
func ErrTokenExpired(internal error) *AuthError {
	return NewAuthError(CodeTokenExpired, "Your session has expired. Please log in again.", internal)
}

// ErrTokenInvalid creates a token invalid error.
func ErrTokenInvalid(internal error) *AuthError {
	return NewAuthError(CodeTokenInvalid, "Invalid authentication token", internal)
}

// ErrTokenMissing creates a token missing error.
func ErrTokenMissing() *AuthError {
	return NewAuthError(CodeTokenMissing, "Authentication required", nil)
}

// ErrServiceUnavailable creates a service unavailable error.
func ErrServiceUnavailable(service string, internal error) *AuthError {
	return NewAuthError(CodeServiceUnavailable, "Service temporarily unavailable", fmt.Errorf("%s: %w", service, internal))
}

// ErrUserExists creates a user already exists error.
//
// The internal error carries the address MASKED, because callers log the whole
// error chain and several of them do so beside a masked address or with no
// address of their own. A cleartext address here would be the only cleartext
// copy in those log lines. Callers that need the raw value already hold it.
func ErrUserExists(email string) *AuthError {
	return NewAuthError(CodeUserExists, "An account with this email already exists", fmt.Errorf("duplicate email: %s", logger.HashEmail(email)))
}

// The user-facing copy for the four OAuth-link refusals. Named constants so
// the constructor and ToExternalMessage cannot drift apart: they are the same
// string, and a caller that renders one where the other was expected must get
// the same words.
const (
	// Deliberately does not say "the method YOU set up". The caller has not
	// authenticated as this account and may not hold it at all, so asserting
	// they created it is both possibly false and a hint about someone else's
	// account. It states what the account has and what to do, nothing about
	// who the caller is.
	oauthLinkRefusedMessage = "An account already uses this email address. Sign in to that account first, then connect this provider in Settings under Connected accounts."
	// Apple's refusal names no Settings control, because there is none: Apple
	// arrives by a native-token POST rather than the goth handshake the link
	// route drives.
	appleSignInRefusedMessage         = "An account already uses this email address. Sign in to that account with the method it already has."
	oauthIdentityInUseMessage         = "This provider account is already connected to another Psychic Homily account. Disconnect it there first."
	oauthProviderAlreadyLinkedMessage = "Your account is already connected to a different account from this provider. Disconnect it first, then connect this one."
	oauthLinkExpiredMessage           = "That connection request expired. Start it again from Settings."
	oauthSignupExpiredMessage         = "This step stays open for 10 minutes and works once. Nothing was saved, so continue with Google to pick up where you left off."
	// The refusal is about the age of the sign-in, not about permission, and
	// the remedy is the one challenge every account shape holds. Names no
	// particular operation: the same refusal answers a token mint, setting a
	// password, a passkey registration and deleting an account that has no
	// password.
	//
	// The browser surfaces render REAUTH_REQUIRED_MESSAGE
	// (frontend/lib/errors/authErrors.ts) rather than this string, so a copy
	// edit here changes only what a CLI or a curl reader sees. Keep the two
	// saying the same thing.
	reauthRequiredMessage = "For security, sign in again before making this change."
	// Only an API-token caller is refused this way, so no browser surface
	// renders it; this string is what a script or a curl reader sees.
	sessionCredentialRequiredMessage = "This change can only be made from a signed-in session, not with an API token."
	// The delete-account dialog renders this string. It answers a request that
	// names no account too, so it does not claim that another one was named.
	accountMismatchMessage = "Nothing was deleted, because this request was not for the account you're signed in to. Reload the page and try again."
	// The browser auth pages render their own copy for ACCOUNT_RECOVERABLE
	// with a link to account recovery
	// (frontend/app/auth/_components/account-recoverable-message.tsx), so this
	// string is what a CLI, a native client or a curl reader sees.
	accountRecoverableMessage = "This account was deleted recently and can still be recovered. Request a recovery email from account recovery on the website."
	// The Settings card renders PASSWORD_ALREADY_SET_MESSAGE
	// (frontend/lib/errors/authErrors.ts), keyed on the code, so this string is
	// what a CLI or a curl reader sees. Keep the two saying the same thing.
	passwordAlreadySetMessage = "This account already has a password. Reload the page to change it."
	// The Settings card renders its own copy for EMAIL_VERIFICATION_REQUIRED
	// (frontend/features/auth/components/settings/oauth-accounts.tsx), keyed
	// on the code. Keep the two saying the same thing.
	emailVerificationRequiredMessage = "Verify your email address first, then connect this provider from this page."
)

// ErrEmailVerificationRequired creates the refusal for connecting a provider
// identity to an account whose address is not verified. Until it is,
// nothing shows that the account's holder reads that mailbox, and an
// identity they attach would keep signing in to an address that may belong
// to someone else.
func ErrEmailVerificationRequired(provider string) *AuthError {
	return NewAuthError(
		CodeEmailVerificationRequired,
		emailVerificationRequiredMessage,
		fmt.Errorf("account address is not verified: provider %s", provider),
	)
}

// ErrOAuthLinkRefused creates the refusal a goth OAuth sign-in gets when its
// address already belongs to an account. Every such sign-in is refused; the
// address is never a reason to attach an identity to an account.
//
// The message names the remediation (sign in, then connect from Settings)
// without naming WHICH method the account uses. An unauthenticated caller
// already learns from this refusal that the address is registered, which
// /auth/register and passkey signup answer more cheaply; enumerating the
// account's sign-in methods on top of that would be a new oracle, and it is
// the half a real owner does not need told to them.
//
// The address is masked in the internal error for the reason ErrUserExists
// documents: callers log the whole chain.
func ErrOAuthLinkRefused(email string) *AuthError {
	return NewAuthError(
		CodeOAuthLinkRefused,
		oauthLinkRefusedMessage,
		fmt.Errorf("oauth sign-in refused, address belongs to an account: %s", logger.HashEmail(email)),
	)
}

// ErrAppleSignInRefused is the same refusal for the Apple path, which needs
// its own copy: /auth/link/{provider} drives the goth handshake, Apple does
// not go through it, and Settings has no Apple control. Promising one there
// would send a user looking for something that does not exist.
func ErrAppleSignInRefused(email string) *AuthError {
	return NewAuthError(
		CodeOAuthLinkRefused,
		appleSignInRefusedMessage,
		fmt.Errorf("apple sign-in refused, address belongs to an account: %s", logger.HashEmail(email)),
	)
}

// ErrOAuthIdentityInUse creates the refusal for an authenticated link whose
// provider identity is already attached to a different account. The caller
// just authenticated as that identity, so naming its state leaks nothing to
// anyone who did not already hold it.
func ErrOAuthIdentityInUse(provider string) *AuthError {
	return NewAuthError(
		CodeOAuthIdentityInUse,
		oauthIdentityInUseMessage,
		fmt.Errorf("oauth identity already linked elsewhere: provider %s", provider),
	)
}

// ErrOAuthProviderAlreadyLinked creates the refusal for an authenticated link
// into an account that already holds a different identity from the same
// provider. Refused rather than overwritten: replacing the stored subject
// silently retargets which provider account can sign in as this user.
func ErrOAuthProviderAlreadyLinked(provider string) *AuthError {
	return NewAuthError(
		CodeOAuthProviderAlreadyLinked,
		oauthProviderAlreadyLinkedMessage,
		fmt.Errorf("account already holds another identity for provider %s", provider),
	)
}

// ErrOAuthLinkExpired creates the refusal for a link callback that arrives
// with no live intent, so the account to attach to is unknown. Fail-closed:
// this must never fall through to the sign-in path, which resolves an account
// from the provider's address instead of from the session that started it.
func ErrOAuthLinkExpired() *AuthError {
	return NewAuthError(
		CodeOAuthLinkExpired,
		oauthLinkExpiredMessage,
		nil,
	)
}

// ErrOAuthSignupExpired is the refusal for a "Create your account" step whose
// pending sign-up is expired, already used, or not this browser's. err is the
// internal cause; the message names none of them.
func ErrOAuthSignupExpired(err error) *AuthError {
	return NewAuthError(CodeOAuthSignupExpired, oauthSignupExpiredMessage, err)
}

// ErrOAuthLinkPendingExpired is the refusal for a proof whose pending link is
// expired, already used, or not this browser's. err is the internal cause.
// The message is the sign-in refusal's own: with no pending link left, the
// way to connect the provider is the one that refusal names.
func ErrOAuthLinkPendingExpired(err error) *AuthError {
	return NewAuthError(CodeOAuthLinkPendingExpired, oauthLinkRefusedMessage, err)
}

// ErrInvalidCredentialResponse is the refusal for a passkey ceremony response
// the relying party does not accept. Its callers state which responses those
// are.
func ErrInvalidCredentialResponse(internal error) *AuthError {
	return NewAuthError(CodeValidationFailed, "Invalid credential response", internal)
}

// ErrCredentialNotHeld is the refusal for deleting a passkey credential the
// account does not hold.
func ErrCredentialNotHeld(internal error) *AuthError {
	return NewAuthError(CodeValidationFailed, "Failed to delete credential", internal)
}

// ErrValidationFailed creates a validation error.
func ErrValidationFailed(message string) *AuthError {
	return NewAuthError(CodeValidationFailed, message, nil)
}

// ErrProviderEmailUnstorable is the refusal for an identity provider's email
// claim that no users row can hold: one Postgres rejects as text. Neither its
// message nor its internal error carries the claim.
func ErrProviderEmailUnstorable() *AuthError {
	return NewAuthError(CodeValidationFailed, ToExternalMessage(CodeValidationFailed),
		fmt.Errorf("provider email claim is not storable text"))
}

// ErrAccountLocked creates an account locked error with the unlock time.
func ErrAccountLocked(message string) *AuthError {
	return NewAuthError(CodeAccountLocked, message, nil)
}

// ErrAccountLockedWithMinutes creates an account locked error with the remaining lock duration.
func ErrAccountLockedWithMinutes(minutes int) *AuthError {
	return &AuthError{
		Code:    CodeAccountLocked,
		Message: fmt.Sprintf("Account temporarily locked due to too many failed login attempts. Please try again in %d minute(s).", minutes),
		Minutes: minutes,
	}
}

// ErrAccountInactive creates an error for an account that may not sign in
// (CodeAccountInactive). The user-facing message is intentionally vague
// ("Account unavailable. Please contact support.") rather than naming
// deactivation or deletion: the credential has already been proved, so this
// carries no enumeration signal beyond what sign-in leaks, but the vaguer copy
// avoids confirming the reason.
func ErrAccountInactive() *AuthError {
	return &AuthError{
		Code:    CodeAccountInactive,
		Message: "Account unavailable. Please contact support.",
	}
}

// ErrAccountRecoverable creates the refusal for an account that may not sign
// in because it was deleted and is inside its recovery window
// (CodeAccountRecoverable).
func ErrAccountRecoverable() *AuthError {
	return &AuthError{
		Code:    CodeAccountRecoverable,
		Message: accountRecoverableMessage,
	}
}

// ErrNoPasswordSet creates an error for OAuth-only accounts that don't have a password.
func ErrNoPasswordSet() *AuthError {
	return NewAuthError(CodeNoPasswordSet, "Cannot change password for OAuth-only accounts", nil)
}

// ErrPasswordTooLong refuses a new password bcrypt cannot hash (over 72
// bytes), which the password validator's 128-character bound admits. It is a
// CodeValidationFailed refusal: the caller fixes it by choosing a shorter one.
func ErrPasswordTooLong() *AuthError {
	return ErrValidationFailed("Password is too long. Try a shorter one.")
}

// ErrPasswordRequired creates the refusal for an operation an account confirms
// with its password when none was given (CodeValidationFailed).
func ErrPasswordRequired() *AuthError {
	return ErrValidationFailed("Password is required")
}

// ErrPasswordAlreadySet creates the refusal for setting a first password on an
// account that already holds one (CodePasswordAlreadySet).
func ErrPasswordAlreadySet() *AuthError {
	return NewAuthError(CodePasswordAlreadySet, passwordAlreadySetMessage, nil)
}

// ErrTermsAcceptanceRequired creates a signup terms-not-accepted error. The
// detail distinguishes "no consent / not accepted" from "version not accepted"
// so logs keep the cause without the handler string-matching the message.
func ErrTermsAcceptanceRequired(detail string) *AuthError {
	return NewAuthError(CodeTermsAcceptanceRequired, "Please accept the Terms of Service and Privacy Policy before creating an account.", fmt.Errorf("%s", detail))
}

// ErrAgeConfirmationRequired creates the refusal for a sign-up that gives no
// age, or one under legal.MinSignupAge. The detail names which, so logs keep
// the cause without the handler string-matching the message.
func ErrAgeConfirmationRequired(detail string) *AuthError {
	return NewAuthError(CodeAgeConfirmationRequired, ageConfirmationRequiredMessage, fmt.Errorf("%s", detail))
}

// ageConfirmationRequiredMessage states the outcome and the rule, never a
// verdict about the person's age, so it is true for every cause of the code:
// an under-age date, the refusal marker, and a request with no date of birth.
// The auth page shows the same sentence (frontend/lib/errors/authRefusalCopy.ts).
var ageConfirmationRequiredMessage = fmt.Sprintf(
	"Your account was not created. Psychic Homily accounts are for people %d and over.", legal.MinSignupAge)

// ErrInvalidReplyPermission creates an invalid default-reply-permission error.
func ErrInvalidReplyPermission(permission string) *AuthError {
	return NewAuthError(CodeInvalidReplyPermission, "Invalid reply permission", fmt.Errorf("invalid reply_permission: %s", permission))
}

// ErrUnknownHomeMetro creates a rejected-home-metro error. detail stays in the
// internal error: it is caller-supplied text, and the user-facing message says
// what to do about it without echoing anything back.
func ErrUnknownHomeMetro(detail string) *AuthError {
	return NewAuthError(CodeUnknownHomeMetro,
		"That is not a metro we recognize. Pick one from the list.",
		fmt.Errorf("unknown home metro: %s", detail))
}

// ErrUsernameTaken creates a username unique-constraint-violation error.
func ErrUsernameTaken(internal error) *AuthError {
	return NewAuthError(CodeUsernameTaken, "Username is already taken", internal)
}

// ToExternalCode converts internal error codes to external (safe) codes.
// This prevents leaking information like whether an email exists.
func ToExternalCode(code string) string {
	switch code {
	case CodeUserNotFound:
		return CodeInvalidCredentials
	case CodeAccountInactive:
		// Not enumeration-sensitive: the credential was proved before this
		// code is returned, so sign-in already leaks existence to its holder.
		// Keep the code distinct so the frontend can special-case it.
		return CodeAccountInactive
	default:
		return code
	}
}

// ToExternalMessage returns a safe user-facing message for the error code.
func ToExternalMessage(code string) string {
	switch code {
	case CodeInvalidCredentials, CodeUserNotFound:
		return "Invalid email or password"
	case CodeTokenExpired:
		return "Your session has expired. Please log in again."
	case CodeTokenInvalid:
		return "Invalid authentication token"
	case CodeTokenMissing:
		return "Authentication required"
	case CodeServiceUnavailable:
		return "Service temporarily unavailable. Please try again."
	case CodeUserExists:
		return "An account with this email already exists"
	case CodeOAuthLinkRefused:
		return oauthLinkRefusedMessage
	case CodeOAuthIdentityInUse:
		return oauthIdentityInUseMessage
	case CodeOAuthProviderAlreadyLinked:
		return oauthProviderAlreadyLinkedMessage
	case CodeOAuthLinkExpired:
		return oauthLinkExpiredMessage
	case CodeOAuthSignupExpired:
		return oauthSignupExpiredMessage
	case CodeOAuthLinkPendingExpired:
		return oauthLinkRefusedMessage
	case CodeReauthRequired:
		return reauthRequiredMessage
	case CodeSessionCredentialRequired:
		return sessionCredentialRequiredMessage
	case CodeAccountMismatch:
		return accountMismatchMessage
	case CodeEmailVerificationRequired:
		// The provider refusal's copy. The calendar steps refusal carries
		// its own (ErrCalendarStepsAddressUnverified).
		return emailVerificationRequiredMessage
	case CodeValidationFailed:
		return "Validation failed"
	case CodeAccountLocked:
		return "Account temporarily locked. Please try again later."
	case CodeAccountInactive:
		return "Account unavailable. Please contact support."
	case CodeAccountRecoverable:
		return accountRecoverableMessage
	case CodeNoPasswordSet:
		return "Cannot change password for OAuth-only accounts"
	case CodePasswordAlreadySet:
		return passwordAlreadySetMessage
	default:
		return "An error occurred"
	}
}
