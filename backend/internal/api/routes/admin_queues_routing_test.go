package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services"
	"psychic-homily-backend/internal/testutil"
)

// TestAdminQueueRoutes pins the paged admin queues at the router: each one sits
// behind rc.Admin, and huma bounds limit and offset before the handler runs.
func TestAdminQueueRoutes(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	td := testutil.SetupTestPostgres(t)
	defer td.Cleanup()

	cfg := testConfig()
	sc := services.NewServiceContainer(td.DB, cfg)
	router := chi.NewRouter()
	SetupRoutes(router, sc, cfg)

	mint := func(u *authm.User) string {
		token, err := sc.JWT.CreateToken(u)
		if err != nil {
			t.Fatalf("mint token: %v", err)
		}
		return token
	}
	regular := mint(testhelpers.CreateTestUser(td.DB))
	admin := mint(testhelpers.CreateAdminUser(td.DB))

	check := func(path, token string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != want {
			t.Errorf("GET %s = %d, want %d; body: %s", path, w.Code, want, w.Body.String())
		}
	}

	paged := []string{
		"/admin/shows/pending",
		"/admin/shows/rejected",
		"/admin/reports",
		"/admin/venues/unverified",
		"/admin/users",
		"/admin/audit-logs",
	}
	for _, path := range append([]string{"/admin/shows/pending/filters"}, paged...) {
		check(path, "", http.StatusUnauthorized)
		check(path, regular, http.StatusForbidden)
		check(path, admin, http.StatusOK)
	}
	for _, path := range paged {
		check(path+"?limit=50&offset=100", admin, http.StatusOK)
		check(path+"?limit=101", admin, http.StatusUnprocessableEntity)
		check(path+"?offset=-1", admin, http.StatusUnprocessableEntity)
	}
	check("/admin/shows/pending?source=user&venue_id=1", admin, http.StatusOK)
	check("/admin/shows/pending?source=bogus", admin, http.StatusUnprocessableEntity)
}
