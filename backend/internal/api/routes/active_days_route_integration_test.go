package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	"psychic-homily-backend/internal/config"
	"psychic-homily-backend/internal/services"
	"psychic-homily-backend/internal/testutil"
)

// Through the built router, against a real database and the real background
// writer: which requests leave a row in user_active_days, and that a failing
// write leaves the profile response as it was.
func TestActiveDaysThroughRouter(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	td := testutil.SetupTestPostgres(t)
	defer td.Cleanup()

	cfg := testConfig()
	sc := services.NewServiceContainer(td.DB, cfg)
	// HumaJWTMiddleware validates API tokens on the process-wide handle it
	// reads when the router is built, so it is pointed at this database first.
	prev := db.DB
	db.DB = td.DB
	t.Cleanup(func() { db.DB = prev })
	router := chi.NewRouter()
	SetupRoutes(router, sc, cfg)

	send := func(path string, credential func(*http.Request)) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if credential != nil {
			credential(req)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s = %d; body: %s", path, w.Code, w.Body.String())
		}
		return w
	}
	cookie := func(session string) func(*http.Request) {
		return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: config.AuthCookieName, Value: session}) }
	}
	bearer := func(token string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }
	}
	rowsOf := func(userID uint) int64 {
		t.Helper()
		var n int64
		if err := td.DB.Raw(`SELECT COUNT(*) FROM user_active_days WHERE user_id = ?`, userID).Scan(&n).Error; err != nil {
			t.Fatalf("count active days: %v", err)
		}
		return n
	}
	awaitRow := func(userID uint) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for rowsOf(userID) == 0 {
			if time.Now().After(deadline) {
				t.Fatalf("no active day recorded for account %d within 5s", userID)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}

	// API tokens validate only for an admin owner.
	quiet := testhelpers.CreateAdminUser(td.DB)
	apiToken, err := sc.APIToken.CreateToken(quiet.ID, nil, 1)
	if err != nil {
		t.Fatalf("mint API token: %v", err)
	}
	feed, err := sc.Calendar.CreateToken(quiet.ID, nil, "http://localhost:8080")
	if err != nil {
		t.Fatalf("mint calendar token: %v", err)
	}
	send("/auth/profile", bearer(apiToken.Token))
	send(strings.Replace(savedShowsFeedRoute, "{token}", feed.Token, 1), nil)
	send("/auth/profile?background=true", cookie(mintToken(t, sc, quiet)))

	browser := testhelpers.CreateTestUser(td.DB)
	send("/auth/profile", cookie(mintToken(t, sc, browser)))
	awaitRow(browser.ID)
	app := testhelpers.CreateTestUser(td.DB)
	send("/auth/profile", bearer(mintToken(t, sc, app)))
	awaitRow(app.ID)

	// The writer has one worker and runs in order, so the rows above landing
	// means anything the quiet account had queued before them has landed too.
	if n := rowsOf(quiet.ID); n != 0 {
		t.Errorf("an API token, a calendar feed read and a background read recorded %d days, want 0", n)
	}

	// The same account's profile with the write working and with it failing.
	profile := func(w *httptest.ResponseRecorder) string {
		t.Helper()
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode %q: %v", w.Body.String(), err)
		}
		delete(body, "request_id")
		out, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		return string(out)
	}
	fresh := testhelpers.CreateTestUser(td.DB)
	session := cookie(mintToken(t, sc, fresh))
	want := profile(send("/auth/profile?background=true", session))
	if err := td.DB.Exec(`DROP TABLE user_active_days`).Error; err != nil {
		t.Fatalf("drop table: %v", err)
	}
	if got := profile(send("/auth/profile", session)); got != want {
		t.Errorf("profile with the write failing = %s, want %s", got, want)
	}
}
