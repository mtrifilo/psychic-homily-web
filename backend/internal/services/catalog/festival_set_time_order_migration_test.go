package catalog

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/testutil"
)

const festivalSetTimeOrderMigration = "../../../db/migrations/20261224014439_add_set_time_festival_lineup_order"

// The set-time order migration, run down, up and down against real rows, from
// the .sql files themselves.
func TestFestivalSetTimeOrderMigration(t *testing.T) {
	db := testutil.SetupTestPostgres(t).DB
	up := readMigration(t, festivalSetTimeOrderMigration+".up.sql")
	down := readMigration(t, festivalSetTimeOrderMigration+".down.sql")

	// One edition per order the model knows: the CHECK must accept them all.
	ids := map[catalogm.FestivalLineupOrder]uint{}
	for _, order := range catalogm.FestivalLineupOrders {
		var id uint
		require.NoError(t, db.Raw(`
			INSERT INTO festivals (name, slug, series_slug, edition_year, start_date, end_date, lineup_order)
			VALUES (?, ?, ?, 2026, '2026-09-18', '2026-09-20', ?)
			RETURNING id`, "Fest "+order, "fest-"+order, "fest-"+order, order).Scan(&id).Error, "insert %s", order)
		ids[order] = id
	}
	row := insertLineupRow(t, db, ids[catalogm.FestivalLineupOrderSetTime], "Scheduled act", nil, 7)

	setOrder := func(id uint, order string) error {
		return db.Exec(`UPDATE festivals SET lineup_order = ? WHERE id = ?`, order, id).Error
	}
	assertOrders := func(when string, want map[catalogm.FestivalLineupOrder]string) {
		t.Helper()
		for seeded, id := range ids {
			var got string
			require.NoError(t, db.Raw(`SELECT lineup_order FROM festivals WHERE id = ?`, id).Scan(&got).Error)
			assert.Equal(t, want[seeded], got, "%s: the edition seeded %q", when, seeded)
		}
	}
	afterDown := map[catalogm.FestivalLineupOrder]string{"source": "source", "set_time": "unknown", "unknown": "unknown"}
	setTimeID := ids[catalogm.FestivalLineupOrderSetTime]

	require.NoError(t, db.Exec(down).Error, "down migration")
	assertOrders("after down", afterDown)
	assert.Error(t, setOrder(setTimeID, "set_time"), "the old CHECK refuses set_time")
	_, position := lineupRow(t, db, row)
	assert.Equal(t, 7, position, "the down migration keeps positions")

	require.NoError(t, db.Exec(up).Error, "up migration")
	assertOrders("after up", afterDown)
	assert.Error(t, setOrder(setTimeID, "poster"), "the CHECK still refuses other values")
	require.NoError(t, setOrder(setTimeID, "set_time"))

	require.NoError(t, db.Exec(down).Error, "second down migration")
	assertOrders("after the second down", afterDown)
}
