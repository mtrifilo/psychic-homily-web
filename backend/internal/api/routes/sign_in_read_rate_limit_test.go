package routes

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"psychic-homily-backend/internal/api/middleware"
	"psychic-homily-backend/internal/config"
	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services/auth"
	usersvc "psychic-homily-backend/internal/services/user"
)

// The other tests here loop over signInReadRoutes, so they prove only that its
// members behave. This pins WHICH routes are members, written as the literal
// paths the frontend's sign-in pages fetch, so dropping one (/legal/versions is
// outside /auth/, where no sweep can see it) fails here.
func TestSignInReadRoutesAreExactlyTheSignInPagesReads(t *testing.T) {
	want := []string{"/legal/versions", "/auth/oauth/pending-signup", "/auth/oauth/pending-link"}
	got := slices.Clone(signInReadRoutes)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("signInReadRoutes = %v, want %v: a route the signed-out sign-in pages read belongs here, "+
			"and nothing a browsing page reads for its content does", got, want)
	}
}

// signInReadTestBrowsingPath is an ordinary anonymous browsing read, the kind a
// home or entity page makes, used to spend the browsing bucket.
const signInReadTestBrowsingPath = "/shows/upcoming"

// getFromWith is a GET from ip carrying whatever credential set adds, for the
// callers serveFrom cannot express.
func getFromWith(handler http.Handler, path, ip string, set func(*http.Request)) int {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.RemoteAddr = ip
	set(req)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	return rr.Code
}

// exhaustBrowsingBucket spends ip's anonymous browsing bucket and confirms the
// next browsing read is refused, so a later assertion is made against a bucket
// that is really spent.
func exhaustBrowsingBucket(t *testing.T, handler http.Handler, ip string) {
	t.Helper()
	for i := 0; i < middleware.APIRequestsPerMinute; i++ {
		if code := serveFrom(handler, http.MethodGet, signInReadTestBrowsingPath, ip).Code; code != http.StatusOK {
			t.Fatalf("browsing read %d within the anonymous cap: status = %d, want 200", i, code)
		}
	}
	if code := serveFrom(handler, http.MethodGet, signInReadTestBrowsingPath, ip).Code; code != http.StatusTooManyRequests {
		t.Fatalf("browsing read past the anonymous cap: status = %d, want 429", code)
	}
}

// exhaustSignInReadBucket spends ip's sign-in read bucket across every sign-in
// read, and confirms the next one is refused with the limiter's own window.
func exhaustSignInReadBucket(t *testing.T, handler http.Handler, ip string) {
	t.Helper()
	for i := 0; i < middleware.SignInReadRequestsPerMinute; i++ {
		path := signInReadRoutes[i%len(signInReadRoutes)]
		if code := serveFrom(handler, http.MethodGet, path, ip).Code; code != http.StatusOK {
			t.Fatalf("sign-in read %d (%s) within its cap: status = %d, want 200", i, path, code)
		}
	}
	rr := serveFrom(handler, http.MethodGet, signInReadRoutes[0], ip)
	if rr.Code != http.StatusTooManyRequests {
		t.Fatalf("sign-in read past its cap: status = %d, want 429", rr.Code)
	}
	if got := rr.Header().Get("Retry-After"); got != "60" {
		t.Errorf("sign-in read refusal: Retry-After = %q, want 60", got)
	}
}

// Browsing can never refuse a sign-in: with an address's anonymous browsing
// bucket spent, every sign-in read from that address still answers.
func TestSignInReadsAnswerWithTheBrowsingBucketExhausted(t *testing.T) {
	handler := PublicReadRateLimiter(nil, nil, nil, enableEnv)(okRoutesHandler())
	const ip = "203.0.113.10:1"
	exhaustBrowsingBucket(t, handler, ip)

	for _, path := range signInReadRoutes {
		if code := serveFrom(handler, http.MethodGet, path, ip).Code; code != http.StatusOK {
			t.Errorf("GET %s with the browsing bucket spent: status = %d, want 200", path, code)
		}
	}
}

// The sign-in reads are bounded by their own per-IP counter, shared across the
// routes, and spending it leaves the browsing bucket of the same address whole.
func TestSignInReadsHaveTheirOwnBound(t *testing.T) {
	handler := PublicReadRateLimiter(nil, nil, nil, enableEnv)(okRoutesHandler())
	const ip = "203.0.113.11:1"
	exhaustSignInReadBucket(t, handler, ip)

	for _, path := range signInReadRoutes {
		if code := serveFrom(handler, http.MethodGet, path, ip).Code; code != http.StatusTooManyRequests {
			t.Errorf("GET %s past the shared sign-in cap: status = %d, want 429", path, code)
		}
	}
	// The sign-in reads spent nothing from the browsing bucket.
	exhaustBrowsingBucket(t, handler, ip)

	// The counter is per address.
	if code := serveFrom(handler, http.MethodGet, signInReadRoutes[0], "203.0.113.12:1").Code; code != http.StatusOK {
		t.Errorf("sign-in read from another address: status = %d, want 200", code)
	}
}

// Only the anonymous state is split by route. A session, a validated API token
// or the server-read secret is routed as on any other read: none of them is
// refused by a spent sign-in bucket, and a session's sign-in reads do not spend
// it.
func TestSignInReadsKeepAuthStateRouting(t *testing.T) {
	cfg := &config.Config{JWT: config.JWTConfig{SecretKey: "test-secret-key-for-routes-unit-32c", Expiry: 24}}
	jwtService := auth.NewJWTService(nil, cfg, usersvc.NewUserService(nil))
	token, err := jwtService.CreateToken(&authm.User{ID: 9})
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	const apiToken = "phk_validated-ingest"
	const secret = "routes-server-read-secret-0123456789"

	newHandler := func() http.Handler {
		return PublicReadRateLimiter(jwtService, func(tok string) bool { return tok == apiToken }, nil, serverReadEnv(secret))(okRoutesHandler())
	}
	callers := []struct {
		name string
		set  func(*http.Request)
	}{
		{"session", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }},
		{"API token", func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+apiToken) }},
		{"server read", func(r *http.Request) { r.Header.Set(middleware.ServerReadSecretHeader, secret) }},
	}

	t.Run("a spent sign-in bucket refuses none of them", func(t *testing.T) {
		handler := newHandler()
		const ip = "203.0.113.20:1"
		exhaustSignInReadBucket(t, handler, ip)
		for _, caller := range callers {
			for _, path := range signInReadRoutes {
				if code := getFromWith(handler, path, ip, caller.set); code != http.StatusOK {
					t.Errorf("%s GET %s with the sign-in bucket spent: status = %d, want 200", caller.name, path, code)
				}
			}
		}
	})

	t.Run("their sign-in reads spend none of it", func(t *testing.T) {
		for i, caller := range callers {
			handler := newHandler()
			ip := fmt.Sprintf("203.0.113.%d:1", 30+i)
			// A full sign-in bucket's worth: had these spent it, the anonymous
			// read below would be refused. Not one more, so the session caller
			// stays within its own per-user cap.
			for j := 0; j < middleware.SignInReadRequestsPerMinute; j++ {
				path := signInReadRoutes[j%len(signInReadRoutes)]
				if code := getFromWith(handler, path, ip, caller.set); code != http.StatusOK {
					t.Fatalf("%s sign-in read %d (%s): status = %d, want 200", caller.name, j, path, code)
				}
			}
			if code := serveFrom(handler, http.MethodGet, signInReadRoutes[0], ip).Code; code != http.StatusOK {
				t.Errorf("anonymous sign-in read after %s reads from the same address: status = %d, want 200", caller.name, code)
			}
		}
	})
}

// Only the exact routing path earns the sign-in bucket. Any other spelling, and
// any path beneath one, meters on the browsing bucket like the rest of the
// site.
func TestOtherSpellingsOfSignInReadsMeterOnTheBrowsingBucket(t *testing.T) {
	handler := PublicReadRateLimiter(nil, nil, nil, enableEnv)(okRoutesHandler())
	const ip = "203.0.113.40:1"
	exhaustBrowsingBucket(t, handler, ip)

	for _, path := range []string{
		"/legal/versions/",
		"/legal%2Fversions",
		"/legal/version%73",
		"/auth/oauth/pending-link/extra",
		"/auth/oauth/pending-signup/",
		"/auth/oauth/pending",
	} {
		if code := serveFrom(handler, http.MethodGet, path, ip).Code; code != http.StatusTooManyRequests {
			t.Errorf("GET %s with the browsing bucket spent: status = %d, want 429 (only the exact route is a sign-in read)", path, code)
		}
	}
}
