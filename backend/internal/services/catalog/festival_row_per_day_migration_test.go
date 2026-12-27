package catalog

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"psychic-homily-backend/internal/testutil"
)

const festivalRowPerDayMigration = "../../../db/migrations/20261223224000_festival_artists_row_per_day"

// The row-per-day migration, run down, up, down and up against real rows, from
// the .sql files themselves.
func TestFestivalRowPerDayMigration(t *testing.T) {
	db := testutil.SetupTestPostgres(t).DB
	up := readMigration(t, festivalRowPerDayMigration+".up.sql")
	down := readMigration(t, festivalRowPerDayMigration+".down.sql")
	// Back to the schema this migration left: the later one changes the table too.
	require.NoError(t, db.Exec(readMigration(t, festivalTextOnlyActsMigration+".down.sql")).Error)
	require.NoError(t, db.Exec(down).Error, "down migration")

	var festivalID uint
	require.NoError(t, db.Raw(`
		INSERT INTO festivals (name, slug, series_slug, edition_year, start_date, end_date)
		VALUES ('Day Fest 2026', 'day-fest-2026', 'day-fest', 2026, '2026-06-12', '2026-06-14')
		RETURNING id`).Scan(&festivalID).Error)

	seed := []string{"headliner", "not_stated", "dj", "host", "special_guest", "mid_card", ""}
	rows := map[string]uint{}
	for i, tier := range seed {
		rows[tier] = insertLineupRow(t, db, festivalID, "Day act "+tier, &tier, i)
	}
	assertTiers := func(when string, want map[string]string) {
		t.Helper()
		for i, tier := range seed {
			got, position := lineupRow(t, db, rows[tier])
			assert.Equal(t, want[tier], got, "%s: tier of the row seeded %q", when, tier)
			assert.Equal(t, i, position, "%s: position of the row seeded %q", when, tier)
		}
	}
	afterUp := map[string]string{
		"headliner": "headliner", "not_stated": "not_stated", "dj": "dj", "host": "host",
		"special_guest": "not_stated", "mid_card": "not_stated", "": "not_stated",
	}

	require.NoError(t, db.Exec(up).Error, "up migration")
	assertTiers("after up", afterUp)
	assert.Error(t, db.Exec(`UPDATE festival_artists SET billing_tier = 'mid_card' WHERE id = ?`, rows["dj"]).Error,
		"the CHECK refuses a level outside the vocabulary")

	// Lineup rows with no artist must stay possible: once artist_id is
	// nullable, two of them on one day, or with no day, do not collide.
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, tx.Exec(`ALTER TABLE festival_artists ALTER COLUMN artist_id DROP NOT NULL`).Error)
		for _, day := range []any{"2026-06-12", "2026-06-12", nil, nil} {
			require.NoError(t, tx.Exec(`INSERT INTO festival_artists (festival_id, day_date) VALUES (?, ?)`, festivalID, day).Error)
		}
		require.NoError(t, tx.Exec(`DELETE FROM festival_artists WHERE artist_id IS NULL`).Error)
		return tx.Exec(`ALTER TABLE festival_artists ALTER COLUMN artist_id SET NOT NULL`).Error
	}))

	// A two-day act stops the down migration before it changes anything.
	var artistID, secondDay uint
	require.NoError(t, db.Raw(`UPDATE festival_artists SET day_date = '2026-06-12' WHERE id = ? RETURNING artist_id`, rows["headliner"]).Scan(&artistID).Error)
	require.NoError(t, db.Raw(`INSERT INTO festival_artists (festival_id, artist_id, day_date) VALUES (?, ?, '2026-06-14') RETURNING id`, festivalID, artistID).Scan(&secondDay).Error)
	require.ErrorContains(t, db.Exec(down).Error, "1 act(s) have rows on more than one day")
	assertTiers("after a refused down", afterUp)
	assert.Error(t, db.Exec(`UPDATE festival_artists SET billing_tier = 'mid_card' WHERE id = ?`, rows["dj"]).Error,
		"the CHECK is still there after a refused down")

	require.NoError(t, db.Exec(`DELETE FROM festival_artists WHERE id = ?`, secondDay).Error)
	// Someone stated a level since; the down migration must not undo it.
	require.NoError(t, db.Exec(`UPDATE festival_artists SET billing_tier = 'headliner' WHERE id = ?`, rows["mid_card"]).Error)
	require.NoError(t, db.Exec(down).Error, "down migration with one row per act")
	assertTiers("after down", map[string]string{
		"headliner": "headliner", "not_stated": "not_stated", "dj": "dj", "host": "host",
		"special_guest": "special_guest", "mid_card": "headliner", "": "",
	})
	assert.Error(t, db.Exec(`INSERT INTO festival_artists (festival_id, artist_id, day_date) VALUES (?, ?, '2026-06-14')`, festivalID, artistID).Error,
		"one row per artist again")

	require.NoError(t, db.Exec(up).Error, "up migration after down")
	require.NoError(t, db.Exec(`INSERT INTO festival_artists (festival_id, artist_id, day_date) VALUES (?, ?, '2026-06-14')`, festivalID, artistID).Error)
}
