package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"

	"psychic-homily-backend/internal/api/middleware"
	"psychic-homily-backend/internal/config"
	autherrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/legal"
	"psychic-homily-backend/internal/logger"
	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services/contracts"
	servicesshared "psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/services/signupsteps"
)

// refuseStaleConsentVersions returns the refusal for an account creation
// whose terms or privacy version legal.AcceptedVersions does not accept now, or
// nil when it does. An empty, stale or unknown version is an acceptance of some
// document other than one an account may be created with, so it answers
// TERMS_ACCEPTANCE_REQUIRED.
func refuseStaleConsentVersions(termsVersion, privacyVersion string) *autherrors.AuthError {
	if legal.AcceptedVersions(termsVersion, privacyVersion, time.Now()) {
		return nil
	}
	return autherrors.ErrTermsAcceptanceRequired("terms or privacy version is not accepted")
}

// maxProfileFieldRunes bounds the user-supplied profile text columns in RUNES,
// not bytes: display_name, first_name, last_name and location are each
// VARCHAR(100). The three names additionally take the control-character
// refusal in validateProfileName; location takes only this bound.
const maxProfileFieldRunes = 100

// maxBioRunes bounds the bio in RUNES. Unlike the fields above, bio is a TEXT
// column with no width of its own, so this tracks the /profile form rather
// than the schema.
const maxBioRunes = 500

// maxEmailBytes is RFC 5321's maximum path length for an address. It is a byte
// count, which is the stricter reading of the users table's VARCHAR(255), so no
// accepted address can overflow that column, multi-byte local parts included.
const maxEmailBytes = 254

// validateEmailAddress is the shared guard for the handlers that store an
// address taken from a REQUEST BODY: password registration and passkey signup.
// The two OAuth account-creation paths write users.email from a
// provider-asserted value instead (services/auth/apple.go from the verified
// identity token, services/user/user.go from the goth callback), and are
// trusted by design rather than overlooked.
//
// The rule is byte-identity: the input parses, and the parsed address equals
// the input exactly. That refuses a display-name form ("Name <a@b.com>"), an
// RFC comment, a second address, and surrounding ASCII whitespace. A trailing
// CRLF or NUL is refused a step earlier, by the parser itself. It is stricter
// than addr-spec validity: a legal address the parser normalizes, such as the
// quoted local part in "a b"@example.com, is refused too, because the form that
// would be stored is not the form that was sent.
//
// Byte-identity is also why this rewrites nothing and returns no value. The
// stored bytes are the ones the owner typed, so a guard that quietly
// normalized its input would store one string and authenticate against
// another. Refusing the padded form reports the problem at signup instead of
// creating an account that cannot afterwards be logged into.
//
// Case is the one dimension identity ignores. Lookups compare
// authm.EmailIdentityWhere, and users_lower_email_uniq enforces the same fold,
// so "Bob@x.com" and "bob@x.com" are one account. That fold lives in the
// comparison, never in what this guard stores.
//
// Returns the user-facing message and ok=false on refusal.
func validateEmailAddress(raw string) (message string, ok bool) {
	if len(raw) > maxEmailBytes {
		return fmt.Sprintf("Email must be %d characters or fewer", maxEmailBytes), false
	}
	addr, err := mail.ParseAddress(raw)
	if err != nil || addr.Address != raw {
		// Name the cause when padding is the ONLY problem. The address reads
		// as correct on screen, so the generic message looks like a false
		// rejection. This refines the MESSAGE only: the value is still
		// refused, never trimmed and accepted.
		if trimmed := strings.TrimSpace(raw); trimmed != raw {
			if t, terr := mail.ParseAddress(trimmed); terr == nil && t.Address == trimmed {
				return "Email must not have leading or trailing spaces", false
			}
		}
		return "Email must be a valid email address", false
	}
	if hasNonASCIIInvisible(raw) {
		return "Email must be a valid email address", false
	}
	return "", true
}

// hasNonASCIIInvisible reports whether s carries a non-ASCII character in
// exactly three categories: control (Cc/Cf's controls, including U+0085 NEL),
// space (Zs and friends, including U+00A0), or format (Cf, including U+200B and
// the BOM).
//
// ParseAddress preserves all of these, so an address carrying one is
// byte-distinct from, yet renders the same as, one without. Left accepted they
// defeat both the users.email unique index and the "account already exists"
// check, letting a caller mint rows that read as another user's address on any
// surface that prints the address raw.
//
// It does NOT close that class in general, and must not be described as if it
// does. Characters that render blank while being neither control, space, nor
// format still pass: U+3164 HANGUL FILLER, U+115F, U+1160, U+FFA0 and U+2800
// BRAILLE PATTERN BLANK are all Graphic and So/Lo. They pass in the LOCAL PART
// as readily as in the domain, so closing the class generically means
// constraining which scripts an address may use on both sides of the "@", not
// just tightening the domain. That is a broader rule than this ticket decided
// on, so the residue is tracked rather than closed here.
//
// Applied to addresses only, never to names. validateProfileName deliberately
// allows category Cf, because the joiners several scripts need in legitimate
// names live there; an email address needs none of them.
func hasNonASCIIInvisible(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return r > unicode.MaxASCII &&
			(unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r))
	})
}

// validateProfileName is the shared guard for the three identity-name fields.
// It rejects control characters, because the value is rendered into notification
// bodies and public attribution surfaces, and bounds the length at
// maxProfileFieldRunes. label names the field in the refusal message
// ("Display name", "First name", "Last name").
//
// The predicate is unicode.IsControl, so category Cc only. A bidi override or a
// zero-width space still passes: the format category that would catch them also
// holds the joiners several scripts need in legitimate names. resolvePublicNameTiers
// and headerSafeSubject document that same open edge.
//
// An all-whitespace value trims to "" and is ACCEPTED: that is how a caller
// clears the field. Returns the trimmed value, and the user-facing message with
// ok=false on refusal.
func validateProfileName(label, raw string) (trimmed, message string, ok bool) {
	name := strings.TrimSpace(raw)
	if strings.ContainsFunc(name, unicode.IsControl) {
		return "", fmt.Sprintf("%s contains unsupported characters", label), false
	}
	if utf8.RuneCountInString(name) > maxProfileFieldRunes {
		return "", fmt.Sprintf("%s must be %d characters or fewer", label, maxProfileFieldRunes), false
	}
	return name, "", true
}

// AuthHandler handles authentication requests
type AuthHandler struct {
	authService       contracts.AuthServiceInterface
	jwtService        contracts.JWTServiceInterface
	userService       contracts.UserServiceInterface
	emailService      contracts.EmailServiceInterface
	emailOutbox       contracts.AuthEmailOutboxInterface
	discordService    contracts.DiscordServiceInterface
	passwordValidator contracts.PasswordValidatorInterface
	config            *config.Config
	// visits is nil unless WithVisitRecorder set it; then no visit is recorded.
	visits visitRecorder
	signupStepCounts
}

// visitRecorder takes note that an account visited today. RecordVisit is called
// while a profile response is being built, so it must return at once and must
// not report a failure.
type visitRecorder interface {
	RecordVisit(userID uint)
}

// WithVisitRecorder makes the profile read record visits on visits, and returns
// h.
func (h *AuthHandler) WithVisitRecorder(visits visitRecorder) *AuthHandler {
	h.visits = visits
	return h
}

// NewAuthHandler creates a new authentication handler
func NewAuthHandler(
	authService contracts.AuthServiceInterface,
	jwtService contracts.JWTServiceInterface,
	userService contracts.UserServiceInterface,
	emailService contracts.EmailServiceInterface,
	emailOutbox contracts.AuthEmailOutboxInterface,
	discordService contracts.DiscordServiceInterface,
	passwordValidator contracts.PasswordValidatorInterface,
	cfg *config.Config,
) *AuthHandler {
	return &AuthHandler{
		authService:       authService,
		jwtService:        jwtService,
		userService:       userService,
		emailService:      emailService,
		emailOutbox:       emailOutbox,
		discordService:    discordService,
		passwordValidator: passwordValidator,
		config:            cfg,
	}
}

// LoginRequest represents login request
type LoginRequest struct {
	PendingLink     string `cookie:"oauth_pending_link" doc:"Pending provider link this sign-in proves the account for, on a deployment without Secure cookies"`
	PendingLinkHost string `cookie:"__Host-oauth_pending_link" doc:"Pending provider link this sign-in proves the account for, on a deployment with Secure cookies"`
	Body            struct {
		Email              string `json:"email" example:"test@example.com" doc:"User email"`
		Password           string `json:"password" example:"password" doc:"User password"`
		ConnectPendingLink bool   `json:"connect_pending_link,omitempty" required:"false" doc:"The sign-in is the password proof for this browser's pending provider link. When the pending link is gone (expired, used, or not this browser's), a correct password is refused with OAUTH_LINK_PENDING_EXPIRED rather than signing in without connecting the provider."`
	}
}

// LoginResponse represents login response
type LoginResponse struct {
	SetCookie setCookieLines `header:"Set-Cookie" doc:"Authentication cookie, and the cleared pending-link cookie when the request carried one"`
	Body      struct {
		Success   bool        `json:"success" example:"true" doc:"Success status"`
		Message   string      `json:"message" example:"Login successful" doc:"Response message"`
		Token     string      `json:"token,omitempty" example:"eyJhbGciOiJIUzI1NiIs..." doc:"JWT token for non-cookie clients (e.g. mobile apps)"`
		ErrorCode string      `json:"error_code,omitempty" example:"INVALID_CREDENTIALS" doc:"Error code for programmatic handling"`
		RequestID string      `json:"request_id,omitempty" example:"550e8400-e29b-41d4-a716-446655440000" doc:"Request ID for debugging"`
		User      *authm.User `json:"user,omitempty" doc:"User information"`
	}
}

// LoginHandler handles login request with HTTP-only cookies
func (h *AuthHandler) LoginHandler(ctx context.Context, input *LoginRequest) (*LoginResponse, error) {
	resp := &LoginResponse{}
	requestID := logger.GetRequestID(ctx)
	resp.Body.RequestID = requestID

	logger.AuthDebug(ctx, "login_attempt",
		"email_hash", logger.HashEmail(input.Body.Email),
	)

	// Validate email and password
	if input.Body.Email == "" || input.Body.Password == "" {
		authErr := autherrors.ErrValidationFailed("Email and password are required")
		logger.AuthWarn(ctx, "login_validation_failed",
			"error", authErr.Message,
		)
		resp.Body.Success = false
		resp.Body.Message = authErr.Message
		resp.Body.ErrorCode = autherrors.CodeValidationFailed
		return resp, nil
	}

	user, err := h.userService.AuthenticateUserWithPassword(input.Body.Email, input.Body.Password)
	if err != nil {
		var authErr *autherrors.AuthError
		if errors.As(err, &authErr) {
			switch authErr.Code {
			case autherrors.CodeAccountLocked:
				logger.AuthWarn(ctx, "login_account_locked",
					"email_hash", logger.HashEmail(input.Body.Email),
					"minutes_remaining", authErr.Minutes,
				)
				resp.Body.Success = false
				resp.Body.Message = authErr.UserMessage()
				resp.Body.ErrorCode = autherrors.CodeAccountLocked
				return resp, nil
			case autherrors.CodeInvalidCredentials:
				logger.AuthWarn(ctx, "login_failed",
					"email_hash", logger.HashEmail(input.Body.Email),
					"error", err.Error(),
				)
				resp.Body.Success = false
				resp.Body.Message = authErr.UserMessage()
				resp.Body.ErrorCode = autherrors.ToExternalCode(autherrors.CodeInvalidCredentials)
				return resp, nil
			case autherrors.CodeAccountInactive, autherrors.CodeAccountRecoverable:
				// An account that may not sign in (authm.User.CanSignIn:
				// deactivated or soft-deleted). The account exists in a
				// known state and the service is healthy, so this is NOT a
				// fail-closed 5xx. It answers HTTP 200 with the distinct code:
				// ACCOUNT_RECOVERABLE for a deleted account that account
				// recovery can restore, so the frontend can offer recovery, and
				// ACCOUNT_INACTIVE, with contact-support copy, otherwise. The
				// password check already ran (no extra enumeration signal).
				logger.AuthWarn(ctx, "login_account_inactive",
					"email_hash", logger.HashEmail(input.Body.Email),
					"code", authErr.Code,
				)
				resp.Body.Success = false
				resp.Body.Message = authErr.UserMessage()
				resp.Body.ErrorCode = authErr.Code
				return resp, nil
			case autherrors.CodeServiceUnavailable:
				// Fail-closed surface from AuthenticateUserWithPassword: the
				// lockout-counter write failed, so we cannot let the request
				// fall through to ErrInvalidCredentials — that would hand an
				// attacker a free guess. Propagate the AuthError so Huma emits
				// a 5xx and the client retries; the message stays generic so
				// we do not leak which step failed.
				logger.AuthError(ctx, "login_service_unavailable", err,
					"email_hash", logger.HashEmail(input.Body.Email),
				)
				resp.Body.Success = false
				resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
				resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
				return resp, authErr // Return actual error for 5xx HTTP status
			default:
				// Fail-closed: any AuthError code without an explicit handler
				// case is treated as "we don't know what went wrong" and
				// propagates as 5xx. Adding a new AuthError code that SHOULD
				// be 401-shaped requires an explicit case here — that is the
				// intent: code review forces a UX decision per code instead
				// of accepting a silent INVALID_CREDENTIALS downgrade.
				logger.AuthError(ctx, "login_unhandled_authcode", err,
					"email_hash", logger.HashEmail(input.Body.Email),
					"auth_code", string(authErr.Code),
				)
				resp.Body.Success = false
				resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
				resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
				// Wrapped so the response is a 5xx: an AuthError answers with
				// its code's status, and a code this switch does not handle
				// may map to a 4xx.
				return resp, autherrors.ErrServiceUnavailable("login_unhandled_authcode", authErr)
			}
		}

		// Outer fallback: err is NOT an AuthError. Genuine "unexpected error"
		// territory — config failures, raw DB errors, account-state checks
		// that have not yet been promoted to typed AuthErrors. Fail-closed
		// with a generic message so we do not hand attackers signal about
		// which internal step failed, and surface a 5xx so the client retries.
		logger.AuthError(ctx, "login_unexpected_error", err,
			"email_hash", logger.HashEmail(input.Body.Email),
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, autherrors.ErrServiceUnavailable("login", err)
	}

	// The password just proved the account, which is one of the two proofs a
	// pending provider link waits on. This browser's cookie is cleared
	// whatever the pending link turns out to be, so the collision state does
	// not come back for it. A refusal leaves the pending link itself in place
	// (LinkOAuthWithPassword), so an emailed link already sent for it can
	// still be followed.
	//
	// A sign-in that asked to connect (ConnectPendingLink) and could not is
	// refused, so the person who pressed "Sign in and connect" is never
	// signed in believing the provider is connected; a refusal to attach
	// refuses it with that refusal's own words. An ordinary sign-in that
	// happens to carry a pending link stands on its own when the link is
	// gone, names another account, or is refused to attach.
	secure := h.config != nil && h.config.Session.Secure
	pendingLink := pendingLinkToken(input.PendingLink, input.PendingLinkHost, secure)
	if pendingLink != "" || input.Body.ConnectPendingLink {
		linked := false
		var linkErr error
		if pendingLink != "" {
			resp.SetCookie.add(clearedPendingLinkCookie(secure))
			linked, linkErr = h.authService.LinkOAuthWithPassword(pendingLink, user)
		}
		refusal, refused := refusalWithOwnCopy(linkErr)
		switch {
		case linked:
			// The response's user carries the account's identities.
			if reloaded, rerr := h.userService.GetUserByID(user.ID); rerr == nil {
				user = reloaded
			}
			logger.AuthInfo(ctx, "login_completed_pending_link", "user_id", user.ID)
		case linkErr == nil || isLinkPendingExpired(linkErr):
			if input.Body.ConnectPendingLink {
				logger.AuthWarn(ctx, "login_pending_link_refused", "user_id", user.ID, "error_code", autherrors.CodeOAuthLinkPendingExpired)
				resp.Body.Success = false
				resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeOAuthLinkPendingExpired)
				resp.Body.ErrorCode = autherrors.CodeOAuthLinkPendingExpired
				return resp, nil
			}
		case refused && !input.Body.ConnectPendingLink && isPendingLinkAttachRefusal(refusal.Code):
			logger.AuthInfo(ctx, "login_pending_link_left_in_place", "user_id", user.ID, "error_code", refusal.Code)
		case refused:
			logger.AuthWarn(ctx, "login_pending_link_refused", "user_id", user.ID, "error_code", refusal.Code)
			resp.Body.Success = false
			resp.Body.Message = refusal.UserMessage()
			resp.Body.ErrorCode = refusal.Code
			return resp, nil
		default:
			logger.AuthError(ctx, "login_pending_link_failed", linkErr, "user_id", user.ID)
			resp.Body.Success = false
			resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
			resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
			return resp, autherrors.ErrServiceUnavailable("login_pending_link", linkErr)
		}
	}

	// Generate JWT token
	token, err := h.jwtService.CreateToken(user)
	if err != nil {
		authErr := autherrors.ErrServiceUnavailable("jwt", err)
		logger.AuthError(ctx, "token_generation_failed", err,
			"user_id", user.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = "Failed to generate authentication token"
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr // Return actual error for 5xx HTTP status
	}

	resp.SetCookie.add(h.config.NewSessionCookie(token))

	logger.AuthInfo(ctx, "login_success",
		"user_id", user.ID,
		"email_hash", logger.HashEmail(input.Body.Email),
	)

	resp.Body.Success = true
	resp.Body.Message = "Login successful"
	resp.Body.Token = token
	resp.Body.User = user

	return resp, nil
}

// OAuthLoginRequest represents OAuth login request
type OAuthLoginRequest struct {
	Provider string `json:"provider" example:"google" doc:"OAuth provider (google, github, instagram)"`
}

// OAuthLoginResponse represents OAuth login response
type OAuthLoginResponse struct {
	Body struct {
		Success bool   `json:"success" example:"true" doc:"Success status"`
		Message string `json:"message" example:"Redirecting to OAuth provider" doc:"Response message"`
	}
}

// OAuthLoginHandler handles OAuth login initiation
func (h *AuthHandler) OAuthLoginHandler(ctx context.Context, input *OAuthLoginRequest) (*OAuthLoginResponse, error) {
	resp := &OAuthLoginResponse{}

	// Validate provider
	if !isGothOAuthProvider(input.Provider) {
		resp.Body.Success = false
		resp.Body.Message = "Invalid provider. Supported providers: " + strings.Join(gothOAuthProviders, ", ")
		return resp, nil
	}

	// Check if provider is configured
	switch input.Provider {
	case "google":
		if h.authService == nil {
			resp.Body.Success = false
			resp.Body.Message = "Google OAuth not configured"
			return resp, nil
		}
	case "github":
		if h.authService == nil {
			resp.Body.Success = false
			resp.Body.Message = "GitHub OAuth not configured"
			return resp, nil
		}
	}

	resp.Body.Success = true
	resp.Body.Message = "OAuth login initiated for provider: " + input.Provider
	return resp, nil
}

// LogoutResponse represents logout response
type LogoutResponse struct {
	SetCookie http.Cookie `header:"Set-Cookie" doc:"Authentication cookie"`
	Body      struct {
		Success bool   `json:"success" example:"true" doc:"Success status"`
		Message string `json:"message" example:"Logout successful" doc:"Response message"`
	}
}

// LogoutHandler handles user logout
func (h *AuthHandler) LogoutHandler(ctx context.Context, input *struct{}) (*LogoutResponse, error) {
	resp := &LogoutResponse{}

	// Try to get user info for logging (may not exist if token already expired)
	contextUser := middleware.GetUserFromContext(ctx)
	if contextUser != nil {
		logger.AuthInfo(ctx, "logout",
			"user_id", contextUser.ID,
		)
	} else {
		logger.AuthDebug(ctx, "logout_no_user")
	}

	resp.SetCookie = h.config.Session.ClearAuthCookie()

	resp.Body.Success = true
	resp.Body.Message = "Logout successful"
	return resp, nil
}

// sessionRenewalDue reports whether the request's session is older than after
// (JWTConfig.SessionRenewalAfter), so the client should renew it. False for an
// API token and for a session whose age is unknown.
//
// This is the backend end of the sliding session, and the profile is the only
// place it can start: on a cold page load the profile is fetched by the Next
// server, which forwards the cookie and drops the backend's response headers,
// so a Set-Cookie written here would never reach the browser on the most
// common return path. The flag rides in the profile payload the server render
// seeds; the browser's SessionRenewal component
// (frontend/features/auth/components/SessionRenewal.tsx) posts to
// /auth/refresh once when it is set; RefreshTokenHandler answers that cookie
// credential with Set-Cookie carrying the full lifetime, and the clock
// restarts.
func sessionRenewalDue(ctx context.Context, after time.Duration) bool {
	issuedAt := middleware.GetSessionIssuedAtFromContext(ctx)
	return middleware.IsSessionCredentialFromContext(ctx) &&
		!issuedAt.IsZero() && time.Since(issuedAt) > after
}

// UserProfileResponse represents user profile response
type UserProfileResponse struct {
	Body struct {
		Success bool        `json:"success" example:"true" doc:"Success status"`
		User    *authm.User `json:"user,omitempty" doc:"User information"`
		// The session is older than JWTConfig.SessionRenewalAfter; a browser
		// client posts to /auth/refresh once to restart the session's clock
		// (sessionRenewalDue). Absent when not due, for an API token, and on
		// every refusal.
		SessionRenewalDue bool `json:"session_renewal_due,omitempty" doc:"True when the session is old enough that the client should POST /auth/refresh once to renew it. Absent otherwise."`
		// Pointers so an answer that could not read them omits them rather
		// than claiming no password and no passkeys.
		HasPassword  *bool  `json:"has_password,omitempty" doc:"Whether the account has a password set. Omitted when the profile could not read it."`
		PasskeyCount *int   `json:"passkey_count,omitempty" doc:"How many passkeys the account holds. Omitted when the profile could not read it."`
		Message      string `json:"message" example:"Profile retrieved" doc:"Response message"`
		ErrorCode    string `json:"error_code,omitempty" example:"UNAUTHORIZED" doc:"Error code for programmatic handling"`
		RequestID    string `json:"request_id,omitempty" example:"550e8400-e29b-41d4-a716-446655440000" doc:"Request ID for debugging"`
	}
}

// RefreshTokenResponse answers POST /auth/refresh. The renewed session goes
// back the way it came: a cookie credential gets it only in Set-Cookie, so the
// HttpOnly session never becomes readable to script; a Bearer credential (the
// iOS app) gets it only in the body.
//
// The header is the serialized cookie as a string, not an http.Cookie, because
// a Bearer caller must get no header at all: Huma writes a zero http.Cookie
// through String() as an empty "Set-Cookie:" line (ChangePasswordResponse
// tolerates that), writes the struct fields of a slice of http.Cookie as
// headers of their own (see setCookieLines), and omits only an empty string.
type RefreshTokenResponse struct {
	SetCookie string `header:"Set-Cookie" doc:"The renewed session as a Set-Cookie value, when the request presented the session as the auth cookie; absent for a Bearer credential, which gets the token in the body instead"`
	Body      struct {
		Success   bool   `json:"success" example:"true"`
		Token     string `json:"token,omitempty" example:"new.jwt.token" doc:"The renewed session, when the request presented it as a Bearer token; absent for a cookie credential, which gets Set-Cookie instead"`
		Message   string `json:"message" example:"Token refreshed"`
		ErrorCode string `json:"error_code,omitempty" example:"TOKEN_EXPIRED" doc:"Error code for programmatic handling"`
		RequestID string `json:"request_id,omitempty" example:"550e8400-e29b-41d4-a716-446655440000" doc:"Request ID for debugging"`
	}
}

// RefreshTokenHandler renews the presented session. A browser calls it once
// per returning page load, when the profile said the session is due
// (sessionRenewalDue); the iOS app calls it on a 401 inside the lenient
// grace. The renewal goes back the way the credential came (RefreshTokenResponse).
//
// It mints from the user the session's validation loaded (the context user),
// never from a row read after it, so the new token names the revocation stamp
// validation honored and a revocation committed after validation refuses it
// on first use. It mints nothing when its re-read shows the account closed or
// its stamp moved since validation.
func (h *AuthHandler) RefreshTokenHandler(ctx context.Context, input *struct{}) (*RefreshTokenResponse, error) {
	resp := &RefreshTokenResponse{}
	requestID := logger.GetRequestID(ctx)
	resp.Body.RequestID = requestID

	// Fail-closed: an unwired auth service is a server-config defect; surface it
	// as 5xx so monitoring and on-call see the incident with the same uniform
	// shape as the post-service-call failure branches below. The response body
	// stays byte-identical with the prior HTTP-200 SERVICE_UNAVAILABLE path;
	// only the transport-level status flips.
	if h.authService == nil {
		authErr := autherrors.ErrServiceUnavailable("refresh_token_auth_service_unwired", nil)
		logger.AuthError(ctx, "refresh_token_failed", authErr)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr
	}

	// Extract user from JWT context (set by middleware). A nil contextUser here
	// means the middleware contract was violated (route mounted without auth
	// middleware, or middleware bug) — fundamentally different from a service
	// failure, so this stays HTTP 200 + CodeUnauthorized rather than a 5xx.
	contextUser := middleware.GetUserFromContext(ctx)
	if contextUser == nil {
		logger.AuthWarn(ctx, "refresh_token_no_user")
		resp.Body.Success = false
		resp.Body.Message = "User not found in context"
		resp.Body.ErrorCode = autherrors.CodeUnauthorized
		return resp, nil
	}

	logger.AuthDebug(ctx, "refresh_token_attempt",
		"user_id", contextUser.ID,
	)

	// The renewal is answered in the channel the credential arrived in, and a
	// session with no recorded source is a middleware contract violation (a
	// route mounted without the JWT middleware). Fail closed before anything
	// is minted: guessing the channel could hand the HttpOnly cookie session
	// to script in the body.
	source := middleware.SessionCredentialSourceFromContext(ctx)
	if source != middleware.CredentialSourceCookie && source != middleware.CredentialSourceHeader {
		authErr := autherrors.ErrServiceUnavailable("refresh_token_credential_source_unknown", nil)
		logger.AuthError(ctx, "refresh_token_credential_source_unknown", authErr,
			"user_id", contextUser.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr
	}

	// Re-read the account. Two discriminated failures:
	//   - Typed CodeUserNotFound  → HTTP 401 + CodeUnauthorized. The session
	//     principal's row no longer exists. The token itself is still
	//     cryptographically valid, but the account it represents does not, so
	//     the right transport status is 401 (not 5xx): the client clears the
	//     session and routes the user back to login. A 5xx would tell the
	//     client "backend is broken; retry", but retrying with the same token
	//     is futile.
	//   - Any other error      → HTTP 5xx + CodeServiceUnavailable. Real
	//     backend defect (DB outage, etc.); fail-closed so monitoring sees
	//     the incident with the same uniform shape and the client retries.
	current, err := h.authService.GetUserProfile(contextUser.ID)
	if err != nil {
		var authErr *autherrors.AuthError
		if errors.As(err, &authErr) && authErr.Code == autherrors.CodeUserNotFound {
			logger.AuthWarn(ctx, "refresh_token_user_deleted",
				"user_id", contextUser.ID,
				"error", authErr,
			)
			resp.Body.Success = false
			resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeUnauthorized)
			resp.Body.ErrorCode = autherrors.CodeUnauthorized
			return resp, huma.Error401Unauthorized(
				autherrors.ToExternalMessage(autherrors.CodeUnauthorized),
			)
		}

		// Fail-closed for non-typed failures so the HTTP layer cannot hand
		// callers (or monitoring) a misleading HTTP 200 SERVICE_UNAVAILABLE
		// body.
		svcErr := autherrors.ErrServiceUnavailable("refresh_token_profile", err)
		logger.AuthError(ctx, "refresh_token_profile_failed", err,
			"user_id", contextUser.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, svcErr
	}
	// A closed account or a moved stamp gets the code and message session
	// validation gives such a session (401 TOKEN_INVALID), and the auth cookie
	// is cleared, as HumaJWTMiddleware clears it.
	if err := servicesshared.CheckSessionAccount(current, contextUser.SessionsValidAfter); err != nil {
		return nil, middleware.RefuseSession(ctx, "refresh_token", err, h.config.Session)
	}

	// Refresh asks for no factor, so it carries the presented session's
	// authentication time rather than stamping one.
	//
	// Fail-closed: same rationale as the profile-fetch branch above. JWT
	// service outages must surface as 5xx, not as HTTP 200 with a sad-path
	// body.
	newToken, err := h.authService.RefreshUserToken(contextUser, middleware.GetSessionAuthTimeFromContext(ctx))
	if err != nil {
		authErr := autherrors.ErrServiceUnavailable("refresh_token_generation", err)
		logger.AuthError(ctx, "refresh_token_generation_failed", err,
			"user_id", contextUser.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr
	}

	logger.AuthInfo(ctx, "refresh_token_success",
		"user_id", contextUser.ID,
	)

	resp.Body.Success = true
	switch source {
	case middleware.CredentialSourceCookie:
		cookie := h.config.NewSessionCookie(newToken)
		resp.SetCookie = cookie.String()
	case middleware.CredentialSourceHeader:
		resp.Body.Token = newToken
	}
	resp.Body.Message = "Token refreshed"
	return resp, nil
}

// GetProfileRequest is the profile read's input.
type GetProfileRequest struct {
	Background bool `query:"background" doc:"True when the app re-read the profile on its own and has seen no sign of the person today. Such a read is not counted as a visit; the response is the same."`
}

// recordVisit counts a served profile read as the account's visit today. Only a
// session counts: an API token is a script. So does only a read the app did not
// mark as its own (GetProfileRequest.Background).
func (h *AuthHandler) recordVisit(ctx context.Context, userID uint, background bool) {
	if h.visits == nil || background || !middleware.IsSessionCredentialFromContext(ctx) {
		return
	}
	h.visits.RecordVisit(userID)
}

// GetProfileHandler handles getting user profile
func (h *AuthHandler) GetProfileHandler(ctx context.Context, input *GetProfileRequest) (*UserProfileResponse, error) {
	resp := &UserProfileResponse{}
	requestID := logger.GetRequestID(ctx)
	resp.Body.RequestID = requestID

	// Fail-closed: an unwired auth service is a server-config defect; surface it
	// as 5xx so monitoring and on-call see the incident with the same uniform
	// shape as the post-service-call failure branch below. The response body
	// stays byte-identical with the prior HTTP-200 SERVICE_UNAVAILABLE path;
	// only the transport-level status flips.
	if h.authService == nil {
		authErr := autherrors.ErrServiceUnavailable("get_profile_auth_service_unwired", nil)
		logger.AuthError(ctx, "get_profile_failed", authErr)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr
	}

	// Extract user from JWT context (set by middleware). A nil contextUser here
	// means the middleware contract was violated (route mounted without auth
	// middleware, or middleware bug) — fundamentally different from a service
	// failure, so this stays HTTP 200 + CodeUnauthorized rather than a 5xx.
	contextUser := middleware.GetUserFromContext(ctx)
	if contextUser == nil {
		logger.AuthWarn(ctx, "get_profile_no_user")
		resp.Body.Success = false
		resp.Body.Message = "User not found in context"
		resp.Body.ErrorCode = autherrors.CodeUnauthorized
		return resp, nil
	}

	logger.AuthDebug(ctx, "get_profile_attempt",
		"user_id", contextUser.ID,
	)

	// Fetch fresh user data from database with all relationships.
	//
	// Two discriminated outcomes:
	//   - Typed CodeUserNotFound  → HTTP 401 + CodeUnauthorized. The session
	//     principal was hard- or soft-deleted between token issuance and this
	//     profile fetch. The token itself is still cryptographically valid,
	//     but the account it represents no longer exists, so the right
	//     transport status is 401 (not 5xx) — the client clears the session
	//     and routes the user back to login. A 5xx would tell the client
	//     "backend is broken; retry", but retrying with the same token is
	//     futile.
	//   - Any other error      → HTTP 5xx + CodeServiceUnavailable. Real
	//     backend defect (DB outage, etc.); fail-closed so monitoring sees
	//     the incident with the same uniform shape and the client retries.
	user, err := h.authService.GetUserProfile(contextUser.ID)
	if err != nil {
		var authErr *autherrors.AuthError
		if errors.As(err, &authErr) && authErr.Code == autherrors.CodeUserNotFound {
			logger.AuthWarn(ctx, "get_profile_user_deleted",
				"user_id", contextUser.ID,
				"error", authErr,
			)
			resp.Body.Success = false
			resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeUnauthorized)
			resp.Body.ErrorCode = autherrors.CodeUnauthorized
			return resp, huma.Error401Unauthorized(
				autherrors.ToExternalMessage(autherrors.CodeUnauthorized),
			)
		}

		// Fail-closed for non-typed failures so the HTTP layer cannot hand
		// callers (or monitoring) a misleading HTTP 200 SERVICE_UNAVAILABLE
		// body.
		svcErr := autherrors.ErrServiceUnavailable("get_profile", err)
		logger.AuthError(ctx, "get_profile_failed", err,
			"user_id", contextUser.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, svcErr
	}

	logger.AuthDebug(ctx, "get_profile_success",
		"user_id", user.ID,
	)

	// A failed read omits the factors rather than failing the profile: every
	// page reads the profile, and the factors only decide whether to offer a
	// passkey.
	factors, err := h.authService.GetSignInFactors(user)
	if err != nil {
		logger.AuthError(ctx, "get_profile_sign_in_factors_failed", err,
			"user_id", user.ID,
		)
	} else {
		resp.Body.HasPassword = &factors.HasPassword
		resp.Body.PasskeyCount = &factors.PasskeyCount
	}

	resp.Body.Success = true
	resp.Body.User = user
	resp.Body.SessionRenewalDue = sessionRenewalDue(ctx, h.config.JWT.SessionRenewalAfter())
	resp.Body.Message = "Profile retrieved"
	h.recordVisit(ctx, user.ID, input.Background)
	return resp, nil
}

type RegisterRequest struct {
	Body struct {
		// No `validate:"..."` tags: they are inert repo-wide, because huma builds
		// its schema from its own tags and no go-playground validator is
		// registered anywhere. Enforcement lives in RegisterHandler.
		Email          string  `json:"email" example:"test@example.com" doc:"User email"`
		Password       string  `json:"password" example:"password" doc:"User password"`
		FirstName      *string `json:"first_name,omitempty" example:"John" doc:"User first name (optional)"`
		LastName       *string `json:"last_name,omitempty" example:"Doe" doc:"User last name (optional)"`
		TermsAccepted  bool    `json:"terms_accepted" doc:"Whether user accepted Terms of Service"`
		TermsVersion   string  `json:"terms_version,omitempty" doc:"Accepted Terms of Service version: the current one, or the previous one while a grace window is open (both published at GET /legal/versions); anything else is refused with TERMS_ACCEPTANCE_REQUIRED"`
		PrivacyVersion string  `json:"privacy_version,omitempty" doc:"Accepted Privacy Policy version: the current one, or the previous one while a grace window is open (both published at GET /legal/versions); anything else is refused with TERMS_ACCEPTANCE_REQUIRED"`
		DateOfBirth    string  `json:"date_of_birth,omitempty" example:"1990-01-31" doc:"Date of birth, YYYY-MM-DD. Required: without it the sign-up is refused with AGE_CONFIRMATION_REQUIRED. The age is computed from it at submission on the latest calendar date anywhere (UTC+14); under the minimum age (GET /legal/versions) the sign-up is refused with AGE_CONFIRMATION_REQUIRED and this browser is refused every sign-up for a day. A date that does not exist, is in the future, or gives an age over 150 is refused with VALIDATION_FAILED."`
		AgeConfirmed   bool    `json:"age_confirmed,omitempty" doc:"Ignored. It no longer counts as an age attestation: send date_of_birth."`
		MinAgeAttested int     `json:"min_age_attested,omitempty" doc:"Ignored. It no longer counts as an age attestation: send date_of_birth."`
	}
	ReturnTo       string `query:"returnTo" doc:"The page that prompted the sign-up, a path on the frontend. Optional. Only the kind of page it names is counted; a value that is not such a path counts as unknown, and none is ever refused."`
	AgeRefused     string `cookie:"oauth_signup_age_refused" doc:"Under-age refusal marker, on a deployment without Secure cookies"`
	AgeRefusedHost string `cookie:"__Host-oauth_signup_age_refused" doc:"Under-age refusal marker, on a deployment with Secure cookies"`
}

type RegisterResponse struct {
	SetCookie http.Cookie `header:"Set-Cookie" doc:"Authentication cookie, or the under-age refusal marker"`
	Body      struct {
		Success   bool        `json:"success" example:"true" doc:"Success status"`
		Message   string      `json:"message" example:"Registration successful" doc:"Response message"`
		Token     string      `json:"token,omitempty" example:"eyJhbGciOiJIUzI1NiIs..." doc:"JWT token for non-cookie clients (e.g. mobile apps)"`
		ErrorCode string      `json:"error_code,omitempty" example:"USER_EXISTS" doc:"Error code for programmatic handling"`
		RequestID string      `json:"request_id,omitempty" example:"550e8400-e29b-41d4-a716-446655440000" doc:"Request ID for debugging"`
		User      *authm.User `json:"user,omitempty" doc:"User information"`
	}
}

func (r *RegisterResponse) setRefusal(code, message string) {
	r.Body.Success, r.Body.Message, r.Body.ErrorCode = false, message, code
}

// RegisterHandler handles user registration
func (h *AuthHandler) RegisterHandler(ctx context.Context, input *RegisterRequest) (*RegisterResponse, error) {
	resp := &RegisterResponse{}
	requestID := logger.GetRequestID(ctx)
	resp.Body.RequestID = requestID

	logger.AuthDebug(ctx, "register_attempt",
		"email_hash", logger.HashEmail(input.Body.Email),
	)

	// Validate email and password presence
	if input.Body.Email == "" || input.Body.Password == "" {
		authErr := autherrors.ErrValidationFailed("Email and password are required")
		logger.AuthWarn(ctx, "register_validation_failed",
			"error", authErr.Message,
		)
		resp.Body.Success = false
		resp.Body.Message = authErr.Message
		resp.Body.ErrorCode = autherrors.CodeValidationFailed
		return resp, nil
	}
	// Field-shape validation runs as one block ahead of the terms/age gates and
	// the password validator, because ValidatePassword makes an outbound
	// breach-check request and this endpoint is unauthenticated.
	if errMsg, ok := validateEmailAddress(input.Body.Email); !ok {
		logger.AuthWarn(ctx, "register_validation_failed",
			"error", errMsg,
		)
		resp.Body.Success = false
		resp.Body.Message = errMsg
		resp.Body.ErrorCode = autherrors.CodeValidationFailed
		return resp, nil
	}
	var firstName, lastName string
	if input.Body.FirstName != nil {
		name, errMsg, ok := validateProfileName("First name", *input.Body.FirstName)
		if !ok {
			logger.AuthWarn(ctx, "register_validation_failed",
				"error", errMsg,
			)
			resp.Body.Success = false
			resp.Body.Message = errMsg
			resp.Body.ErrorCode = autherrors.CodeValidationFailed
			return resp, nil
		}
		firstName = name
	}
	if input.Body.LastName != nil {
		name, errMsg, ok := validateProfileName("Last name", *input.Body.LastName)
		if !ok {
			logger.AuthWarn(ctx, "register_validation_failed",
				"error", errMsg,
			)
			resp.Body.Success = false
			resp.Body.Message = errMsg
			resp.Body.ErrorCode = autherrors.CodeValidationFailed
			return resp, nil
		}
		lastName = name
	}
	if !input.Body.TermsAccepted {
		authErr := autherrors.ErrValidationFailed("You must accept the Terms of Service and Privacy Policy")
		logger.AuthWarn(ctx, "register_validation_failed",
			"error", authErr.Message,
		)
		resp.Body.Success = false
		resp.Body.Message = authErr.Message
		resp.Body.ErrorCode = autherrors.CodeValidationFailed
		return resp, nil
	}
	if refusal := refuseStaleConsentVersions(input.Body.TermsVersion, input.Body.PrivacyVersion); refusal != nil {
		logger.AuthWarn(ctx, "register_validation_failed",
			"error", refusal.Error(),
		)
		resp.Body.Success = false
		resp.Body.Message = refusal.UserMessage()
		resp.Body.ErrorCode = refusal.Code
		return resp, nil
	}
	// Counted here and not on arrival: every field the form checks before it
	// sends has passed, so this is a submit from the form, and the refusal
	// above, which the form answers by sending the same submit again, has not
	// counted it already.
	source := signUpSource(input.ReturnTo)
	h.signupSteps.Count(signupsteps.StepStarted, source)

	secure := secureSessionCookies(h.config)
	age, refusal, setMarker := signupAgeGate(input.ageRefusalCookies().present(secure), input.Body.DateOfBirth, time.Now())
	if refusal != nil {
		logger.AuthWarn(ctx, "register_validation_failed",
			"error", refusal.Error(),
		)
		if setMarker {
			resp.SetCookie = signupAgeRefusalMarker(secure)
		}
		return refuseWith(resp, refusal)
	}

	// Validate password using the password validator (min 12, max 128, breach check, common password check)
	if h.passwordValidator != nil {
		validationResult, err := h.passwordValidator.ValidatePassword(input.Body.Password)
		if err != nil {
			logger.AuthWarn(ctx, "password_validation_error",
				"error", err.Error(),
			)
			// Continue with registration even if validation service fails
		} else if !validationResult.Valid {
			// Return the first error message
			errorMessage := "Password does not meet security requirements"
			if len(validationResult.Errors) > 0 {
				errorMessage = validationResult.Errors[0]
			}
			authErr := autherrors.ErrValidationFailed(errorMessage)
			logger.AuthWarn(ctx, "register_validation_failed",
				"error", authErr.Message,
				"all_errors", strings.Join(validationResult.Errors, "; "),
			)
			resp.Body.Success = false
			resp.Body.Message = authErr.Message
			resp.Body.ErrorCode = autherrors.CodeValidationFailed
			return resp, nil
		}
	}

	if h.userService == nil {
		logger.AuthError(ctx, "register_failed", autherrors.ErrServiceUnavailable("user", nil))
		resp.Body.Success = false
		resp.Body.Message = "User service not available"
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, nil
	}

	user, err := h.userService.CreateUserWithPasswordWithLegal(
		input.Body.Email,
		input.Body.Password,
		firstName,
		lastName,
		age.legalAcceptance(input.Body.TermsVersion, input.Body.PrivacyVersion),
	)
	if err != nil {
		// "Account already exists" is an INTENTIONAL HTTP-200 UX response, not a
		// fail-closed condition. PSY-775 locked the registration-enumeration
		// decision as Option A: keep the explicit message + USER_EXISTS code so a
		// returning user gets clear "log in instead" guidance. The transport-status
		// enumeration oracle is accepted here. This arm MUST NOT change to a 5xx.
		var authErr *autherrors.AuthError
		if errors.As(err, &authErr) && authErr.Code == autherrors.CodeUserExists {
			logger.AuthWarn(ctx, "register_failed",
				// Not err.Error(): ErrUserExists carries the raw address in its
				// internal error, which would defeat the hash below.
				"email_hash", logger.HashEmail(input.Body.Email),
				"error_code", autherrors.CodeUserExists,
			)
			resp.Body.Success = false
			resp.Body.Message = authErr.UserMessage()
			resp.Body.ErrorCode = autherrors.CodeUserExists
			return resp, nil
		}
		// The service refuses an acceptance that records no consent. The checks
		// above stop every such request first, so reaching this arm means they
		// and the service disagree; it is still the client's refusal, not a
		// fault.
		if errors.As(err, &authErr) && authErr.Code == autherrors.CodeTermsAcceptanceRequired {
			logger.AuthWarn(ctx, "register_failed",
				"email_hash", logger.HashEmail(input.Body.Email),
				"error_code", authErr.Code,
			)
			return refuseWith(resp, authErr)
		}

		// Any other failure is an unexpected backend/service error, not a UX
		// condition. Fail-closed (PSY-900): surface it as a 5xx so monitoring
		// sees the same uniform shape as the rest of this handler family
		// (GetProfileHandler / RefreshTokenHandler / SendVerificationEmailHandler
		// et al.) instead of the prior silent HTTP-200 + CodeUnknown body. The
		// response body stays byte-identical with the canonical SERVICE_UNAVAILABLE
		// shape; only the transport status flips.
		svcErr := autherrors.ErrServiceUnavailable("register_create_user", err)
		logger.AuthError(ctx, "register_failed", err,
			"email_hash", logger.HashEmail(input.Body.Email),
			"error_code", autherrors.CodeServiceUnavailable,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, svcErr
	}

	h.signupSteps.CountCreated(source, user.EmailVerified)

	// Generate JWT token for immediate authentication
	token, err := h.jwtService.CreateToken(user)
	if err != nil {
		logger.AuthError(ctx, "register_token_failed", err,
			"user_id", user.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = "Registration successful but failed to generate authentication token"
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, nil
	}

	// Set HTTP-only cookie for immediate authentication
	resp.SetCookie = h.config.NewSessionCookie(token)

	logger.AuthInfo(ctx, "register_success",
		"user_id", user.ID,
		"email_hash", logger.HashEmail(input.Body.Email),
	)

	// Send Discord notification for new user signup
	h.discordService.NotifyNewUser(user.ID)

	// Send the email-verification link. Registration creates the account with
	// email_verified=false and show submission is gated on that flag, so without
	// this send a new user is logged in but silently blocked from the one
	// capability /auth advertises, with nothing in their inbox to fix it.
	//
	// Best-effort: the account already exists and the session cookie is already
	// set, so an email-service failure must not turn a successful signup into an
	// error. The resend affordances (submission gate, Settings) are the recovery
	// path, and they do surface failures.
	sendVerificationEmailBestEffort(ctx, h.jwtService, h.emailService, user, verificationTriggerSignup)

	resp.Body.Success = true
	resp.Body.Token = token
	resp.Body.User = user
	resp.Body.Message = "Registration successful and you are now logged in"
	return resp, nil
}

// SendVerificationEmailResponse represents the response for sending verification email
type SendVerificationEmailResponse struct {
	Body struct {
		Success   bool   `json:"success" example:"true" doc:"Success status"`
		Message   string `json:"message" example:"Verification email sent" doc:"Response message"`
		ErrorCode string `json:"error_code,omitempty" example:"EMAIL_SERVICE_UNAVAILABLE" doc:"Error code for programmatic handling"`
		RequestID string `json:"request_id,omitempty" example:"550e8400-e29b-41d4-a716-446655440000" doc:"Request ID for debugging"`
	}
}

// SendVerificationEmailHandler sends a verification email to the authenticated user
func (h *AuthHandler) SendVerificationEmailHandler(ctx context.Context, input *struct{}) (*SendVerificationEmailResponse, error) {
	resp := &SendVerificationEmailResponse{}
	requestID := logger.GetRequestID(ctx)
	resp.Body.RequestID = requestID

	// Get authenticated user from context
	contextUser := middleware.GetUserFromContext(ctx)
	if contextUser == nil {
		logger.AuthWarn(ctx, "send_verification_no_user")
		resp.Body.Success = false
		resp.Body.Message = "User not found in context"
		resp.Body.ErrorCode = autherrors.CodeUnauthorized
		return resp, nil
	}

	// Check if email is already verified
	if contextUser.EmailVerified {
		logger.AuthDebug(ctx, "send_verification_already_verified",
			"user_id", contextUser.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = "Email is already verified"
		resp.Body.ErrorCode = "ALREADY_VERIFIED"
		return resp, nil
	}

	// Check if email service is configured
	if !h.emailService.IsConfigured() {
		logger.AuthError(ctx, "send_verification_email_not_configured", nil,
			"user_id", contextUser.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = "Email service is not configured"
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, nil
	}

	// Get user email
	if contextUser.Email == nil || *contextUser.Email == "" {
		logger.AuthWarn(ctx, "send_verification_no_email",
			"user_id", contextUser.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = "User does not have an email address"
		resp.Body.ErrorCode = "NO_EMAIL"
		return resp, nil
	}

	email := *contextUser.Email

	// Generate verification token.
	// Fail-closed: a JWT-service outage here is an unexpected backend failure,
	// not a UX condition. Surfacing it as HTTP 200 + SERVICE_UNAVAILABLE hides
	// the incident from monitoring; propagating a 5xx keeps the response body
	// byte-identical with the prior path and forces on-call visibility.
	token, err := h.jwtService.CreateVerificationToken(contextUser.ID, email)
	if err != nil {
		authErr := autherrors.ErrServiceUnavailable("send_verification_token", err)
		logger.AuthError(ctx, "send_verification_token_failed", err,
			"user_id", contextUser.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr
	}

	// Send verification email.
	// Fail-closed: same rationale as the token-mint branch above. Email-service
	// outages must surface as 5xx, not as HTTP 200 with a sad-path body.
	if err := h.emailService.SendVerificationEmail(email, token); err != nil {
		authErr := autherrors.ErrServiceUnavailable("send_verification_email", err)
		logger.AuthError(ctx, "send_verification_email_failed", err,
			"user_id", contextUser.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr
	}

	logger.AuthInfo(ctx, "send_verification_email_success",
		"user_id", contextUser.ID,
		"email_hash", logger.HashEmail(email),
	)

	resp.Body.Success = true
	resp.Body.Message = "Verification email sent. Please check your inbox."
	return resp, nil
}

// ConfirmVerificationRequest represents the request to confirm email verification
type ConfirmVerificationRequest struct {
	Body struct {
		Token string `json:"token" example:"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9..." doc:"Verification token from email link"`
	}
}

// ConfirmVerificationResponse represents the response for confirming email verification
type ConfirmVerificationResponse struct {
	Body struct {
		Success   bool   `json:"success" example:"true" doc:"Success status"`
		Message   string `json:"message" example:"Email verified successfully" doc:"Response message"`
		ErrorCode string `json:"error_code,omitempty" example:"INVALID_TOKEN" doc:"Error code for programmatic handling"`
		RequestID string `json:"request_id,omitempty" example:"550e8400-e29b-41d4-a716-446655440000" doc:"Request ID for debugging"`
	}
}

// ConfirmVerificationHandler confirms email verification using a token
func (h *AuthHandler) ConfirmVerificationHandler(ctx context.Context, input *ConfirmVerificationRequest) (*ConfirmVerificationResponse, error) {
	resp := &ConfirmVerificationResponse{}
	requestID := logger.GetRequestID(ctx)
	resp.Body.RequestID = requestID

	// Validate token presence
	if input.Body.Token == "" {
		logger.AuthWarn(ctx, "confirm_verification_no_token")
		resp.Body.Success = false
		resp.Body.Message = "Verification token is required"
		resp.Body.ErrorCode = autherrors.CodeValidationFailed
		return resp, nil
	}

	// Validate the verification token
	claims, err := h.jwtService.ValidateVerificationToken(input.Body.Token)
	if err != nil {
		logger.AuthWarn(ctx, "confirm_verification_invalid_token",
			"error", err.Error(),
		)
		resp.Body.Success = false
		resp.Body.Message = "Invalid or expired verification token"
		resp.Body.ErrorCode = "INVALID_TOKEN"
		return resp, nil
	}

	// Get the user
	user, err := h.userService.GetUserByID(claims.UserID)
	if err != nil {
		logger.AuthError(ctx, "confirm_verification_user_not_found", err,
			"user_id", claims.UserID,
		)
		resp.Body.Success = false
		resp.Body.Message = "User not found"
		resp.Body.ErrorCode = autherrors.CodeUnauthorized
		return resp, nil
	}

	// Check if already verified
	if user.EmailVerified {
		logger.AuthDebug(ctx, "confirm_verification_already_verified",
			"user_id", user.ID,
		)
		resp.Body.Success = true
		resp.Body.Message = "Email is already verified"
		return resp, nil
	}

	// Verify the email matches. Case-insensitive, the same identity rule the
	// lookups use: a token names a mailbox, not a spelling of one.
	if user.Email == nil || !authm.SameEmailIdentity(*user.Email, claims.Email) {
		logger.AuthWarn(ctx, "confirm_verification_email_mismatch",
			"user_id", user.ID,
			"token_email_hash", logger.HashEmail(claims.Email),
		)
		resp.Body.Success = false
		resp.Body.Message = "Verification token does not match current email"
		resp.Body.ErrorCode = "EMAIL_MISMATCH"
		return resp, nil
	}

	// Update user to mark email as verified.
	// Fail-closed: the token has already been validated and the user/email
	// match has already been confirmed by this point, so a SetEmailVerified
	// failure is an unexpected backend defect rather than a UX condition.
	// Surfacing it as HTTP 200 + SERVICE_UNAVAILABLE hides the incident from
	// monitoring; propagating a 5xx keeps the response body byte-identical
	// with the prior path and forces on-call visibility. The intentional UX
	// shapes above (INVALID_TOKEN, UNAUTHORIZED, EMAIL_MISMATCH, already-
	// verified) intentionally stay HTTP 200 with structured ErrorCode so the
	// frontend can render the corresponding form state.
	newlyVerified, err := h.userService.SetEmailVerified(user.ID, true)
	if err != nil {
		authErr := autherrors.ErrServiceUnavailable("confirm_verification_set_verified", err)
		logger.AuthError(ctx, "confirm_verification_update_failed", err,
			"user_id", user.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr
	}

	// The link carries no page, so the source is unknown: keeping one for it
	// would mean storing it with the account.
	if newlyVerified {
		h.signupSteps.Count(signupsteps.StepVerified, signupsteps.SourceUnknown)
	}

	logger.AuthInfo(ctx, "confirm_verification_success",
		"user_id", user.ID,
		"email_hash", logger.HashEmail(claims.Email),
	)

	resp.Body.Success = true
	resp.Body.Message = "Email verified successfully! You can now submit shows."
	return resp, nil
}

// SendMagicLinkRequest represents a magic link request
type SendMagicLinkRequest struct {
	Body struct {
		Email    string `json:"email" example:"user@example.com" doc:"Email address to send magic link to"`
		ReturnTo string `json:"return_to,omitempty" required:"false" example:"/library" doc:"Where the link returns to once followed, a path on the frontend. Checked with the rule Google sign-in applies to its destination, which also drops OAuth link result parameters; a refused value and the site root leave the link with no destination, and the value is dropped for an account that gets another email instead (a verification email for an open account whose address is unverified, a recovery email for a deleted account that is still recoverable and whose address is verified)."`
	}
}

// SendMagicLinkResponse represents the response for sending a magic link
type SendMagicLinkResponse struct {
	Body struct {
		Success   bool   `json:"success" example:"true" doc:"Success status. Always true for any well-formed request — the response never reveals whether the email is registered or verified."`
		Message   string `json:"message" example:"If an account exists with this email, a magic link has been sent." doc:"Response message"`
		ErrorCode string `json:"error_code,omitempty" example:"SERVICE_UNAVAILABLE" doc:"Error code for programmatic handling (only set for pre-lookup validation/config errors, never for account state)"`
		RequestID string `json:"request_id,omitempty" example:"550e8400-e29b-41d4-a716-446655440000" doc:"Request ID for debugging"`
	}
}

// SendMagicLinkHandler sends a magic link email for passwordless login
func (h *AuthHandler) SendMagicLinkHandler(ctx context.Context, input *SendMagicLinkRequest) (*SendMagicLinkResponse, error) {
	resp := &SendMagicLinkResponse{}
	requestID := logger.GetRequestID(ctx)
	resp.Body.RequestID = requestID

	logger.AuthDebug(ctx, "magic_link_request",
		"email_hash", logger.HashEmail(input.Body.Email),
	)

	// Validate email presence
	if input.Body.Email == "" {
		resp.Body.Success = false
		resp.Body.Message = "Email is required"
		resp.Body.ErrorCode = autherrors.CodeValidationFailed
		return resp, nil
	}

	// Check if email service is configured
	if !h.emailService.IsConfigured() {
		logger.AuthError(ctx, "magic_link_email_not_configured", nil)
		resp.Body.Success = false
		resp.Body.Message = "Email service is not configured"
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, nil
	}

	// Enumeration-safe response: callers always get the same body regardless
	// of whether the email is unregistered, or its account is verified,
	// unverified or closed. Any per-user-state branch, a token or send
	// failure for a known account included, must surface only in server logs,
	// or the response becomes an account-existence/verification oracle.
	resp.Body.Success = true
	resp.Body.Message = "If an account exists with this email, a magic link has been sent."

	// Find user by email
	user, err := h.userService.GetUserByEmail(input.Body.Email)
	if err != nil {
		logger.AuthError(ctx, "magic_link_user_lookup_failed", err,
			"email_hash", logger.HashEmail(input.Body.Email),
		)
		return resp, nil
	}

	if user == nil {
		logger.AuthDebug(ctx, "magic_link_user_not_found",
			"email_hash", logger.HashEmail(input.Body.Email),
		)
		return resp, nil
	}

	// A deleted account can't sign in, so while it is recoverable it gets the
	// recovery email instead. Any other closed account goes on to queue the
	// row an open one would, which the outbox skips, so it is sent nothing and
	// answered in the same time.
	if h.queueRecoveryEmailInstead(ctx, "magic_link_recovery", user, input.Body.Email) {
		return resp, nil
	}

	// Unverified accounts can't receive a magic link (it would skip the
	// verification step), so they get a verification email instead, queued
	// like the magic link so this branch answers in the same time as the
	// others. The user proceeds via that link.
	if !user.EmailVerified {
		if err := h.emailOutbox.Enqueue(ctx, authm.AuthEmailKindVerification, user.ID); err != nil {
			logger.AuthError(ctx, "magic_link_verification_enqueue_failed", err,
				"user_id", user.ID,
			)
			return resp, nil
		}
		logger.AuthInfo(ctx, "magic_link_verification_queued",
			"user_id", user.ID,
			"email_hash", logger.HashEmail(input.Body.Email),
		)
		return resp, nil
	}

	// Queue the email rather than send it: the outbox poller mints the token
	// and sends, so this branch answers in the time the unknown-email branch
	// does instead of waiting on the email provider.
	if err := h.emailOutbox.EnqueueMagicLink(ctx, user.ID, magicLinkReturnTo(input.Body.ReturnTo)); err != nil {
		logger.AuthError(ctx, "magic_link_enqueue_failed", err,
			"user_id", user.ID,
		)
		return resp, nil
	}

	logger.AuthInfo(ctx, "magic_link_queued",
		"user_id", user.ID,
		"email_hash", logger.HashEmail(input.Body.Email),
	)

	return resp, nil
}

// VerifyMagicLinkRequest represents the request to verify a magic link
type VerifyMagicLinkRequest struct {
	Body struct {
		Token string `json:"token" doc:"Magic link token from email"`
	}
}

// VerifyMagicLinkResponse represents the response after verifying a magic link
type VerifyMagicLinkResponse struct {
	SetCookie http.Cookie `header:"Set-Cookie" doc:"Authentication cookie"`
	Body      struct {
		Success   bool        `json:"success" example:"true" doc:"Success status"`
		Message   string      `json:"message" example:"Login successful" doc:"Response message"`
		Token     string      `json:"token,omitempty" example:"eyJhbGciOiJIUzI1NiIs..." doc:"JWT token for non-cookie clients"`
		User      *authm.User `json:"user,omitempty" doc:"User information"`
		ErrorCode string      `json:"error_code,omitempty" example:"INVALID_TOKEN" doc:"Error code for programmatic handling"`
		RequestID string      `json:"request_id,omitempty" example:"550e8400-e29b-41d4-a716-446655440000" doc:"Request ID for debugging"`
		ReturnTo  string      `json:"return_to,omitempty" doc:"Where the sign-in was headed, a path on the frontend: for a link that connected a provider, the sign-in that started it; for a plain sign-in link, the destination the request for it named, omitted when it named none"`
	}
}

// VerifyMagicLinkHandler verifies a magic link token and logs the user in
func (h *AuthHandler) VerifyMagicLinkHandler(ctx context.Context, input *VerifyMagicLinkRequest) (*VerifyMagicLinkResponse, error) {
	resp := &VerifyMagicLinkResponse{}
	requestID := logger.GetRequestID(ctx)
	resp.Body.RequestID = requestID

	// Validate token presence
	if input.Body.Token == "" {
		logger.AuthWarn(ctx, "magic_link_no_token")
		resp.Body.Success = false
		resp.Body.Message = "Magic link token is required"
		resp.Body.ErrorCode = autherrors.CodeValidationFailed
		return resp, nil
	}

	// Validate the magic link token. A link that proves the mailbox for a
	// pending provider link is a different token, which only
	// ValidateOAuthLinkToken accepts.
	claims, err := h.jwtService.ValidateMagicLinkToken(input.Body.Token)
	if err != nil {
		if linkClaims, linkErr := h.jwtService.ValidateOAuthLinkToken(input.Body.Token); linkErr == nil {
			return h.verifyOAuthLink(ctx, resp, linkClaims)
		}
		logger.AuthWarn(ctx, "magic_link_invalid_token",
			"error", err.Error(),
		)
		resp.Body.Success = false
		resp.Body.Message = "Invalid or expired magic link. Please request a new one."
		resp.Body.ErrorCode = "INVALID_TOKEN"
		return resp, nil
	}

	// Get the user
	user, err := h.userService.GetUserByID(claims.UserID)
	if err != nil {
		logger.AuthError(ctx, "magic_link_user_not_found", err,
			"user_id", claims.UserID,
		)
		resp.Body.Success = false
		resp.Body.Message = "User not found"
		resp.Body.ErrorCode = autherrors.CodeUnauthorized
		return resp, nil
	}

	// Verify the token's address still names this account's mailbox.
	// Case-insensitive, the same identity rule the lookups use: a token names
	// a mailbox, not a spelling of one.
	if user.Email == nil || !authm.SameEmailIdentity(*user.Email, claims.Email) {
		logger.AuthWarn(ctx, "magic_link_email_mismatch",
			"user_id", user.ID,
			"token_email_hash", logger.HashEmail(claims.Email),
		)
		resp.Body.Success = false
		resp.Body.Message = "This magic link is no longer valid"
		resp.Body.ErrorCode = "INVALID_TOKEN"
		return resp, nil
	}

	// An account that may not sign in (deactivated or soft-deleted) is refused
	// in the HTTP 200 envelope this handler's other refusals use: with
	// ACCOUNT_RECOVERABLE when account recovery can restore it, since the link
	// already proved the mailbox recovery mails, and ACCOUNT_INACTIVE
	// otherwise (shared.ClosedAccountRefusal).
	if !user.CanSignIn() {
		refusal := servicesshared.ClosedAccountRefusal(user)
		logger.AuthWarn(ctx, "magic_link_user_inactive",
			"user_id", user.ID,
			"code", refusal.Code,
		)
		resp.Body.Success = false
		resp.Body.Message = refusal.UserMessage()
		resp.Body.ErrorCode = refusal.Code
		return resp, nil
	}

	// Generate JWT token for session. By this point the request has cleared
	// every enumeration-safety gate (token valid, email still matches, account
	// active) — the user is genuinely authorized. A JWT mint failure here is
	// not part of the enumeration-safe surface; it is an unexpected internal
	// fault. Fail-closed with a 5xx so the client retries and on-call sees
	// the signal, instead of silently downgrading to HTTP 200.
	token, err := h.jwtService.CreateToken(user)
	if err != nil {
		authErr := autherrors.ErrServiceUnavailable("verify_magic_link_session_token", err)
		logger.AuthError(ctx, "magic_link_session_token_failed", err,
			"user_id", user.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr // Return actual error for 5xx HTTP status
	}

	// Set HTTP-only cookie
	resp.SetCookie = h.config.NewSessionCookie(token)

	logger.AuthInfo(ctx, "magic_link_login_success",
		"user_id", user.ID,
		"email_hash", logger.HashEmail(claims.Email),
	)

	resp.Body.Success = true
	resp.Body.Message = "Login successful"
	resp.Body.Token = token
	resp.Body.User = user
	resp.Body.ReturnTo = h.magicLinkDestination(ctx, claims)
	return resp, nil
}

// magicLinkDestination is where a verified plain magic link returns to: the
// destination its token's outbox row holds, checked again with
// magicLinkReturnTo, or "" when the token names no row. The sign-in has
// already succeeded, so a failed read costs the destination, not the sign-in.
func (h *AuthHandler) magicLinkDestination(ctx context.Context, claims *contracts.MagicLinkTokenClaims) string {
	if claims.DestinationRef == 0 {
		return ""
	}
	destination, err := h.emailOutbox.MagicLinkDestination(ctx, claims.DestinationRef, claims.UserID)
	if err != nil {
		logger.AuthError(ctx, "magic_link_destination_read_failed", err, "user_id", claims.UserID)
		return ""
	}
	return magicLinkReturnTo(destination)
}

// verifyOAuthLink finishes the pending provider link an emailed link proves
// the mailbox for: the provider is connected, the account's password is
// turned off, its other sessions are signed out, and this browser gets a new
// session (AuthServiceInterface.CompleteOAuthLinkByEmail). Refusals answer in
// this handler's HTTP 200 envelope.
func (h *AuthHandler) verifyOAuthLink(ctx context.Context, resp *VerifyMagicLinkResponse, claims *contracts.OAuthLinkTokenClaims) (*VerifyMagicLinkResponse, error) {
	completion, err := h.authService.CompleteOAuthLinkByEmail(claims)
	if err != nil {
		if isLinkPendingExpired(err) {
			logger.AuthWarn(ctx, "magic_link_oauth_link_gone", "user_id", claims.UserID)
			resp.Body.Success = false
			resp.Body.Message = "Invalid or expired magic link. Please request a new one."
			resp.Body.ErrorCode = "INVALID_TOKEN"
			return resp, nil
		}
		if refusal, ok := refusalWithOwnCopy(err); ok {
			logger.AuthWarn(ctx, "magic_link_oauth_link_refused", "user_id", claims.UserID, "code", refusal.Code)
			resp.Body.Success = false
			resp.Body.Message = refusal.UserMessage()
			resp.Body.ErrorCode = refusal.Code
			return resp, nil
		}
		logger.AuthError(ctx, "magic_link_oauth_link_failed", err, "user_id", claims.UserID)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, autherrors.ErrServiceUnavailable("verify_magic_link_oauth_link", err)
	}

	if completion.EmailNewlyVerified {
		h.signupSteps.Count(signupsteps.StepVerified, signupsteps.SourceUnknown)
	}

	resp.SetCookie = h.config.NewSessionCookie(completion.Token)
	logger.AuthInfo(ctx, "magic_link_oauth_link_success", "user_id", completion.User.ID)
	resp.Body.Success = true
	resp.Body.Message = "Login successful"
	resp.Body.Token = completion.Token
	resp.Body.User = completion.User
	resp.Body.ReturnTo = sanitizeOAuthReturnTo(completion.ReturnTo)
	return resp, nil
}

// ChangePasswordRequest represents a password change request
type ChangePasswordRequest struct {
	Body struct {
		CurrentPassword string `json:"current_password" doc:"Current password"`
		NewPassword     string `json:"new_password" doc:"New password"`
	}
}

// ChangePasswordResponse represents a password change response
type ChangePasswordResponse struct {
	// Carries a token on success only. The caller just proved the account's
	// password, so the session it goes on with carries a fresh authentication
	// time; see the re-stamp in ChangePasswordHandler.
	//
	// Every other path leaves it zero, which huma writes as an empty Set-Cookie
	// header. RFC 6265 section 5.2 discards a set-cookie-string with no "=", so
	// it clears nothing; LoginHandler's failure paths have emitted the same
	// header for as long as they have existed.
	SetCookie http.Cookie `header:"Set-Cookie" doc:"Authentication cookie"`
	Body      struct {
		Success   bool   `json:"success" example:"true" doc:"Success status"`
		Message   string `json:"message" example:"Password changed successfully" doc:"Response message"`
		ErrorCode string `json:"error_code,omitempty" example:"INVALID_CREDENTIALS" doc:"Error code for programmatic handling"`
		RequestID string `json:"request_id,omitempty" example:"550e8400-e29b-41d4-a716-446655440000" doc:"Request ID for debugging"`
	}
}

// ChangePasswordHandler handles password change requests for authenticated users
func (h *AuthHandler) ChangePasswordHandler(ctx context.Context, input *ChangePasswordRequest) (*ChangePasswordResponse, error) {
	resp := &ChangePasswordResponse{}
	requestID := logger.GetRequestID(ctx)
	resp.Body.RequestID = requestID

	// Get authenticated user from context
	contextUser := middleware.GetUserFromContext(ctx)
	if contextUser == nil {
		logger.AuthWarn(ctx, "change_password_no_user")
		resp.Body.Success = false
		resp.Body.Message = "User not found in context"
		resp.Body.ErrorCode = autherrors.CodeUnauthorized
		return resp, nil
	}

	logger.AuthDebug(ctx, "change_password_attempt",
		"user_id", contextUser.ID,
	)

	// Validate input
	if input.Body.CurrentPassword == "" || input.Body.NewPassword == "" {
		authErr := autherrors.ErrValidationFailed("Current password and new password are required")
		logger.AuthWarn(ctx, "change_password_validation_failed",
			"user_id", contextUser.ID,
			"error", authErr.Message,
		)
		resp.Body.Success = false
		resp.Body.Message = authErr.Message
		resp.Body.ErrorCode = autherrors.CodeValidationFailed
		return resp, nil
	}

	// Check if new password is different from current
	if input.Body.CurrentPassword == input.Body.NewPassword {
		logger.AuthWarn(ctx, "change_password_same_password",
			"user_id", contextUser.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = "New password must be different from current password"
		resp.Body.ErrorCode = autherrors.CodeValidationFailed
		return resp, nil
	}

	// Validate new password using the password validator
	if h.passwordValidator != nil {
		validationResult, err := h.passwordValidator.ValidatePassword(input.Body.NewPassword)
		if err != nil {
			logger.AuthWarn(ctx, "change_password_validation_error",
				"user_id", contextUser.ID,
				"error", err.Error(),
			)
			// Continue even if validation service fails
		} else if !validationResult.Valid {
			errorMessage := "Password does not meet security requirements"
			if len(validationResult.Errors) > 0 {
				errorMessage = validationResult.Errors[0]
			}
			authErr := autherrors.ErrValidationFailed(errorMessage)
			logger.AuthWarn(ctx, "change_password_weak_password",
				"user_id", contextUser.ID,
				"error", authErr.Message,
				"all_errors", strings.Join(validationResult.Errors, "; "),
			)
			resp.Body.Success = false
			resp.Body.Message = authErr.Message
			resp.Body.ErrorCode = autherrors.CodeValidationFailed
			return resp, nil
		}
	}

	// Update password
	if err := h.userService.UpdatePassword(contextUser.ID, input.Body.CurrentPassword, input.Body.NewPassword); err != nil {
		var authErr *autherrors.AuthError
		if errors.As(err, &authErr) {
			switch authErr.Code {
			case autherrors.CodeInvalidCredentials:
				logger.AuthWarn(ctx, "change_password_failed",
					"user_id", contextUser.ID,
					"error", err.Error(),
				)
				resp.Body.Success = false
				resp.Body.Message = "Current password is incorrect"
				resp.Body.ErrorCode = autherrors.CodeInvalidCredentials
				return resp, nil
			case autherrors.CodeNoPasswordSet:
				logger.AuthWarn(ctx, "change_password_failed",
					"user_id", contextUser.ID,
					"error", err.Error(),
				)
				resp.Body.Success = false
				resp.Body.Message = authErr.UserMessage()
				resp.Body.ErrorCode = autherrors.CodeNoPasswordSet
				return resp, nil
			default:
				// Fail-closed: any AuthError code without an explicit handler
				// case is treated as "we don't know what went wrong" and
				// propagates as 5xx. Adding a new AuthError code that SHOULD
				// be 401-shaped requires an explicit case here — code review
				// forces a UX decision per code instead of accepting a silent
				// CodeUnknown downgrade.
				logger.AuthError(ctx, "change_password_unhandled_authcode", err,
					"user_id", contextUser.ID,
					"auth_code", string(authErr.Code),
				)
				resp.Body.Success = false
				resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
				resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
				// Wrapped so the response is a 5xx: an AuthError answers with
				// its code's status, and a code this switch does not handle
				// may map to a 4xx.
				return resp, autherrors.ErrServiceUnavailable("change_password_unhandled_authcode", authErr)
			}
		}

		// Outer fallback: err is NOT an AuthError. Genuine "unexpected error"
		// territory — config failures, raw DB errors, or any service path that
		// has not been promoted to a typed AuthError. Fail-closed with a
		// generic message so we do not leak which internal step failed, and
		// surface a 5xx so the client retries.
		logger.AuthError(ctx, "change_password_unexpected_error", err,
			"user_id", contextUser.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, autherrors.ErrServiceUnavailable("change_password", err)
	}

	// The caller presented the account's password and it verified, which is
	// the same factor a sign-in proves. The session gets a token stamped with
	// that, so the gates that ask when a factor last completed see this one.
	//
	// This is the one path on which a principal that establishes no
	// authentication time, an API token, comes away with a session that does.
	// It costs the account's current password, which UpdatePassword verified
	// above and which an OAuth-only account cannot supply, so it hands over
	// nothing the caller had not already proven.
	//
	// A mint failure here is logged and not surfaced: the password is already
	// changed, so reporting failure would misdescribe what happened. The
	// caller keeps its existing session and is asked to sign in again the next
	// time a gate wants a recent factor, which refuses rather than grants.
	if token, err := h.jwtService.CreateToken(contextUser); err != nil {
		logger.AuthError(ctx, "change_password_restamp_failed", err,
			"user_id", contextUser.ID,
		)
	} else {
		resp.SetCookie = h.config.NewSessionCookie(token)
	}

	logger.AuthInfo(ctx, "change_password_success",
		"user_id", contextUser.ID,
	)

	resp.Body.Success = true
	resp.Body.Message = "Password changed successfully"
	return resp, nil
}

// DeletionSummaryResponse represents the response for account deletion summary
type DeletionSummaryResponse struct {
	Body struct {
		Success            bool   `json:"success" example:"true" doc:"Success status"`
		Message            string `json:"message" example:"Deletion summary retrieved" doc:"Response message"`
		ShowsCount         int64  `json:"shows_count" example:"5" doc:"Number of shows submitted by user"`
		SavedShowsCount    int64  `json:"saved_shows_count" example:"12" doc:"Number of saved shows"`
		SavedReleasesCount int64  `json:"saved_releases_count" example:"4" doc:"Number of saved releases"`
		PasskeysCount      int64  `json:"passkeys_count" example:"2" doc:"Number of registered passkeys"`
		CommentsCount      int64  `json:"comments_count" example:"3" doc:"Number of the user's comments anyone can read, field notes not included"`
		HasEdits           bool   `json:"has_edits" example:"true" doc:"Whether the user has made or submitted an edit"`
		AccountID          uint   `json:"account_id,omitempty" example:"42" doc:"The account this summary describes. Send it back as account_id to delete that account."`
		Email              string `json:"email,omitempty" example:"user@example.com" doc:"The account's email address. Absent when it has none."`
		HasPassword        bool   `json:"has_password" example:"true" doc:"Whether user has a password set"`
		RecentSignIn       bool   `json:"recent_sign_in" example:"true" doc:"Whether this session signed in recently enough to delete an account that has no password. The delete route decides again when it is called."`
		ErrorCode          string `json:"error_code,omitempty" example:"UNAUTHORIZED" doc:"Error code for programmatic handling"`
		RequestID          string `json:"request_id,omitempty" example:"550e8400-e29b-41d4-a716-446655440000" doc:"Request ID for debugging"`
	}
}

// GetDeletionSummaryHandler returns a summary of data that will be affected by account deletion
func (h *AuthHandler) GetDeletionSummaryHandler(ctx context.Context, input *struct{}) (*DeletionSummaryResponse, error) {
	resp := &DeletionSummaryResponse{}
	requestID := logger.GetRequestID(ctx)
	resp.Body.RequestID = requestID

	// Get authenticated user from context
	contextUser := middleware.GetUserFromContext(ctx)
	if contextUser == nil {
		logger.AuthWarn(ctx, "deletion_summary_no_user")
		resp.Body.Success = false
		resp.Body.Message = "User not found in context"
		resp.Body.ErrorCode = autherrors.CodeUnauthorized
		return resp, nil
	}

	logger.AuthDebug(ctx, "deletion_summary_request",
		"user_id", contextUser.ID,
	)

	// Get deletion summary from user service.
	// Fail-closed: a service-call failure here is an unexpected backend defect.
	// Surfacing it as HTTP 200 + SERVICE_UNAVAILABLE hides the incident from
	// monitoring and lets clients keep reading a sad-path body as if it were
	// the canonical shape; propagating a 5xx forces on-call visibility while
	// the body shape stays byte-identical with the prior path.
	summary, err := h.userService.GetDeletionSummary(contextUser.ID)
	if err != nil {
		authErr := autherrors.ErrServiceUnavailable("get_deletion_summary", err)
		logger.AuthError(ctx, "deletion_summary_failed", err,
			"user_id", contextUser.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr
	}

	resp.Body.Success = true
	resp.Body.Message = "Deletion summary retrieved"
	resp.Body.ShowsCount = summary.ShowsCount
	resp.Body.SavedShowsCount = summary.SavedShowsCount
	resp.Body.SavedReleasesCount = summary.SavedReleasesCount
	resp.Body.PasskeysCount = summary.PasskeysCount
	resp.Body.CommentsCount = summary.CommentsCount
	resp.Body.HasEdits = summary.HasEdits
	resp.Body.AccountID = contextUser.ID
	if contextUser.Email != nil {
		resp.Body.Email = *contextUser.Email
	}
	resp.Body.HasPassword = contextUser.HasPassword()
	resp.Body.RecentSignIn = middleware.HasRecentSessionAuth(ctx)

	logger.AuthDebug(ctx, "deletion_summary_success",
		"user_id", contextUser.ID,
		"shows_count", summary.ShowsCount,
		"saved_shows_count", summary.SavedShowsCount,
		"saved_releases_count", summary.SavedReleasesCount,
		"passkeys_count", summary.PasskeysCount,
	)

	return resp, nil
}

// DeleteAccountRequest is POST /auth/account/delete. Password is optional in
// the schema because an account that has none has nothing to send; the handler
// requires it of every account that has one. AccountID is optional there so
// that a client which predates it gets the handler's refusal, or its password
// checked, rather than a schema error. Origin and Referer are the browser's
// account of where the request came from (passwordlessDeletionRefusal).
type DeleteAccountRequest struct {
	Origin  string `header:"Origin"`
	Referer string `header:"Referer"`
	Body    struct {
		AccountID uint    `json:"account_id,omitempty" required:"false" doc:"The account to delete, from the deletion summary. Refused when it is not the signed-in account. Required when the account has no password"`
		Password  string  `json:"password,omitempty" required:"false" doc:"Current password. Required when the account has one; ignored when it has none, which needs a recent sign-in instead"`
		Reason    *string `json:"reason,omitempty" doc:"Optional reason for leaving"`
	}
}

// DeleteAccountResponse represents a delete account response
type DeleteAccountResponse struct {
	SetCookie http.Cookie `header:"Set-Cookie" doc:"Authentication cookie (cleared)"`
	Body      struct {
		Success         bool   `json:"success" example:"true" doc:"Success status"`
		Message         string `json:"message" example:"Account scheduled for deletion" doc:"Response message"`
		DeletionDate    string `json:"deletion_date,omitempty" example:"2024-02-15T00:00:00Z" doc:"Date when account will be permanently deleted"`
		GracePeriodDays int    `json:"grace_period_days,omitempty" example:"30" doc:"Number of days before permanent deletion"`
		ErrorCode       string `json:"error_code,omitempty" example:"INVALID_CREDENTIALS" doc:"Error code for programmatic handling"`
		RequestID       string `json:"request_id,omitempty" example:"550e8400-e29b-41d4-a716-446655440000" doc:"Request ID for debugging"`
	}
}

// DeleteAccountHandler closes the signed-in account. What confirms it depends
// on the account:
//
//   - one with a password: that password, however recently the session signed
//     in, so a session alone never closes it
//   - one without: a session that authenticated recently
//     (passwordlessDeletionRefusal)
//
// Either way a request that names another account is refused. The dialog that
// sent it was showing that one, and the browser has since signed in to this
// one.
func (h *AuthHandler) DeleteAccountHandler(ctx context.Context, input *DeleteAccountRequest) (*DeleteAccountResponse, error) {
	resp := &DeleteAccountResponse{}
	requestID := logger.GetRequestID(ctx)
	resp.Body.RequestID = requestID

	// Get authenticated user from context
	contextUser := middleware.GetUserFromContext(ctx)
	if contextUser == nil {
		logger.AuthWarn(ctx, "delete_account_no_user")
		resp.Body.Success = false
		resp.Body.Message = "User not found in context"
		resp.Body.ErrorCode = autherrors.CodeUnauthorized
		return resp, nil
	}

	logger.AuthDebug(ctx, "delete_account_attempt",
		"user_id", contextUser.ID,
	)

	if input.Body.AccountID != 0 && input.Body.AccountID != contextUser.ID {
		return nil, middleware.RefuseAccountMismatch(ctx, deleteAccountOperation)
	}

	var deleteErr error
	if contextUser.HasPassword() {
		// Validate password is provided
		if input.Body.Password == "" {
			logger.AuthWarn(ctx, "delete_account_no_password_provided",
				"user_id", contextUser.ID,
			)
			authErr := autherrors.ErrPasswordRequired()
			resp.Body.Success = false
			resp.Body.Message = authErr.Message
			resp.Body.ErrorCode = authErr.Code
			return resp, nil
		}

		// Verify password
		if err := h.userService.VerifyPassword(*contextUser.PasswordHash, input.Body.Password); err != nil {
			logger.AuthWarn(ctx, "delete_account_invalid_password",
				"user_id", contextUser.ID,
			)
			resp.Body.Success = false
			resp.Body.Message = "Password is incorrect"
			resp.Body.ErrorCode = autherrors.CodeInvalidCredentials
			return resp, nil
		}

		deleteErr = h.userService.SoftDeleteAccount(contextUser.ID, input.Body.Reason)
	} else {
		if err := h.passwordlessDeletionRefusal(ctx, input); err != nil {
			return nil, err
		}

		deleteErr = h.userService.SoftDeletePasswordlessAccount(contextUser.ID, input.Body.Reason, contextUser.SessionsValidAfter)
		if errors.Is(deleteErr, servicesshared.ErrSessionRevoked) {
			return nil, middleware.RefuseSession(ctx, deleteAccountOperation, deleteErr, h.config.Session)
		}
		var refusal *autherrors.AuthError
		if errors.As(deleteErr, &refusal) {
			switch refusal.Code {
			// The account gained a password, or was closed, after the session
			// was validated.
			case autherrors.CodeValidationFailed, autherrors.CodeAccountInactive:
				logger.AuthWarn(ctx, "delete_account_refused",
					"user_id", contextUser.ID,
					"error_code", refusal.Code,
					"error", deleteErr.Error(),
				)
				resp.Body.Success = false
				resp.Body.Message = refusal.Message
				resp.Body.ErrorCode = refusal.Code
				return resp, nil
			}
		}
	}

	// Fail-closed on service failure: by the time we get here the caller has
	// confirmed the deletion, so this is the destructive step. Surface as a
	// 5xx so on-call alerting fires instead of silently returning HTTP 200 on
	// a destructive op that didn't complete.
	if deleteErr != nil {
		authErr := autherrors.ErrServiceUnavailable(deleteAccountOperation, deleteErr)
		logger.AuthError(ctx, "delete_account_failed", deleteErr,
			"user_id", contextUser.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr // Return actual error for 5xx HTTP status
	}

	// Clear auth cookie to log out the user
	resp.SetCookie = h.config.Session.ClearAuthCookie()

	// Calculate deletion date (30 days from now)
	gracePeriodDays := 30
	deletionDate := time.Now().AddDate(0, 0, gracePeriodDays)

	logger.AuthInfo(ctx, "delete_account_success",
		"user_id", contextUser.ID,
		"deletion_date", deletionDate.Format(time.RFC3339),
	)

	resp.Body.Success = true
	resp.Body.Message = "Your account has been scheduled for deletion. You have 30 days to recover it."
	resp.Body.DeletionDate = deletionDate.Format(time.RFC3339)
	resp.Body.GracePeriodDays = gracePeriodDays

	return resp, nil
}

// deleteAccountOperation names the account deletion in the re-authentication
// and session-refusal logs.
const deleteAccountOperation = "delete_account"

// deleteAccountOriginRefusal is the 403 detail for a passwordless deletion
// whose session cookie did not come from the frontend.
const deleteAccountOriginRefusal = "Delete your account from Settings"

// passwordlessDeletionRefusal returns nil when the request may close an
// account that has no password, and otherwise the error to answer with.
// Nothing in such a request is a secret, so the credential it arrived on has
// to carry all of the proof:
//
//   - a session, not an API token (middleware.RequireSessionCredential)
//   - sent by the frontend, when the session is a cookie: a browser attaches
//     the cookie to a request from any same-site origin, and a forged one
//     needs no response to do its damage. A session in the Authorization
//     header was attached by the caller, which no other site can do, so a
//     native client is not asked for an origin it does not have.
//   - naming the account to delete, so that signing in to a different account
//     cannot turn a confirmation given for one into the deletion of the other.
//     An account with a password is told apart by that password, so there the
//     name is checked only when it is sent.
//   - authenticated recently (middleware.RequireRecentSessionAuth). A CLI
//     token is a session and carries the authentication time of the session
//     that minted it, so it passes only inside that session's own window.
//
// It is asked only of an account without a password. A recent sign-in does not
// stand in for a password the account has.
func (h *AuthHandler) passwordlessDeletionRefusal(ctx context.Context, input *DeleteAccountRequest) error {
	if err := middleware.RequireSessionCredential(ctx, deleteAccountOperation); err != nil {
		return err
	}
	if middleware.SessionCredentialSourceFromContext(ctx) != middleware.CredentialSourceHeader &&
		!namesFrontend(input.Origin, input.Referer, h.config.Email.FrontendURL) {
		logger.AuthWarn(ctx, "delete_account_refused_origin")
		return huma.Error403Forbidden(deleteAccountOriginRefusal)
	}
	if input.Body.AccountID == 0 {
		return middleware.RefuseAccountMismatch(ctx, deleteAccountOperation)
	}
	return middleware.RequireRecentSessionAuth(ctx, deleteAccountOperation)
}

// ExportDataResponse represents the response for data export
// Note: The Body field contains the raw JSON export data
type ExportDataResponse struct {
	ContentType        string `header:"Content-Type" doc:"Content type of the response"`
	ContentDisposition string `header:"Content-Disposition" doc:"Content disposition header for file download"`
	Body               []byte
}

// RecoverAccountRequest represents a password-based account recovery request
type RecoverAccountRequest struct {
	Body struct {
		Email    string `json:"email" doc:"Email address of the account to recover"`
		Password string `json:"password" doc:"Password for re-authentication"`
	}
}

// RecoverAccountResponse represents the response for account recovery
type RecoverAccountResponse struct {
	SetCookie http.Cookie `header:"Set-Cookie" doc:"Authentication cookie"`
	Body      struct {
		Success   bool        `json:"success" example:"true" doc:"Success status"`
		Message   string      `json:"message" example:"Account recovered successfully" doc:"Response message"`
		User      *authm.User `json:"user,omitempty" doc:"User information"`
		ErrorCode string      `json:"error_code,omitempty" example:"ACCOUNT_NOT_RECOVERABLE" doc:"Error code for programmatic handling"`
		RequestID string      `json:"request_id,omitempty" example:"550e8400-e29b-41d4-a716-446655440000" doc:"Request ID for debugging"`
	}
}

// RequestAccountRecoveryRequest represents a request for magic link recovery
type RequestAccountRecoveryRequest struct {
	Body struct {
		Email string `json:"email" doc:"Email address of the account to recover"`
	}
}

// RequestAccountRecoveryResponse is the enumeration-safe response for a
// recovery request. The body is identical regardless of whether the email
// is unregistered, registered-active, registered-recoverable, or
// registered-expired — distinguishing any of those would let the endpoint
// be used as an account-existence/recoverability oracle.
type RequestAccountRecoveryResponse struct {
	Body struct {
		Success   bool   `json:"success" example:"true" doc:"Success status. Always true for any well-formed request — the response never reveals whether the email is registered or in a recoverable state."`
		Message   string `json:"message" example:"If an account exists with this email and is eligible for recovery, a recovery email has been sent." doc:"Response message"`
		ErrorCode string `json:"error_code,omitempty" example:"SERVICE_UNAVAILABLE" doc:"Error code for programmatic handling (only set for pre-lookup validation/config errors, never for account state)"`
		RequestID string `json:"request_id,omitempty" example:"550e8400-e29b-41d4-a716-446655440000" doc:"Request ID for debugging"`
	}
}

// ConfirmAccountRecoveryRequest represents a magic link recovery confirmation
type ConfirmAccountRecoveryRequest struct {
	Body struct {
		Token string `json:"token" doc:"Recovery token from email"`
	}
}

// ConfirmAccountRecoveryResponse represents the response for confirming recovery
type ConfirmAccountRecoveryResponse struct {
	SetCookie http.Cookie `header:"Set-Cookie" doc:"Authentication cookie"`
	Body      struct {
		Success   bool        `json:"success" example:"true" doc:"Success status"`
		Message   string      `json:"message" example:"Account recovered successfully" doc:"Response message"`
		User      *authm.User `json:"user,omitempty" doc:"User information"`
		ErrorCode string      `json:"error_code,omitempty" example:"INVALID_TOKEN" doc:"Error code for programmatic handling"`
		RequestID string      `json:"request_id,omitempty" example:"550e8400-e29b-41d4-a716-446655440000" doc:"Request ID for debugging"`
	}
}

// ExportDataHandler handles GDPR data export requests (Right to Portability)
func (h *AuthHandler) ExportDataHandler(ctx context.Context, input *struct{}) (*ExportDataResponse, error) {
	resp := &ExportDataResponse{}

	// Extract user from JWT context (set by middleware). A nil contextUser here
	// means the middleware contract was violated (route mounted without auth
	// middleware, or middleware bug) — fundamentally different from a service
	// failure, so this stays HTTP 200 with an inline JSON error body rather
	// than a 5xx. The byte-body shape is the user-visible behavior here (file
	// download), so we preserve it as a structured JSON sad-path.
	contextUser := middleware.GetUserFromContext(ctx)
	if contextUser == nil {
		logger.AuthWarn(ctx, "export_data_no_user")
		// Return an error JSON instead of the file
		resp.ContentType = "application/json"
		resp.Body = []byte(`{"success":false,"error":"unauthorized","message":"User not found in context"}`)
		return resp, nil
	}

	logger.AuthDebug(ctx, "export_data_request",
		"user_id", contextUser.ID,
	)

	// Export user data as JSON.
	// Fail-closed: a service-call failure here is an unexpected backend defect,
	// not a UX condition. Surfacing it as HTTP 200 + an inline JSON error body
	// hides the incident from monitoring; propagating a 5xx via Huma's error
	// path lets on-call see the actual failure. We do NOT set ContentType /
	// Body on the resp because Huma's error mapper builds the response from
	// the returned error directly, producing a canonical JSON 5xx instead of
	// the byte-body file-download shape.
	exportData, err := h.userService.ExportUserDataJSON(contextUser.ID)
	if err != nil {
		logger.AuthError(ctx, "export_data_failed", err,
			"user_id", contextUser.ID,
		)
		return resp, autherrors.ErrServiceUnavailable("export_data", err)
	}

	logger.AuthInfo(ctx, "export_data_success",
		"user_id", contextUser.ID,
		"export_size_bytes", len(exportData),
	)

	// Set headers for file download
	resp.ContentType = "application/json"
	resp.ContentDisposition = "attachment; filename=\"psychic-homily-data-export.json\""
	resp.Body = exportData

	return resp, nil
}

// RecoverAccountHandler handles password-based account recovery for users
// who have a password set and remember it.
//
// Enumeration-safe: the pre-success failure response is the same "Invalid
// credentials" body whether the email is unknown, the account is active,
// the recovery window has expired, the account has no password, or the
// password is wrong. Per-state detail surfaces only in server logs;
// otherwise the endpoint becomes an account-state oracle.
func (h *AuthHandler) RecoverAccountHandler(ctx context.Context, input *RecoverAccountRequest) (*RecoverAccountResponse, error) {
	resp := &RecoverAccountResponse{}
	requestID := logger.GetRequestID(ctx)
	resp.Body.RequestID = requestID

	logger.AuthDebug(ctx, "recover_account_attempt",
		"email_hash", logger.HashEmail(input.Body.Email),
	)

	// Validate input (pre-lookup — not an existence oracle).
	if input.Body.Email == "" || input.Body.Password == "" {
		authErr := autherrors.ErrValidationFailed("Email and password are required")
		logger.AuthWarn(ctx, "recover_account_validation_failed",
			"error", authErr.Message,
		)
		resp.Body.Success = false
		resp.Body.Message = authErr.Message
		resp.Body.ErrorCode = autherrors.CodeValidationFailed
		return resp, nil
	}

	// invalidCredentials is the single enumeration-safe failure response
	// shared by every pre-success branch below.
	invalidCredentials := func() (*RecoverAccountResponse, error) {
		resp.Body.Success = false
		resp.Body.Message = "Invalid credentials"
		resp.Body.ErrorCode = autherrors.CodeInvalidCredentials
		return resp, nil
	}

	user, err := h.userService.GetUserByEmailIncludingDeleted(input.Body.Email)
	if err != nil {
		logger.AuthError(ctx, "recover_account_lookup_failed", err,
			"email_hash", logger.HashEmail(input.Body.Email),
		)
		return invalidCredentials()
	}

	if user == nil {
		logger.AuthDebug(ctx, "recover_account_user_not_found",
			"email_hash", logger.HashEmail(input.Body.Email),
		)
		return invalidCredentials()
	}

	if user.IsActive {
		logger.AuthDebug(ctx, "recover_account_already_active",
			"user_id", user.ID,
		)
		return invalidCredentials()
	}

	if !h.userService.IsAccountRecoverable(user) {
		logger.AuthWarn(ctx, "recover_account_expired",
			"user_id", user.ID,
		)
		return invalidCredentials()
	}

	if !user.HasPassword() {
		logger.AuthDebug(ctx, "recover_account_no_password",
			"user_id", user.ID,
		)
		return invalidCredentials()
	}

	if err := h.userService.VerifyPassword(*user.PasswordHash, input.Body.Password); err != nil {
		logger.AuthWarn(ctx, "recover_account_invalid_password",
			"user_id", user.ID,
		)
		return invalidCredentials()
	}

	// Restore the account.
	// Fail-closed: the post-eligibility surface is NO LONGER enumeration-
	// sensitive — the caller has already provided correct credentials, so a
	// RestoreAccount failure is an unexpected backend defect rather than a
	// guessable account-state. Surfacing it as HTTP 200 + SERVICE_UNAVAILABLE
	// hides the incident from monitoring; propagating a 5xx forces on-call
	// visibility while the response body shape stays byte-identical with the
	// prior path. The enumeration-safe invalidCredentials() closure above
	// intentionally stays HTTP 200 for the pre-success branches.
	if err := h.userService.RestoreAccount(user.ID); err != nil {
		authErr := autherrors.ErrServiceUnavailable("recover_account_restore", err)
		logger.AuthError(ctx, "recover_account_restore_failed", err,
			"user_id", user.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr
	}

	// Fetch the restored user.
	// Fail-closed: same rationale as the RestoreAccount branch above — a
	// post-restore lookup failure is a service-layer defect, not a UX
	// condition or an enumeration surface.
	restoredUser, err := h.userService.GetUserByID(user.ID)
	if err != nil {
		authErr := autherrors.ErrServiceUnavailable("recover_account_fetch", err)
		logger.AuthError(ctx, "recover_account_fetch_failed", err,
			"user_id", user.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr
	}

	// Generate JWT token and log user in.
	// Fail-closed: same rationale as the RestoreAccount / fetch branches
	// above — a JWT-service outage at this stage is a backend failure, not a
	// UX condition or an enumeration surface.
	token, err := h.jwtService.CreateToken(restoredUser)
	if err != nil {
		authErr := autherrors.ErrServiceUnavailable("recover_account_token", err)
		logger.AuthError(ctx, "recover_account_token_failed", err,
			"user_id", user.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr
	}

	resp.SetCookie = h.config.NewSessionCookie(token)

	logger.AuthInfo(ctx, "recover_account_success",
		"user_id", user.ID,
		"email_hash", logger.HashEmail(input.Body.Email),
	)

	resp.Body.Success = true
	resp.Body.Message = "Account recovered successfully. Welcome back!"
	resp.Body.User = restoredUser

	return resp, nil
}

// RequestAccountRecoveryHandler handles requests to send a recovery email
// for soft-deleted accounts.
//
// Enumeration-safe: the response body is byte-identical regardless of
// whether the email is unknown, registered-active, registered-recoverable,
// or registered-expired. Any per-user-state branch (lookup failure, account
// state, token/send failure for a known account) must surface only in
// server logs, or the response becomes an account-existence/recoverability
// oracle. Only pre-lookup validation and email-service-config errors still
// set an ErrorCode — those fire for any caller.
func (h *AuthHandler) RequestAccountRecoveryHandler(ctx context.Context, input *RequestAccountRecoveryRequest) (*RequestAccountRecoveryResponse, error) {
	resp := &RequestAccountRecoveryResponse{}
	requestID := logger.GetRequestID(ctx)
	resp.Body.RequestID = requestID

	logger.AuthDebug(ctx, "request_recovery_attempt",
		"email_hash", logger.HashEmail(input.Body.Email),
	)

	// Validate input (pre-lookup — not an existence oracle).
	if input.Body.Email == "" {
		authErr := autherrors.ErrValidationFailed("Email is required")
		logger.AuthWarn(ctx, "request_recovery_validation_failed",
			"error", authErr.Message,
		)
		resp.Body.Success = false
		resp.Body.Message = authErr.Message
		resp.Body.ErrorCode = autherrors.CodeValidationFailed
		return resp, nil
	}

	// Check if email service is configured (pre-lookup — fires for any caller).
	if !h.emailService.IsConfigured() {
		logger.AuthError(ctx, "request_recovery_email_not_configured", nil)
		resp.Body.Success = false
		resp.Body.Message = "Email service is not configured"
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, nil
	}

	// Enumeration-safe response: every post-lookup path returns this.
	resp.Body.Success = true
	resp.Body.Message = "If an account exists with this email and is eligible for recovery, a recovery email has been sent."

	user, err := h.userService.GetUserByEmailIncludingDeleted(input.Body.Email)
	if err != nil {
		logger.AuthError(ctx, "request_recovery_lookup_failed", err,
			"email_hash", logger.HashEmail(input.Body.Email),
		)
		return resp, nil
	}

	if user == nil {
		logger.AuthDebug(ctx, "request_recovery_user_not_found",
			"email_hash", logger.HashEmail(input.Body.Email),
		)
		return resp, nil
	}

	if user.IsActive {
		logger.AuthDebug(ctx, "request_recovery_account_active",
			"user_id", user.ID,
		)
		return resp, nil
	}

	if !h.queueRecoveryEmailIfRecoverable(ctx, "request_recovery", user, input.Body.Email) {
		logger.AuthWarn(ctx, "request_recovery_expired",
			"user_id", user.ID,
		)
	}
	return resp, nil
}

// queueRecoveryEmailIfRecoverable queues the account recovery email for user
// when account recovery can restore it (IsAccountRecoverable), and reports
// whether it can. The recovery, sign-in link and password reset requests all
// queue through it, and so queue the same kind: requests of any of the three
// made while one email is queued add no second one.
//
// Like the other request emails it is queued, not sent: the poller mints the
// token, computes the days remaining at send time, and sends. A failure to
// queue is only logged, under event, because the caller's answer must not
// depend on the account. requestedEmail is the address the request named, for
// the log.
func (h *AuthHandler) queueRecoveryEmailIfRecoverable(ctx context.Context, event string, user *authm.User, requestedEmail string) bool {
	if !h.userService.IsAccountRecoverable(user) {
		return false
	}
	if err := h.emailOutbox.Enqueue(ctx, authm.AuthEmailKindAccountRecovery, user.ID); err != nil {
		logger.AuthError(ctx, event+"_enqueue_failed", err, "user_id", user.ID)
		return true
	}
	logger.AuthInfo(ctx, event+"_email_queued",
		"user_id", user.ID,
		"email_hash", logger.HashEmail(requestedEmail),
	)
	return true
}

// queueRecoveryEmailInstead is queueRecoveryEmailIfRecoverable for a request
// that asked for another email: it sends recovery only to an account whose
// address is verified, and reports whether the recovery email takes the other
// one's place.
//
// An account that never verified its address may be a squat on the address of
// the person asking, and recovery restores it with the squatter's password
// still on it. Someone who asked for a sign-in or reset link has not said they
// deleted an account, so they are not led there.
// servicesshared.AddressMatchIsRecoverable holds OAuth sign-in to the same
// rule. The rule is applied only here: the outbox does not check it again.
func (h *AuthHandler) queueRecoveryEmailInstead(ctx context.Context, event string, user *authm.User, requestedEmail string) bool {
	return user.EmailVerified && h.queueRecoveryEmailIfRecoverable(ctx, event, user, requestedEmail)
}

// ConfirmAccountRecoveryHandler handles magic link account recovery confirmation
func (h *AuthHandler) ConfirmAccountRecoveryHandler(ctx context.Context, input *ConfirmAccountRecoveryRequest) (*ConfirmAccountRecoveryResponse, error) {
	resp := &ConfirmAccountRecoveryResponse{}
	requestID := logger.GetRequestID(ctx)
	resp.Body.RequestID = requestID

	// Validate token presence
	if input.Body.Token == "" {
		logger.AuthWarn(ctx, "confirm_recovery_no_token")
		resp.Body.Success = false
		resp.Body.Message = "Recovery token is required"
		resp.Body.ErrorCode = autherrors.CodeValidationFailed
		return resp, nil
	}

	// Validate the recovery token
	claims, err := h.jwtService.ValidateAccountRecoveryToken(input.Body.Token)
	if err != nil {
		logger.AuthWarn(ctx, "confirm_recovery_invalid_token",
			"error", err.Error(),
		)
		resp.Body.Success = false
		resp.Body.Message = "Invalid or expired recovery token. Please request a new one."
		resp.Body.ErrorCode = "INVALID_TOKEN"
		return resp, nil
	}

	// Get the user (including deleted)
	user, err := h.userService.GetUserByEmailIncludingDeleted(claims.Email)
	if err != nil || user == nil {
		logger.AuthError(ctx, "confirm_recovery_user_not_found", err,
			"user_id", claims.UserID,
		)
		resp.Body.Success = false
		resp.Body.Message = "User not found"
		resp.Body.ErrorCode = autherrors.CodeUnauthorized
		return resp, nil
	}

	// Verify user ID matches
	if user.ID != claims.UserID {
		logger.AuthWarn(ctx, "confirm_recovery_user_mismatch",
			"token_user_id", claims.UserID,
			"actual_user_id", user.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = "Invalid recovery token"
		resp.Body.ErrorCode = "INVALID_TOKEN"
		return resp, nil
	}

	// Check if account is still recoverable
	if user.IsActive {
		logger.AuthDebug(ctx, "confirm_recovery_already_active",
			"user_id", user.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = "This account is already active"
		resp.Body.ErrorCode = "ACCOUNT_ACTIVE"
		return resp, nil
	}

	if !h.userService.IsAccountRecoverable(user) {
		logger.AuthWarn(ctx, "confirm_recovery_expired",
			"user_id", user.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = "This account can no longer be recovered. The 30-day recovery period has expired."
		resp.Body.ErrorCode = "ACCOUNT_NOT_RECOVERABLE"
		return resp, nil
	}

	// Restore the account.
	// Fail-closed: the token + user ID match + recovery eligibility have all
	// been confirmed by this point, so a RestoreAccount failure is an
	// unexpected backend defect rather than a UX condition. Surfacing it as
	// HTTP 200 + SERVICE_UNAVAILABLE hides the incident from monitoring;
	// propagating a 5xx keeps the response body byte-identical and forces
	// on-call visibility. The intentional UX shapes above (INVALID_TOKEN,
	// UNAUTHORIZED, ACCOUNT_ACTIVE, ACCOUNT_NOT_RECOVERABLE) intentionally
	// stay HTTP 200 with structured ErrorCode so the frontend can render the
	// corresponding form state.
	if err := h.userService.RestoreAccount(user.ID); err != nil {
		authErr := autherrors.ErrServiceUnavailable("confirm_recovery_restore", err)
		logger.AuthError(ctx, "confirm_recovery_restore_failed", err,
			"user_id", user.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr
	}

	// Fetch the restored user.
	// Fail-closed: same rationale as the RestoreAccount branch above — a
	// post-restore lookup failure is a service-layer defect, not a UX
	// condition.
	restoredUser, err := h.userService.GetUserByID(user.ID)
	if err != nil {
		authErr := autherrors.ErrServiceUnavailable("confirm_recovery_fetch", err)
		logger.AuthError(ctx, "confirm_recovery_fetch_failed", err,
			"user_id", user.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr
	}

	// Generate JWT token and log user in.
	// Fail-closed: same rationale as the RestoreAccount / fetch branches
	// above — a JWT-service outage at this stage is a backend failure, not a
	// UX condition.
	token, err := h.jwtService.CreateToken(restoredUser)
	if err != nil {
		authErr := autherrors.ErrServiceUnavailable("confirm_recovery_token", err)
		logger.AuthError(ctx, "confirm_recovery_token_failed", err,
			"user_id", user.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr
	}

	resp.SetCookie = h.config.NewSessionCookie(token)

	logger.AuthInfo(ctx, "confirm_recovery_success",
		"user_id", user.ID,
		"email_hash", logger.HashEmail(claims.Email),
	)

	resp.Body.Success = true
	resp.Body.Message = "Account recovered successfully. Welcome back!"
	resp.Body.User = restoredUser

	return resp, nil
}

// GenerateCLITokenResponse represents the response for CLI token generation
type GenerateCLITokenResponse struct {
	Body struct {
		Success   bool   `json:"success" example:"true" doc:"Success status"`
		Token     string `json:"token,omitempty" doc:"CLI authentication token"`
		ExpiresIn int    `json:"expires_in,omitempty" example:"5184000" doc:"Token expiry in seconds: the configured session lifetime"`
		Message   string `json:"message" example:"CLI token generated" doc:"Response message"`
		ErrorCode string `json:"error_code,omitempty" example:"UNAUTHORIZED" doc:"Error code for programmatic handling"`
		RequestID string `json:"request_id,omitempty" doc:"Request ID for debugging"`
	}
}

// GenerateCLITokenHandler generates a token for CLI authentication
// This allows users to copy a token from the web UI and paste it into the CLI
func (h *AuthHandler) GenerateCLITokenHandler(ctx context.Context, input *struct{}) (*GenerateCLITokenResponse, error) {
	resp := &GenerateCLITokenResponse{}
	requestID := logger.GetRequestID(ctx)
	resp.Body.RequestID = requestID

	// Get authenticated user from context. HumaAdminMiddleware on the rc.Admin
	// route group already enforces JWT + IsAdmin upstream, so by the time we
	// run here we know the user is a non-nil admin. The nil check stays as a
	// belt-and-suspenders against a future wiring bug rather than a 500.
	contextUser := middleware.GetUserFromContext(ctx)
	if contextUser == nil {
		logger.AuthWarn(ctx, "generate_cli_token_no_user")
		resp.Body.Success = false
		resp.Body.Message = "User not found in context"
		resp.Body.ErrorCode = autherrors.CodeUnauthorized
		return resp, nil
	}

	// The minted token is a session credential that leaves the browser for a
	// terminal, where it lasts the whole session lifetime unless the account's
	// sessions are revoked (sign out everywhere else, a password reset). A
	// session that cannot be shown to be recently authenticated does not get
	// to make one.
	if err := middleware.RequireRecentSessionAuth(ctx, "generate_cli_token"); err != nil {
		return nil, err
	}

	logger.AuthDebug(ctx, "generate_cli_token_attempt",
		"user_id", contextUser.ID,
	)

	// Generate a fresh JWT token for CLI use, expiring after the configured
	// session lifetime. This mints a session from a credential the caller
	// already holds rather than from a factor, so it carries that credential's
	// authentication time forward. The gate above means that time is present
	// and recent, so the CLI token ages out of the re-authentication window
	// when the session that asked for it would have.
	//
	// Fail-closed: a JWT-service outage here is an unexpected backend failure,
	// not a UX condition. Surfacing it as HTTP 200 + SERVICE_UNAVAILABLE hides
	// the incident from monitoring; propagating a 5xx keeps the response body
	// byte-identical with the prior path and forces on-call visibility.
	token, err := h.jwtService.RenewSessionToken(contextUser, middleware.GetSessionAuthTimeFromContext(ctx))
	if err != nil {
		authErr := autherrors.ErrServiceUnavailable("generate_cli_token", err)
		logger.AuthError(ctx, "generate_cli_token_failed", err,
			"user_id", contextUser.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, authErr
	}

	logger.AuthInfo(ctx, "generate_cli_token_success",
		"user_id", contextUser.ID,
	)

	resp.Body.Success = true
	resp.Body.Token = token
	resp.Body.ExpiresIn = h.config.JWT.SessionLifetimeSeconds()
	resp.Body.Message = "CLI token generated successfully."

	return resp, nil
}

// --- Update Profile Identity ---

// UpdateProfileRequest represents the request for updating profile identity fields.
type UpdateProfileRequest struct {
	Body struct {
		Username    *string `json:"username,omitempty" required:"false" doc:"Username (3-30 chars, alphanumeric, underscores, hyphens)"`
		DisplayName *string `json:"display_name,omitempty" required:"false" doc:"Display name shown on the public profile and attributions (max 100 chars)"`
		FirstName   *string `json:"first_name,omitempty" required:"false" doc:"First name"`
		LastName    *string `json:"last_name,omitempty" required:"false" doc:"Last name"`
		Location    *string `json:"location,omitempty" required:"false" doc:"Free-text location shown on the public profile (e.g. City, state; max 100 chars)"`
		Bio         *string `json:"bio,omitempty" required:"false" doc:"Short bio (max 500 chars)"`
		NavMode     *string `json:"nav_mode,omitempty" required:"false" enum:"top,side" doc:"Global nav chrome preference: 'top' (top bar) or 'side' (left sidebar)"`
	}
}

// UpdateProfileResponse represents the response for updating profile identity fields.
type UpdateProfileResponse struct {
	Body struct {
		Success   bool        `json:"success"`
		User      *authm.User `json:"user,omitempty"`
		Message   string      `json:"message"`
		ErrorCode string      `json:"error_code,omitempty"`
		RequestID string      `json:"request_id,omitempty"`
	}
}

// UpdateProfileHandler handles PATCH /auth/profile — updates identity fields
// (username, display name, location, bio; first/last name remain accepted for
// legacy callers — registration still sets them and the resolver falls back to
// them, but the profile form edits display_name only as of PSY-1063).
func (h *AuthHandler) UpdateProfileHandler(ctx context.Context, req *UpdateProfileRequest) (*UpdateProfileResponse, error) {
	resp := &UpdateProfileResponse{}
	requestID := logger.GetRequestID(ctx)
	resp.Body.RequestID = requestID

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		resp.Body.Success = false
		resp.Body.Message = "Authentication required"
		resp.Body.ErrorCode = autherrors.CodeUnauthorized
		return resp, nil
	}

	updates := map[string]any{}

	if req.Body.Username != nil {
		username := strings.TrimSpace(*req.Body.Username)
		if len(username) < 3 || len(username) > 30 {
			resp.Body.Success = false
			resp.Body.Message = "Username must be between 3 and 30 characters"
			resp.Body.ErrorCode = autherrors.CodeValidationFailed
			return resp, nil
		}
		// Only allow alphanumeric, underscores, and hyphens
		for _, c := range username {
			allowed := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
			if !allowed {
				resp.Body.Success = false
				resp.Body.Message = "Username may only contain letters, numbers, underscores, and hyphens"
				resp.Body.ErrorCode = autherrors.CodeValidationFailed
				return resp, nil
			}
		}
		updates["username"] = username
	}

	// display_name, first_name and last_name all feed the attribution and
	// notification chains, so the three share one guard here.
	//
	// The other handlers that write these columns from a REQUEST BODY are
	// RegisterHandler and the Apple callback, and both call the same helper.
	//
	// KNOWN GAP, tracked separately: the goth OAuth callback also writes
	// first_name/last_name, straight from the provider
	// (services/user/user.go), and is guarded by nothing. It is a redirect
	// flow with no JSON error shape to refuse into, so the fix there is to
	// REPAIR the value (trim, drop controls, truncate) rather than reject it,
	// which is a different contract from this one and not decided here. Until
	// then a provider name over the column width fails that signup at the
	// insert, and resolvePublicNameTiers still trims for exactly this reason.
	for _, field := range []struct {
		column string
		label  string
		value  *string
	}{
		{"display_name", "Display name", req.Body.DisplayName},
		{"first_name", "First name", req.Body.FirstName},
		{"last_name", "Last name", req.Body.LastName},
	} {
		if field.value == nil {
			continue
		}
		name, errMsg, ok := validateProfileName(field.label, *field.value)
		if !ok {
			resp.Body.Success = false
			resp.Body.Message = errMsg
			resp.Body.ErrorCode = autherrors.CodeValidationFailed
			return resp, nil
		}
		updates[field.column] = name
	}

	if req.Body.Location != nil {
		location := strings.TrimSpace(*req.Body.Location)
		// Shares the column width with the identity names, hence the shared
		// constant, but takes no control-character refusal (PSY-1416): it is
		// free-text "City, state", not geocoded, and not rendered into the
		// attribution or notification chains.
		if utf8.RuneCountInString(location) > maxProfileFieldRunes {
			resp.Body.Success = false
			resp.Body.Message = fmt.Sprintf("Location must be %d characters or fewer", maxProfileFieldRunes)
			resp.Body.ErrorCode = autherrors.CodeValidationFailed
			return resp, nil
		}
		updates["location"] = location
	}

	if req.Body.Bio != nil {
		bio := strings.TrimSpace(*req.Body.Bio)
		// RUNES, not bytes. The column is TEXT, so there is no width to
		// protect: the bound exists to match the /profile form's
		// maxLength=500, and that attribute counts UTF-16 code units. Counting
		// bytes here refused a 200-character Japanese bio that the form had
		// just accepted, with a message that said "500 characters".
		if utf8.RuneCountInString(bio) > maxBioRunes {
			resp.Body.Success = false
			resp.Body.Message = fmt.Sprintf("Bio must be %d characters or fewer", maxBioRunes)
			resp.Body.ErrorCode = autherrors.CodeValidationFailed
			return resp, nil
		}
		updates["bio"] = bio
	}

	if req.Body.NavMode != nil {
		navMode := strings.TrimSpace(*req.Body.NavMode)
		// Allowlist the two known modes — the column carries a matching CHECK
		// constraint, but rejecting here returns a clean 400 instead of a 500
		// from the DB constraint, and keeps the contract self-documenting.
		if navMode != authm.NavModeTop && navMode != authm.NavModeSide {
			resp.Body.Success = false
			resp.Body.Message = "Nav mode must be 'top' or 'side'"
			resp.Body.ErrorCode = autherrors.CodeValidationFailed
			return resp, nil
		}
		updates["nav_mode"] = navMode
	}

	if len(updates) == 0 {
		resp.Body.Success = false
		resp.Body.Message = "No fields to update"
		resp.Body.ErrorCode = autherrors.CodeValidationFailed
		return resp, nil
	}

	updatedUser, err := h.userService.UpdateUser(user.ID, updates)
	if err != nil {
		logger.FromContext(ctx).Error("update_profile_failed",
			"user_id", user.ID,
			"error", err.Error(),
			"request_id", requestID,
		)
		// Username unique-constraint violation surfaces as a typed
		// CodeUsernameTaken from the user service (the driver-string match
		// lives there now, isolated to the DB boundary).
		var authErr *autherrors.AuthError
		if errors.As(err, &authErr) {
			switch authErr.Code {
			case autherrors.CodeUsernameTaken:
				resp.Body.Success = false
				resp.Body.Message = authErr.UserMessage()
				resp.Body.ErrorCode = autherrors.CodeValidationFailed
				return resp, nil
			default:
				// Fail-closed: any AuthError code without an explicit handler
				// case is treated as "we don't know what went wrong" and
				// propagates as 5xx. Adding a new AuthError code that SHOULD
				// be 4xx-shaped requires an explicit case here — code review
				// forces a UX decision per code instead of accepting a silent
				// SERVICE_UNAVAILABLE downgrade.
				logger.AuthError(ctx, "update_profile_unhandled_authcode", err,
					"user_id", user.ID,
					"auth_code", string(authErr.Code),
				)
				resp.Body.Success = false
				resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
				resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
				// Wrapped so the response is a 5xx: an AuthError answers with
				// its code's status, and a code this switch does not handle
				// may map to a 4xx.
				return resp, autherrors.ErrServiceUnavailable("update_profile_unhandled_authcode", authErr)
			}
		}
		// Outer fallback: err is NOT an AuthError. Genuine "unexpected error"
		// territory — config failures, raw DB errors, or any service path that
		// has not been promoted to a typed AuthError. Fail-closed with a
		// generic message so we do not leak which internal step failed, and
		// surface a 5xx so the client retries.
		resp.Body.Success = false
		resp.Body.Message = autherrors.ToExternalMessage(autherrors.CodeServiceUnavailable)
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, autherrors.ErrServiceUnavailable("update_profile", err)
	}

	logger.FromContext(ctx).Info("profile_updated",
		"user_id", user.ID,
		"request_id", requestID,
	)

	resp.Body.Success = true
	resp.Body.User = updatedUser
	resp.Body.Message = "Profile updated"
	return resp, nil
}
