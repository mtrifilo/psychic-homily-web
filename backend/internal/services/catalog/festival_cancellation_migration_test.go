package catalog

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/testutil"
)

const festivalCancellationsMigration = "../../../db/migrations/20261226160000_festival_cancellations"

// The cancellations migration, run down, up and down again with marked rows
// present both times, from the .sql files themselves.
func TestFestivalCancellationsMigration(t *testing.T) {
	db := testutil.SetupTestPostgres(t).DB
	up := readMigration(t, festivalCancellationsMigration+".up.sql")
	down := readMigration(t, festivalCancellationsMigration+".down.sql")
	const source = "https://example.com/news"

	var festivalID uint
	require.NoError(t, db.Raw(`
		INSERT INTO festivals (name, slug, series_slug, edition_year, start_date, end_date, status)
		VALUES ('Off Fest 2026', 'off-fest-2026', 'off-fest', 2026, '2026-06-12', '2026-06-14', 'cancelled')
		RETURNING id`).Scan(&festivalID).Error)
	tier := "headliner"
	linked := insertLineupRow(t, db, festivalID, "Linked act", &tier, 3)
	require.NoError(t, db.Exec(`INSERT INTO festival_artists (festival_id, act_name, position) VALUES (?, 'Jane Doe', 4)`, festivalID).Error)

	mark := func() {
		t.Helper()
		require.NoError(t, db.Exec(`UPDATE festivals SET cancelled_source_url = ? WHERE id = ?`, source, festivalID).Error)
		require.NoError(t, db.Exec(`UPDATE festival_artists SET cancelled_source_url = ? WHERE festival_id = ?`, source, festivalID).Error)
		require.NoError(t, db.Exec(`INSERT INTO festival_cancelled_days (festival_id, day_date, source_url) VALUES (?, '2026-06-13', ?)`, festivalID, source).Error)
	}
	assertKept := func(when string) {
		t.Helper()
		var rows int64
		require.NoError(t, db.Table("festival_artists").Count(&rows).Error)
		assert.Equal(t, int64(2), rows, when)
		gotTier, position := lineupRow(t, db, linked)
		assert.Equal(t, "headliner", gotTier, when)
		assert.Equal(t, 3, position, when)
		var status string
		require.NoError(t, db.Raw(`SELECT status FROM festivals WHERE id = ?`, festivalID).Scan(&status).Error)
		assert.Equal(t, "cancelled", status, when)
	}
	assertGone := func(when string) {
		t.Helper()
		var n int64
		require.NoError(t, db.Raw(`
			SELECT (SELECT COUNT(*) FROM information_schema.columns WHERE column_name = 'cancelled_source_url')
			     + (SELECT COUNT(*) FROM information_schema.tables
			        WHERE table_name IN ('festival_cancelled_days', 'festival_artists_not_cancelled'))`).Scan(&n).Error)
		assert.Zero(t, n, when)
	}

	mark()
	require.NoError(t, db.Exec(down).Error, "down with marks")
	assertKept("after down")
	assertGone("after down")

	require.NoError(t, db.Exec(up).Error, "up")
	assertKept("after up")
	mark()

	for name, stmt := range map[string]string{
		"an act's source must be a URL":          `UPDATE festival_artists SET cancelled_source_url = 'javascript:alert(1)' WHERE festival_id = ?`,
		"an act's source is never blank":         `UPDATE festival_artists SET cancelled_source_url = '' WHERE festival_id = ?`,
		"an edition's source must be a URL":      `UPDATE festivals SET cancelled_source_url = 'news' WHERE id = ?`,
		"a source needs the cancelled status":    `UPDATE festivals SET status = 'completed' WHERE id = ?`,
		"a day's source must be a URL":           `INSERT INTO festival_cancelled_days (festival_id, day_date, source_url) VALUES (?, '2026-06-12', 'ftp://x')`,
		"a day is marked once":                   `INSERT INTO festival_cancelled_days (festival_id, day_date, source_url) VALUES (?, '2026-06-13', 'https://x.test')`,
		"a day's mark does not exist sourceless": `INSERT INTO festival_cancelled_days (festival_id, day_date) VALUES (?, '2026-06-12')`,
	} {
		assert.Error(t, db.Exec(stmt, festivalID).Error, name)
	}

	require.NoError(t, db.Exec(down).Error, "second down with marks")
	assertKept("after the second down")
	assertGone("after the second down")
	require.NoError(t, db.Exec(up).Error, "up again")

	// The marks go with their festival.
	mark()
	require.NoError(t, db.Exec(`DELETE FROM festivals WHERE id = ?`, festivalID).Error)
	var days int64
	require.NoError(t, db.Table("festival_cancelled_days").Count(&days).Error)
	assert.Zero(t, days)
}
