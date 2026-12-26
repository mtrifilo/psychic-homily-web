package routes

import (
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	systemh "psychic-homily-backend/internal/api/handlers/system"
	"psychic-homily-backend/internal/api/middleware"
	"psychic-homily-backend/internal/respond"
)

// setupSystemRoutes configures system/infrastructure endpoints
func setupSystemRoutes(rc RouteContext) {
	// Liveness: always 200 while the process serves. This is Railway's deploy
	// healthcheck; see health.go for why it must not become dependency-aware.
	// HEAD matters here beyond symmetry — the Dockerfile healthcheck probes
	// with `wget --spider`, which sends HEAD.
	huma.Get(rc.API, "/health", systemh.HealthHandler)
	huma.Head(rc.API, "/health", systemh.HealthHandler)

	// Readiness: 503 when a critical dependency is unreachable. This is the
	// endpoint uptime monitoring watches; nothing restarts on its result. Both
	// are exempt from the public-read rate limiter (see
	// infraPathsExemptFromRateLimit) — that exemption is exact-match, so a
	// rename here needs a matching edit there.
	//
	// Declaring 503 puts the endpoint's defining behavior in the OpenAPI
	// document; without it the generated client types describe only 200 and a
	// generic error, and the status code IS the product here.
	withServiceUnavailable := func(o *huma.Operation) {
		o.Errors = append(o.Errors, http.StatusServiceUnavailable)
	}
	huma.Get(rc.API, "/health/ready", systemh.ReadinessHandler, withServiceUnavailable)

	// HEAD is registered on both because an external uptime monitor is the
	// intended caller and HEAD is a common probe default (it is what `curl -I`
	// and many load balancers send). Huma routes one method per registration, so
	// without this a HEAD probe gets 405 — which matches no sane alert rule and
	// leaves the monitor permanently reporting a status the operator never
	// configured for. Go discards the body for HEAD, so the handler is unchanged.
	huma.Head(rc.API, "/health/ready", systemh.ReadinessHandler, withServiceUnavailable)

	// The legal versions an account creation must send, readable at run time by
	// a client whose build may predate them. Public and identical for every
	// caller; every sign-up form reads it, so an anonymous read meters on the
	// public-read limiter's sign-in read bucket (signInReadRoutes), not the
	// browsing one.
	huma.Get(rc.API, systemh.LegalVersionsRoute, systemh.LegalVersionsHandler)

	// Unauthenticated write, so a request with a body, and then one past the
	// per-IP budget, is refused before it costs a session lookup. The session is optional and only says
	// whether the visitor is signed in, or an admin, who is not counted.
	visitorActionGroup := huma.NewGroup(rc.API, "")
	visitorActionGroup.UseMiddleware(humaFromHTTP(refuseRequestBody))
	visitorActionGroup.UseMiddleware(humaFromHTTP(ipRateLimiter(middleware.LimiterVisitorAction, middleware.VisitorActionRequestsPerMinute, time.Minute)))
	visitorActionGroup.UseMiddleware(middleware.OptionalHumaJWTMiddleware(rc.SC.JWT))
	huma.Post(visitorActionGroup, systemh.VisitorActionsRoute, systemh.NewVisitorActionHandler(rc.SC.VisitorActions).CountVisitorActionHandler)

	// Plain text for crawlers, so it is registered on the router rather than
	// documented in the OpenAPI spec. Exempt from the public-read rate limiter
	// (see infraPathsExemptFromRateLimit).
	rc.Router.Get(systemh.RobotsTxtRoute, systemh.RobotsTxtHandler)
	rc.Router.Head(systemh.RobotsTxtRoute, systemh.RobotsTxtHandler)

	// OpenAPI specification endpoint
	api := rc.API
	rc.Router.Get("/openapi.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		respond.SafeEncode(r.Context(), w, api.OpenAPI())
	})
}

// refuseRequestBody answers 413 to a request that carries a body, for a route
// that takes none, and drops the connection. net/http reads what is left of a
// body both before it answers and before it closes, so a client that declares
// one and never sends it would otherwise hold the connection open:
// "Connection: close" ends the first wait and the passed read deadline the
// second.
func refuseRequestBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength != 0 {
			// An error means the writer has no deadline to set, and the
			// request is refused all the same.
			_ = http.NewResponseController(w).SetReadDeadline(time.Now())
			w.Header().Set("Connection", "close")
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		next.ServeHTTP(w, r)
	})
}
