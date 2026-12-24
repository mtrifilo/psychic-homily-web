package middleware

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	adminsvc "psychic-homily-backend/internal/services/admin"
	"psychic-homily-backend/internal/services/auth"
	engagementsvc "psychic-homily-backend/internal/services/engagement"
)

// Rate limit configurations for different endpoint types.
//
// "per IP" below means one KeyByClientIP bucket: an IPv4 address, or the /64 an
// IPv6 client sits in.
const (
	// AuthRequestsPerMinute is the rate limit for auth endpoints (login, register, magic-link)
	// Strict limit to prevent brute force and credential stuffing
	AuthRequestsPerMinute = 10

	// PasskeyRequestsPerMinute is the per-IP rate limit for passkey sign-in
	// (login begin and finish) and for the finish of a passkey sign-up.
	// Slightly higher than the auth one due to the multi-step nature of
	// WebAuthn flows.
	PasskeyRequestsPerMinute = 20

	// PasskeySignupBeginRequestsPerMinute is the per-IP rate limit for passkey
	// sign-up begin. Every call reserves a users.id from the sequence before
	// any account exists, so this bounds how fast one address can draw ids.
	// A person signs up once and may retry once or twice; five leaves room for
	// a shared NAT.
	PasskeySignupBeginRequestsPerMinute = 5

	// PasskeyRegisterBeginRequestsPerMinute is the per-user rate limit for
	// adding a passkey to a signed-in account (register begin). Each call the
	// handler accepts stores a challenge row. A person adds one passkey at a
	// time; five leaves room for a cancelled ceremony and a retry or two.
	PasskeyRegisterBeginRequestsPerMinute = 5

	// PasskeyRegisterBeginIPCeilingPerMinute is the per-IP ceiling on register
	// begin across every signed-in account behind one address, on top of each
	// account's own PasskeyRegisterBeginRequestsPerMinute. It is ten accounts'
	// full budgets, so it bounds the challenge rows one address can have stored
	// by minting accounts without refusing a household or office whose people
	// each add a passkey.
	PasskeyRegisterBeginIPCeilingPerMinute = 50

	// OAuthRedirectRequestsPerMinute is the per-IP rate limit for the OAuth
	// redirects: the sign-in start and the Settings link start that send a
	// browser to the provider, and the callback the provider sends it back to,
	// which finishes a sign-in or a link. A web sign-in or link spends two, so
	// this admits ten round trips a minute from one address. Its counter is
	// separate from the auth one, so password attempts cannot spend it and it
	// cannot spend theirs.
	OAuthRedirectRequestsPerMinute = 20

	// AppleSignInRequestsPerMinute is the per-IP rate limit for the Sign in
	// with Apple callback a native client posts its identity token to. A
	// sign-in spends one. Its counter is its own: password attempts cannot
	// spend it and it cannot spend theirs, and retuning this constant changes
	// no other budget.
	AppleSignInRequestsPerMinute = 20

	// APIRequestsPerMinute is the per-IP rate limit for anonymous public reads
	// (RateLimitPublicReadAnonymousEndpoints). Everyone signed out behind one
	// address shares this bucket: a household, an office, or a mobile carrier's
	// NAT. One home page load makes about 15 to 19 requests straight to the API,
	// so this admits roughly fifteen to twenty page loads a minute from one
	// address, enough for a few people browsing at once while still bounding a
	// scraper. It matches the per-user cap a signed-in account gets
	// (PublicReadUserRequestsPerMinute), so signing in never lowers a person's
	// read budget.
	APIRequestsPerMinute = 300

	// SignInReadRequestsPerMinute is the per-IP rate limit for the reads a
	// signed-out browser makes while signing in or signing up
	// (RateLimitSignInReads). It is a separate counter of the same size as the
	// anonymous browsing bucket, never smaller: these reads once shared that
	// bucket, and a smaller one of their own would let a busy shared address, or
	// anyone on it sending these reads on purpose, refuse a sign-in more easily
	// than they could refuse browsing.
	//
	// Real use sits far below it. A sign-in page load makes one to three of
	// these reads; none refetches when the tab regains focus; the pending-link
	// read retries at most twice on failure; and the legal versions are cached
	// in the browser for five minutes. A script hammering these routes is still
	// bounded per address per minute (httprate admits the minute's budget as a
	// burst, not smoothed per second), on routes that answer constants or check
	// a signed cookie before any database read.
	//
	// None of the auth budgets fits: they meter writes (a password guess, an
	// email send) at a few a minute, so sharing one would let page loads spend
	// password attempts, and the OAuth redirect budget refuses by redirect, not
	// with the JSON these fetches read.
	SignInReadRequestsPerMinute = APIRequestsPerMinute

	// ShowCreateRequestsPerHour is the rate limit for show creation
	// Prevents flooding the admin approval queue
	ShowCreateRequestsPerHour = 10

	// AIProcessRequestsPerMinute is the rate limit for AI show processing
	// Calls external Anthropic API — expensive operation
	AIProcessRequestsPerMinute = 5

	// ReportRequestsPerMinute is the rate limit for show report submissions
	// Prevents spamming admins with reports
	ReportRequestsPerMinute = 5

	// TagCreateRequestsPerHour is the rate limit for tag creation (adding tags to entities).
	// Prevents spamming entities with tags.
	TagCreateRequestsPerHour = 20

	// TagVoteRequestsPerMinute is the rate limit for tag voting.
	// Prevents rapid vote manipulation.
	TagVoteRequestsPerMinute = 30

	// VisitorActionRequestsPerMinute is the per-IP rate limit for counting
	// visitor actions, an unauthenticated write. A person makes a few a minute,
	// so this leaves room for a shared address, and past it only the count is
	// lost: the browser sends it in the background and shows nothing.
	VisitorActionRequestsPerMinute = 60

	// PublicReadUserRequestsPerMinute is the per-USER rate limit for authenticated
	// public reads (PSY-1373). High enough that a logged-in user power-browsing
	// the graph shouldn't hit it, but finite, so one throwaway signup can't scrape
	// unmetered. Keyed by user id, so shared-IP logged-in users each get their own
	// bucket, which the anonymous per-IP limit (APIRequestsPerMinute, the same
	// number) cannot offer.
	PublicReadUserRequestsPerMinute = 300

	// PublicReadAuthenticatedIPCeilingPerMinute is a COARSE per-IP backstop applied
	// to authenticated public reads IN ADDITION to the per-user cap above (PSY-1378).
	// The per-user cap bounds a SINGLE account; it does nothing against one origin
	// running many scripted accounts (N accounts = N × 300/min from one IP, since
	// account creation is only loosely throttled at 10/min). This ceiling bounds
	// that aggregate: an authenticated request must pass BOTH the per-user cap and
	// this per-IP ceiling (stricter wins).
	//
	// Deliberately HIGH relative to the per-user cap (≈3× 300/min) so it is a
	// scraper backstop, not a shared-IP throttle: a real human almost never sustains
	// even 300/min, so a legitimate small office of logged-in users stays well under
	// 1000/min aggregate (PSY-1362/1373's shared-IP requirement). Bucketed
	// separately from the anonymous per-IP limiter (APIRequestsPerMinute), so
	// authenticated and anonymous traffic from one IP never share a counter. Tune
	// upward if legitimate campus/office NAT is observed hitting it on stage.
	PublicReadAuthenticatedIPCeilingPerMinute = 1000

	// PublicReadServerReadIPCeilingPerMinute is the per-IP ceiling on reads that
	// pass the server-read exemption (ServerReadExemption). Those reads skip the
	// anonymous limiter, and this bounds what anyone holding the secret can draw
	// from one KeyByClientIP bucket (an IPv4 address, or an IPv6 /64). It is
	// sized well above what the frontend's own server reads are expected to
	// draw from one egress address; the sample lines' remaining budget is what
	// shows how close they come. It has its own counter, so it never spends the
	// anonymous bucket of the same address.
	PublicReadServerReadIPCeilingPerMinute = 2000
)

// RateLimitPublicReadAnonymousEndpoints is the per-IP limiter for anonymous
// public reads: APIRequestsPerMinute per KeyByClientIP bucket. It logs a sample
// of the requests it allows (allowedReadSampleRate) with auth_state=anonymous.
func RateLimitPublicReadAnonymousEndpoints() func(http.Handler) http.Handler {
	return publicReadAnonymousLimiter(sampleAt(allowedReadSampleRate))
}

func publicReadAnonymousLimiter(sample func() bool) func(http.Handler) http.Handler {
	return limiterSpec{
		name:   LimiterPublicReadAnonymous,
		limit:  APIRequestsPerMinute,
		window: time.Minute,
		key:    KeyByClientIP,
	}.sampledHandler(authStateAnonymous, sample)
}

// RateLimitSignInReads is the per-IP limiter for the reads a signed-out browser
// makes while signing in: SignInReadRequestsPerMinute per KeyByClientIP bucket,
// on a counter of its own, so it and the anonymous browsing bucket never spend
// each other. The caller decides which requests reach it. It logs a sample of
// the requests it allows (allowedReadSampleRate) with auth_state=anonymous.
func RateLimitSignInReads() func(http.Handler) http.Handler {
	return signInReadLimiter(sampleAt(allowedReadSampleRate))
}

func signInReadLimiter(sample func() bool) func(http.Handler) http.Handler {
	return limiterSpec{
		name:   LimiterSignInRead,
		limit:  SignInReadRequestsPerMinute,
		window: time.Minute,
		key:    KeyByClientIP,
	}.sampledHandler(authStateAnonymous, sample)
}

// SkipRateLimitForAdmin wraps a rate-limit middleware with two hatches: a
// request carrying an API token that passes validateAPIToken, and a request
// carrying a JWT whose user is an admin. Everything else, unauthenticated
// traffic included, reaches the wrapped limiter.
//
// Pass nil for validateAPIToken to withhold the token hatch, or nil for
// jwtService to withhold the admin hatch; both are then metered like anyone
// else. Withholding by accident is silent, because it fails closed: callers
// that should be exempt are merely throttled.
//
// PSY-345: admins doing bulk contributor work (e.g. tagging sessions) hit the
// 20/hour tag-create and 30/minute tag-vote limits against their own IP. This
// lets us keep the abuse-prevention limits tight for anonymous/IP-level
// traffic while not blocking the people running the site.
func SkipRateLimitForAdmin(jwtService *auth.JWTService, validateAPIToken func(string) bool, limiter func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		limited := limiter(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The bare phk_ prefix is not a hatch, so a request the
			// authenticator resolves to a cookie session reaches the limiter
			// whatever its Authorization header claims. Which bucket it lands
			// in is the wrapped limiter's business: the tag and show limiters
			// passed in here key by IP, the engagement one by user.
			//
			// COST: a phk_-prefixed bearer costs an api_tokens read here plus
			// the last_used_at write ValidateToken fires on success, and pays
			// both again in the authenticating middleware, which validates the
			// same token independently. Only the phk_ branch is driveable by an
			// attacker; isAdminTokenRequest reaches its user lookup only after
			// verifying the token's signature.
			//
			// Validation runs BEFORE the limiter, so a forged prefix buys that
			// read even on a request about to be rejected. That order is
			// deliberate and matches RateLimitPublicReadsByAuthState, which
			// takes the same exposure for the same reason: validating after the
			// limiter would make a live token increment the bucket it is meant
			// to skip, which is the guarantee bulk imports depend on.
			if validatedAPIToken(validateAPIToken, r) || isAdminTokenRequest(jwtService, r) {
				next.ServeHTTP(w, r)
				return
			}
			limited.ServeHTTP(w, r)
		})
	}
}

// apiTokenBypassScopes is the ALLOWLIST of token scopes that skip a rate
// limiter. Authenticating and skipping a limiter are separate grants: a scope
// added to adminsvc's knownTokenScopes authenticates, and stays METERED until it
// is named here as well. Inverting the question this way is what keeps a scope
// added later from silently inheriting the bypasses admin holds.
//
// It holds the same single scope as knownTokenScopes today, so no token that
// validates can be refused HERE: adminsvc refuses an unknown scope first. This
// list is the second half of that decision, waiting for the first scope that
// authenticates without being admin.
var apiTokenBypassScopes = map[string]bool{adminsvc.TokenScopeAdmin: true}

// APITokenValidator adapts an API token service to the predicate the limiter
// bypasses take: true only for a token APITokenService.ValidateToken resolves
// to a live row whose scope is in apiTokenBypassScopes. Whatever that method
// rejects, the bypass rejects, including a database error, so a degraded
// database meters callers rather than exempting them.
//
// The predicate is not cheap: each call is a hashed api_tokens read, and a
// successful one also queues a last_used_at write. Callers reach it through
// validatedAPIToken, which invokes it only for a phk_-prefixed bearer.
//
// A nil service yields a nil predicate, which validatedAPIToken reads as "no
// usable token". The parameter is the concrete service rather than an
// interface so that comparison sees an actual nil.
func APITokenValidator(svc *adminsvc.APITokenService) func(string) bool {
	if svc == nil {
		return nil
	}
	return func(token string) bool {
		_, apiToken, err := svc.ValidateToken(token)
		if err != nil || apiToken == nil {
			return false
		}
		return apiTokenBypassScopes[apiToken.Scope]
	}
}

// CalendarTokenValidator adapts the calendar service to the predicate the
// public-read limiter's personal-feed exemption takes: true only for a
// plaintext feed token CalendarService.ValidateCalendarToken resolves to a live
// row on a user who may sign in. Whatever that method rejects, the exemption
// rejects, including a database error, so a degraded database meters feed
// pollers rather than exempting them.
//
// The predicate is not cheap. ValidateCalendarToken hashes, reads
// calendar_tokens on its unique index, and preloads the owning user, so a call
// is two statements; the feed handler behind the limiter then resolves the same
// token again. Callers reach it through validatedFeedToken, which invokes it
// only for a request whose path is a personal-feed shape carrying a
// phcal_-prefixed token.
//
// A nil service yields a nil predicate, which validatedFeedToken reads as "no
// usable token". The parameter is the concrete service rather than an interface
// so that comparison sees an actual nil.
func CalendarTokenValidator(svc *engagementsvc.CalendarService) func(string) bool {
	if svc == nil {
		return nil
	}
	return func(token string) bool {
		user, err := svc.ValidateCalendarToken(token)
		return err == nil && user != nil
	}
}

// isAdminTokenRequest returns true when the request carries a valid JWT whose
// user has IsAdmin=true. Any failure (missing token, invalid token, non-admin
// user) returns false — the caller applies the rate limit in those cases.
func isAdminTokenRequest(jwtService *auth.JWTService, r *http.Request) bool {
	if jwtService == nil {
		return false
	}
	token := extractJWT(r)
	if token == "" {
		return false
	}
	user, err := jwtService.ValidateToken(token)
	if err != nil || user == nil {
		return false
	}
	return user.IsAdmin
}

// rateLimitUserIDKey is the context key under which
// RateLimitPublicReadsByAuthState stashes the authenticated user id so the
// per-user limiter's key func can read it without re-parsing the token.
type rateLimitUserIDKey struct{}

// rateLimitUserKeyFunc keys the authenticated per-user limiter by the user id
// RateLimitPublicReadsByAuthState stashes in context. If the value is absent it
// FAILS LOUD (httprate turns a key-func error into a 428) rather than silently
// keying every request as "user:0" — so mounting RateLimitPublicReadUserEndpoints
// standalone (without the router that sets the id) is a detectable misuse, not a
// single shared 300/min bucket for the whole site (adversarial-review MEDIUM).
func rateLimitUserKeyFunc(r *http.Request) (string, error) {
	uid, ok := r.Context().Value(rateLimitUserIDKey{}).(uint)
	if !ok {
		return "", fmt.Errorf(
			"rateLimitUserKeyFunc: no authenticated user id in context; " +
				"RateLimitPublicReadUserEndpoints must be mounted via RateLimitPublicReadsByAuthState")
	}
	return "user:" + strconv.FormatUint(uint64(uid), 10), nil
}

// RateLimitPublicReadUserEndpoints is the per-USER limiter for authenticated
// public reads: PublicReadUserRequestsPerMinute per user id (NOT per IP), so
// shared-IP logged-in users each get their own bucket. Pair with
// RateLimitPublicReadsByAuthState, which supplies the user id via context.
func RateLimitPublicReadUserEndpoints() func(http.Handler) http.Handler {
	return limiterSpec{
		name:   LimiterPublicReadUser,
		limit:  PublicReadUserRequestsPerMinute,
		window: time.Minute,
		key:    rateLimitUserKeyFunc,
	}.handler()
}

// RateLimitPublicReadAuthenticatedIPCeiling is the COARSE per-IP backstop for
// authenticated public reads (PSY-1378): PublicReadAuthenticatedIPCeilingPerMinute
// per IP, keyed by KeyByClientIP. It is chained on the authenticated path of
// RateLimitPublicReadsByAuthState INSIDE the per-user limiter (see the ORDER note
// there) so that one IP running many scripted accounts is bounded in aggregate —
// the per-user cap alone only meters a single account. Its own httprate store means
// it never shares a counter with the anonymous per-IP limiter
// (RateLimitPublicReadAnonymousEndpoints). It logs a sample of the requests it
// allows (allowedReadSampleRate) with auth_state=authenticated.
func RateLimitPublicReadAuthenticatedIPCeiling() func(http.Handler) http.Handler {
	return publicReadIPCeilingLimiter(sampleAt(allowedReadSampleRate))
}

func publicReadIPCeilingLimiter(sample func() bool) func(http.Handler) http.Handler {
	return limiterSpec{
		name:   LimiterPublicReadIPCeiling,
		limit:  PublicReadAuthenticatedIPCeilingPerMinute,
		window: time.Minute,
		key:    KeyByClientIP,
	}.sampledHandler(authStateAuthenticated, sample)
}

// RateLimitPublicReadsByAuthState routes each request to the right limiter:
// authenticated (a cryptographically-verified session JWT) → a per-USER bucket
// (userLimiter, keyed per user) additionally guarded by a coarse per-IP ceiling
// (ipCeilingLimiter, PSY-1378); a validated phk_ API token (PSY-1814) → no
// public-read limiter at all; anonymous → a per-IP bucket (anonLimiter).
// anonLimiter may itself pick between per-IP buckets by route; every other
// state is decided here before any route is consulted.
//
// PSY-1373: this replaces the old full bypass for authenticated users. A full
// bypass meant one throwaway signup defeated the anti-scraping limit entirely
// (session tokens mint without a human gate). A finite per-user cap keeps
// shared-IP logged-in users un-collided (each keyed by their own id, so an office
// doesn't share one bucket — PSY-1362's requirement) while still metering a
// scraper account. Session-JWT path is DB-free: the id comes from the verified
// token (auth.JWTService.SessionUserID), no per-request DB query.
//
// SECURITY: only APITokenService.ValidateToken (hashes, DB lookup,
// revoked/expired/inactive checks), injected as validateAPIToken, exempts a
// request from the anonymous bucket. A forged phk_ prefix grants neither a
// per-user bucket nor a bypass on these public reads, which have no downstream
// authentication to catch it. The callback is invoked only when the
// Authorization header carries the phk_ prefix, so a visitor GET never hits the
// database here. Admin session JWTs still route to the per-user 300/min bucket,
// not this bypass.
//
// A server-side read (serverRead.Exempts: a GET or HEAD carrying the configured
// server-read secret) that is neither of the above skips anonLimiter and passes
// only serverRead's own per-IP ceiling (PublicReadServerReadIPCeilingPerMinute)
// before reaching next, still anonymous. It is checked AFTER the session and
// API-token cases, so a server render that forwards a viewer's session is
// metered on that viewer's own bucket. A nil serverRead exempts nothing.
//
// A FOURTH state is layered OUTSIDE this function, in
// routes.PublicReadRateLimiter: a request whose path carries a validated
// phcal_ personal-feed token skips the limiter entirely (PSY-2017). Path
// matching lives beside the feed registrations, which is why it is not a case
// here; an audit of what skips this limiter has to read both.
//
// Failed validation falls through to anonLimiter, so the DB lookup runs BEFORE
// the per-IP cap. That order is load-bearing: validating after the limiter
// would increment the anonymous bucket for real ingest tokens (PSY-1814 AC).
// Forged-prefix floods can therefore generate hashed lookups beyond the
// anonymous cap;
// a per-IP pre-cap on validation would re-starve ingest on a shared IP.
//
// AGGREGATE PER-IP BOUND (PSY-1378): the per-user cap bounds a SINGLE account. On
// its own it does not bound aggregate throughput from one IP running many scripted
// accounts (N accounts = N × the per-user cap). ipCeilingLimiter closes that: it is
// a coarse per-IP backstop chained on the authenticated path so an authenticated
// read must pass BOTH the per-user cap and the ceiling (stricter wins). It is
// bucketed separately from anonLimiter, so authenticated and anonymous traffic from
// one IP never share a counter, and it sits far above any legit single-office
// aggregate. Signup remains additionally throttled per-IP at /auth/register (10/min).
//
// ORDER — per-user OUTER, ceiling INNER: httprate increments a limiter's counter
// whenever the request clears that limiter's own limit, regardless of whether a
// downstream limiter then rejects it. So the ceiling must sit INSIDE the per-user
// cap: a single account spamming past its own per-user cap is 429'd by the OUTER
// per-user limiter and never reaches (nor increments) the shared per-IP ceiling —
// otherwise one misbehaving account's rejected retries (~17/s → 1000/min) could
// deplete the ceiling and collaterally 429 every OTHER authenticated user on the
// same IP, re-introducing the shared-IP false-positives per-user keying exists to
// avoid. With this order the ceiling counts only requests that cleared the per-user
// cap (real delivered throughput), while the multi-account aggregate bound still
// holds (e.g. 4 accounts × 300/min = 1200 > 1000 trips the ceiling).
func RateLimitPublicReadsByAuthState(jwtService *auth.JWTService, validateAPIToken func(string) bool, serverRead *ServerReadExemption, anonLimiter, userLimiter, ipCeilingLimiter func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		anon := anonLimiter(next)
		// Authenticated path: per-user cap OUTER, per-IP ceiling INNER (see the
		// ORDER note above). Request must clear both; a single account's own-cap
		// rejections stop at the per-user limiter and never touch the ceiling.
		user := userLimiter(ipCeilingLimiter(next))
		serverReadCeiling := serverRead.ceiling(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if uid, ok := sessionUserID(jwtService, r); ok {
				ctx := context.WithValue(r.Context(), rateLimitUserIDKey{}, uid)
				user.ServeHTTP(w, r.WithContext(ctx))
				return
			}
			if validatedAPIToken(validateAPIToken, r) {
				next.ServeHTTP(w, r)
				return
			}
			if serverRead.Exempts(r) {
				serverReadCeiling.ServeHTTP(w, r)
				return
			}
			anon.ServeHTTP(w, r)
		})
	}
}

// sessionUserID returns the user id from a validly-signed session token (DB-free),
// or ok=false for anonymous/invalid/expired/forged requests (incl. phk_ tokens,
// which carry no session JWT). Any failure (nil service, no token) returns false.
func sessionUserID(jwtService *auth.JWTService, r *http.Request) (uint, bool) {
	if jwtService == nil {
		return 0, false
	}
	token := extractJWT(r)
	if token == "" {
		return 0, false
	}
	return jwtService.SessionUserID(token)
}

// validatedAPIToken is the one spelling of "the caller holds a usable API
// token": every limiter bypass resolves the question here rather than deriving
// it from the prefix. The callback is the DB lookup
// (APITokenService.ValidateToken, adapted by APITokenValidator).
//
// Only the Authorization header is consulted. API clients send their token
// there, and reading the cookie too would let any request carrying a
// phk_-shaped cookie value spend a hash and a query before the limiter it is
// about to be rejected by. A cookie-delivered API token authenticates but is
// metered, which is the safe direction to be wrong in.
//
// A nil callback answers false, so a limiter wired without a token service
// meters every request rather than exempting them all.
func validatedAPIToken(validate func(string) bool, r *http.Request) bool {
	if validate == nil {
		return false
	}
	token := bearerTokenFromHeader(r.Header.Get("Authorization"))
	if !strings.HasPrefix(token, APITokenPrefix) {
		return false
	}
	return validate(token)
}

// extractJWT reads whatever credential the request presents through
// credentialFromRequest, the same function the authenticating middleware reads
// it through. The name predates API tokens: the value may be a session JWT or
// an API token, and callers that care check the prefix. Returns empty string
// when the request presents no credential.
func extractJWT(r *http.Request) string {
	token, _ := credentialFromRequest(r)
	return token
}
