package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"psychic-homily-backend/internal/config"
	autherrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/logger"
	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/signupsteps"
)

// AppleAuthHandler handles Sign in with Apple authentication
type AppleAuthHandler struct {
	appleAuthService contracts.AppleAuthServiceInterface
	discordService   contracts.DiscordServiceInterface
	config           *config.Config
	signupStepCounts
}

// NewAppleAuthHandler creates a new Apple auth handler
func NewAppleAuthHandler(appleAuthService contracts.AppleAuthServiceInterface, discordService contracts.DiscordServiceInterface, cfg *config.Config) *AppleAuthHandler {
	return &AppleAuthHandler{
		appleAuthService: appleAuthService,
		discordService:   discordService,
		config:           cfg,
	}
}

// AppleCallbackRequest represents the Sign in with Apple callback request.
//
// The consent fields are optional in the schema because a callback for an
// Apple identity that already has an account never reads them. A callback that
// would create an account is refused without them, before anything is written.
// A field that is sent must still have its schema type on every callback: the
// body is validated before the handler knows whether the identity is new.
type AppleCallbackRequest struct {
	Body struct {
		IdentityToken  string  `json:"identity_token" doc:"Apple identity token (JWT)"`
		FirstName      *string `json:"first_name,omitempty" doc:"User's first name (only provided on first sign-in)"`
		LastName       *string `json:"last_name,omitempty" doc:"User's last name (only provided on first sign-in)"`
		TermsAccepted  bool    `json:"terms_accepted,omitempty" doc:"Whether the user accepted the Terms of Service and Privacy Policy. Required to create an account; a callback that would create one without it is refused with TERMS_ACCEPTANCE_REQUIRED. Not read for an Apple identity that already has an account, though, like every consent field, it must match its schema type when sent."`
		TermsVersion   string  `json:"terms_version,omitempty" doc:"Accepted Terms of Service version. Required to create an account: the current one, or the previous one while a grace window is open (both published at GET /legal/versions); anything else is refused with TERMS_ACCEPTANCE_REQUIRED."`
		PrivacyVersion string  `json:"privacy_version,omitempty" doc:"Accepted Privacy Policy version. Required to create an account: the current one, or the previous one while a grace window is open (both published at GET /legal/versions); anything else is refused with TERMS_ACCEPTANCE_REQUIRED."`
		AgeConfirmed   bool    `json:"age_confirmed,omitempty" doc:"Whether the user confirmed they meet the minimum age. Required to create an account; without it the callback is refused with AGE_CONFIRMATION_REQUIRED."`
		MinAgeAttested int     `json:"min_age_attested,omitempty" doc:"Minimum age the user attested to. Required to create an account; below the minimum the callback is refused with AGE_CONFIRMATION_REQUIRED."`
	}
}

// AppleCallbackResponse represents the Sign in with Apple callback response
type AppleCallbackResponse struct {
	SetCookie http.Cookie `header:"Set-Cookie" doc:"Authentication cookie"`
	Body      struct {
		Success   bool        `json:"success" example:"true" doc:"Success status"`
		Message   string      `json:"message" example:"Login successful" doc:"Response message"`
		Token     string      `json:"token,omitempty" doc:"JWT token for non-cookie clients"`
		User      *authm.User `json:"user,omitempty" doc:"User information"`
		ErrorCode string      `json:"error_code,omitempty" doc:"Error code for programmatic handling"`
		RequestID string      `json:"request_id,omitempty" doc:"Request ID for debugging"`
	}
}

// AppleCallbackHandler handles POST /auth/apple/callback
func (h *AppleAuthHandler) AppleCallbackHandler(ctx context.Context, input *AppleCallbackRequest) (*AppleCallbackResponse, error) {
	resp := &AppleCallbackResponse{}
	requestID := logger.GetRequestID(ctx)
	resp.Body.RequestID = requestID

	logger.AuthDebug(ctx, "apple_auth_attempt")

	// Validate identity token presence
	if input.Body.IdentityToken == "" {
		logger.AuthWarn(ctx, "apple_auth_missing_token")
		resp.Body.Success = false
		resp.Body.Message = "Identity token is required"
		resp.Body.ErrorCode = autherrors.CodeValidationFailed
		return resp, nil
	}

	// Names are request-body fields, not identity-token claims: the token
	// authenticates the Apple account but says nothing about the names, so they
	// are caller-controlled and take the same guard as the other request-body
	// handlers that write these columns (RegisterHandler, UpdateProfileHandler).
	//
	// A refused name is DROPPED, not turned into an error, which is where this
	// diverges from those two. Apple sends a name only on the first authorization,
	// so a client that resends a cached name on later callbacks would otherwise be
	// refused over it, and FindOrCreateAppleUser ignores both names entirely once
	// the Apple account is known. Refusing would therefore fail an authentication
	// over a field the request was going to discard. Dropping keeps the column
	// clean, which is the property the guard is for, without making a cosmetic
	// field able to block sign-in. firstName/lastName already default to "" when
	// Apple omits them, so a dropped name is a shape the create path handles.
	//
	// The server keeps no name from a callback that creates no account: a name
	// sent with a refused sign-up reaches the account only if the client sends it
	// again on the callback that creates it.
	firstName := ""
	lastName := ""
	if input.Body.FirstName != nil {
		if name, errMsg, ok := validateProfileName("First name", *input.Body.FirstName); ok {
			firstName = name
		} else {
			logger.AuthWarn(ctx, "apple_auth_name_dropped", "field", "first_name", "error", errMsg)
		}
	}
	if input.Body.LastName != nil {
		if name, errMsg, ok := validateProfileName("Last name", *input.Body.LastName); ok {
			lastName = name
		} else {
			logger.AuthWarn(ctx, "apple_auth_name_dropped", "field", "last_name", "error", errMsg)
		}
	}

	// Validate the Apple identity token
	claims, err := h.appleAuthService.ValidateIdentityToken(ctx, input.Body.IdentityToken)
	if err != nil {
		attrs := []any{"error", err.Error()}
		var notFound *contracts.AppleKeyNotFoundError
		if errors.As(err, &notFound) {
			attrs = append(attrs, "kid", appleKeyIDForLog(notFound.KeyID))
		}
		logger.AuthWarn(ctx, "apple_auth_token_invalid", attrs...)
		resp.Body.Success = false
		resp.Body.Message = "Invalid Apple identity token"
		resp.Body.ErrorCode = autherrors.CodeTokenInvalid
		return resp, nil
	}

	logger.AuthDebug(ctx, "apple_auth_token_validated",
		"apple_sub", claims.Subject,
		"has_email", claims.Email != "",
	)

	// The service reads the consent only when this callback would create an
	// account, and refuses that creation when the consent does not name
	// versions legal.AcceptedVersions takes, with the minimum age attested.
	// AcceptedAt stays zero: the consent is given in this request, and the
	// account records a zero acceptance time as the moment it is created.
	consent := &contracts.OAuthSignupConsent{
		TermsAccepted:  input.Body.TermsAccepted,
		TermsVersion:   input.Body.TermsVersion,
		PrivacyVersion: input.Body.PrivacyVersion,
		AgeConfirmed:   input.Body.AgeConfirmed,
		MinAgeAttested: input.Body.MinAgeAttested,
	}
	user, created, err := h.appleAuthService.FindOrCreateAppleUser(claims, firstName, lastName, consent)
	if err != nil {
		resp.Body.Success = false
		// A refusal keeps its own code and copy; only a fault reports as one.
		if refusal, ok := refusalWithOwnCopy(err); ok {
			if refusedForConsent(refusal) {
				h.signupSteps.Count(signupsteps.StepStarted, signupsteps.SourceUnknown)
			}
			logger.AuthWarn(ctx, "apple_auth_refused", "error_code", refusal.Code)
			resp.Body.Message = refusal.UserMessage()
			resp.Body.ErrorCode = refusal.Code
			return resp, nil
		}
		logger.AuthError(ctx, "apple_auth_user_create_failed", err)
		resp.Body.Message = "Failed to process Apple sign-in"
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, nil
	}

	// One callback serves sign-in and sign-up, so a sign-up counts as started
	// only once the identity turns out to need an account: here, or above when
	// the callback lacked the consent an account needs. The caller is a native
	// client with no page to name.
	if created {
		h.signupSteps.Count(signupsteps.StepStarted, signupsteps.SourceUnknown)
		h.signupSteps.CountCreated(signupsteps.SourceUnknown, user.EmailVerified)
	}

	// Generate JWT
	token, err := h.appleAuthService.GenerateToken(user)
	if err != nil {
		logger.AuthError(ctx, "apple_auth_token_generation_failed", err,
			"user_id", user.ID,
		)
		resp.Body.Success = false
		resp.Body.Message = "Failed to generate authentication token"
		resp.Body.ErrorCode = autherrors.CodeServiceUnavailable
		return resp, nil
	}

	// Set cookie (for web clients)
	resp.SetCookie = h.config.NewSessionCookie(token)

	logger.AuthInfo(ctx, "apple_auth_success",
		"user_id", user.ID,
	)

	// Notify Discord for new users (check if user was just created by checking created_at)
	if time.Since(user.CreatedAt) < 10*time.Second {
		h.discordService.NotifyNewUser(user.ID)
	}

	resp.Body.Success = true
	resp.Body.Message = "Login successful"
	resp.Body.Token = token
	resp.Body.User = user

	return resp, nil
}

// refusedForConsent reports whether refusal is one
// FindOrCreateAppleUser gives only when it would otherwise create an account.
func refusedForConsent(refusal *autherrors.AuthError) bool {
	return refusal.Code == autherrors.CodeTermsAcceptanceRequired ||
		refusal.Code == autherrors.CodeAgeConfirmationRequired
}

// appleKeyIDLogRunes is how many runes of a caller's key id a log record
// carries: room for a real key id, and a bound on a made-up one.
const appleKeyIDLogRunes = 16

// appleKeyIDForLog is kid as a log record carries it: its first
// appleKeyIDLogRunes runes, each one outside ASCII letters, digits, '-', '_'
// and '.' replaced by '?', followed by "..." when kid is longer.
func appleKeyIDForLog(kid string) string {
	var b strings.Builder
	runes := 0
	for _, r := range kid {
		if runes == appleKeyIDLogRunes {
			b.WriteString("...")
			break
		}
		runes++
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('?')
		}
	}
	return b.String()
}
