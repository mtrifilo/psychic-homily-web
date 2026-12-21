package catalog

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
)

// The janitor's sync run retention step, against the RadioSyncSuite Postgres
// testcontainer. No provider is called: no show has an episode to backfill.

// syncRunDeleteSQL identifies the retention statement among the raw statements
// the radio service runs. The statement-counting and stop hooks match it by
// this text, so a test that runs the statement and counts fewer statements
// than it expects may be seeing a hook that no longer recognises it.
const syncRunDeleteSQL = "DELETE FROM radio_sync_runs"

// refusedDeleteMessage is the error text the refusing trigger raises.
const refusedDeleteMessage = "sync run delete refused by the test trigger"

// syncRunDeleteHooks numbers the hooks onSyncRunDelete registers, so each has
// its own callback name.
var syncRunDeleteHooks atomic.Int64

// seedSyncRunBatch inserts n fetch runs on stationID with status that started
// at startedAt, each with errorsPerRun radio_sync_run_errors rows. A running
// run has no finished_at; any other status finishes at startedAt.
func (s *RadioSyncSuite) seedSyncRunBatch(stationID uint, status string, startedAt time.Time, n, errorsPerRun int) {
	var finishedAt *time.Time
	if status != catalogm.RadioSyncRunStatusRunning {
		finishedAt = &startedAt
	}
	s.Require().NoError(s.db.Exec(`
		WITH runs AS (
			INSERT INTO radio_sync_runs
				(station_id, run_type, trigger_source, status, started_at, finished_at, created_at, updated_at)
			SELECT ?, ?, ?, ?, ?, ?, NOW(), NOW()
			FROM generate_series(1, ?)
			RETURNING id
		)
		INSERT INTO radio_sync_run_errors (sync_run_id, category, detail, created_at)
		SELECT runs.id, ?, 'seeded', NOW()
		FROM runs CROSS JOIN generate_series(1, ?)
	`, stationID, catalogm.RadioSyncRunTypeFetch, catalogm.RadioSyncRunTriggerScheduled,
		status, startedAt, finishedAt, n,
		catalogm.RadioSyncRunErrorParseError, errorsPerRun).Error)
}

// countRunsStarted counts the runs whose started_at is at startedAt. Each test
// seeds every batch at its own instant, so an instant names one batch.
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
// pool with a gorm handle of its own, configured as the suite's handle is, so
// a callback registered on it reaches no other test.
func (s *RadioSyncSuite) newIsolatedRadioService() *RadioService {
	sqlDB, err := s.db.DB()
	s.Require().NoError(err)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}),
		&gorm.Config{TranslateError: true, DisableAutomaticPing: true})
	s.Require().NoError(err)
	return &RadioService{db: db}
}

// onSyncRunDelete runs fn after each statement on db that deletes sync runs.
// db is a handle from newIsolatedRadioService.
func (s *RadioSyncSuite) onSyncRunDelete(db *gorm.DB, fn func()) {
	name := fmt.Sprintf("test:on_sync_run_delete:%d", syncRunDeleteHooks.Add(1))
	s.Require().NoError(db.Callback().Raw().After("gorm:raw").Register(name, func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), syncRunDeleteSQL) {
			fn()
		}
	}))
}

// countSyncRunDeletes counts the statements on db that delete sync runs from
// here on.
func (s *RadioSyncSuite) countSyncRunDeletes(db *gorm.DB) func() int {
	var mu sync.Mutex
	var n int
	s.onSyncRunDelete(db, func() {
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

// refuseSyncRunDeletes installs a trigger that makes Postgres reject the
// delete of every radio_sync_runs row matching when, a trigger WHEN condition
// over OLD, with refusedDeleteMessage, and returns the function that removes
// it. Callers defer the removal so it runs before TearDownTest deletes the
// suite's rows.
func (s *RadioSyncSuite) refuseSyncRunDeletes(when string) func() {
	s.Require().NoError(s.db.Exec(`CREATE OR REPLACE FUNCTION test_refuse_sync_run_delete() RETURNS trigger AS $$
		BEGIN RAISE EXCEPTION '` + refusedDeleteMessage + `'; END $$ LANGUAGE plpgsql`).Error)
	s.Require().NoError(s.db.Exec(`CREATE TRIGGER test_refuse_sync_run_delete
		BEFORE DELETE ON radio_sync_runs
		FOR EACH ROW WHEN (` + when + `) EXECUTE FUNCTION test_refuse_sync_run_delete()`).Error)
	return func() {
		s.NoError(s.db.Exec(`DROP FUNCTION test_refuse_sync_run_delete() CASCADE`).Error)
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

// loggedRetention is what one janitor cycle-complete record says about the
// retention step.
type loggedRetention struct {
	Deleted int
	Stopped bool
}

// loggedRetentions returns the retention fields of every janitor
// cycle-complete record in buf.
func (s *RadioSyncSuite) loggedRetentions(buf *bytes.Buffer) []loggedRetention {
	var out []loggedRetention
	sc := bufio.NewScanner(bytes.NewReader(buf.Bytes()))
	for sc.Scan() {
		var rec struct {
			Msg     string `json:"msg"`
			Deleted *int   `json:"sync_runs_deleted"`
			Stopped *bool  `json:"sync_run_retention_stopped"`
		}
		s.Require().NoError(json.Unmarshal(sc.Bytes(), &rec))
		if rec.Msg != "radio janitor cycle complete" {
			continue
		}
		s.Require().NotNil(rec.Deleted, "the cycle-complete line carries sync_runs_deleted")
		s.Require().NotNil(rec.Stopped, "the cycle-complete line carries sync_run_retention_stopped")
		out = append(out, loggedRetention{Deleted: *rec.Deleted, Stopped: *rec.Stopped})
	}
	s.Require().NoError(sc.Err())
	return out
}

// ---- the janitor cycle ----

// Runs that started more than the retention period ago are deleted with their
// errors; runs inside it keep theirs.
func (s *RadioSyncSuite) TestJanitorCycle_DeletesRunsOlderThanRetention() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	now := time.Now().Truncate(time.Microsecond)
	old := now.Add(-radioSyncRunRetention - 24*time.Hour)
	inside := now.Add(-radioSyncRunRetention + 24*time.Hour)
	recent := now.Add(-time.Hour)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusFailed, old, 3, 2)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusSuccess, inside, 2, 1)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusPartial, recent, 1, 1)

	fs, logs := s.newJanitorService()
	out := fs.runJanitorCycle()

	s.Require().NoError(out.err)
	s.Equal(3, out.rows, "the deleted runs are the only rows the cycle changed")
	s.Equal([]loggedRetention{{Deleted: 3}}, s.loggedRetentions(logs))
	s.Zero(s.countRunsStarted(old))
	s.Zero(s.countRunErrorsStarted(old), "the old runs' errors go with them")
	s.Equal(int64(2), s.countRunsStarted(inside))
	s.Equal(int64(2), s.countRunErrorsStarted(inside))
	s.Equal(int64(1), s.countRunsStarted(recent))
	s.Equal(int64(1), s.countRunErrorsStarted(recent))
	s.Equal(int64(3), s.countAllRunErrors())
}

// Age decides, not status: an old run still marked running is deleted, and a
// new one marked running is kept.
func (s *RadioSyncSuite) TestJanitorCycle_DeletesOldRunningRun_KeepsNewRunningRun() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	now := time.Now().Truncate(time.Microsecond)
	oldRunning := now.Add(-radioSyncRunRetention - 24*time.Hour)
	newRunning := now.Add(-radioSyncRunRetention + 24*time.Hour)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusRunning, oldRunning, 1, 1)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusRunning, newRunning, 1, 1)

	fs, _ := s.newJanitorService()
	out := fs.runJanitorCycle()

	s.Require().NoError(out.err)
	s.Zero(s.countRunsStarted(oldRunning))
	s.Zero(s.countRunErrorsStarted(oldRunning))
	var kept catalogm.RadioSyncRun
	s.Require().NoError(s.db.First(&kept, "started_at = ?", newRunning).Error)
	s.Equal(catalogm.RadioSyncRunStatusRunning, kept.Status, "a new running run is left as it is")
	s.Nil(kept.FinishedAt)
	s.Equal(int64(1), s.countRunErrorsStarted(newRunning))
}

// More old runs than one batch are all deleted in one cycle, and the cycle
// returns and logs the total.
func (s *RadioSyncSuite) TestJanitorCycle_DeletesMoreThanOneBatch() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	now := time.Now().Truncate(time.Microsecond)
	older := now.Add(-radioSyncRunRetention - 48*time.Hour)
	old := now.Add(-radioSyncRunRetention - 24*time.Hour)
	recent := now.Add(-time.Hour)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusSuccess, older, radioSyncRunDeleteBatchSize, 0)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusSuccess, old, radioSyncRunDeleteBatchSize+7, 1)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusSuccess, recent, 1, 1)
	total := 2*radioSyncRunDeleteBatchSize + 7

	fs, logs := s.newJanitorService()
	deletes := s.countSyncRunDeletes(fs.radioService.db)
	out := fs.runJanitorCycle()

	s.Require().NoError(out.err)
	s.Equal(total, out.rows)
	s.Equal([]loggedRetention{{Deleted: total}}, s.loggedRetentions(logs))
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
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusSuccess, recent, 2, 1)

	fs, logs := s.newJanitorService()
	deletes := s.countSyncRunDeletes(fs.radioService.db)
	out := fs.runJanitorCycle()

	s.Require().NoError(out.err)
	s.Zero(out.rows)
	s.Equal([]loggedRetention{{Deleted: 0}}, s.loggedRetentions(logs))
	s.Equal(1, deletes(), "one statement finds nothing and ends the step")
	s.Equal(int64(2), s.countRunsStarted(recent))
}

// A delete Postgres rejects fails the cycle, named as the retention step, like
// any other janitor step. The rejected batch rolls back, so the old runs and
// their errors stay, and the later steps still run.
func (s *RadioSyncSuite) TestJanitorCycle_RetentionDeleteFails_FailsNamingTheStep() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	old := time.Now().Truncate(time.Microsecond).Add(-radioSyncRunRetention - 24*time.Hour)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusSuccess, old, 2, 1)
	defer s.refuseSyncRunDeletes("true")()

	fs, logs := s.newJanitorService()
	out := fs.runJanitorCycle()

	s.Require().Error(out.err)
	s.Contains(out.err.Error(), "sync run retention: deleting sync runs started before")
	s.Contains(out.err.Error(), refusedDeleteMessage)
	s.NotContains(out.err.Error(), "lifecycle reconcile")
	s.NotContains(out.err.Error(), "play_count reconcile")
	s.Zero(out.rows)
	s.Equal([]loggedRetention{{Deleted: 0}}, s.loggedRetentions(logs), "the later steps still run and the cycle still logs")
	s.Equal(int64(2), s.countRunsStarted(old))
	s.Equal(int64(2), s.countRunErrorsStarted(old))
}

// A rematch run left marked running is the guard that refuses a new rematch.
// Once it is older than the retention period the janitor deletes it, and a new
// rematch is allowed again.
func (s *RadioSyncSuite) TestJanitorCycle_DeletedOldRunningRematch_NoLongerBlocksARematch() {
	s.wipeRadioTables()
	startedAt := time.Now().Truncate(time.Microsecond).Add(-radioSyncRunRetention - 24*time.Hour)
	s.Require().NoError(s.db.Create(&catalogm.RadioSyncRun{
		RunType:   catalogm.RadioSyncRunTypeRematch,
		Trigger:   catalogm.RadioSyncRunTriggerManual,
		Status:    catalogm.RadioSyncRunStatusRunning,
		StartedAt: startedAt,
	}).Error)
	var blocked *apperrors.RadioError
	s.Require().ErrorAs(s.svc.assertNoRunningRematch(), &blocked)
	s.Equal(apperrors.CodeRadioRematchAlreadyRunning, blocked.Code)

	fs, _ := s.newJanitorService()
	out := fs.runJanitorCycle()

	s.Require().NoError(out.err)
	s.Zero(s.countRunsStarted(startedAt))
	s.NoError(s.svc.assertNoRunningRematch())
}

// A batch Postgres rejects after earlier batches committed ends the step with
// the error and the count of the committed batches. The committed batches stay
// deleted; the rejected one rolls back.
func (s *RadioSyncSuite) TestDeleteSyncRunsStartedBefore_FailureAfterCommittedBatch_ReportsBoth() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	now := time.Now().Truncate(time.Microsecond)
	oldest := now.Add(-radioSyncRunRetention - 48*time.Hour)
	old := now.Add(-radioSyncRunRetention - 24*time.Hour)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusSuccess, oldest, 2, 1)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusFailed, old, 2, 1)
	defer s.refuseSyncRunDeletes("OLD.status = '" + catalogm.RadioSyncRunStatusFailed + "'")()
	svc := s.newIsolatedRadioService()
	deletes := s.countSyncRunDeletes(svc.db)

	deleted, stopped, err := svc.deleteSyncRunsStartedBefore(now.Add(-radioSyncRunRetention), 2, nil)

	s.Require().Error(err)
	s.Contains(err.Error(), refusedDeleteMessage)
	s.False(stopped)
	s.Equal(2, deleted, "the batch committed before the failure is counted")
	s.Equal(2, deletes(), "the oldest batch, then the rejected one")
	s.Zero(s.countRunsStarted(oldest))
	s.Zero(s.countRunErrorsStarted(oldest))
	s.Equal(int64(2), s.countRunsStarted(old))
	s.Equal(int64(2), s.countRunErrorsStarted(old))
}

// A stop request between batches ends the step after the batch in flight. The
// batch that ran took the oldest runs, the runs not yet deleted stay for a
// later cycle, the log says the step stopped, and the stop is not a failure.
func (s *RadioSyncSuite) TestJanitorCycle_StopBetweenBatches_EndsWithoutFailure() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	now := time.Now().Truncate(time.Microsecond)
	old := now.Add(-radioSyncRunRetention - 24*time.Hour)
	oldest := now.Add(-radioSyncRunRetention - 48*time.Hour)
	// The newer old runs are seeded first, so their ids are lower: an
	// id-ordered delete would take them before the oldest.
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusSuccess, old, radioSyncRunDeleteBatchSize+7, 0)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusSuccess, oldest, radioSyncRunDeleteBatchSize, 0)

	fs, logs := s.newJanitorService()
	deletes := s.countSyncRunDeletes(fs.radioService.db)
	var once sync.Once
	s.onSyncRunDelete(fs.radioService.db, func() { once.Do(func() { close(fs.stopCh) }) })
	out := fs.runJanitorCycle()

	s.Require().NoError(out.err)
	s.Equal(radioSyncRunDeleteBatchSize, out.rows, "only the batch in flight when the stop came")
	s.Equal([]loggedRetention{{Deleted: radioSyncRunDeleteBatchSize, Stopped: true}}, s.loggedRetentions(logs))
	s.Equal(1, deletes(), "no batch starts after the stop")
	s.Zero(s.countRunsStarted(oldest), "the batch takes the oldest runs first")
	s.Equal(int64(radioSyncRunDeleteBatchSize+7), s.countRunsStarted(old))
}

// ---- deleteSyncRunsStartedBefore ----

// The cut-off is exclusive: a run that started exactly at it is kept, one a
// microsecond earlier is deleted. Every instant here is whole microseconds, as
// Postgres stores it, so the comparison is the same on every platform's clock.
func (s *RadioSyncSuite) TestDeleteSyncRunsStartedBefore_RunAtTheCutoffIsKept() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	cutoff := time.Now().Add(-radioSyncRunRetention).Truncate(time.Microsecond)
	before := cutoff.Add(-time.Microsecond)
	after := cutoff.Add(time.Microsecond)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusSuccess, before, 1, 1)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusSuccess, cutoff, 1, 1)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusSuccess, after, 1, 1)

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

// Full batches continue and a short batch ends the loop.
func (s *RadioSyncSuite) TestDeleteSyncRunsStartedBefore_ShortBatchEndsTheLoop() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	old := time.Now().Truncate(time.Microsecond).Add(-radioSyncRunRetention - 24*time.Hour)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusSuccess, old, 5, 0)
	svc := s.newIsolatedRadioService()
	deletes := s.countSyncRunDeletes(svc.db)

	deleted, stopped, err := svc.deleteSyncRunsStartedBefore(time.Now().Add(-radioSyncRunRetention), 2, nil)

	s.Require().NoError(err)
	s.False(stopped)
	s.Equal(5, deleted)
	s.Equal(3, deletes(), "batches of 2, 2 and 1")
	s.Zero(s.countRunsStarted(old))
}

// When the old runs fill whole batches exactly, one more statement finds
// nothing and ends the loop.
func (s *RadioSyncSuite) TestDeleteSyncRunsStartedBefore_ExactBatches_EndOnAnEmptyStatement() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	old := time.Now().Truncate(time.Microsecond).Add(-radioSyncRunRetention - 24*time.Hour)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusSuccess, old, 4, 0)
	svc := s.newIsolatedRadioService()
	deletes := s.countSyncRunDeletes(svc.db)

	deleted, stopped, err := svc.deleteSyncRunsStartedBefore(time.Now().Add(-radioSyncRunRetention), 2, nil)

	s.Require().NoError(err)
	s.False(stopped)
	s.Equal(4, deleted)
	s.Equal(3, deletes(), "batches of 2 and 2, then one that finds nothing")
}

// A stop requested before the step starts deletes nothing.
func (s *RadioSyncSuite) TestDeleteSyncRunsStartedBefore_StoppedBeforeStart_DeletesNothing() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	old := time.Now().Truncate(time.Microsecond).Add(-radioSyncRunRetention - 24*time.Hour)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusSuccess, old, 3, 0)
	stop := make(chan struct{})
	close(stop)

	deleted, stopped, err := s.svc.deleteSyncRunsStartedBefore(time.Now().Add(-radioSyncRunRetention), radioSyncRunDeleteBatchSize, stop)

	s.Require().NoError(err)
	s.True(stopped)
	s.Zero(deleted)
	s.Equal(int64(3), s.countRunsStarted(old))
}

// A batch size below one is refused before any statement runs.
func (s *RadioSyncSuite) TestDeleteSyncRunsStartedBefore_NonPositiveBatchSize_IsRefused() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	old := time.Now().Truncate(time.Microsecond).Add(-radioSyncRunRetention - 24*time.Hour)
	s.seedSyncRunBatch(st.ID, catalogm.RadioSyncRunStatusSuccess, old, 1, 0)
	svc := s.newIsolatedRadioService()
	deletes := s.countSyncRunDeletes(svc.db)

	deleted, _, err := svc.deleteSyncRunsStartedBefore(time.Now().Add(-radioSyncRunRetention), 0, nil)

	s.Require().Error(err)
	s.Contains(err.Error(), "batch size must be positive")
	s.Zero(deleted)
	s.Zero(deletes())
	s.Equal(int64(1), s.countRunsStarted(old))
}
