package routes

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/testutil"
)

// GET /labels/{label_id}/shows over HTTP: the route resolves, the query
// parameters and their defaults reach the service, and the body carries the
// Near and Everywhere groups in the upcoming list's row shape.
func TestLabelShowsEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	td := testutil.SetupTestPostgres(t)
	defer td.Cleanup()

	cfg := testConfig()
	router := chi.NewRouter()
	SetupRoutes(router, services.NewServiceContainer(td.DB, cfg), cfg)

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	slug := "matador-test"
	label := &catalogm.Label{Name: "Matador Test", Slug: &slug}
	must(td.DB.Create(label).Error)
	artist := &catalogm.Artist{Name: "Roster Band"}
	must(td.DB.Create(artist).Error)
	must(td.DB.Exec("INSERT INTO artist_labels (artist_id, label_id) VALUES (?, ?)", artist.ID, label.ID).Error)
	zone := "America/Phoenix"
	venue := &catalogm.Venue{Name: "Test Room", City: "Phoenix", State: "AZ", Verified: true, Timezone: &zone}
	must(td.DB.Create(venue).Error)

	seed := func(city, state string, daysAhead int) uint {
		c, st := city, state
		show := &catalogm.Show{
			Title:     city,
			EventDate: time.Now().AddDate(0, 0, daysAhead),
			City:      &c,
			State:     &st,
			Status:    catalogm.ShowStatusApproved,
		}
		must(td.DB.Create(show).Error)
		must(td.DB.Create(&catalogm.ShowVenue{ShowID: show.ID, VenueID: venue.ID}).Error)
		must(td.DB.Create(&catalogm.ShowArtist{ShowID: show.ID, ArtistID: artist.ID}).Error)
		return show.ID
	}
	phoenix1 := seed("Phoenix", "AZ", 2)
	chicago := seed("Chicago", "IL", 3)
	phoenix2 := seed("Phoenix", "AZ", 4)
	phoenix3 := seed("Phoenix", "AZ", 5)

	type row struct {
		ID          uint              `json:"id"`
		IsCancelled *bool             `json:"is_cancelled"`
		IsSoldOut   *bool             `json:"is_sold_out"`
		Venues      []json.RawMessage `json:"venues"`
		Artists     []json.RawMessage `json:"artists"`
	}
	type group struct {
		Shows *[]row `json:"shows"`
		Total int64  `json:"total"`
	}
	type body struct {
		Near        group `json:"near"`
		Everywhere  group `json:"everywhere"`
		TotalShows  int64 `json:"total_shows"`
		TotalCities int64 `json:"total_cities"`
		Limit       int   `json:"limit"`
		Offset      int   `json:"offset"`
	}
	get := func(t *testing.T, path string, wantStatus int) body {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != wantStatus {
			t.Fatalf("GET %s = %d, want %d; body: %s", path, w.Code, wantStatus, w.Body.String())
		}
		var b body
		if wantStatus == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
				t.Fatalf("parse: %v; body: %s", err, w.Body.String())
			}
		}
		return b
	}
	ids := func(g group) []uint {
		if g.Shows == nil {
			t.Fatalf("shows serialised as null, want an array")
		}
		out := []uint{}
		for _, r := range *g.Shows {
			out = append(out, r.ID)
		}
		return out
	}
	equal := func(t *testing.T, what string, got, want []uint) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s = %v, want %v", what, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%s = %v, want %v", what, got, want)
			}
		}
	}

	t.Run("near and everywhere by slug", func(t *testing.T) {
		b := get(t, "/labels/matador-test/shows?cities=Phoenix,AZ&near_limit=1&limit=2", http.StatusOK)
		equal(t, "near", ids(b.Near), []uint{phoenix1})
		equal(t, "everywhere", ids(b.Everywhere), []uint{chicago, phoenix2})
		if b.Near.Total != 3 || b.Everywhere.Total != 3 || b.TotalShows != 4 || b.TotalCities != 2 {
			t.Fatalf("totals = near %d, everywhere %d, shows %d, cities %d; want 3, 3, 4, 2",
				b.Near.Total, b.Everywhere.Total, b.TotalShows, b.TotalCities)
		}
		if b.Limit != 2 || b.Offset != 0 {
			t.Fatalf("limit %d offset %d, want 2 and 0", b.Limit, b.Offset)
		}
		r := (*b.Near.Shows)[0]
		if r.IsCancelled == nil || r.IsSoldOut == nil || len(r.Venues) != 1 || len(r.Artists) != 1 {
			t.Fatalf("row lacks the upcoming list's fields: %+v", r)
		}
	})

	t.Run("second page by id", func(t *testing.T) {
		b := get(t, "/labels/"+strconv.FormatUint(uint64(label.ID), 10)+"/shows?cities=Phoenix,AZ&near_limit=1&limit=2&offset=2", http.StatusOK)
		equal(t, "near", ids(b.Near), []uint{phoenix1})
		equal(t, "everywhere", ids(b.Everywhere), []uint{phoenix3})
	})

	t.Run("defaults", func(t *testing.T) {
		b := get(t, "/labels/matador-test/shows", http.StatusOK)
		equal(t, "near", ids(b.Near), []uint{})
		equal(t, "everywhere", ids(b.Everywhere), []uint{phoenix1, chicago, phoenix2, phoenix3})
		if b.Limit != 10 {
			t.Fatalf("default limit = %d, want 10", b.Limit)
		}
		b = get(t, "/labels/matador-test/shows?cities=Phoenix,AZ", http.StatusOK)
		equal(t, "default near cap", ids(b.Near), []uint{phoenix1, phoenix2})
	})

	t.Run("one roster artist", func(t *testing.T) {
		b := get(t, fmt.Sprintf("/labels/matador-test/shows?artist_id=%d", artist.ID), http.StatusOK)
		equal(t, "everywhere", ids(b.Everywhere), []uint{phoenix1, chicago, phoenix2, phoenix3})
		b = get(t, fmt.Sprintf("/labels/matador-test/shows?artist_id=%d", artist.ID+1000), http.StatusOK)
		equal(t, "everywhere", ids(b.Everywhere), []uint{})
		get(t, "/labels/matador-test/shows?artist_id=99999999999", http.StatusUnprocessableEntity)
	})

	t.Run("touring artists", func(t *testing.T) {
		raw := func(path string, wantStatus int) string {
			t.Helper()
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
			if w.Code != wantStatus {
				t.Fatalf("GET %s = %d, want %d; body: %s", path, w.Code, wantStatus, w.Body.String())
			}
			return w.Body.String()
		}
		var b struct {
			Near struct {
				Artists      []contracts.LabelTouringArtist `json:"artists"`
				TotalArtists int64                          `json:"total_artists"`
				TotalShows   int64                          `json:"total_shows"`
			} `json:"near"`
			Everywhere   []contracts.LabelTouringArtist `json:"everywhere"`
			TotalArtists int64                          `json:"total_artists"`
			TotalShows   int64                          `json:"total_shows"`
			TotalCities  int64                          `json:"total_cities"`
		}
		must(json.Unmarshal([]byte(raw("/labels/matador-test/touring-artists?cities=Chicago,IL", http.StatusOK)), &b))
		if len(b.Near.Artists) != 1 || b.Near.Artists[0].Show.ID != chicago || b.Near.Artists[0].OtherShowCount != 3 || b.Everywhere == nil || len(b.Everywhere) != 0 {
			t.Fatalf("touring artists = %+v", b)
		}
		if b.Near.TotalArtists != 1 || b.Near.TotalShows != 1 || b.TotalArtists != 1 || b.TotalShows != 4 || b.TotalCities != 2 {
			t.Fatalf("totals = %+v", b)
		}
		raw("/labels/no-such-label/touring-artists", http.StatusNotFound)
		raw("/labels/999999/touring-artists", http.StatusNotFound)
		raw("/labels/matador-test/touring-artists?limit=0", http.StatusUnprocessableEntity)
		raw("/labels/matador-test/touring-artists?near_limit=101", http.StatusUnprocessableEntity)
	})

	t.Run("roster order", func(t *testing.T) {
		for path, want := range map[string]int{"sort=name": http.StatusOK, "sort=soonest": http.StatusOK, "sort=bogus": http.StatusUnprocessableEntity} {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/labels/matador-test/artists?limit=10&"+path, nil))
			if w.Code != want {
				t.Fatalf("%s = %d, want %d", path, w.Code, want)
			}
		}
	})

	t.Run("missing label", func(t *testing.T) {
		get(t, "/labels/999999/shows", http.StatusNotFound)
		get(t, "/labels/no-such-label/shows", http.StatusNotFound)
	})

	t.Run("out-of-bounds params", func(t *testing.T) {
		get(t, "/labels/matador-test/shows?limit=0", http.StatusUnprocessableEntity)
		get(t, "/labels/matador-test/shows?limit=101", http.StatusUnprocessableEntity)
		get(t, "/labels/matador-test/shows?near_limit=-1", http.StatusUnprocessableEntity)
		get(t, "/labels/matador-test/shows?near_limit=101", http.StatusUnprocessableEntity)
		get(t, "/labels/matador-test/shows?offset=-1", http.StatusUnprocessableEntity)
	})
}
