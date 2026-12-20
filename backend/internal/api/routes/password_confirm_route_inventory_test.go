package routes

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"psychic-homily-backend/internal/api/middleware"
)

// The budget on each auth route is chosen by hand at its registration site, and
// nothing in the router says a new route was added. A route that takes the
// account password and lands on bare rc.Protected is unmetered, and no test
// that names the routes it already knows about can see it.
//
// This guard walks the BUILT router and requires every route under /auth/ on a
// method in authInventoryMethods to be written down here, so adding one fails
// until its author says which budget meters it. That is the moment "does this
// one answer a password guess?" gets asked, and for a route a browser navigates
// to, whether its refusal is a page the reader can act on.
//
// What the guard CANNOT see, stated so it is not mistaken for more than it is:
//
//   - It compares the KEYS against the router. Each value is a sentence, not a
//     reading of the middleware chain, because a Huma group binds its
//     middleware inside the operation handler where chi.Walk cannot reach it.
//     A route moved off passwordConfirmGroup and left labelled as though it
//     were still there passes here; what catches that is
//     TestPasswordConfirmRoutesThrottledThroughRouter, which drives every
//     member through the router and needs a database.
//   - It sweeps /auth/ only. The public /unsubscribe/ family registered in
//     auth.go on rc.API and on the chi router is invisible to it.
//   - It names per-route budgets only. Every GET here except the
//     oauthRedirectRoutes also passes the globally mounted public-read limiter
//     when ENABLE_PUBLIC_READ_RATE_LIMITS is on, which no row here records
//     except the sign-in reads, whose bucket within it is the point of the row.
//   - It sees only the routes THIS build registers. setupPasskeyRoutes returns
//     early when rc.SC.WebAuthn is nil, so a route added inside that
//     block, or inside any other conditional registration, is invisible to the
//     sweep on a build where the condition is false.
const authInventoryPrefix = "/auth/"

var authInventoryMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE"}

// Budget names, spelled once so a disposition cannot drift into a typo that
// reads as a different scope. The sizes are read from the constants the mounts
// are built from rather than written out, so a budget retuned in one place
// cannot leave a false number here.
var (
	scopePublicAuth       = fmt.Sprintf("rateLimitedAuthGroup: the %d/min public auth budget", middleware.AuthRequestsPerMinute)
	scopePasswordConfirm  = fmt.Sprintf("passwordConfirmGroup: the shared %d/min password-confirm budget", PasswordConfirmAttemptsPerMinute)
	scopePasskey          = fmt.Sprintf("passkeyGroup: the %d/min passkey budget", middleware.PasskeyRequestsPerMinute)
	scopePasskeySignup    = fmt.Sprintf("signupBeginGroup: its own %d/min passkey sign-up begin budget", middleware.PasskeySignupBeginRequestsPerMinute)
	scopePasskeyRegister  = fmt.Sprintf("registerBeginGroup: its own %d/min passkey register begin budget per session user, inside it a %d/min ceiling per client IP across users, behind HumaJWTMiddleware", middleware.PasskeyRegisterBeginRequestsPerMinute, middleware.PasskeyRegisterBeginIPCeilingPerMinute)
	scopeResendSized      = fmt.Sprintf("its own limiter at the %d/min verification-resend size", VerificationResendPerMinute)
	scopeSetPassword      = fmt.Sprintf("setPasswordGroup: its own limiter at the %d/min password-confirm size", PasswordConfirmAttemptsPerMinute)
	scopeResetSend        = fmt.Sprintf("resetSendLimiter: one %d/min counter shared by the signed-out reset request and the signed-in send-own", VerificationResendPerMinute)
	scopeProtectedNoLimit = "rc.Protected with no per-route limiter"
	scopeAdminNoLimit     = "rc.Admin with no per-route limiter"
	scopePublicNoLimit    = "rc.API with no per-route limiter"
	scopeSignInRead       = fmt.Sprintf("rc.API with no per-route limiter; when anonymous, the public-read limiter's own %d/min sign-in read bucket (signInReadRoutes), not the browsing one", middleware.SignInReadRequestsPerMinute)
	scopeLenient          = "lenientGroup: the refresh path, no per-route limiter"
	scopeOAuthRedirect    = fmt.Sprintf("the OAuth redirect chi group: its own %d/min budget, refused by redirect, exempt from the public-read limiter", middleware.OAuthRedirectRequestsPerMinute)
	scopeOAuthLink        = fmt.Sprintf("the OAuth redirect chi group: its own %d/min budget, refused by redirect to Settings, exempt from the public-read limiter, ahead of JWTMiddleware", middleware.OAuthRedirectRequestsPerMinute)
	scopeAppleSignIn      = fmt.Sprintf("appleSignInGroup: its own %d/min budget, refused with the JSON 429", middleware.AppleSignInRequestsPerMinute)
)

// authRouteRateLimitScope disposes of every route the router serves under
// /auth/ on a method in authInventoryMethods, keyed "METHOD /path".
//
// The rows reading scopePasswordConfirm must name the same routes as
// passwordConfirmBudgetRoutes; TestPasswordConfirmDispositionsCoverTheBudget
// requires that, and the throttle test drives each of those through the router.
// No other row carries an assertion beyond its own presence.
var authRouteRateLimitScope = map[string]string{
	"GET /auth/login/{provider}":    scopeOAuthRedirect,
	"GET /auth/callback/{provider}": scopeOAuthRedirect,
	"GET /auth/link/{provider}":     scopeOAuthLink,

	"GET /auth/profile":                  scopeProtectedNoLimit,
	"GET /auth/profile/advancement":      scopeProtectedNoLimit,
	"GET /auth/profile/contributions":    scopeProtectedNoLimit,
	"GET /auth/profile/contributor":      scopeProtectedNoLimit,
	"GET /auth/profile/sections":         scopeProtectedNoLimit,
	"GET /auth/account/deletion-summary": scopeProtectedNoLimit,
	"GET /auth/account/export":           scopeProtectedNoLimit,
	"GET /auth/oauth/accounts":           scopeProtectedNoLimit,
	"GET /auth/oauth/pending-signup":     scopeSignInRead,
	"GET /auth/oauth/pending-link":       scopeSignInRead,
	"GET /auth/passkey/credentials":      scopeProtectedNoLimit,
	"GET /auth/preferences/alerts":       scopeProtectedNoLimit,
	"GET /auth/collections":              scopeProtectedNoLimit,
	"GET /auth/collections/contains":     scopeProtectedNoLimit,
	"GET /auth/crates":                   scopeProtectedNoLimit,
	"GET /auth/crates/contains":          scopeProtectedNoLimit,

	"POST /auth/login":                             scopePublicAuth,
	"POST /auth/register":                          scopePublicAuth,
	"POST /auth/oauth/finish-signup":               scopePublicAuth,
	"POST /auth/oauth/link-by-email":               scopePublicAuth,
	"POST /auth/magic-link/send":                   scopePublicAuth,
	"POST /auth/magic-link/verify":                 scopePublicAuth,
	"POST /auth/apple/callback":                    scopeAppleSignIn,
	"POST /auth/recover-account":                   scopePublicAuth,
	"POST /auth/password-reset/request":            scopeResetSend,
	"POST /auth/password-reset/send-own":           scopeResetSend,
	"POST /auth/password-reset/check":              scopePublicAuth,
	"POST /auth/password-reset/complete":           scopePublicAuth,
	"POST /auth/recover-account/request":           scopePublicAuth,
	"POST /auth/recover-account/confirm":           scopePublicAuth,
	"POST /auth/change-password":                   scopePasswordConfirm,
	"POST /auth/account/delete":                    scopePasswordConfirm,
	"POST /auth/password":                          scopeSetPassword,
	"POST /auth/passkey/login/begin":               scopePasskey,
	"POST /auth/passkey/login/finish":              scopePasskey,
	"POST /auth/passkey/signup/begin":              scopePasskeySignup,
	"POST /auth/passkey/signup/finish":             scopePasskey,
	"POST /auth/verify-email/send":                 scopeResendSized,
	"POST /auth/oauth/link-token":                  scopeResendSized,
	"POST /auth/sessions/sign-out-everywhere-else": scopeResendSized,
	"POST /auth/passkey/register/begin":            scopePasskeyRegister,
	"POST /auth/passkey/register/finish":           scopeProtectedNoLimit,
	"POST /auth/profile/sections":                  scopeProtectedNoLimit,
	"POST /auth/logout":                            scopePublicNoLimit,
	"POST /auth/verify-email/confirm":              scopePublicNoLimit,
	"POST /auth/unsubscribe/show-reminders":        scopePublicNoLimit,
	"POST /auth/cli-token":                         scopeAdminNoLimit,
	"POST /auth/refresh":                           scopeLenient,

	"PATCH /auth/profile":            scopeProtectedNoLimit,
	"PATCH /auth/profile/privacy":    scopeProtectedNoLimit,
	"PATCH /auth/profile/visibility": scopeProtectedNoLimit,

	"PATCH /auth/preferences/alert-defaults":           scopeProtectedNoLimit,
	"PATCH /auth/preferences/collection-digest":        scopeProtectedNoLimit,
	"PATCH /auth/preferences/comment-notifications":    scopeProtectedNoLimit,
	"PATCH /auth/preferences/default-reply-permission": scopeProtectedNoLimit,
	"PATCH /auth/preferences/nameplate":                scopeProtectedNoLimit,
	"PATCH /auth/preferences/scene-digest":             scopeProtectedNoLimit,
	"PATCH /auth/preferences/show-reminders":           scopeProtectedNoLimit,
	"PATCH /auth/preferences/tier-edit-notifications":  scopeProtectedNoLimit,

	"PUT /auth/preferences/chart-defaults":  scopeProtectedNoLimit,
	"PUT /auth/preferences/first-save-hint": scopeProtectedNoLimit,
	"PUT /auth/preferences/favorite-cities": scopeProtectedNoLimit,
	"PUT /auth/preferences/home-layout":     scopeProtectedNoLimit,
	"PUT /auth/preferences/home-metro":      scopeProtectedNoLimit,
	"PUT /auth/preferences/nav-shortcuts":   scopeProtectedNoLimit,

	"PUT /auth/profile/sections/{section_id}":          scopeProtectedNoLimit,
	"DELETE /auth/preferences/home-layout":             scopeProtectedNoLimit,
	"DELETE /auth/preferences/nav-shortcuts":           scopeProtectedNoLimit,
	"DELETE /auth/profile/sections/{section_id}":       scopeProtectedNoLimit,
	"DELETE /auth/oauth/accounts/{provider}":           scopeProtectedNoLimit,
	"DELETE /auth/passkey/credentials/{credential_id}": scopeProtectedNoLimit,
}

func TestEveryAuthRouteHasARateLimitDisposition(t *testing.T) {
	sweep := sweepAuthDispositions(chiRoutes(t, newTestRouter(t)))

	for _, key := range sweep.unrecorded {
		t.Errorf("the router serves %q and no budget is written down for it: "+
			"record the group it is REGISTERED on, reading auth.go rather than copying a "+
			"neighbouring constant, since a wrong sentence here passes this test and "+
			"misleads the next reader; if it takes the account password it belongs on "+
			"passwordConfirmGroup", key)
	}
	for _, key := range sweep.stale {
		t.Errorf("%q is dispositioned here but the router no longer serves it: "+
			"a stale entry hides the next route that takes its place", key)
	}
	if !sweep.passkeySwept {
		t.Log("this build registered no passkey routes, so their dispositions were not swept")
	}
}

// authDispositionSweep is what comparing a router's routes against
// authRouteRateLimitScope finds. Both lists are sorted.
type authDispositionSweep struct {
	// unrecorded are served routes with no disposition.
	unrecorded []string
	// stale are dispositions for routes the router does not serve.
	stale []string
	// passkeySwept is false when the router serves no passkey route at all, in
	// which case the passkey rows are neither required nor reported stale.
	passkeySwept bool
}

// sweepAuthDispositions compares the routes chiRoutes returns, under
// authInventoryPrefix on a method in authInventoryMethods, against
// authRouteRateLimitScope.
//
// The passkey routes are registered only when the WebAuthn service built, so
// on a build without it every passkey row would read as stale and the guard
// would go red over configuration rather than over routing. Absent as a block
// is the condition being false; absent one at a time is a real stale row.
func sweepAuthDispositions(routes map[string][]string) authDispositionSweep {
	var sweep authDispositionSweep

	served := map[string]bool{}
	for _, method := range authInventoryMethods {
		for _, pattern := range routes[method] {
			if !strings.HasPrefix(pattern, authInventoryPrefix) {
				continue
			}
			key := method + " " + pattern
			served[key] = true
			if _, ok := authRouteRateLimitScope[key]; !ok {
				sweep.unrecorded = append(sweep.unrecorded, key)
			} else if isPasskeyRoute(key) {
				sweep.passkeySwept = true
			}
		}
	}

	for key := range authRouteRateLimitScope {
		if served[key] {
			continue
		}
		if isPasskeyRoute(key) && !sweep.passkeySwept {
			continue
		}
		sweep.stale = append(sweep.stale, key)
	}
	sort.Strings(sweep.unrecorded)
	sort.Strings(sweep.stale)
	return sweep
}

// A GET under /auth/ that answers without a session is a step on the way to
// one, so the anonymous browsing budget must not be able to refuse it: it is
// either an OAuth redirect (exempt from the public-read limiter, on its own
// budget) or a sign-in read. No GET row may read scopePublicNoLimit, and the
// sign-in read rows must be exactly the /auth/ entries of signInReadRoutes, so
// writing a new signed-out GET down here forces adding it to that list.
func TestPublicAuthReadsAreSignInReads(t *testing.T) {
	// The scopes a GET under /auth/ may carry. Each says how the browsing
	// budget is kept off it: a session is required first, or it is exempt from
	// the public-read limiter, or it is a sign-in read.
	allowedGETScopes := map[string]bool{
		scopeProtectedNoLimit: true,
		scopeAdminNoLimit:     true,
		scopeOAuthRedirect:    true,
		scopeOAuthLink:        true,
		scopeSignInRead:       true,
	}
	dispositioned := map[string]bool{}
	for key, scope := range authRouteRateLimitScope {
		path, isGET := strings.CutPrefix(key, "GET ")
		if !isGET {
			continue
		}
		if !allowedGETScopes[scope] {
			t.Errorf("%q is recorded as %q: a GET under /auth/ that answers signed out belongs in "+
				"signInReadRoutes with scopeSignInRead, or behind a session", key, scope)
		}
		if scope == scopeSignInRead {
			dispositioned[path] = true
		}
	}

	listed := map[string]bool{}
	for _, path := range signInReadRoutes {
		if strings.HasPrefix(path, authInventoryPrefix) {
			listed[path] = true
		}
	}
	for path := range dispositioned {
		if !listed[path] {
			t.Errorf("GET %s is recorded on the sign-in read bucket but signInReadRoutes does not list it, "+
				"so it meters on the browsing bucket", path)
		}
	}
	for path := range listed {
		if !dispositioned[path] {
			t.Errorf("signInReadRoutes lists %s but its disposition here does not say scopeSignInRead", path)
		}
	}
}

// On a build whose WebAuthn service did not build, setupPasskeyRoutes
// registers nothing, and the sweep has to skip the passkey rows as a block
// rather than report each one stale.
func TestAuthDispositionSweepSkipsPasskeyRowsWithoutWebAuthn(t *testing.T) {
	cfg := testConfig()
	sc := testContainer(cfg)
	sc.WebAuthn = nil
	router := chi.NewRouter()
	SetupRoutes(router, sc, cfg)
	routes := chiRoutes(t, router)

	for method, patterns := range routes {
		for _, pattern := range patterns {
			if isPasskeyRoute(method + " " + pattern) {
				t.Errorf("a build without WebAuthn serves %s %s", method, pattern)
			}
		}
	}

	passkeyRows := 0
	for key := range authRouteRateLimitScope {
		if isPasskeyRoute(key) {
			passkeyRows++
		}
	}
	if passkeyRows == 0 {
		t.Fatal("authRouteRateLimitScope has no passkey rows, so there is nothing for the skip to cover")
	}

	sweep := sweepAuthDispositions(routes)
	if sweep.passkeySwept {
		t.Error("the sweep reports passkey rows swept on a build that registered no passkey route")
	}
	if len(sweep.stale) != 0 {
		t.Errorf("the sweep reports %v stale on a build without WebAuthn; the %d passkey rows should be skipped as a block "+
			"and every other row is served", sweep.stale, passkeyRows)
	}
	if len(sweep.unrecorded) != 0 {
		t.Errorf("the sweep reports %v with no disposition on a build without WebAuthn", sweep.unrecorded)
	}
}

// The block skip must not hide a single passkey row the router stopped
// serving while the rest are still registered.
func TestAuthDispositionSweepReportsOneMissingPasskeyRoute(t *testing.T) {
	const dropped = "/auth/passkey/register/finish"
	routes := chiRoutes(t, newTestRouter(t))

	var kept []string
	for _, pattern := range routes["POST"] {
		if pattern != dropped {
			kept = append(kept, pattern)
		}
	}
	if len(kept) == len(routes["POST"]) {
		t.Fatalf("the router does not serve POST %s, so dropping it proves nothing", dropped)
	}
	routes["POST"] = kept

	sweep := sweepAuthDispositions(routes)
	if !sweep.passkeySwept {
		t.Fatal("the sweep skipped the passkey rows although every other passkey route is served")
	}
	if want := []string{"POST " + dropped}; !slices.Equal(sweep.stale, want) {
		t.Errorf("stale = %v, want %v", sweep.stale, want)
	}
}

// isPasskeyRoute reports whether a disposition key names a route
// setupPasskeyRoutes registers, all of which sit under /auth/passkey/.
func isPasskeyRoute(key string) bool {
	_, path, _ := strings.Cut(key, " ")
	return strings.HasPrefix(path, "/auth/passkey/")
}

// The disposition table and the routes the throttle test drives must name the
// same set. A route mounted on passwordConfirmGroup and left out of
// passwordConfirmBudgetRoutes ships with the budget but with nothing proving it.
func TestPasswordConfirmDispositionsCoverTheBudget(t *testing.T) {
	dispositioned := map[string]bool{}
	for key, scope := range authRouteRateLimitScope {
		if scope == scopePasswordConfirm {
			dispositioned[strings.TrimPrefix(key, "POST ")] = true
		}
	}

	driven := map[string]bool{}
	for _, route := range passwordConfirmBudgetRoutes {
		driven[route.path] = true
	}

	for pattern := range dispositioned {
		if !driven[pattern] {
			t.Errorf("%q is dispositioned onto the password-confirm budget but no test drives it "+
				"through the router; add it to passwordConfirmBudgetRoutes", pattern)
		}
	}
	for pattern := range driven {
		if !dispositioned[pattern] {
			t.Errorf("passwordConfirmBudgetRoutes drives %q but the disposition table does not put it "+
				"on that budget; one of the two is wrong about where the route is mounted", pattern)
		}
	}
}

// passwordConfirmOverReachProbe is the route the throttle test asks for after
// exhausting the budget, to catch a limiter mounted on rc.Protected rather than
// on the child group.
const passwordConfirmOverReachProbe = `huma.Get(rc.Protected, "/auth/preferences/alerts"`

// The probe only proves anything while it is registered AFTER the group: a Huma
// group binds its middleware into an operation as that operation is registered,
// so a route registered earlier answers normally whatever the group is attached
// to.
//
// The property is CALL order. This reads text order inside one function body,
// which stands in for it only while both sites live in that body, so the search
// is bounded to setupProtectedAuthRoutes: hoisting the preference registrations
// into a helper called before it fails here rather than quietly turning the
// over-reach probe into an assertion that cannot fail.
func TestPasswordConfirmOverReachProbeIsRegisteredAfterTheGroup(t *testing.T) {
	const mount = "passwordConfirmGroup := huma.NewGroup("
	const enclosing = "func setupProtectedAuthRoutes(rc RouteContext) {"

	source, err := os.ReadFile("auth.go")
	if err != nil {
		t.Fatalf("read auth.go: %v", err)
	}
	text := string(source)

	bodyAt := strings.Index(text, enclosing)
	if bodyAt < 0 {
		t.Fatalf("auth.go no longer declares %q; the over-reach probe's premise cannot be checked", enclosing)
	}
	body := text[bodyAt:]
	if next := strings.Index(body[len(enclosing):], "\nfunc "); next >= 0 {
		body = body[:len(enclosing)+next]
	}

	mountAt := strings.Index(body, mount)
	if mountAt < 0 {
		t.Fatalf("%s no longer builds %q; the over-reach probe's premise cannot be checked", enclosing, mount)
	}
	// Exactly one, so a commented-out or duplicated registration earlier in the
	// body cannot satisfy the ordering on behalf of the live one.
	if n := strings.Count(body, passwordConfirmOverReachProbe); n != 1 {
		t.Fatalf("%s contains %d occurrences of %q, want exactly 1: with more than one, the ordering "+
			"below is checked against whichever comes first rather than against the registration the "+
			"throttle test calls", enclosing, n, passwordConfirmOverReachProbe)
	}
	probeAt := strings.Index(body, passwordConfirmOverReachProbe)

	if probeAt < mountAt {
		t.Errorf("the over-reach probe is registered before passwordConfirmGroup, so it would answer 200 whether " +
			"the limiter is on the group or on rc.Protected; the throttle test's reach assertion can no longer fail")
	}
}
