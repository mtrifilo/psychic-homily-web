package contracts

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/golang-jwt/jwt/v5"
	"github.com/markbates/goth"

	authm "psychic-homily-backend/internal/models/auth"
)

// ──────────────────────────────────────────────
// Auth / JWT / Apple / WebAuthn / Password types
// ──────────────────────────────────────────────

// OAuthCompleter interface for mocking OAuth completion
type OAuthCompleter interface {
	CompleteUserAuth(w http.ResponseWriter, r *http.Request) (goth.User, error)
}

// VerificationTokenClaims contains JWT claims for email verification tokens.
type VerificationTokenClaims struct {
	UserID uint   `json:"user_id"`
	Email  string `json:"email"`
	jwt.RegisteredClaims
}

// MagicLinkTokenClaims contains JWT claims for magic link login tokens.
// DestinationRef is the id of the auth_email_outbox row the link was sent for
// when that row holds a destination, and 0 (no claim) when it holds none. The
// destination itself stays in the row, so the emailed URL never carries it;
// the ref is signed with the rest, so only the outbox can set it.
type MagicLinkTokenClaims struct {
	UserID         uint   `json:"user_id"`
	Email          string `json:"email"`
	DestinationRef uint   `json:"dst,omitempty"`
	jwt.RegisteredClaims
}

// MagicLinkTokenTTL is how long an emailed sign-in link works after it is
// sent, for a plain magic link and for one that proves the mailbox for a
// pending provider link alike. The frontend's sent-state copy states it
// (MAGIC_LINK_EXPIRY_MINUTES in frontend/lib/magic-link.ts).
const MagicLinkTokenTTL = 15 * time.Minute

// OAuthLinkTokenClaims contains JWT claims for the emailed sign-in link that
// proves the mailbox for a pending provider link. PendingLink is that pending
// link's reference (OAuthPendingLink.Ref).
type OAuthLinkTokenClaims struct {
	UserID      uint   `json:"user_id"`
	Email       string `json:"email"`
	PendingLink string `json:"pending_link"`
	jwt.RegisteredClaims
}

// PasswordResetTokenClaims contains JWT claims for the emailed password reset
// link. PasswordState is the fingerprint of the account's password hash when
// the link was minted (JWTService.CreatePasswordResetToken); the reset is
// honored only while the account's hash still has that fingerprint, so the
// first successful reset, or any other change to the password, spends it.
type PasswordResetTokenClaims struct {
	UserID        uint   `json:"user_id"`
	Email         string `json:"email"`
	PasswordState string `json:"pws"`
	jwt.RegisteredClaims
}

// PasswordResetTokenTTL is how long an emailed password reset link works after
// it is sent. The frontend's copy states it (PASSWORD_RESET_EXPIRY_MINUTES in
// frontend/lib/password-reset.ts), pinned to this value by a test.
const PasswordResetTokenTTL = 15 * time.Minute

// AccountRecoveryTokenClaims contains JWT claims for account recovery tokens.
type AccountRecoveryTokenClaims struct {
	UserID uint   `json:"user_id"`
	Email  string `json:"email"`
	jwt.RegisteredClaims
}

// AppleIdentityTokenClaims represents the claims in an Apple identity token
type AppleIdentityTokenClaims struct {
	Email         string `json:"email"`
	EmailVerified any    `json:"email_verified"` // Apple sends this as string "true" or bool
	jwt.RegisteredClaims
}

// IsEmailVerified reports whether Apple asserted it verified the address.
func (c *AppleIdentityTokenClaims) IsEmailVerified() bool {
	verified, _ := ParseEmailVerifiedClaim(c.EmailVerified)
	return verified
}

// ParseEmailVerifiedClaim reads one provider's email-verification flag. A JSON
// bool and the strings "true"/"false" both decode, because AppleIdentityToken-
// Claims.EmailVerified is typed any for exactly that reason.
//
// present is false for a nil claim and for any other shape, which keeps an
// unreadable value from being mistaken for an assertion in either direction.
// Callers that treat "the provider said nothing" the same as "the provider
// said no" can ignore it.
func ParseEmailVerifiedClaim(raw any) (verified bool, present bool) {
	switch v := raw.(type) {
	case bool:
		return v, true
	case string:
		switch v {
		case "true":
			return true, true
		case "false":
			return false, true
		}
	}
	return false, false
}

// AppleKeyNotFoundError refuses an Apple identity token whose key id Apple's
// key set does not hold. KeyID is the key id exactly as the token's header
// carries it, which is caller-supplied; Error leaves it out, so whoever logs
// the error decides how much of it to show.
type AppleKeyNotFoundError struct{ KeyID string }

func (e *AppleKeyNotFoundError) Error() string {
	return "apple public key not found for the token's key id"
}

// PasswordValidationResult contains the result of password validation
type PasswordValidationResult struct {
	Valid    bool
	Errors   []string
	Warnings []string
}

// LegalAcceptance records terms/privacy agreement metadata at account creation.
type LegalAcceptance struct {
	TermsAcceptedAt time.Time
	TermsVersion    string
	PrivacyVersion  string
	// AgeConfirmedAt is when the age was given and MinAgeAttested the age in
	// years: computed from DateOfBirth on the password, passkey and "Create
	// your account" paths, attested on Apple's. A zero MinAgeAttested means no
	// age was recorded.
	AgeConfirmedAt time.Time
	MinAgeAttested int
	// DateOfBirth is the date the age was computed from, nil on a path that
	// asks for an attestation rather than a date.
	DateOfBirth *time.Time
}

// SignupChallenge is what a passkey signup's begin step hands its finish step
// through the stored challenge: the address the account is created for and
// the consent begin validated. Finish records exactly these and reads neither
// from its own request.
type SignupChallenge struct {
	Email      string
	Acceptance LegalAcceptance
}

// OAuthSignupConsent carries consent details from OAuth signup initiation.
type OAuthSignupConsent struct {
	TermsAccepted  bool
	TermsVersion   string
	PrivacyVersion string
	AcceptedAt     time.Time
	// AgeConfirmed / MinAgeAttested capture the age an OAuth sign-up gave, in
	// years, mirroring TermsAccepted.
	AgeConfirmed   bool
	MinAgeAttested int
	// DateOfBirth is the date MinAgeAttested was computed from, nil when the
	// age was attested rather than computed.
	DateOfBirth *time.Time
}

// OAuthIdentity is what a provider asserted about the person who completed a
// handshake: the subject the identity resolves on, the address and whether
// the provider vouched for it, and the names and avatar it reported.
type OAuthIdentity struct {
	Provider      string
	Subject       string
	Email         string
	EmailVerified bool
	// EmailAuthoritative is set when the provider is the authority for the
	// mailbox (it hosts the address), not only a witness that it verified it
	// once. Only such an identity is offered a pending link to the account
	// that holds its address. It is read at the callback and not stored.
	EmailAuthoritative bool
	Name               string
	FirstName          string
	LastName           string
	AvatarURL          string
}

// OAuthSignupRequiredError is the refusal for an identity attached to no
// account, whose address no account holds, that arrived with no consent. It
// carries the identity, so a caller that can collect the consent itself can
// hold on to it, and it unwraps to Refusal, the typed consent refusal a caller
// that cannot collect consent reports as it is.
type OAuthSignupRequiredError struct {
	Identity OAuthIdentity
	Refusal  error
}

func (e *OAuthSignupRequiredError) Error() string {
	return "new oauth identity needs consent before an account is created"
}

func (e *OAuthSignupRequiredError) Unwrap() error {
	return e.Refusal
}

// OAuthLinkRequiredError is the refusal for an identity attached to no
// account whose address, which the provider verified and is the authority
// for (OAuthIdentity.EmailAuthoritative), belongs to an account UserID that
// may sign in and either holds no identity from that provider or has an
// address it never verified. Refusal is the CodeOAuthLinkRefused AuthError,
// so a caller that offers no way to prove the account answers with it
// unchanged; a caller that does holds Identity as a pending link for that
// account.
type OAuthLinkRequiredError struct {
	Identity OAuthIdentity
	UserID   uint
	Refusal  error
}

func (e *OAuthLinkRequiredError) Error() string {
	return "oauth identity's address belongs to an account it is not attached to"
}

func (e *OAuthLinkRequiredError) Unwrap() error {
	return e.Refusal
}

// OAuthPendingSignupTTL is how long a pending sign-up stays usable, and so the
// lifetime of the cookie that names it.
const OAuthPendingSignupTTL = 10 * time.Minute

// OAuthPendingLinkTTL is how long a pending link stays usable from the
// browser that started it, and so the lifetime of the cookie that names it.
// Asking for its emailed link keeps the pending link alive for as long as
// that link can be delivered and followed (HoldOAuthLinkForEmail); the
// browser's cookie still lapses at OAuthPendingLinkTTL.
const OAuthPendingLinkTTL = OAuthPendingSignupTTL

// OAuthPendingLink is a provider identity held until the person proves they
// hold the account UserID names. Ref names it to the emailed sign-in link
// without being able to read or consume it from a browser.
type OAuthPendingLink struct {
	Identity  OAuthIdentity
	UserID    uint
	ExpiresAt time.Time
	Ref       string
	// ReplacesIdentity is set when the account's address was never verified
	// and it holds an identity from Identity.Provider other than Identity:
	// the mailbox proof replaces that identity, and the password proof,
	// which never replaces one, is refused. It describes the account when
	// the pending link was read; the proofs decide again when they land.
	ReplacesIdentity bool
}

// OAuthLinkCompletion is a pending link finished by the mailbox proof: the
// account the identity joined, the new session issued for it, and the
// sanitised destination the sign-in named. EmailNewlyVerified is true only
// when this proof is what verified the account's address.
type OAuthLinkCompletion struct {
	User               *authm.User
	Token              string
	ReturnTo           string
	EmailNewlyVerified bool
}

// ErrPasswordResetLinkSpent is the cause of every refusal of an emailed
// password reset link that a new link would fix: the account it names is
// gone, its address changed, or its password changed after the link was
// minted, which includes the link's own first use.
var ErrPasswordResetLinkSpent = errors.New("password reset link no longer valid")

// PasswordResetCompletion is a password set by an emailed reset link: the
// account as the reset left it and the session issued for this browser.
// CalendarLinkReset is true only when this reset deleted a calendar-feed link
// a calendar app had read, the case in which it records the link reset.
type PasswordResetCompletion struct {
	User              *authm.User
	Token             string
	CalendarLinkReset bool
}

// OAuthSignupCompletion is a finished "Create your account" step: the account
// the pending sign-up resolved to and the session issued for it.
// AccountCreated is true only when this completion created the account; it is
// false when the identity was already attached to one.
type OAuthSignupCompletion struct {
	User           *authm.User
	Token          string
	AccountCreated bool
}

// OtherSessionsSignOut is every other session of an account signed out: the
// renewal of the caller's session that the caller goes on with.
// CalendarLinkReset is true only when the sign-out deleted a calendar-feed
// link a calendar app had read, the case in which it records the link reset.
type OtherSessionsSignOut struct {
	Token             string
	CalendarLinkReset bool
}

// OAuthPendingSignup is a provider identity held for the "Create your
// account" step, with the sanitised destination its sign-in named, or "" when
// it named none.
type OAuthPendingSignup struct {
	Identity  OAuthIdentity
	ReturnTo  string
	ExpiresAt time.Time
}

// ──────────────────────────────────────────────
// Auth Service Interface
// ──────────────────────────────────────────────

// SignInFactors is what an account can sign in with besides its linked
// providers. It carries no secret: a password's presence, never its hash, and
// a passkey count, never the credentials.
type SignInFactors struct {
	HasPassword  bool
	PasskeyCount int
}

// AuthServiceInterface defines the contract for authentication operations.
type AuthServiceInterface interface {
	OAuthLogin(w http.ResponseWriter, r *http.Request, provider string) error
	// OAuthCallback finishes the provider handshake and signs in the account
	// the identity resolves to. An identity that would need an account created
	// is refused with an error wrapping *OAuthSignupRequiredError, whose
	// Refusal is the CodeTermsAcceptanceRequired AuthError; the other
	// refusals are UserServiceInterface.FindOrCreateUserWithConsent's.
	OAuthCallback(w http.ResponseWriter, r *http.Request, provider string) (*authm.User, string, error)
	// StartOAuthSignup stores identity and returnTo as a pending sign-up for
	// OAuthPendingSignupTTL and returns the signed token that names it, the
	// only value that can read or consume it.
	StartOAuthSignup(identity OAuthIdentity, returnTo string) (token string, err error)
	// PeekOAuthSignup returns the pending sign-up token names without
	// consuming it. A token that fails its signature, names no row, or names
	// an expired one is refused with a typed AuthError carrying
	// CodeOAuthSignupExpired; any other error means it could not be read.
	PeekOAuthSignup(token string) (*OAuthPendingSignup, error)
	// ConsumeOAuthSignup removes the pending sign-up token names and returns
	// it; every later call for the same token is refused. Refusals are
	// PeekOAuthSignup's.
	ConsumeOAuthSignup(token string) (*OAuthPendingSignup, error)
	// StartOAuthLink stores identity as a pending link to the account userID
	// names, with returnTo, for OAuthPendingLinkTTL, and returns the signed
	// token that names it. A pending sign-up's token never reads a pending
	// link, nor the reverse.
	StartOAuthLink(identity OAuthIdentity, userID uint, returnTo string) (token string, err error)
	// PeekOAuthLink returns the pending link token names without consuming
	// it, with ReplacesIdentity read from the account as it is now. A token
	// that fails its signature, names no pending link, or names an expired
	// one is refused with a typed AuthError carrying
	// CodeOAuthLinkPendingExpired; any other error means it could not be read.
	PeekOAuthLink(token string) (*OAuthPendingLink, error)
	// HoldOAuthLinkForEmail is PeekOAuthLink for the mailbox proof's send: it
	// also keeps the pending link alive for as long as the emailed link it is
	// about to be named by can be delivered and followed. Refusals are
	// PeekOAuthLink's.
	HoldOAuthLinkForEmail(token string) (*OAuthPendingLink, error)
	// LinkOAuthWithPassword finishes the pending link token names for user,
	// whose password the caller has just verified. When it names user, and
	// user's address is still the identity's, the identity is attached to
	// user in the transaction that consumes the pending link and linked is
	// true. A pending link for another account is consumed and discarded and
	// linked is false. Refusals: PeekOAuthLink's,
	// shared.ClosedAccountRefusal when the account may not sign in,
	// CodeOAuthIdentityInUse when the identity is attached to another
	// account, and CodeOAuthProviderAlreadyLinked when user holds another
	// identity from the provider, whether or not its address is verified. A
	// refusal leaves the pending link in place, so an emailed link already
	// sent for it can still be followed (CompleteOAuthLinkByEmail decides it
	// on its own terms).
	LinkOAuthWithPassword(token string, user *authm.User) (linked bool, err error)
	// CompleteOAuthLinkByEmail finishes the pending link an emailed sign-in
	// link names. In one transaction it consumes the pending link, removes
	// the account's identity from the same provider when the account's
	// address was never verified, attaches the identity, clears the
	// account's password, marks its address verified, revokes every session
	// and the calendar-feed token, and removes every identity from another
	// provider; passkeys stay. Then it issues a new session, which the
	// revocation does not reach. Refusals: CodeOAuthLinkPendingExpired when
	// the pending link is used, expired, or not the claims' account,
	// shared.ClosedAccountRefusal when the account may not sign in,
	// CodeOAuthIdentityInUse when the identity is attached to another
	// account, and CodeOAuthProviderAlreadyLinked when the account's address
	// is verified and it holds another identity from the provider.
	CompleteOAuthLinkByEmail(claims *OAuthLinkTokenClaims) (*OAuthLinkCompletion, error)
	// PasswordResetAccount reads the account an emailed password reset link
	// names and reports whether the link may still set its password. It
	// writes nothing, so opening the link spends nothing. Refusals:
	// ErrPasswordResetLinkSpent (wrapped) when the account is gone, its
	// address is no longer the claims', or its password changed since the
	// link was minted; shared.ClosedAccountRefusal when the account may not
	// sign in.
	PasswordResetAccount(claims *PasswordResetTokenClaims) (*authm.User, error)
	// CompletePasswordReset sets newPassword on the account the claims name,
	// replacing whatever password it holds, in one transaction that holds the
	// account row, refuses as PasswordResetAccount does, writes the hash only
	// over the hash the link was minted against, revokes every session the
	// account holds, deletes its calendar-feed token and issues a new session
	// for this browser, reporting whether the deletion reset a link a
	// calendar app had read. Passkeys, provider identities and API tokens
	// stay.
	// newPassword must already have passed the password validator; a password
	// bcrypt cannot hash is refused with CodeValidationFailed.
	CompletePasswordReset(claims *PasswordResetTokenClaims, newPassword string) (*PasswordResetCompletion, error)
	// CompleteOAuthSignup resolves or creates the account for a consumed
	// pending sign-up through
	// UserServiceInterface.FindOrCreateUserFromOAuthIdentity, and issues a
	// session for it. Refusals are that method's. Any error returns no
	// completion. An error after the account's insert (reloading it, or
	// issuing its session) leaves the account in place, unannounced: the next
	// sign-in finds it as an existing account.
	CompleteOAuthSignup(signup *OAuthPendingSignup, consent *OAuthSignupConsent, displayName *string) (*OAuthSignupCompletion, error)
	// CompleteOAuthLink attaches the handshake's identity to an already
	// authenticated userID and issues no session. sessionsValidAfter is the
	// revocation stamp of the session that authenticated it. Refuses with a
	// typed AuthError carrying CodeAccountInactive when the account may not
	// sign in (authm.User.CanSignIn), and with the typed AuthErrors
	// UserServiceInterface.LinkOAuthAccountToUser documents.
	CompleteOAuthLink(w http.ResponseWriter, r *http.Request, provider string, userID uint, sessionsValidAfter *time.Time) (*authm.User, error)
	GetUserProfile(userID uint) (*authm.User, error)
	// GetSignInFactors reports the sign-in factors user holds besides its
	// linked providers. Passkeys are counted with a query, never loaded.
	GetSignInFactors(user *authm.User) (SignInFactors, error)
	// RefreshUserToken renews a session, carrying authAt through unchanged.
	RefreshUserToken(user *authm.User, authAt time.Time) (string, error)
	// SignOutOtherSessions revokes every session user's account holds,
	// deletes its calendar-feed token, and returns a renewal of the caller's
	// session for the account as the revocation left it, carrying authAt
	// through unchanged, with whether the deletion reset a link a calendar app
	// had read; the revocation commits only together with that
	// renewal. user is the principal the caller's session validation loaded.
	// Refuses, revoking nothing, with shared.CheckSessionAccount's refusals
	// when the account may no longer sign in or that session has been revoked
	// since its validation. API tokens are not touched.
	SignOutOtherSessions(user *authm.User, authAt time.Time) (*OtherSessionsSignOut, error)
	Logout(w http.ResponseWriter, r *http.Request) error
	SetOAuthCompleter(completer OAuthCompleter)
}

// ──────────────────────────────────────────────
// JWT Service Interface
// ──────────────────────────────────────────────

// SessionFacts are what a validated session token establishes beyond the
// principal. AuthAt is when an authentication factor last completed. IssuedAt
// is when this token was minted: a renewal mints a new token, so it is the age
// of the session for renewal. Each is zero when its claim (auth_at, iat) is
// absent, not positive, or later than the allowed clock skew; JWTService is
// the only producer.
type SessionFacts struct {
	AuthAt   time.Time
	IssuedAt time.Time
}

// JWTServiceInterface defines the contract for JWT token operations.
type JWTServiceInterface interface {
	// CreateToken mints a session for a caller that has just completed an
	// authentication factor, stamping auth_at with the current time.
	CreateToken(user *authm.User) (string, error)
	// RenewSessionToken mints a session for a caller presenting an existing
	// session rather than a factor, carrying authAt through unchanged.
	RenewSessionToken(user *authm.User, authAt time.Time) (string, error)
	// ValidateSession is the reader that also yields the session's
	// authentication time; ValidateToken discards it.
	ValidateSession(tokenString string) (*authm.User, time.Time, error)
	// ValidateSessionLenient is the refresh-path reader: it also accepts a
	// session whose expiry is at most gracePeriod in the past.
	ValidateSessionLenient(tokenString string, gracePeriod time.Duration) (*authm.User, SessionFacts, error)
	ValidateToken(tokenString string) (*authm.User, error)
	CreateVerificationToken(userID uint, email string) (string, error)
	ValidateVerificationToken(tokenString string) (*VerificationTokenClaims, error)
	// CreateMagicLinkToken mints the emailed sign-in link for userID's
	// mailbox, email, naming destinationRef (MagicLinkTokenClaims, 0 for
	// none) as where its destination is kept.
	CreateMagicLinkToken(userID uint, email string, destinationRef uint) (string, error)
	ValidateMagicLinkToken(tokenString string) (*MagicLinkTokenClaims, error)
	// ValidateOAuthLinkToken accepts only the emailed sign-in link that
	// proves the mailbox for a pending provider link; ValidateMagicLinkToken
	// refuses that link and this refuses a plain one.
	ValidateOAuthLinkToken(tokenString string) (*OAuthLinkTokenClaims, error)
	CreateAccountRecoveryToken(userID uint, email string) (string, error)
	ValidateAccountRecoveryToken(tokenString string) (*AccountRecoveryTokenClaims, error)
	// CreatePasswordResetToken mints the emailed password reset link for
	// user's current address and password state.
	CreatePasswordResetToken(user *authm.User) (string, error)
	// ValidatePasswordResetToken checks a reset link's signature, subject and
	// expiry. It reads no account: whether the link is still unspent is
	// decided against the account (AuthServiceInterface.PasswordResetAccount).
	ValidatePasswordResetToken(tokenString string) (*PasswordResetTokenClaims, error)
}

// ──────────────────────────────────────────────
// Apple Auth Service Interface
// ──────────────────────────────────────────────

// AppleAuthServiceInterface defines the contract for Apple authentication operations.
type AppleAuthServiceInterface interface {
	// Returns ctx's error when ctx ends while the lookup waits on a key-set
	// fetch. A token whose key id Apple's set lacks fails with an error that
	// wraps *AppleKeyNotFoundError. No error text carries the token or text
	// taken from its header or claims.
	ValidateIdentityToken(ctx context.Context, identityToken string) (*AppleIdentityTokenClaims, error)
	// Refuses with a typed AuthError carrying CodeOAuthLinkRefused when the
	// claims' address already belongs to an account this identity may not join
	// on the address alone, with CodeAccountRecoverable instead when
	// shared.AddressMatchIsRecoverable holds, and with
	// shared.ClosedAccountRefusal when the identity resolves to an account that
	// may not sign in. Creates with email_verified from the claim, so an
	// address Apple will not vouch for produces an unverified account. claims
	// must already be verified by the caller.
	//
	// consent is read only when the call would create an account: a known
	// Apple identity signs in whatever consent carries, nil included. A
	// creation whose consent fails shared.ValidateOAuthSignupConsent is refused
	// with that typed AuthError (CodeTermsAcceptanceRequired or
	// CodeAgeConfirmationRequired) and writes nothing. An email claim Postgres
	// rejects as text is refused with CodeValidationFailed before any query.
	//
	// created is true only when this call inserted the account.
	FindOrCreateAppleUser(claims *AppleIdentityTokenClaims, firstName, lastName string, consent *OAuthSignupConsent) (user *authm.User, created bool, err error)
	GenerateToken(user *authm.User) (string, error)
}

// ──────────────────────────────────────────────
// WebAuthn Service Interface
// ──────────────────────────────────────────────

// WebAuthnRegistrationOperation is the operation a passkey registration's
// challenge is stored under. Only ConsumeRegistrationChallenge consumes it.
const WebAuthnRegistrationOperation = "registration"

// WebAuthnAuthenticationOperation is the operation a passkey sign-in's
// challenge is stored under. StoreLoginChallenge stores one for no account:
// the credential the assertion carries decides the account.
const WebAuthnAuthenticationOperation = "authentication"

// WebAuthnSignupOperation is the operation a passkey sign-up's challenge is
// stored under. Its challenges carry the email and the date of birth of a
// person who has no account yet.
const WebAuthnSignupOperation = "signup"

// WebAuthnServiceInterface defines the contract for WebAuthn/passkey operations.
type WebAuthnServiceInterface interface {
	BeginRegistration(user *authm.User) (*protocol.CredentialCreation, *webauthn.SessionData, error)
	// FinishRegistration stores a credential for user, the account the
	// request's session validation loaded. It answers a registration response
	// that fails verification with an *errors.AuthError coded
	// VALIDATION_FAILED, an account that may not sign in when the credential
	// is written with one coded ACCOUNT_INACTIVE, and a session revoked since
	// that validation with one coded TOKEN_INVALID wrapping
	// shared.ErrSessionRevoked; each message is the client's copy. Any other
	// error means the credential could not be stored.
	FinishRegistration(user *authm.User, session *webauthn.SessionData, response *protocol.ParsedCredentialCreationData, displayName string) (*authm.WebAuthnCredential, error)
	BeginDiscoverableLogin() (*protocol.CredentialAssertion, *webauthn.SessionData, error)
	// FinishDiscoverableLogin answers a refused sign-in with an
	// *errors.AuthError coded INVALID_CREDENTIALS, or with
	// shared.ClosedAccountRefusal (ACCOUNT_RECOVERABLE or ACCOUNT_INACTIVE)
	// when the assertion proves a credential of an account that may not sign
	// in; each message is the client's copy. Any other error means no decision
	// was reached. On success it returns the account the sign-in was decided on.
	FinishDiscoverableLogin(session *webauthn.SessionData, response *protocol.ParsedCredentialAssertionData) (*authm.User, *authm.WebAuthnCredential, error)
	GetUserCredentials(userID uint) ([]authm.WebAuthnCredential, error)
	DeleteCredential(userID uint, credentialID uint) error
	UpdateCredentialName(userID uint, credentialID uint, displayName string) error
	StoreChallenge(userID uint, session *webauthn.SessionData, operation string) (string, error)
	// ConsumeChallenge answers a challenge that does not exist or has expired
	// with an *errors.AuthError coded VALIDATION_FAILED, whose message is the
	// client's copy. Any other error means the challenge could not be read, or
	// the operation was WebAuthnRegistrationOperation, whose challenges only
	// ConsumeRegistrationChallenge consumes.
	ConsumeChallenge(challengeID string, operation string) (*webauthn.SessionData, error)
	// StoreLoginChallenge stores a sign-in ceremony's challenge under
	// WebAuthnAuthenticationOperation, issued to no account.
	StoreLoginChallenge(session *webauthn.SessionData) (string, error)
	// ConsumeLoginChallenge spends any challenge stored under
	// WebAuthnAuthenticationOperation, whatever user id it was stored for. Its
	// errors are ConsumeChallenge's.
	ConsumeLoginChallenge(challengeID string) (*webauthn.SessionData, error)
	// ConsumeRegistrationChallenge spends a registration challenge only for the
	// user it was issued to. It answers a refusal with an *errors.AuthError
	// coded UNAUTHORIZED (an unexpired challenge issued to another user) or
	// VALIDATION_FAILED (absent or expired), whose message is the client's
	// copy. Any other error means the challenge could not be read.
	ConsumeRegistrationChallenge(challengeID string, userID uint) (*webauthn.SessionData, error)
	BeginRegistrationForEmail(email string) (*protocol.CredentialCreation, *webauthn.SessionData, error)
	StoreSignupChallenge(signup SignupChallenge, session *webauthn.SessionData, operation string) (string, error)
	// ConsumeSignupChallenge's errors are ConsumeChallenge's.
	ConsumeSignupChallenge(challengeID string, operation string) (*webauthn.SessionData, SignupChallenge, error)
	// FinishSignupRegistrationWithLegal answers a refusal with an
	// *errors.AuthError coded TERMS_ACCEPTANCE_REQUIRED (an acceptance that
	// names no terms version), VALIDATION_FAILED (a registration response that
	// fails verification, or whose credential id an account already holds) or
	// USER_EXISTS (an address an account already holds), whose message is the
	// client's copy. Any other error means the account was not created. A
	// returned account is always one this call inserted; it never returns an
	// account that already existed.
	FinishSignupRegistrationWithLegal(email string, session *webauthn.SessionData, response *protocol.ParsedCredentialCreationData, displayName string, acceptance LegalAcceptance) (*authm.User, error)
}

// ──────────────────────────────────────────────
// Password Validator Interface
// ──────────────────────────────────────────────

// PasswordValidatorInterface defines the contract for password validation operations.
type PasswordValidatorInterface interface {
	ValidatePassword(password string) (*PasswordValidationResult, error)
	IsBreached(password string) (bool, error)
	IsCommonPassword(password string) bool
}

// ──────────────────────────────────────────────
// Auth Email Outbox Interface
// ──────────────────────────────────────────────

// AuthEmailOutboxInterface queues an email of an authm.AuthEmailKind for an
// account. A background poller sends it, so a request handler that queues one
// never waits on the email provider.
type AuthEmailOutboxInterface interface {
	// Enqueue queues one email of kind for userID. A call while one is still
	// queued for the same account and kind is a no-op that returns nil. It
	// returns an error when the row could not be written, the outbox is
	// switched off, or kind is the magic link or calendar steps kind, which
	// have their own methods; in each case no email is sent for this call.
	Enqueue(ctx context.Context, kind authm.AuthEmailKind, userID uint) error
	// EnqueueOAuthLink queues the sign-in link that proves userID's mailbox
	// for the pending link ref names (OAuthPendingLink.Ref), on Enqueue's
	// terms: one queued per account, and an error means no email for this
	// call.
	EnqueueOAuthLink(ctx context.Context, userID uint, ref string) error
	// EnqueueMagicLink queues the sign-in link for userID on Enqueue's terms,
	// with returnTo ("" for none) as the destination following it returns.
	// It is the only way to queue that kind; Enqueue refuses it. The caller
	// has already checked returnTo with sanitizeOAuthReturnTo. While one is
	// queued for the account, a call is a no-op that keeps the queued row's
	// destination.
	EnqueueMagicLink(ctx context.Context, userID uint, returnTo string) error
	// MagicLinkDestination is the destination of the magic link row ref
	// names (MagicLinkTokenClaims.DestinationRef) when that row is userID's,
	// and "" when it is not, holds none, or no longer exists.
	MagicLinkDestination(ctx context.Context, ref, userID uint) (string, error)
	// EnqueueCalendarSteps queues the calendar steps email for user, the
	// signed-in account that asked for it, to its own address, on Enqueue's
	// terms. It is the only way to queue that kind; Enqueue refuses it. Its
	// refusals are listed on the outbox's implementation.
	EnqueueCalendarSteps(ctx context.Context, user *authm.User) error
}
