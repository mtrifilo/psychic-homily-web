package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/testutil"
)

// kexpPlay is one trackplay the fake KEXP API serves.
type kexpPlay struct {
	id     int
	aired  string
	filing int
}

// fakeKEXPPlays are the plays the fake API serves, with the broadcast KEXP
// files each under. 3658007 aired after broadcast 66784 started and is filed
// under 66783.
var fakeKEXPPlays = []kexpPlay{
	{3658001, "2026-05-22T08:00:00-07:00", 66783},
	{3658004, "2026-05-22T09:48:23-07:00", 66783},
	{3658005, "2026-05-22T09:55:10-07:00", 66783},
	{3658007, "2026-05-22T10:00:40-07:00", 66783},
	{3658008, "2026-05-22T10:05:12-07:00", 66784},
	{3658009, "2026-05-22T10:09:06-07:00", 66784},
}

// failingBroadcast answers every request with a server error.
const failingBroadcast = "66790"

var fakeBroadcastStarts = map[string]string{
	"66782": "2026-05-22T04:00:00-07:00",
	"66783": "2026-05-22T07:01:46-07:00",
	"66784": "2026-05-22T10:00:06-07:00",
}

// newFakeKEXP serves broadcast details without end_time and the plays whose
// air time falls in the requested range. requests counts every request.
func newFakeKEXP(t *testing.T, requests *int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v2/shows/", func(w http.ResponseWriter, r *http.Request) {
		*requests++
		id := strings.Trim(strings.TrimPrefix(r.URL.Path, "/v2/shows/"), "/")
		if id == failingBroadcast {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		start, ok := fakeBroadcastStarts[id]
		if !ok {
			http.NotFound(w, r)
			return
		}
		numericID, _ := strconv.Atoi(id)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": numericID, "start_time": start})
	})
	mux.HandleFunc("/v2/plays/", func(w http.ResponseWriter, r *http.Request) {
		*requests++
		after, errA := time.Parse(time.RFC3339, r.URL.Query().Get("airdate_after"))
		before, errB := time.Parse(time.RFC3339, r.URL.Query().Get("airdate_before"))
		if errA != nil || errB != nil {
			http.Error(w, "range required", http.StatusBadRequest)
			return
		}
		results := []map[string]any{}
		for _, p := range fakeKEXPPlays {
			aired, _ := time.Parse(time.RFC3339, p.aired)
			if !aired.Before(after) && aired.Before(before) {
				results = append(results, map[string]any{
					"id": p.id, "play_type": "trackplay", "airdate": p.aired, "show": p.filing,
					"artist": fmt.Sprintf("Artist %d", p.id), "song": "Song",
				})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"next": nil, "results": results})
	})
	return httptest.NewServer(mux)
}

type DedupKEXPPlaysSuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
}

func TestDedupKEXPPlaysSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a Postgres container")
	}
	suite.Run(t, new(DedupKEXPPlaysSuite))
}

func (s *DedupKEXPPlaysSuite) SetupSuite() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
}

func (s *DedupKEXPPlaysSuite) TearDownSuite() { s.testDB.Cleanup() }

// SetupTest empties the radio tables, including the stations the migrations
// seed, so each test sees only its own rows.
func (s *DedupKEXPPlaysSuite) SetupTest() {
	for _, tbl := range []string{"radio_plays", "radio_episodes", "radio_shows", "radio_stations", "artists"} {
		s.Require().NoError(s.db.Exec("DELETE FROM " + tbl).Error)
	}
}

// seeded names the rows of the scenario every test starts from.
type seeded struct {
	early, morning, midday, afternoon, ntsEpisode, ntsEpisode2 uint
	artistX, artistY                                           uint
	// rows maps "<play id>@<episode>" to the row id.
	rows map[string]uint
	// nts and ntsCopy store one NTS play id under two NTS episodes.
	nts, ntsCopy uint
}

func (s *DedupKEXPPlaysSuite) mustTime(v string) *time.Time {
	t, err := time.Parse(time.RFC3339, v)
	s.Require().NoError(err)
	return &t
}

// seed stores, on a KEXP station: P1 3658007 in morning and midday (filed
// under morning, the clock says midday); P2 3658008 in morning and midday
// (filed under midday); P3 3658009 in early, morning and midday; P4 3658005 in
// morning (no match) and midday (artist X, a MusicBrainz recording id); P5
// 3658004 with artist X in morning and artist Y in midday (a conflict); P6
// 3658001 once; P7 3658031 in early and morning, served by no broadcast; P8
// 3658020 in midday and afternoon, whose fetch fails; plays with no or a blank
// provider id twice. On an NTS station: provider id 3658007 under two
// episodes, which is out of scope.
func (s *DedupKEXPPlaysSuite) seed() seeded {
	sd := seeded{rows: map[string]uint{}}
	kexp := s.station("KEXP", catalogm.PlaylistSourceKEXP)
	nts := s.station("NTS", catalogm.PlaylistSourceNTS)
	sd.early = s.episode(s.show(kexp, "Early Show"), "66782", "2026-05-22T04:00:00-07:00")
	sd.morning = s.episode(s.show(kexp, "The Morning Show"), "66783", "2026-05-22T07:01:46-07:00")
	sd.midday = s.episode(s.show(kexp, "The Midday Show"), "66784", "2026-05-22T10:00:06-07:00")
	sd.afternoon = s.episode(s.show(kexp, "The Afternoon Show"), failingBroadcast, "2026-05-22T14:00:00-07:00")
	sd.ntsEpisode = s.episode(s.show(nts, "NTS Breakfast"), "nts-1", "2026-05-22T10:00:00-07:00")
	sd.ntsEpisode2 = s.episode(s.show(nts, "NTS Lunch"), "nts-2", "2026-05-22T12:00:00-07:00")
	sd.artistX = s.artist("Artist X")
	sd.artistY = s.artist("Artist Y")

	type copySpec struct {
		pid      string
		episode  uint
		aired    string
		artistID uint
		mbRec    string
	}
	specs := []copySpec{
		{"3658007", sd.morning, "2026-05-22T10:00:40-07:00", 0, ""},
		{"3658007", sd.midday, "2026-05-22T10:00:40-07:00", 0, ""},
		{"3658008", sd.morning, "2026-05-22T10:05:12-07:00", 0, ""},
		{"3658008", sd.midday, "2026-05-22T10:05:12-07:00", 0, ""},
		{"3658009", sd.early, "2026-05-22T10:09:06-07:00", 0, ""},
		{"3658009", sd.morning, "2026-05-22T10:09:06-07:00", 0, ""},
		{"3658009", sd.midday, "2026-05-22T10:09:06-07:00", 0, ""},
		{"3658005", sd.morning, "2026-05-22T09:55:10-07:00", 0, ""},
		{"3658005", sd.midday, "2026-05-22T09:55:10-07:00", sd.artistX, "rec-5"},
		{"3658004", sd.morning, "2026-05-22T09:48:23-07:00", sd.artistX, ""},
		{"3658004", sd.midday, "2026-05-22T09:48:23-07:00", sd.artistY, ""},
		{"3658001", sd.morning, "2026-05-22T08:00:00-07:00", 0, ""},
		{"3658031", sd.early, "2026-05-22T07:30:00-07:00", 0, ""},
		{"3658031", sd.morning, "2026-05-22T07:30:00-07:00", 0, ""},
		{"3658020", sd.midday, "2026-05-22T14:10:00-07:00", 0, ""},
		{"3658020", sd.afternoon, "2026-05-22T14:10:00-07:00", 0, ""},
	}
	for i, c := range specs {
		play := catalogm.RadioPlay{
			EpisodeID: c.episode, Position: i, ArtistName: "Artist " + c.pid,
			ProviderPlayID: &c.pid, AirTimestamp: s.mustTime(c.aired), MatchState: catalogm.RadioPlayMatchStateUnmatched,
		}
		if c.artistID != 0 {
			id := c.artistID
			play.ArtistID, play.MatchState = &id, catalogm.RadioPlayMatchStateMatched
		}
		if c.mbRec != "" {
			rec := c.mbRec
			play.MusicBrainzRecordingID = &rec
		}
		s.Require().NoError(s.db.Create(&play).Error)
		sd.rows[fmt.Sprintf("%s@%d", c.pid, c.episode)] = play.ID
	}
	for _, ep := range []uint{sd.morning, sd.midday} {
		s.Require().NoError(s.db.Create(&catalogm.RadioPlay{EpisodeID: ep, Position: 90, ArtistName: "Station ID", MatchState: "unmatched"}).Error)
		blankID := ""
		s.Require().NoError(s.db.Create(&catalogm.RadioPlay{EpisodeID: ep, Position: 91, ArtistName: "Blank id", ProviderPlayID: &blankID, MatchState: "unmatched"}).Error)
	}
	ntsPID := "3658007"
	ntsPlay := catalogm.RadioPlay{EpisodeID: sd.ntsEpisode, ArtistName: "Artist 3658007", ProviderPlayID: &ntsPID, MatchState: "unmatched"}
	s.Require().NoError(s.db.Create(&ntsPlay).Error)
	sd.nts = ntsPlay.ID
	ntsCopy := catalogm.RadioPlay{EpisodeID: sd.ntsEpisode2, ArtistName: "Artist 3658007", ProviderPlayID: &ntsPID, MatchState: "unmatched"}
	s.Require().NoError(s.db.Create(&ntsCopy).Error)
	sd.ntsCopy = ntsCopy.ID
	// Stale counts, so the reconcile after apply is visible.
	s.Require().NoError(s.db.Exec("UPDATE radio_episodes SET play_count = 99").Error)
	return sd
}

func (s *DedupKEXPPlaysSuite) station(name, source string) uint {
	src := source
	st := catalogm.RadioStation{Name: name, Slug: "test-" + strings.ToLower(name), BroadcastType: catalogm.BroadcastTypeInternet, PlaylistSource: &src}
	s.Require().NoError(s.db.Create(&st).Error)
	return st.ID
}

func (s *DedupKEXPPlaysSuite) show(stationID uint, name string) uint {
	sh := catalogm.RadioShow{StationID: stationID, Name: name, Slug: strings.ReplaceAll(strings.ToLower(name), " ", "-")}
	s.Require().NoError(s.db.Create(&sh).Error)
	return sh.ID
}

func (s *DedupKEXPPlaysSuite) episode(showID uint, ext, start string) uint {
	e := catalogm.RadioEpisode{ShowID: showID, ExternalID: &ext, AirDate: "2026-05-22", StartsAt: s.mustTime(start), PlaylistState: "complete"}
	s.Require().NoError(s.db.Create(&e).Error)
	return e.ID
}

func (s *DedupKEXPPlaysSuite) artist(name string) uint {
	slug := strings.ReplaceAll(strings.ToLower(name), " ", "-")
	a := catalogm.Artist{Name: name, Slug: &slug}
	s.Require().NoError(s.db.Create(&a).Error)
	return a.ID
}

// tableState maps every radio_plays row id to
// "<episode>|<provider id>|<dedup_key>|<artist>|<match_state>|<mb recording>|<position>|<release>|<label>|<release source>|<fill columns...>".
func (s *DedupKEXPPlaysSuite) tableState() map[uint]string {
	var rows []struct {
		ID                uint
		EpisodeID         uint
		ProviderPlayID    *string
		DedupKey          string
		ArtistID          *uint
		MatchState        string
		Position          int
		ReleaseID         *uint
		LabelID           *uint
		ReleaseLinkSource *string
		Fill              fillValues `gorm:"embedded"`
	}
	s.Require().NoError(s.db.Raw(`SELECT p.id, p.episode_id, p.provider_play_id, p.dedup_key, p.artist_id, p.match_state,
		p.position, p.release_id, p.label_id, p.release_link_source, ` + fillColumnsSQL + ` FROM radio_plays p`).Scan(&rows).Error)
	id := func(v *uint) string {
		if v == nil {
			return "-"
		}
		return fmt.Sprint(*v)
	}
	out := map[uint]string{}
	for _, r := range rows {
		fields := []string{fmt.Sprint(r.EpisodeID), shared.DerefOrEmpty(r.ProviderPlayID), r.DedupKey, id(r.ArtistID), r.MatchState,
			shared.DerefOrEmpty(r.Fill.MusicbrainzRecordingID), fmt.Sprint(r.Position), id(r.ReleaseID), id(r.LabelID), shared.DerefOrEmpty(r.ReleaseLinkSource)}
		for _, col := range fillColumns {
			fields = append(fields, shared.DerefOrEmpty(r.Fill.get(col)))
		}
		out[r.ID] = strings.Join(fields, "|")
	}
	return out
}

// withStateFields returns a tableState value with the fields at the given
// indexes replaced.
func withStateFields(state string, replace map[int]string) string {
	fields := strings.Split(state, "|")
	for i, v := range replace {
		fields[i] = v
	}
	return strings.Join(fields, "|")
}

// plan runs the plan step against the fake API and returns the plan file.
func (s *DedupKEXPPlaysSuite) plan(dir string) (string, *planFile, string) {
	requests := 0
	server := newFakeKEXP(s.T(), &requests)
	defer server.Close()
	provider := catalog.NewKEXPProviderWithClient(server.Client(), server.URL)
	defer provider.Close()

	planPath := filepath.Join(dir, "plan.json")
	var out bytes.Buffer
	opts := options{outPath: planPath, cacheDir: filepath.Join(dir, "cache"), kexpBaseURL: server.URL, batchSize: defaultBatchSize}
	s.Require().NoError(runPlan(s.db, provider, nil, opts, "test db", &out))
	plan, err := readPlanFile(planPath)
	s.Require().NoError(err)
	return planPath, plan, out.String()
}

func (s *DedupKEXPPlaysSuite) apply(planPath string) (string, error) {
	var out bytes.Buffer
	err := runApply(s.db, options{confirm: true, planPath: planPath, batchSize: defaultBatchSize, applyFakeSourcedPlan: true}, "test db", &out)
	return out.String(), err
}

func (s *DedupKEXPPlaysSuite) TestApply_RefusesAPlanFromAFakeKEXPAPI() {
	s.seed()
	planPath, plan, planOut := s.plan(s.T().TempDir())
	s.NotEqual(realKEXPSource, plan.KEXPSource)
	s.Contains(planOut, "KEXP API: "+plan.KEXPSource)
	before := s.tableState()

	var out bytes.Buffer
	err := runApply(s.db, options{confirm: true, planPath: planPath, batchSize: defaultBatchSize}, "test db", &out)
	s.Require().Error(err)
	s.Contains(err.Error(), "not from KEXP's API")
	s.Equal(before, s.tableState())
}

func (s *DedupKEXPPlaysSuite) TestPlanAndApply_PrintTheSameSHA256() {
	s.seed()
	planPath, _, planOut := s.plan(s.T().TempDir())
	sum, err := fileSHA256(planPath)
	s.Require().NoError(err)
	s.Contains(planOut, "(sha256 "+sum+")")
	out, err := s.apply(planPath)
	s.Require().NoError(err, out)
	s.Contains(out, "(sha256 "+sum+")")
}

func (s *DedupKEXPPlaysSuite) TestApply_RefusesAPlanMadeAgainstAnotherDatabase() {
	s.seed()
	planPath, _, _ := s.plan(s.T().TempDir())
	before := s.tableState()

	var out bytes.Buffer
	err := runApply(s.db, options{confirm: true, planPath: planPath, batchSize: defaultBatchSize}, "production (cluster 1)", &out)
	s.Require().Error(err)
	s.Contains(err.Error(), "make a new plan against this database")
	s.Equal(before, s.tableState())
}

func (s *DedupKEXPPlaysSuite) TestDatabaseIdentity() {
	id, err := databaseIdentity(s.db)
	s.Require().NoError(err)
	s.Regexp(`^test_db_[0-9]+ \(oid [0-9]+, cluster [0-9]+\)$`, id, "the test role may read the cluster's system identifier")
	again, err := databaseIdentity(s.db)
	s.Require().NoError(err)
	s.Equal(id, again)
}

func (s *DedupKEXPPlaysSuite) TestApply_ReconcilesCountsAfterAPartialRun() {
	s.seed()
	dir := s.T().TempDir()
	_, plan, _ := s.plan(dir)
	var moving plannedPlay
	var rest []plannedPlay
	for _, p := range plan.Plays {
		if p.KeptRowUpdate != nil {
			moving = p
		} else {
			rest = append(rest, p)
		}
	}
	plan.Plays = append(rest, moving)
	reordered := filepath.Join(dir, "reordered.json")
	s.Require().NoError(writePlanFile(reordered, *plan))
	// The last play's kept-row update is an UPDATE of radio_plays; refusing it
	// fails the last batch after the other four commit.
	testutil.FailUpdates(s.T(), s.db, "radio_plays")

	var out bytes.Buffer
	err := runApply(s.db, options{confirm: true, planPath: reordered, batchSize: 1, applyFakeSourcedPlan: true}, "test db", &out)
	s.Require().Error(err)
	s.Contains(err.Error(), testutil.FailedUpdateMessage)
	s.Contains(out.String(), "Batches committed:                            4")
	s.Contains(out.String(), "Episode play counts reconciled:")

	var earlyCount int
	s.Require().NoError(s.db.Raw("SELECT play_count FROM radio_episodes WHERE external_id = '66782'").Scan(&earlyCount).Error)
	s.Zero(earlyCount, "the committed batches emptied the early episode and its count follows")
}

func removedRows(plan *planFile) map[uint]bool {
	out := map[uint]bool{}
	for _, p := range plan.Plays {
		for _, r := range p.Removed {
			out[r.RowID] = true
		}
	}
	return out
}

func (s *DedupKEXPPlaysSuite) TestPlanThenApplyThenApplyAgain() {
	sd := s.seed()
	before := s.tableState()

	recorder := testutil.NewSQLRecorder()
	realDB := s.db
	s.db = realDB.Session(&gorm.Session{Logger: recorder})
	planPath, plan, planOut := s.plan(s.T().TempDir())
	s.db = realDB
	for _, stmt := range recorder.Statements() {
		upper := strings.ToUpper(strings.TrimSpace(stmt))
		s.False(strings.HasPrefix(upper, "INSERT") || strings.HasPrefix(upper, "UPDATE") || strings.HasPrefix(upper, "DELETE"), "the plan step writes nothing: %s", stmt)
	}
	s.Equal(before, s.tableState(), "the plan step changes no row")

	sum := plan.Summary
	s.Equal(15, sum.RowsInScope)
	s.Equal(7, sum.DistinctPlays)
	s.Equal(6, sum.RowsToRemove)
	s.Equal(5, sum.RowsKept)
	s.Equal(4, sum.RowsLeftAlone)
	s.Equal(4, sum.PlaysByFiling)
	s.Equal(1, sum.PlaysByClock)
	s.Equal(0, sum.PlaysByTieBreak)
	s.Equal(map[string]int{causeHolderAnsweredEmpty: 1}, sum.ClockCauses)
	s.Equal(1, sum.FilingClockDisagree, "3658007 is filed under the morning show; the clock says midday")
	s.Equal(moveCounts{PlaysWithMove: 1, Artist: 1, KeptRowsWithFill: 1, KeptRowsWithMBIDFill: 1, Fills: map[string]int{mbColumnRecording: 1}}, sum.Moves)
	s.Contains(planOut, "kept rows with a MusicBrainz id filled:     1")
	s.Equal(1, sum.PlaysWithMBIDsDiffer)
	s.Equal(1, sum.Conflicts)
	s.Equal(map[string]int{"artist_id": 1}, sum.ConflictsByColumn)
	s.Equal(1, sum.Undecided)
	s.Equal(map[string]int{undecidedHolderFetchFailed: 1}, sum.UndecidedByReason)
	s.Equal(3, sum.EpisodesLosingPlays)
	s.Require().Len(sum.EpisodesLeftEmpty, 1)
	s.Equal(emptyEpisode{EpisodeID: sd.early, ExternalID: "66782", ShowName: "Early Show", AirDate: "2026-05-22",
		StartsAt: sum.EpisodesLeftEmpty[0].StartsAt, PlaysBefore: 2}, sum.EpisodesLeftEmpty[0])
	s.Equal(fetchStats{Fetched: 4, Failed: 1}, sum.Fetch)
	for _, p := range plan.Plays {
		s.NotEqual(sd.ntsEpisode, p.Kept.EpisodeID, "another station's play is out of scope")
		s.NotEqual(sd.ntsEpisode2, p.Kept.EpisodeID, "another station's play is out of scope")
	}
	for _, c := range plan.Conflicts {
		for _, r := range c.Rows {
			s.NotContains([]uint{sd.nts, sd.ntsCopy}, r.RowID)
		}
	}
	for _, u := range plan.Undecided {
		for _, r := range u.Rows {
			s.NotContains([]uint{sd.nts, sd.ntsCopy}, r.RowID)
		}
	}
	s.Contains(planOut, "Episodes left with no plays:                  1")
	s.Contains(planOut, filingLabel+": 4")
	s.Contains(planOut, filingLegend)
	s.Contains(filingLegend, "five hours after the start", "the legend states the provider's fallback window")

	wantRemoved := map[uint]bool{
		sd.rows[fmt.Sprintf("3658007@%d", sd.midday)]:  true,
		sd.rows[fmt.Sprintf("3658008@%d", sd.morning)]: true,
		sd.rows[fmt.Sprintf("3658009@%d", sd.early)]:   true,
		sd.rows[fmt.Sprintf("3658009@%d", sd.morning)]: true,
		sd.rows[fmt.Sprintf("3658005@%d", sd.midday)]:  true,
		sd.rows[fmt.Sprintf("3658031@%d", sd.early)]:   true,
	}
	s.Equal(wantRemoved, removedRows(plan))

	applyOut, err := s.apply(planPath)
	s.Require().NoError(err, applyOut)
	after := s.tableState()
	for id := range before {
		if wantRemoved[id] {
			s.NotContains(after, id, "row %d is removed", id)
			continue
		}
		s.Contains(after, id, "row %d is kept", id)
	}
	keptP4 := sd.rows[fmt.Sprintf("3658005@%d", sd.morning)]
	s.Require().True(strings.HasPrefix(before[keptP4], fmt.Sprintf("%d|3658005|3658005|-|unmatched||", sd.morning)), before[keptP4])
	s.Equal(withStateFields(before[keptP4], map[int]string{3: fmt.Sprint(sd.artistX), 4: "matched", 5: "rec-5", 10: "rec-5"}), after[keptP4],
		"the kept row takes the removed copy's artist with its match_state and the empty MusicBrainz id, and nothing else changes")
	for id, state := range after {
		if id == keptP4 {
			continue
		}
		s.Equal(before[id], state, "row %d is unchanged, dedup_key included", id)
	}
	s.Contains(after, sd.nts, "another station's row is never touched")
	s.Contains(after, sd.ntsCopy, "another station's doubled play is never touched")

	var counts []struct {
		ID        uint
		PlayCount int
	}
	s.Require().NoError(s.db.Raw("SELECT id, play_count FROM radio_episodes").Scan(&counts).Error)
	got := map[uint]int{}
	for _, c := range counts {
		got[c.ID] = c.PlayCount
	}
	s.Equal(map[uint]int{sd.early: 0, sd.morning: 7, sd.midday: 6, sd.afternoon: 1, sd.ntsEpisode: 1, sd.ntsEpisode2: 1}, got)
	s.Contains(applyOut, "Rows removed:                                 6")
	s.Contains(applyOut, "from KEXP API "+plan.KEXPSource)
	s.Contains(applyOut, "radio_tracks")

	again, err := s.apply(planPath)
	s.Require().NoError(err, again)
	s.Equal(after, s.tableState(), "applying the same plan again removes nothing")
	s.Contains(again, "Rows removed:                                 0")
	s.Contains(again, "Rows skipped, already gone:                   6")
	s.Contains(again, "Plays whose kept row passed its checks:       5")
	s.Contains(again, "Plays skipped, kept row gained another link:  0", "a move whose source row is gone is moot, not a change")
}

// Two plays both kept under the morning show by KEXP's filing: 3658001's
// removed copy carries a release marked admin and a label the kept row lacks,
// and 3658004's kept row links the same release as its removed copy, which is
// marked admin. Apply moves the release with its source and the label, and
// marks the shared release admin on the kept row.
func (s *DedupKEXPPlaysSuite) TestPlanThenApply_ReleaseLabelAndAdminMarkMove() {
	kexp := s.station("KEXP", catalogm.PlaylistSourceKEXP)
	morning := s.episode(s.show(kexp, "The Morning Show"), "66783", "2026-05-22T07:01:46-07:00")
	midday := s.episode(s.show(kexp, "The Midday Show"), "66784", "2026-05-22T10:00:06-07:00")
	releaseSlug, labelSlug := "test-release", "test-label"
	release := catalogm.Release{Title: "Test Release", Slug: &releaseSlug}
	s.Require().NoError(s.db.Create(&release).Error)
	label := catalogm.Label{Name: "Test Label", Slug: &labelSlug}
	s.Require().NoError(s.db.Create(&label).Error)

	admin, matcher := catalogm.RadioPlayReleaseLinkSourceAdmin, catalogm.RadioPlayReleaseLinkSourceMatcher
	insert := func(pid string, episode uint, aired string, releaseID, labelID *uint, source *string) uint {
		p := pid
		play := catalogm.RadioPlay{EpisodeID: episode, ArtistName: "A", ProviderPlayID: &p, AirTimestamp: s.mustTime(aired),
			MatchState: "unmatched", ReleaseID: releaseID, LabelID: labelID, ReleaseLinkSource: source}
		s.Require().NoError(s.db.Create(&play).Error)
		return play.ID
	}
	movedKept := insert("3658001", morning, "2026-05-22T08:00:00-07:00", nil, nil, nil)
	insert("3658001", midday, "2026-05-22T08:00:00-07:00", &release.ID, &label.ID, &admin)
	markedKept := insert("3658004", morning, "2026-05-22T09:48:23-07:00", &release.ID, nil, &matcher)
	insert("3658004", midday, "2026-05-22T09:48:23-07:00", &release.ID, nil, &admin)

	planPath, plan, _ := s.plan(s.T().TempDir())
	s.Equal(moveCounts{PlaysWithMove: 2, Release: 1, Label: 1, AdminSource: 1, Fills: map[string]int{}}, plan.Summary.Moves)
	out, err := s.apply(planPath)
	s.Require().NoError(err, out)

	var rows []struct {
		ID                uint
		ReleaseID         *uint
		LabelID           *uint
		ReleaseLinkSource *string
	}
	s.Require().NoError(s.db.Raw("SELECT id, release_id, label_id, release_link_source FROM radio_plays ORDER BY id").Scan(&rows).Error)
	s.Require().Len(rows, 2, "each play keeps one row")
	s.Equal(movedKept, rows[0].ID)
	s.Equal(&release.ID, rows[0].ReleaseID)
	s.Equal(&label.ID, rows[0].LabelID)
	s.Equal(&admin, rows[0].ReleaseLinkSource, "the release moves with its admin source")
	s.Equal(markedKept, rows[1].ID)
	s.Equal(&admin, rows[1].ReleaseLinkSource, "the shared release is marked admin on the kept row")
}

// 3658009 is filed under the midday show and stored under the early, morning
// and midday shows. The kept midday row has an album and nothing else; the
// early copy, created first, has a DJ comment and a release year; the morning
// copy, created last, has another DJ comment, another album and a label name.
// 3658008 is also stored under an episode that started an hour ago.
func (s *DedupKEXPPlaysSuite) TestPlanThenApply_FillsRawFieldsFromTheNewestCopy() {
	kexp := s.station("KEXP", catalogm.PlaylistSourceKEXP)
	early := s.episode(s.show(kexp, "Early Show"), "66782", "2026-05-22T04:00:00-07:00")
	morning := s.episode(s.show(kexp, "The Morning Show"), "66783", "2026-05-22T07:01:46-07:00")
	midday := s.episode(s.show(kexp, "The Midday Show"), "66784", "2026-05-22T10:00:06-07:00")
	recent := s.episode(s.show(kexp, "The Late Show"), "66799", time.Now().Add(-time.Hour).Format(time.RFC3339))

	insert := func(pid string, episode uint, created string, fill func(*catalogm.RadioPlay)) uint {
		p := pid
		play := catalogm.RadioPlay{EpisodeID: episode, ArtistName: "A", ProviderPlayID: &p,
			AirTimestamp: s.mustTime("2026-05-22T10:09:06-07:00"), MatchState: "unmatched"}
		fill(&play)
		s.Require().NoError(s.db.Create(&play).Error)
		s.Require().NoError(s.db.Exec("UPDATE radio_plays SET created_at = ? WHERE id = ?", s.mustTime(created), play.ID).Error)
		return play.ID
	}
	str := func(v string) *string { return &v }
	year := 1990
	kept := insert("3658009", midday, "2026-05-22T12:00:00Z", func(p *catalogm.RadioPlay) { p.AlbumTitle = str("Kept Album") })
	insert("3658009", early, "2026-05-22T11:00:00Z", func(p *catalogm.RadioPlay) {
		p.DJComment, p.ReleaseYear = str("old comment"), &year
	})
	insert("3658009", morning, "2026-05-22T13:00:00Z", func(p *catalogm.RadioPlay) {
		p.DJComment, p.AlbumTitle, p.LabelName = str("new comment"), str("Other Album"), str("Some Label")
	})
	insert("3658008", morning, "2026-05-22T12:00:00Z", func(*catalogm.RadioPlay) {})
	insert("3658008", recent, "2026-05-22T12:00:00Z", func(*catalogm.RadioPlay) {})

	planPath, plan, _ := s.plan(s.T().TempDir())
	sum := plan.Summary
	s.Equal(fetchStats{Fetched: 3}, sum.Fetch, "the recent episode is not fetched")
	s.Equal(map[string]int{undecidedTooRecent: 1}, sum.UndecidedByReason)
	s.Equal(map[string]int{rawColumnDJComment: 1, rawColumnReleaseYear: 1, rawColumnLabelName: 1}, sum.Moves.Fills)
	s.Equal(map[string]int{rawColumnDJComment: 1}, sum.FilledFromNewest)
	s.Equal(map[string]int{rawColumnAlbumTitle: 1}, sum.KeptValueStays)
	s.Equal(2, sum.RowsToRemove)

	out, err := s.apply(planPath)
	s.Require().NoError(err, out)
	s.Contains(out, "Rows removed:                                 2")
	s.Contains(out, "Rows skipped, would lose a value:             0", "the fills agree with the removal guard")

	var row struct {
		DJComment   *string
		AlbumTitle  *string
		LabelName   *string
		ReleaseYear *int
	}
	s.Require().NoError(s.db.Raw("SELECT dj_comment, album_title, label_name, release_year FROM radio_plays WHERE id = ?", kept).Scan(&row).Error)
	s.Equal("new comment", shared.DerefOrEmpty(row.DJComment), "the newest copy supplies a value the copies disagree on")
	s.Equal("Kept Album", shared.DerefOrEmpty(row.AlbumTitle), "a kept value is never overwritten")
	s.Equal("Some Label", shared.DerefOrEmpty(row.LabelName))
	s.Require().NotNil(row.ReleaseYear)
	s.Equal(1990, *row.ReleaseYear)

	var remaining int64
	s.Require().NoError(s.db.Raw("SELECT COUNT(*) FROM radio_plays WHERE provider_play_id = '3658008'").Scan(&remaining).Error)
	s.Equal(int64(2), remaining, "a play with a holder that started too recently is left alone")
}

func (s *DedupKEXPPlaysSuite) TestPlan_RefusesAnExistingPlanFileAndResumesFromTheCache() {
	s.seed()
	dir := s.T().TempDir()
	cacheDir := filepath.Join(dir, "cache")
	requests := 0
	// The three runs share one fake API, so its base URL, which names the
	// cache entries' source, stays the same.
	server := newFakeKEXP(s.T(), &requests)
	defer server.Close()
	run := func(planPath string) (*countingTransport, error) {
		counter := &countingTransport{base: http.DefaultTransport}
		provider, err := newProvider(server.URL, counter)
		s.Require().NoError(err)
		defer provider.Close()
		var out bytes.Buffer
		return counter, runPlan(s.db, provider, counter, options{outPath: planPath, cacheDir: cacheDir, kexpBaseURL: server.URL, batchSize: 1}, "test db", &out)
	}

	first := filepath.Join(dir, "plan.json")
	counter, err := run(first)
	s.Require().NoError(err)
	plan, err := readPlanFile(first)
	s.Require().NoError(err)
	s.Equal(7, requests)
	s.Equal(7, plan.Summary.KEXPHTTPRequests, "every request goes through the counter")
	s.Equal(1, plan.Summary.KEXPHTTPFailures, "the failing broadcast's detail request")
	s.Equal(0, plan.Summary.KEXPHTTPNotFound)
	s.Equal(int64(7), counter.requests.Load())

	requests = 0
	_, err = run(first)
	s.Require().Error(err, "an existing plan file is never replaced")
	s.Zero(requests)

	second := filepath.Join(dir, "second.json")
	_, err = run(second)
	s.Require().NoError(err)
	plan, err = readPlanFile(second)
	s.Require().NoError(err)
	s.Equal(fetchStats{Fetched: 2, Failed: 1, FromCache: 2}, plan.Summary.Fetch,
		"the failed broadcast and the one that answered empty are asked again; the two that listed plays come from the cache")
	s.Equal(3, requests, "a detail and a plays request for the empty broadcast, a detail request for the failed one")
	s.Equal(3, plan.Summary.KEXPHTTPRequests)

	raw, err := os.ReadFile(filepath.Join(cacheDir, "66783.json"))
	s.Require().NoError(err)
	var entry cachedAnswer
	s.Require().NoError(json.Unmarshal(raw, &entry))
	s.Equal(server.URL, entry.Source, "a cache entry names the API it came from")
	s.False(entry.FetchedAt.IsZero())
}

func (s *DedupKEXPPlaysSuite) TestPlan_StopsOnA503AndResumesFromTheCache() {
	s.seed()
	dir := s.T().TempDir()
	cacheDir := filepath.Join(dir, "cache")
	requests := 0
	fake := newFakeKEXP(s.T(), &requests)
	defer fake.Close()
	// The fifth request, the midday broadcast's detail, is answered 503: by
	// then the early broadcast answered empty (never cached) and the morning
	// broadcast listed plays (cached).
	seen := 0
	unavailable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen++
		if seen == 5 {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		fake.Config.Handler.ServeHTTP(w, r)
	}))
	defer unavailable.Close()
	run := func(server *httptest.Server, planPath string) (string, error) {
		counter := &countingTransport{base: http.DefaultTransport}
		provider, err := newProvider(server.URL, counter)
		s.Require().NoError(err)
		defer provider.Close()
		var out bytes.Buffer
		err = runPlan(s.db, provider, counter, options{outPath: planPath, cacheDir: cacheDir, kexpBaseURL: server.URL, batchSize: 1}, "test db", &out)
		return out.String(), err
	}

	planPath := filepath.Join(dir, "plan.json")
	out, err := run(unavailable, planPath)
	s.Require().ErrorIs(err, errKEXPBackOff)
	s.Equal(5, seen, "no request follows the 503")
	s.Contains(out, "No plan was written")
	s.Contains(out, "run the same command again")
	_, statErr := os.Stat(planPath)
	s.True(os.IsNotExist(statErr), "a stopped run writes no plan")

	// The cache names its source, so the resumed run asks the same API.
	_, err = run(unavailable, planPath)
	s.Require().NoError(err)
	plan, err := readPlanFile(planPath)
	s.Require().NoError(err)
	s.Equal(1, plan.Summary.Fetch.FromCache, "the broadcast answered before the 503 is not asked again")
}

func (s *DedupKEXPPlaysSuite) TestApply_KeptRowGoneLeavesThePlayAlone() {
	sd := s.seed()
	planPath, _, _ := s.plan(s.T().TempDir())
	kept := sd.rows[fmt.Sprintf("3658007@%d", sd.morning)]
	removed := sd.rows[fmt.Sprintf("3658007@%d", sd.midday)]
	s.Require().NoError(s.db.Exec("DELETE FROM radio_plays WHERE id = ?", kept).Error)

	out, err := s.apply(planPath)
	s.Require().NoError(err, out)
	s.Contains(s.tableState(), removed, "the last stored copy of a play is never removed")
	s.Contains(out, "Plays skipped, kept row gone or changed:      1")
}

func (s *DedupKEXPPlaysSuite) TestApply_RowThatGainedALinkIsKept() {
	sd := s.seed()
	planPath, _, _ := s.plan(s.T().TempDir())
	removed := sd.rows[fmt.Sprintf("3658008@%d", sd.morning)]
	s.Require().NoError(s.db.Exec("UPDATE radio_plays SET artist_id = ?, match_state = 'matched' WHERE id = ?", sd.artistY, removed).Error)

	out, err := s.apply(planPath)
	s.Require().NoError(err, out)
	s.Contains(s.tableState(), removed)
	s.Contains(out, "Rows skipped, would lose a link:              1")
}

func (s *DedupKEXPPlaysSuite) TestApply_KeptRowGainedAnotherLinkLeavesThePlayAlone() {
	sd := s.seed()
	planPath, _, _ := s.plan(s.T().TempDir())
	kept := sd.rows[fmt.Sprintf("3658005@%d", sd.morning)]
	removed := sd.rows[fmt.Sprintf("3658005@%d", sd.midday)]
	s.Require().NoError(s.db.Exec("UPDATE radio_plays SET artist_id = ?, match_state = 'matched' WHERE id = ?", sd.artistY, kept).Error)

	out, err := s.apply(planPath)
	s.Require().NoError(err, out)
	state := s.tableState()
	s.Contains(state, removed)
	s.Contains(state[kept], fmt.Sprintf("|%d|matched|", sd.artistY), "the kept row's own artist is not overwritten")
	s.Contains(out, "Plays skipped, kept row gained another link:  1")
}

func (s *DedupKEXPPlaysSuite) TestApply_NeverRemovesAnotherStationsRow() {
	sd := s.seed()
	dir := s.T().TempDir()
	_, plan, _ := s.plan(dir)
	for i, p := range plan.Plays {
		if p.ProviderPlayID == "3658007" {
			plan.Plays[i].Removed = []rowRef{{RowID: sd.nts, EpisodeID: sd.ntsEpisode}}
		}
	}
	edited := filepath.Join(dir, "edited.json")
	s.Require().NoError(writePlanFile(edited, *plan))

	out, err := s.apply(edited)
	s.Require().NoError(err, out)
	s.Contains(s.tableState(), sd.nts)
	s.Contains(out, "Rows skipped, changed since the plan:         1")
}

func (s *DedupKEXPPlaysSuite) TestApply_SkipsAPlayPlannedOnAnotherStation() {
	sd := s.seed()
	dir := s.T().TempDir()
	_, plan, _ := s.plan(dir)
	// Another station that is also KEXP-sourced, so only the station check
	// tells the stored rows from the planned ones.
	other := s.station("KEXP Two", catalogm.PlaylistSourceKEXP)
	for i, p := range plan.Plays {
		if p.ProviderPlayID == "3658007" {
			plan.Plays[i].StationID = other
		}
	}
	edited := filepath.Join(dir, "edited.json")
	s.Require().NoError(writePlanFile(edited, *plan))

	out, err := s.apply(edited)
	s.Require().NoError(err, out)
	s.Contains(s.tableState(), sd.rows[fmt.Sprintf("3658007@%d", sd.midday)], "the stored rows' station is not the planned one")
	s.Contains(out, "Plays skipped, kept row gone or changed:      1")
}

func (s *DedupKEXPPlaysSuite) TestApply_FailedBatchStopsAndReportsCommittedWork() {
	sd := s.seed()
	_, plan, _ := s.plan(s.T().TempDir())
	// The play with a kept-row update goes last; with the UPDATE refused, its batch
	// fails after the others commit.
	var moving plannedPlay
	var rest []plannedPlay
	for _, p := range plan.Plays {
		if p.KeptRowUpdate != nil {
			moving = p
		} else {
			rest = append(rest, p)
		}
	}
	plan.Plays = append(rest, moving)
	testutil.FailUpdates(s.T(), s.db, "radio_plays")

	var out bytes.Buffer
	stats, err := applyPlan(s.db, plan, 1, &out)
	s.Require().Error(err)
	s.Contains(err.Error(), testutil.FailedUpdateMessage)
	s.Equal(4, stats.BatchesCommitted)
	s.Equal(5, stats.RowsRemoved)
	s.Contains(s.tableState(), sd.rows[fmt.Sprintf("3658005@%d", sd.midday)], "the failed batch rolled back")
}
