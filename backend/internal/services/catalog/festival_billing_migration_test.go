package catalog

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/testutil"
)

const festivalBillingMigration = "../../../db/migrations/20261222143234_festival_billing_tier_not_stated"

// The billing-level migration, run down and up against real rows. Reads the
// .sql files themselves so the assertions cannot drift from the statements
// that will actually run.
func TestFestivalBillingTierNotStatedMigration(t *testing.T) {
	db := testutil.SetupTestPostgres(t).DB
	up := readMigration(t, festivalBillingMigration+".up.sql")
	down := readMigration(t, festivalBillingMigration+".down.sql")

	// The container has every migration applied; step back to the schema
	// before this one so the rows below look like the ones it will meet. The
	// later migrations on these tables go first, as a real rollback would.
	require.NoError(t, db.Exec(readMigration(t, festivalSetTimeOrderMigration+".down.sql")).Error, "latest down migration")
	require.NoError(t, db.Exec(readMigration(t, festivalRowPerDayMigration+".down.sql")).Error, "later down migration")
	require.NoError(t, db.Exec(down).Error, "down migration")

	var festivalID uint
	require.NoError(t, db.Raw(`
		INSERT INTO festivals (name, slug, series_slug, edition_year, start_date, end_date)
		VALUES ('Mig Fest 2026', 'mig-fest-2026', 'mig-fest', 2026, '2026-09-18', '2026-09-20')
		RETURNING id`).Scan(&festivalID).Error)

	// position is deliberately scattered: the migration must leave it alone.
	seed := []struct {
		tier     string
		position int
	}{
		{"headliner", 4},
		{"sub_headliner", 0},
		{"mid_card", 9},
		{"undercard", 2},
		{"local", 7},
		{"dj", 1},
		{"host", 3},
	}
	rowIDs := map[string]uint{}
	for _, s := range seed {
		rowIDs[s.tier] = insertLineupRow(t, db, festivalID, "Mig "+s.tier, &s.tier, s.position)
	}
	// The old API took any string; a value outside every list must not fail
	// the up migration, and is left as it is.
	stray := "special_guest"
	strayRow := insertLineupRow(t, db, festivalID, "Mig stray", &stray, 5)

	require.NoError(t, db.Exec(up).Error, "up migration")
	strayTier, _ := lineupRow(t, db, strayRow)
	assert.Equal(t, stray, strayTier)

	wantUp := map[string]string{
		"headliner":     "headliner",
		"sub_headliner": "not_stated",
		"mid_card":      "not_stated",
		"undercard":     "not_stated",
		"local":         "not_stated",
		"dj":            "dj",
		"host":          "host",
	}
	for _, s := range seed {
		tier, position := lineupRow(t, db, rowIDs[s.tier])
		assert.Equal(t, wantUp[s.tier], tier, "tier after up for %s", s.tier)
		assert.Equal(t, s.position, position, "position after up for %s", s.tier)
	}

	// New rows default to not_stated; editions default to an unknown order,
	// and the order column takes nothing but its two values.
	addedAfterUp := insertLineupRow(t, db, festivalID, "Mig added after up", nil, 0)
	tier, _ := lineupRow(t, db, addedAfterUp)
	assert.Equal(t, "not_stated", tier)
	// A row holding a value outside every list stays writable: a merge that
	// re-points it must not fail.
	require.NoError(t, db.Exec(`UPDATE festival_artists SET position = 6 WHERE id = ?`, strayRow).Error)
	var lineupOrder string
	require.NoError(t, db.Raw(`SELECT lineup_order FROM festivals WHERE id = ?`, festivalID).Scan(&lineupOrder).Error)
	assert.Equal(t, "unknown", lineupOrder)
	assert.Error(t, db.Exec(`UPDATE festivals SET lineup_order = 'poster' WHERE id = ?`, festivalID).Error)
	require.NoError(t, db.Exec(`UPDATE festivals SET lineup_order = 'source' WHERE id = ?`, festivalID).Error)

	// Someone re-levels a converted row to headliner after the up migration.
	require.NoError(t, db.Exec(`UPDATE festival_artists SET billing_tier = 'headliner' WHERE id = ?`, rowIDs["undercard"]).Error)

	require.NoError(t, db.Exec(down).Error, "down migration after up")

	wantDown := map[string]string{
		"headliner":     "headliner",
		"sub_headliner": "sub_headliner",
		"mid_card":      "mid_card",
		"undercard":     "headliner", // the newer, stated level wins
		"local":         "local",
		"dj":            "dj",
		"host":          "host",
	}
	for _, s := range seed {
		tier, position := lineupRow(t, db, rowIDs[s.tier])
		assert.Equal(t, wantDown[s.tier], tier, "tier after down for %s", s.tier)
		assert.Equal(t, s.position, position, "position after down for %s", s.tier)
	}
	tier, _ = lineupRow(t, db, addedAfterUp)
	assert.Equal(t, "mid_card", tier, "a row with no earlier level takes the old default")

	var backupTables int64
	require.NoError(t, db.Raw(`SELECT COUNT(*) FROM information_schema.tables WHERE table_name = 'festival_artist_billing_tier_backup'`).Scan(&backupTables).Error)
	assert.Zero(t, backupTables)
	var orderColumns int64
	require.NoError(t, db.Raw(`SELECT COUNT(*) FROM information_schema.columns WHERE table_name = 'festivals' AND column_name = 'lineup_order'`).Scan(&orderColumns).Error)
	assert.Zero(t, orderColumns)
	tier, _ = lineupRow(t, db, insertLineupRow(t, db, festivalID, "Mig added after down", nil, 0))
	assert.Equal(t, "mid_card", tier, "the old column default is back")

	// And forward again, as a redeploy after a rollback would.
	require.NoError(t, db.Exec(up).Error, "up migration after down")
	tier, _ = lineupRow(t, db, rowIDs["mid_card"])
	assert.Equal(t, "not_stated", tier)
}

func readMigration(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(body)
}

// insertLineupRow inserts with raw SQL because the model carries columns the
// pre-migration schema lacks. A nil tier leaves the column to its default.
func insertLineupRow(t *testing.T, db *gorm.DB, festivalID uint, artistName string, tier *string, position int) uint {
	t.Helper()
	artist := &catalogm.Artist{Name: artistName}
	require.NoError(t, db.Create(artist).Error)
	var id uint
	if tier == nil {
		require.NoError(t, db.Raw(`
			INSERT INTO festival_artists (festival_id, artist_id, position)
			VALUES (?, ?, ?) RETURNING id`, festivalID, artist.ID, position).Scan(&id).Error)
	} else {
		require.NoError(t, db.Raw(`
			INSERT INTO festival_artists (festival_id, artist_id, billing_tier, position)
			VALUES (?, ?, ?, ?) RETURNING id`, festivalID, artist.ID, *tier, position).Scan(&id).Error)
	}
	return id
}

func lineupRow(t *testing.T, db *gorm.DB, id uint) (string, int) {
	t.Helper()
	var row struct {
		BillingTier string
		Position    int
	}
	require.NoError(t, db.Raw(`SELECT billing_tier, position FROM festival_artists WHERE id = ?`, id).Scan(&row).Error)
	return row.BillingTier, row.Position
}
