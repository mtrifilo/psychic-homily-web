package catalog

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// A retired show is never requested from its provider by an automatic path: the
// scheduled station sweep, the slot-fetch work lists and the post-air backfill sweep
// all skip it, while an active and a dormant show of the same shape (is_active=true,
// fetchable external id) are still fetched. An admin's per-show backfill still
// reaches a retired show. Suite: RadioSyncSuite (radio_sync_integration_test.go,
// Postgres testcontainer).

// seedFetchableShowInState seeds an is_active=true show with an external id in the
// given lifecycle state: the shape of a show an admin retired without touching the
// legacy is_active flag.
func (s *RadioSyncSuite) seedFetchableShowInState(stationID uint, ext, state string) catalogm.RadioShow {
	show := s.seedActiveShow(stationID, ext, nil)
	s.Require().NoError(s.db.Model(&catalogm.RadioShow{}).Where("id = ?", show.ID).
		Update("lifecycle_state", state).Error)
	show.LifecycleState = state
	return show
}

// recordShowFetches installs a provider that records every show external id passed to
// FetchNewEpisodes and answers failExt with a provider error (the renamed-show 404).
// Returns a pointer to the recorded ids; the caller resets the factory.
func (s *RadioSyncSuite) recordShowFetches(failExt string) *[]string {
	fetched := &[]string{}
	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		return &mockPlaylistProvider{
			fetchNewEpisodesFn: func(ext string, _, _ time.Time) ([]RadioEpisodeImport, error) {
				*fetched = append(*fetched, ext)
				if ext == failExt {
					return nil, fmt.Errorf("404 external id gone")
				}
				return nil, nil
			},
		}, nil
	}
	return fetched
}

// The scheduled fetch loop (runFetchCycle, the real loop body) requests the active and
// the dormant show and never the retired one, so the retired show's failure streak stays
// frozen instead of climbing every cycle. A manual station fetch has the same population
// (the trigger changes only the streak bookkeeping), and a show-scoped fetch aimed at a
// retired show makes no provider request at all.
func (s *RadioSyncSuite) TestFetchCycle_SkipsRetiredShow() {
	st := s.seedStation(catalogm.PlaylistSourceNTS)
	active := s.seedFetchableShowInState(st.ID, "fetch-active", catalogm.RadioLifecycleActive)
	dormant := s.seedFetchableShowInState(st.ID, "fetch-dormant", catalogm.RadioLifecycleDormant)
	retired := s.seedFetchableShowInState(st.ID, "fetch-retired", catalogm.RadioLifecycleRetired)
	s.setShowStreak(retired.ID, 140)

	fetched := s.recordShowFetches("fetch-retired")
	defer func() { s.svc.playlistProviderFactory = nil }()

	fs := &RadioFetchService{radioService: s.svc, logger: testLogger(), stopCh: make(chan struct{})}
	fs.runFetchCycle()

	s.ElementsMatch([]string{"fetch-active", "fetch-dormant"}, *fetched,
		"the scheduled sweep requests the active and dormant shows, never the retired one")
	s.Equal(140, s.streakOf(retired.ID), "a retired show is not fetched, so its streak does not climb")
	s.Equal(0, s.streakOf(active.ID))
	s.Equal(0, s.streakOf(dormant.ID))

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
		ShowID: &retired.ID,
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
	ids := map[string]uint{}
	for _, state := range []string{catalogm.RadioLifecycleActive, catalogm.RadioLifecycleDormant, catalogm.RadioLifecycleRetired} {
		show := s.seedFetchableShowInState(st.ID, "slot-"+state, state)
		s.setShowSchedule(show.ID, 5, "10:00", "13:00")
		s.seedEpisodeFor(show.ID, "slot-ep-"+state, "2026-07-03", catalogm.RadioPlaylistStatePending, 0, &liveS, &liveE, now)
		ids[state] = show.ID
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
	ids := map[string]uint{}
	for _, state := range []string{catalogm.RadioLifecycleActive, catalogm.RadioLifecycleDormant, catalogm.RadioLifecycleRetired} {
		show := s.seedFetchableShowInState(st.ID, "backfill-"+state, state)
		s.seedEpisodeFor(show.ID, "backfill-ep-"+state, airDate, catalogm.RadioPlaylistStatePending, 0, &start, &end, now)
		ids[state] = show.ID
	}

	candidates, err := s.svc.ListBackfillCandidates(7*24*time.Hour, now)
	s.Require().NoError(err)
	var got []uint
	for _, c := range candidates {
		got = append(got, c.ShowID)
	}
	s.ElementsMatch([]uint{ids[catalogm.RadioLifecycleActive], ids[catalogm.RadioLifecycleDormant]}, got,
		"a retired show is never a backfill candidate")

	fetched := s.recordShowFetches("")
	defer func() { s.svc.playlistProviderFactory = nil }()
	fetchSvc := &RadioFetchService{
		radioService:         s.svc,
		stopCh:               make(chan struct{}),
		logger:               slog.Default(),
		backfillInterval:     time.Hour,
		backfillLookbackDays: 7,
	}
	fetchSvc.RunBackfillCycleNow()
	s.ElementsMatch([]string{"backfill-active", "backfill-dormant"}, *fetched,
		"the backfill sweep requests the active and dormant shows, never the retired one")
}

// An admin's per-show backfill is an explicit request for that show, so it still
// reaches a retired show's provider (the route loads the show by id; no lifecycle gate).
func (s *RadioSyncSuite) TestManualBackfill_StillFetchesRetiredShow() {
	st := s.seedStation(catalogm.PlaylistSourceNTS)
	retired := s.seedFetchableShowInState(st.ID, "manual-retired", catalogm.RadioLifecycleRetired)

	fetched := s.recordShowFetches("")
	defer func() { s.svc.playlistProviderFactory = nil }()

	since := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	until := time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)
	_, err := s.svc.RunStationSync(context.Background(), st.ID, RunStationSyncOpts{
		Mode:        catalogm.RadioSyncRunTypeBackfill,
		Trigger:     catalogm.RadioSyncRunTriggerManual,
		ShowID:      &retired.ID,
		WindowStart: &since,
		WindowEnd:   &until,
	})
	s.Require().NoError(err)
	s.Equal([]string{"manual-retired"}, *fetched, "a manual per-show backfill still fetches a retired show")
}
