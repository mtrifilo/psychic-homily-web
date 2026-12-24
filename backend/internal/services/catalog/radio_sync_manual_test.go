package catalog

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/testutil"
)

// =============================================================================
// UNIT TESTS (No Database Required)
// =============================================================================

// TestParseImportDate locks in the PSY-927 premise: backfill window bounds must
// parse whether they arrive date-only (the API form) or as a Postgres DATE-column
// round-trip ("...T00:00:00Z"). Preserved from the retired import-job suite — the
// helper (parseImportDate + normalizeDateString) outlived the import jobs.
func TestParseImportDate(t *testing.T) {
	// Date-only (the API request form).
	if d, err := parseImportDate("2026-03-02"); err != nil {
		t.Fatalf("date-only should parse, got %v", err)
	} else if got := d.Format("2006-01-02"); got != "2026-03-02" {
		t.Fatalf("expected 2026-03-02, got %s", got)
	}

	// The DATE-column round-trip form, as a defensive caller might still pass.
	if d, err := parseImportDate("2026-03-02T00:00:00Z"); err != nil {
		t.Fatalf("DATE round-trip form should parse, got %v", err)
	} else if got := d.Format("2006-01-02"); got != "2026-03-02" {
		t.Fatalf("expected 2026-03-02, got %s", got)
	}

	// Genuinely malformed input still errors.
	if _, err := parseImportDate("not-a-date"); err == nil {
		t.Fatal("expected error for invalid date, got nil")
	}
}

// TestSyncRunToResponse covers the radio_sync_runs → DTO mapping: backfill window
// timestamps render YYYY-MM-DD, the show fields populate only for show-scoped
// runs, and the categorized errors carry over.
func TestSyncRunToResponse(t *testing.T) {
	t.Run("station-scoped run omits show + window", func(t *testing.T) {
		run := &catalogm.RadioSyncRun{
			ID:        7,
			StationID: radioSyncStationID(3),
			Station:   catalogm.RadioStation{Name: "KEXP"},
			RunType:   catalogm.RadioSyncRunTypeFetch,
			Trigger:   catalogm.RadioSyncRunTriggerManual,
			Status:    catalogm.RadioSyncRunStatusRunning,
		}
		resp := syncRunToResponse(run)
		if resp.ID != 7 || resp.StationName != "KEXP" {
			t.Fatalf("unexpected base mapping: %+v", resp)
		}
		if resp.ShowID != nil || resp.ShowName != nil {
			t.Fatalf("station-scoped run should have nil show fields, got %+v", resp)
		}
		if resp.WindowStart != nil || resp.WindowEnd != nil {
			t.Fatalf("station-scoped run should have nil window, got %+v", resp)
		}
	})

	t.Run("backfill run maps show, window dates, errors", func(t *testing.T) {
		showID := uint(5)
		ws := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
		we := time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC)
		detail := "boom"
		run := &catalogm.RadioSyncRun{
			ID:               9,
			StationID:        radioSyncStationID(3),
			Station:          catalogm.RadioStation{Name: "WFMU"},
			ShowID:           &showID,
			Show:             &catalogm.RadioShow{Name: "Sample Show"},
			RunType:          catalogm.RadioSyncRunTypeBackfill,
			Trigger:          catalogm.RadioSyncRunTriggerManual,
			Status:           catalogm.RadioSyncRunStatusPartial,
			WindowStart:      &ws,
			WindowEnd:        &we,
			EpisodesImported: 4,
			EpisodesCreated:  2,
			PlaysImported:    40,
			PlaysCreated:     25,
			PlaysMatched:     30,
			PlaysUnmatched:   10,
			Errors: []catalogm.RadioSyncRunError{
				{Category: catalogm.RadioSyncRunErrorParseError, Detail: &detail},
			},
		}
		resp := syncRunToResponse(run)
		if resp.EpisodesImported != 4 || resp.EpisodesCreated != 2 || resp.PlaysImported != 40 || resp.PlaysCreated != 25 {
			t.Fatalf("expected imported/created 4/2 episodes and 40/25 plays, got %+v", resp)
		}
		if resp.ShowID == nil || *resp.ShowID != 5 {
			t.Fatalf("expected show id 5, got %+v", resp.ShowID)
		}
		if resp.ShowName == nil || *resp.ShowName != "Sample Show" {
			t.Fatalf("expected show name, got %+v", resp.ShowName)
		}
		if resp.WindowStart == nil || *resp.WindowStart != "2025-01-01" {
			t.Fatalf("expected window_start 2025-01-01, got %+v", resp.WindowStart)
		}
		if resp.WindowEnd == nil || *resp.WindowEnd != "2025-12-31" {
			t.Fatalf("expected window_end 2025-12-31, got %+v", resp.WindowEnd)
		}
		if resp.PlaysUnmatched != 10 {
			t.Fatalf("expected plays_unmatched 10, got %d", resp.PlaysUnmatched)
		}
		if len(resp.Errors) != 1 || resp.Errors[0].Category != catalogm.RadioSyncRunErrorParseError {
			t.Fatalf("unexpected errors mapping: %+v", resp.Errors)
		}
	})
}

// =============================================================================
// INTEGRATION TESTS (With Real Database)
// =============================================================================

type RadioSyncManualIntegrationTestSuite struct {
	suite.Suite
	testDB       *testutil.TestDatabase
	db           *gorm.DB
	radioService *RadioService
	// releaseRematchHold ends the current test's holdRematchWork lock, or is nil.
	releaseRematchHold func()
}

func (suite *RadioSyncManualIntegrationTestSuite) SetupSuite() {
	suite.testDB = testutil.SetupTestPostgres(suite.T())
	suite.db = suite.testDB.DB
	suite.radioService = NewRadioService(suite.db)
}

func (suite *RadioSyncManualIntegrationTestSuite) TearDownSuite() {
	suite.testDB.Cleanup()
}

func (suite *RadioSyncManualIntegrationTestSuite) TearDownTest() {
	// The lock goes first: the deletes below can cascade into radio_plays.
	if suite.releaseRematchHold != nil {
		suite.releaseRematchHold()
		suite.releaseRematchHold = nil
	}
	// Reverse dependency order.
	suite.db.Exec("DELETE FROM radio_sync_run_errors")
	suite.db.Exec("DELETE FROM radio_sync_runs")
	suite.db.Exec("DELETE FROM radio_station_health")
	suite.db.Exec("DELETE FROM radio_shows")
	suite.db.Exec("DELETE FROM radio_stations")
}

func TestRadioSyncManualIntegrationTestSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration tests in short mode")
	}
	suite.Run(t, new(RadioSyncManualIntegrationTestSuite))
}

// seedStation creates a minimal station row directly (no provider config — these
// tests exercise the sync-run lifecycle, not provider ingestion).
func (suite *RadioSyncManualIntegrationTestSuite) seedStation() *catalogm.RadioStation {
	station := &catalogm.RadioStation{Name: "Test Station", BroadcastType: "both"}
	suite.Require().NoError(suite.db.Create(station).Error)
	return station
}

// seedRunningRun opens a radio_sync_runs row in the 'running' state for a station.
func (suite *RadioSyncManualIntegrationTestSuite) seedRunningRun(stationID uint) *catalogm.RadioSyncRun {
	run := &catalogm.RadioSyncRun{
		StationID: radioSyncStationID(stationID),
		RunType:   catalogm.RadioSyncRunTypeFetch,
		Trigger:   catalogm.RadioSyncRunTriggerManual,
		Status:    catalogm.RadioSyncRunStatusRunning,
		StartedAt: time.Now(),
	}
	suite.Require().NoError(suite.db.Create(run).Error)
	return run
}

func (suite *RadioSyncManualIntegrationTestSuite) TestGetSyncRun_Success() {
	station := suite.seedStation()
	run := suite.seedRunningRun(station.ID)

	resp, err := suite.radioService.GetSyncRun(run.ID)
	suite.Require().NoError(err)
	suite.Equal(run.ID, resp.ID)
	suite.Equal("Test Station", resp.StationName)
	suite.Equal(catalogm.RadioSyncRunStatusRunning, resp.Status)
}

func (suite *RadioSyncManualIntegrationTestSuite) TestGetSyncRun_NotFound() {
	_, err := suite.radioService.GetSyncRun(999999)
	var radioErr *apperrors.RadioError
	suite.Require().ErrorAs(err, &radioErr)
	suite.Equal(apperrors.CodeRadioSyncRunNotFound, radioErr.Code)
}

func (suite *RadioSyncManualIntegrationTestSuite) TestCancelSyncRun_RunningTransitionsToCancelled() {
	station := suite.seedStation()
	run := suite.seedRunningRun(station.ID)

	suite.Require().NoError(suite.radioService.CancelSyncRun(run.ID))

	var reloaded catalogm.RadioSyncRun
	suite.Require().NoError(suite.db.First(&reloaded, run.ID).Error)
	suite.Equal(catalogm.RadioSyncRunStatusCancelled, reloaded.Status)
	suite.Require().NotNil(reloaded.FinishedAt, "cancel must set finished_at (lifecycle CHECK)")
}

func (suite *RadioSyncManualIntegrationTestSuite) TestCancelSyncRun_NotFound() {
	err := suite.radioService.CancelSyncRun(999999)
	var radioErr *apperrors.RadioError
	suite.Require().ErrorAs(err, &radioErr)
	suite.Equal(apperrors.CodeRadioSyncRunNotFound, radioErr.Code)
}

func (suite *RadioSyncManualIntegrationTestSuite) TestCancelSyncRun_AlreadyTerminalNotCancellable() {
	station := suite.seedStation()
	run := suite.seedRunningRun(station.ID)
	// Drive it to a terminal status out of band.
	now := time.Now()
	suite.Require().NoError(suite.db.Model(&catalogm.RadioSyncRun{}).Where("id = ?", run.ID).
		Updates(map[string]any{"status": catalogm.RadioSyncRunStatusSuccess, "finished_at": now}).Error)

	err := suite.radioService.CancelSyncRun(run.ID)
	var radioErr *apperrors.RadioError
	suite.Require().ErrorAs(err, &radioErr)
	suite.Equal(apperrors.CodeRadioSyncNotCancellable, radioErr.Code)
}

func (suite *RadioSyncManualIntegrationTestSuite) TestTriggerShowBackfill_ShowNotFound() {
	_, err := suite.radioService.TriggerShowBackfill(999999, "2025-01-01", "2025-12-31")
	var radioErr *apperrors.RadioError
	suite.Require().ErrorAs(err, &radioErr)
	suite.Equal(apperrors.CodeRadioShowNotFound, radioErr.Code)
}

func (suite *RadioSyncManualIntegrationTestSuite) TestTriggerStationSync_StationNotFound() {
	_, err := suite.radioService.TriggerStationSync(999999, catalogm.RadioSyncRunTypeFetch)
	var radioErr *apperrors.RadioError
	suite.Require().ErrorAs(err, &radioErr)
	suite.Equal(apperrors.CodeRadioStationNotFound, radioErr.Code)
}

func (suite *RadioSyncManualIntegrationTestSuite) TestTriggerStationSync_InvalidMode() {
	station := suite.seedStation()
	_, err := suite.radioService.TriggerStationSync(station.ID, "backfill")
	suite.Require().Error(err)
	suite.Contains(err.Error(), "invalid station sync mode")
}

// TestTriggerShowBackfill_OpensRunAndCompletes exercises the async path end-to-end:
// the trigger returns a pollable handle the instant the run row
// opens (startAsyncSync's OnRunOpened/select), then the run executes in the
// background goroutine and GetSyncRun observes it reach a terminal status with the
// imported counts. (PSY-1135, adversarial-review — startAsyncSync was untested.)
func (suite *RadioSyncManualIntegrationTestSuite) TestTriggerShowBackfill_OpensRunAndCompletes() {
	src := catalogm.PlaylistSourceKEXP
	station := &catalogm.RadioStation{Name: "Trigger Station", BroadcastType: "both", PlaylistSource: &src}
	suite.Require().NoError(suite.db.Create(station).Error)
	showExt := "trigger-show-ext"
	show := &catalogm.RadioShow{StationID: station.ID, Name: "Trigger Show", ExternalID: &showExt}
	suite.Require().NoError(suite.db.Create(show).Error)

	track := "T"
	suite.radioService.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		return &mockPlaylistProvider{
			fetchNewEpisodesFn: func(string, time.Time, time.Time) ([]RadioEpisodeImport, error) {
				return []RadioEpisodeImport{{ExternalID: "ep-1", ShowExternalID: showExt, AirDate: "2026-06-15"}}, nil
			},
			fetchPlaylistFn: func(string) ([]RadioPlayImport, error) {
				return []RadioPlayImport{{Position: 1, ArtistName: "A", TrackTitle: &track}}, nil
			},
		}, nil
	}
	defer func() { suite.radioService.playlistProviderFactory = nil }()

	resp, err := suite.radioService.TriggerShowBackfill(show.ID, "2026-06-01", "2026-06-30")
	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.NotZero(resp.ID, "trigger must return a pollable run handle")
	suite.Equal(catalogm.RadioSyncRunTypeBackfill, resp.RunType)
	suite.Equal(catalogm.RadioSyncRunTriggerManual, resp.Trigger)
	suite.Require().NotNil(resp.ShowID)
	suite.Equal(show.ID, *resp.ShowID)

	// The run executes in a background goroutine; poll until terminal.
	var final *contracts.RadioSyncRunResponse
	suite.Require().Eventually(func() bool {
		r, e := suite.radioService.GetSyncRun(resp.ID)
		if e != nil {
			return false
		}
		final = r
		return r.Status == catalogm.RadioSyncRunStatusSuccess || r.Status == catalogm.RadioSyncRunStatusPartial
	}, 5*time.Second, 20*time.Millisecond, "the backfill run should complete in the background")
	suite.Equal(1, final.EpisodesImported)
	suite.Equal(1, final.PlaysImported)
}

// The admin show backfill runs the shared backfill path, so a one-day window [D, D]
// imports the NTS episode broadcast at 20:00 UTC on D and nothing NTS dates the day
// after.
func (suite *RadioSyncManualIntegrationTestSuite) TestTriggerShowBackfill_OneDayWindowListsTheWholeDay() {
	src := catalogm.PlaylistSourceNTS
	station := &catalogm.RadioStation{Name: "Admin Window Station", BroadcastType: "both", PlaylistSource: &src}
	suite.Require().NoError(suite.db.Create(station).Error)
	showExt := "admin-window"
	show := &catalogm.RadioShow{StationID: station.ID, Name: "Admin Window Show", ExternalID: &showExt}
	suite.Require().NoError(suite.db.Create(show).Error)

	server, tracklists := newFakeNTSServer(showExt, []fakeNTSEpisode{
		{alias: "next-day", broadcast: "2026-06-16T10:00:00+00:00"},
		{alias: "evening", broadcast: "2026-06-15T20:00:00+00:00"},
	})
	defer server.Close()
	suite.radioService.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		return NewNTSProviderWithClient(server.Client(), server.URL), nil
	}
	defer func() { suite.radioService.playlistProviderFactory = nil }()

	resp, err := suite.radioService.TriggerShowBackfill(show.ID, "2026-06-15", "2026-06-15")
	suite.Require().NoError(err)

	final := suite.awaitFinishedRun(resp.ID)
	suite.Equal(catalogm.RadioSyncRunStatusSuccess, final.Status)
	suite.Equal(1, final.EpisodesImported)
	suite.Equal(1, final.PlaysImported)
	suite.Equal([]string{"evening"}, tracklists.sorted())

	var externalIDs []string
	suite.Require().NoError(suite.db.Model(&catalogm.RadioEpisode{}).
		Where("show_id = ?", show.ID).Order("external_id").Pluck("external_id", &externalIDs).Error)
	suite.Equal([]string{"admin-window/evening"}, externalIDs)
}

// The admin show backfill shares the cooldown stamp: a recent candidate in its
// window that the provider does not list gets playlist_backfill_attempted_at, with
// its attempt count and playlist state unchanged.
func (suite *RadioSyncManualIntegrationTestSuite) TestTriggerShowBackfill_StampsCooldownOnUnlistedCandidate() {
	src := catalogm.PlaylistSourceNTS
	station := &catalogm.RadioStation{Name: "Admin Stamp Station", BroadcastType: "both", PlaylistSource: &src}
	suite.Require().NoError(suite.db.Create(station).Error)
	showExt := "admin-stamp"
	show := &catalogm.RadioShow{StationID: station.ID, Name: "Admin Stamp Show", ExternalID: &showExt}
	suite.Require().NoError(suite.db.Create(show).Error)

	now := time.Now()
	day := backfillTestDay(now)
	dayStr := day.Format("2006-01-02")
	start := day.Add(20 * time.Hour)
	epExt := "admin-stamp/missing"
	ep := catalogm.RadioEpisode{
		ShowID: show.ID, ExternalID: &epExt, AirDate: dayStr, StartsAt: &start,
		PlaylistState: catalogm.RadioPlaylistStatePending, PlaylistFetchAttempts: 1,
		Status: catalogm.ComputeEpisodeStatus(&start, nil, catalogm.RadioPlaylistStatePending, now),
	}
	suite.Require().NoError(suite.db.Create(&ep).Error)

	server, tracklists := newFakeNTSServer(showExt, nil)
	defer server.Close()
	suite.radioService.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		return NewNTSProviderWithClient(server.Client(), server.URL), nil
	}
	defer func() { suite.radioService.playlistProviderFactory = nil }()

	resp, err := suite.radioService.TriggerShowBackfill(show.ID, dayStr, dayStr)
	suite.Require().NoError(err)
	final := suite.awaitFinishedRun(resp.ID)
	suite.Equal(catalogm.RadioSyncRunStatusSuccess, final.Status)
	suite.Empty(tracklists.sorted())

	var got catalogm.RadioEpisode
	suite.Require().NoError(suite.db.First(&got, ep.ID).Error)
	suite.Require().NotNil(got.PlaylistBackfillAttemptedAt, "the unlisted candidate gets the cooldown memo")
	suite.WithinDuration(time.Now(), *got.PlaylistBackfillAttemptedAt, time.Minute)
	suite.Equal(1, got.PlaylistFetchAttempts)
	suite.Equal(catalogm.RadioPlaylistStatePending, got.PlaylistState)
}

// rematchTriggerCeiling bounds how long a trigger may take to return while the
// rematch work is held back. The trigger's own path is a few queries, none of
// them on radio_plays, so a passing run returns in milliseconds; only a trigger
// that waits for the work itself reaches the ceiling.
const rematchTriggerCeiling = 10 * time.Second

// holdRematchWork holds a SHARE lock on radio_plays until the returned release
// runs or TearDownTest starts, so no statement that writes radio_plays can
// proceed. The background run's first statement is the UPDATE of radio_plays in
// BulkLinkUnmatchedArtistPlays (called first by ReMatchUnmatchedChunked), and the
// trigger's own path (the running-run check, the run INSERT and the read back)
// never touches that table. While the lock is held, a triggered run therefore
// stays running; requireRematchWorkWaiting checks that this still holds.
func (suite *RadioSyncManualIntegrationTestSuite) holdRematchWork() (release func()) {
	tx := suite.db.Begin()
	suite.Require().NoError(tx.Error)
	var once sync.Once
	release = func() { once.Do(func() { tx.Rollback() }) }
	suite.releaseRematchHold = release
	suite.Require().NoError(tx.Exec("LOCK TABLE radio_plays IN SHARE MODE").Error)
	return release
}

// requireRematchWorkWaiting fails the test unless some session is waiting for a
// lock on radio_plays, which is the background run blocked by holdRematchWork.
// If the rematch stops writing radio_plays before anything else, this is the
// assertion that fails, rather than the status checks turning intermittent.
func (suite *RadioSyncManualIntegrationTestSuite) requireRematchWorkWaiting() {
	suite.Require().Eventually(func() bool {
		var waiting int64
		err := suite.db.Raw(`SELECT count(*) FROM pg_locks l JOIN pg_class c ON c.oid = l.relation
			WHERE c.relname = 'radio_plays' AND NOT l.granted
			  AND l.database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&waiting).Error
		return err == nil && waiting > 0
	}, 5*time.Second, 10*time.Millisecond,
		"the background rematch never waited on radio_plays; holdRematchWork no longer holds the run back")
}

// triggerGlobalRematch calls TriggerGlobalRematch and fails the test if the call
// has not returned within rematchTriggerCeiling.
func (suite *RadioSyncManualIntegrationTestSuite) triggerGlobalRematch() (*contracts.RadioSyncRunResponse, error) {
	type result struct {
		resp *contracts.RadioSyncRunResponse
		err  error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := suite.radioService.TriggerGlobalRematch(contracts.GlobalRematchRequest{})
		done <- result{resp, err}
	}()
	select {
	case r := <-done:
		return r.resp, r.err
	case <-time.After(rematchTriggerCeiling):
		suite.FailNow("TriggerGlobalRematch did not return while the rematch work was held back; it must return before the work runs")
		return nil, nil
	}
}

// awaitFinishedRun polls a run until it leaves running and returns it.
func (suite *RadioSyncManualIntegrationTestSuite) awaitFinishedRun(runID uint) *contracts.RadioSyncRunResponse {
	var final *contracts.RadioSyncRunResponse
	suite.Require().Eventually(func() bool {
		r, e := suite.radioService.GetSyncRun(runID)
		if e != nil {
			return false
		}
		final = r
		return r.Status != catalogm.RadioSyncRunStatusRunning
	}, 5*time.Second, 20*time.Millisecond, "run %d should leave running once its work can proceed", runID)
	return final
}

// TestTriggerGlobalRematch_OpensRunAndCompletes checks that the trigger opens a
// rematch run and returns its handle while the run is still running, and that the
// run then reaches success in the background. The rematch work is held back
// across the trigger call, so the run cannot finish before the trigger reads it.
func (suite *RadioSyncManualIntegrationTestSuite) TestTriggerGlobalRematch_OpensRunAndCompletes() {
	release := suite.holdRematchWork()
	resp, err := suite.triggerGlobalRematch()
	suite.Require().NoError(err)
	suite.Require().NotZero(resp.ID, "trigger must return a pollable run handle")
	suite.requireRematchWorkWaiting()
	suite.Equal(catalogm.RadioSyncRunTypeRematch, resp.RunType)
	suite.Equal(catalogm.RadioSyncRunTriggerManual, resp.Trigger)
	suite.Equal(catalogm.RadioSyncRunStatusRunning, resp.Status)
	suite.Nil(resp.StationID)

	release()
	final := suite.awaitFinishedRun(resp.ID)
	suite.Equal(catalogm.RadioSyncRunStatusSuccess, final.Status)
	suite.Equal(catalogm.RadioSyncRunTypeRematch, final.RunType)
	suite.Nil(final.StationID)
	suite.NotNil(final.FinishedAt, "a finished run must carry finished_at")
}

// TestTriggerGlobalRematch_RejectsConcurrentRun checks that a second trigger is
// refused while the first run is in flight. The first run's work is held back,
// so it is still running when the second trigger checks.
func (suite *RadioSyncManualIntegrationTestSuite) TestTriggerGlobalRematch_RejectsConcurrentRun() {
	release := suite.holdRematchWork()
	first, err := suite.triggerGlobalRematch()
	suite.Require().NoError(err)
	suite.Require().NotZero(first.ID)
	suite.requireRematchWorkWaiting()

	_, err = suite.triggerGlobalRematch()
	suite.Require().Error(err)
	var radioErr *apperrors.RadioError
	suite.Require().ErrorAs(err, &radioErr)
	suite.Equal(apperrors.CodeRadioRematchAlreadyRunning, radioErr.Code)

	release()
	suite.awaitFinishedRun(first.ID)
}
