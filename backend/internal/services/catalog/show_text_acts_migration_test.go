package catalog

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/testutil"
)

const showTextOnlyActsMigration = "../../../db/migrations/20261230191500_show_text_only_acts"

// The migration run down, up and down again with text rows present, from the
// .sql files themselves.
func TestShowTextOnlyActsMigration(t *testing.T) {
	db := testutil.SetupTestPostgres(t).DB
	up := readMigration(t, showTextOnlyActsMigration+".up.sql")
	down := readMigration(t, showTextOnlyActsMigration+".down.sql")

	var showID uint
	require.NoError(t, db.Raw(`INSERT INTO shows (title, event_date, status)
		VALUES ('Emo Night', '2027-03-07T04:00:00Z', 'approved') RETURNING id`).Scan(&showID).Error)
	insert := func(name, kind any, position int) error {
		return db.Exec(`INSERT INTO show_text_acts (show_id, act_name, act_kind, position) VALUES (?, ?, ?, ?)`,
			showID, name, kind, position).Error
	}
	rows := func(table string) (n int64) {
		t.Helper()
		require.NoError(t, db.Table(table).Count(&n).Error)
		return n
	}

	require.NoError(t, insert("DJ Example", "DJ set", 0))
	require.NoError(t, db.Exec(down).Error, "down with text rows")
	assert.EqualValues(t, 1, rows("shows"), "the show survives the down")
	assert.Error(t, insert("DJ Example", nil, 0), "the table is gone")

	require.NoError(t, db.Exec(up).Error, "up")
	assert.Zero(t, rows("show_text_acts"), "the down deleted the names")
	var marked bool
	require.NoError(t, db.Raw(`SELECT is_party_night FROM shows WHERE id = ?`, showID).Scan(&marked).Error)
	assert.False(t, marked, "no existing show becomes a party night")
	require.NoError(t, insert("DJ Example", nil, 0))
	assert.Error(t, insert("dj example", nil, 1), "one name twice on a bill")
	assert.Error(t, insert(" ", nil, 1), "a blank name")
	assert.Error(t, insert("DJ Other", " ", 1), "a blank kind")
	assert.Error(t, insert("DJ Other", nil, -1), "a negative position")
	assert.Error(t, db.Exec(`UPDATE shows SET night_kind = '' WHERE id = ?`, showID).Error, "a blank kind of night")
	require.NoError(t, db.Exec(`UPDATE shows SET night_kind = 'dance party' WHERE id = ?`, showID).Error)

	require.NoError(t, db.Exec(`DELETE FROM shows WHERE id = ?`, showID).Error)
	assert.Zero(t, rows("show_text_acts"), "the names go with their show")
	require.NoError(t, db.Exec(down).Error, "second down")
	require.NoError(t, db.Exec(up).Error, "up again")
}
