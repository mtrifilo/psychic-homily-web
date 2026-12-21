package catalog

import (
	"context"
	"fmt"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// The created counters on radio_sync_runs (episodes_created, plays_created)
// against the RadioSyncSuite Postgres testcontainer. Every provider here is a
// fake. Each test also pins the handled counters (episodes_imported,
// plays_imported), whose values the created counters sit beside and never
// replace.

// runCounters is the four import counters of one run row.
type runCounters struct {
	episodesImported, episodesCreated, playsImported, playsCreated int
}

func countersOf(run catalogm.RadioSyncRun) runCounters {
	return runCounters{run.EpisodesImported, run.EpisodesCreated, run.PlaysImported, run.PlaysCreated}
}

func (s *RadioSyncSuite) runCountersOf(runID uint) runCounters {
	var run catalogm.RadioSyncRun
	s.Require().NoError(s.db.First(&run, runID).Error)
	return countersOf(run)
}

// numberedPlays returns n plays at positions from..from+n-1, each distinct.
func numberedPlays(from, n int) []RadioPlayImport {
	plays := make([]RadioPlayImport, n)
	for i := range plays {
		title := fmt.Sprintf("Track %d", from+i)
		plays[i] = RadioPlayImport{Position: from + i, ArtistName: fmt.Sprintf("Artist %d", from+i), TrackTitle: &title}
	}
	return plays
}

// A fetch that lists an episode already stored with a complete playlist inserts
// nothing, so it records no created episode and no created play, while the
// handled counters read as they always have: the listed episode counts as
// imported, and no play was attempted because the playlist is not fetched.
func (s *RadioSyncSuite) TestFetch_CompleteEpisode_RecordsNothingCreated() {
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	show := s.seedActiveShow(st.ID, "complete-show", nil)
	now := time.Now()
	airDate := now.UTC().AddDate(0, 0, -1).Format("2006-01-02")
	ep := s.seedEpisodeFor(show.ID, "complete-ep", airDate, catalogm.RadioPlaylistStateComplete, 0, nil, nil, now)
	_, err := s.svc.importPlays(ep.ID, numberedPlays(1, 2))
	s.Require().NoError(err)

	var playlistFetches int
	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		return &mockPlaylistProvider{
			fetchNewEpisodesFn: func(ext string, _, _ time.Time) ([]RadioEpisodeImport, error) {
				return []RadioEpisodeImport{{ExternalID: "complete-ep", ShowExternalID: ext, AirDate: airDate}}, nil
			},
			fetchPlaylistFn: func(string) ([]RadioPlayImport, error) {
				playlistFetches++
				return numberedPlays(1, 2), nil
			},
		}, nil
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	res, err := s.svc.RunStationSync(context.Background(), st.ID, RunStationSyncOpts{
		Mode: catalogm.RadioSyncRunTypeFetch, Trigger: catalogm.RadioSyncRunTriggerScheduled,
	})
	s.Require().NoError(err)
	s.Equal(catalogm.RadioSyncRunStatusSuccess, res.Status)
	s.Zero(playlistFetches, "a complete episode's playlist is not fetched again")
	s.Equal(runCounters{episodesImported: 1, episodesCreated: 0, playsImported: 0, playsCreated: 0},
		s.runCountersOf(res.RunID))
}

// A fetch that lists a new episode with N plays records one created episode and
// N created plays, equal to its handled counters.
func (s *RadioSyncSuite) TestFetch_NewEpisode_RecordsOneEpisodeAndItsPlays() {
	const n = 3
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	s.seedActiveShow(st.ID, "new-ep-show", nil)
	airDate := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")

	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		return &mockPlaylistProvider{
			fetchNewEpisodesFn: func(ext string, _, _ time.Time) ([]RadioEpisodeImport, error) {
				return []RadioEpisodeImport{{ExternalID: "new-ep", ShowExternalID: ext, AirDate: airDate}}, nil
			},
			fetchPlaylistFn: func(string) ([]RadioPlayImport, error) { return numberedPlays(1, n), nil },
		}, nil
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	res, err := s.svc.RunStationSync(context.Background(), st.ID, RunStationSyncOpts{
		Mode: catalogm.RadioSyncRunTypeFetch, Trigger: catalogm.RadioSyncRunTriggerScheduled,
	})
	s.Require().NoError(err)
	s.Equal(catalogm.RadioSyncRunStatusSuccess, res.Status)
	s.Equal(runCounters{episodesImported: 1, episodesCreated: 1, playsImported: n, playsCreated: n},
		s.runCountersOf(res.RunID))
	s.Require().NotNil(res.Import)
	s.Equal(1, res.Import.EpisodesCreated)
	s.Equal(n, res.Import.PlaysCreated)
}

// Two episodes the handled counter counts and the created counter treats
// differently: one with no air date is skipped before any insert (handled, not
// created), and a new one whose playlist fetch fails keeps its inserted row
// (handled and created, with no plays). The fetch error makes the run partial.
func (s *RadioSyncSuite) TestFetch_UndateableAndFailedPlaylist_CountOnlyTheInsertedRow() {
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	s.seedActiveShow(st.ID, "edge-show", nil)
	airDate := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")

	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		return &mockPlaylistProvider{
			fetchNewEpisodesFn: func(ext string, _, _ time.Time) ([]RadioEpisodeImport, error) {
				return []RadioEpisodeImport{
					{ExternalID: "edge-undated", ShowExternalID: ext, AirDate: ""},
					{ExternalID: "edge-fetch-fails", ShowExternalID: ext, AirDate: airDate},
				}, nil
			},
			fetchPlaylistFn: func(string) ([]RadioPlayImport, error) {
				return nil, fmt.Errorf("playlist unavailable")
			},
		}, nil
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	res, err := s.svc.RunStationSync(context.Background(), st.ID, RunStationSyncOpts{
		Mode: catalogm.RadioSyncRunTypeFetch, Trigger: catalogm.RadioSyncRunTriggerScheduled,
	})
	s.Require().NoError(err)
	s.Equal(catalogm.RadioSyncRunStatusPartial, res.Status, "the failed playlist fetch is a run error")
	s.Equal(runCounters{episodesImported: 2, episodesCreated: 1, playsImported: 0, playsCreated: 0},
		s.runCountersOf(res.RunID))

	var stored int64
	s.Require().NoError(s.db.Model(&catalogm.RadioEpisode{}).Where("external_id IN ?", []string{"edge-undated", "edge-fetch-fails"}).Count(&stored).Error)
	s.Equal(int64(1), stored, "only the dated episode has a row")
}

// A live refresh re-fetches the whole playlist of an airing episode. When the
// provider now returns the M stored plays plus K new ones, the run records K
// created plays and no created episode, while plays_imported still counts all
// M+K attempted and episodes_imported counts the refreshed episode.
func (s *RadioSyncSuite) TestLiveRefresh_RecordsOnlyTheAddedPlays() {
	const m, k = 2, 3
	now := time.Now()
	start, end := now.Add(-1*time.Hour), now.Add(1*time.Hour)
	airDate := now.Format("2006-01-02")

	st := s.seedStation(catalogm.PlaylistSourceWFMU)
	show := s.seedActiveShow(st.ID, "live-count-show", nil)
	ep := s.seedEpisodeFor(show.ID, "live-count-ep", airDate, catalogm.RadioPlaylistStatePartial, 0, &start, &end, now)
	_, err := s.svc.importPlays(ep.ID, numberedPlays(1, m))
	s.Require().NoError(err)
	s.Require().NoError(s.db.Model(&catalogm.RadioEpisode{}).Where("id = ?", ep.ID).Update("play_count", m).Error)

	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		return &mockPlaylistProvider{
			fetchNewEpisodesFn: func(ext string, _, _ time.Time) ([]RadioEpisodeImport, error) {
				return []RadioEpisodeImport{{
					ExternalID: "live-count-ep", ShowExternalID: ext, AirDate: airDate, StartsAt: &start, EndsAt: &end,
				}}, nil
			},
			fetchPlaylistFn: func(string) ([]RadioPlayImport, error) { return numberedPlays(1, m+k), nil },
		}, nil
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	res, err := s.svc.RunStationSync(context.Background(), st.ID, RunStationSyncOpts{
		Mode: catalogm.RadioSyncRunTypeFetch, Trigger: catalogm.RadioSyncRunTriggerScheduled, ShowID: &show.ID,
	})
	s.Require().NoError(err)
	s.Equal(catalogm.RadioSyncRunStatusSuccess, res.Status)
	s.Equal(runCounters{episodesImported: 1, episodesCreated: 0, playsImported: m + k, playsCreated: k},
		s.runCountersOf(res.RunID))

	var stored int64
	s.Require().NoError(s.db.Model(&catalogm.RadioPlay{}).Where("episode_id = ?", ep.ID).Count(&stored).Error)
	s.Equal(int64(m+k), stored)
	s.Equal(m+k, s.reloadEpisode(ep.ID).PlayCount, "play_count still follows the attempted count")
}

// A backfill streams its counters onto the running row every
// backfillProgressWriteEvery episodes, so a poll mid-run sees the created
// counters beside the handled ones, and the close writes the final four. The
// window lists one episode already stored complete (bf-00: handled, not
// created, no plays attempted) and one playlist that carries the same play
// twice (bf-03: two attempted, one inserted); every other episode is new with
// one play. So every handled counter differs from its created counter both
// mid-run and at the close.
func (s *RadioSyncSuite) TestBackfill_RecordsCreatedCountersMidRunAndAtClose() {
	const every = backfillProgressWriteEvery
	s.Require().Greater(every, 3, "bf-03 must fall inside the first progress write")
	pollDuring := fmt.Sprintf("bf-%02d", every) // the episode after the first progress write
	const listed = every + 2

	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	showExt := "bf-count-show"
	show := s.seedActiveShow(st.ID, showExt, nil)
	now := time.Now()
	s.seedEpisodeFor(show.ID, "bf-00", "2026-06-01", catalogm.RadioPlaylistStateComplete, 0, nil, nil, now)

	episodes := make([]RadioEpisodeImport, listed)
	for i := range episodes {
		episodes[i] = RadioEpisodeImport{
			ExternalID:     fmt.Sprintf("bf-%02d", i),
			ShowExternalID: showExt,
			AirDate:        fmt.Sprintf("2026-06-%02d", i+1),
		}
	}

	var runID uint
	var midRun *runCounters
	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		return &mockPlaylistProvider{
			fetchNewEpisodesFn: func(string, time.Time, time.Time) ([]RadioEpisodeImport, error) {
				return episodes, nil
			},
			fetchPlaylistFn: func(ext string) ([]RadioPlayImport, error) {
				if ext == pollDuring {
					var run catalogm.RadioSyncRun
					s.Require().NoError(s.db.First(&run, runID).Error)
					s.Require().Equal(catalogm.RadioSyncRunStatusRunning, run.Status)
					c := countersOf(run)
					midRun = &c
				}
				if ext == "bf-03" {
					return append(numberedPlays(1, 1), numberedPlays(1, 1)...), nil
				}
				return numberedPlays(1, 1), nil
			},
		}, nil
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	ws := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	we := time.Date(2026, 6, 30, 0, 0, 0, 0, time.UTC)
	res, err := s.svc.RunStationSync(context.Background(), st.ID, RunStationSyncOpts{
		Mode: catalogm.RadioSyncRunTypeBackfill, Trigger: catalogm.RadioSyncRunTriggerManual,
		ShowID: &show.ID, WindowStart: &ws, WindowEnd: &we,
		OnRunOpened: func(id uint) { runID = id },
	})
	s.Require().NoError(err)
	s.Equal(catalogm.RadioSyncRunStatusSuccess, res.Status)

	// The first progress write follows episodes bf-00 .. bf-(every-1):
	// imported = every; created = every-1 (bf-00 was stored);
	// plays imported = (every-1 new episodes x 1) + 1 extra for bf-03 = every;
	// plays created = every-1.
	s.Require().NotNil(midRun, "%s's playlist fetch must have read the running row", pollDuring)
	s.Equal(runCounters{episodesImported: every, episodesCreated: every - 1, playsImported: every, playsCreated: every - 1}, *midRun)

	// At the close, the same breakdown over all listed episodes.
	s.Equal(runCounters{episodesImported: listed, episodesCreated: listed - 1, playsImported: listed, playsCreated: listed - 1},
		s.runCountersOf(res.RunID))
}
