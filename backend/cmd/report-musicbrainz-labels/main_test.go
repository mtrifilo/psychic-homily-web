package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	"psychic-homily-backend/cmd/report-musicbrainz-labels/labelreport"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/pipeline"
	"psychic-homily-backend/internal/testutil"
)

type ReportSuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
}

func TestReportSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a Postgres container")
	}
	suite.Run(t, new(ReportSuite))
}

func (s *ReportSuite) SetupSuite() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
}

func (s *ReportSuite) TearDownSuite() { s.testDB.Cleanup() }

// countedTables are the tables whose row counts must not change.
var countedTables = []string{"show_artists", "shows", "labels", "release_labels", "releases", "artist_labels", "artists", "artist_releases"}

func (s *ReportSuite) SetupTest() {
	for _, tbl := range countedTables {
		s.Require().NoError(s.db.Exec("DELETE FROM " + tbl).Error)
	}
}

func (s *ReportSuite) rowCounts() map[string]int64 {
	counts := map[string]int64{}
	for _, tbl := range countedTables {
		var n int64
		s.Require().NoError(s.db.Table(tbl).Count(&n).Error)
		counts[tbl] = n
	}
	return counts
}

func (s *ReportSuite) artist(name, mbid string) uint {
	slug := strings.ReplaceAll(strings.ToLower(name), " ", "-")
	a := catalogm.Artist{Name: name, Slug: &slug}
	if mbid != "" {
		a.MusicBrainzArtistID = &mbid
	}
	s.Require().NoError(s.db.Create(&a).Error)
	return a.ID
}

func (s *ReportSuite) release(title, rg string, artists ...uint) uint {
	slug := strings.ReplaceAll(strings.ToLower(title), " ", "-")
	r := catalogm.Release{Title: title, Slug: &slug}
	if rg != "" {
		r.MusicBrainzReleaseGroupID = &rg
	}
	s.Require().NoError(s.db.Create(&r).Error)
	for _, a := range artists {
		s.Require().NoError(s.db.Create(&catalogm.ArtistRelease{ArtistID: a, ReleaseID: r.ID, Role: catalogm.ArtistReleaseRoleMain}).Error)
	}
	return r.ID
}

// seededIDs names the seeded rows the tests look at.
type seededIDs struct {
	chelsea, emma, marissa, converge, noMBID    uint
	hissSpun, bloodmoon, chambers, chambersTwin uint
	sargent                                     uint
}

// seed stores the four artists and five albums the fake serves, plus: an
// artist with no MusicBrainz id credited on Bloodmoon, on May Our Chambers
// and on an album of its own, an album with no release group id, a second
// album carrying May Our Chambers' release group id in capitals, and Sargent
// House labelling Hiss Spun here.
func (s *ReportSuite) seed() seededIDs {
	var sd seededIDs
	sd.chelsea = s.artist("Chelsea Wolfe", mbChelsea)
	sd.emma = s.artist("Emma Ruth Rundle", mbEmma)
	sd.marissa = s.artist("Marissa Nadler", mbMarissa)
	sd.converge = s.artist("Converge", mbConverge)
	sd.noMBID = s.artist("Thou", "")
	sd.hissSpun = s.release("Hiss Spun", rgHissSpun, sd.chelsea)
	sd.bloodmoon = s.release("Bloodmoon I", rgBloodmoon, sd.chelsea, sd.converge, sd.noMBID)
	s.release("Marked for Death", rgMarked, sd.emma)
	sd.chambers = s.release("May Our Chambers Be Full", rgChambers, sd.emma, sd.noMBID)
	sd.chambersTwin = s.release("May Our Chambers Be Full Twin", strings.ToUpper(rgChambers), sd.emma)
	s.release("For My Crimes", rgCrimes, sd.marissa)
	s.release("Thou Alone", "00000000-0000-4000-8000-0000000000f1", sd.noMBID)
	s.release("No Release Group", "", sd.chelsea)

	slug := "sargent-house"
	label := catalogm.Label{Name: "Sargent House", Slug: &slug}
	s.Require().NoError(s.db.Create(&label).Error)
	sd.sargent = label.ID
	s.Require().NoError(s.db.Create(&catalogm.ReleaseLabel{ReleaseID: sd.hissSpun, LabelID: label.ID}).Error)
	s.Require().NoError(s.db.Create(&catalogm.ArtistLabel{ArtistID: sd.chelsea, LabelID: label.ID, Source: catalogm.ConnectionFactSourceUnknown}).Error)
	return sd
}

// show stores a show dated at billing the artists.
func (s *ReportSuite) show(title string, at time.Time, status catalogm.ShowStatus, cancelled bool, artists ...uint) {
	slug := strings.ReplaceAll(strings.ToLower(title), " ", "-")
	show := catalogm.Show{Title: title, Slug: &slug, EventDate: at, Status: status}
	s.Require().NoError(s.db.Create(&show).Error)
	if cancelled {
		s.Require().NoError(s.db.Model(&show).Update("is_cancelled", true).Error)
	}
	for _, a := range artists {
		s.Require().NoError(s.db.Create(&catalogm.ShowArtist{ShowID: show.ID, ArtistID: a}).Error)
	}
}

// seedShows bills the seeded artists so that, in next-show order, Converge
// (a show in an hour) comes before Marissa Nadler (a show next week), then
// Chelsea Wolfe (an approved show earlier today, which is past), then Emma
// Ruth Rundle (an approved show twenty days ago; a cancelled show ten minutes
// ago, which would put her before Chelsea if it counted; a cancelled, a
// pending, a private and a rejected one ahead; a pending show five minutes
// ago, which would also put her before Chelsea if it counted), then
// Daughters, walked for an album of their own, whose only shows are
// cancelled or not approved. Thou, who has no MusicBrainz id, and Lingua
// Ignota, who has one but no album, are billed tomorrow and are not walked.
// It returns Daughters' id.
func (s *ReportSuite) seedShows(sd seededIDs) uint {
	now := time.Now()
	day := 24 * time.Hour
	s.show("Converge Soon", now.Add(time.Hour), catalogm.ShowStatusApproved, false, sd.converge)
	s.show("Marissa Next Week", now.Add(7*day), catalogm.ShowStatusApproved, false, sd.marissa)
	s.show("Marissa Last Month", now.Add(-30*day), catalogm.ShowStatusApproved, false, sd.marissa)
	s.show("Emma Twenty Days Ago", now.Add(-20*day), catalogm.ShowStatusApproved, false, sd.emma)
	s.show("Emma Cancelled", now.Add(day), catalogm.ShowStatusApproved, true, sd.emma)
	s.show("Emma Pending", now.Add(2*day), catalogm.ShowStatusPending, false, sd.emma)
	s.show("Emma Private", now.Add(3*day), catalogm.ShowStatusPrivate, false, sd.emma)
	s.show("Emma Rejected", now.Add(4*day), catalogm.ShowStatusRejected, false, sd.emma)
	s.show("Emma Cancelled Earlier", now.Add(-10*time.Minute), catalogm.ShowStatusApproved, true, sd.emma)
	s.show("Chelsea Ten Days Ago", now.Add(-10*day), catalogm.ShowStatusApproved, false, sd.chelsea)
	s.show("Chelsea Earlier Today", now.Add(-time.Hour), catalogm.ShowStatusApproved, false, sd.chelsea)
	s.show("Thou Tomorrow", now.Add(day), catalogm.ShowStatusApproved, false, sd.noMBID)
	s.show("Emma Pending Earlier", now.Add(-5*time.Minute), catalogm.ShowStatusPending, false, sd.emma)
	lingua := s.artist("Lingua Ignota", "00000000-0000-4000-8000-0000000000a7")
	s.show("Lingua Tomorrow", now.Add(day), catalogm.ShowStatusApproved, false, lingua)
	daughters := s.artist("Daughters", "00000000-0000-4000-8000-0000000000a8")
	s.release("You Wont Get What You Want", "00000000-0000-4000-8000-0000000000f2", daughters)
	s.show("Daughters Cancelled", now.Add(day), catalogm.ShowStatusApproved, true, daughters)
	s.show("Daughters Rejected", now.Add(-day), catalogm.ShowStatusRejected, false, daughters)
	return daughters
}

// In next-show order the artists come by their next approved, uncancelled
// show, then by their last one, and only the artists with an upcoming show
// are marked; the same database by id is unchanged.
func (s *ReportSuite) TestLoadSnapshot_NextShowOrder() {
	sd := s.seed()
	daughters := s.seedShows(sd)

	snap, err := loadSnapshot(s.db, labelreport.OrderByNextShow)
	s.Require().NoError(err)
	ids := []uint{}
	for _, a := range snap.Artists {
		ids = append(ids, a.ID)
	}
	s.Equal([]uint{sd.converge, sd.marissa, sd.chelsea, sd.emma, daughters}, ids)
	s.Equal(labelreport.OrderByNextShow, snap.Order)
	s.False(snap.RankedAt.IsZero(), "the ranking read's time is kept")
	s.WithinDuration(time.Now(), snap.RankedAt, time.Minute)
	s.Equal(map[uint]bool{sd.converge: true, sd.marissa: true}, snap.Upcoming,
		"a cancelled, pending, private or rejected show is not upcoming, and artists not walked are not counted")
	s.Equal([]uint{sd.chelsea, sd.converge}, snap.Albums[sd.bloodmoon].ArtistIDs, "an album's artists stay by id")
	s.Len(snap.Albums, 7)

	byID, err := loadSnapshot(s.db, labelreport.OrderByID)
	s.Require().NoError(err)
	ids = ids[:0]
	for _, a := range byID.Artists {
		ids = append(ids, a.ID)
	}
	s.Equal([]uint{sd.chelsea, sd.emma, sd.marissa, sd.converge, daughters}, ids, "shows change nothing by id")
	s.Nil(byID.Upcoming)
	s.True(byID.RankedAt.IsZero())
}

// A run in next-show order with --limit browses the first artists in that
// order, prints and writes the order with its counts, and changes no row.
func (s *ReportSuite) TestRun_NextShowOrderWithLimit() {
	sd := s.seed()
	s.seedShows(sd)
	before := s.rowCounts()
	dir := s.T().TempDir()
	fake := &fakePages{answers: standardAnswers(s.T())}
	var out bytes.Buffer
	opts, err := validateOptions(options{cacheDir: filepath.Join(dir, "c"), outPath: filepath.Join(dir, "next.json"), limit: 2, order: labelreport.OrderByNextShow})
	s.Require().NoError(err)
	s.Require().NoError(runReport(context.Background(), s.db, fake.api(), opts, "test", &out, nil), out.String())

	s.Require().GreaterOrEqual(len(fake.asked), 2)
	s.Equal([]string{"artist/" + mbConverge + "/0", "artist/" + mbMarissa + "/0"}, fake.asked[:2], "Converge, then Marissa Nadler")
	s.Contains(out.String(), "Artists covered, walked by next show: 2 (with an upcoming show: 2 of the 2 artists that have one): browsed 2, browse failed 0, invalid id 0\n")
	raw, err := os.ReadFile(opts.outPath)
	s.Require().NoError(err)
	var report labelreport.Report
	s.Require().NoError(json.Unmarshal(raw, &report))
	s.Equal(labelreport.OrderByNextShow, report.Run.ArtistOrder)
	s.Equal([]uint{sd.converge, sd.marissa}, report.Run.CoveredArtistIDs)
	s.Require().NotNil(report.Run.ArtistsWithUpcomingShow)
	s.Require().NotNil(report.Run.CoveredArtistsWithUpcomingShow)
	s.Equal(2, *report.Run.ArtistsWithUpcomingShow)
	s.Equal(2, *report.Run.CoveredArtistsWithUpcomingShow)
	s.Require().NotNil(report.Run.NextShowRankedAt)
	s.WithinDuration(time.Now(), *report.Run.NextShowRankedAt, time.Minute)
	s.Contains(out.String(), "Walked in next-show order, ranked against the shows as of "+report.Run.NextShowRankedAt.UTC().Format(time.RFC3339))
	s.Equal(3, report.Run.ArtistsBeyondLimit)
	s.True(report.Partial)
	s.Equal(before, s.rowCounts(), "no row changed")
}

// Without --limit the next-show order changes who comes first, never who is
// covered: it reports the same albums and labels as a run by id.
func (s *ReportSuite) TestRun_NextShowOrderCoversTheSameArtistsAsIDWithoutALimit() {
	sd := s.seed()
	daughters := s.seedShows(sd)
	dir := s.T().TempDir()
	answers := standardAnswers(s.T())
	answers[pageKey(browseByArtist, "00000000-0000-4000-8000-0000000000a8", 0)] = pageBody(s.T(), 0, 0)
	answers[pageKey(browseByReleaseGroup, "00000000-0000-4000-8000-0000000000f2", 0)] = pageBody(s.T(), 0, 0)
	run := func(order string) labelreport.Report {
		opts := options{cacheDir: filepath.Join(dir, "c"), outPath: filepath.Join(dir, order+".json"), order: order}
		var out bytes.Buffer
		s.Require().NoError(runReport(context.Background(), s.db, (&fakePages{answers: answers}).api(), opts, "test", &out, nil), out.String())
		raw, err := os.ReadFile(opts.outPath)
		s.Require().NoError(err)
		var report labelreport.Report
		s.Require().NoError(json.Unmarshal(raw, &report))
		return report
	}
	byID, byShow := run(labelreport.OrderByID), run(labelreport.OrderByNextShow)
	s.Equal([]uint{sd.chelsea, sd.emma, sd.marissa, sd.converge, daughters}, byID.Run.CoveredArtistIDs)
	s.Equal([]uint{sd.converge, sd.marissa, sd.chelsea, sd.emma, daughters}, byShow.Run.CoveredArtistIDs)
	s.False(byShow.Partial)
	s.Equal(byID.Albums, byShow.Albums)
	s.Equal(byID.Labels, byShow.Labels)
	s.Equal(byID.AlbumDetail, byShow.AlbumDetail)
}

func (s *ReportSuite) TestLoadSnapshot() {
	sd := s.seed()
	snap, err := loadSnapshot(s.db, labelreport.OrderByID)
	s.Require().NoError(err)

	ids := []uint{}
	for _, a := range snap.Artists {
		ids = append(ids, a.ID)
	}
	s.Equal([]uint{sd.chelsea, sd.emma, sd.marissa, sd.converge}, ids, "artists with a MusicBrainz id, by id")
	s.Equal(labelreport.OrderByID, snap.Order)
	s.Nil(snap.Upcoming, "shows are read only for the next-show order")
	s.Equal(labelreport.Artist{ID: sd.chelsea, Name: "Chelsea Wolfe", MBID: mbChelsea}, snap.Artists[0])
	s.Equal(rgChambers, snap.Albums[sd.chambersTwin].ReleaseGroupID, "ids are compared lower-cased")
	s.Len(snap.Albums, 6)
	s.Equal([]uint{sd.chelsea, sd.converge}, snap.Albums[sd.bloodmoon].ArtistIDs)
	s.Equal([]uint{sd.emma}, snap.Albums[sd.chambers].ArtistIDs, "the artist with no MusicBrainz id is left out")
	s.Equal(1, snap.Albums[sd.chambers].ArtistsWithoutMBID, "and counted")
	s.Equal(1, snap.Albums[sd.bloodmoon].ArtistsWithoutMBID)
	s.Zero(snap.Albums[sd.hissSpun].ArtistsWithoutMBID)
	s.Equal([]uint{sd.sargent}, snap.Albums[sd.hissSpun].LabelIDsHere)
	s.Equal(rgChambers, snap.Albums[sd.chambers].ReleaseGroupID, "two albums may carry one release group id")
	s.True(snap.ReleaseGroups[rgChambers])
	s.Equal(1, snap.AlbumsWithoutBrowsableArtist)
	s.Equal([]labelreport.LabelHere{{ID: sd.sargent, Name: "Sargent House"}}, snap.Labels)
}

// loadSnapshot refuses to read through a handle already inside a
// transaction, where its own transaction would be a savepoint that is not
// read-only.
func (s *ReportSuite) TestLoadSnapshot_RefusesAHandleInsideATransaction() {
	s.seed()
	for _, order := range []string{labelreport.OrderByID, labelreport.OrderByNextShow} {
		err := s.db.Transaction(func(tx *gorm.DB) error {
			_, err := loadSnapshot(tx, order)
			return err
		})
		s.Require().Error(err, order)
		s.Contains(err.Error(), "not read-only", order)
	}
}

func (s *ReportSuite) TestDatabaseIdentity() {
	id, err := databaseIdentity(s.db)
	s.Require().NoError(err)
	s.Regexp(`^test_db_[0-9]+ \(oid [0-9]+, cluster [0-9]+\)$`, id)
}

// A cold run against a fake MusicBrainz over HTTP, wired as main wires it and
// through the client at its real pace, retries a decline, writes the report
// and changes no row; a second run with the same cache sends no request.
func (s *ReportSuite) TestRun_ColdThenWarmAgainstAFakeOverHTTP() {
	s.seed()
	before := s.rowCounts()
	var requests int64
	var mu sync.Mutex
	srv := httptest.NewServer(fakeMusicBrainzHandler(standardAnswers(s.T()), 1, &requests, &mu))
	defer srv.Close()
	dir := s.T().TempDir()
	opts, err := validateOptions(options{cacheDir: filepath.Join(dir, "cache"), outPath: filepath.Join(dir, "cold.json"), mbBaseURL: srv.URL})
	s.Require().NoError(err)

	run := func(opts options) (string, labelreport.Report, int64) {
		var declines pipeline.DeclineStats
		api, counter, err := newMusicBrainzAPI(opts, &declines)
		s.Require().NoError(err)
		var out bytes.Buffer
		err = runReport(context.Background(), s.db, api, opts, "test", &out, requestCounts(counter, &declines))
		s.Require().NoError(err, out.String())
		raw, err := os.ReadFile(opts.outPath)
		s.Require().NoError(err)
		var report labelreport.Report
		s.Require().NoError(json.Unmarshal(raw, &report))
		return out.String(), report, counter.requests.Load()
	}

	coldOut, cold, coldRequests := run(opts)
	s.Equal(int64(7), coldRequests, "six pages and one declined attempt")
	s.Equal(labelreport.OrderByID, cold.Run.ArtistOrder, "no --order is by id")
	s.Nil(cold.Run.ArtistsWithUpcomingShow)
	s.Nil(cold.Run.NextShowRankedAt)
	s.NotContains(coldOut, "next-show")
	s.Contains(coldOut, "Artists covered, walked by id: 4 (first id ")
	s.Equal(1, cold.Run.Declines)
	s.Equal(1, cold.Run.Retries)
	s.Equal(srv.URL, cold.Run.MusicBrainzAPI)
	s.False(cold.Partial)
	s.False(cold.LookupsFailed)
	s.Equal(6, cold.Albums.Covered)
	s.Equal(6, cold.Albums.WithLabel)
	s.Equal(1, cold.Albums.AlreadyLabelledHere)
	s.Equal(1, cold.Run.AlbumBrowsesNeeded, "one album browse serves both albums of one release group")
	s.Equal(4, cold.Albums.FoundByArtistBrowse)
	s.Equal(2, cold.Albums.FoundByAlbumBrowse)
	s.Equal(1, cold.Albums.FoundByArtistBrowseCreditingArtistWithoutMBID, "Bloodmoon credits Thou, who has no MusicBrainz id")
	s.Zero(cold.Albums.FoundByArtistBrowseWithArtistNotBrowsedWhole)
	s.Equal(1, cold.Albums.FoundByArtistBrowseThatMayLackPressings)
	s.Contains(coldOut, "Nothing was written to the database.")
	s.Contains(coldOut, "\n9. Albums whose MusicBrainz credit names more than one artist: 3")
	s.Equal(before, s.rowCounts(), "no row changed")

	opts.outPath = filepath.Join(dir, "warm.json")
	_, warm, warmRequests := run(opts)
	s.Zero(warmRequests)
	s.Equal(cold.Labels, warm.Labels)
	s.Equal(cold.Albums, warm.Albums)
	s.Equal(before, s.rowCounts())
}

// A run against a fake over HTTP that declines the first page's first try
// and its retry, then the second page's first try, prints and writes the
// pace and the first tries and retries apart, with the declines of each,
// and keeps the totals: six first tries, two of them declined, then three
// retries, one of them declined.
func (s *ReportSuite) TestRun_CountsFirstTriesAndRetriesApartOverHTTP() {
	s.seed()
	var requests int64
	var mu sync.Mutex
	declined := map[int64]bool{1: true, 2: true, 4: true}
	srv := httptest.NewServer(fakeMusicBrainzHandlerDeclining(standardAnswers(s.T()), func(n int64) bool { return declined[n] }, &requests, &mu))
	defer srv.Close()
	dir := s.T().TempDir()
	opts, err := validateOptions(options{cacheDir: filepath.Join(dir, "cache"), outPath: filepath.Join(dir, "mixed.json"), mbBaseURL: srv.URL})
	s.Require().NoError(err)
	var declines pipeline.DeclineStats
	api, counter, err := newMusicBrainzAPI(opts, &declines)
	s.Require().NoError(err)
	var out bytes.Buffer
	s.Require().NoError(runReport(context.Background(), s.db, api, opts, "test", &out, requestCounts(counter, &declines)), out.String())

	text := out.String()
	for _, line := range []string{
		"   HTTP requests sent:          9 (",
		"   Declined by MusicBrainz:     3\n",
		"   Retries begun after a decline: 3\n",
		"   Pace:                        at least 1.1 s between request starts\n",
		"   First tries sent:            6, declined 2\n",
		"   Retries sent:                3, declined 1\n",
	} {
		s.Contains(text, line)
	}
	raw, err := os.ReadFile(opts.outPath)
	s.Require().NoError(err)
	var report struct {
		Run map[string]any `json:"run"`
	}
	s.Require().NoError(json.Unmarshal(raw, &report))
	for key, want := range map[string]float64{
		"http_requests": 9, "declines": 3, "retries": 3, "pages_fetched": 6,
		"pace_seconds": 1.1, "first_tries_sent": 6, "first_tries_declined": 2, "retries_sent": 3, "retries_declined": 1,
	} {
		s.Equal(want, report.Run[key], key)
	}
	s.Equal(int64(9), requests)
}

// The transaction loadSnapshot reads in is read-only: the server refuses a
// write inside it.
func (s *ReportSuite) TestSnapshotTxRefusesWrites() {
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var readOnly string
		if err := tx.Raw(`SHOW transaction_read_only`).Scan(&readOnly).Error; err != nil {
			return err
		}
		s.Equal("on", readOnly)
		return tx.Exec(`INSERT INTO labels (name, slug) VALUES ('x', 'x')`).Error
	}, &snapshotTx)
	s.Require().Error(err)
	s.Contains(err.Error(), "read-only transaction")
	s.Equal(int64(0), s.rowCounts()["labels"])
}

// A run in which a browse failed writes its report, says so, and returns
// errLookupsFailed.
func (s *ReportSuite) TestRun_FailedLookupsWriteTheReportAndFail() {
	s.seed()
	dir := s.T().TempDir()
	answers := standardAnswers(s.T())
	delete(answers, pageKey(browseByReleaseGroup, rgChambers, 0))
	fake := &fakePages{answers: answers}
	var out bytes.Buffer
	opts := options{cacheDir: filepath.Join(dir, "c"), outPath: filepath.Join(dir, "failed.json"), order: labelreport.OrderByID}
	err := runReport(context.Background(), s.db, fake.api(), opts, "test", &out, nil)
	s.Require().ErrorIs(err, errLookupsFailed)
	s.Contains(out.String(), "LOOKUPS FAILED: 0 artist browses and 1 album browses failed")

	raw, err := os.ReadFile(opts.outPath)
	s.Require().NoError(err)
	var report labelreport.Report
	s.Require().NoError(json.Unmarshal(raw, &report))
	s.False(report.Partial)
	s.True(report.LookupsFailed)
	s.Equal(fakeSource, report.Run.MusicBrainzAPI)
}

// An existing --out file is refused before anything is read or sent, and it
// is left as it was.
func (s *ReportSuite) TestRun_RefusesAnExistingOutFile() {
	s.seed()
	dir := s.T().TempDir()
	out := filepath.Join(dir, "exists.json")
	s.Require().NoError(os.WriteFile(out, []byte("keep me"), 0o644))
	fake := &fakePages{answers: standardAnswers(s.T())}
	err := runReport(context.Background(), s.db, fake.api(), options{cacheDir: filepath.Join(dir, "c"), outPath: out, order: labelreport.OrderByID}, "test", &bytes.Buffer{}, nil)
	s.Require().Error(err)
	s.Contains(err.Error(), "already exists")
	s.Zero(fake.askedCount())
	raw, _ := os.ReadFile(out)
	s.Equal("keep me", string(raw))
}

// A stop writes the partial report, says so, and returns errStopped.
func (s *ReportSuite) TestRun_StopWritesAPartialReportAndFails() {
	s.seed()
	before := s.rowCounts()
	dir := s.T().TempDir()
	answers := standardAnswers(s.T())
	answers[pageKey(browseByArtist, mbMarissa, 0)] = &pipeline.DeclinedError{DeclineSample: pipeline.DeclineSample{StatusCode: 503}, RetriesSuspended: true}
	fake := &fakePages{answers: answers}
	var out bytes.Buffer
	opts := options{cacheDir: filepath.Join(dir, "c"), outPath: filepath.Join(dir, "partial.json"), order: labelreport.OrderByID, limit: 4}
	err := runReport(context.Background(), s.db, fake.api(), opts, "test", &out, nil)
	s.Require().ErrorIs(err, errStopped)
	s.Contains(out.String(), "PARTIAL REPORT: it covers 2 of 4 artists")
	s.Contains(out.String(), "To resume, run the same command again later with the same --cache-dir;")
	s.Contains(out.String(), "Artists done: 2; browse failed: 0; invalid id: 0; remaining: 2; albums not looked up: 2, of them 0 with an invalid release group id, which no run browses.")

	raw, err := os.ReadFile(opts.outPath)
	s.Require().NoError(err)
	var report labelreport.Report
	s.Require().NoError(json.Unmarshal(raw, &report))
	s.True(report.Partial)
	s.True(report.Run.Stopped)
	s.Equal(before, s.rowCounts())
	s.NotContains(out.String(), "in next-show order", "a stopped run by id with a limit resumes the same artists")
}

// A stopped run in next-show order with --limit says a rerun may cover other
// artists, since it orders them by the shows of its own moment.
func (s *ReportSuite) TestRun_StoppedNextShowRunWithLimitSaysARerunMayDiffer() {
	sd := s.seed()
	s.seedShows(sd)
	dir := s.T().TempDir()
	answers := standardAnswers(s.T())
	answers[pageKey(browseByArtist, mbMarissa, 0)] = &pipeline.DeclinedError{DeclineSample: pipeline.DeclineSample{StatusCode: 503}, RetriesSuspended: true}
	fake := &fakePages{answers: answers}
	var out bytes.Buffer
	opts := options{cacheDir: filepath.Join(dir, "c"), outPath: filepath.Join(dir, "partial.json"), limit: 3, order: labelreport.OrderByNextShow}
	err := runReport(context.Background(), s.db, fake.api(), opts, "test", &out, nil)
	s.Require().ErrorIs(err, errStopped)
	s.Contains(out.String(), "A rerun with the same --cache-dir requests no saved page again, but in next-show order it orders the artists by the shows as they stand when it runs, so its first 3 artists may differ from this run's")
	s.NotContains(out.String(), "To resume,")
	s.Contains(out.String(), "(within the limit, not reached; in next-show order a rerun may walk other artists)")

	// Without --limit every artist is walked, so a rerun resumes the same set.
	out.Reset()
	opts.limit, opts.outPath = 0, filepath.Join(dir, "all.json")
	err = runReport(context.Background(), s.db, (&fakePages{answers: answers}).api(), opts, "test", &out, nil)
	s.Require().ErrorIs(err, errStopped)
	s.Contains(out.String(), "To resume, run the same command again later with the same --cache-dir;")
	s.NotContains(out.String(), "may differ from this run's")
	s.NotContains(out.String(), "a rerun may walk other artists")
}

// A next-show run with --limit whose browses failed says a rerun retries them
// only if they are still within its limit; it keeps errLookupsFailed.
func (s *ReportSuite) TestRun_FailedNextShowRunWithLimitSaysARerunMayNotRetry() {
	sd := s.seed()
	s.seedShows(sd)
	dir := s.T().TempDir()
	answers := standardAnswers(s.T())
	answers[pageKey(browseByArtist, mbMarissa, 0)] = errors.New("unexpected status code: 500")
	answers[pageKey(browseByReleaseGroup, rgCrimes, 0)] = pageBody(s.T(), 5, 0, fixtureReleases(s.T(), "for-my-crimes", ""))
	var out bytes.Buffer
	opts := options{cacheDir: filepath.Join(dir, "c"), outPath: filepath.Join(dir, "failed.json"), limit: 2, order: labelreport.OrderByNextShow}
	err := runReport(context.Background(), s.db, (&fakePages{answers: answers}).api(), opts, "test", &out, nil)
	s.Require().ErrorIs(err, errLookupsFailed)
	s.Contains(err.Error(), "only if they are still among its first 2 artists")
	s.Contains(out.String(), "LOOKUPS FAILED: 1 artist browses and 0 album browses failed (listed in the JSON); in next-show order a rerun sends for them only if they are still among its first 2 artists.\n")
}
