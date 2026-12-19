package catalog

import (
	"context"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// A retired show is never requested from its provider by an automatic path: the
// scheduled station sweep, the slot-fetch work lists and the post-air backfill sweep
// all skip it, while an active and a dormant show of the same shape (is_active=true,
// fetchable external id) are still fetched. An admin's per-show backfill still
// reaches a retired show. Suite: RadioSyncSuite (radio_sync_integration_test.go,
// Postgres testcontainer).

var allRadioLifecycleStates = []string{
	catalogm.RadioLifecycleActive, catalogm.RadioLifecycleDormant, catalogm.RadioLifecycleRetired,
}

// seedFetchableShowInState seeds an is_active=true show with an external id in the
// given lifecycle state: the shape of a show an admin retired without touching the
// legacy is_active flag.
func (s *RadioSyncSuite) seedFetchableShowInState(stationID uint, ext, state string) uint {
	show := catalogm.RadioShow{
		StationID: stationID, Name: ext, Slug: ext, ExternalID: &ext,
		IsActive: true, LifecycleState: state,
	}
	s.Require().NoError(s.db.Create(&show).Error)
	return show.ID
}

// seedShowPerState seeds one fetchable show per lifecycle state, external id
// prefix+state, and returns state -> show id.
func (s *RadioSyncSuite) seedShowPerState(stationID uint, prefix string) map[string]uint {
	ids := make(map[string]uint, len(allRadioLifecycleStates))
	for _, state := range allRadioLifecycleStates {
		ids[state] = s.seedFetchableShowInState(stationID, prefix+state, state)
	}
	return ids
}

// recordShowFetches installs a provider whose FetchNewEpisodes records each show
// external id it is asked for and returns no episodes. The caller resets the factory.
func (s *RadioSyncSuite) recordShowFetches() *[]string {
	fetched := &[]string{}
	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		return &mockPlaylistProvider{
			fetchNewEpisodesFn: func(ext string, _, _ time.Time) ([]RadioEpisodeImport, error) {
				*fetched = append(*fetched, ext)
				return nil, nil
			},
		}, nil
	}
	return fetched
}

// The scheduled fetch loop (runFetchCycle, the real loop body) requests the active and
// the dormant show and never the retired one, so the retired show's failure streak stays
// frozen. A manual station fetch has the same population (the trigger changes only the
// streak bookkeeping), and a show-scoped fetch aimed at a retired show makes no provider
// request at all.
func (s *RadioSyncSuite) TestFetchCycle_SkipsRetiredShow() {
	st := s.seedStation(catalogm.PlaylistSourceNTS)
	ids := s.seedShowPerState(st.ID, "fetch-")
	retiredID := ids[catalogm.RadioLifecycleRetired]
	s.setShowStreak(retiredID, 140)

	fetched := s.recordShowFetches()
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := &RadioFetchService{radioService: s.svc, logger: testLogger(), stopCh: make(chan struct{})}
	fs.runFetchCycle()

	s.ElementsMatch([]string{"fetch-active", "fetch-dormant"}, *fetched,
		"the scheduled sweep requests the active and dormant shows, never the retired one")
	s.Equal(140, s.streakOf(retiredID), "a retired show is not fetched, so its streak is untouched")

	*fetched = nil
	_, err := s.svc.RunStationSync(context.Background(), st.ID, RunStationSyncOpts{
		Mode: catalogm.RadioSyncRunTypeFetch, Trigger: catalogm.RadioSyncRunTriggerManual,
	})
	s.Require().NoError(err)
	s.ElementsMatch([]string{"fetch-active", "fetch-dormant"}, *fetched,
		"a manual station fetch sweeps the same population as the scheduled one")

	*fetched = nil
	_, err = s.svc.RunStationSync(context.Background(), st.ID, RunStationSyncOpts{
		Mode: catalogm.RadioSyncRunTypeFetch, Trigger: catalogm.RadioSyncRunTriggerScheduled,
		ShowID: &retiredID,
	})
	s.Require().NoError(err)
	s.Empty(*fetched, "a show-scoped scheduled fetch never requests a retired show")
}

// Both slot-fetch work lists (slot boundary and live refresh) offer the active and the
// dormant show and leave the retired one out.
func (s *RadioSyncSuite) TestSlotWorkLists_ExcludeRetiredShow() {
	// 2026-07-03 is a Friday (weekday 5); the window (09:55, 10:05] UTC holds the
	// 10:00 slot start, and `now` sits inside every live episode's window.
	from := time.Date(2026, 7, 3, 9, 55, 0, 0, time.UTC)
	now := time.Date(2026, 7, 3, 10, 5, 0, 0, time.UTC)
	liveS, liveE := now.Add(-30*time.Minute), now.Add(30*time.Minute)

	st := s.seedStation(catalogm.PlaylistSourceNTS)
	ids := s.seedShowPerState(st.ID, "slot-")
	for state, id := range ids {
		s.setShowSchedule(id, 5, "10:00", "13:00")
		s.seedEpisodeFor(id, "slot-ep-"+state, "2026-07-03", catalogm.RadioPlaylistStatePending, 0, &liveS, &liveE, now)
	}
	want := []uint{ids[catalogm.RadioLifecycleActive], ids[catalogm.RadioLifecycleDormant]}

	boundary, err := s.svc.ShowsWithSlotBoundariesIn(from, now)
	s.Require().NoError(err)
	s.ElementsMatch(want, boundary[st.ID], "the boundary work list leaves the retired show out")

	live, err := s.svc.ShowsWithLiveIncompleteEpisodes(now)
	s.Require().NoError(err)
	s.ElementsMatch(want, live[st.ID], "the live-refresh work list leaves the retired show out")
}

// The post-air backfill sweep (the hourly loop and the janitor's straggler pass share
// ListBackfillCandidates and runBackfillSweep) never selects a retired show's aired
// incomplete episode, and the real sweep makes no provider request for it.
func (s *RadioSyncSuite) TestBackfillSweep_SkipsRetiredShow() {
	now := time.Now()
	airDate := now.Format("2006-01-02")
	start, end := now.Add(-3*time.Hour), now.Add(-1*time.Hour)

	st := s.seedBackfillStation()
	ids := s.seedShowPerState(st.ID, "backfill-")
	for state, id := range ids {
		s.seedEpisodeFor(id, "backfill-ep-"+state, airDate, catalogm.RadioPlaylistStatePending, 0, &start, &end, now)
	}

	candidates, err := s.svc.ListBackfillCandidates(7*24*time.Hour, now)
	s.Require().NoError(err)
	var got []uint
	for _, c := range candidates {
		got = append(got, c.ShowID)
	}
	s.ElementsMatch([]uint{ids[catalogm.RadioLifecycleActive], ids[catalogm.RadioLifecycleDormant]}, got,
		"a retired show is never a backfill candidate")

	fetched := s.recordShowFetches()
	defer func() { s.svc.playlistProviderFactory = nil }()
	fetchSvc := &RadioFetchService{
		radioService:         s.svc,
		stopCh:               make(chan struct{}),
		logger:               testLogger(),
		backfillInterval:     time.Hour,
		backfillLookbackDays: 7,
	}
	fetchSvc.RunBackfillCycleNow()
	s.ElementsMatch([]string{"backfill-active", "backfill-dormant"}, *fetched,
		"the backfill sweep requests the active and dormant shows, never the retired one")
}

// The backfill sweep re-checks each listed show before its run, so a show retired
// while the sweep is under way (after the candidate list was built) is not requested,
// and the skip opens no sync run.
func (s *RadioSyncSuite) TestBackfillSweep_ShowRetiredMidSweep_NotFetched() {
	now := time.Now()
	airDate := now.Format("2006-01-02")
	start, end := now.Add(-3*time.Hour), now.Add(-1*time.Hour)

	st := s.seedBackfillStation()
	// Candidates are processed in show-id order, so first runs before second.
	firstID := s.seedFetchableShowInState(st.ID, "sweep-first", catalogm.RadioLifecycleActive)
	secondID := s.seedFetchableShowInState(st.ID, "sweep-second", catalogm.RadioLifecycleActive)
	s.seedEpisodeFor(firstID, "sweep-first-ep", airDate, catalogm.RadioPlaylistStatePending, 0, &start, &end, now)
	s.seedEpisodeFor(secondID, "sweep-second-ep", airDate, catalogm.RadioPlaylistStatePending, 0, &start, &end, now)

	var fetched []string
	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		return &mockPlaylistProvider{
			fetchNewEpisodesFn: func(ext string, _, _ time.Time) ([]RadioEpisodeImport, error) {
				fetched = append(fetched, ext)
				if ext == "sweep-first" {
					// An admin retires the second show while the first one's run is in flight.
					s.Require().NoError(s.db.Model(&catalogm.RadioShow{}).Where("id = ?", secondID).
						Update("lifecycle_state", catalogm.RadioLifecycleRetired).Error)
				}
				return nil, nil
			},
		}, nil
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	fetchSvc := &RadioFetchService{radioService: s.svc, logger: testLogger(), stopCh: make(chan struct{})}
	r := fetchSvc.runBackfillSweep(7 * 24 * time.Hour)

	s.Equal([]string{"sweep-first"}, fetched, "the show retired mid-sweep is not requested")
	s.Equal(2, r.processed)
	s.Equal(1, r.retired)
	s.Equal(0, r.skipped, "a retired skip is not counted as a retry-next-cycle skip")
	var secondRuns int64
	s.Require().NoError(s.db.Model(&catalogm.RadioSyncRun{}).Where("show_id = ?", secondID).Count(&secondRuns).Error)
	s.EqualValues(0, secondRuns, "the skip opens no sync run")
}

// The airing feed never matches a retired show: an airing carrying its external id
// creates no row anywhere (not on the retired show, which nothing automatic would
// fill, and not on a live show sharing its name, since the id match is definitive),
// while a retired row sharing a live show's name does not make an id-less name match
// ambiguous.
func (s *RadioSyncSuite) TestAiringIngest_SkipsRetiredShow() {
	now := airingTestNow()
	starts, ends := now.Add(-30*time.Minute), now.Add(90*time.Minute)

	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	retiredID := s.seedFetchableShowInState(st.ID, "airing-retired", catalogm.RadioLifecycleRetired)
	activeID := s.seedFetchableShowInState(st.ID, "airing-active", catalogm.RadioLifecycleActive)
	s.Require().NoError(s.db.Model(&catalogm.RadioShow{}).Where("station_id = ?", st.ID).
		Update("name", "Shared Name").Error)

	mock := &mockAiringProvider{airings: []RadioAiring{
		airingFor("airing-retired", "ep-retired", "Shared Name", starts, ends),
		airingFor("unknown-ext", "ep-by-name", "Shared Name", starts, ends),
	}}
	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) { return mock, nil }
	defer func() { s.svc.playlistProviderFactory = nil }()

	res := s.svc.IngestCurrentAirings(now)
	s.Equal(1, res.RowsCreated, "only the id-less, name-matched airing creates a row")

	var retiredIDAiring int64
	s.Require().NoError(s.db.Model(&catalogm.RadioEpisode{}).Where("external_id = ?", "ep-retired").Count(&retiredIDAiring).Error)
	s.EqualValues(0, retiredIDAiring, "a retired show's airing lands on no show, retired or live")
	var retiredEps int64
	s.Require().NoError(s.db.Model(&catalogm.RadioEpisode{}).Where("show_id = ?", retiredID).Count(&retiredEps).Error)
	s.EqualValues(0, retiredEps, "no airing row is created on a retired show")
	var byName catalogm.RadioEpisode
	s.Require().NoError(s.db.Where("external_id = ?", "ep-by-name").First(&byName).Error)
	s.Equal(activeID, byName.ShowID, "the retired row does not make the name match ambiguous")
}

// An admin's per-show backfill is an explicit request for that show, so it still
// reaches a retired show's provider (the route loads the show by id; no lifecycle gate).
func (s *RadioSyncSuite) TestManualBackfill_StillFetchesRetiredShow() {
	st := s.seedStation(catalogm.PlaylistSourceNTS)
	retiredID := s.seedFetchableShowInState(st.ID, "manual-retired", catalogm.RadioLifecycleRetired)

	fetched := s.recordShowFetches()
	defer func() { s.svc.playlistProviderFactory = nil }()

	since := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	until := time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)
	_, err := s.svc.RunStationSync(context.Background(), st.ID, RunStationSyncOpts{
		Mode:        catalogm.RadioSyncRunTypeBackfill,
		Trigger:     catalogm.RadioSyncRunTriggerManual,
		ShowID:      &retiredID,
		WindowStart: &since,
		WindowEnd:   &until,
	})
	s.Require().NoError(err)
	s.Equal([]string{"manual-retired"}, *fetched, "a manual per-show backfill still fetches a retired show")
}
