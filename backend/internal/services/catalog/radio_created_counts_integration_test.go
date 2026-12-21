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

// A backfill streams its counters onto the running row every ten episodes, so a
// poll mid-run sees the created counters beside the handled ones, and the close
// writes the final four. The window lists one episode already stored complete
// (handled, not created) and one playlist that carries the same play twice
// (attempted twice, inserted once), so every handled counter differs from its
// created counter both mid-run and at the close.
func (s *RadioSyncSuite) TestBackfill_RecordsCreatedCountersMidRunAndAtClose() {
	st := s.seedStation(catalogm.PlaylistSourceKEXP)
	showExt := "bf-count-show"
	show := s.seedActiveShow(st.ID, showExt, nil)
	now := time.Now()
	s.seedEpisodeFor(show.ID, "bf-00", "2026-06-01", catalogm.RadioPlaylistStateComplete, 0, nil, nil, now)

	const listed = 12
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
				if ext == "bf-10" {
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

	// The progress write after the tenth episode (bf-00 stored, bf-01..bf-09 new,
	// bf-03 with its doubled play) is what a poll during bf-10's fetch reads.
	s.Require().NotNil(midRun, "bf-10's playlist fetch must have read the running row")
	s.Equal(runCounters{episodesImported: 10, episodesCreated: 9, playsImported: 10, playsCreated: 9}, *midRun)

	// bf-01..bf-11 are created; bf-03 attempts one play more than it inserts.
	s.Equal(runCounters{episodesImported: listed, episodesCreated: listed - 1, playsImported: listed, playsCreated: listed - 1},
		s.runCountersOf(res.RunID))
}
