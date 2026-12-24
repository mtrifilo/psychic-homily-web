package shared

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// The failing claim, like the overdue claim, is one SQL statement whose
// guarantees (once per occurrence, database clock, exclusion of overdue rows)
// only real Postgres can prove.

const failingAlertMigration = "20261222044525_add_failing_alert_to_background_service_runs"

// runRow reads a loop's whole row back.
func runRow(t *testing.T, db *gorm.DB, name string) BackgroundServiceRun {
	t.Helper()
	var got BackgroundServiceRun
	require.NoError(t, db.Table("background_service_runs").Where("name = ?", name).Take(&got).Error)
	return got
}

// completeCycle claims and completes one cycle of name with cycleErr.
func completeCycle(t *testing.T, store *GormRunStore, name string, cycleErr error) {
	t.Helper()
	ctx := context.Background()
	token, ok, err := store.Claim(ctx, name, time.Hour, time.Hour, true)
	require.NoError(t, err)
	require.True(t, ok, "claim %s", name)
	require.NoError(t, store.Complete(ctx, name, token, CycleOutcome{Err: cycleErr, Duration: time.Second}))
}

// seedFailing registers an hourly loop that completed ten minutes ago (well
// inside the overdue threshold) with a failure streak of failures cycles whose
// start is failingFor ago on the database clock, or NULL when failingFor is nil.
func seedFailing(t *testing.T, db *gorm.DB, store *GormRunStore, name string, failures int, failingFor *time.Duration) {
	t.Helper()
	seedFailingEvery(t, db, store, name, time.Hour, failures, failingFor)
}

// seedFailingEvery is seedFailing for a loop with the given interval. Its last
// completion is ten minutes ago, inside the overdue threshold for every
// interval, since the threshold's floor is interval + lease + recovery margin.
func seedFailingEvery(t *testing.T, db *gorm.DB, store *GormRunStore, name string, interval time.Duration, failures int, failingFor *time.Duration) {
	t.Helper()
	registerLoop(t, store, name, interval)
	backdateCompletion(t, db, name, 10*time.Minute)
	require.NoError(t, db.Exec(`
		UPDATE background_service_runs
		SET consecutive_failures = ?, last_outcome = 'error', failing_since = NULL
		WHERE name = ?`, failures, name).Error)
	if failingFor != nil {
		backdateColumn(t, db, name, "failing_since", *failingFor)
	}
}

func ago(d time.Duration) *time.Duration { return &d }

func findFailing(loops []FailingLoop, name string) (FailingLoop, bool) {
	for _, l := range loops {
		if l.Name == name {
			return l, true
		}
	}
	return FailingLoop{}, false
}

func claimFailing(t *testing.T, store *GormRunStore) []FailingLoop {
	t.Helper()
	loops, err := store.ClaimFailingAlerts(context.Background(), testAlertWindow)
	require.NoError(t, err)
	return loops
}

func timesEqual(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

// A failed cycle starts a streak, a later failure keeps its start, a success
// ends it, and none of them touch the failing throttle.
func TestComplete_FailingSinceTracksTheStreak(t *testing.T) {
	db, store := setupRunStore(t)
	name := "streaky"
	registerLoop(t, store, name, time.Hour)
	backdateColumn(t, db, name, "last_failure_alert_at", time.Hour)
	stamp := runRow(t, db, name).LastFailureAlertAt
	require.NotNil(t, stamp)

	completeCycle(t, store, name, errors.New("first failure"))
	first := runRow(t, db, name)
	require.NotNil(t, first.FailingSince, "the first failed cycle must stamp when the streak began")
	assert.True(t, timesEqual(stamp, first.LastFailureAlertAt), "a failed cycle must not touch last_failure_alert_at")

	// Push the streak start into the past so a rewrite to NOW() would show.
	backdateColumn(t, db, name, "failing_since", 2*time.Hour)
	before := runRow(t, db, name).FailingSince

	completeCycle(t, store, name, errors.New("second failure"))
	second := runRow(t, db, name)
	assert.Equal(t, 2, second.ConsecutiveFailures)
	assert.True(t, timesEqual(before, second.FailingSince), "a later failure must keep the streak's start")
	assert.True(t, timesEqual(stamp, second.LastFailureAlertAt), "a failed cycle must not touch last_failure_alert_at")

	// An interrupted cycle is not a failure and leaves the streak alone.
	token, ok, err := store.Claim(context.Background(), name, time.Hour, time.Hour, true)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, store.Complete(context.Background(), name, token, CycleOutcome{Interrupted: true}))
	interrupted := runRow(t, db, name)
	assert.Equal(t, 2, interrupted.ConsecutiveFailures)
	assert.True(t, timesEqual(before, interrupted.FailingSince), "an interrupted cycle must not touch the streak")

	completeCycle(t, store, name, nil)
	recovered := runRow(t, db, name)
	assert.Nil(t, recovered.FailingSince, "a success must end the streak")
	assert.Zero(t, recovered.ConsecutiveFailures)
	assert.True(t, timesEqual(stamp, recovered.LastFailureAlertAt), "a success must not touch last_failure_alert_at")

	// A panicked cycle is a failed cycle and starts a streak too.
	token, ok, err = store.Claim(context.Background(), name, time.Hour, time.Hour, true)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, store.Complete(context.Background(), name, token, CycleOutcome{Panicked: true}))
	panicked := runRow(t, db, name)
	assert.Equal(t, 1, panicked.ConsecutiveFailures)
	assert.NotNil(t, panicked.FailingSince, "a panicked cycle must start a streak")
}

// The failed cycle that starts a streak stamps now even over a stamp a writer
// that does not know the column left behind, and a streak whose start was not
// recorded stays unrecorded.
func TestComplete_FailingSinceOnlyRecordsAStartItSaw(t *testing.T) {
	db, store := setupRunStore(t)

	registerLoop(t, store, "stale-stamp", time.Hour)
	backdateColumn(t, db, "stale-stamp", "failing_since", 5*24*time.Hour)
	stale := runRow(t, db, "stale-stamp").FailingSince
	require.NotNil(t, stale)
	require.Zero(t, runRow(t, db, "stale-stamp").ConsecutiveFailures)
	completeCycle(t, store, "stale-stamp", errors.New("new streak"))
	fresh := runRow(t, db, "stale-stamp").FailingSince
	require.NotNil(t, fresh)
	assert.True(t, fresh.After(*stale), "the first failure of a streak must replace a stale stamp with now")
	var age float64
	require.NoError(t, db.Raw(`SELECT EXTRACT(EPOCH FROM NOW() - failing_since) FROM background_service_runs WHERE name = ?`,
		"stale-stamp").Scan(&age).Error)
	assert.Less(t, age, 60.0, "the new stamp is now on the database clock")

	registerLoop(t, store, "unrecorded-start", time.Hour)
	require.NoError(t, db.Exec(`UPDATE background_service_runs SET consecutive_failures = 3, failing_since = NULL
		WHERE name = ?`, "unrecorded-start").Error)
	completeCycle(t, store, "unrecorded-start", errors.New("still failing"))
	row := runRow(t, db, "unrecorded-start")
	assert.Equal(t, 4, row.ConsecutiveFailures)
	assert.Nil(t, row.FailingSince, "a later failure must not invent a start for a streak it did not see begin")
}

// A stamp at or before the last recorded success is stale: it fires neither the
// age rule nor the title. The count rule still reports the loop.
func TestClaimFailingAlerts_IgnoresAStampOlderThanTheLastSuccess(t *testing.T) {
	db, store := setupRunStore(t)

	seedFailing(t, db, store, "one-run-stale-stamp", 1, ago(5*24*time.Hour))
	backdateColumn(t, db, "one-run-stale-stamp", "last_success_at", 24*time.Hour)
	seedFailing(t, db, store, "ten-runs-stale-stamp", 10, ago(5*24*time.Hour))
	backdateColumn(t, db, "ten-runs-stale-stamp", "last_success_at", 24*time.Hour)
	seedFailing(t, db, store, "one-run-never-succeeded", 1, ago(4*24*time.Hour))

	loops := claimFailing(t, store)
	_, oneStale := findFailing(loops, "one-run-stale-stamp")
	assert.False(t, oneStale, "a stamp older than the last success must not fire the age rule")
	assert.Nil(t, runRow(t, db, "one-run-stale-stamp").LastFailureAlertAt)

	tenStale, found := findFailing(loops, "ten-runs-stale-stamp")
	require.True(t, found, "the count rule does not read the stamp")
	assert.Nil(t, tenStale.FailingSince, "a stale stamp must not reach the alert")
	assert.NotNil(t, runRow(t, db, "ten-runs-stale-stamp").FailingSince, "the claim reads the stamp, it does not clear it")

	neverSucceeded, found := findFailing(loops, "one-run-never-succeeded")
	require.True(t, found, "a loop that never succeeded is judged by its recorded start")
	assert.NotNil(t, neverSucceeded.FailingSince)
}

// The owner's rule from both sides: 10 failed runs in a row, or failing for 3
// days, whichever comes first.
func TestClaimFailingAlerts_RunsOrDays(t *testing.T) {
	db, store := setupRunStore(t)

	seedFailing(t, db, store, "ten-runs-an-hour", 10, ago(time.Hour))
	seedFailing(t, db, store, "one-run-three-days", 1, ago(failingAlertAge+time.Minute))
	seedFailing(t, db, store, "nine-runs-two-days", 9, ago(48*time.Hour))
	seedFailing(t, db, store, "nine-runs-just-under", 9, ago(failingAlertAge-time.Minute))
	seedFailing(t, db, store, "no-failures", 0, nil)
	seedFailing(t, db, store, "ten-runs-unrecorded", 10, nil)
	seedFailing(t, db, store, "three-runs-unrecorded", 3, nil)

	loops := claimFailing(t, store)
	for name, want := range map[string]bool{
		"ten-runs-an-hour":      true,
		"one-run-three-days":    true,
		"nine-runs-two-days":    false,
		"nine-runs-just-under":  false,
		"no-failures":           false,
		"ten-runs-unrecorded":   true,
		"three-runs-unrecorded": false,
	} {
		_, got := findFailing(loops, name)
		assert.Equal(t, want, got, "claimed %s", name)
		stamped := runRow(t, db, name).LastFailureAlertAt != nil
		assert.Equal(t, want, stamped, "last_failure_alert_at stamped on %s", name)
	}

	got, _ := findFailing(loops, "one-run-three-days")
	assert.Equal(t, 1, got.ConsecutiveFailures)
	assert.Equal(t, time.Hour, got.Interval())
	require.NotNil(t, got.FailingSince)
	unrecorded, _ := findFailing(loops, "ten-runs-unrecorded")
	assert.Nil(t, unrecorded.FailingSince)
}

// assertClaimedExactly claims once and checks, for every named row, both the
// returned set and the throttle stamp against want.
func assertClaimedExactly(t *testing.T, db *gorm.DB, store *GormRunStore, want map[string]bool) []FailingLoop {
	t.Helper()
	loops := claimFailing(t, store)
	for name, claimed := range want {
		_, got := findFailing(loops, name)
		assert.Equal(t, claimed, got, "claimed %s", name)
		stamped := runRow(t, db, name).LastFailureAlertAt != nil
		assert.Equal(t, claimed, stamped, "last_failure_alert_at stamped on %s", name)
	}
	return loops
}

// The owner's rule for a loop that runs more often than hourly: 10 failed runs
// in a row AND at least an hour of failing, read from the recorded start, or
// from the runs when the start is not recorded. The age rule alone never
// claims it.
func TestClaimFailingAlerts_FastLoopNeedsTenRunsAndAnHour(t *testing.T) {
	db, store := setupRunStore(t)
	const halfMinute, fiveMinutes = 30 * time.Second, 5 * time.Minute

	seedFailingEvery(t, db, store, "30s-ten-runs-five-minutes", halfMinute, 10, ago(5*time.Minute))
	seedFailingEvery(t, db, store, "30s-ten-runs-61-minutes", halfMinute, 10, ago(61*time.Minute))
	seedFailingEvery(t, db, store, "30s-nine-runs-two-hours", halfMinute, 9, ago(2*time.Hour))
	seedFailingEvery(t, db, store, "30s-one-run-four-days", halfMinute, 1, ago(4*24*time.Hour))
	seedFailingEvery(t, db, store, "30s-120-runs-unrecorded", halfMinute, 120, nil)
	seedFailingEvery(t, db, store, "30s-119-runs-unrecorded", halfMinute, 119, nil)
	seedFailingEvery(t, db, store, "300s-ten-runs-46-minutes", fiveMinutes, 10, ago(46*time.Minute))
	seedFailingEvery(t, db, store, "300s-13-runs-61-minutes", fiveMinutes, 13, ago(61*time.Minute))
	seedFailingEvery(t, db, store, "3599s-ten-runs-five-minutes", failingFastLoopInterval-time.Second, 10, ago(5*time.Minute))

	loops := assertClaimedExactly(t, db, store, map[string]bool{
		"30s-ten-runs-five-minutes":   false,
		"30s-ten-runs-61-minutes":     true,
		"30s-nine-runs-two-hours":     false,
		"30s-one-run-four-days":       false,
		"30s-120-runs-unrecorded":     true,
		"30s-119-runs-unrecorded":     false,
		"300s-ten-runs-46-minutes":    false,
		"300s-13-runs-61-minutes":     true,
		"3599s-ten-runs-five-minutes": false,
	})

	recorded, _ := findFailing(loops, "30s-ten-runs-61-minutes")
	assert.Equal(t, 10, recorded.ConsecutiveFailures)
	assert.Equal(t, halfMinute, recorded.Interval())
	assert.NotNil(t, recorded.FailingSince)
	unrecorded, _ := findFailing(loops, "30s-120-runs-unrecorded")
	assert.Nil(t, unrecorded.FailingSince)
}

// A fast loop whose stored start is at or before its last success has no
// recorded start: its hour is read from its runs, never from the stale stamp.
func TestClaimFailingAlerts_FastLoopIgnoresAStaleStamp(t *testing.T) {
	db, store := setupRunStore(t)
	const halfMinute = 30 * time.Second

	for name, failures := range map[string]int{
		"30s-ten-runs-stale-stamp": 10,
		"30s-119-runs-stale-stamp": 119,
		"30s-120-runs-stale-stamp": 120,
	} {
		seedFailingEvery(t, db, store, name, halfMinute, failures, ago(2*time.Hour))
		backdateColumn(t, db, name, "last_success_at", time.Hour)
	}

	loops := assertClaimedExactly(t, db, store, map[string]bool{
		"30s-ten-runs-stale-stamp": false,
		"30s-119-runs-stale-stamp": false,
		"30s-120-runs-stale-stamp": true,
	})
	claimed, _ := findFailing(loops, "30s-120-runs-stale-stamp")
	assert.Nil(t, claimed.FailingSince, "a stale stamp must not reach the alert")
}

// A loop that runs hourly or less often keeps the 10-runs-or-3-days rule, an
// hourly one included: 10 failed runs are claimed whatever the streak's age.
func TestClaimFailingAlerts_HourlyAndDailyLoopsKeepTheirRule(t *testing.T) {
	db, store := setupRunStore(t)
	const day = 24 * time.Hour

	seedFailingEvery(t, db, store, "hourly-ten-runs-five-minutes", failingFastLoopInterval, 10, ago(5*time.Minute))
	seedFailingEvery(t, db, store, "hourly-one-run-three-days", failingFastLoopInterval, 1, ago(failingAlertAge+time.Minute))
	seedFailingEvery(t, db, store, "daily-ten-runs-five-minutes", day, 10, ago(5*time.Minute))
	seedFailingEvery(t, db, store, "daily-one-run-three-days", day, 1, ago(failingAlertAge+time.Minute))
	seedFailingEvery(t, db, store, "daily-one-run-just-under", day, 1, ago(failingAlertAge-time.Minute))

	assertClaimedExactly(t, db, store, map[string]bool{
		"hourly-ten-runs-five-minutes": true,
		"hourly-one-run-three-days":    true,
		"daily-ten-runs-five-minutes":  true,
		"daily-one-run-three-days":     true,
		"daily-one-run-just-under":     false,
	})
}

// A fast loop that meets its rule is still subject to the retirement gate, the
// not-overdue condition and the throttle.
func TestClaimFailingAlerts_FastLoopKeepsTheOtherConditions(t *testing.T) {
	db, store := setupRunStore(t)
	const halfMinute = 30 * time.Second

	seedFailingEvery(t, db, store, "fast-claimable", halfMinute, 10, ago(61*time.Minute))
	seedFailingEvery(t, db, store, "fast-retired", halfMinute, 10, ago(61*time.Minute))
	retireRow(t, db, "fast-retired")
	seedFailingEvery(t, db, store, "fast-overdue", halfMinute, 10, ago(61*time.Minute))
	backdateColumn(t, db, "fast-overdue", "last_completed_at", 5*time.Hour)
	seedFailingEvery(t, db, store, "fast-throttled", halfMinute, 10, ago(61*time.Minute))
	backdateColumn(t, db, "fast-throttled", "last_failure_alert_at", time.Hour)

	throttledStamp := runRow(t, db, "fast-throttled").LastFailureAlertAt
	require.NotNil(t, throttledStamp)

	loops := claimFailing(t, store)
	for name, want := range map[string]bool{
		"fast-claimable": true,
		"fast-retired":   false,
		"fast-overdue":   false,
		"fast-throttled": false,
	} {
		_, got := findFailing(loops, name)
		assert.Equal(t, want, got, "claimed %s", name)
	}
	assert.NotNil(t, runRow(t, db, "fast-claimable").LastFailureAlertAt, "the claim must stamp the fast loop")
	assert.Nil(t, runRow(t, db, "fast-retired").LastFailureAlertAt)
	assert.Nil(t, runRow(t, db, "fast-overdue").LastFailureAlertAt)
	assert.True(t, timesEqual(throttledStamp, runRow(t, db, "fast-throttled").LastFailureAlertAt),
		"a throttled fast loop keeps its stamp")

	_, again := findFailing(claimFailing(t, store), "fast-claimable")
	assert.False(t, again, "a second pass inside the window must not report the fast loop again")
}

// A retired row does not alert, whether its registration was cleared or has
// aged past the retirement window.
func TestClaimFailingAlerts_RetiredRowIsSilent(t *testing.T) {
	db, store := setupRunStore(t)
	ctx := context.Background()

	seedFailing(t, db, store, "retired-explicitly", 10, ago(4*24*time.Hour))
	require.NoError(t, store.Retire(ctx, "retired-explicitly"))
	seedFailing(t, db, store, "retired-by-age", 10, ago(4*24*time.Hour))
	retireRow(t, db, "retired-by-age")
	seedFailing(t, db, store, "still-wired", 10, ago(4*24*time.Hour))

	loops := claimFailing(t, store)
	_, explicit := findFailing(loops, "retired-explicitly")
	_, aged := findFailing(loops, "retired-by-age")
	_, wired := findFailing(loops, "still-wired")
	assert.False(t, explicit, "a row with no registration is retired")
	assert.False(t, aged, "a row registered longer ago than the retirement window is retired")
	assert.True(t, wired, "the gate must not silence a registered row")
}

// A loop that failed and then stopped is reported once, as overdue.
func TestClaimFailingAlerts_OverdueRowBelongsToTheOverdueAlert(t *testing.T) {
	db, store := setupRunStore(t)
	name := "failed-then-stopped"
	seedFailing(t, db, store, name, 10, ago(4*24*time.Hour))
	backdateColumn(t, db, name, "last_completed_at", 5*time.Hour)

	_, failing := findFailing(claimFailing(t, store), name)
	assert.False(t, failing, "the failing claim must skip a row the overdue claim takes")
	assert.Nil(t, runRow(t, db, name).LastFailureAlertAt)

	overdue, err := store.ClaimOverdueAlerts(context.Background(), testAlertWindow)
	require.NoError(t, err)
	_, found := findLoop(overdue, name)
	assert.True(t, found, "the overdue claim must still take it")
}

// Once per re-alert window per loop, across streaks.
func TestClaimFailingAlerts_ThrottlesAcrossStreaks(t *testing.T) {
	db, store := setupRunStore(t)
	name := "flapping"
	seedFailing(t, db, store, name, 10, ago(time.Hour))

	_, first := findFailing(claimFailing(t, store), name)
	require.True(t, first)
	_, again := findFailing(claimFailing(t, store), name)
	assert.False(t, again, "a second pass inside the window must not report again")

	// The loop recovers, then starts a new ten-failure streak inside the window.
	completeCycle(t, store, name, nil)
	for range failingAlertRuns {
		completeCycle(t, store, name, errors.New("broken again"))
	}
	row := runRow(t, db, name)
	require.Equal(t, failingAlertRuns, row.ConsecutiveFailures)
	require.NotNil(t, row.LastFailureAlertAt, "completed cycles must not clear the failing throttle")
	_, reopened := findFailing(claimFailing(t, store), name)
	assert.False(t, reopened, "a new streak inside the window must not reopen the alert")

	backdateColumn(t, db, name, "last_failure_alert_at", testAlertWindow+time.Hour)
	_, after := findFailing(claimFailing(t, store), name)
	assert.True(t, after, "once the window has passed a still-failing loop reports again")
}

// Two claimers on two connections, both waiting on the same row lock: exactly
// one gets the row.
func TestClaimFailingAlerts_ConcurrentClaimersReportOnce(t *testing.T) {
	db, store := setupRunStore(t)
	name := "contended-failing"
	seedFailing(t, db, store, name, 10, ago(time.Hour))

	lockTx := db.Begin()
	require.NoError(t, lockTx.Error)
	defer lockTx.Rollback()
	require.NoError(t, lockTx.Exec(`SELECT 1 FROM background_service_runs WHERE name = ? FOR UPDATE`, name).Error)

	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		total int
		errs  []error
	)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := db.Connection(func(conn *gorm.DB) error {
				loops, err := NewGormRunStore(conn).ClaimFailingAlerts(context.Background(), testAlertWindow)
				if err != nil {
					return err
				}
				if _, found := findFailing(loops, name); found {
					mu.Lock()
					total++
					mu.Unlock()
				}
				return nil
			})
			if err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		}()
	}

	require.Eventually(t, func() bool {
		var waiting int64
		require.NoError(t, db.Raw(`
			SELECT COUNT(*) FROM pg_stat_activity
			WHERE datname = current_database()
			  AND pid <> pg_backend_pid()
			  AND state = 'active'
			  AND wait_event_type = 'Lock'
			  AND query LIKE '%last_failure_alert_at = NOW()%'`).Scan(&waiting).Error)
		return waiting == 2
	}, 10*time.Second, 5*time.Millisecond, "both claimers must be waiting on the row lock")
	require.NoError(t, lockTx.Commit().Error)
	wg.Wait()

	require.Empty(t, errs)
	assert.Equal(t, 1, total, "the claim must be atomic: exactly one claimer gets the row")
}

// A released claim is claimable again on the next pass.
func TestReleaseFailingAlert_MakesTheRowClaimableAgain(t *testing.T) {
	db, store := setupRunStore(t)
	name := "undelivered-failing"
	seedFailing(t, db, store, name, 10, ago(time.Hour))

	_, first := findFailing(claimFailing(t, store), name)
	require.True(t, first)
	require.NoError(t, store.ReleaseFailingAlert(context.Background(), name))
	assert.Nil(t, runRow(t, db, name).LastFailureAlertAt)
	_, again := findFailing(claimFailing(t, store), name)
	assert.True(t, again, "a released claim must be reported again")
}

// Each claim writes only its own throttle column.
func TestAlertClaims_TouchOnlyTheirOwnColumns(t *testing.T) {
	db, store := setupRunStore(t)

	// Failing, not overdue, carrying an overdue stamp from an earlier episode.
	seedFailing(t, db, store, "failing-only", 10, ago(time.Hour))
	backdateColumn(t, db, "failing-only", "last_overdue_alert_at", 30*time.Hour)
	overdueStampBefore := runRow(t, db, "failing-only").LastOverdueAlertAt

	// Overdue and failing, carrying an old failing stamp.
	seedFailing(t, db, store, "overdue-and-failing", 10, ago(4*24*time.Hour))
	backdateColumn(t, db, "overdue-and-failing", "last_completed_at", 5*time.Hour)
	backdateColumn(t, db, "overdue-and-failing", "last_failure_alert_at", 30*time.Hour)
	failingBefore := runRow(t, db, "overdue-and-failing")

	_, claimed := findFailing(claimFailing(t, store), "failing-only")
	require.True(t, claimed)
	assert.True(t, timesEqual(overdueStampBefore, runRow(t, db, "failing-only").LastOverdueAlertAt),
		"the failing claim must not change last_overdue_alert_at")

	overdue, err := store.ClaimOverdueAlerts(context.Background(), testAlertWindow)
	require.NoError(t, err)
	_, found := findLoop(overdue, "overdue-and-failing")
	require.True(t, found)
	after := runRow(t, db, "overdue-and-failing")
	assert.True(t, timesEqual(failingBefore.LastFailureAlertAt, after.LastFailureAlertAt),
		"the overdue claim must not change last_failure_alert_at")
	assert.True(t, timesEqual(failingBefore.FailingSince, after.FailingSince),
		"the overdue claim must not change failing_since")
}

// The health check's pass reports a failing loop end to end through the real
// store and the installed handler, once.
func TestSweepHealthCheck_ReportsAFailingLoopOnce(t *testing.T) {
	db, store := setupRunStore(t)
	resetRegisteredLoops()
	t.Cleanup(resetRegisteredLoops)
	seedFailing(t, db, store, "failing-end-to-end", 10, ago(time.Hour))

	var received []FailingLoop
	SetFailingHandler(func(loop FailingLoop) { received = append(received, loop) })
	t.Cleanup(func() { SetFailingHandler(nil) })

	check := newTestHealthCheck(store)
	check.RunCheckNow(context.Background())
	check.RunCheckNow(context.Background())

	require.Len(t, received, 1, "one report, then the throttle holds")
	assert.Equal(t, "failing-end-to-end", received[0].Name)
	assert.NotNil(t, runRow(t, db, "failing-end-to-end").LastFailureAlertAt)
}

func failingAlertMigrationSQL(t *testing.T, suffix string) string {
	t.Helper()
	_, filename, _, _ := runtime.Caller(0)
	path := filepath.Join(filepath.Dir(filename), "..", "..", "..", "db", "migrations", failingAlertMigration+suffix)
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(content)
}

func runColumnExists(t *testing.T, db *gorm.DB, column string) bool {
	t.Helper()
	var n int64
	require.NoError(t, db.Raw(`
		SELECT COUNT(*) FROM information_schema.columns
		WHERE table_schema = current_schema()
		  AND table_name = 'background_service_runs'
		  AND column_name = ?`, column).Scan(&n).Error)
	return n == 1
}

// The migration goes down and up again on a table that holds rows, and the rows
// survive both directions.
func TestFailingAlertMigration_DownAndUpWithRows(t *testing.T) {
	db, store := setupRunStore(t)
	upSQL := failingAlertMigrationSQL(t, ".up.sql")
	downSQL := failingAlertMigrationSQL(t, ".down.sql")

	seedFailing(t, db, store, "migrated-failing", 10, ago(time.Hour))
	backdateColumn(t, db, "migrated-failing", "last_failure_alert_at", time.Hour)
	registerLoop(t, store, "migrated-healthy", time.Hour)

	migratedDown := false
	defer func() {
		if migratedDown {
			require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return tx.Exec(upSQL).Error }))
		}
	}()

	require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return tx.Exec(downSQL).Error }))
	migratedDown = true
	assert.False(t, runColumnExists(t, db, "failing_since"))
	assert.False(t, runColumnExists(t, db, "last_failure_alert_at"))
	var rows int64
	require.NoError(t, db.Raw(`SELECT COUNT(*) FROM background_service_runs`).Scan(&rows).Error)
	assert.Equal(t, int64(2), rows, "down keeps every row")

	require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return tx.Exec(upSQL).Error }))
	migratedDown = false
	assert.True(t, runColumnExists(t, db, "failing_since"))
	assert.True(t, runColumnExists(t, db, "last_failure_alert_at"))
	row := runRow(t, db, "migrated-failing")
	assert.Equal(t, 10, row.ConsecutiveFailures, "up keeps the row's run state")
	assert.Nil(t, row.FailingSince, "up adds the columns with no backfill")
	assert.Nil(t, row.LastFailureAlertAt)
}
