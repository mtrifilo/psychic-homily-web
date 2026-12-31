package notification

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/lib/pq"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// weeklyBatch is one table of accrued releases that a weekly roundup delivers
// from: each row pairs a followed entity (an artist, a label) with a release, in
// the week alert_week, and is retired by dispatched_at.
//
// It owns which weeks are ready, retries, abandoning and retiring. Who hears of
// a week, and what the row says, belongs to the roundup that passes a delivery
// function to flushWeeklyBatch.
//
// table and subjectColumn are interpolated into SQL, so only the package
// variables of this type may hold them.
type weeklyBatch struct {
	table         string
	subjectColumn string
	// name leads this roundup's log lines.
	name string
	// audience is who goes untold when a week is abandoned.
	audience string
}

// weeklyBatchMember identifies one accrued pair. The dispatch stamp is bounded by
// the exact set of these that a flush read.
type weeklyBatchMember struct {
	SubjectID uint
	ReleaseID uint
}

// weeklyBatchFailures records, per batch table and week, when its flush first
// started failing. Entries go on success or retirement. The zero value is ready.
type weeklyBatchFailures struct {
	mu    sync.Mutex
	first map[weeklyBatchWeek]time.Time
}

type weeklyBatchWeek struct{ table, week string }

// failingSince notes a failure and returns when the week started failing.
func (f *weeklyBatchFailures) failingSince(key weeklyBatchWeek) time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.first == nil {
		f.first = make(map[weeklyBatchWeek]time.Time)
	}
	first, seen := f.first[key]
	if !seen {
		first = time.Now()
		f.first[key] = first
	}
	return first
}

func (f *weeklyBatchFailures) clear(key weeklyBatchWeek) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.first, key)
}

// flushWeeklyBatch delivers every week of the batch that has closed, returning
// how many weeks it retired, including those that had nothing to send.
//
// deliver resolves and delivers one week. It returns every member it READ,
// delivered or not, and those are stamped after it succeeds, never before: a
// crash in between costs a re-run that is silent for whoever has the week's row,
// whereas marking first would lose the roundup. It must be safe to repeat, since a failed or re-selected week comes
// back.
//
// ctx is honoured between weeks: a week can be an unbounded number of
// sequential sends and Stop() blocks on the in-flight tick. Bailing is free
// because nothing is claimed at week level.
func (s *NotificationFilterService) flushWeeklyBatch(
	ctx context.Context,
	batch weeklyBatch,
	limit int,
	weekHold, maxAge time.Duration,
	deliver func(ctx context.Context, week string) ([]weeklyBatchMember, error),
) int {
	if s.db == nil {
		return 0
	}

	weeks, err := batch.weeksReadyToFlush(s.db, limit, weekHold)
	if err != nil {
		log.Printf("%s flush: %v", batch.name, err)
		return 0
	}

	retired, processed := 0, 0
	for i, week := range weeks {
		if ctx.Err() != nil {
			log.Printf("%s flush: tick canceled, %d weeks left for the next tick",
				batch.name, len(weeks)-i)
			break
		}
		processed++

		members, err := deliver(ctx, week)
		switch {
		case err == nil:
			batch.markDispatched(s.db, week, members)
			s.weeklyBatchFailures.clear(weeklyBatchWeek{batch.table, week})
			retired++
		case ctx.Err() != nil:
			// A cancelled tick is a deploy, not a failure, and must not advance
			// the poison-pill bound.
			log.Printf("%s flush: canceled mid-week for %s, left for the next tick", batch.name, week)
		default:
			// The rows stay undispatched so the next tick retries.
			log.Printf("%s flush: %v", batch.name, err)
			s.noteWeeklyBatchFailure(batch, week, maxAge, err)
		}
	}
	if processed > retired {
		log.Printf("%s flush: %d of %d weeks left undispatched for the next tick",
			batch.name, processed-retired, processed)
	}
	return retired
}

// deliverToEach runs deliver for every recipient of a week. One recipient's
// failure does not stop the others, and is returned at the end so the week stays
// undispatched; deliver must be safe to repeat for those it reached.
//
// ctx is honoured between recipients too, since one week can be an unbounded
// number of sends.
func deliverToEach[T any](
	ctx context.Context,
	batch weeklyBatch,
	week string,
	recipients []T,
	userID func(T) uint,
	deliver func(T) error,
) error {
	failed := 0
	for i, r := range recipients {
		if ctx.Err() != nil {
			return fmt.Errorf("%s delivery for week %s canceled after %d of %d recipients: %w",
				batch.name, week, i, len(recipients), ctx.Err())
		}
		if err := deliver(r); err != nil {
			log.Printf("%s notify: user %d, week %s: %v", batch.name, userID(r), week, err)
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%s delivery for week %s: %d of %d recipients failed",
			batch.name, week, failed, len(recipients))
	}
	return nil
}

// announceableAsOf judges a release as of its accrual, so only an edit to its date
// can drop it; the calendar moving on between accrual, delivery and reading
// cannot.
func announceableAsOf(accruedAt time.Time, day *string, year *int) bool {
	ok, _ := catalogm.ReleaseAnnounceable(&catalogm.Release{ReleaseDate: day, ReleaseYear: year}, accruedAt)
	return ok
}

// weeksReadyToFlush finds the week buckets that have closed: a week is ready
// when its Monday is at least weekHold old. The bound is on the BUCKET, not on
// MAX(created_at), so a trickle cannot starve a week and no max hold is needed.
// Oldest first, so a backlog drains in arrival order.
func (b weeklyBatch) weeksReadyToFlush(db *gorm.DB, limit int, weekHold time.Duration) ([]string, error) {
	cutoff := time.Now().UTC().Add(-weekHold).Format(time.DateOnly)
	var weeks []string
	// alert_week comes back as TEXT: it is only ever used as a day, and a DATE
	// scanned into time.Time carries a driver-dependent zone.
	err := db.Raw(`
		SELECT to_char(alert_week, 'YYYY-MM-DD') AS alert_week
		FROM `+b.table+`
		WHERE dispatched_at IS NULL
		  AND alert_week <= ?::date
		GROUP BY alert_week
		ORDER BY alert_week
		LIMIT ?
	`, cutoff, limit).Scan(&weeks).Error
	if err != nil {
		return nil, fmt.Errorf("weeks of %s ready to flush: %w", b.table, err)
	}
	return weeks, nil
}

// noteWeeklyBatchFailure records that a week's flush failed, and abandons it
// once it has been failing for longer than maxAge. Without a bound, a week that
// fails deterministically sits at the head of the oldest-first selection and
// re-occupies a slot every tick.
//
// It measures FAILURE DURATION, not bucket age: every eligible week is already
// at least seven days old, so a bucket-age bound would abandon every roundup on
// its first transient error. State is in memory, so a restart errs toward
// retrying.
func (s *NotificationFilterService) noteWeeklyBatchFailure(
	batch weeklyBatch,
	week string,
	maxAge time.Duration,
	cause error,
) {
	if maxAge <= 0 {
		return
	}
	key := weeklyBatchWeek{batch.table, week}
	failingFor := time.Since(s.weeklyBatchFailures.failingSince(key))
	if failingFor <= maxAge {
		return
	}

	// Loud, and per-week: this is a silent user-visible loss otherwise.
	log.Printf("%s flush: ABANDONING week %s after %s of continuous failures; "+
		"%s will not be told about that week's releases. last error: %v",
		batch.name, week, failingFor.Round(time.Second), batch.audience, cause)

	batch.retireWeek(s.db, week)
	s.weeklyBatchFailures.clear(key)
}

// markDispatched stamps the member rows a flush read, so the week stops being
// selected until a new member joins it.
//
// Bounded by the exact pairs that were read, never by a clock: accrual stamps
// created_at before its INSERT commits, so a row can become visible after a
// watermark while carrying an earlier created_at. A row the flush did not read
// keeps dispatched_at NULL and re-selects the week, where the delivery claim
// makes the re-run silent for whoever has the week's row. Pairs, not two id lists, which would stamp their
// cross product.
func (b weeklyBatch) markDispatched(db *gorm.DB, week string, members []weeklyBatchMember) {
	if len(members) == 0 {
		return
	}
	subjectIDs := make([]uint, 0, len(members))
	releaseIDs := make([]uint, 0, len(members))
	for _, m := range members {
		subjectIDs = append(subjectIDs, m.SubjectID)
		releaseIDs = append(releaseIDs, m.ReleaseID)
	}
	if err := db.Table(b.table).
		Where("alert_week = ?::date AND dispatched_at IS NULL", week).
		Where("("+b.subjectColumn+", release_id) IN (SELECT * FROM UNNEST(?::bigint[], ?::bigint[]))",
			pq.Array(subjectIDs), pq.Array(releaseIDs)).
		UpdateColumn("dispatched_at", gorm.Expr("NOW()")).Error; err != nil {
		log.Printf("%s flush: marking week %s dispatched: %v", b.name, week, err)
	}
}

// retireWeek stamps every pending row of the week, including rows no flush has
// read. Only the poison-pill bound uses it: its point is that the week stops
// being selected at all.
func (b weeklyBatch) retireWeek(db *gorm.DB, week string) {
	if err := db.Table(b.table).
		Where("alert_week = ?::date AND dispatched_at IS NULL", week).
		UpdateColumn("dispatched_at", gorm.Expr("NOW()")).Error; err != nil {
		log.Printf("%s flush: retiring week %s: %v", b.name, week, err)
	}
}
