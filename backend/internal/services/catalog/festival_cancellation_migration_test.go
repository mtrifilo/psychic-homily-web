package catalog

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"psychic-homily-backend/internal/testutil"
)

// festivalCancellationMigrations are the bodies of the cancellations migration
// files, in the order each direction runs them. Each file is its own transaction.
func festivalCancellationMigrations(t *testing.T) (up, down []string) {
	t.Helper()
	for _, name := range []string{
		"20261226160000_festival_cancellations",
		"20261226160001_festival_act_cancellations",
		"20261226160002_festival_artists_not_cancelled",
	} {
		up = append(up, readMigration(t, "../../../db/migrations/"+name+".up.sql"))
		down = append(down, readMigration(t, "../../../db/migrations/"+name+".down.sql"))
	}
	slices.Reverse(down)
	return up, down
}

func runMigrations(db *gorm.DB, files []string) error {
	for _, file := range files {
		if err := db.Exec(file).Error; err != nil {
			return err
		}
	}
	return nil
}

// A read of both tables takes their locks one after the other, in the order its
// SQL names them. A migration transaction that holds one table while it waits
// for the other deadlocks with it, which fails the boot and leaves the schema
// version dirty. Each case stops a read between its two locks until the
// migration is waiting.
func TestFestivalCancellationsMigration_DoesNotDeadlockWithALineupRead(t *testing.T) {
	up, down := festivalCancellationMigrations(t)

	for _, tc := range []struct {
		name          string
		first, second string
		migrateUp     bool
	}{
		{"up, lineup rows read first", "festival_artists", "festivals", true},
		{"up, festivals read first", "festivals", "festival_artists", true},
		{"down, lineup rows read first", "festival_artists", "festivals", false},
		{"down, festivals read first", "festivals", "festival_artists", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testutil.SetupTestPostgres(t).DB
			files := down
			if tc.migrateUp {
				require.NoError(t, runMigrations(db, down))
				files = up
			}

			reader := db.Begin()
			require.NoError(t, reader.Error)
			defer reader.Rollback()
			require.NoError(t, reader.Exec("SELECT 1 FROM "+tc.first+" LIMIT 1").Error)

			migrated := make(chan error, 1)
			go func() { migrated <- runMigrations(db, files) }()
			require.Eventually(t, func() bool {
				var waiting bool
				err := db.Raw(`SELECT EXISTS (
					SELECT 1 FROM pg_locks l JOIN pg_database d ON d.oid = l.database
					WHERE d.datname = current_database() AND NOT l.granted)`).Scan(&waiting).Error
				return err == nil && waiting
			}, 4*time.Second, 5*time.Millisecond, "the migration never waited for the read")

			assert.NoError(t, reader.Exec("SELECT 1 FROM "+tc.second+" LIMIT 1").Error, "the read")
			require.NoError(t, reader.Rollback().Error)
			assert.NoError(t, <-migrated, "the migration")
		})
	}
}

// The cancellations migrations, run down, up and down again with marked rows
// present both times, from the .sql files themselves.
func TestFestivalCancellationsMigration(t *testing.T) {
	db := testutil.SetupTestPostgres(t).DB
	up, down := festivalCancellationMigrations(t)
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
	require.NoError(t, runMigrations(db, down), "down with marks")
	assertKept("after down")
	assertGone("after down")

	require.NoError(t, runMigrations(db, up), "up")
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

	require.NoError(t, runMigrations(db, down), "second down with marks")
	assertKept("after the second down")
	assertGone("after the second down")
	require.NoError(t, runMigrations(db, up), "up again")

	// The marks go with their festival.
	mark()
	require.NoError(t, db.Exec(`DELETE FROM festivals WHERE id = ?`, festivalID).Error)
	var days int64
	require.NoError(t, db.Table("festival_cancelled_days").Count(&days).Error)
	assert.Zero(t, days)
}
