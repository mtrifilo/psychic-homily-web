package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-fills/fills"
	"psychic-homily-backend/db"
	"psychic-homily-backend/internal/config"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump/mbdumptest"
	"psychic-homily-backend/internal/testutil"
)

const (
	sunID   = "6000000a-0000-4000-8000-000000000001"
	moonID  = "60000000-0000-4000-8000-000000000002"
	starID  = "60000000-0000-4000-8000-000000000003"
	cometID = "60000000-0000-4000-8000-000000000004"
	twinID  = "60000000-0000-4000-8000-000000000005"
	fullID  = "60000000-0000-4000-8000-000000000006"
	goneID  = "60000000-0000-4000-8000-0000000000ff"
)

type RunSuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
	// readOnly is a second handle on the database, opened as the command does.
	readOnly *gorm.DB
}

func TestRunSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("needs a Postgres container")
	}
	suite.Run(t, new(RunSuite))
}

func (s *RunSuite) SetupTest() {
	s.testDB = testutil.SetupTestPostgres(s.T())
	s.db = s.testDB.DB
	saved := db.DB
	s.Require().NoError(db.ConnectReadOnly(&config.Config{Database: config.DatabaseConfig{URL: s.db.Dialector.(*postgres.Dialector).DSN, MaxOpenConns: 2}}))
	s.readOnly, db.DB = db.DB, saved
}

func (s *RunSuite) TearDownTest() {
	sqlDB, err := s.readOnly.DB()
	s.Require().NoError(err)
	s.Require().NoError(sqlDB.Close())
	s.testDB.Cleanup()
}

func (s *RunSuite) artist(name, mbid string, change func(*catalogm.Artist)) uint {
	a := catalogm.Artist{Name: name, Slug: testutil.Ptr(name + "-slug")}
	if mbid != "" {
		a.MusicBrainzArtistID = &mbid
	}
	if change != nil {
		change(&a)
	}
	s.Require().NoError(s.db.Create(&a).Error)
	return a.ID
}

func (s *RunSuite) show(days int, status catalogm.ShowStatus, cancelled bool, artist uint) {
	show := catalogm.Show{EventDate: time.Now().UTC().AddDate(0, 0, days), Status: status, IsCancelled: cancelled}
	s.Require().NoError(s.db.Create(&show).Error)
	s.Require().NoError(s.db.Create(&catalogm.ShowArtist{ShowID: show.ID, ArtistID: artist}).Error)
}

func (s *RunSuite) TestRun() {
	dump := mbdumptest.Write(s.T(), mbdumptest.Dump{
		Artists: map[int]string{1: sunID, 2: moonID, 3: starID, 4: cometID, 5: twinID, 6: fullID},
		Names:   map[int]string{1: "Sun", 2: "Moon", 3: "Star", 4: "Comet", 5: "Twin", 6: "Full"},
		Details: map[int]mbdumptest.Detail{1: {Area: 13, Comment: "the Oregon one"}, 2: {Area: 13}, 4: {BeginArea: 11, Type: mbdumptest.Person}},
		Areas: []mbdumptest.Area{
			{ID: 11, Name: "United States", Type: mbdumptest.Country},
			{ID: 12, Name: "Oregon", Type: mbdumptest.Subdivision, Within: 11},
			{ID: 13, Name: "Portland", Type: mbdumptest.City, Within: 12},
		},
		URLs: []mbdumptest.URL{
			{Artist: 1, URL: "http://sun.example/"},
			{Artist: 1, URL: "https://www.instagram.com/sun.band/", Relation: "social network"},
			{Artist: 1, URL: "https://twitter.com/sun", Relation: "social network", Ended: true},
			{Artist: 1, URL: "https://soundcloud.com/sun/one-track", Relation: "soundcloud"},
			{Artist: 1, URL: "https://www.youtube.com/@suna", Relation: "youtube"},
			{Artist: 1, URL: "https://www.youtube.com/@sunb", Relation: "youtube"},
			{Artist: 2, URL: "https://moon.bandcamp.com/", Relation: "bandcamp"},
			{Artist: 3, URL: spotifyA, Relation: "free streaming"},
		},
	})
	approved := catalogm.ShowStatusApproved
	comet := s.artist("Comet", cometID, nil)
	star := s.artist("Star", starID, func(a *catalogm.Artist) { a.City, a.State = testutil.Ptr("Austin"), testutil.Ptr("TX") })
	moon := s.artist("Moon", moonID, func(a *catalogm.Artist) { a.Social.Bandcamp = testutil.Ptr("https://othermoon.bandcamp.com") })
	sun := s.artist("Sun", strings.ToUpper(sunID), func(a *catalogm.Artist) { a.Social.Facebook = testutil.Ptr("sun") })
	twin := s.artist("Twin", twinID, nil)
	other := s.artist("Other Twin", twinID, nil)
	gone := s.artist("Gone", goneID, nil)
	noID := s.artist("No Id", "", nil)
	full := s.artist("Full", fullID, func(a *catalogm.Artist) {
		a.Social = catalogm.Social{Website: testutil.Ptr("w"), Bandcamp: testutil.Ptr("b"), Spotify: testutil.Ptr("s"), Instagram: testutil.Ptr("i"),
			Facebook: testutil.Ptr("f"), Twitter: testutil.Ptr("t"), YouTube: testutil.Ptr("y"), SoundCloud: testutil.Ptr("c")}
	})
	s.show(9, approved, false, sun)
	s.show(20, approved, false, sun)
	s.show(3, approved, false, moon)
	s.show(1, approved, false, noID)
	s.show(2, approved, false, twin)
	s.show(-1, approved, false, star)
	s.show(1, approved, true, star)
	s.show(1, catalogm.ShowStatusPending, false, comet)

	const state = `SELECT coalesce(string_agg(a::text, E'\n' ORDER BY id), '') FROM artists a`
	var before, after string
	s.Require().NoError(s.db.Raw(state).Scan(&before).Error)

	out := filepath.Join(s.T().TempDir(), "report.json")
	opts := options{dumpDir: dump, outPath: out}
	var printed bytes.Buffer
	s.Require().NoError(run(context.Background(), s.readOnly, "test", opts, &printed))

	s.Require().NoError(s.db.Raw(state).Scan(&after).Error)
	s.Equal(before, after, "no artist changed")

	raw, err := os.ReadFile(out)
	s.Require().NoError(err)
	var r fills.Report
	s.Require().NoError(json.Unmarshal(raw, &r))
	s.True(r.DryRun)
	s.Contains(r.Database, `ENVIRONMENT="test"`)

	var order []uint
	byID := map[uint]fills.Entry{}
	for _, e := range r.Artists {
		order = append(order, e.ArtistID)
		byID[e.ArtistID] = e
	}
	s.Empty(byID[full].Links, "no field with a value is listed, whichever it is")
	s.Equal([]uint{moon, sun, comet, star, full}, order, "the soonest show first, then the rest by id")
	s.Nil(byID[star].NextShow, "a past show and a cancelled one do not count")
	s.Nil(byID[comet].NextShow, "a pending one does not count")

	e := byID[sun]
	s.Equal(fills.MusicBrainz{ID: sunID, Name: "Sun", Disambiguation: "the Oregon one", Place: "Portland, Oregon, United States"}, e.MusicBrainz)
	s.Equal("Sun-slug", e.Slug)
	statuses := map[string]fills.Status{}
	values := map[string]string{}
	for _, l := range e.Links {
		statuses[l.Field] = l.Status
		if l.Value != "" {
			values[l.Field] = l.Value
		}
	}
	s.Equal(map[string]fills.Status{"website": fills.Proposed, "instagram": fills.Proposed, "twitter": fills.EndedOnly, "soundcloud": fills.Invalid,
		"youtube": fills.Several, "spotify": fills.None, "bandcamp": fills.None}, statuses, "facebook has a value")
	s.Equal(map[string]string{"website": "http://sun.example", "instagram": "https://instagram.com/sun.band"}, values)
	s.Equal(fills.Place{Status: fills.Proposed, City: "Portland", State: "OR", Country: "United States"}, e.Place)

	s.Len(byID[moon].Contradictions, 1)
	s.False(byID[moon].HasProposal())
	s.Equal(fills.Place{Status: fills.Proposed, Country: "United States", Birthplace: true}, byID[comet].Place)
	s.Equal(1, r.Counts.Others.PlaceBirthplaces)
	s.Equal(fills.Set, byID[star].Place.Status)

	reasons := map[uint]string{}
	for _, l := range r.LeftOut {
		reasons[l.ArtistID] = l.Reason
	}
	s.Equal(map[uint]string{twin: fills.SharedID, other: fills.SharedID, gone: fills.UnknownID}, reasons)
	s.Equal(map[string]int{fills.SharedID: 2, fills.UnknownID: 1, fills.MergedID: 0}, r.Counts.LeftOut)
	s.Equal(map[string]int{fills.SharedID: 1}, r.Counts.LeftOutUpcoming)

	upcoming, others := r.Counts.WithUpcomingShow, r.Counts.Others
	s.Equal([]int{2, 1, 1}, []int{upcoming.Artists, upcoming.WithProposal, upcoming.Contradicted})
	s.Equal([]int{2, 2}, []int{upcoming.PlacesEmpty, others.PlacesEmpty})
	s.Equal("Austin, TX", byID[star].OurPlace)
	s.Equal([]int{3, 2, 0}, []int{others.Artists, others.WithProposal, others.Contradicted})
	s.Equal(map[fills.Status]int{fills.Proposed: 1, fills.Contradicted: 1}, upcoming.Links["instagram"])
	s.Equal(map[fills.Status]int{fills.Contradicted: 1}, upcoming.Links["facebook"])
	s.Equal(map[fills.Status]int{fills.Proposed: 1, fills.Contradicted: 1}, upcoming.Places)
	s.Equal([]int{1, 0, 0}, []int{upcoming.PlaceCities, upcoming.PlaceStateOnly, upcoming.PlaceCountryOnly})
	s.Equal(1, others.PlaceCountryOnly)
	s.Len(r.Sample.Entries, 3)
	s.Contains(printed.String(), "Nothing was written to the database.")
	s.Contains(printed.String(), "https://instagram.com/sun.band")

	s.ErrorContains(run(context.Background(), s.readOnly, "test", opts, &printed), "already exists")
}

func (s *RunSuite) TestTheCommandsSessionCannotWrite() {
	s.ErrorContains(s.readOnly.Exec(`UPDATE artists SET name = name`).Error, "read-only transaction")
}
