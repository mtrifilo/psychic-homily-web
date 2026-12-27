package auth

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	apperrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/logger"
	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

const (
	appleIssuer  = "https://appleid.apple.com"
	appleKeysURL = "https://appleid.apple.com/auth/keys"

	// appleKeysTTL is how long a fetched key set answers lookups before the
	// next lookup refreshes it.
	appleKeysTTL = 24 * time.Hour

	// appleKeysFetchTimeout bounds one whole key-set exchange: connect,
	// response headers and body.
	appleKeysFetchTimeout = 5 * time.Second

	// appleKeysForcedRefreshCooldown is the minimum spacing between refreshes
	// forced by a key id the fresh cached set does not hold. The key id comes
	// from the unverified token header, so this spacing is what keeps a caller
	// from driving one fetch per request.
	appleKeysForcedRefreshCooldown = time.Minute

	// appleKeysFailureBackoff is how long after a failed fetch no fetch starts
	// on any path, cold, expired or forced; lookups that would fetch inside it
	// get that failure instead. A successful fetch clears it.
	appleKeysFailureBackoff = 10 * time.Second

	// appleKeysFailureLogInterval is the minimum spacing between two logged
	// key-set fetch failures.
	appleKeysFailureLogInterval = time.Minute

	// appleKeysMaxBodyBytes is the largest key-set body a fetch accepts; a
	// larger one fails the fetch without being read past this size.
	appleKeysMaxBodyBytes = 64 << 10

	// appleKeysMinModulusBits is the shortest modulus a key-set entry may have
	// to be kept, so a set holding only shorter moduli fails the fetch instead
	// of replacing the cached set.
	appleKeysMinModulusBits = 2048

	// appleKeysDropSampleKids is how many key ids of dropped entries one
	// fetch's drop warning carries.
	appleKeysDropSampleKids = 3

	// appleKeysDropKidLogRunes is how many runes of a dropped entry's key id
	// the drop warning carries: room for a real key id, and a bound on a
	// made-up one.
	appleKeysDropKidLogRunes = 64
)

// appleKeysHTTPClient serves every key-set fetch of a service whose
// keysHTTPClient is nil.
var appleKeysHTTPClient = &http.Client{Timeout: appleKeysFetchTimeout}

// AppleAuthService handles Sign in with Apple authentication
type AppleAuthService struct {
	db         *gorm.DB
	config     *config.Config
	jwtService *JWTService

	// Cached Apple public keys. keysMu guards every field in this group.
	keysMu    sync.Mutex
	keys      map[string]*rsa.PublicKey
	keysExpAt time.Time
	// keysFetch is the key-set fetch in progress, nil when none is.
	keysFetch *appleKeysFetch
	// lastForcedRefreshAt is when the latest refresh forced by an unknown key
	// id started.
	lastForcedRefreshAt time.Time
	// lastFetchErr is the error of the latest fetch when it failed, nil when
	// it succeeded; lastFetchErrAt is when the latest failed fetch finished.
	lastFetchErr   error
	lastFetchErrAt time.Time
	// lastFetchFailureLogAt is when a fetch failure was last logged.
	lastFetchFailureLogAt time.Time

	// Test overrides. Each zero value selects the production behavior.
	fetchAppleKeysFromURL string           // replaces appleKeysURL
	keysHTTPClient        *http.Client     // replaces appleKeysHTTPClient
	keysNow               func() time.Time // replaces time.Now for the key cache
	keysLogger            *slog.Logger     // replaces logger.Default() for key-set fetch logs
}

// appleKeysFetch is one key-set fetch that concurrent lookups share. It runs
// on its own goroutine, so it outlives any caller that stops waiting. err is
// written before done closes and read only after it has.
type appleKeysFetch struct {
	done chan struct{}
	err  error
}

// NewAppleAuthService creates a new Apple auth service
func NewAppleAuthService(database *gorm.DB, cfg *config.Config, jwtService *JWTService) *AppleAuthService {
	if database == nil {
		database = db.GetDB()
	}
	return &AppleAuthService{
		db:         database,
		config:     cfg,
		jwtService: jwtService,
		keys:       make(map[string]*rsa.PublicKey),
	}
}

// appleJWKSet represents Apple's JWK set response
type appleJWKSet struct {
	Keys []appleJWK `json:"keys"`
}

type appleJWK struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// ValidateIdentityToken validates an Apple identity token and returns the
// claims. When ctx ends while the lookup waits on a key-set fetch, it returns
// ctx's error at once and the fetch runs on for any other caller. A key id the
// key set lacks fails with *contracts.AppleKeyNotFoundError wrapped. A token
// with no exp claim, or a null one, is refused. No error text carries the
// token or text taken from its header or claims.
func (s *AppleAuthService) ValidateIdentityToken(ctx context.Context, identityToken string) (*contracts.AppleIdentityTokenClaims, error) {
	// Parse the token header to get the key ID
	parser := jwt.NewParser(jwt.WithoutClaimsValidation())
	unverifiedToken, _, err := parser.ParseUnverified(identityToken, &contracts.AppleIdentityTokenClaims{})
	if err != nil {
		return nil, fmt.Errorf("failed to parse token header: %w", jwtFailureKind(err))
	}

	kid, ok := unverifiedToken.Header["kid"].(string)
	if !ok {
		return nil, fmt.Errorf("missing kid in token header")
	}

	// Get the Apple public key for this kid
	publicKey, err := s.getApplePublicKey(ctx, kid)
	if err != nil {
		return nil, fmt.Errorf("failed to get Apple public key: %w", err)
	}

	// Parse and validate the token with the public key
	claims := &contracts.AppleIdentityTokenClaims{}
	token, err := jwt.ParseWithClaims(identityToken, claims, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodRSA); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return publicKey, nil
	},
		jwt.WithIssuer(appleIssuer),
		jwt.WithAudience(s.config.Apple.BundleID),
		jwt.WithExpirationRequired(),
	)

	if err != nil {
		return nil, fmt.Errorf("invalid Apple identity token: %w", jwtFailureKind(err))
	}

	if !token.Valid {
		return nil, fmt.Errorf("apple identity token is not valid")
	}

	return claims, nil
}

// jwtFailureKinds are the sentinels jwt wraps into its parse and validation
// errors, the most specific first.
var jwtFailureKinds = []error{
	jwt.ErrTokenExpired,
	jwt.ErrTokenNotValidYet,
	jwt.ErrTokenUsedBeforeIssued,
	jwt.ErrTokenInvalidIssuer,
	jwt.ErrTokenInvalidAudience,
	jwt.ErrTokenInvalidSubject,
	jwt.ErrTokenInvalidId,
	jwt.ErrTokenRequiredClaimMissing,
	jwt.ErrTokenSignatureInvalid,
	jwt.ErrTokenMalformed,
	jwt.ErrTokenUnverifiable,
	jwt.ErrTokenInvalidClaims,
}

// errJWTUnclassified stands in for a jwt error that wraps none of
// jwtFailureKinds.
var errJWTUnclassified = errors.New("token refused")

// jwtFailureKind is the first of jwtFailureKinds that err wraps, without err's
// own text: jwt quotes a header or claim value that fails to decode into that
// text, and the keyfunc's error, which names the header's alg, is wrapped in
// it too.
func jwtFailureKind(err error) error {
	for _, kind := range jwtFailureKinds {
		if errors.Is(err, kind) {
			return kind
		}
	}
	return errJWTUnclassified
}

// FindOrCreateAppleUser finds or creates a user from Apple Sign In data.
// claims must already be verified; the caller is responsible for that.
//
// Returns a typed *apperrors.AuthError with CodeOAuthLinkRefused whenever the
// address already belongs to an account. There is no by-address link on any
// path: a matching address says who owns the mailbox, never who owns the
// account. That refusal is CodeAccountRecoverable instead when
// shared.AddressMatchIsRecoverable holds for the account and Apple's
// email_verified claim. Returns shared.ClosedAccountRefusal
// (CodeAccountRecoverable or CodeAccountInactive) when the Apple identity
// resolves to an account that may not sign in (authm.User.CanSignIn), and the
// refusal of shared.ValidateProviderEmailClaim before any query. Callers that
// render a refusal differently from a fault must discriminate on the code.
//
// A created account carries email_verified from the token's own claim, so an
// address Apple will not vouch for produces an unverified account.
//
// consent is read only on the creation branch, after both refusals above: an
// Apple identity that already has an account signs in whatever consent
// carries. A creation whose consent fails shared.ValidateOAuthSignupConsent
// returns that refusal before any write, so no user and no oauth_accounts row
// exist without the terms, privacy and age record the consent carries.
//
// The bool is true only when this call inserted the account.
func (s *AppleAuthService) FindOrCreateAppleUser(claims *contracts.AppleIdentityTokenClaims, firstName, lastName string, consent *contracts.OAuthSignupConsent) (*authm.User, bool, error) {
	appleUserID := claims.Subject

	// The subject is the identity this whole function resolves on, and
	// provider_user_id permits the empty string. Without this, a token with no
	// subject would match any row stored with an empty one and sign in as its
	// owner, ahead of every check below.
	if appleUserID == "" {
		return nil, false, fmt.Errorf("apple identity token has no subject")
	}

	if err := shared.ValidateProviderEmailClaim("apple", claims.Email); err != nil {
		return nil, false, err
	}

	// Look for existing OAuth account with provider=apple
	var oauthAccount authm.OAuthAccount
	result := s.db.
		Where("provider = ? AND provider_user_id = ?", "apple", appleUserID).
		First(&oauthAccount)

	if result.Error == nil {
		// Existing Apple user — fetch and return
		var user authm.User
		if err := s.db.Preload("OAuthAccounts").Preload("Preferences").First(&user, oauthAccount.UserID).Error; err != nil {
			return nil, false, fmt.Errorf("failed to get user: %w", err)
		}
		if !user.CanSignIn() {
			refusal := shared.ClosedAccountRefusal(&user)
			logger.Default().Warn("oauth_signin_refused_account_inactive",
				"provider", "apple",
				"user_id", user.ID,
				"code", refusal.Code)
			return nil, false, refusal
		}
		return &user, false, nil
	}

	if !errors.Is(result.Error, gorm.ErrRecordNotFound) {
		return nil, false, fmt.Errorf("database error: %w", result.Error)
	}

	// No existing Apple account. Check if a user exists with the same email.
	if claims.Email != "" {
		var existingUser authm.User
		err := s.db.Where(authm.EmailIdentityWhere, claims.Email).First(&existingUser).Error
		switch {
		case err == nil:
			// No by-address link, for the reason the goth path states: a
			// matching address says who owns the mailbox, never who owns the
			// account. Apple's refusal is its own, because Apple has no link
			// path to send anyone to: its callback is a native-token POST, not
			// the goth handshake /auth/link/{provider} drives, so there is no
			// Apple control in Settings to name. A recoverable deleted account
			// is the exception, for the reasons
			// shared.AddressMatchIsRecoverable states.
			if shared.AddressMatchIsRecoverable(&existingUser, claims.IsEmailVerified()) {
				logger.Default().Warn("oauth_signin_refused_account_recoverable",
					"provider", "apple",
					"user_id", existingUser.ID)
				return nil, false, apperrors.ErrAccountRecoverable()
			}
			logger.Default().Warn("oauth_signin_refused_address_belongs_to_account",
				"provider", "apple",
				"email_hash", logger.HashEmail(claims.Email))
			return nil, false, apperrors.ErrAppleSignInRefused(claims.Email)
		case !errors.Is(err, gorm.ErrRecordNotFound):
			// A failed lookup is not proof that no account holds the address,
			// so it must not fall through to creating one.
			return nil, false, fmt.Errorf("database error: %w", err)
		}
	}

	acceptance, err := shared.ValidateOAuthSignupConsent(consent)
	if err != nil {
		return nil, false, err
	}
	user, err := s.createAppleUser(appleUserID, claims.Email, firstName, lastName, claims.IsEmailVerified(), acceptance)
	if err != nil {
		return nil, false, err
	}
	return user, true, nil
}

// GenerateToken creates a JWT for the user
func (s *AppleAuthService) GenerateToken(user *authm.User) (string, error) {
	return s.jwtService.CreateToken(user)
}

// createAppleUser creates a new user from Apple Sign In data, recording
// acceptance as its terms, privacy and age record.
func (s *AppleAuthService) createAppleUser(appleUserID, email, firstName, lastName string, emailVerified bool, acceptance contracts.LegalAcceptance) (*authm.User, error) {
	tx := s.db.Begin()
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	user := &authm.User{
		FirstName: &firstName,
		LastName:  &lastName,
		IsActive:  true,
		// The column carries what the identity token asserted. An account
		// created from an address Apple would not vouch for stays unverified,
		// which closes every capability gated on the flag until this system's
		// own verification email opens them.
		EmailVerified: emailVerified,
	}
	if email != "" {
		user.Email = &email
	}
	shared.StampLegalAcceptance(user, acceptance)

	if err := tx.Create(user).Error; err != nil {
		tx.Rollback()
		if dup := shared.UserExistsIfDuplicate(email, err); dup != nil {
			return nil, dup
		}
		return nil, fmt.Errorf("failed to create user: %w", err)
	}

	oauthAccount := &authm.OAuthAccount{
		UserID:         user.ID,
		Provider:       "apple",
		ProviderUserID: appleUserID,
	}
	if email != "" {
		oauthAccount.ProviderEmail = &email
	}

	if err := tx.Create(oauthAccount).Error; err != nil {
		tx.Rollback()
		return nil, fmt.Errorf("failed to create OAuth account: %w", err)
	}

	preferences := &authm.UserPreferences{
		UserID: user.ID,
	}
	if err := tx.Create(preferences).Error; err != nil {
		tx.Rollback()
		return nil, fmt.Errorf("failed to create user preferences: %w", err)
	}

	if err := tx.Commit().Error; err != nil {
		return nil, fmt.Errorf("failed to commit transaction: %w", err)
	}

	// Reload with relationships
	var createdUser authm.User
	if err := s.db.Preload("OAuthAccounts").Preload("Preferences").First(&createdUser, user.ID).Error; err != nil {
		return nil, fmt.Errorf("failed to reload user: %w", err)
	}

	return &createdUser, nil
}

// getApplePublicKey returns the key for kid, refreshing the cached set when it
// is stale or lacks kid. Each call starts or joins at most one fetch: a call
// that arrives while a fetch runs waits for that fetch instead of starting
// another. A call that would start a fetch inside appleKeysFailureBackoff of a
// failed one fails with that failure instead. A refresh for a kid the fresh set
// lacks starts at most once per appleKeysForcedRefreshCooldown; inside that
// window such a lookup joins a fetch already in flight and otherwise fails
// without starting one. A failed fetch leaves the cached set and its expiry as
// they were. A call that misses the cache with ctx already ended returns ctx's
// error without starting or joining a fetch. A call whose ctx ends while it
// waits returns ctx's error; the fetch it started or joined still completes and
// publishes its outcome.
func (s *AppleAuthService) getApplePublicKey(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	s.keysMu.Lock()
	now := s.keysClock()
	fresh := now.Before(s.keysExpAt)
	if key, ok := s.keys[kid]; ok && fresh {
		s.keysMu.Unlock()
		return key, nil
	}
	if err := ctx.Err(); err != nil {
		s.keysMu.Unlock()
		return nil, err
	}

	fetch := s.keysFetch
	starter := fetch == nil
	if starter && s.lastFetchErr != nil && now.Sub(s.lastFetchErrAt) < appleKeysFailureBackoff {
		err := s.lastFetchErr
		s.keysMu.Unlock()
		return nil, fmt.Errorf("%w (backing off after a failed fetch, not fetched)", err)
	}
	if starter && fresh && now.Sub(s.lastForcedRefreshAt) < appleKeysForcedRefreshCooldown {
		s.keysMu.Unlock()
		return nil, fmt.Errorf("%w (refresh cooling down, not fetched)", &contracts.AppleKeyNotFoundError{KeyID: kid})
	}
	if starter {
		if fresh {
			s.lastForcedRefreshAt = now
		}
		fetch = &appleKeysFetch{done: make(chan struct{})}
		s.keysFetch = fetch
	}
	s.keysMu.Unlock()

	if starter {
		shared.GoSafe(context.Background(), "apple_keys_fetch", func() { s.runAppleKeysFetch(fetch) })
	}
	select {
	case <-fetch.done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	s.keysMu.Lock()
	defer s.keysMu.Unlock()
	if key, ok := s.keys[kid]; ok && s.keysClock().Before(s.keysExpAt) {
		return key, nil
	}
	if fetch.err != nil {
		return nil, fetch.err
	}
	return nil, &contracts.AppleKeyNotFoundError{KeyID: kid}
}

// runAppleKeysFetch performs fetch and publishes its outcome. The publish is
// deferred so it also runs when the fetch panics: keysFetch never stays set
// and no waiter blocks on a fetch that has stopped. The panic itself goes on
// to the caller's recover.
func (s *AppleAuthService) runAppleKeysFetch(fetch *appleKeysFetch) {
	var keys map[string]*rsa.PublicKey
	err := errors.New("apple key fetch did not complete")
	defer func() {
		s.keysMu.Lock()
		now := s.keysClock()
		logFailure := false
		s.lastFetchErr = err
		if err == nil {
			s.keys = keys
			s.keysExpAt = now.Add(appleKeysTTL)
		} else {
			s.lastFetchErrAt = now
			if now.Sub(s.lastFetchFailureLogAt) >= appleKeysFailureLogInterval {
				s.lastFetchFailureLogAt = now
				logFailure = true
			}
		}
		fetch.err = err
		s.keysFetch = nil
		s.keysMu.Unlock()
		// The failure is logged before done closes, so a waiter that sees the
		// outcome also finds it logged.
		if logFailure {
			s.keysLog().Error("apple_keys_fetch_failed", "error", err.Error())
		}
		close(fetch.done)
	}()
	keys, err = s.fetchAppleKeys()
}

// fetchAppleKeys downloads Apple's JWK set and parses it into RSA public keys.
// Entries that cannot verify an RS256 signature are left out. A fetch that
// leaves any entry out logs one warning for all of them, whether or not a key
// survives; a fetch that leaves none out logs nothing.
func (s *AppleAuthService) fetchAppleKeys() (map[string]*rsa.PublicKey, error) {
	keysURL := appleKeysURL
	if s.fetchAppleKeysFromURL != "" {
		keysURL = s.fetchAppleKeysFromURL
	}
	resp, err := s.keysClient().Get(keysURL)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch Apple keys: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // deferred Close; nothing actionable on failure

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("apple keys endpoint returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, appleKeysMaxBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read Apple JWK set: %w", err)
	}
	if len(body) > appleKeysMaxBodyBytes {
		return nil, fmt.Errorf("apple JWK set exceeds %d bytes", appleKeysMaxBodyBytes)
	}

	var jwkSet appleJWKSet
	if err := json.Unmarshal(body, &jwkSet); err != nil {
		return nil, fmt.Errorf("failed to decode Apple JWK set: %w", err)
	}

	keys := make(map[string]*rsa.PublicKey)
	var drops appleKeysDrops
	for _, jwk := range jwkSet.Keys {
		key, reason := jwk.rs256PublicKey()
		if reason != appleJWKKept {
			drops.add(reason, jwk.Kid)
			continue
		}
		keys[jwk.Kid] = key
	}
	if drops.total > 0 {
		s.keysLog().Warn("apple_keys_entries_dropped",
			"dropped", drops.total,
			"dropped_decode", drops.decode,
			"dropped_type", drops.kind,
			"dropped_modulus", drops.modulus,
			"dropped_exponent", drops.exponent,
			"sample_kids", drops.sampleKids,
		)
	}

	// A set with no usable key would replace a working one and answer every
	// lookup with a miss, so it counts as a failed fetch.
	if len(keys) == 0 {
		return nil, errors.New("apple JWK set contained no RSA keys usable for RS256")
	}
	return keys, nil
}

// appleJWKDropReason is why a key-set entry is left out of the parsed set;
// its zero value, appleJWKKept, means the entry is kept.
type appleJWKDropReason int

const (
	appleJWKKept appleJWKDropReason = iota
	// appleJWKDropType: a kty other than RSA, a use other than "sig" or an
	// alg other than "RS256" (use and alg count only when present).
	appleJWKDropType
	// appleJWKDropDecode: a modulus or exponent that is not base64url.
	appleJWKDropDecode
	// appleJWKDropModulus: a modulus shorter than appleKeysMinModulusBits.
	appleJWKDropModulus
	// appleJWKDropExponent: an exponent outside the range crypto/rsa accepts.
	appleJWKDropExponent
)

// appleKeysDrops tallies the entries one fetch leaves out: the total, the
// count per reason, and the key ids of the first appleKeysDropSampleKids of
// them as appleKeyIDForDropLog renders them. total counts every entry added,
// whatever its reason.
type appleKeysDrops struct {
	total                           int
	kind, decode, modulus, exponent int
	sampleKids                      []string
}

func (d *appleKeysDrops) add(reason appleJWKDropReason, kid string) {
	d.total++
	switch reason {
	case appleJWKDropType:
		d.kind++
	case appleJWKDropDecode:
		d.decode++
	case appleJWKDropModulus:
		d.modulus++
	case appleJWKDropExponent:
		d.exponent++
	}
	if len(d.sampleKids) < appleKeysDropSampleKids {
		d.sampleKids = append(d.sampleKids, appleKeyIDForDropLog(kid))
	}
}

// appleKeyIDForDropLog is a key-set entry's kid as the drop warning carries
// it: its first appleKeysDropKidLogRunes runes, each one outside ASCII
// letters, digits, '-', '_' and '.' replaced by '?', followed by "..." when
// kid is longer.
func appleKeyIDForDropLog(kid string) string {
	var b strings.Builder
	runes := 0
	for _, r := range kid {
		if runes == appleKeysDropKidLogRunes {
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

// rs256PublicKey returns the RSA public key jwk holds and appleJWKKept, or nil
// and the reason jwk cannot verify an RS256 signature. The checks run in the
// order type, decode, modulus, exponent, and the first that fails is the
// reason.
func (jwk appleJWK) rs256PublicKey() (*rsa.PublicKey, appleJWKDropReason) {
	if jwk.Kty != "RSA" || (jwk.Use != "" && jwk.Use != "sig") || (jwk.Alg != "" && jwk.Alg != "RS256") {
		return nil, appleJWKDropType
	}

	nBytes, err := base64.RawURLEncoding.DecodeString(jwk.N)
	if err != nil {
		return nil, appleJWKDropDecode
	}
	eBytes, err := base64.RawURLEncoding.DecodeString(jwk.E)
	if err != nil {
		return nil, appleJWKDropDecode
	}

	n := new(big.Int).SetBytes(nBytes)
	if n.BitLen() < appleKeysMinModulusBits {
		return nil, appleJWKDropModulus
	}
	e := new(big.Int).SetBytes(eBytes)
	if !e.IsInt64() || e.Int64() < 2 || e.Int64() > math.MaxInt32 {
		return nil, appleJWKDropExponent
	}
	return &rsa.PublicKey{N: n, E: int(e.Int64())}, appleJWKKept
}

func (s *AppleAuthService) keysClient() *http.Client {
	if s.keysHTTPClient != nil {
		return s.keysHTTPClient
	}
	return appleKeysHTTPClient
}

func (s *AppleAuthService) keysClock() time.Time {
	if s.keysNow != nil {
		return s.keysNow()
	}
	return time.Now()
}

func (s *AppleAuthService) keysLog() *slog.Logger {
	if s.keysLogger != nil {
		return s.keysLogger
	}
	return logger.Default()
}
