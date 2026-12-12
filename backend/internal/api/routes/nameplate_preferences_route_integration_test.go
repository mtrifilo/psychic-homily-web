package routes

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/go-chi/chi/v5"

	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services"
	"psychic-homily-backend/internal/testutil"
)

// PATCH /auth/preferences/nameplate driven through the ROUTER for an account
// that starts with no preferences row: each preference is written alone and
// together, what was written is read back from GET /auth/profile under
// user.preferences, and the refusals (no session, empty body, wrong type) come
// back as refusals with nothing stored.

const nameplateRoute = "/auth/preferences/nameplate"

type nameplateFixture struct {
	router  *chi.Mux
	td      *testutil.TestDatabase
	user    *authm.User
	session string
}

func newNameplateFixture(t *testing.T) *nameplateFixture {
	t.Helper()
	td := testutil.SetupTestPostgres(t)
	t.Cleanup(td.Cleanup)

	cfg := testConfig()
	sc := services.NewServiceContainer(td.DB, cfg)

	email := "nameplate-route@example.com"
	user := &authm.User{Email: &email, IsActive: true, EmailVerified: true}
	if err := td.DB.Create(user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	session, err := sc.JWT.CreateToken(user)
	if err != nil {
		t.Fatalf("mint session: %v", err)
	}

	router := chi.NewRouter()
	SetupRoutes(router, sc, cfg)
	return &nameplateFixture{router: router, td: td, user: user, session: session}
}

type nameplateBody struct {
	NameplateMotion      *bool `json:"nameplate_motion"`
	NameplatePauseButton *bool `json:"nameplate_pause_button"`
}

// patch sends body (raw JSON, "" for none) with the fixture's session, or with
// no session when signedIn is false.
func (f *nameplateFixture) patch(t *testing.T, body string, signedIn bool) (int, nameplateBody, string) {
	t.Helper()
	session := ""
	if signedIn {
		session = f.session
	}
	w := sendAuthed(t, f.router, http.MethodPatch, nameplateRoute, body, "203.0.113.150:1234", session)
	var got nameplateBody
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode %s response: %v; body %s", nameplateRoute, err, w.Body.String())
		}
	}
	return w.Code, got, w.Body.String()
}

// profilePreferences reads user.preferences from GET /auth/profile, nil when
// the payload carries none.
func (f *nameplateFixture) profilePreferences(t *testing.T) *nameplateBody {
	t.Helper()
	w := sendAuthed(t, f.router, http.MethodGet, "/auth/profile", "", "203.0.113.150:1234", f.session)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /auth/profile = %d; body %s", w.Code, w.Body.String())
	}
	var payload struct {
		User struct {
			Preferences *nameplateBody `json:"preferences"`
		} `json:"user"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode profile: %v; body %s", err, w.Body.String())
	}
	return payload.User.Preferences
}

func (f *nameplateFixture) rowCount(t *testing.T) int64 {
	t.Helper()
	var n int64
	if err := f.td.DB.Model(&authm.UserPreferences{}).Where("user_id = ?", f.user.ID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func wantNameplate(t *testing.T, label string, got *nameplateBody, motion, pauseButton bool) {
	t.Helper()
	if got == nil || got.NameplateMotion == nil || got.NameplatePauseButton == nil {
		t.Fatalf("%s: preferences missing or incomplete: %+v", label, got)
	}
	if *got.NameplateMotion != motion || *got.NameplatePauseButton != pauseButton {
		t.Fatalf("%s: (nameplate_motion, nameplate_pause_button) = (%v, %v), want (%v, %v)",
			label, *got.NameplateMotion, *got.NameplatePauseButton, motion, pauseButton)
	}
}

func TestNameplatePreferencesThroughRouter(t *testing.T) {
	f := newNameplateFixture(t)

	// No row yet: the profile carries no preferences object, as for every
	// other preference; the client reads that absence as the defaults.
	if got := f.profilePreferences(t); got != nil {
		t.Fatalf("a user with no preferences row has profile preferences %+v, want none", got)
	}

	refusals := []struct {
		name     string
		body     string
		signedIn bool
		want     int
	}{
		{"no session", `{"nameplate_motion":false}`, false, http.StatusUnauthorized},
		{"empty object", `{}`, true, http.StatusUnprocessableEntity},
		{"both null", `{"nameplate_motion":null,"nameplate_pause_button":null}`, true, http.StatusUnprocessableEntity},
		{"wrong type", `{"nameplate_motion":"off"}`, true, http.StatusUnprocessableEntity},
		{"unknown field only", `{"nameplate":false}`, true, http.StatusUnprocessableEntity},
	}
	for _, r := range refusals {
		code, _, body := f.patch(t, r.body, r.signedIn)
		if code != r.want {
			t.Errorf("%s: status %d, want %d; body %s", r.name, code, r.want, body)
		}
	}
	// No body at all is a client error too, whichever 4xx the framework picks.
	if code, _, body := f.patch(t, "", true); code < 400 || code >= 500 {
		t.Errorf("no body: status %d, want a 4xx; body %s", code, body)
	}
	if n := f.rowCount(t); n != 0 {
		t.Fatalf("refused requests created %d preferences rows, want 0", n)
	}

	steps := []struct {
		name                string
		body                string
		motion, pauseButton bool
	}{
		// First write creates the row; the field not sent stays on.
		{"motion off alone", `{"nameplate_motion":false}`, false, true},
		// The other field alone; motion keeps its stored false.
		{"pause button off alone", `{"nameplate_pause_button":false}`, false, false},
		{"motion on alone", `{"nameplate_motion":true}`, true, false},
		{"both on", `{"nameplate_motion":true,"nameplate_pause_button":true}`, true, true},
		{"both off", `{"nameplate_motion":false,"nameplate_pause_button":false}`, false, false},
	}
	for _, s := range steps {
		code, got, body := f.patch(t, s.body, true)
		if code != http.StatusOK {
			t.Fatalf("%s: status %d; body %s", s.name, code, body)
		}
		wantNameplate(t, s.name+" (response)", &got, s.motion, s.pauseButton)
		wantNameplate(t, s.name+" (profile)", f.profilePreferences(t), s.motion, s.pauseButton)
	}
}
