package routes

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	"psychic-homily-backend/internal/services"
	"psychic-homily-backend/internal/testutil"
)

// DELETE /artists/{id} and the orphaned_artists of PUT /shows/{id}, through the
// real router, as an admin and as a user who is not one.
func TestDeleteArtistRoute(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	td := testutil.SetupTestPostgres(t)
	defer td.Cleanup()

	cfg := testConfig()
	sc := services.NewServiceContainer(td.DB, cfg)
	router := chi.NewRouter()
	SetupRoutes(router, sc, cfg)

	user := testhelpers.CreateTestUser(td.DB)
	admin := testhelpers.CreateAdminUser(td.DB)
	voter := testhelpers.CreateTestUser(td.DB)
	callers := map[string]struct {
		id    uint
		token string
	}{
		"user":  {user.ID, mintToken(t, sc, user)},
		"admin": {admin.ID, mintToken(t, sc, admin)},
	}

	seq := 0
	slug := func() string { seq++; return fmt.Sprintf("row-%d", seq) }
	exec := func(t *testing.T, sql string, args ...any) {
		t.Helper()
		require.NoError(t, td.DB.Exec(sql, args...).Error)
	}
	count := func(t *testing.T, sql string, args ...any) int64 {
		t.Helper()
		var n int64
		require.NoError(t, td.DB.Raw(sql, args...).Scan(&n).Error)
		return n
	}
	newArtist := func(name string) uint { return testhelpers.CreateArtist(td.DB, name+" "+slug()).ID }
	release := func(t *testing.T, artistID uint) {
		exec(t, `WITH r AS (INSERT INTO releases (title, slug) VALUES ('Album', ?) RETURNING id)
			INSERT INTO artist_releases (artist_id, release_id) SELECT ?, id FROM r`, slug(), artistID)
	}
	// The artist is seeded before its partner, so it is the source of the pair.
	link := func(t *testing.T, artistID uint, relType string, derived bool) {
		exec(t, `INSERT INTO artist_relationships (source_artist_id, target_artist_id, relationship_type, auto_derived)
			VALUES (?, ?, ?, ?)`, artistID, newArtist("Partner"), relType, derived)
	}
	const linkRows = `SELECT count(*) FROM artist_relationships WHERE source_artist_id = ?`

	for _, tc := range []struct {
		name string
		seed func(t *testing.T, artistID uint)
		// rows counts what the artist holds.
		rows string
		// refusal is the message of the 409; empty when the artist is deleted.
		refusal string
	}{
		{"release", release,
			`SELECT count(*) FROM artist_releases WHERE artist_id = ?`, "Cannot delete artist: it still has releases"},
		{"label", func(t *testing.T, id uint) {
			exec(t, `WITH l AS (INSERT INTO labels (name, slug) VALUES ('Label', ?) RETURNING id)
				INSERT INTO artist_labels (artist_id, label_id) SELECT ?, id FROM l`, slug(), id)
		}, `SELECT count(*) FROM artist_labels WHERE artist_id = ?`, "Cannot delete artist: it still has labels"},
		{"festival slot", func(t *testing.T, id uint) {
			exec(t, `WITH f AS (
					INSERT INTO festivals (name, slug, series_slug, edition_year, start_date, end_date)
					VALUES ('Fest', ?, ?, 2027, '2027-06-01', '2027-06-03') RETURNING id)
				INSERT INTO festival_artists (festival_id, artist_id) SELECT id, ? FROM f`, slug(), slug(), id)
		}, `SELECT count(*) FROM festival_artists WHERE artist_id = ?`, "Cannot delete artist: it still has festival slots"},
		{"radio play", func(t *testing.T, id uint) {
			exec(t, `WITH st AS (INSERT INTO radio_stations (name, slug) VALUES ('Station', ?) RETURNING id),
				     sh AS (INSERT INTO radio_shows (station_id, name, slug) SELECT id, 'Hour', ? FROM st RETURNING id),
				     ep AS (INSERT INTO radio_episodes (show_id, air_date) SELECT id, '2026-09-01' FROM sh RETURNING id)
				INSERT INTO radio_plays (episode_id, artist_name, artist_id, match_state)
				SELECT id, 'Somebody', ?, 'matched' FROM ep`, slug(), slug(), id)
		}, `SELECT count(*) FROM radio_plays WHERE artist_id = ?`, "Cannot delete artist: it still has radio plays"},
		{"stated link", func(t *testing.T, id uint) { link(t, id, "similar", false) },
			linkRows, "Cannot delete artist: it still has links to other artists that people added or voted on"},
		{"link with a vote", func(t *testing.T, id uint) {
			link(t, id, "shared_bills", true)
			exec(t, `INSERT INTO artist_relationship_votes (source_artist_id, target_artist_id, relationship_type, user_id, direction)
				SELECT source_artist_id, target_artist_id, relationship_type, ?, 1 FROM artist_relationships WHERE source_artist_id = ?`,
				voter.ID, id)
		}, linkRows, "Cannot delete artist: it still has links to other artists that people added or voted on"},
		{"computed link", func(t *testing.T, id uint) { link(t, id, "shared_bills", true) }, linkRows, ""},
		{"nothing", func(*testing.T, uint) {}, `SELECT count(*) FROM artist_releases WHERE artist_id = ?`, ""},
	} {
		for caller, who := range callers {
			t.Run(tc.name+"/"+caller, func(t *testing.T) {
				id := newArtist("Subject")
				tc.seed(t, id)
				held := count(t, tc.rows, id)

				status, body := doRequest(t, router, http.MethodDelete, fmt.Sprintf("/artists/%d", id), who.token, nil)

				artists := count(t, `SELECT count(*) FROM artists WHERE id = ?`, id)
				if tc.refusal == "" {
					assert.Equal(t, http.StatusNoContent, status, "%s", body)
					assert.Zero(t, artists)
					assert.Zero(t, count(t, tc.rows, id))
					return
				}
				assert.Equal(t, http.StatusConflict, status)
				var problem struct{ Detail string }
				require.NoError(t, json.Unmarshal(body, &problem), "%s", body)
				assert.Equal(t, tc.refusal, problem.Detail)
				assert.Equal(t, int64(1), artists, "the artist must still be there")
				assert.Equal(t, int64(1), held)
				assert.Equal(t, held, count(t, tc.rows, id), "its rows must still be there")
			})
		}
	}

	// An edit takes two artists off a bill; one of them has a release.
	for caller, who := range callers {
		t.Run("orphaned_artists/"+caller, func(t *testing.T) {
			show := testhelpers.CreateFutureApprovedShow(td.DB, who.id, "Edited "+slug(), 30)
			credited, bare, stays := newArtist("Credited"), newArtist("Bare"), newArtist("Stays")
			release(t, credited)
			exec(t, `DELETE FROM show_artists WHERE show_id = ?`, show.ID)
			exec(t, `INSERT INTO show_artists (show_id, artist_id, position) VALUES (?, ?, 0), (?, ?, 1), (?, ?, 2)`,
				show.ID, credited, show.ID, bare, show.ID, stays)

			status, body := doRequest(t, router, http.MethodPut, fmt.Sprintf("/shows/%d", show.ID), who.token,
				fmt.Appendf(nil, `{"artists":[{"id":%d}]}`, stays))

			require.Equal(t, http.StatusOK, status, "%s", body)
			var updated struct {
				OrphanedArtists []struct{ ID uint } `json:"orphaned_artists"`
			}
			require.NoError(t, json.Unmarshal(body, &updated))
			require.Len(t, updated.OrphanedArtists, 1, "%s", body)
			assert.Equal(t, bare, updated.OrphanedArtists[0].ID)
		})
	}
}
