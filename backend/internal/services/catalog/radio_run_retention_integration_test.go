package catalog

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// The janitor's sync run retention step, against the RadioSyncSuite Postgres
// testcontainer. No provider is called: no show has an episode to backfill.

// syncRunDeleteSQL identifies the retention statement among the raw statements
// the radio service runs.
const syncRunDeleteSQL = "DELETE FROM radio_sync_runs"

// syncRunDeleteHooks numbers the hooks onSyncRunDelete registers, so each has
// its own callback name.
var syncRunDeleteHooks atomic.Int64

// seedSyncRuns inserts n fetch runs on stationID that started at startedAt
// with status, each with errorsPerRun radio_sync_run_errors rows. A running
// run has no finished_at; any other status finishes at startedAt.
func (s *RadioSyncSuite) seedSyncRuns(stationID uint, startedAt time.Time, status string, n, errorsPerRun int) {
	var finishedAt *time.Time
	if status != catalogm.RadioSyncRunStatusRunning {
		finishedAt = &startedAt
	}
	s.Require().NoError(s.db.Exec(`
		INSERT INTO radio_sync_runs
			(station_id, run_type, trigger_source, status, started_at, finished_at, created_at, updated_at)
		SELECT ?, ?, ?, ?, ?, ?, NOW(), NOW()
		FROM generate_series(1, ?)
	`, stationID, catalogm.RadioSyncRunTypeFetch, catalogm.RadioSyncRunTriggerScheduled,
		status, startedAt, finishedAt, n).Error)
	if errorsPerRun == 0 {
		return
	}
	s.Require().NoError(s.db.Exec(`
		INSERT INTO radio_sync_run_errors (sync_run_id, category, detail, created_at)
		SELECT r.id, ?, 'seeded', NOW()
		FROM radio_sync_runs r CROSS JOIN generate_series(1, ?)
		WHERE r.station_id = ? AND r.started_at = ?
	`, catalogm.RadioSyncRunErrorParseError, errorsPerRun, stationID, startedAt).Error)
}

// countRunsStarted counts the runs whose started_at is at startedAt.
func (s *RadioSyncSuite) countRunsStarted(startedAt time.Time) int64 {
	var n int64
	s.Require().NoError(s.db.Model(&catalogm.RadioSyncRun{}).
		Where("started_at = ?", startedAt).Count(&n).Error)
	return n
}

// countRunErrorsStarted counts the errors of the runs whose started_at is at
// startedAt.
func (s *RadioSyncSuite) countRunErrorsStarted(startedAt time.Time) int64 {
	var n int64
	s.Require().NoError(s.db.Model(&catalogm.RadioSyncRunError{}).
		Joins("JOIN radio_sync_runs ON radio_sync_runs.id = radio_sync_run_errors.sync_run_id").
		Where("radio_sync_runs.started_at = ?", startedAt).Count(&n).Error)
	return n
}

// countAllRunErrors counts every radio_sync_run_errors row.
func (s *RadioSyncSuite) countAllRunErrors() int64 {
	var n int64
	s.Require().NoError(s.db.Model(&catalogm.RadioSyncRunError{}).Count(&n).Error)
	return n
}

// newIsolatedRadioService returns a radio service over the suite's connection
// pool with a gorm handle of its own, so a callback registered on its handle
// reaches no other test and no other handle's statements.
func (s *RadioSyncSuite) newIsolatedRadioService() *RadioService {
	sqlDB, err := s.db.DB()
	s.Require().NoError(err)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{DisableAutomaticPing: true})
	s.Require().NoError(err)
	return &RadioService{db: db}
}

// onSyncRunDelete registers fn on db's raw statements, run before or after
// each statement that deletes sync runs. db is a handle from
// newIsolatedRadioService.
func (s *RadioSyncSuite) onSyncRunDelete(db *gorm.DB, before bool, fn func(tx *gorm.DB)) {
	name := fmt.Sprintf("test:on_sync_run_delete:%d", syncRunDeleteHooks.Add(1))
	hook := func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), syncRunDeleteSQL) {
			fn(tx)
		}
	}
	raw := db.Callback().Raw()
	if before {
		s.Require().NoError(raw.Before("gorm:raw").Register(name, hook))
	} else {
		s.Require().NoError(raw.After("gorm:raw").Register(name, hook))
	}
}

// countSyncRunDeletes counts the statements on db that delete sync runs from
// here on.
func (s *RadioSyncSuite) countSyncRunDeletes(db *gorm.DB) func() int {
	var mu sync.Mutex
	var n int
	s.onSyncRunDelete(db, false, func(*gorm.DB) {
		mu.Lock()
		n++
		mu.Unlock()
	})
	return func() int {
		mu.Lock()
		defer mu.Unlock()
		return n
	}
}

// newJanitorService returns a reporting fetch service over an isolated radio
// service with the janitor's default windows, logging at Info into the returned
// buffer as JSON.
func (s *RadioSyncSuite) newJanitorService() (*RadioFetchService, *bytes.Buffer) {
	fs := s.newReportingFetchService()
	fs.radioService = s.newIsolatedRadioService()
	fs.janitorDormantDays = DefaultJanitorDormantDays
	fs.janitorBackfillLookbackDays = DefaultJanitorBackfillLookbackDays
	var buf bytes.Buffer
	fs.logger = slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	return fs, &buf
}

// loggedRunsDeleted returns sync_runs_deleted from every janitor cycle-complete
// record in buf.
func (s *RadioSyncSuite) loggedRunsDeleted(buf *bytes.Buffer) []int {
	var counts []int
	sc := bufio.NewScanner(bytes.NewReader(buf.Bytes()))
	for sc.Scan() {
		var rec struct {
			Msg             string `json:"msg"`
			SyncRunsDeleted *int   `json:"sync_runs_deleted"`
		}
		s.Require().NoError(json.Unmarshal(sc.Bytes(), &rec))
		if rec.Msg != "radio janitor cycle complete" {
			continue
		}
		s.Require().NotNil(rec.SyncRunsDeleted, "the cycle-complete line carries sync_runs_deleted")
		counts = append(counts, *rec.SyncRunsDeleted)
	}
	s.Require().NoError(sc.Err())
	return counts
}

// Runs that started more than the retention period ago are deleted with their
// errors; runs inside it keep theirs.
func (s *RadioSyncSuite) TestJanitorCycle_DeletesRunsOlderThanRetention() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	now := time.Now().Truncate(time.Microsecond)
	old := now.Add(-radioSyncRunRetention - 24*time.Hour)
	inside := now.Add(-radioSyncRunRetention + 24*time.Hour)
	recent := now.Add(-time.Hour)
	s.seedSyncRuns(st.ID, old, catalogm.RadioSyncRunStatusFailed, 3, 2)
	s.seedSyncRuns(st.ID, inside, catalogm.RadioSyncRunStatusSuccess, 2, 1)
	s.seedSyncRuns(st.ID, recent, catalogm.RadioSyncRunStatusPartial, 1, 1)

	fs, logs := s.newJanitorService()
	out := fs.runJanitorCycle()

	s.Require().NoError(out.err)
	s.Equal(3, out.rows, "the deleted runs are the only rows the cycle changed")
	s.Equal([]int{3}, s.loggedRunsDeleted(logs))
	s.Zero(s.countRunsStarted(old))
	s.Zero(s.countRunErrorsStarted(old), "the old runs' errors go with them")
	s.Equal(int64(2), s.countRunsStarted(inside))
	s.Equal(int64(2), s.countRunErrorsStarted(inside))
	s.Equal(int64(1), s.countRunsStarted(recent))
	s.Equal(int64(1), s.countRunErrorsStarted(recent))
	s.Equal(int64(3), s.countAllRunErrors())
}

// The cut-off is exclusive: a run that started exactly at it is kept, one a
// microsecond earlier is deleted. Every instant here is whole microseconds, as
// Postgres stores it, so the comparison is the same on every platform's clock.
func (s *RadioSyncSuite) TestDeleteSyncRunsStartedBefore_RunAtTheCutoffIsKept() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	cutoff := time.Now().Add(-radioSyncRunRetention).Truncate(time.Microsecond)
	before := cutoff.Add(-time.Microsecond)
	after := cutoff.Add(time.Microsecond)
	s.seedSyncRuns(st.ID, before, catalogm.RadioSyncRunStatusSuccess, 1, 1)
	s.seedSyncRuns(st.ID, cutoff, catalogm.RadioSyncRunStatusSuccess, 1, 1)
	s.seedSyncRuns(st.ID, after, catalogm.RadioSyncRunStatusSuccess, 1, 1)

	deleted, stopped, err := s.svc.deleteSyncRunsStartedBefore(cutoff, radioSyncRunDeleteBatchSize, nil)

	s.Require().NoError(err)
	s.False(stopped)
	s.Equal(1, deleted)
	s.Zero(s.countRunsStarted(before))
	s.Zero(s.countRunErrorsStarted(before))
	s.Equal(int64(1), s.countRunsStarted(cutoff), "a run that started at the cut-off is not older than it")
	s.Equal(int64(1), s.countRunErrorsStarted(cutoff))
	s.Equal(int64(1), s.countRunsStarted(after))
}

// Age decides, not status: an old run still marked running is deleted, and a
// new one marked running is kept.
func (s *RadioSyncSuite) TestJanitorCycle_DeletesOldRunningRun_KeepsNewRunningRun() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	now := time.Now().Truncate(time.Microsecond)
	oldRunning := now.Add(-radioSyncRunRetention - 24*time.Hour)
	newRunning := now.Add(-radioSyncRunRetention + 24*time.Hour)
	s.seedSyncRuns(st.ID, oldRunning, catalogm.RadioSyncRunStatusRunning, 1, 1)
	s.seedSyncRuns(st.ID, newRunning, catalogm.RadioSyncRunStatusRunning, 1, 1)

	fs, _ := s.newJanitorService()
	out := fs.runJanitorCycle()

	s.Require().NoError(out.err)
	s.Zero(s.countRunsStarted(oldRunning))
	s.Zero(s.countRunErrorsStarted(oldRunning))
	var kept catalogm.RadioSyncRun
	s.Require().NoError(s.db.First(&kept, "started_at = ?", newRunning).Error)
	s.Equal(catalogm.RadioSyncRunStatusRunning, kept.Status, "a new running run is left as it is")
	s.Nil(kept.FinishedAt)
}

// More old runs than one batch are all deleted in one cycle, and the cycle
// returns and logs the total.
func (s *RadioSyncSuite) TestJanitorCycle_DeletesMoreThanOneBatch() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	now := time.Now().Truncate(time.Microsecond)
	old := now.Add(-radioSyncRunRetention - 24*time.Hour)
	older := now.Add(-radioSyncRunRetention - 48*time.Hour)
	recent := now.Add(-time.Hour)
	s.seedSyncRuns(st.ID, older, catalogm.RadioSyncRunStatusSuccess, radioSyncRunDeleteBatchSize, 0)
	s.seedSyncRuns(st.ID, old, catalogm.RadioSyncRunStatusSuccess, radioSyncRunDeleteBatchSize+7, 1)
	s.seedSyncRuns(st.ID, recent, catalogm.RadioSyncRunStatusSuccess, 1, 1)
	total := 2*radioSyncRunDeleteBatchSize + 7

	fs, logs := s.newJanitorService()
	deletes := s.countSyncRunDeletes(fs.radioService.db)
	out := fs.runJanitorCycle()

	s.Require().NoError(out.err)
	s.Equal(total, out.rows)
	s.Equal([]int{total}, s.loggedRunsDeleted(logs))
	s.Equal(3, deletes(), "two full batches, then a short one that ends the loop")
	s.Zero(s.countRunsStarted(older))
	s.Zero(s.countRunsStarted(old))
	s.Equal(int64(1), s.countRunsStarted(recent))
	s.Equal(int64(1), s.countAllRunErrors(), "only the recent run's error is left")
}

// With nothing to delete the step runs one statement, reports zero, and the
// cycle succeeds.
func (s *RadioSyncSuite) TestJanitorCycle_NothingToDelete_ReportsZero() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	recent := time.Now().Truncate(time.Microsecond).Add(-time.Hour)
	s.seedSyncRuns(st.ID, recent, catalogm.RadioSyncRunStatusSuccess, 2, 1)

	fs, logs := s.newJanitorService()
	deletes := s.countSyncRunDeletes(fs.radioService.db)
	out := fs.runJanitorCycle()

	s.Require().NoError(out.err)
	s.Zero(out.rows)
	s.Equal([]int{0}, s.loggedRunsDeleted(logs))
	s.Equal(1, deletes(), "one statement finds nothing and ends the step")
	s.Equal(int64(2), s.countRunsStarted(recent))
}

// A failed delete fails the cycle, named as the retention step, like any other
// janitor step; the other steps still run and the old runs stay.
func (s *RadioSyncSuite) TestJanitorCycle_RetentionDeleteFails_FailsNamingTheStep() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	old := time.Now().Truncate(time.Microsecond).Add(-radioSyncRunRetention - 24*time.Hour)
	s.seedSyncRuns(st.ID, old, catalogm.RadioSyncRunStatusSuccess, 2, 1)
	errDeleteRefused := errors.New("delete refused")

	fs, logs := s.newJanitorService()
	s.onSyncRunDelete(fs.radioService.db, true, func(tx *gorm.DB) { _ = tx.AddError(errDeleteRefused) })
	out := fs.runJanitorCycle()

	s.Require().Error(out.err)
	s.ErrorIs(out.err, errDeleteRefused)
	s.Contains(out.err.Error(), "sync run retention: deleting sync runs started before")
	s.NotContains(out.err.Error(), "lifecycle reconcile")
	s.NotContains(out.err.Error(), "play_count reconcile")
	s.Equal([]int{0}, s.loggedRunsDeleted(logs), "the later steps still run and the cycle still logs")
	s.Equal(int64(2), s.countRunsStarted(old))
}

// A stop request between batches ends the step after the batch in flight. The
// runs not yet deleted stay for a later cycle, and the stop is not a failure.
func (s *RadioSyncSuite) TestJanitorCycle_StopBetweenBatches_EndsWithoutFailure() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	old := time.Now().Truncate(time.Microsecond).Add(-radioSyncRunRetention - 24*time.Hour)
	s.seedSyncRuns(st.ID, old, catalogm.RadioSyncRunStatusSuccess, 2*radioSyncRunDeleteBatchSize+7, 0)
	fs, logs := s.newJanitorService()
	deletes := s.countSyncRunDeletes(fs.radioService.db)
	var once sync.Once
	s.onSyncRunDelete(fs.radioService.db, false, func(*gorm.DB) { once.Do(func() { close(fs.stopCh) }) })
	out := fs.runJanitorCycle()

	s.Require().NoError(out.err)
	s.Equal(radioSyncRunDeleteBatchSize, out.rows, "only the batch in flight when the stop came")
	s.Equal([]int{radioSyncRunDeleteBatchSize}, s.loggedRunsDeleted(logs))
	s.Equal(1, deletes(), "no batch starts after the stop")
	s.Equal(int64(radioSyncRunDeleteBatchSize+7), s.countRunsStarted(old))
}

// A stop requested before the step starts deletes nothing.
func (s *RadioSyncSuite) TestDeleteSyncRunsStartedBefore_StoppedBeforeStart_DeletesNothing() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	old := time.Now().Truncate(time.Microsecond).Add(-radioSyncRunRetention - 24*time.Hour)
	s.seedSyncRuns(st.ID, old, catalogm.RadioSyncRunStatusSuccess, 3, 0)
	stop := make(chan struct{})
	close(stop)

	deleted, stopped, err := s.svc.deleteSyncRunsStartedBefore(time.Now().Add(-radioSyncRunRetention), radioSyncRunDeleteBatchSize, stop)

	s.Require().NoError(err)
	s.True(stopped)
	s.Zero(deleted)
	s.Equal(int64(3), s.countRunsStarted(old))
}
