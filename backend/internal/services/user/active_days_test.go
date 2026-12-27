package user

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/testutil"
)

// clockedRecorder is a recorder on database whose clock reads *at and whose
// writes run in place. submitted counts the writes it hands over.
func clockedRecorder(database *gorm.DB, at *time.Time, submitted *int) *ActiveDayRecorder {
	r := NewActiveDayRecorder(database)
	r.now = func() time.Time { return *at }
	r.submit = func(work func()) bool {
		*submitted++
		work()
		return true
	}
	return r
}

func TestActiveDayIsTheUTCDay(t *testing.T) {
	phoenix := time.FixedZone("MST", -7*60*60)
	assert.Equal(t, "2026-12-24", activeDay(time.Date(2026, 12, 23, 17, 0, 0, 0, phoenix)))
	assert.Equal(t, "2026-12-23", activeDay(time.Date(2026, 12, 23, 16, 59, 59, 999, phoenix)))
}

func TestRecordVisit_Postgres(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test in short mode")
	}
	td := testutil.SetupTestPostgres(t)
	defer td.Cleanup()

	user := &authm.User{Email: stringPtr("active-days@example.com"), IsActive: true}
	require.NoError(t, td.DB.Create(user).Error)
	days := func() []string {
		t.Helper()
		got, err := activeDaysOf(td.DB, user.ID)
		require.NoError(t, err)
		return got
	}

	now := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	submitted := 0
	r := clockedRecorder(td.DB, &now, &submitted)

	r.RecordVisit(user.ID)
	now = time.Date(2026, 12, 23, 23, 59, 59, 0, time.UTC)
	r.RecordVisit(user.ID)
	assert.Equal(t, []string{"2026-12-23"}, days(), "two visits on one UTC day are one row")
	assert.Equal(t, 1, submitted, "the second visit writes nothing")

	// Another process, or this one restarted, remembers nothing.
	other := 0
	clockedRecorder(td.DB, &now, &other).RecordVisit(user.ID)
	assert.Equal(t, 1, other)
	assert.Equal(t, []string{"2026-12-23"}, days(), "a repeated insert changes nothing")

	now = time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	r.RecordVisit(user.ID)
	assert.Equal(t, []string{"2026-12-23", "2026-12-24"}, days(), "the next UTC day is a second row")

	// A write that fails is tried again on the account's next visit that day.
	now = now.AddDate(0, 0, 1)
	require.NoError(t, td.DB.Exec(`ALTER TABLE user_active_days RENAME TO user_active_days_away`).Error)
	r.RecordVisit(user.ID)
	require.NoError(t, td.DB.Exec(`ALTER TABLE user_active_days_away RENAME TO user_active_days`).Error)
	assert.Len(t, days(), 2)
	r.RecordVisit(user.ID)
	assert.Equal(t, []string{"2026-12-23", "2026-12-24", "2026-12-25"}, days())
}

// A recorder with no database fails every write, which is all these need.
func TestRecordVisit_RetriesWhatDidNotLand(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	submitted := 0
	r := clockedRecorder(nil, &now, &submitted)

	r.RecordVisit(1)
	r.RecordVisit(1)
	assert.Equal(t, 2, submitted, "a failed write is forgotten")

	offered := 0
	r.submit = func(func()) bool { offered++; return false }
	r.RecordVisit(1)
	r.RecordVisit(1)
	assert.Equal(t, 2, offered, "a dropped write is forgotten")
}

// The write runs later, so a second visit must not queue a second one, and a
// failure that comes back after midnight must not touch the new day's memory.
func TestRecordVisit_WhileTheWriteIsQueued(t *testing.T) {
	now := time.Date(2026, 12, 23, 23, 59, 0, 0, time.UTC)
	r := NewActiveDayRecorder(nil)
	r.now = func() time.Time { return now }
	var queued []func()
	r.submit = func(work func()) bool { queued = append(queued, work); return true }

	r.RecordVisit(1)
	r.RecordVisit(1)
	require.Len(t, queued, 1)

	now = now.Add(2 * time.Minute)
	r.RecordVisit(1)
	require.Len(t, queued, 2)
	queued[0]()
	r.RecordVisit(1)
	assert.Len(t, queued, 2, "yesterday's failure does not reopen today")
}

func TestRecordVisit_MemoryIsBounded(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	r := NewActiveDayRecorder(nil)
	r.now = func() time.Time { return now }
	r.maxRemembered = 2
	submitted := 0
	r.submit = func(func()) bool { submitted++; return true }

	for id := uint(1); id <= 4; id++ {
		r.RecordVisit(id)
	}
	assert.Equal(t, 4, submitted, "an account past the bound is still written")
	assert.Len(t, r.recorded, 2)

	now = now.AddDate(0, 0, 1)
	r.RecordVisit(9)
	assert.Len(t, r.recorded, 1, "a new day starts empty")
}
