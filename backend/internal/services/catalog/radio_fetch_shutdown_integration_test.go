package catalog

import (
	"context"
	"fmt"
	"sync"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/shared"
)

// Shutdown behaviour of the fetch sweep and the slot fetch, against the
// RadioSyncSuite Postgres testcontainer. Every provider here is a fake.

// serverStopBudget mirrors backgroundStopTimeout in cmd/server, the deadline the
// server's shutdown gives each background service's Stop. The shutdown tests
// release their blocked provider call as soon as the cancel is visible, so what
// they bound is the time from the in-flight call returning to the cycle ending;
// a provider call that itself outlasts the budget is outside what they prove.
const serverStopBudget = 3 * time.Second

// blockingFetchProvider is a fake provider whose first playlist fetch blocks
// until release is closed, so a test can hold a run open mid-episode. Every
// listing returns episodesPerShow aired episodes for the show. Its counters are
// read only after the code under test has returned.
type blockingFetchProvider struct {
	episodesPerShow int
	airDate         string
	// episodes, when set, replaces the generated listing for a show.
	episodes func(showExt string) []RadioEpisodeImport

	blocked chan struct{} // closed when the first playlist fetch starts
	release chan struct{} // closed by the test to let it finish
	once    sync.Once

	mu             sync.Mutex
	listedShows    []string
	fetchedEpisode []string
}

func newBlockingFetchProvider(episodesPerShow int) *blockingFetchProvider {
	return &blockingFetchProvider{
		episodesPerShow: episodesPerShow,
		airDate:         time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02"),
		blocked:         make(chan struct{}),
		release:         make(chan struct{}),
	}
}

func (p *blockingFetchProvider) factory(string) (RadioPlaylistProvider, error) {
	track := "Track"
	return &mockPlaylistProvider{
		fetchNewEpisodesFn: func(ext string, _, _ time.Time) ([]RadioEpisodeImport, error) {
			p.mu.Lock()
			p.listedShows = append(p.listedShows, ext)
			p.mu.Unlock()
			if p.episodes != nil {
				return p.episodes(ext), nil
			}
			eps := make([]RadioEpisodeImport, p.episodesPerShow)
			for i := range eps {
				eps[i] = RadioEpisodeImport{
					ExternalID:     ext + "-ep-" + string(rune('a'+i)),
					ShowExternalID: ext,
					AirDate:        p.airDate,
				}
			}
			return eps, nil
		},
		fetchPlaylistFn: func(epExt string) ([]RadioPlayImport, error) {
			p.mu.Lock()
			p.fetchedEpisode = append(p.fetchedEpisode, epExt)
			p.mu.Unlock()
			p.once.Do(func() {
				close(p.blocked)
				<-p.release
			})
			return []RadioPlayImport{{Position: 1, ArtistName: "Artist", TrackTitle: &track}}, nil
		},
	}, nil
}

// clearRadioTables empties the radio tables, including the stations the
// migrations seed, so a test that sweeps every station sees only its own even
// when it is the first test to run against a fresh database.
func (s *RadioSyncSuite) clearRadioTables() { s.TearDownTest() }

// allRuns returns every radio_sync_runs row, oldest first.
func (s *RadioSyncSuite) allRuns() []catalogm.RadioSyncRun {
	var runs []catalogm.RadioSyncRun
	s.Require().NoError(s.db.Order("id").Find(&runs).Error)
	return runs
}

// awaitRunCancelled waits until the newest run row reads 'cancelled'.
func (s *RadioSyncSuite) awaitRunCancelled() {
	s.Require().Eventually(func() bool {
		var run catalogm.RadioSyncRun
		if err := s.db.Order("id DESC").First(&run).Error; err != nil {
			return false
		}
		return run.Status == catalogm.RadioSyncRunStatusCancelled
	}, serverStopBudget, 5*time.Millisecond, "the watcher must cancel the in-flight run on stopCh")
}

// awaitReturn waits for done and returns how long after `since` it closed.
func (s *RadioSyncSuite) awaitReturn(done <-chan struct{}, since time.Time, what string) time.Duration {
	select {
	case <-done:
		return time.Since(since)
	case <-time.After(2 * serverStopBudget):
		s.Require().FailNow(what + " did not return after shutdown")
		return 0
	}
}

// A stop signal while the sweep is inside a station's first episode ends the sweep
// once that in-flight provider call returns: that station's run ends cancelled
// with finished_at set as soon as the stop lands, its other episodes and its other
// show are never fetched, and the next station never opens a run. No watermark
// moves for the interrupted station.
func (s *RadioSyncSuite) TestFetchCycle_ShutdownMidStation_StopsBeforeNextStation() {
	s.clearRadioTables()
	stA := s.seedStation(catalogm.PlaylistSourceNTS)
	stB := s.seedStation(catalogm.PlaylistSourceKEXP)
	for _, st := range []catalogm.RadioStation{stA, stB} {
		s.seedActiveShow(st.ID, st.Slug+"-show-1", nil)
		s.seedActiveShow(st.ID, st.Slug+"-show-2", nil)
	}

	prov := newBlockingFetchProvider(3)
	s.svc.playlistProviderFactory = prov.factory
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := &RadioFetchService{radioService: s.svc, logger: testLogger(), stopCh: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fs.runFetchCycle()
	}()

	<-prov.blocked
	stopAt := time.Now()
	close(fs.stopCh)
	s.awaitRunCancelled()
	close(prov.release)
	elapsed := s.awaitReturn(done, stopAt, "runFetchCycle")
	s.Less(elapsed, serverStopBudget, "the sweep must return inside the server's stop budget")

	s.Len(prov.listedShows, 1, "the interrupted station's second show is never listed, and no other station is")
	s.Len(prov.fetchedEpisode, 1, "the episodes after the interrupted one are never fetched")

	runs := s.allRuns()
	s.Require().Len(runs, 1, "the sweep opens no run for the next station")
	s.Equal(catalogm.RadioSyncRunStatusCancelled, runs[0].Status)
	s.Require().NotNil(runs[0].FinishedAt, "a cancelled run has finished_at set")
	s.Equal(1, runs[0].EpisodesImported, "the cancelled row records the one episode imported before the stop")

	var stations []catalogm.RadioStation
	s.Require().NoError(s.db.Find(&stations).Error)
	for _, st := range stations {
		s.Nil(st.LastPlaylistFetchAt, "an interrupted sweep advances no station watermark (station %d)", st.ID)
	}
	var shows []catalogm.RadioShow
	s.Require().NoError(s.db.Find(&shows).Error)
	for _, sh := range shows {
		s.Nil(sh.LastPlaylistFetchAt, "no show finished, so no show watermark moves (show %s)", sh.Name)
	}
}

// The same for the slot fetch: a stop while one live show's scoped fetch is
// mid-episode ends the cycle once that in-flight call returns, that run ends
// cancelled with finished_at set, and the other live show never gets a run.
func (s *RadioSyncSuite) TestSlotFetchCycle_ShutdownMidShow_StopsBeforeNextShow() {
	s.clearRadioTables()
	now := time.Now()
	start, end := now.Add(-1*time.Hour), now.Add(1*time.Hour)
	airDate := now.Format("2006-01-02")

	st := s.seedStation(catalogm.PlaylistSourceWFMU)
	for _, ext := range []string{"slot-stop-1", "slot-stop-2"} {
		show := s.seedActiveShow(st.ID, ext, nil)
		s.setShowSchedule(show.ID, int(now.Weekday()), "00:00", "00:01")
		s.seedEpisodeFor(show.ID, ext+"-ep", airDate, catalogm.RadioPlaylistStatePending, 0, &start, &end, now)
	}

	prov := newBlockingFetchProvider(0)
	prov.episodes = func(ext string) []RadioEpisodeImport {
		return []RadioEpisodeImport{{
			ExternalID: ext + "-ep", ShowExternalID: ext, AirDate: airDate, StartsAt: &start, EndsAt: &end,
		}}
	}
	s.svc.playlistProviderFactory = prov.factory
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := &RadioFetchService{
		radioService:      s.svc,
		logger:            testLogger(),
		stopCh:            make(chan struct{}),
		slotFetchInterval: 10 * time.Minute,
		lastSlotFetchAt:   now, // an empty boundary window: only the live refresh drives
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fs.runSlotFetchCycle()
	}()

	<-prov.blocked
	stopAt := time.Now()
	close(fs.stopCh)
	s.awaitRunCancelled()
	close(prov.release)
	elapsed := s.awaitReturn(done, stopAt, "runSlotFetchCycle")
	s.Less(elapsed, serverStopBudget, "the slot fetch must return inside the server's stop budget")

	s.Len(prov.listedShows, 1, "the second live show is never fetched")
	runs := s.allRuns()
	s.Require().Len(runs, 1, "the cycle opens no run for the next show")
	s.Equal(catalogm.RadioSyncRunStatusCancelled, runs[0].Status)
	s.Require().NotNil(runs[0].FinishedAt, "a cancelled run has finished_at set")
	s.Require().NotNil(runs[0].ShowID, "the slot fetch run is show-scoped")
}

// A fetch run cancelled mid-station stops at its next episode, and its partial
// volume is not judged by the volume-anomaly guard: the cancelled row carries no
// empty_unexpected error even when the station's history would flag a run that
// imported this little.
func (s *RadioSyncSuite) TestFetch_CancelMidRun_StopsAndSkipsVolumeGuard() {
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	s.seedFetchRuns(st.ID, []int{48, 50, 52, 45, 51, 49})
	s.seedLowStreak(st.ID, 0, time.Now().Add(-2*time.Hour))
	s.seedActiveShow(st.ID, "cancel-fetch-show", nil)

	var runID uint
	var playlistFetches int
	track := "T"
	airDate := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		return &mockPlaylistProvider{
			fetchNewEpisodesFn: func(ext string, _, _ time.Time) ([]RadioEpisodeImport, error) {
				return []RadioEpisodeImport{
					{ExternalID: "cf-1", ShowExternalID: ext, AirDate: airDate},
					{ExternalID: "cf-2", ShowExternalID: ext, AirDate: airDate},
					{ExternalID: "cf-3", ShowExternalID: ext, AirDate: airDate},
				}, nil
			},
			fetchPlaylistFn: func(string) ([]RadioPlayImport, error) {
				playlistFetches++
				s.Require().NoError(s.svc.CancelSyncRun(runID))
				return []RadioPlayImport{{Position: 1, ArtistName: "A", TrackTitle: &track}}, nil
			},
		}, nil
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	res, err := s.svc.RunStationSync(context.Background(), st.ID, RunStationSyncOpts{
		Mode: catalogm.RadioSyncRunTypeFetch, Trigger: catalogm.RadioSyncRunTriggerScheduled,
		OnRunOpened: func(id uint) { runID = id },
	})
	s.Require().NoError(err)
	s.Require().NotNil(res)
	s.Equal(catalogm.RadioSyncRunStatusCancelled, res.Status, "the close must not overwrite the cancel")
	s.Equal(1, playlistFetches, "the fetch stops before the episode after the cancel")
	var run catalogm.RadioSyncRun
	s.Require().NoError(s.db.First(&run, res.RunID).Error)
	s.Equal(catalogm.RadioSyncRunStatusCancelled, run.Status)
	s.Require().NotNil(run.FinishedAt)
	s.Equal(1, run.EpisodesImported, "the cancelled row records the episode imported before the stop")
	s.Equal(1, run.PlaysImported, "the cancelled row records the plays imported before the stop")
	s.Equal(int64(0), s.countEmptyUnexpected(res.RunID), "a cancelled fetch is not judged for volume")

	var station catalogm.RadioStation
	s.Require().NoError(s.db.First(&station, st.ID).Error)
	s.Nil(station.LastPlaylistFetchAt, "a cancelled fetch advances no station watermark")
}

// Cancelled sweeps are not volume observations: a station whose only recent low
// sweeps were cancelled part way does not get a low fetch flagged, while the same
// history written as partial does (TestFetch_VolumeAnomaly_FlagsBelowBaseline).
func (s *RadioSyncSuite) TestFetch_VolumeAnomaly_CancelledSweepsDoNotFormStreak() {
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	s.seedFetchRuns(st.ID, []int{48, 50, 52, 45, 51, 49})
	lows := make([]int, volumeAnomalyStreakRuns-1)
	s.seedFetchRunsAt(st.ID, lows, catalogm.RadioSyncRunStatusCancelled, time.Now().Add(-2*time.Hour))

	res, err := s.svc.RunStationSync(context.Background(), st.ID, RunStationSyncOpts{
		Mode: catalogm.RadioSyncRunTypeFetch, Trigger: catalogm.RadioSyncRunTriggerScheduled,
	})
	s.Require().NoError(err)
	s.Equal(catalogm.RadioSyncRunStatusSuccess, s.statusOf(res.RunID), "cancelled sweeps do not complete a low streak")
	s.Equal(int64(0), s.countEmptyUnexpected(res.RunID))
}

// The fetch job's claim in background_service_runs is released when shutdown
// interrupts a cycle: with the loop's context cancelled and stopCh closed in the
// order the server's shutdown uses, the cycle returns once the in-flight provider
// call does, the claim is released without a completion, and the next server's
// start-up claim for the job is granted at once instead of waiting out the lease.
// A provider call that outlasts the server's stop budget keeps the process from
// reaching the release; the claim then waits for its lease.
func (s *RadioSyncSuite) TestFetchLoop_ShutdownReleasesJobClaim() {
	s.clearRadioTables()
	const jobName = "radio_fetch"
	store := shared.NewGormRunStore(s.db)
	shared.SetDefaultRunStore(store)
	s.T().Cleanup(func() {
		shared.SetDefaultRunStore(nil)
		s.Require().NoError(s.db.Where("name = ?", jobName).Delete(&shared.BackgroundServiceRun{}).Error)
	})

	st := s.seedStation(catalogm.PlaylistSourceNTS)
	s.seedActiveShow(st.ID, "claim-show", nil)

	prov := newBlockingFetchProvider(2)
	s.svc.playlistProviderFactory = prov.factory
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := &RadioFetchService{
		radioService:  s.svc,
		logger:        testLogger(),
		stopCh:        make(chan struct{}),
		fetchInterval: DefaultRadioFetchInterval,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fs.wg.Add(1)
	go fs.runFetchLoop(ctx)

	<-prov.blocked
	var claimed shared.BackgroundServiceRun
	s.Require().NoError(s.db.First(&claimed, "name = ?", jobName).Error)
	s.Require().NotNil(claimed.LastOutcome)
	s.Equal(shared.RunOutcomeRunning, *claimed.LastOutcome, "the boot cycle holds the job's claim while it runs")

	stopAt := time.Now()
	cancel()
	close(fs.stopCh)
	s.awaitRunCancelled()
	close(prov.release)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		fs.wg.Wait()
	}()
	elapsed := s.awaitReturn(stopped, stopAt, "runFetchLoop")
	s.Less(elapsed, serverStopBudget, "the fetch loop must return inside the server's stop budget")

	var row shared.BackgroundServiceRun
	s.Require().NoError(s.db.First(&row, "name = ?", jobName).Error)
	s.Nil(row.LastStartedAt, "an interrupted cycle releases its claim")
	s.Nil(row.LastCompletedAt, "an interrupted cycle stamps no completion, so the job stays due")
	s.Require().NotNil(row.LastOutcome)
	s.Equal(shared.RunOutcomeError, *row.LastOutcome)
	s.Require().NotNil(row.LastError)
	s.Equal("cycle interrupted by shutdown", *row.LastError)

	// The next server's start-up fetch claims with force (RunAtBoot), which only
	// the lease can refuse.
	_, granted, err := store.Claim(context.Background(), jobName, DefaultRadioFetchInterval, time.Hour, true)
	s.Require().NoError(err)
	s.True(granted, "the next start-up claim must not be refused by the interrupted cycle")
}

// With no shutdown, the sweep imports every show of every station: each show is
// listed once, its episodes are fetched in listing order, every run ends success,
// and both station and show watermarks advance.
func (s *RadioSyncSuite) TestFetchCycle_NoShutdown_ImportsEveryStation() {
	s.clearRadioTables()
	stA := s.seedStation(catalogm.PlaylistSourceNTS)
	stB := s.seedStation(catalogm.PlaylistSourceKEXP)
	var showExts []string
	for _, st := range []catalogm.RadioStation{stA, stB} {
		for _, n := range []string{"-show-1", "-show-2"} {
			ext := st.Slug + n
			s.seedActiveShow(st.ID, ext, nil)
			showExts = append(showExts, ext)
		}
	}

	prov := newBlockingFetchProvider(2)
	close(prov.release) // nothing blocks
	s.svc.playlistProviderFactory = prov.factory
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := &RadioFetchService{radioService: s.svc, logger: testLogger(), stopCh: make(chan struct{})}
	fs.runFetchCycle()

	s.ElementsMatch(showExts, prov.listedShows, "every show of every station is listed exactly once")
	var wantEpisodes []string
	for _, ext := range prov.listedShows {
		wantEpisodes = append(wantEpisodes, ext+"-ep-a", ext+"-ep-b")
	}
	s.Equal(wantEpisodes, prov.fetchedEpisode, "episodes are fetched show by show, in listing order")

	runs := s.allRuns()
	s.Require().Len(runs, 2, "one run per station")
	for _, run := range runs {
		s.Equal(catalogm.RadioSyncRunStatusSuccess, run.Status)
		s.Require().NotNil(run.FinishedAt)
		s.Equal(4, run.EpisodesImported)
		s.Equal(4, run.PlaysImported)
	}

	var stations []catalogm.RadioStation
	s.Require().NoError(s.db.Find(&stations).Error)
	for _, st := range stations {
		s.NotNil(st.LastPlaylistFetchAt, "a finished sweep advances the station watermark (station %d)", st.ID)
	}
	var shows []catalogm.RadioShow
	s.Require().NoError(s.db.Find(&shows).Error)
	for _, sh := range shows {
		s.NotNil(sh.LastPlaylistFetchAt, "a finished show advances its watermark (show %s)", sh.Name)
	}
}

// A sweep run cancelled while its provider setup is failing with a transient
// error is final: the sweep does not retry it, so the cancel never opens a
// second run for the same station. The cancel here comes from CancelSyncRun
// with the service still running, so the backoff's stop check cannot be what
// prevents the retry.
func (s *RadioSyncSuite) TestFetchCycle_CancelledRunWithTransientError_IsNotRetried() {
	s.clearRadioTables()
	st := s.seedStation(catalogm.PlaylistSourceNTS)
	s.seedActiveShow(st.ID, st.Slug+"-show-1", nil)

	healthy := newBlockingFetchProvider(1)
	close(healthy.release)
	blocked := make(chan struct{})
	release := make(chan struct{})
	var factoryCalls int
	var mu sync.Mutex
	s.svc.playlistProviderFactory = func(source string) (RadioPlaylistProvider, error) {
		mu.Lock()
		factoryCalls++
		first := factoryCalls == 1
		mu.Unlock()
		if first {
			close(blocked)
			<-release
			return nil, fmt.Errorf("provider setup: %w", context.DeadlineExceeded)
		}
		return healthy.factory(source)
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := &RadioFetchService{
		radioService:   s.svc,
		logger:         testLogger(),
		stopCh:         make(chan struct{}),
		retryBackoffFn: func(int) time.Duration { return 0 },
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fs.runFetchCycle()
	}()

	<-blocked
	runs := s.allRuns()
	s.Require().Len(runs, 1)
	s.Require().NoError(s.svc.CancelSyncRun(runs[0].ID))
	close(release)
	s.awaitReturn(done, time.Now(), "runFetchCycle")

	mu.Lock()
	defer mu.Unlock()
	s.Equal(1, factoryCalls, "the cancelled run is not retried")
	runs = s.allRuns()
	s.Require().Len(runs, 1, "a cancel never leads to a fresh run for the same station")
	s.Equal(catalogm.RadioSyncRunStatusCancelled, runs[0].Status)
}
