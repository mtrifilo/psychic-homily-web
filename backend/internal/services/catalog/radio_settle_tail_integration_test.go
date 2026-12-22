package catalog

import (
	"log/slog"
	"testing"
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// The settle tail can never be shorter than KEXP's fetch tail: a play KEXP files
// inside the fetch range must still be able to arrive before the playlist is final.
// kexpPlaylistFetchTail is defined as the settle tail, so this holds today; the test
// fails if that definition is replaced by a longer value of its own.
func TestPlaylistSettleTailCoversKEXPFetchTail(t *testing.T) {
	if catalogm.RadioPlaylistSettleTail < kexpPlaylistFetchTail {
		t.Errorf("RadioPlaylistSettleTail = %s is shorter than kexpPlaylistFetchTail = %s",
			catalogm.RadioPlaylistSettleTail, kexpPlaylistFetchTail)
	}
}

// End to end through the real backfill sweep on Postgres: a fetch one minute after
// the show ends stores its plays and leaves the playlist open; the provider then
// files two more plays under that broadcast; the first sweep past the settle tail
// stores them and settles the playlist complete; a further sweep fetches nothing.
//
// The sweep reads the wall clock, so "time passes" is played by moving the
// episode's air window earlier rather than the clock later.
func (s *RadioSyncSuite) TestBackfillSweep_LateFiledPlaysArriveBeforeThePlaylistIsFinal() {
	now := time.Now()
	start, end := now.Add(-3*time.Hour), now.Add(-time.Minute)
	airDate := now.Format("2006-01-02")
	showExt, epExt := "ext-settle-tail", "ep-settle-tail"

	st := s.seedBackfillStation()
	show := s.seedShowFor(st.ID, "Settle Tail Show", "settle-tail-show", showExt)
	ep := s.seedEpisodeFor(show.ID, epExt, airDate, catalogm.RadioPlaylistStatePending, 0, &start, &end, now)

	play := func(id string) RadioPlayImport {
		title := "Track " + id
		return RadioPlayImport{ProviderPlayID: &id, ArtistName: "Artist " + id, TrackTitle: &title}
	}
	filed := []RadioPlayImport{play("9001"), play("9002"), play("9003")}
	var fetchPlaylistCalls int
	s.svc.playlistProviderFactory = func(string) (RadioPlaylistProvider, error) {
		return &mockPlaylistProvider{
			fetchNewEpisodesFn: func(string, time.Time, time.Time) ([]RadioEpisodeImport, error) {
				return []RadioEpisodeImport{{
					ExternalID: epExt, ShowExternalID: showExt, AirDate: airDate,
					StartsAt: &start, EndsAt: &end,
				}}, nil
			},
			fetchPlaylistFn: func(string) ([]RadioPlayImport, error) {
				fetchPlaylistCalls++
				out := make([]RadioPlayImport, len(filed))
				for i, p := range filed {
					p.Position = i
					out[i] = p
				}
				return out, nil
			},
		}, nil
	}
	defer func() { s.svc.playlistProviderFactory = nil }()

	fetchSvc := &RadioFetchService{
		radioService:         s.svc,
		stopCh:               make(chan struct{}),
		logger:               slog.Default(),
		backfillInterval:     time.Hour,
		backfillLookbackDays: 7,
	}
	storedPlays := func() int64 {
		var n int64
		s.Require().NoError(s.db.Model(&catalogm.RadioPlay{}).Where("episode_id = ?", ep.ID).Count(&n).Error)
		return n
	}

	// One minute after the end: the plays are stored, the playlist stays open.
	fetchSvc.RunBackfillCycleNow()
	s.Require().Equal(1, fetchPlaylistCalls, "the sweep inside the tail fetches the episode once")
	got := s.reloadEpisode(ep.ID)
	s.Equal(catalogm.RadioPlaylistStatePartial, got.PlaylistState, "a fetch inside the tail is not the final playlist")
	s.Equal(catalogm.RadioEpisodeStatusAired, got.Status)
	s.Equal(0, got.PlaylistFetchAttempts, "a fetch that returned plays burns no attempt")
	s.Nil(got.PlaylistBackfillAttemptedAt, "no retry memo, so no cooldown delays the final fetch")
	s.Equal(3, got.PlayCount)
	s.Equal(int64(3), storedPlays())

	// Another sweep while still inside the tail holds the episode: no fetch loop.
	fetchSvc.RunBackfillCycleNow()
	s.Equal(1, fetchPlaylistCalls, "a partial playlist inside its tail is not fetched again")

	// KEXP files two more plays under the broadcast, and the tail passes.
	filed = append(filed, play("9004"), play("9005"))
	shift := -(catalogm.RadioPlaylistSettleTail + time.Minute)
	start, end = start.Add(shift), end.Add(shift)
	s.Require().NoError(s.db.Model(&catalogm.RadioEpisode{}).Where("id = ?", ep.ID).
		Updates(map[string]any{"starts_at": start, "ends_at": end}).Error)

	fetchSvc.RunBackfillCycleNow()
	s.Require().Equal(2, fetchPlaylistCalls, "the first sweep past the tail fetches the episode")
	got = s.reloadEpisode(ep.ID)
	s.Equal(catalogm.RadioPlaylistStateComplete, got.PlaylistState)
	s.Equal(catalogm.RadioEpisodeStatusArchived, got.Status)
	s.Equal(0, got.PlaylistFetchAttempts)
	s.NotNil(got.PlaylistBackfillAttemptedAt)
	s.Equal(5, got.PlayCount)
	s.Equal(int64(5), storedPlays(), "the two late-filed plays are stored once each, beside the first three")

	// Final: a further sweep fetches nothing.
	fetchSvc.RunBackfillCycleNow()
	s.Equal(2, fetchPlaylistCalls, "a complete playlist is never fetched again")
}
