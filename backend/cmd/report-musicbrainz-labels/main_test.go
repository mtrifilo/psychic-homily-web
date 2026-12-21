package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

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
var countedTables = []string{"labels", "release_labels", "releases", "artist_labels", "artists", "artist_releases"}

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
// artist with no MusicBrainz id credited on May Our Chambers and on an album
// of its own, an album with no release group id, a second album carrying May
// Our Chambers' release group id in capitals, and Sargent House labelling
// Hiss Spun here.
func (s *ReportSuite) seed() seededIDs {
	var sd seededIDs
	sd.chelsea = s.artist("Chelsea Wolfe", mbChelsea)
	sd.emma = s.artist("Emma Ruth Rundle", mbEmma)
	sd.marissa = s.artist("Marissa Nadler", mbMarissa)
	sd.converge = s.artist("Converge", mbConverge)
	sd.noMBID = s.artist("Thou", "")
	sd.hissSpun = s.release("Hiss Spun", rgHissSpun, sd.chelsea)
	sd.bloodmoon = s.release("Bloodmoon I", rgBloodmoon, sd.chelsea, sd.converge)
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
	s.Require().NoError(s.db.Create(&catalogm.ArtistLabel{ArtistID: sd.chelsea, LabelID: label.ID}).Error)
	return sd
}

func (s *ReportSuite) TestLoadSnapshot() {
	sd := s.seed()
	snap, err := loadSnapshot(s.db)
	s.Require().NoError(err)

	ids := []uint{}
	for _, a := range snap.Artists {
		ids = append(ids, a.ID)
	}
	s.Equal([]uint{sd.chelsea, sd.emma, sd.marissa, sd.converge}, ids, "artists with a MusicBrainz id, by id")
	s.Equal(labelreport.Artist{ID: sd.chelsea, Name: "Chelsea Wolfe", MBID: mbChelsea}, snap.Artists[0])
	s.Equal(rgChambers, snap.Albums[sd.chambersTwin].ReleaseGroupID, "ids are compared lower-cased")
	s.Len(snap.Albums, 6)
	s.Equal([]uint{sd.chelsea, sd.converge}, snap.Albums[sd.bloodmoon].ArtistIDs)
	s.Equal([]uint{sd.emma}, snap.Albums[sd.chambers].ArtistIDs, "the artist with no MusicBrainz id is left out")
	s.Equal([]uint{sd.sargent}, snap.Albums[sd.hissSpun].LabelIDsHere)
	s.Equal(rgChambers, snap.Albums[sd.chambers].ReleaseGroupID, "two albums may carry one release group id")
	s.True(snap.ReleaseGroups[rgChambers])
	s.Equal(1, snap.AlbumsWithoutBrowsableArtist)
	s.Equal([]labelreport.LabelHere{{ID: sd.sargent, Name: "Sargent House"}}, snap.Labels)
}

func (s *ReportSuite) TestDatabaseIdentity() {
	id, err := databaseIdentity(s.db)
	s.Require().NoError(err)
	s.Regexp(`^test_db \(oid [0-9]+, cluster [0-9]+\)$`, id)
}

// A cold run against a fake MusicBrainz over HTTP, through the client at its
// real pace, writes the report and changes no row; a second run with the same
// cache sends no request.
func (s *ReportSuite) TestRun_ColdThenWarmAgainstAFakeOverHTTP() {
	s.seed()
	before := s.rowCounts()
	var requests int64
	var mu sync.Mutex
	srv := httptest.NewServer(fakeMusicBrainzHandler(standardAnswers(s.T()), &requests, &mu))
	defer srv.Close()
	dir := s.T().TempDir()
	opts := options{cacheDir: filepath.Join(dir, "cache"), outPath: filepath.Join(dir, "cold.json"), mbBaseURL: srv.URL}

	run := func(opts options) (string, labelreport.Report, int64) {
		counter := &countingTransport{base: loopbackOnly{base: http.DefaultTransport}}
		var declines pipeline.DeclineStats
		view := pipeline.NewMusicBrainzClientWithTransport(counter, opts.mbBaseURL).WithDeclineRetry().WithDeclineStats(&declines)
		var out bytes.Buffer
		err := runReport(context.Background(), s.db, browsePages{artist: view.FetchArtistReleaseLabelPage, releaseGroup: view.FetchReleaseGroupReleaseLabelPage},
			opts, "test", &out, func(r *labelreport.RunStats) { r.HTTPRequests = counter.requests.Load() })
		s.Require().NoError(err, out.String())
		raw, err := os.ReadFile(opts.outPath)
		s.Require().NoError(err)
		var report labelreport.Report
		s.Require().NoError(json.Unmarshal(raw, &report))
		return out.String(), report, counter.requests.Load()
	}

	coldOut, cold, coldRequests := run(opts)
	s.Equal(int64(6), coldRequests)
	s.False(cold.Partial)
	s.Equal(6, cold.Albums.Covered)
	s.Equal(6, cold.Albums.WithLabel)
	s.Equal(1, cold.Albums.AlreadyLabelledHere)
	s.Equal(1, cold.Run.AlbumBrowsesNeeded, "one album browse serves both albums of one release group")
	s.Equal(4, cold.Albums.FoundByArtistBrowse)
	s.Equal(2, cold.Albums.FoundByAlbumBrowse)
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

// An existing --out file is refused before anything is read or sent, and it
// is left as it was.
func (s *ReportSuite) TestRun_RefusesAnExistingOutFile() {
	s.seed()
	dir := s.T().TempDir()
	out := filepath.Join(dir, "exists.json")
	s.Require().NoError(os.WriteFile(out, []byte("keep me"), 0o644))
	fake := &fakePages{answers: standardAnswers(s.T())}
	err := runReport(context.Background(), s.db, fake.pages(), options{cacheDir: filepath.Join(dir, "c"), outPath: out}, "test", &bytes.Buffer{}, nil)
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
	opts := options{cacheDir: filepath.Join(dir, "c"), outPath: filepath.Join(dir, "partial.json")}
	err := runReport(context.Background(), s.db, fake.pages(), opts, "test", &out, nil)
	s.Require().ErrorIs(err, errStopped)
	s.Contains(out.String(), "PARTIAL REPORT: it covers 2 of 4 artists")
	s.Contains(out.String(), "Artists done: 2; browse failed: 0; invalid id: 0; remaining: 2.")

	raw, err := os.ReadFile(opts.outPath)
	s.Require().NoError(err)
	var report labelreport.Report
	s.Require().NoError(json.Unmarshal(raw, &report))
	s.True(report.Partial)
	s.True(report.Run.Stopped)
	s.Equal(before, s.rowCounts())
}
