package user

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/internal/services/shared"
)

// activeDayLayout is how a day is written to and read from
// user_active_days.day. A day travels as text, never as a time.Time, so no
// session or driver time zone can move it.
const activeDayLayout = "2006-01-02"

// activeDayWriteTimeout bounds how long one record may hold the background
// writer and a database connection.
const activeDayWriteTimeout = 5 * time.Second

// maxRememberedActiveAccounts bounds the recorder's memory. Past it a visit is
// still written, only not remembered, so that account's later loads the same
// day repeat an insert that changes nothing.
const maxRememberedActiveAccounts = 100_000

// activeDay is the UTC calendar day holding at: the one definition of "today"
// for user_active_days.
func activeDay(at time.Time) string {
	return at.UTC().Format(activeDayLayout)
}

// ActiveDayRecorder records in user_active_days that an account visited today.
//
// It remembers which accounts it has already recorded for the current day, so
// an account costs one insert per day per process however many pages it loads.
// The primary key makes the inserts of several processes, or of one restarted
// midday, idempotent.
type ActiveDayRecorder struct {
	db *gorm.DB
	// now and submit are fields so a test can set the clock and run the writes.
	now    func() time.Time
	submit func(work func()) bool
	// maxRemembered is maxRememberedActiveAccounts outside tests.
	maxRemembered int

	// mu guards the two fields below. It is never held across a write.
	mu sync.Mutex
	// day is the day recorded describes; a visit on another day empties it.
	day      string
	recorded map[uint]struct{}
}

// NewActiveDayRecorder returns a recorder writing to database on the
// process-wide active-day writer.
func NewActiveDayRecorder(database *gorm.DB) *ActiveDayRecorder {
	return &ActiveDayRecorder{
		db:            database,
		now:           time.Now,
		submit:        shared.SubmitActiveDayWrite,
		maxRemembered: maxRememberedActiveAccounts,
		recorded:      map[uint]struct{}{},
	}
}

// RecordVisit notes that userID visited today. It only queues the write: it
// never blocks on the database and reports nothing, because no caller may act
// on a failure. A write that is dropped or fails is forgotten, so the account's
// next visit that day tries again.
func (r *ActiveDayRecorder) RecordVisit(userID uint) {
	day := activeDay(r.now())
	if !r.claim(userID, day) {
		return
	}
	accepted := r.submit(func() {
		written := false
		// Deferred so a panic, which the writer contains, releases the claim too.
		defer func() {
			if !written {
				r.release(userID, day)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), activeDayWriteTimeout)
		defer cancel()
		if err := r.write(ctx, userID, day); err != nil {
			slog.Default().Warn("user_active_day_record_failed",
				"user_id", userID,
				"error", err.Error(),
			)
			return
		}
		written = true
	})
	if !accepted {
		r.release(userID, day)
	}
}

// claim reports whether userID's visit on day still has to be written, and
// remembers it as handled when there is room to.
func (r *ActiveDayRecorder) claim(userID uint, day string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.day != day {
		r.day = day
		r.recorded = map[uint]struct{}{}
	}
	if _, done := r.recorded[userID]; done {
		return false
	}
	if len(r.recorded) < r.maxRemembered {
		r.recorded[userID] = struct{}{}
	}
	return true
}

// release forgets a claim whose write did not land. A claim from a day the
// recorder has moved on from is already forgotten.
func (r *ActiveDayRecorder) release(userID uint, day string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.day == day {
		delete(r.recorded, userID)
	}
}

func (r *ActiveDayRecorder) write(ctx context.Context, userID uint, day string) error {
	if r.db == nil {
		return fmt.Errorf("database not initialized")
	}
	return r.db.WithContext(ctx).Exec(
		`INSERT INTO user_active_days (user_id, day) VALUES (?, CAST(? AS DATE)) ON CONFLICT DO NOTHING`,
		userID, day,
	).Error
}

// activeDaysOf lists the days userID was recorded as active, oldest first, as
// "YYYY-MM-DD".
func activeDaysOf(db *gorm.DB, userID uint) ([]string, error) {
	var days []string
	err := db.Raw(
		`SELECT to_char(day, 'YYYY-MM-DD') FROM user_active_days WHERE user_id = ? ORDER BY day`,
		userID,
	).Scan(&days).Error
	return days, err
}

// forgetActiveDays deletes every day recorded for userID.
func forgetActiveDays(db *gorm.DB, userID uint) error {
	return db.Exec(`DELETE FROM user_active_days WHERE user_id = ?`, userID).Error
}
