package routes

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services"
	"psychic-homily-backend/internal/testutil"
)

// GET /labels with include_upcoming and sort, and GET /labels/near-show-counts,
// over HTTP: the parameters reach the service, the bodies carry [] and never
// null, and the static segment is not read as a label slug.
func TestLabelListUpcomingEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	td := testutil.SetupTestPostgres(t)
	defer td.Cleanup()

	cfg := testConfig()
	router := chi.NewRouter()
	SetupRoutes(router, services.NewServiceContainer(td.DB, cfg), cfg)

	newLabel := func(name, slug string) uint {
		l := &catalogm.Label{Name: name, Slug: &slug}
		require.NoError(t, td.DB.Create(l).Error)
		return l.ID
	}
	empty, busy := newLabel("Aaa Empty", "aaa-empty"), newLabel("Zzz Busy", "zzz-busy")
	artistSlug, city, state, zone := "busy-band", "Phoenix", "AZ", "America/Phoenix"
	artist := &catalogm.Artist{Name: "Busy Band", Slug: &artistSlug}
	require.NoError(t, td.DB.Create(artist).Error)
	require.NoError(t, td.DB.Exec("INSERT INTO artist_labels (artist_id, label_id) VALUES (?, ?)", artist.ID, busy).Error)
	venue := &catalogm.Venue{Name: "Test Room", City: city, State: state, Verified: true, Timezone: &zone}
	require.NoError(t, td.DB.Create(venue).Error)
	show := &catalogm.Show{Title: "Show", EventDate: time.Now().AddDate(0, 0, 3), City: &city, State: &state, Status: catalogm.ShowStatusApproved}
	require.NoError(t, td.DB.Create(show).Error)
	require.NoError(t, td.DB.Create(&catalogm.ShowVenue{ShowID: show.ID, VenueID: venue.ID}).Error)
	require.NoError(t, td.DB.Create(&catalogm.ShowArtist{ShowID: show.ID, ArtistID: artist.ID}).Error)

	get := func(path string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, want, w.Code, "GET %s: %s", path, w.Body.String())
		return w.Body.String()
	}

	full := get("/labels?sort=upcoming&include_upcoming=true&limit=50", http.StatusOK)
	require.Contains(t, full, fmt.Sprintf(`"upcoming_show_count":1,"artists":[{"id":%d,"slug":"busy-band","name":"Busy Band"}]`, artist.ID))
	require.Contains(t, full, `"upcoming_show_count":0,"artists":[]`)
	require.Less(t, strings.Index(full, "Zzz Busy"), strings.Index(full, "Aaa Empty"))

	bare := get("/labels", http.StatusOK)
	require.NotContains(t, bare, "upcoming_show_count")
	require.NotContains(t, bare, `"artists"`)
	require.Less(t, strings.Index(bare, "Aaa Empty"), strings.Index(bare, "Zzz Busy"))
	require.NotContains(t, get("/labels/search?q=busy", http.StatusOK), "upcoming_show_count")

	near := "/labels/near-show-counts?label_ids="
	// 4294967296 does not fit the id column.
	require.JSONEq(t, fmt.Sprintf(`{"counts":[{"label_id":%d,"show_count":1}]}`, busy),
		get(fmt.Sprintf("%s%d,%d,999999,4294967296&cities=Mesa,AZ%%7CPhoenix,AZ", near, empty, busy), http.StatusOK))
	busyID := strconv.FormatUint(uint64(busy), 10)
	for _, cities := range []string{"", "&cities=", "&cities=Phoenix", "&cities=Tucson,AZ"} {
		require.JSONEq(t, `{"counts":[]}`, get(near+busyID+cities, http.StatusOK), "cities %q", cities)
	}

	hundred := strings.TrimSuffix(strings.Repeat("1,", 100), ",")
	get(near+hundred, http.StatusOK)
	for _, bad := range []string{hundred + ",1", "", "abc", "-1"} {
		get(near+bad, http.StatusUnprocessableEntity)
	}
	get("/labels/near-show-counts", http.StatusUnprocessableEntity)
	get(near+busyID+"&cities="+strings.Repeat("a", 1025), http.StatusUnprocessableEntity)

	require.NoError(t, td.DB.Exec("ALTER TABLE artist_labels RENAME TO artist_labels_gone").Error)
	failed := get(near+busyID+"&cities=Phoenix,AZ", http.StatusInternalServerError)
	require.NotContains(t, failed, "artist_labels", "the error text must stay in the log")
}
