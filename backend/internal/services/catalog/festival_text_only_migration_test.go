package catalog

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/testutil"
)

const festivalTextOnlyActsMigration = "../../../db/migrations/20261224015600_festival_text_only_acts"

// The text-only-acts migration, run down, up and down again with text rows
// present both times, from the .sql files themselves.
func TestFestivalTextOnlyActsMigration(t *testing.T) {
	db := testutil.SetupTestPostgres(t).DB
	up := readMigration(t, festivalTextOnlyActsMigration+".up.sql")
	down := readMigration(t, festivalTextOnlyActsMigration+".down.sql")

	var festivalID uint
	require.NoError(t, db.Raw(`
		INSERT INTO festivals (name, slug, series_slug, edition_year, start_date, end_date)
		VALUES ('Text Fest 2026', 'text-fest-2026', 'text-fest', 2026, '2026-06-12', '2026-06-14')
		RETURNING id`).Scan(&festivalID).Error)
	tier := "headliner"
	linked := insertLineupRow(t, db, festivalID, "Linked act", &tier, 3)

	insert := func(name, kind, day any) error {
		return db.Exec(`INSERT INTO festival_artists (festival_id, act_name, act_kind, day_date) VALUES (?, ?, ?, ?)`,
			festivalID, name, kind, day).Error
	}
	seedTextRows := func() {
		t.Helper()
		require.NoError(t, insert("Jane Doe", "comedy", "2026-06-12"))
		require.NoError(t, insert("Jane Doe", nil, "2026-06-13"), "another day is another row")
		require.NoError(t, insert("John Roe", nil, nil))
	}
	assertRows := func(when string, want int64) {
		t.Helper()
		var n int64
		require.NoError(t, db.Table("festival_artists").Count(&n).Error)
		assert.Equal(t, want, n, when)
		got, position := lineupRow(t, db, linked)
		assert.Equal(t, "headliner", got, when)
		assert.Equal(t, 3, position, when)
	}

	seedTextRows()
	require.NoError(t, db.Exec(down).Error, "down with text rows")
	assertRows("after down: only the linked row is left", 1)
	assert.Error(t, db.Exec(`INSERT INTO festival_artists (festival_id) VALUES (?)`, festivalID).Error,
		"artist_id is required again")

	require.NoError(t, db.Exec(up).Error, "up")
	assertRows("after up", 1)
	seedTextRows()
	assert.Error(t, insert("JANE DOE", "film", "2026-06-12"), "same name, same day")
	assert.Error(t, insert("john roe", nil, nil), "same name, no day twice")
	assert.Error(t, insert(nil, nil, nil), "neither an artist nor a name")
	assert.Error(t, insert(" ", nil, nil), "a blank name")
	assert.Error(t, insert(nil, "comedy", nil), "a kind with no name")
	assert.Error(t, db.Exec(`UPDATE festival_artists SET act_name = 'Both' WHERE id = ?`, linked).Error, "an artist and a name")
	assert.Error(t, db.Exec(`UPDATE festival_artists SET act_kind = 'comedy' WHERE id = ?`, linked).Error, "an artist with a kind")
	assertRows("after refused writes", 4)

	require.NoError(t, db.Exec(down).Error, "second down with text rows")
	assertRows("after the second down", 1)
	require.NoError(t, db.Exec(up).Error, "up again")
}
