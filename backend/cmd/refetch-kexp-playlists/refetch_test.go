package main

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/testutil"
)

// fakeKEXP is an in-process playlist provider: plays per broadcast id, a call
// count per broadcast, and broadcasts whose fetch fails.
type fakeKEXP struct {
	plays  map[string][]string
	failOn map[string]bool
	calls  map[string]int
}

func newFakeKEXP() *fakeKEXP {
	return &fakeKEXP{plays: map[string][]string{}, failOn: map[string]bool{}, calls: map[string]int{}}
}

func (f *fakeKEXP) DiscoverShows() ([]catalog.RadioShowImport, error) { return nil, nil }

func (f *fakeKEXP) FetchNewEpisodes(string, time.Time, time.Time) ([]catalog.RadioEpisodeImport, error) {
	return nil, nil
}

func (f *fakeKEXP) FetchPlaylist(broadcast string) ([]catalog.RadioPlayImport, error) {
	f.calls[broadcast]++
	if f.failOn[broadcast] {
		return nil, errors.New("fake KEXP: status 503")
	}
	out := make([]catalog.RadioPlayImport, 0, len(f.plays[broadcast]))
	for i, id := range f.plays[broadcast] {
		pid := id
		out = append(out, catalog.RadioPlayImport{Position: i, ProviderPlayID: &pid, ArtistName: "Artist " + id})
	}
	return out, nil
}

func (f *fakeKEXP) totalCalls() int {
	n := 0
	for _, c := range f.calls {
		n += c
	}
	return n
}

type RefetchKEXPPlaylistsSuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
}

func TestRefetchKEXPPlaylistsSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a Postgres container")
	}
	suite.Run(t, new(RefetchKEXPPlaylistsSuite))
}

func (s *RefetchKEXPPlaylistsSuite) SetupSuite() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
}

func (s *RefetchKEXPPlaylistsSuite) TearDownSuite() { s.testDB.Cleanup() }

// SetupTest empties the radio tables, including the stations the migrations
// seed, so each test sees only its own rows.
func (s *RefetchKEXPPlaylistsSuite) SetupTest() {
	for _, tbl := range []string{"radio_plays", "radio_episodes", "radio_shows", "radio_stations"} {
		s.Require().NoError(s.db.Exec("DELETE FROM " + tbl).Error)
	}
}

// scenario names the seeded episodes. now is the run's time; since is the
// window start.
type scenario struct {
	now, since time.Time
	// listed settled one minute after its end, inside the window: the one
	// episode the step re-fetches.
	listed uint
	// pastTail settled after its tail; beforeWindow settled before since;
	// nts is on another station; partial is not complete; tailRunning has a
	// tail that has not passed at now; noEnd has no ends_at.
	pastTail, beforeWindow, nts, partial, tailRunning, noEnd uint
}

func (s *RefetchKEXPPlaylistsSuite) station(name, source string) uint {
	src := source
	st := catalogm.RadioStation{Name: name, Slug: "test-" + strings.ToLower(name), BroadcastType: catalogm.BroadcastTypeInternet, PlaylistSource: &src}
	s.Require().NoError(s.db.Create(&st).Error)
	return st.ID
}

func (s *RefetchKEXPPlaylistsSuite) show(stationID uint, name string) uint {
	sh := catalogm.RadioShow{StationID: stationID, Name: name, Slug: strings.ReplaceAll(strings.ToLower(name), " ", "-")}
	s.Require().NoError(s.db.Create(&sh).Error)
	return sh.ID
}

// episode stores an episode with the given end, state and last fetch, holding
// the given plays (provider ids), with play_count equal to their number.
func (s *RefetchKEXPPlaylistsSuite) episode(showID uint, ext, state string, ends, fetchedAt *time.Time, plays ...string) uint {
	var starts *time.Time
	if ends != nil {
		st := ends.Add(-3 * time.Hour)
		starts = &st
	}
	e := catalogm.RadioEpisode{
		ShowID: showID, ExternalID: &ext, AirDate: "2026-12-21", StartsAt: starts, EndsAt: ends,
		PlaylistState: state, PlaylistFetchedAt: fetchedAt, PlayCount: len(plays),
	}
	s.Require().NoError(s.db.Create(&e).Error)
	for i, id := range plays {
		pid := id
		p := catalogm.RadioPlay{EpisodeID: e.ID, Position: i, ArtistName: "Artist " + id, ProviderPlayID: &pid, MatchState: catalogm.RadioPlayMatchStateUnmatched}
		s.Require().NoError(s.db.Create(&p).Error)
	}
	return e.ID
}

func at(t time.Time) *time.Time { return &t }

// seed stores the scenario and fills the fake: every broadcast serves its
// stored plays plus two KEXP filed later.
func (s *RefetchKEXPPlaylistsSuite) seed(fake *fakeKEXP) scenario {
	now := time.Now().UTC().Truncate(time.Microsecond)
	sc := scenario{now: now, since: now.Add(-24 * time.Hour)}
	kexp := s.station("KEXP", catalogm.PlaylistSourceKEXP)
	nts := s.station("NTS", catalogm.PlaylistSourceNTS)
	morning := s.show(kexp, "The Morning Show")
	ntsShow := s.show(nts, "NTS Breakfast")

	end := now.Add(-3 * time.Hour)
	complete := catalogm.RadioPlaylistStateComplete
	sc.listed = s.episode(morning, "68636", complete, at(end), at(end.Add(time.Minute)), "1", "2", "3")
	sc.pastTail = s.episode(morning, "68637", complete, at(end), at(end.Add(catalogm.RadioPlaylistSettleTail+time.Minute)), "11")
	sc.beforeWindow = s.episode(morning, "68638", complete, at(sc.since.Add(-time.Hour)), at(sc.since.Add(-time.Hour+time.Minute)), "21")
	sc.nts = s.episode(ntsShow, "68639", complete, at(end), at(end.Add(time.Minute)), "31")
	sc.partial = s.episode(morning, "68640", catalogm.RadioPlaylistStatePartial, at(end), at(end.Add(time.Minute)), "41")
	sc.tailRunning = s.episode(morning, "68641", complete, at(now.Add(-10*time.Minute)), at(now.Add(-9*time.Minute)), "51")
	sc.noEnd = s.episode(morning, "68642", complete, nil, at(end.Add(time.Minute)), "61")

	for broadcast, stored := range map[string][]string{
		"68636": {"1", "2", "3"}, "68637": {"11"}, "68638": {"21"}, "68639": {"31"},
		"68640": {"41"}, "68641": {"51"}, "68642": {"61"},
	} {
		fake.plays[broadcast] = append(append([]string{}, stored...), broadcast+"-late-1", broadcast+"-late-2")
	}
	return sc
}

// tableState is every episode's (state, play_count, playlist_fetched_at) and
// every play row, as text.
func (s *RefetchKEXPPlaylistsSuite) tableState() string {
	var episodes []struct {
		ID                uint
		PlaylistState     string
		PlayCount         int
		PlaylistFetchedAt *time.Time
	}
	s.Require().NoError(s.db.Raw(`SELECT id, playlist_state, play_count, playlist_fetched_at FROM radio_episodes ORDER BY id`).Scan(&episodes).Error)
	var plays []struct {
		ID        uint
		EpisodeID uint
		DedupKey  string
	}
	s.Require().NoError(s.db.Raw(`SELECT id, episode_id, dedup_key FROM radio_plays ORDER BY id`).Scan(&plays).Error)
	var b strings.Builder
	for _, e := range episodes {
		fetched := "nil"
		if e.PlaylistFetchedAt != nil {
			fetched = e.PlaylistFetchedAt.UTC().Format(time.RFC3339Nano)
		}
		fmt.Fprintf(&b, "episode %d %s %d %s\n", e.ID, e.PlaylistState, e.PlayCount, fetched)
	}
	for _, p := range plays {
		fmt.Fprintf(&b, "play %d %d %s\n", p.ID, p.EpisodeID, p.DedupKey)
	}
	return b.String()
}

func (s *RefetchKEXPPlaylistsSuite) playsOf(episodeID uint) int64 {
	var n int64
	s.Require().NoError(s.db.Model(&catalogm.RadioPlay{}).Where("episode_id = ?", episodeID).Count(&n).Error)
	return n
}

func (s *RefetchKEXPPlaylistsSuite) reload(id uint) catalogm.RadioEpisode {
	var e catalogm.RadioEpisode
	s.Require().NoError(s.db.First(&e, id).Error)
	return e
}

func (s *RefetchKEXPPlaylistsSuite) TestDryRunListsAndWritesNothing() {
	fake := newFakeKEXP()
	sc := s.seed(fake)
	before := s.tableState()

	var out bytes.Buffer
	s.Require().NoError(run(s.db, fake, options{since: sc.since}, sc.now, &out))

	s.Equal(before, s.tableState(), "a dry run writes nothing")
	s.Equal(0, fake.totalCalls(), "a dry run fetches nothing")
	s.Contains(out.String(), "Episodes listed: 1\n")
	s.Contains(out.String(), fmt.Sprintf("episode %d  broadcast 68636", sc.listed))
	tailRunning := s.reload(sc.tailRunning)
	s.Contains(out.String(), fmt.Sprintf("NOT LISTED YET: 1 episode(s) in the window settled inside a tail that has not ended. Run again at or after %s",
		tailRunning.EndsAt.Add(catalogm.RadioPlaylistSettleTail).UTC().Format(time.RFC3339)))
	s.Contains(out.String(), "re-run with --confirm --expect 1")
}

func (s *RefetchKEXPPlaylistsSuite) TestConfirmWithAWrongExpectFetchesNothing() {
	fake := newFakeKEXP()
	sc := s.seed(fake)
	before := s.tableState()

	var out bytes.Buffer
	err := run(s.db, fake, options{since: sc.since, confirm: true, expect: 2}, sc.now, &out)
	s.Require().Error(err)
	s.Contains(err.Error(), "--expect 2, but this run lists 1 episodes")
	s.Equal(before, s.tableState())
	s.Equal(0, fake.totalCalls())
}

// The listing's edges: settled before the end and settled exactly at --since
// are listed, a tail ending exactly at the run's time has passed, and a fetch
// exactly at the tail's end did not settle inside it.
func (s *RefetchKEXPPlaylistsSuite) TestListingEdges() {
	now := time.Now().UTC().Truncate(time.Microsecond)
	since := now.Add(-24 * time.Hour)
	show := s.show(s.station("KEXP", catalogm.PlaylistSourceKEXP), "The Morning Show")
	complete := catalogm.RadioPlaylistStateComplete
	tail := catalogm.RadioPlaylistSettleTail
	end := now.Add(-3 * time.Hour)
	beforeEnd := s.episode(show, "1", complete, at(end), at(end.Add(-time.Minute)), "a")
	atSince := s.episode(show, "2", complete, at(since.Add(-time.Minute)), at(since), "b")
	tailEndsNow := s.episode(show, "3", complete, at(now.Add(-tail)), at(now.Add(-tail+time.Minute)), "c")
	s.episode(show, "4", complete, at(end), at(end.Add(tail)), "d")
	s.episode(show, "5", complete, at(now.Add(-tail+time.Microsecond)), at(now.Add(-tail+time.Minute)), "e")
	s.episode(show, "6", complete, at(now.Add(-time.Minute)), at(now.Add(-30*time.Second)), "f")

	got, err := listCandidates(s.db, since, now, now)
	s.Require().NoError(err)
	ids := []uint{}
	for _, c := range got {
		ids = append(ids, c.EpisodeID)
	}
	s.ElementsMatch([]uint{beforeEnd, atSince, tailEndsNow}, ids)

	running, lastEnd, err := tailStillRunning(s.db, since, now, now)
	s.Require().NoError(err)
	s.Equal(2, running)
	s.Require().NotNil(lastEnd)
	s.True(lastEnd.Equal(now.Add(-time.Minute+tail)), "the instant the last running tail ends")
}

// A re-fetch that adds a play another episode on the station also holds says
// so, because that copy may be one cmd/dedup-kexp-plays removed.
func (s *RefetchKEXPPlaylistsSuite) TestAnAddedPlayHeldByAnotherEpisodeIsReported() {
	fake := newFakeKEXP()
	sc := s.seed(fake)
	listed := s.reload(sc.listed)
	other := s.episode(listed.ShowID, "68660", catalogm.RadioPlaylistStatePartial, listed.EndsAt, listed.PlaylistFetchedAt, "1", "68636-late-1")
	// The same KEXP id on another station's episode is not counted.
	ntsShow := s.reload(sc.nts).ShowID
	s.episode(ntsShow, "68661", catalogm.RadioPlaylistStatePartial, listed.EndsAt, listed.PlaylistFetchedAt, "68636-late-2")

	var out bytes.Buffer
	s.Require().NoError(run(s.db, fake, options{since: sc.since, confirm: true, expect: 1}, sc.now, &out))
	s.Equal(int64(5), s.playsOf(sc.listed))
	s.Equal(int64(2), s.playsOf(other))
	s.Contains(out.String(), "added 2  play_count 3 -> 5  also stored under another episode 2")
	s.Contains(out.String(), "Plays also stored under another episode on the station: 2\n")
	s.Contains(out.String(), "Run its plan step to review them")
}

func (s *RefetchKEXPPlaylistsSuite) TestConfirmAddsOnlyTheMissingPlaysAndASecondRunAddsNothing() {
	fake := newFakeKEXP()
	sc := s.seed(fake)
	untouched := []uint{sc.pastTail, sc.beforeWindow, sc.nts, sc.partial, sc.tailRunning, sc.noEnd}
	snapshot := map[uint]catalogm.RadioEpisode{}
	for _, id := range untouched {
		snapshot[id] = s.reload(id)
	}

	var out bytes.Buffer
	s.Require().NoError(run(s.db, fake, options{since: sc.since, confirm: true, expect: 1}, sc.now, &out))

	s.Equal(map[string]int{"68636": 1}, fake.calls, "only the listed episode is fetched, once")
	s.Equal(int64(5), s.playsOf(sc.listed), "the two late-filed plays are added beside the three stored")
	got := s.reload(sc.listed)
	s.Equal(5, got.PlayCount)
	s.Equal(catalogm.RadioPlaylistStateComplete, got.PlaylistState)
	s.Require().NotNil(got.PlaylistFetchedAt)
	s.True(got.PlaylistFetchedAt.Equal(sc.now), "the re-fetch is stamped with the run's time")
	s.Contains(out.String(), fmt.Sprintf("episode %d  broadcast 68636  fetched 5 plays, added 2  play_count 3 -> 5  also stored under another episode 0", sc.listed))
	s.NotContains(out.String(), "Run its plan step")
	s.Contains(out.String(), "Still stale until their own jobs next run")
	s.Contains(out.String(), "Plays added:                            2\n")

	for _, id := range untouched {
		after := s.reload(id)
		s.Equal(snapshot[id].PlayCount, after.PlayCount, "episode %d play_count", id)
		s.Equal(snapshot[id].PlaylistState, after.PlaylistState, "episode %d state", id)
		s.True(snapshot[id].PlaylistFetchedAt.Equal(*after.PlaylistFetchedAt), "episode %d playlist_fetched_at", id)
		s.Equal(int64(1), s.playsOf(id), "episode %d plays", id)
	}

	// A second run lists nothing, fetches nothing and adds nothing.
	before := s.tableState()
	out.Reset()
	s.Require().NoError(run(s.db, fake, options{since: sc.since, confirm: true, expect: 0}, sc.now.Add(time.Minute), &out))
	s.Equal(before, s.tableState(), "the second run writes nothing")
	s.Equal(map[string]int{"68636": 1}, fake.calls, "the second run fetches nothing")
	s.Contains(out.String(), "Episodes listed: 0\n")
	s.Contains(out.String(), "Plays added:                            0\n")

	// The import path itself adds nothing on a repeat fetch of the same answer.
	res, err := catalog.NewRadioService(s.db).ImportEpisodePlaylistWith(fake, got.ShowID, "68636")
	s.Require().NoError(err)
	s.Equal(5, res.PlaysImported)
	s.Equal(0, res.PlaysCreated, "a repeat fetch inserts nothing")
	s.Equal(int64(5), s.playsOf(sc.listed))
}

func (s *RefetchKEXPPlaylistsSuite) TestUntilBoundsTheWindow() {
	fake := newFakeKEXP()
	sc := s.seed(fake)
	settled := s.reload(sc.listed).PlaylistFetchedAt

	var out bytes.Buffer
	s.Require().NoError(run(s.db, fake, options{since: sc.since, until: *settled}, sc.now, &out))
	s.Contains(out.String(), "Episodes listed: 0\n", "--until is exclusive")

	out.Reset()
	s.Require().NoError(run(s.db, fake, options{since: sc.since, until: settled.Add(time.Microsecond)}, sc.now, &out))
	s.Contains(out.String(), "Episodes listed: 1\n")
}

func (s *RefetchKEXPPlaylistsSuite) TestAnEmptyAnswerLeavesTheEpisodeListed() {
	fake := newFakeKEXP()
	sc := s.seed(fake)
	fake.plays["68636"] = nil
	before := s.tableState()

	var out bytes.Buffer
	s.Require().NoError(run(s.db, fake, options{since: sc.since, confirm: true, expect: 1}, sc.now, &out))
	s.Equal(before, s.tableState(), "an empty answer adds no plays and stamps nothing")
	s.Contains(out.String(), "the answer held no storable plays")

	out.Reset()
	s.Require().NoError(run(s.db, fake, options{since: sc.since}, sc.now, &out))
	s.Contains(out.String(), "Episodes listed: 1\n", "the episode is listed for a later run")
}

// The listed episodes are fetched oldest settle first: 68636, then 68650, then
// 68651. The second fails.
func (s *RefetchKEXPPlaylistsSuite) TestAFailedFetchStopsTheRun() {
	fake := newFakeKEXP()
	sc := s.seed(fake)
	midday := s.show(s.station("KEXP2", catalogm.PlaylistSourceKEXP), "The Midday Show")
	end := sc.now.Add(-2 * time.Hour)
	second := s.episode(midday, "68650", catalogm.RadioPlaylistStateComplete, at(end), at(end.Add(time.Minute)), "71")
	third := s.episode(midday, "68651", catalogm.RadioPlaylistStateComplete, at(end.Add(10*time.Minute)), at(end.Add(11*time.Minute)), "81")
	fake.plays["68650"] = []string{"71", "72"}
	fake.plays["68651"] = []string{"81", "82"}
	fake.failOn["68650"] = true
	secondBefore := s.reload(second)

	var out bytes.Buffer
	err := run(s.db, fake, options{since: sc.since, confirm: true, expect: 3}, sc.now, &out)
	s.Require().Error(err)
	s.Contains(err.Error(), fmt.Sprintf("episode %d (broadcast 68650)", second))
	s.Contains(out.String(), "STOPPED")
	s.Contains(out.String(), "Episodes re-fetched:                    1\n")
	s.Contains(out.String(), "Plays added:                            2\n")
	s.NotContains(out.String(), "Still stale until", "a stopped run ends at the stop")
	s.Equal(map[string]int{"68636": 1, "68650": 1}, fake.calls, "nothing is fetched after a failure")

	s.Equal(int64(5), s.playsOf(sc.listed), "the episode before the failure is done")
	s.True(s.reload(sc.listed).PlaylistFetchedAt.Equal(sc.now))
	s.Equal(int64(1), s.playsOf(second))
	s.True(s.reload(second).PlaylistFetchedAt.Equal(*secondBefore.PlaylistFetchedAt), "the failed episode is not stamped")
	s.Equal(int64(1), s.playsOf(third))

	out.Reset()
	s.Require().NoError(run(s.db, fake, options{since: sc.since}, sc.now, &out))
	s.Contains(out.String(), "Episodes listed: 2\n", "the failed episode and the one after it are listed again")
	s.Contains(out.String(), "re-run with --confirm --expect 2")
}

func TestParseOptions(t *testing.T) {
	cases := []struct {
		name    string
		opts    options
		since   string
		until   string
		wantErr string
	}{
		{"no env", options{}, "2026-12-21T05:30:00Z", "", "--env is required"},
		{"no since", options{envFile: ".env.x"}, "", "", "--since is required"},
		{"bad since", options{envFile: ".env.x"}, "yesterday", "", "not an RFC 3339 time"},
		{"until before since", options{envFile: ".env.x"}, "2026-12-21T05:30:00Z", "2026-12-21T05:00:00Z", "is not after --since"},
		{"fake API on a dry run", options{envFile: ".env.x", expect: -1, kexpBaseURL: "http://127.0.0.1:9"}, "2026-12-21T05:30:00Z", "", "applies only with --confirm"},
		{"fake API off loopback", options{envFile: ".env.x", confirm: true, kexpBaseURL: "https://api.kexp.org"}, "2026-12-21T05:30:00Z", "", "must be a loopback IP address"},
		{"fake API by name", options{envFile: ".env.x", confirm: true, kexpBaseURL: "http://localhost:9"}, "2026-12-21T05:30:00Z", "", "must be a loopback IP address"},
		{"confirm without expect", options{envFile: ".env.x", confirm: true, expect: -1}, "2026-12-21T05:30:00Z", "", "--confirm needs --expect"},
		{"expect on a dry run", options{envFile: ".env.x", expect: 3}, "2026-12-21T05:30:00Z", "", "--expect applies only with --confirm"},
		{"dry run", options{envFile: ".env.x", expect: -1}, "2026-12-21T05:30:00Z", "", ""},
		{"bad until", options{envFile: ".env.x", expect: -1}, "2026-12-21T05:30:00Z", "tomorrow", "--until \"tomorrow\" is not an RFC 3339 time"},
		{"until equal to since", options{envFile: ".env.x", expect: -1}, "2026-12-21T05:30:00Z", "2026-12-21T05:30:00Z", "is not after --since"},
		{"fake API not http", options{envFile: ".env.x", confirm: true, kexpBaseURL: "ftp://127.0.0.1:9"}, "2026-12-21T05:30:00Z", "", "is not an http(s) URL"},
		{"fake API unparseable", options{envFile: ".env.x", confirm: true, kexpBaseURL: "http://[::1"}, "2026-12-21T05:30:00Z", "", "is not an http(s) URL"},
		{"fake API on IPv6 loopback", options{envFile: ".env.x", confirm: true, kexpBaseURL: "http://[::1]:9"}, "2026-12-21T05:30:00Z", "", ""},
		{"ok", options{envFile: ".env.x", confirm: true, expect: 4, kexpBaseURL: "http://127.0.0.1:9"}, "2026-12-21T05:30:00Z", "2026-12-22T00:00:00Z", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.opts
			err := parseOptions(&opts, tc.since, tc.until)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want one containing %q", err, tc.wantErr)
			}
		})
	}
}
