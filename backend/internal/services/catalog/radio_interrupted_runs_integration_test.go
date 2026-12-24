package catalog

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// The start-up close of interrupted radio runs, against the RadioSyncSuite
// Postgres testcontainer. No provider is called: the only station sync these
// tests run is a fetch on a kexp station with no shows.

// interruptedCategoryMigration is the migration that admits the 'interrupted'
// error category.
const interruptedCategoryMigration = "20261222023337_add_interrupted_radio_sync_run_error_category"

// seedRunAt inserts a run of runType with status that started at startedAt.
// stationID nil makes a global run (a re-match). A run at 'running' has no
// finished_at; any other status finishes a minute after it started.
func (s *RadioSyncSuite) seedRunAt(stationID *uint, runType, status string, startedAt time.Time) catalogm.RadioSyncRun {
	trigger := catalogm.RadioSyncRunTriggerScheduled
	if runType == catalogm.RadioSyncRunTypeRematch {
		trigger = catalogm.RadioSyncRunTriggerManual
	}
	run := catalogm.RadioSyncRun{
		StationID: stationID,
		RunType:   runType,
		Trigger:   trigger,
		Status:    status,
		StartedAt: startedAt,
	}
	if status != catalogm.RadioSyncRunStatusRunning {
		fin := startedAt.Add(time.Minute)
		run.FinishedAt = &fin
	}
	s.Require().NoError(s.db.Create(&run).Error)
	return run
}

func (s *RadioSyncSuite) reloadRun(id uint) catalogm.RadioSyncRun {
	var run catalogm.RadioSyncRun
	s.Require().NoError(s.db.First(&run, id).Error)
	return run
}

func (s *RadioSyncSuite) runErrorsOf(runID uint) []catalogm.RadioSyncRunError {
	var errs []catalogm.RadioSyncRunError
	s.Require().NoError(s.db.Where("sync_run_id = ?", runID).Order("id").Find(&errs).Error)
	return errs
}

// requireClosedAsInterrupted asserts run is failed, finished at now, with
// exactly one error row: the interrupted category and its detail.
func (s *RadioSyncSuite) requireClosedAsInterrupted(runID uint, now time.Time) {
	run := s.reloadRun(runID)
	s.Equal(catalogm.RadioSyncRunStatusFailed, run.Status, "run %d", runID)
	s.Require().NotNil(run.FinishedAt, "run %d", runID)
	s.True(now.Equal(*run.FinishedAt), "run %d finished_at = %s, want %s", runID, run.FinishedAt, now)

	errs := s.runErrorsOf(runID)
	s.Require().Len(errs, 1, "run %d has exactly one error row", runID)
	s.Equal(catalogm.RadioSyncRunErrorInterrupted, errs[0].Category)
	s.Require().NotNil(errs[0].Detail)
	s.Equal("the server stopped before the run finished", *errs[0].Detail)
	s.Nil(errs[0].EpisodeRef)
}

// requireStillRunning asserts run is untouched at 'running' with no error rows.
func (s *RadioSyncSuite) requireStillRunning(runID uint) {
	run := s.reloadRun(runID)
	s.Equal(catalogm.RadioSyncRunStatusRunning, run.Status, "run %d", runID)
	s.Nil(run.FinishedAt, "run %d", runID)
	s.Empty(s.runErrorsOf(runID), "run %d", runID)
}

// sweepNow is the instant a test closes interrupted runs at. It carries
// microseconds only, the precision Postgres stores, so it compares exactly
// with the finished_at it reads back.
func sweepNow() time.Time {
	return time.Now().Truncate(time.Microsecond)
}

// A fetch, discover or backfill run at 'running' that started more than an
// hour ago is closed as failed with one interrupted error row.
func (s *RadioSyncSuite) TestCloseInterruptedSyncRuns_ClosesStationRunsOlderThanAnHour() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	now := sweepNow()
	old := now.Add(-time.Hour - time.Minute)

	fetch := s.seedRunAt(&st.ID, catalogm.RadioSyncRunTypeFetch, catalogm.RadioSyncRunStatusRunning, old)
	discover := s.seedRunAt(&st.ID, catalogm.RadioSyncRunTypeDiscover, catalogm.RadioSyncRunStatusRunning, old)
	backfill := s.seedRunAt(&st.ID, catalogm.RadioSyncRunTypeBackfill, catalogm.RadioSyncRunStatusRunning, old)

	closed, err := s.svc.CloseInterruptedSyncRuns(context.Background(), now)
	s.Require().NoError(err)
	s.Equal(map[string]int{
		catalogm.RadioSyncRunTypeFetch:    1,
		catalogm.RadioSyncRunTypeDiscover: 1,
		catalogm.RadioSyncRunTypeBackfill: 1,
	}, closed)

	for _, run := range []catalogm.RadioSyncRun{fetch, discover, backfill} {
		s.requireClosedAsInterrupted(run.ID, now)
	}
}

// A run younger than its run type's age stays running: a station run under an
// hour old, a run exactly an hour old, and a re-match under 6 hours old. A
// re-match over 6 hours old is closed.
func (s *RadioSyncSuite) TestCloseInterruptedSyncRuns_LeavesRunsYoungerThanTheirAge() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	now := sweepNow()
	young := now.Add(-59 * time.Minute)

	var untouched []catalogm.RadioSyncRun
	for _, runType := range []string{
		catalogm.RadioSyncRunTypeFetch, catalogm.RadioSyncRunTypeDiscover, catalogm.RadioSyncRunTypeBackfill,
	} {
		untouched = append(untouched, s.seedRunAt(&st.ID, runType, catalogm.RadioSyncRunStatusRunning, young))
	}
	untouched = append(untouched,
		s.seedRunAt(&st.ID, catalogm.RadioSyncRunTypeFetch, catalogm.RadioSyncRunStatusRunning, now.Add(-time.Hour)),
		s.seedRunAt(nil, catalogm.RadioSyncRunTypeRematch, catalogm.RadioSyncRunStatusRunning, now.Add(-2*time.Hour)),
		s.seedRunAt(nil, catalogm.RadioSyncRunTypeRematch, catalogm.RadioSyncRunStatusRunning, now.Add(-6*time.Hour)),
	)
	oldRematch := s.seedRunAt(nil, catalogm.RadioSyncRunTypeRematch, catalogm.RadioSyncRunStatusRunning, now.Add(-7*time.Hour))

	closed, err := s.svc.CloseInterruptedSyncRuns(context.Background(), now)
	s.Require().NoError(err)
	s.Equal(map[string]int{catalogm.RadioSyncRunTypeRematch: 1}, closed)

	for _, run := range untouched {
		s.requireStillRunning(run.ID)
	}
	s.requireClosedAsInterrupted(oldRematch.ID, now)
}

// A run already in a terminal status is left exactly as it was and gains no
// error row, whatever its age.
func (s *RadioSyncSuite) TestCloseInterruptedSyncRuns_LeavesTerminalRunsAlone() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	now := sweepNow()
	old := now.Add(-48 * time.Hour)

	var terminal []catalogm.RadioSyncRun
	for _, status := range []string{
		catalogm.RadioSyncRunStatusSuccess, catalogm.RadioSyncRunStatusPartial,
		catalogm.RadioSyncRunStatusFailed, catalogm.RadioSyncRunStatusSkipped,
		catalogm.RadioSyncRunStatusCancelled,
	} {
		s.Require().True(catalogm.IsValidRadioSyncRunStatus(status))
		terminal = append(terminal,
			s.seedRunAt(&st.ID, catalogm.RadioSyncRunTypeFetch, status, old),
			s.seedRunAt(nil, catalogm.RadioSyncRunTypeRematch, status, old))
	}
	before := make(map[uint]catalogm.RadioSyncRun, len(terminal))
	for _, run := range terminal {
		before[run.ID] = s.reloadRun(run.ID)
	}

	closed, err := s.svc.CloseInterruptedSyncRuns(context.Background(), now)
	s.Require().NoError(err)
	s.Empty(closed)

	for id, want := range before {
		got := s.reloadRun(id)
		s.Equal(want.Status, got.Status, "run %d", id)
		s.True(want.FinishedAt.Equal(*got.FinishedAt), "run %d finished_at", id)
		s.True(want.UpdatedAt.Equal(got.UpdatedAt), "run %d updated_at", id)
		s.Empty(s.runErrorsOf(id), "run %d", id)
	}
}

// A re-match left at 'running' refuses every new re-match. Once the sweep has
// closed it, a new re-match is no longer refused as already running.
func (s *RadioSyncSuite) TestCloseInterruptedSyncRuns_StuckRematchNoLongerBlocksARematch() {
	s.wipeRadioTables()
	now := sweepNow()
	stuck := s.seedRunAt(nil, catalogm.RadioSyncRunTypeRematch, catalogm.RadioSyncRunStatusRunning, now.Add(-7*time.Hour))

	var blocked *apperrors.RadioError
	_, err := s.svc.startGlobalRematchJob(GlobalRematchOpts{})
	s.Require().ErrorAs(err, &blocked)
	s.Equal(apperrors.CodeRadioRematchAlreadyRunning, blocked.Code)

	_, err = s.svc.CloseInterruptedSyncRuns(context.Background(), now)
	s.Require().NoError(err)

	s.requireClosedAsInterrupted(stuck.ID, now)
	s.NoError(s.svc.assertNoRunningRematch())
}

// A second sweep after the first closes nothing and adds no error row.
func (s *RadioSyncSuite) TestCloseInterruptedSyncRuns_SecondSweepClosesNothing() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	now := sweepNow()
	runs := []catalogm.RadioSyncRun{
		s.seedRunAt(&st.ID, catalogm.RadioSyncRunTypeFetch, catalogm.RadioSyncRunStatusRunning, now.Add(-3*time.Hour)),
		s.seedRunAt(nil, catalogm.RadioSyncRunTypeRematch, catalogm.RadioSyncRunStatusRunning, now.Add(-8*time.Hour)),
	}

	first, err := s.svc.CloseInterruptedSyncRuns(context.Background(), now)
	s.Require().NoError(err)
	s.Equal(map[string]int{catalogm.RadioSyncRunTypeFetch: 1, catalogm.RadioSyncRunTypeRematch: 1}, first)

	second, err := s.svc.CloseInterruptedSyncRuns(context.Background(), now.Add(time.Minute))
	s.Require().NoError(err)
	s.Empty(second)

	for _, run := range runs {
		s.requireClosedAsInterrupted(run.ID, now)
	}
}

// A sweep that starts while another sweep's transaction holds the rows waits
// for it, then closes nothing: each run has one interrupted error row.
func (s *RadioSyncSuite) TestCloseInterruptedSyncRuns_SweepWaitingOnAnotherClosesNothing() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	now := sweepNow()
	run := s.seedRunAt(&st.ID, catalogm.RadioSyncRunTypeFetch, catalogm.RadioSyncRunStatusRunning, now.Add(-2*time.Hour))

	tx := s.db.Begin()
	s.Require().NoError(tx.Error)
	// Releases the first sweep's locks if the test stops early; a no-op after
	// the commit below.
	defer tx.Rollback()
	first, err := closeInterruptedSyncRuns(tx, now)
	s.Require().NoError(err)
	s.Equal(map[string]int{catalogm.RadioSyncRunTypeFetch: 1}, first)

	type sweepResult struct {
		closed map[string]int
		err    error
	}
	done := make(chan sweepResult, 1)
	go func() {
		closed, err := s.svc.CloseInterruptedSyncRuns(context.Background(), now)
		done <- sweepResult{closed, err}
	}()

	// The second sweep is waiting on the first one's row lock before the first
	// commits.
	s.Require().Eventually(func() bool {
		var waiting int64
		err := s.db.Raw(`
			SELECT COUNT(*) FROM pg_stat_activity
			WHERE datname = current_database()
			  AND wait_event_type = 'Lock' AND query LIKE '%UPDATE radio_sync_runs%'
		`).Scan(&waiting).Error
		return err == nil && waiting == 1
	}, 4*time.Second, 20*time.Millisecond, "the second sweep waits on the first one's row lock")
	select {
	case <-done:
		s.FailNow("the second sweep returned before the first committed")
	default:
	}

	s.Require().NoError(tx.Commit().Error)
	second := <-done
	s.Require().NoError(second.err)
	s.Empty(second.closed)

	s.requireClosedAsInterrupted(run.ID, now)
}

// Sweeps racing on separate connections close each run once between them, and
// each closed run has exactly one interrupted error row.
func (s *RadioSyncSuite) TestCloseInterruptedSyncRuns_RacingSweepsCloseEachRunOnce() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	now := sweepNow()
	var runs []catalogm.RadioSyncRun
	for i := 0; i < 50; i++ {
		runs = append(runs, s.seedRunAt(&st.ID, catalogm.RadioSyncRunTypeFetch, catalogm.RadioSyncRunStatusRunning,
			now.Add(-2*time.Hour-time.Duration(i)*time.Second)))
	}

	const sweeps = 4
	results := make([]map[string]int, sweeps)
	errs := make([]error, sweeps)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < sweeps; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], errs[i] = s.svc.CloseInterruptedSyncRuns(context.Background(), now)
		}(i)
	}
	close(start)
	wg.Wait()

	total := 0
	for i := 0; i < sweeps; i++ {
		s.Require().NoError(errs[i])
		total += results[i][catalogm.RadioSyncRunTypeFetch]
	}
	s.Equal(len(runs), total, "the sweeps close every run once between them")
	for _, run := range runs {
		s.requireClosedAsInterrupted(run.ID, now)
	}
}

// The sweep reads and writes no station health: a station's health row,
// breaker included, is identical before and after, and a station without one
// does not gain one.
func (s *RadioSyncSuite) TestCloseInterruptedSyncRuns_LeavesStationHealthAndBreakerAlone() {
	s.wipeRadioTables()
	withHealth := s.seedStation(catalogm.PlaylistSourceKEXP)
	withoutHealth := s.seedBackfillStation()
	s.seedStationHealth(withHealth.ID, 3, catalogm.RadioBreakerStateOpen, 0.75)
	now := sweepNow()
	for _, st := range []catalogm.RadioStation{withHealth, withoutHealth} {
		s.seedRunAt(&st.ID, catalogm.RadioSyncRunTypeFetch, catalogm.RadioSyncRunStatusRunning, now.Add(-2*time.Hour))
		s.seedRunAt(&st.ID, catalogm.RadioSyncRunTypeDiscover, catalogm.RadioSyncRunStatusRunning, now.Add(-2*time.Hour))
	}

	var before catalogm.RadioStationHealth
	s.Require().NoError(s.db.First(&before, "station_id = ?", withHealth.ID).Error)

	closed, err := s.svc.CloseInterruptedSyncRuns(context.Background(), now)
	s.Require().NoError(err)
	s.Equal(map[string]int{catalogm.RadioSyncRunTypeFetch: 2, catalogm.RadioSyncRunTypeDiscover: 2}, closed)

	var after catalogm.RadioStationHealth
	s.Require().NoError(s.db.First(&after, "station_id = ?", withHealth.ID).Error)
	s.Equal(before, after)
	s.Equal(catalogm.RadioBreakerStateOpen, after.BreakerState)
	s.Equal(3, after.ConsecutiveFailures)

	var healthRows int64
	s.Require().NoError(s.db.Model(&catalogm.RadioStationHealth{}).
		Where("station_id = ?", withoutHealth.ID).Count(&healthRows).Error)
	s.Zero(healthRows)
}

// A station run the sweep closed while its own server was still running it
// stays as the sweep left it when that server finishes: the late close finds
// the row no longer running, writes no counters and no station health.
func (s *RadioSyncSuite) TestCloseInterruptedSyncRuns_LateFinishOfAClosedStationRunChangesNothing() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	var sweptAt time.Time

	res, err := s.svc.RunStationSync(context.Background(), st.ID, RunStationSyncOpts{
		Mode:    catalogm.RadioSyncRunTypeFetch,
		Trigger: catalogm.RadioSyncRunTriggerScheduled,
		// The run is open and not yet executed: make it look older than the
		// station run age and sweep, as a newly started server would.
		OnRunOpened: func(runID uint) {
			s.Require().NoError(s.db.Model(&catalogm.RadioSyncRun{}).Where("id = ?", runID).
				Update("started_at", time.Now().Add(-2*time.Hour)).Error)
			sweptAt = sweepNow()
			closed, err := s.svc.CloseInterruptedSyncRuns(context.Background(), sweptAt)
			s.Require().NoError(err)
			s.Equal(map[string]int{catalogm.RadioSyncRunTypeFetch: 1}, closed)
		},
	})
	s.Require().NoError(err)
	s.Require().NotNil(res)
	// RunStationSync reports any row it finds already terminal as cancelled.
	s.Equal(catalogm.RadioSyncRunStatusCancelled, res.Status)

	s.requireClosedAsInterrupted(res.RunID, sweptAt)
	run := s.reloadRun(res.RunID)
	s.Zero(run.EpisodesImported)
	s.Zero(run.PlaysImported)

	var healthRows int64
	s.Require().NoError(s.db.Model(&catalogm.RadioStationHealth{}).
		Where("station_id = ?", st.ID).Count(&healthRows).Error)
	s.Zero(healthRows, "the late finish writes no station health")
}

// A closed station run whose own server then finishes it with errors gains
// none of them: it keeps exactly the one interrupted error row.
func (s *RadioSyncSuite) TestCloseInterruptedSyncRuns_LateFinishWithErrorsAddsNoErrorRows() {
	s.wipeRadioTables()
	// A manual-source station's fetch fails in getProvider, with an error row
	// to record and no provider request.
	st := s.seedStation(catalogm.PlaylistSourceManual)
	var sweptAt time.Time

	res, err := s.svc.RunStationSync(context.Background(), st.ID, RunStationSyncOpts{
		Mode:    catalogm.RadioSyncRunTypeFetch,
		Trigger: catalogm.RadioSyncRunTriggerScheduled,
		OnRunOpened: func(runID uint) {
			s.Require().NoError(s.db.Model(&catalogm.RadioSyncRun{}).Where("id = ?", runID).
				Update("started_at", time.Now().Add(-2*time.Hour)).Error)
			sweptAt = sweepNow()
			_, err := s.svc.CloseInterruptedSyncRuns(context.Background(), sweptAt)
			s.Require().NoError(err)
		},
	})
	s.Require().Error(err, "the fetch itself failed")
	s.Require().NotNil(res)

	s.requireClosedAsInterrupted(res.RunID, sweptAt)
	var healthRows int64
	s.Require().NoError(s.db.Model(&catalogm.RadioStationHealth{}).
		Where("station_id = ?", st.ID).Count(&healthRows).Error)
	s.Zero(healthRows, "the late failure writes no station health")
}

// The same failing fetch, not closed by a sweep, records its error row: the
// late-finish test above is not passing for want of an error to record.
func (s *RadioSyncSuite) TestCloseInterruptedSyncRuns_UnsweptFailingFetchRecordsItsError() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceManual)

	res, err := s.svc.RunStationSync(context.Background(), st.ID, RunStationSyncOpts{
		Mode: catalogm.RadioSyncRunTypeFetch, Trigger: catalogm.RadioSyncRunTriggerScheduled,
	})
	s.Require().Error(err)
	s.Require().NotNil(res)
	s.NotEmpty(s.runErrorsOf(res.RunID))
	for _, e := range s.runErrorsOf(res.RunID) {
		s.NotEqual(catalogm.RadioSyncRunErrorInterrupted, e.Category)
	}
}

// A cancelled run still records the errors it returns after the cancel.
func (s *RadioSyncSuite) TestRecordRunErrors_CancelledRunStillRecordsErrors() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceManual)

	res, err := s.svc.RunStationSync(context.Background(), st.ID, RunStationSyncOpts{
		Mode:    catalogm.RadioSyncRunTypeFetch,
		Trigger: catalogm.RadioSyncRunTriggerScheduled,
		OnRunOpened: func(runID uint) {
			s.Require().NoError(s.svc.CancelSyncRun(runID))
		},
	})
	s.Require().Error(err)
	s.Require().NotNil(res)
	s.Equal(catalogm.RadioSyncRunStatusCancelled, s.reloadRun(res.RunID).Status)
	s.NotEmpty(s.runErrorsOf(res.RunID))
}

// A sweep that cannot take a run's row lock within the lock timeout fails and
// closes nothing, so a lock another process holds cannot hold up the server's
// start for longer. A later sweep closes the run.
func (s *RadioSyncSuite) TestCloseInterruptedSyncRuns_HeldRowLockFailsTheSweepAfterTheTimeout() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	now := sweepNow()
	locked := s.seedRunAt(&st.ID, catalogm.RadioSyncRunTypeFetch, catalogm.RadioSyncRunStatusRunning, now.Add(-2*time.Hour))
	other := s.seedRunAt(&st.ID, catalogm.RadioSyncRunTypeDiscover, catalogm.RadioSyncRunStatusRunning, now.Add(-2*time.Hour))

	holder := s.db.Begin()
	s.Require().NoError(holder.Error)
	s.Require().NoError(holder.Exec("SELECT id FROM radio_sync_runs WHERE id = ? FOR UPDATE", locked.ID).Error)

	started := time.Now()
	closed, err := s.svc.CloseInterruptedSyncRuns(context.Background(), now)
	waited := time.Since(started)
	s.Require().NoError(holder.Rollback().Error)

	s.Require().Error(err)
	s.Contains(err.Error(), "lock timeout")
	s.Nil(closed)
	s.Less(waited, 15*time.Second)
	s.requireStillRunning(locked.ID)
	s.requireStillRunning(other.ID)

	later := sweepNow()
	closed, err = s.svc.CloseInterruptedSyncRuns(context.Background(), later)
	s.Require().NoError(err)
	s.Equal(map[string]int{catalogm.RadioSyncRunTypeFetch: 1, catalogm.RadioSyncRunTypeDiscover: 1}, closed)
	s.requireClosedAsInterrupted(locked.ID, later)
	s.requireClosedAsInterrupted(other.ID, later)
}

// A re-match the sweep closed stays as the sweep left it when its own server
// finishes it, and the other close paths leave it alone too.
func (s *RadioSyncSuite) TestCloseInterruptedSyncRuns_LateCloseOfAClosedRematchChangesNothing() {
	s.wipeRadioTables()
	now := sweepNow()
	run := s.seedRunAt(nil, catalogm.RadioSyncRunTypeRematch, catalogm.RadioSyncRunStatusRunning, now.Add(-7*time.Hour))

	_, err := s.svc.CloseInterruptedSyncRuns(context.Background(), now)
	s.Require().NoError(err)

	s.svc.writeRematchRunProgress(run.ID, &ReMatchChunkedResult{MatchResult: contracts.MatchResult{Matched: 4, Unmatched: 2}})
	s.svc.finishRematchRun(run.ID, &ReMatchChunkedResult{MatchResult: contracts.MatchResult{Matched: 5, Unmatched: 3}}, nil)
	s.svc.failRun(run.ID)
	var notCancellable *apperrors.RadioError
	s.Require().ErrorAs(s.svc.CancelSyncRun(run.ID), &notCancellable)
	s.Equal(apperrors.CodeRadioSyncNotCancellable, notCancellable.Code)

	s.requireClosedAsInterrupted(run.ID, now)
	got := s.reloadRun(run.ID)
	s.Zero(got.PlaysMatched)
	s.Zero(got.PlaysUnmatched)
}

func interruptedCategoryMigrationSQL(suffix string) (string, error) {
	_, filename, _, _ := runtime.Caller(0)
	path := filepath.Join(filepath.Dir(filename), "..", "..", "..", "db", "migrations", interruptedCategoryMigration+suffix)
	content, err := os.ReadFile(path)
	return string(content), err
}

// insertRunError inserts an error row of category against runID and reports
// the insert's error.
func (s *RadioSyncSuite) insertRunError(runID uint, category string) error {
	return s.db.Exec(`INSERT INTO radio_sync_run_errors (sync_run_id, category, detail, created_at)
		VALUES (?, ?, 'migration test', NOW())`, runID, category).Error
}

// The category migration goes down on a database holding an interrupted error
// row and leaves the original eight categories enforced, then goes up again
// and admits interrupted.
func (s *RadioSyncSuite) TestInterruptedCategoryMigration_DownAndUpWithAnInterruptedRow() {
	s.wipeRadioTables()
	upSQL, err := interruptedCategoryMigrationSQL(".up.sql")
	s.Require().NoError(err)
	downSQL, err := interruptedCategoryMigrationSQL(".down.sql")
	s.Require().NoError(err)

	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	now := sweepNow()
	run := s.seedRunAt(&st.ID, catalogm.RadioSyncRunTypeFetch, catalogm.RadioSyncRunStatusRunning, now.Add(-2*time.Hour))
	_, err = s.svc.CloseInterruptedSyncRuns(context.Background(), now)
	s.Require().NoError(err)
	s.Require().NoError(s.insertRunError(run.ID, catalogm.RadioSyncRunErrorTimeout))

	// Whatever the assertions below do, the suite's database ends with the
	// migration applied.
	migratedDown := false
	defer func() {
		if migratedDown {
			s.Require().NoError(s.db.Transaction(func(tx *gorm.DB) error { return tx.Exec(upSQL).Error }))
		}
	}()

	s.Require().NoError(s.db.Transaction(func(tx *gorm.DB) error { return tx.Exec(downSQL).Error }))
	migratedDown = true

	errs := s.runErrorsOf(run.ID)
	s.Require().Len(errs, 1, "the down migration deletes the interrupted row and keeps the others")
	s.Equal(catalogm.RadioSyncRunErrorTimeout, errs[0].Category)
	s.Equal(catalogm.RadioSyncRunStatusFailed, s.reloadRun(run.ID).Status, "the run stays failed")

	s.Error(s.insertRunError(run.ID, catalogm.RadioSyncRunErrorInterrupted), "down: interrupted is refused")
	s.Error(s.insertRunError(run.ID, "not_a_category"), "down: an unknown category is refused")
	for _, category := range []string{
		catalogm.RadioSyncRunErrorProviderUnreachable, catalogm.RadioSyncRunErrorRateLimited,
		catalogm.RadioSyncRunErrorParseError, catalogm.RadioSyncRunErrorEmptyUnexpected,
		catalogm.RadioSyncRunErrorValidationDrop, catalogm.RadioSyncRunErrorTruncation,
		catalogm.RadioSyncRunErrorMatchPersistError, catalogm.RadioSyncRunErrorTimeout,
	} {
		s.NoError(s.insertRunError(run.ID, category), "down: %s is admitted", category)
	}

	s.Require().NoError(s.db.Transaction(func(tx *gorm.DB) error { return tx.Exec(upSQL).Error }))
	migratedDown = false

	s.NoError(s.insertRunError(run.ID, catalogm.RadioSyncRunErrorInterrupted), "up: interrupted is admitted")
	s.Error(s.insertRunError(run.ID, "not_a_category"), "up: an unknown category is refused")
}

// seedVolumeHistoryEndingIn seeds a station's normal fetch volume, then four
// low sweeps, then one more 0-play fetch sweep with status failed, and returns
// that last run. A streak needs five low prior sweeps, so whether the station
// is flagged turns on whether the last run counts as one.
func (s *RadioSyncSuite) seedVolumeHistoryEndingIn(stationID uint) catalogm.RadioSyncRun {
	s.seedFetchRuns(stationID, []int{48, 50, 52, 45, 51, 49})
	lows := make([]int, volumeAnomalyStreakRuns-2)
	s.seedFetchRunsAt(stationID, lows, catalogm.RadioSyncRunStatusPartial, time.Now().Add(-2*time.Hour))
	return s.seedRunAt(&stationID, catalogm.RadioSyncRunTypeFetch, catalogm.RadioSyncRunStatusFailed, time.Now().Add(-time.Hour))
}

// A fetch sweep closed as interrupted is not a low-volume observation in the
// volume-anomaly streak, the same as a cancelled sweep.
func (s *RadioSyncSuite) TestDetectVolumeAnomaly_InterruptedSweepIsNotAStreakObservation() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	last := s.seedVolumeHistoryEndingIn(st.ID)
	s.Require().NoError(s.insertRunError(last.ID, catalogm.RadioSyncRunErrorInterrupted))

	anomaly, _ := s.svc.detectVolumeAnomaly(st.ID, 0, 0)
	s.False(anomaly, "four low sweeps and an interrupted one are not a streak of five")
}

// The control: the same history whose last sweep failed for another reason is
// a streak, so the test above turns on the interrupted error alone.
func (s *RadioSyncSuite) TestDetectVolumeAnomaly_OrdinaryFailedSweepIsAStreakObservation() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	last := s.seedVolumeHistoryEndingIn(st.ID)
	s.Require().NoError(s.insertRunError(last.ID, catalogm.RadioSyncRunErrorProviderUnreachable))

	anomaly, _ := s.svc.detectVolumeAnomaly(st.ID, 0, 0)
	s.True(anomaly, "four low sweeps and a failed 0-play sweep are a streak of five")
}
