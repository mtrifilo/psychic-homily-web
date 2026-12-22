package catalog

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// Every run type the model accepts has its own age, so none falls through to
// the default by omission.
func TestInterruptedRunAges_ListEveryRunType(t *testing.T) {
	for _, runType := range catalogm.RadioSyncRunTypes() {
		_, ok := interruptedRunAges[runType]
		assert.True(t, ok, "run type %q has no entry in interruptedRunAges", runType)
	}
	for runType := range interruptedRunAges {
		assert.True(t, catalogm.IsValidRadioSyncRunType(runType), "interruptedRunAges lists unknown run type %q", runType)
	}
}

func TestInterruptedRunAges_Values(t *testing.T) {
	assert.Equal(t, time.Hour, interruptedRunAges[catalogm.RadioSyncRunTypeFetch])
	assert.Equal(t, time.Hour, interruptedRunAges[catalogm.RadioSyncRunTypeDiscover])
	assert.Equal(t, time.Hour, interruptedRunAges[catalogm.RadioSyncRunTypeBackfill])
	assert.Equal(t, 6*time.Hour, interruptedRunAges[catalogm.RadioSyncRunTypeRematch])
}

// The default is at least every listed age, so a run type nobody listed is
// never closed sooner than a listed one.
func TestInterruptedRunDefaultAge_IsTheLongest(t *testing.T) {
	for runType, age := range interruptedRunAges {
		assert.GreaterOrEqual(t, interruptedRunDefaultAge, age, "run type %q", runType)
	}
}

// The cutoff expression maps each listed run type to now minus its age, in a
// fixed order, and any other type to now minus the default age.
func TestInterruptedRunCutoffSQL(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

	sql, args := interruptedRunCutoffSQL(now)
	sqlAgain, _ := interruptedRunCutoffSQL(now)

	assert.Equal(t, sql, sqlAgain, "the statement text is the same on every call")
	assert.Equal(t, "CASE run_type"+
		" WHEN ? THEN CAST(? AS timestamptz)"+
		" WHEN ? THEN CAST(? AS timestamptz)"+
		" WHEN ? THEN CAST(? AS timestamptz)"+
		" WHEN ? THEN CAST(? AS timestamptz)"+
		" ELSE CAST(? AS timestamptz) END", sql)
	require.Len(t, args, 9)
	assert.Equal(t, []any{
		catalogm.RadioSyncRunTypeBackfill, now.Add(-time.Hour),
		catalogm.RadioSyncRunTypeDiscover, now.Add(-time.Hour),
		catalogm.RadioSyncRunTypeFetch, now.Add(-time.Hour),
		catalogm.RadioSyncRunTypeRematch, now.Add(-6 * time.Hour),
		now.Add(-6 * time.Hour),
	}, args)
}
