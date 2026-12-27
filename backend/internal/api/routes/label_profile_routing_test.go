package routes

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services"
	"psychic-homily-backend/internal/testutil"
)

// GET /labels/{label_id}/profile over HTTP: it resolves by slug and id, is
// public, and carries every list, as [] rather than null when empty.
func TestLabelProfileEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	td := testutil.SetupTestPostgres(t)
	defer td.Cleanup()

	cfg := testConfig()
	router := chi.NewRouter()
	SetupRoutes(router, services.NewServiceContainer(td.DB, cfg), cfg)

	newLabel := func(name, slug string) *catalogm.Label {
		l := &catalogm.Label{Name: name, Slug: &slug}
		require.NoError(t, td.DB.Create(l).Error)
		return l
	}
	label, mate := newLabel("Matador Test", "matador-test"), newLabel("Mate Test", "mate-test")
	newLabel("Bare Test", "bare-test")

	city, state, metro := "Phoenix", "AZ", "38060"
	for _, name := range []string{"Roster Band One", "Roster Band Two"} {
		artist := &catalogm.Artist{Name: name, City: &city, State: &state, Metro: &metro}
		require.NoError(t, td.DB.Create(artist).Error)
		for _, l := range []*catalogm.Label{label, mate} {
			require.NoError(t, td.DB.Exec("INSERT INTO artist_labels (artist_id, label_id) VALUES (?, ?)", artist.ID, l.ID).Error)
		}
	}
	email := "tagger@test.local"
	user := &authm.User{Email: &email, IsActive: true}
	require.NoError(t, td.DB.Create(user).Error)
	tag := &catalogm.Tag{Name: "dream pop", Slug: "dream-pop", Category: catalogm.TagCategoryGenre}
	require.NoError(t, td.DB.Create(tag).Error)
	require.NoError(t, td.DB.Exec(`INSERT INTO entity_tags (tag_id, entity_type, entity_id, added_by_user_id)
		SELECT ?, 'artist', artist_id, ? FROM artist_labels WHERE label_id = ?`, tag.ID, user.ID, label.ID).Error)
	for _, name := range []string{"Room One", "Room Two"} {
		require.NoError(t, td.DB.Create(&catalogm.Venue{Name: name, City: city, State: state, Metro: &metro, Verified: true}).Error)
	}
	station := &catalogm.RadioStation{Name: "Test Radio", Slug: "test-radio", BroadcastType: catalogm.BroadcastTypeBoth}
	require.NoError(t, td.DB.Create(station).Error)
	show := &catalogm.RadioShow{StationID: station.ID, Name: "Test Hour", Slug: "test-hour"}
	require.NoError(t, td.DB.Create(show).Error)
	episode := &catalogm.RadioEpisode{ShowID: show.ID, AirDate: "2026-01-02"}
	require.NoError(t, td.DB.Create(episode).Error)
	for position := 1; position <= 2; position++ {
		require.NoError(t, td.DB.Create(&catalogm.RadioPlay{
			EpisodeID: episode.ID, Position: position, ArtistName: "Someone", LabelID: &label.ID,
		}).Error)
	}

	get := func(path string) (int, string) {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w.Code, w.Body.String()
	}

	code, bySlug := get("/labels/matador-test/profile")
	require.Equal(t, http.StatusOK, code, bySlug)
	t.Logf("GET /labels/matador-test/profile: %s", bySlug)
	for _, want := range []string{
		`"name":"dream pop","slug":"dream-pop","artist_count":2}]`,
		`"based_in":[{"slug":"phoenix-az","city":"Phoenix","state":"AZ","shares_name":false,"artist_count":2}]`,
		`"station_name":"Test Radio","station_slug":"test-radio","play_count":2}]`,
		`"slug":"mate-test","name":"Mate Test","shared_artist_count":2,"shared_artist_names":["Roster Band One","Roster Band Two"]}],"label_mate_total":1`,
	} {
		require.Contains(t, bySlug, want)
	}

	code, byID := get("/labels/" + strconv.FormatUint(uint64(label.ID), 10) + "/profile")
	require.Equal(t, http.StatusOK, code)
	require.JSONEq(t, bySlug, byID)

	code, bare := get("/labels/bare-test/profile")
	require.Equal(t, http.StatusOK, code)
	for _, want := range []string{`"sound":[]`, `"based_in":[]`, `"heard_on":[]`, `"label_mates":[]`, `"label_mate_total":0`} {
		require.Contains(t, bare, want)
	}

	for _, path := range []string{"/labels/999999/profile", "/labels/no-such-label/profile"} {
		code, _ = get(path)
		require.Equal(t, http.StatusNotFound, code, path)
	}
}
