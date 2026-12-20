package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"psychic-homily-backend/internal/api/middleware"
)

// The station previews route is served on GET only, by the built router.
func TestRadioStationPreviewsRouteIsServedOnGetOnly(t *testing.T) {
	routes := chiRoutes(t, newTestRouter(t))
	for method, patterns := range routes {
		served := slices.Contains(patterns, RadioStationPreviewsRoute)
		if method == http.MethodGet && !served {
			t.Errorf("the router serves no GET %s", RadioStationPreviewsRoute)
		}
		if method != http.MethodGet && served {
			t.Errorf("the router serves %s %s; the route is a read and only GET belongs on it", method, RadioStationPreviewsRoute)
		}
	}
}

// The route is anonymous: its spec operation declares no security
// requirement, and a request with no credentials reaches the handler.
func TestRadioStationPreviewsRouteIsAnonymous(t *testing.T) {
	router := newTestRouter(t)
	paths := servedSpecPaths(t, router)
	item, ok := paths[RadioStationPreviewsRoute]
	if !ok {
		t.Fatalf("served spec is missing %s", RadioStationPreviewsRoute)
	}
	op, ok := item["get"].(map[string]interface{})
	if !ok {
		t.Fatalf("served spec has no GET operation for %s", RadioStationPreviewsRoute)
	}
	if security, present := op["security"]; present {
		t.Errorf("GET %s declares security %v; it is an anonymous public read", RadioStationPreviewsRoute, security)
	}

	// The test container has no database, so the station read fails. The
	// request must still answer 200 with that station marked, which is also
	// the proof that no auth middleware stands in front of the handler.
	req := httptest.NewRequest(http.MethodGet, RadioStationPreviewsRoute+"?slugs=kexp", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("anonymous GET %s = %d, want 200; body: %s", RadioStationPreviewsRoute, w.Code, w.Body.String())
	}
	var body struct {
		Stations []struct {
			Slug   string `json:"slug"`
			Status string `json:"status"`
		} `json:"stations"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("parse body: %v", err)
	}
	if len(body.Stations) != 1 || body.Stations[0].Slug != "kexp" || body.Stations[0].Status != "error" {
		t.Errorf("stations = %+v, want one kexp entry with status error", body.Stations)
	}
}

// The route holds none of the public-read limiter's exemptions, so an
// anonymous caller spends the ordinary per-IP read budget on it: one request
// per load, metered like any other public read.
func TestRadioStationPreviewsRouteSpendsTheAnonymousReadBudget(t *testing.T) {
	if slices.Contains(infraPathsExemptFromRateLimit, RadioStationPreviewsRoute) {
		t.Fatalf("%s is listed as an infra exemption", RadioStationPreviewsRoute)
	}
	if token := personalFeedTokenFromPath(RadioStationPreviewsRoute); token != "" {
		t.Fatalf("%s reads as a personal-feed path (token %q)", RadioStationPreviewsRoute, token)
	}

	handler := PublicReadRateLimiter(nil, nil, nil, enableEnv)(newTestRouter(t))
	// No slugs: the handler refuses with 422 before any station read. The
	// limiter meters the request either way.
	send := func() int {
		req := httptest.NewRequest(http.MethodGet, RadioStationPreviewsRoute, nil)
		req.RemoteAddr = "7.7.7.90:100"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w.Code
	}
	for i := 0; i < middleware.APIRequestsPerMinute; i++ {
		if code := send(); code == http.StatusTooManyRequests {
			t.Fatalf("request %d of %d was refused with 429; the route should get the whole anonymous budget", i+1, middleware.APIRequestsPerMinute)
		}
	}
	if code := send(); code != http.StatusTooManyRequests {
		t.Errorf("request past the anonymous budget = %d, want 429", code)
	}
}
