package catalog

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/shared"
)

// What each radio cycle reports to background_service_runs, against the
// RadioSyncSuite Postgres testcontainer. Every provider here is a fake.

var errProviderBroken = errors.New("provider setup broken")

// failingProviderFactory fails every provider setup with a permanent error.
// Production providers are built without I/O and cannot fail this way; it
// stands in for a run that returns an error.
func failingProviderFactory(string) (RadioPlaylistProvider, error) {
	return nil, errProviderBroken
}

// outageError is a provider status error with a response body, as an outage
// returns it.
func outageError() error {
	return &RadioHTTPError{Provider: "Fake API", StatusCode: 503, Body: "<html>outage page</html>"}
}

// outageProvider builds fine and fails every request, as a provider in an
// outage does.
func outageProvider() *mockPlaylistProvider {
	return &mockPlaylistProvider{
		discoverShowsFn: func() ([]RadioShowImport, error) { return nil, outageError() },
		fetchNewEpisodesFn: func(string, time.Time, time.Time) ([]RadioEpisodeImport, error) {
			return nil, outageError()
		},
	}
}

// outageFactory serves outageProvider for the sources listed and a healthy
// provider, from healthy, for every other source.
func outageFactory(healthy func(string) (RadioPlaylistProvider, error), down ...string) func(string) (RadioPlaylistProvider, error) {
	return func(source string) (RadioPlaylistProvider, error) {
		if len(down) == 0 || slices.Contains(down, source) {
			return outageProvider(), nil
		}
		return healthy(source)
	}
}

// scheduleFakeProvider is a fake WFMU provider for the schedule scrapes.
type scheduleFakeProvider struct {
	mockPlaylistProvider
	discoverSchedule  func() ([]WFMUScheduleEntry, int, error)
	discoverSubstream func(pagePath string) ([]WFMUScheduleEntry, map[int]bool, int, error)
}

func (p *scheduleFakeProvider) DiscoverSchedule() ([]WFMUScheduleEntry, int, error) {
	return p.discoverSchedule()
}

func (p *scheduleFakeProvider) DiscoverSubstreamSchedule(pagePath string) ([]WFMUScheduleEntry, map[int]bool, int, error) {
	return p.discoverSubstream(pagePath)
}

// onMessageHandler runs fn once, before the first record whose message is msg
// is handled.
type onMessageHandler struct {
	slog.Handler
	msg  string
	fn   func()
	once sync.Once
}

func (h *onMessageHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == h.msg {
		h.once.Do(h.fn)
	}
	return h.Handler.Handle(ctx, r)
}

// newReportingFetchService returns a fetch service over the suite's radio
// service with every interval at its default, so each loop persists run state.
func (s *RadioSyncSuite) newReportingFetchService() *RadioFetchService {
	return &RadioFetchService{
		radioService:     s.svc,
		logger:           testLogger(),
		stopCh:           make(chan struct{}),
		fetchInterval:    DefaultRadioFetchInterval,
		discoverInterval: DefaultDiscoverInterval,
		scheduleInterval: DefaultScheduleInterval,
		retryBackoffFn:   func(int) time.Duration { return 0 },
	}
}

// useRunStore installs a run store on the suite database for job and removes
// the job's row before and after the test.
func (s *RadioSyncSuite) useRunStore(job string) {
	shared.SetDefaultRunStore(shared.NewGormRunStore(s.db))
	s.Require().NoError(s.db.Where("name = ?", job).Delete(&shared.BackgroundServiceRun{}).Error)
	s.T().Cleanup(func() {
		shared.SetDefaultRunStore(nil)
		s.Require().NoError(s.db.Where("name = ?", job).Delete(&shared.BackgroundServiceRun{}).Error)
	})
}

// jobRow reads the job's background_service_runs row.
func (s *RadioSyncSuite) jobRow(job string) shared.BackgroundServiceRun {
	var row shared.BackgroundServiceRun
	s.Require().NoError(s.db.First(&row, "name = ?", job).Error)
	return row
}

// runBootCycle starts loop, a RunAtBoot loop of fs, with run state on the
// suite database, waits for its boot cycle to complete, stops it in the
// server's order (context first, then stopCh), and returns the job's row.
func (s *RadioSyncSuite) runBootCycle(fs *RadioFetchService, job string, loop func(context.Context)) shared.BackgroundServiceRun {
	s.useRunStore(job)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fs.wg.Add(1)
	go loop(ctx)
	s.Require().Eventually(func() bool {
		var row shared.BackgroundServiceRun
		return s.db.First(&row, "name = ?", job).Error == nil && row.RunCount >= 1
	}, 10*time.Second, 10*time.Millisecond, "the boot cycle completes")
	cancel()
	close(fs.stopCh)
	fs.wg.Wait()
	return s.jobRow(job)
}

// assertFailure checks the row records one failed cycle whose error contains want.
func (s *RadioSyncSuite) assertFailure(row shared.BackgroundServiceRun, want string) {
	s.Require().NotNil(row.LastOutcome)
	s.Equal(shared.RunOutcomeError, *row.LastOutcome)
	s.Equal(1, row.ConsecutiveFailures)
	s.NotNil(row.LastCompletedAt, "a failed cycle still completes")
	s.Nil(row.LastSuccessAt)
	s.Require().NotNil(row.LastError)
	s.Contains(*row.LastError, want)
}

// assertSuccess checks the row records one successful cycle with rows.
func (s *RadioSyncSuite) assertSuccess(row shared.BackgroundServiceRun, rows int64) {
	s.Require().NotNil(row.LastOutcome)
	s.Equal(shared.RunOutcomeSuccess, *row.LastOutcome)
	s.Equal(0, row.ConsecutiveFailures)
	s.Nil(row.LastError)
	s.NotNil(row.LastSuccessAt)
	s.Require().NotNil(row.LastRowsProcessed)
	s.Equal(rows, *row.LastRowsProcessed)
}

// ---- station sweeps: fetch ----

func (s *RadioSyncSuite) TestFetchLoop_StationListFails_RecordsFailure() {
	fs := s.newReportingFetchService()
	fs.radioService = &RadioService{db: nil}
	row := s.runBootCycle(fs, "radio_fetch", fs.runFetchLoop)
	s.assertFailure(row, "list active stations")
}

func (s *RadioSyncSuite) TestFetchLoop_EveryStationFails_RecordsFailure() {
	s.wipeRadioTables()
	for _, src := range []string{catalogm.PlaylistSourceNTS, catalogm.PlaylistSourceKEXP} {
		st := s.seedStation(src)
		s.seedActiveShow(st.ID, st.Slug+"-show", nil)
	}
	s.svc.playlistProviderFactory = failingProviderFactory
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := s.newReportingFetchService()
	row := s.runBootCycle(fs, "radio_fetch", fs.runFetchLoop)
	s.assertFailure(row, "every attempted station fetch failed (2 of 2)")
	s.Contains(*row.LastError, errProviderBroken.Error())
}

// One failing station of two is that station's failure, recorded on its run
// row; the cycle succeeds with the healthy station's episode count.
func (s *RadioSyncSuite) TestFetchLoop_OneStationOfTwoFails_RecordsSuccessWithEpisodes() {
	s.wipeRadioTables()
	nts := s.seedStation(catalogm.PlaylistSourceNTS)
	s.seedActiveShow(nts.ID, nts.Slug+"-show", nil)
	kexp := s.seedStation(catalogm.PlaylistSourceKEXP)
	s.seedActiveShow(kexp.ID, kexp.Slug+"-show-1", nil)
	s.seedActiveShow(kexp.ID, kexp.Slug+"-show-2", nil)

	healthy := newBlockingFetchProvider(2)
	close(healthy.release)
	s.svc.playlistProviderFactory = func(source string) (RadioPlaylistProvider, error) {
		if source == catalogm.PlaylistSourceNTS {
			return nil, errProviderBroken
		}
		return healthy.factory(source)
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := s.newReportingFetchService()
	row := s.runBootCycle(fs, "radio_fetch", fs.runFetchLoop)
	s.assertSuccess(row, 4)

	var failedRuns int64
	s.Require().NoError(s.db.Model(&catalogm.RadioSyncRun{}).
		Where("station_id = ? AND status = ?", nts.ID, catalogm.RadioSyncRunStatusFailed).
		Count(&failedRuns).Error)
	s.Equal(int64(1), failedRuns, "the failing station's failure stays on its run row")
}

// A shutdown that lands after the only attempted station failed, and before
// the next station opens a run, ends the sweep part way with every attempted
// station failed. The cycle is interrupted, not failed: the claim is released,
// no completion is stamped, no failure is counted, and the row keeps the
// scheduler's interrupted text.
func (s *RadioSyncSuite) TestFetchLoop_ShutdownAfterFailedStation_RecordsNoFailure() {
	s.wipeRadioTables()
	for _, src := range []string{catalogm.PlaylistSourceNTS, catalogm.PlaylistSourceKEXP} {
		st := s.seedStation(src)
		s.seedActiveShow(st.ID, st.Slug+"-show", nil)
	}
	var factoryCalls int
	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		factoryCalls++
		return nil, errProviderBroken
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	const job = "radio_fetch"
	s.useRunStore(job)
	fs := s.newReportingFetchService()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The stop lands when the sweep logs the failed station, so the sweep sees
	// it at the top of its next station.
	fs.logger = slog.New(&onMessageHandler{
		Handler: testLogger().Handler(),
		msg:     "station fetch failed",
		fn: func() {
			cancel()
			close(fs.stopCh)
		},
	})
	fs.wg.Add(1)
	go fs.runFetchLoop(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		fs.wg.Wait()
	}()
	s.awaitReturn(done, time.Now(), "runFetchLoop")

	s.Equal(1, factoryCalls, "the sweep opens no run for the next station")
	row := s.jobRow(job)
	s.Nil(row.LastStartedAt, "an interrupted cycle releases its claim")
	s.Nil(row.LastCompletedAt, "an interrupted cycle stamps no completion")
	s.Equal(0, row.ConsecutiveFailures, "an interrupted cycle is not a failure")
	s.Require().NotNil(row.LastError)
	s.Equal("cycle interrupted by shutdown", *row.LastError)
}

// A total provider outage fails every show fetch while each station run
// still lands 'partial' with no error. The cycle fails with the counts and no
// response body, and the run rows keep their status. A station with no show to
// fetch is not attempted, so it does not mask the outage.
func (s *RadioSyncSuite) TestFetchLoop_ProviderOutageAtEveryStation_RecordsFailure() {
	s.wipeRadioTables()
	for _, src := range []string{catalogm.PlaylistSourceNTS, catalogm.PlaylistSourceKEXP} {
		st := s.seedStation(src)
		s.seedActiveShow(st.ID, st.Slug+"-show", nil)
	}
	s.seedStation(catalogm.PlaylistSourceWFMU)
	s.svc.playlistProviderFactory = outageFactory(nil)
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := s.newReportingFetchService()
	row := s.runBootCycle(fs, "radio_fetch", fs.runFetchLoop)
	s.assertFailure(row, "every attempted station fetch failed (2 of 2): "+
		"2 with no successful show fetch; show fetches 0 of 2 succeeded")
	s.NotContains(*row.LastError, "outage page", "no provider response body is persisted")

	var partialRuns int64
	s.Require().NoError(s.db.Model(&catalogm.RadioSyncRun{}).
		Where("status = ?", catalogm.RadioSyncRunStatusPartial).Count(&partialRuns).Error)
	s.Equal(int64(2), partialRuns, "each station run still lands partial")
}

// One station in outage while another fetches fine is a successful cycle.
func (s *RadioSyncSuite) TestFetchLoop_ProviderOutageAtOneStation_RecordsSuccessWithEpisodes() {
	s.wipeRadioTables()
	nts := s.seedStation(catalogm.PlaylistSourceNTS)
	s.seedActiveShow(nts.ID, nts.Slug+"-show", nil)
	kexp := s.seedStation(catalogm.PlaylistSourceKEXP)
	s.seedActiveShow(kexp.ID, kexp.Slug+"-show-1", nil)
	s.seedActiveShow(kexp.ID, kexp.Slug+"-show-2", nil)

	healthy := newBlockingFetchProvider(2)
	close(healthy.release)
	s.svc.playlistProviderFactory = outageFactory(healthy.factory, catalogm.PlaylistSourceNTS)
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := s.newReportingFetchService()
	row := s.runBootCycle(fs, "radio_fetch", fs.runFetchLoop)
	s.assertSuccess(row, 4)
}

// A station with no show to fetch asked the provider nothing, so it does not
// fail even when the provider is down.
func (s *RadioSyncSuite) TestFetchLoop_StationsWithNoShows_RecordSuccess() {
	s.wipeRadioTables()
	s.seedStation(catalogm.PlaylistSourceNTS)
	s.seedStation(catalogm.PlaylistSourceKEXP)
	s.svc.playlistProviderFactory = outageFactory(nil)
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := s.newReportingFetchService()
	row := s.runBootCycle(fs, "radio_fetch", fs.runFetchLoop)
	s.assertSuccess(row, 0)
}

// A run cancelled part way, after its only attempted show fetch failed, is
// attempted and not failed, so the sweep records success.
func (s *RadioSyncSuite) TestFetchLoop_CancelledRunWithNoSuccessfulFetch_RecordsSuccess() {
	s.wipeRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceNTS)
	s.seedActiveShow(st.ID, st.Slug+"-show-1", nil)
	s.seedActiveShow(st.ID, st.Slug+"-show-2", nil)
	var once sync.Once
	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		return &mockPlaylistProvider{
			fetchNewEpisodesFn: func(string, time.Time, time.Time) ([]RadioEpisodeImport, error) {
				once.Do(func() {
					var run catalogm.RadioSyncRun
					s.Require().NoError(s.db.Where("station_id = ? AND status = ?",
						st.ID, catalogm.RadioSyncRunStatusRunning).First(&run).Error)
					s.Require().NoError(s.svc.CancelSyncRun(run.ID))
				})
				return nil, outageError()
			},
		}, nil
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := s.newReportingFetchService()
	row := s.runBootCycle(fs, "radio_fetch", fs.runFetchLoop)
	s.assertSuccess(row, 0)

	var cancelledRuns int64
	s.Require().NoError(s.db.Model(&catalogm.RadioSyncRun{}).
		Where("station_id = ? AND status = ?", st.ID, catalogm.RadioSyncRunStatusCancelled).
		Count(&cancelledRuns).Error)
	s.Equal(int64(1), cancelledRuns, "the run was cancelled part way")
}

// ---- station sweeps: discover ----

// A total roster outage lands each discover run 'partial' with no error; the
// cycle fails naming the failed roster requests.
func (s *RadioSyncSuite) TestDiscoverLoop_RosterOutageAtEveryStation_RecordsFailure() {
	s.wipeRadioTables()
	s.seedStation(catalogm.PlaylistSourceNTS)
	s.seedStation(catalogm.PlaylistSourceKEXP)
	s.svc.playlistProviderFactory = outageFactory(nil)
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := s.newReportingFetchService()
	row := s.runBootCycle(fs, "radio_discover", fs.runDiscoverLoop)
	s.assertFailure(row, "every attempted station discover failed (2 of 2): 2 with a failed roster request")
	s.NotContains(*row.LastError, "outage page")
}

func (s *RadioSyncSuite) TestDiscoverLoop_RosterOutageAtOneStation_RecordsSuccessWithShowsDiscovered() {
	s.wipeRadioTables()
	s.seedStation(catalogm.PlaylistSourceNTS)
	s.seedStation(catalogm.PlaylistSourceKEXP)
	s.svc.playlistProviderFactory = outageFactory(func(string) (RadioPlaylistProvider, error) {
		return &mockPlaylistProvider{
			discoverShowsFn: func() ([]RadioShowImport, error) {
				return []RadioShowImport{{ExternalID: "roster-a", Name: "Roster A"}, {ExternalID: "roster-b", Name: "Roster B"}}, nil
			},
		}, nil
	}, catalogm.PlaylistSourceNTS)
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := s.newReportingFetchService()
	row := s.runBootCycle(fs, "radio_discover", fs.runDiscoverLoop)
	s.assertSuccess(row, 2)
}

func (s *RadioSyncSuite) TestDiscoverLoop_EveryStationFails_RecordsFailure() {
	s.wipeRadioTables()
	s.seedStation(catalogm.PlaylistSourceNTS)
	s.seedStation(catalogm.PlaylistSourceKEXP)
	s.svc.playlistProviderFactory = failingProviderFactory
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := s.newReportingFetchService()
	row := s.runBootCycle(fs, "radio_discover", fs.runDiscoverLoop)
	s.assertFailure(row, "every attempted station discover failed (2 of 2)")
}

func (s *RadioSyncSuite) TestDiscoverLoop_OneStationOfTwoFails_RecordsSuccessWithShowsDiscovered() {
	s.wipeRadioTables()
	s.seedStation(catalogm.PlaylistSourceNTS)
	s.seedStation(catalogm.PlaylistSourceKEXP)
	s.svc.playlistProviderFactory = func(source string) (RadioPlaylistProvider, error) {
		if source == catalogm.PlaylistSourceNTS {
			return nil, errProviderBroken
		}
		return &mockPlaylistProvider{
			discoverShowsFn: func() ([]RadioShowImport, error) {
				return []RadioShowImport{
					{ExternalID: "roster-a", Name: "Roster A"},
					{ExternalID: "roster-b", Name: "Roster B"},
					{ExternalID: "roster-c", Name: "Roster C"},
				}, nil
			},
		}, nil
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := s.newReportingFetchService()
	row := s.runBootCycle(fs, "radio_discover", fs.runDiscoverLoop)
	s.assertSuccess(row, 3)
}

// ---- schedule scrapes ----

func (s *RadioSyncSuite) TestScheduleLoop_ScrapeFails_RecordsFailure() {
	s.wipeRadioTables()
	s.seedWFMUStation(wfmuFlagshipStationSlug)
	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		return &scheduleFakeProvider{discoverSchedule: func() ([]WFMUScheduleEntry, int, error) {
			return nil, 0, errors.New("table layout changed")
		}}, nil
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := s.newReportingFetchService()
	row := s.runBootCycle(fs, "radio_schedule", fs.runScheduleLoop)
	s.assertFailure(row, "scrape: table layout changed")
}

func (s *RadioSyncSuite) TestScheduleLoop_Success_RecordsSchedulesWritten() {
	s.wipeRadioTables()
	flagship := s.seedWFMUStation(wfmuFlagshipStationSlug)
	s.seedShowWithExternalID(flagship.ID, "Wake", "wfmu-wake", "WA")
	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		return &scheduleFakeProvider{discoverSchedule: func() ([]WFMUScheduleEntry, int, error) {
			return []WFMUScheduleEntry{
				{Code: "WA", Name: "Wake", Slots: []catalogm.RadioScheduleSlot{{DayOfWeek: 1, Start: "06:00", End: "09:00"}}},
				{Code: "ZZ", Name: "Ghost Show", Slots: []catalogm.RadioScheduleSlot{{DayOfWeek: 2, Start: "09:00", End: "12:00"}}},
			}, 0, nil
		}}, nil
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := s.newReportingFetchService()
	row := s.runBootCycle(fs, "radio_schedule", fs.runScheduleLoop)
	s.assertSuccess(row, 1)
}

// substreamFake returns a factory whose sub-stream pages listed in failing
// fail, while every other page lists one show, "SC", on tomorrow's weekday.
func substreamFake(failing ...string) func(string) (RadioPlaylistProvider, error) {
	return func(string) (RadioPlaylistProvider, error) {
		return &scheduleFakeProvider{discoverSubstream: func(pagePath string) ([]WFMUScheduleEntry, map[int]bool, int, error) {
			for _, f := range failing {
				if pagePath == f {
					return nil, nil, 0, errors.New("page layout changed")
				}
			}
			day := (wfmuLocalWeekday(time.Now()) + 1) % 7
			return []WFMUScheduleEntry{
				{Code: "SC", Name: "Show SC", Slots: []catalogm.RadioScheduleSlot{{DayOfWeek: day, Start: "10:00", End: "12:00"}}},
			}, map[int]bool{day: true}, 0, nil
		}}, nil
	}
}

func (s *RadioSyncSuite) seedSubstreamStationsWithShow() {
	for slug := range wfmuSubstreamSchedulePages {
		st := s.seedSubstreamStation(slug)
		s.seedSubstreamShow(st.ID, "SC", nil, false)
	}
}

func (s *RadioSyncSuite) TestSubstreamScheduleCycle_EveryPageFails_Fails() {
	s.wipeRadioTables()
	s.seedSubstreamStationsWithShow()
	var pages []string
	for _, p := range wfmuSubstreamSchedulePages {
		pages = append(pages, p)
	}
	s.svc.playlistProviderFactory = substreamFake(pages...)
	defer func() { s.svc.playlistProviderFactory = nil }()

	out := s.newReportingFetchService().runSubstreamScheduleCycle()
	s.Require().Error(out.err)
	s.Contains(out.err.Error(), "every attempted sub-stream schedule scrape failed (3 of 3)")
	s.Equal(0, out.rows)
}

func (s *RadioSyncSuite) TestSubstreamScheduleCycle_OnePageFails_SucceedsWithSchedulesWritten() {
	s.wipeRadioTables()
	s.seedSubstreamStationsWithShow()
	s.svc.playlistProviderFactory = substreamFake(wfmuSubstreamSchedulePages["wfmu-drummer"])
	defer func() { s.svc.playlistProviderFactory = nil }()

	out := s.newReportingFetchService().runSubstreamScheduleCycle()
	s.NoError(out.err)
	s.Equal(2, out.rows, "the two healthy sub-streams each write one schedule")
}

// Sub-streams with no seeded station write nothing and do not fail the cycle.
func (s *RadioSyncSuite) TestSubstreamScheduleCycle_UnseededStations_DoNotFail() {
	s.wipeRadioTables()
	s.svc.playlistProviderFactory = substreamFake()
	defer func() { s.svc.playlistProviderFactory = nil }()

	out := s.newReportingFetchService().runSubstreamScheduleCycle()
	s.NoError(out.err)
	s.Equal(0, out.rows)
}

// ---- per-show sweeps: backfill and the janitor's straggler sweep ----

// seedBackfillShows seeds n shows on one station, each with one aired
// incomplete episode inside the backfill lookback.
func (s *RadioSyncSuite) seedBackfillShows(n int) catalogm.RadioStation {
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	airDate, episodeNow, _ := recentAiredBackfillFixture(time.Now())
	for i := range n {
		ext := st.Slug + "-bf-" + string(rune('a'+i))
		show := s.seedActiveShow(st.ID, ext, nil)
		s.seedEpisodeFor(show.ID, ext+"-ep", airDate, catalogm.RadioPlaylistStatePending, 0, nil, nil, episodeNow)
	}
	return st
}

func (s *RadioSyncSuite) TestBackfillCycle_EveryShowFails_Fails() {
	s.wipeRadioTables()
	s.seedBackfillShows(2)
	s.svc.playlistProviderFactory = failingProviderFactory
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := s.newReportingFetchService()
	fs.backfillLookbackDays = DefaultBackfillLookbackDays
	out := fs.runBackfillCycle()
	s.Require().Error(out.err)
	s.Contains(out.err.Error(), "every attempted show backfill failed (2 of 2)")
}

func (s *RadioSyncSuite) TestBackfillCycle_OneShowOfTwoFails_SucceedsWithEpisodes() {
	s.wipeRadioTables()
	s.seedBackfillShows(2)
	var mu sync.Mutex
	var calls int
	track := "Track"
	airDate, _, _ := recentAiredBackfillFixture(time.Now())
	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		mu.Lock()
		calls++
		first := calls == 1
		mu.Unlock()
		if first {
			return nil, errProviderBroken
		}
		return &mockPlaylistProvider{
			fetchNewEpisodesFn: func(ext string, _, _ time.Time) ([]RadioEpisodeImport, error) {
				return []RadioEpisodeImport{{ExternalID: ext + "-ep", ShowExternalID: ext, AirDate: airDate}}, nil
			},
			fetchPlaylistFn: func(string) ([]RadioPlayImport, error) {
				return []RadioPlayImport{{Position: 1, ArtistName: "Artist", TrackTitle: &track}}, nil
			},
		}, nil
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := s.newReportingFetchService()
	fs.backfillLookbackDays = DefaultBackfillLookbackDays
	out := fs.runBackfillCycle()
	s.NoError(out.err)
	s.Equal(1, out.rows, "the healthy show's episode is imported")
}

// A healthy janitor with one failing straggler show of two reports no error.
func (s *RadioSyncSuite) TestJanitorCycle_OneStragglerShowOfTwoFails_Succeeds() {
	s.wipeRadioTables()
	s.seedBackfillShows(2)
	var mu sync.Mutex
	var calls int
	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		mu.Lock()
		calls++
		first := calls == 1
		mu.Unlock()
		if first {
			return nil, errProviderBroken
		}
		return &mockPlaylistProvider{}, nil
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := s.newReportingFetchService()
	fs.janitorDormantDays = DefaultJanitorDormantDays
	fs.janitorBackfillLookbackDays = DefaultJanitorBackfillLookbackDays
	out := fs.runJanitorCycle()
	s.NoError(out.err)
}

// The janitor names the straggler sweep when every attempted straggler show
// failed, and the other steps still run.
func (s *RadioSyncSuite) TestJanitorCycle_EveryStragglerShowFails_FailsNamingTheSweep() {
	s.wipeRadioTables()
	s.seedBackfillShows(2)
	s.svc.playlistProviderFactory = failingProviderFactory
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := s.newReportingFetchService()
	fs.janitorDormantDays = DefaultJanitorDormantDays
	fs.janitorBackfillLookbackDays = DefaultJanitorBackfillLookbackDays
	out := fs.runJanitorCycle()
	s.Require().Error(out.err)
	s.Contains(out.err.Error(), "backfill straggler sweep: every attempted show backfill failed (2 of 2)")
	s.NotContains(out.err.Error(), "lifecycle reconcile")
	s.NotContains(out.err.Error(), "play_count reconcile")
}

// ---- slot fetch ----

// seedLiveSlotShows seeds n shows on one WFMU station that are airing now with
// a pending episode, so the slot fetch's live work list holds all of them.
func (s *RadioSyncSuite) seedLiveSlotShows(n int) {
	now := time.Now()
	start, end := now.Add(-1*time.Hour), now.Add(1*time.Hour)
	airDate := now.Format("2006-01-02")
	st := s.seedStation(catalogm.PlaylistSourceWFMU)
	for i := range n {
		ext := "slot-report-" + string(rune('a'+i))
		show := s.seedActiveShow(st.ID, ext, nil)
		s.setShowSchedule(show.ID, int(now.Weekday()), "00:00", "00:01")
		s.seedEpisodeFor(show.ID, ext+"-ep", airDate, catalogm.RadioPlaylistStatePending, 0, &start, &end, now)
	}
}

func (s *RadioSyncSuite) newSlotFetchService() *RadioFetchService {
	fs := s.newReportingFetchService()
	fs.slotFetchInterval = 10 * time.Minute
	fs.lastSlotFetchAt = time.Now() // an empty boundary window: only the live refresh drives
	return fs
}

func (s *RadioSyncSuite) TestSlotFetchCycle_EveryScopedFetchFails_Fails() {
	s.wipeRadioTables()
	s.seedLiveSlotShows(2)
	s.svc.playlistProviderFactory = failingProviderFactory
	defer func() { s.svc.playlistProviderFactory = nil }()

	out := s.newSlotFetchService().runSlotFetchCycle()
	s.Require().Error(out.err)
	s.Contains(out.err.Error(), "every attempted scoped show fetch failed (2 of 2)")
}

// A scoped run whose one show fetch failed lands 'partial' with no error and
// counts as failed.
func (s *RadioSyncSuite) TestSlotFetchCycle_ProviderOutage_Fails() {
	s.wipeRadioTables()
	s.seedLiveSlotShows(2)
	s.svc.playlistProviderFactory = outageFactory(nil)
	defer func() { s.svc.playlistProviderFactory = nil }()

	out := s.newSlotFetchService().runSlotFetchCycle()
	s.Require().Error(out.err)
	s.Contains(out.err.Error(), "every attempted scoped show fetch failed (2 of 2): "+
		"2 with no successful show fetch; show fetches 0 of 2 succeeded")
	s.Equal(0, out.rows)
}

func (s *RadioSyncSuite) TestSlotFetchCycle_ProviderOutageForOneShowOfTwo_SucceedsWithShowsFetched() {
	s.wipeRadioTables()
	s.seedLiveSlotShows(2)
	var mu sync.Mutex
	var calls int
	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		mu.Lock()
		calls++
		first := calls == 1
		mu.Unlock()
		if first {
			return outageProvider(), nil
		}
		return &mockPlaylistProvider{}, nil
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	out := s.newSlotFetchService().runSlotFetchCycle()
	s.NoError(out.err)
	s.Equal(1, out.rows)
}

func (s *RadioSyncSuite) TestSlotFetchCycle_OneScopedFetchOfTwoFails_SucceedsWithShowsFetched() {
	s.wipeRadioTables()
	s.seedLiveSlotShows(2)
	var mu sync.Mutex
	var calls int
	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		mu.Lock()
		calls++
		first := calls == 1
		mu.Unlock()
		if first {
			return nil, errProviderBroken
		}
		return &mockPlaylistProvider{}, nil
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	out := s.newSlotFetchService().runSlotFetchCycle()
	s.NoError(out.err)
	s.Equal(1, out.rows)
}

// ---- re-match ----

// A re-match whose context ends is abandoned, not failed.
func (s *RadioSyncSuite) TestReMatchCycle_CancelledContext_ReportsNoError() {
	fs := s.newReportingFetchService()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out := fs.runReMatchCycle(ctx)
	s.NoError(out.err)
}
