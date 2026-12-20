package routes

import (
	"log/slog"
	"net/http"
	"strings"

	authh "psychic-homily-backend/internal/api/handlers/auth"
	systemh "psychic-homily-backend/internal/api/handlers/system"
	"psychic-homily-backend/internal/api/middleware"
	"psychic-homily-backend/internal/services/auth"
	"psychic-homily-backend/internal/services/engagement"
	"psychic-homily-backend/internal/testenv"
)

// PSY-1362/1373/1814: rate limiting for public read endpoints (graph-card, artist/
// show/venue/label/scene reads, etc.), mounted globally in cmd/server/main.go.
// Two properties keep a single global mount safe:
//   - it keys by AUTH STATE (middleware.RateLimitPublicReadsByAuthState):
//     anonymous → per-IP (APIRequestsPerMinute); authenticated session JWT →
//     per-USER (PublicReadUserRequestsPerMinute, PSY-1373); a validated phk_
//     API token → exempt (PSY-1814, so ingest search does not share the
//     anonymous per-IP bucket with logged-out visitors). Per-user keying means
//     it never collides shared-IP logged-in users, so it needs no per-route
//     wiring; and
//   - it only limits READ methods (GET/HEAD) — writes keep their own dedicated
//     limiters (auth, tag, report, show-create), so a shared read budget can't
//     429 an unrelated anonymous write (e.g. a login after heavy browsing). The
//     reads a sign-in itself makes (signInReadRoutes) meter on a per-IP bucket
//     of their own for the same reason.

// EnablePublicReadRateLimitsEnvVar is an OPT-IN flag: the limiter is a
// pass-through noop unless this is set to "1". Opt-in (not a default-on
// kill-switch) is what makes the ticket's "observe 429 on stage before prod"
// rollout real: ship inert everywhere, enable on stage, watch 429 rates, then
// enable in prod. It also keeps CI/E2E runs (whose workers share one IP)
// unthrottled without any harness change, and de-risks the KeyByIP/proxy
// assumption below — prod is only ever enabled after stage confirms real client
// IPs reach the limiter. Matches the codebase's ENABLE_* rollout convention
// (e.g. the artist-enrichment sweeps).
//
// KeyByIP/proxy PREREQUISITE — RESOLVED by PSY-1608, and the concern was real.
// This comment used to warn that r.RemoteAddr might not carry the client IP
// behind a proxy. It does not: measured on production, RemoteAddr is the Railway
// edge node's address, so buckets were per-edge-node and shared by every client
// routed through one. Three nodes each held an independent counter and a single
// client could never exhaust any of them — so the limiter could neither stop an
// abuser nor avoid locking out everyone sharing that node.
//
// All limiters now key on middleware.KeyByClientIP, which reads the address the
// trusted proxy appended to X-Forwarded-For (counting from the RIGHT, so a
// caller cannot spoof it) and falls back to RemoteAddr. Re-verify with a burst
// if the proxy topology changes — RATE_LIMIT_TRUSTED_PROXY_HOPS encodes how
// many proxies front this service, and the limiter logs `ratelimit_proxy_trust`
// once per process reporting what it actually observed.
const EnablePublicReadRateLimitsEnvVar = "ENABLE_PUBLIC_READ_RATE_LIMITS"

// ServerReadExemptionStartupEvent is the message of the one line the public-read
// limiter writes at process start saying whether the server-read exemption is
// on. It is how a deploy is checked for a working exemption, so it is pinned by
// TestServerReadExemptionStartupEventIsStable.
const ServerReadExemptionStartupEvent = "public_read_server_read_exemption"

// IsPublicReadRateLimitEnabled reports whether the public-read limiter is active.
// Reuses the "==1" flag convention (testenv.IsFlagEnabled) but NOT the
// environment gate — this is a rollout switch, honored in every environment.
func IsPublicReadRateLimitEnabled(getenv func(string) string) bool {
	return testenv.IsFlagEnabled(EnablePublicReadRateLimitsEnvVar, getenv)
}

// infraPathsExemptFromRateLimit are exact request paths a global anonymous
// limiter must NEVER throttle. Both health endpoints are polled anonymously and
// often from a single IP by load balancers / uptime probes; a 429 there would
// flap the service unhealthy and cause an outage — the opposite of what
// abuse-protection should do. /health/ready is the worse of the two to throttle:
// it is the endpoint alerting watches, so a 429 pages a human about a service
// that is fine.
//
// /robots.txt is the third: crawlers fetch it anonymously from shared egress
// IPs. A 429 is a 4xx, and RFC 9309 lets a crawler that gets a 4xx for
// robots.txt treat the file as unavailable and crawl the whole host, so a
// throttled robots.txt inverts its own Disallow for every crawler that follows
// the RFC. Google's robots.txt documentation excludes 429 from its own
// "a 4xx means no crawl restrictions" rule, so a check made only with
// Googlebot does not show the inversion.
//
// Matching is EXACT on the routing path, not by prefix: adding an infra
// endpoint requires adding it here too, or it silently lands on the anonymous
// per-IP budget.
// TestInfraExemptPathsAreServed fails when an entry names a path the router
// does not serve.
var infraPathsExemptFromRateLimit = []string{"/health", "/health/ready", systemh.RobotsTxtRoute}

// personalFeedRouteTemplates are the token-in-URL feed routes whose holder is
// exempt from the public-read limiter (PSY-1430 iCal + PSY-1505 Atom). Google
// Calendar / Apple Calendar / RSS readers poll from shared cloud IPs; putting
// them on the anonymous per-IP public-read bucket (PSY-1418 / PSY-1362) would
// unfairly 429 feed fetchers that share an egress IP with scrapers. Auth is the
// URL token itself (hashed lookup), not a session JWT, so they never land in
// the authenticated per-user bucket either.
//
// The templates come from the registrations in calendar.go, so this list and
// the router agree by construction. /calendar/token CRUD is NOT one of them:
// the legacy alias template does read "token" out of that path as a candidate,
// and what stops it there is the phcal_ pre-filter in validatedFeedToken, which
// answers false before any lookup runs.
var personalFeedRouteTemplates = []string{
	savedShowsFeedRoute,
	followsActivityFeedRoute,
	legacyCalendarFeedRoute,
}

// signInReadRoutes are the GETs a signed-out browser makes on the way to a
// session: the legal versions every sign-up form sends with its consent, the
// pending Google sign-up the "Create your account" step and the sign-up tab
// read, and the pending link the sign-in tab reads after a Google address
// collides with an existing account. An ANONYMOUS read of one of these meters
// on its own per-IP bucket (middleware.RateLimitSignInReads) instead of the
// browsing one, so browsing from an address can never refuse a sign-in from it.
// A session, a validated API token or the server-read secret is routed by auth
// state exactly as on any other read.
//
// No browsing page reads any of these for its content, which is what keeps the
// sign-in bucket from becoming a second browsing budget. A route belongs here
// only on that condition.
//
// Matching is EXACT on the routing path, and the entries are the constants the
// routes are registered with, so this list and the router agree by
// construction. TestSignInReadRoutesAreServed fails when an entry names a path
// the router does not serve, and TestEveryAuthRouteHasARateLimitDisposition
// with TestPublicAuthReadsAreSignInReads makes a new signed-out GET under
// /auth/ choose a budget. Nothing sweeps for a sign-in read outside /auth/
// (as /legal/versions is), so TestSignInReadRoutesAreExactlyTheSignInPagesReads
// pins the whole list by literal path, and a new one is added in both places.
var signInReadRoutes = []string{
	systemh.LegalVersionsRoute,
	authh.OAuthPendingSignupRoute,
	authh.OAuthPendingLinkRoute,
}

// feedRouteTokenPlaceholder is the segment a personal-feed route template puts
// where the plaintext token goes.
const feedRouteTokenPlaceholder = "{token}"

// feedRouteMatcher is one template split around its {token} placeholder.
type feedRouteMatcher struct{ prefix, suffix string }

// personalFeedRouteMatchers is personalFeedRouteTemplates split once at init,
// because personalFeedTokenFromPath runs on every public read the site serves.
// A template with no placeholder panics here rather than silently matching every
// path under its prefix.
var personalFeedRouteMatchers = func() []feedRouteMatcher {
	matchers := make([]feedRouteMatcher, 0, len(personalFeedRouteTemplates))
	for _, template := range personalFeedRouteTemplates {
		prefix, suffix, found := strings.Cut(template, feedRouteTokenPlaceholder)
		if !found {
			panic("personal-feed route template without a " + feedRouteTokenPlaceholder + " segment: " + template)
		}
		matchers = append(matchers, feedRouteMatcher{prefix: prefix, suffix: suffix})
	}
	return matchers
}()

// personalFeedTokenFromPath returns the plaintext token a request path carries
// in a personal-feed route's {token} segment, or "" when the path is not one of
// those routes. Matching the FULL route shape (not a bare /feeds/ prefix) is
// what keeps an unrelated path under /feeds/ from reaching the token lookup at
// all.
func personalFeedTokenFromPath(path string) string {
	for _, m := range personalFeedRouteMatchers {
		if len(path) <= len(m.prefix)+len(m.suffix) {
			continue
		}
		if !strings.HasPrefix(path, m.prefix) || !strings.HasSuffix(path, m.suffix) {
			continue
		}
		token := path[len(m.prefix) : len(path)-len(m.suffix)]
		if strings.Contains(token, "/") {
			continue
		}
		return token
	}
	return ""
}

// validatedFeedToken is the one spelling of "this request holds a usable
// personal-feed token": the exemption resolves the question here rather than
// deriving it from the URL shape. The callback is the DB lookup
// (CalendarService.ValidateCalendarToken, adapted by
// middleware.CalendarTokenValidator).
//
// The phcal_ prefix is a cheap pre-filter, not the credential: a path without it
// never reaches the database, and a path with it is exempt only if the lookup
// resolves. A nil callback answers false, so an exemption wired without a
// calendar service meters every feed request rather than exempting them all.
func validatedFeedToken(validate func(string) bool, path string) bool {
	if validate == nil {
		return false
	}
	token := personalFeedTokenFromPath(path)
	// The caller passes the ESCAPED path, so a percent-encoded spelling of the
	// prefix does not resolve here. Deciding on the decoded form would exempt
	// /feeds/phcal%5f<live token>/... on a token the router then hands to the
	// handler still encoded, which rejects it: an unmetered 401 generator.
	if !strings.HasPrefix(token, engagement.CalendarTokenPrefix) {
		return false
	}
	return validate(token)
}

// PublicReadRateLimiter returns the chi middleware that throttles public-READ
// traffic (GET/HEAD): anonymous requests to middleware.APIRequestsPerMinute
// per IP, except that an anonymous read of one of signInReadRoutes meters on its
// own per-IP bucket instead (middleware.SignInReadRequestsPerMinute), and
// authenticated requests to middleware.PublicReadUserRequestsPerMinute
// (300) per USER (PSY-1373 — a finite per-user cap instead of a full bypass, so a
// throwaway signup can't scrape unmetered while shared-IP logged-in users stay
// un-collided), further backstopped by a coarse per-IP ceiling on authenticated
// traffic (middleware.PublicReadAuthenticatedIPCeilingPerMinute, 1000/min, PSY-1378)
// so one IP running many scripted accounts is bounded in aggregate. A request
// whose bearer passes validateAPIToken (APITokenService.ValidateToken — not the
// phk_ prefix alone) is exempt so ingest search does not starve visitors on the
// same IP (PSY-1814). An anonymous GET or HEAD carrying the server-read secret
// named by middleware.ServerReadSecretEnvVar skips the anonymous limiter and
// passes a separate per-IP ceiling instead
// (middleware.PublicReadServerReadIPCeilingPerMinute, ServerReadExemption);
// with that variable unset nothing is exempt.
// Infra paths are exempt, and so is a personal-feed request
// whose URL token validates (PSY-2017), not the path shape alone, and so is a
// GET to an OAuth sign-in start, callback or link start
// (isOAuthRedirectRequest). Returns a pass-through noop unless the opt-in flag
// is set. Mounted once, globally, before route registration.
func PublicReadRateLimiter(jwtService *auth.JWTService, validateAPIToken, validateFeedToken func(string) bool, getenv func(string) string) func(http.Handler) http.Handler {
	if !IsPublicReadRateLimitEnabled(getenv) {
		return noopRateLimiter()
	}
	// Read once, here, at process start. The lines record only whether the
	// exemption is on and why not, never the secret.
	serverRead, err := middleware.NewServerReadExemption(getenv(middleware.ServerReadSecretEnvVar))
	if err != nil {
		slog.Default().Error(ServerReadExemptionStartupEvent, "enabled", false, "error", err.Error())
	} else {
		slog.Default().Info(ServerReadExemptionStartupEvent, "enabled", serverRead.Enabled())
	}
	anonymous := limitByRoute(
		middleware.RateLimitSignInReads(),                  // anonymous sign-in read → its own per-IP bucket
		middleware.RateLimitPublicReadAnonymousEndpoints(), // any other anonymous read → per-IP browsing bucket
		signInReadRoutes...,
	)
	limiter := middleware.RateLimitPublicReadsByAuthState(
		jwtService,
		validateAPIToken,
		serverRead, // GET/HEAD carrying the server-read secret → its own per-IP ceiling, not the anonymous limiter
		anonymous,
		middleware.RateLimitPublicReadUserEndpoints(),          // authenticated → per-user
		middleware.RateLimitPublicReadAuthenticatedIPCeiling(), // authenticated → coarse per-IP ceiling (PSY-1378)
	)
	limiter = skipRateLimitForPaths(limiter, infraPathsExemptFromRateLimit...)
	limiter = skipRateLimitForValidatedFeedToken(limiter, validateFeedToken)
	limiter = limitWhen(limiter, func(r *http.Request) bool { return !isOAuthRedirectRequest(r) })
	return limitReadMethodsOnly(limiter)
}

// routingPath is the path chi's Mux routes r on: RawPath when it is set, Path
// otherwise. An exemption keyed on any other spelling of the path covers
// requests the router sends somewhere else. Path decodes percent-escapes, so
// /robots%2etxt reads as /robots.txt there while chi routes it to a 404.
// EscapedPath is not this string either when RawPath is not a valid encoding
// of Path.
func routingPath(r *http.Request) string {
	if r.URL.RawPath != "" {
		return r.URL.RawPath
	}
	return r.URL.Path
}

// isOAuthRedirectRequest reports whether r is a GET whose routingPath is a
// template in oauthRedirectRoutes up to {provider}, then one non-empty segment.
//
// Those requests skip the public-read limiter. Their own per-IP budget is the
// tighter one and refuses by redirect; this limiter would refuse them first,
// with a JSON 429 the browser is left on.
func isOAuthRedirectRequest(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	path := routingPath(r)
	for _, route := range oauthRedirectRoutes {
		prefix := strings.TrimSuffix(route, "{provider}")
		provider, found := strings.CutPrefix(path, prefix)
		if found && provider != "" && !strings.Contains(provider, "/") {
			return true
		}
	}
	return false
}

// SaveCountsBatchPath is the batch save-count endpoint. It is declared once and
// used by BOTH the route registration and the read-via-POST allowlist below, so
// the two cannot silently drift apart — a rename that reached only one of them
// would quietly leave the endpoint unmetered.
const SaveCountsBatchPath = "/shows/saves/batch"

// ReleaseSaveCountsBatchPath is the saved-release twin of
// SaveCountsBatchPath. Both are read-shaped POSTs because the ID set lives in
// the request body.
const ReleaseSaveCountsBatchPath = "/releases/saves/batch"

// FollowsBatchPath is the batch follow-count endpoint. Like the save-count
// batch paths, it is declared once and used by BOTH the route registration and
// the read-via-POST allowlist below.
const FollowsBatchPath = "/follows/batch"

// readViaPostPaths are POST endpoints that are semantically READS: the request
// body only carries a batch of entity IDs, and the response is public data.
// They must share the public-read budget — otherwise an anonymous caller gets
// an unmetered batch aggregate query simply because the endpoint takes a body.
var readViaPostPaths = []string{SaveCountsBatchPath, ReleaseSaveCountsBatchPath, FollowsBatchPath}

// limitWhen wraps a limiter so only the requests inScope reports on reach it;
// everything else passes straight through to the handler. Every globally mounted
// limiter in this package is scoped this way, so a budget can never 429 a route
// it was not built for.
func limitWhen(limiter func(http.Handler) http.Handler, inScope func(*http.Request) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		limited := limiter(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if inScope(r) {
				limited.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// limitReadMethodsOnly applies the limiter to safe read methods (GET/HEAD) plus
// the read-via-POST batch endpoints above. Genuine writes (POST/PUT/PATCH/
// DELETE) pass through — they keep their own dedicated limiters, so a shared
// read budget must not throttle an unrelated anonymous write. (OPTIONS never
// reaches here: the CORS middleware short-circuits preflight upstream.)
func limitReadMethodsOnly(limiter func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	readPosts := make(map[string]bool, len(readViaPostPaths))
	for _, p := range readViaPostPaths {
		readPosts[p] = true
	}
	return limitWhen(limiter, func(r *http.Request) bool {
		isRead := r.Method == http.MethodGet || r.Method == http.MethodHead
		isReadViaPost := r.Method == http.MethodPost && readPosts[r.URL.Path]
		return isRead || isReadViaPost
	})
}

// routingPathIn reports whether a request's routingPath EQUALS one of paths.
// It is the one exact-path matcher the path-scoped wrappers here share, so any
// other spelling of a listed path is never treated as that path.
func routingPathIn(paths ...string) func(*http.Request) bool {
	set := make(map[string]bool, len(paths))
	for _, p := range paths {
		set[p] = true
	}
	return func(r *http.Request) bool { return set[routingPath(r)] }
}

// limitByRoute meters a request routingPathIn paths on listed, and every other
// request on others. Each limiter keeps its own counter, so the two never spend
// each other, and each request reaches exactly one of them.
func limitByRoute(listed, others func(http.Handler) http.Handler, paths ...string) func(http.Handler) http.Handler {
	in := routingPathIn(paths...)
	listedOnly := limitWhen(listed, in)
	othersOnly := limitWhen(others, func(r *http.Request) bool { return !in(r) })
	return func(next http.Handler) http.Handler {
		return listedOnly(othersOnly(next))
	}
}

// skipRateLimitForPaths wraps a limiter so a request routingPathIn paths
// bypasses it entirely; any other request is metered as it otherwise is.
func skipRateLimitForPaths(limiter func(http.Handler) http.Handler, paths ...string) func(http.Handler) http.Handler {
	in := routingPathIn(paths...)
	return limitWhen(limiter, func(r *http.Request) bool { return !in(r) })
}

// skipRateLimitForValidatedFeedToken wraps a limiter so a personal-feed request
// bypasses it only when the token in its URL resolves to a live calendar token.
// A junk token is metered as whatever the request otherwise is, anonymous
// included, so naming the URL shape buys nothing.
//
// The lookup runs BEFORE the limiter, which means a forged phcal_ path buys one
// indexed read on a request the limiter may be about to reject. That order is
// the same trade RateLimitPublicReadsByAuthState already takes for phk_ tokens,
// and for the same reason: validating after the limiter would make a live feed
// token increment the bucket it is meant to skip.
func skipRateLimitForValidatedFeedToken(limiter func(http.Handler) http.Handler, validateFeedToken func(string) bool) func(http.Handler) http.Handler {
	return limitWhen(limiter, func(r *http.Request) bool {
		return !validatedFeedToken(validateFeedToken, r.URL.EscapedPath())
	})
}
