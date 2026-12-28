package main

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	"psychic-homily-backend/cmd/propose-musicbrainz-ids/proposals"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/mbdump/mbdumptest"
	"psychic-homily-backend/internal/testutil"
)

const (
	sunID   = "60000000-0000-4000-8000-000000000001"
	moonID  = "60000000-0000-4000-8000-000000000002"
	starID  = "60000000-0000-4000-8000-000000000003"
	twinAID = "60000000-0000-4000-8000-000000000004"
	twinBID = "60000000-0000-4000-8000-000000000005"
	peerID  = "60000000-0000-4000-8000-000000000006"
	echoID  = "60000000-0000-4000-8000-000000000007"

	echoOldID = "60000000-0000-4000-8000-0000000000a7"
)

type RunSuite struct {
	suite.Suite
	testDB *testutil.TestDatabase
	db     *gorm.DB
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
}

func (s *RunSuite) TearDownTest() { s.testDB.Cleanup() }

func ptr[T any](v T) *T { return &v }

func (s *RunSuite) artist(name string, change func(*catalogm.Artist)) uint {
	a := catalogm.Artist{Name: name, Slug: ptr(name)}
	if change != nil {
		change(&a)
	}
	s.Require().NoError(s.db.Create(&a).Error)
	return a.ID
}

// show books artists in a new room days from now, before now when negative.
func (s *RunSuite) show(days int, city, state string, status catalogm.ShowStatus, cancelled bool, artists ...uint) {
	venue := catalogm.Venue{Name: city + state + time.Now().String(), City: city, State: state}
	s.Require().NoError(s.db.Create(&venue).Error)
	show := catalogm.Show{EventDate: time.Now().UTC().AddDate(0, 0, days), Status: status, IsCancelled: cancelled}
	s.Require().NoError(s.db.Create(&show).Error)
	s.Require().NoError(s.db.Create(&catalogm.ShowVenue{ShowID: show.ID, VenueID: venue.ID}).Error)
	for _, a := range artists {
		s.Require().NoError(s.db.Create(&catalogm.ShowArtist{ShowID: show.ID, ArtistID: a}).Error)
	}
}

// release gives the artist a release on a new label, with what each source says.
func (s *RunSuite) release(artist uint, label string, sources ...string) {
	r := catalogm.Release{Title: "On " + label, Slug: ptr("on " + label)}
	s.Require().NoError(s.db.Create(&r).Error)
	l := catalogm.Label{Name: label, Slug: ptr(label)}
	s.Require().NoError(s.db.Create(&l).Error)
	s.Require().NoError(s.db.Create(&catalogm.ArtistRelease{ArtistID: artist, ReleaseID: r.ID, Role: catalogm.ArtistReleaseRoleMain}).Error)
	s.Require().NoError(s.db.Create(&catalogm.ReleaseLabel{ReleaseID: r.ID, LabelID: l.ID}).Error)
	for _, source := range sources {
		s.Require().NoError(s.db.Create(&catalogm.ReleaseLabelAssertion{ReleaseID: r.ID, LabelID: l.ID, Source: source}).Error)
	}
}

func (s *RunSuite) download() string {
	return mbdumptest.Write(s.T(), mbdumptest.Dump{
		Artists: map[int]string{1: sunID, 2: moonID, 3: starID, 4: twinAID, 5: twinBID, 6: peerID, 7: echoID},
		Merged:  map[string]int{echoOldID: 7},
		Names:   map[int]string{1: "Sun", 2: "Moon", 3: "Star", 4: "Twin", 5: "TWIN", 6: "Peer", 7: "Echo"},
		Details: map[int]mbdumptest.Detail{2: {Area: 13, Comment: "the Oregon one"}, 7: {Area: 13}},
		Areas: []mbdumptest.Area{
			{ID: 11, Name: "United States", Type: mbdumptest.Country},
			{ID: 12, Name: "Oregon", Type: mbdumptest.Subdivision, Within: 11},
			{ID: 13, Name: "Portland", Type: mbdumptest.City, Within: 12},
		},
		URLs:  []mbdumptest.URL{{Artist: 1, URL: "https://www.instagram.com/sun.band/"}, {Artist: 3, URL: "https://star.bandcamp.com/"}},
		Links: []mbdumptest.Link{{Kind: mbdumptest.MemberOfBand, A: 6, B: 2}},
		Labels: []mbdumptest.Label{
			{ID: 21, MBID: "60000000-0000-4000-8000-000000000021", Name: "A Label"},
			{ID: 22, MBID: "60000000-0000-4000-8000-000000000022", Name: "Said By MusicBrainz"},
			{ID: 23, MBID: "60000000-0000-4000-8000-000000000023", Name: "Said By Both"},
			{ID: 24, MBID: "60000000-0000-4000-8000-000000000024", Name: "Said By Nobody"},
		},
		Releases: []mbdumptest.Release{
			{ID: 31, MBID: "60000000-0000-4000-8000-000000000031", Album: 900001, Credits: []int{2}, Labels: []mbdumptest.ReleaseLabel{{Label: 21}}},
			{ID: 32, MBID: "60000000-0000-4000-8000-000000000032", Album: 900001, Credits: []int{7}, Labels: []mbdumptest.ReleaseLabel{{Label: 22}, {Label: 23}, {Label: 24}}},
		},
	})
}

func (s *RunSuite) TestRun() {
	approved := catalogm.ShowStatusApproved
	star := s.artist("Star", func(a *catalogm.Artist) {
		a.Social.Bandcamp, a.DataSource = ptr("https://star.bandcamp.com"), ptr(catalogm.DataSourceMusicBrainz)
	})
	s.Require().NoError(s.db.Create(&catalogm.ArtistLinkSuggestion{ArtistID: star, Platform: "bandcamp", URL: "https://star.bandcamp.com/",
		Source: catalogm.LinkSuggestionSourceMusicBrainz, Confidence: "review", Status: catalogm.LinkSuggestionStatusAccepted}).Error)
	sun := s.artist("Sun", func(a *catalogm.Artist) { a.Social.Instagram = ptr("@sun.band") })
	moon := s.artist("Moon", func(a *catalogm.Artist) { a.City, a.State = ptr("Portland"), ptr("OR") })
	twin := s.artist("Twin", nil)
	event := s.artist("An Evening at the Hall", nil)
	peer := s.artist("Peer", func(a *catalogm.Artist) { a.MusicBrainzArtistID = ptr(peerID) })
	past := s.artist("Past", nil)
	cancelled := s.artist("Cancelled", nil)
	pending := s.artist("Pending", nil)
	s.artist("No Show", nil)
	// Holds the id MusicBrainz merged into Echo's, as someone typed it.
	holder := s.artist("Echo Holder", func(a *catalogm.Artist) { a.MusicBrainzArtistID = ptr(strings.ToUpper(echoOldID)) })
	echo := s.artist("Echo", func(a *catalogm.Artist) {
		a.City, a.State, a.DataSource = ptr("Portland"), ptr("OR"), ptr(catalogm.DataSourceMusicBrainz)
	})
	s.show(20, "Austin", "TX", approved, false, echo)
	s.release(echo, "Said By MusicBrainz", catalogm.ConnectionFactSourceMusicBrainz)
	s.release(echo, "Said By Both", catalogm.ConnectionFactSourceMusicBrainz, catalogm.ConnectionFactSourceBandcamp)
	s.release(echo, "Said By Nobody")

	s.show(9, "Austin", "TX", approved, false, star)
	s.show(5, "Austin", "TX", approved, false, twin, event)
	s.show(3, "Portland", "OR", approved, false, moon, peer)
	s.show(8, "Austin", "TX", approved, false, moon)
	s.show(4, "Austin", "TX", approved, false, sun)
	s.show(-1, "Austin", "TX", approved, false, past, sun)
	s.show(2, "Austin", "TX", approved, true, cancelled, sun)
	s.show(1, "Austin", "TX", catalogm.ShowStatusPending, false, pending, star)
	label := catalogm.Label{Name: "A Label", Slug: ptr("a-label")}
	s.Require().NoError(s.db.Create(&label).Error)
	s.Require().NoError(s.db.Create(&catalogm.ArtistLabel{ArtistID: moon, LabelID: label.ID, Source: catalogm.ConnectionFactSourceUnknown}).Error)

	var before, after string
	const state = `SELECT coalesce(string_agg(a::text, E'\n' ORDER BY id), '') FROM artists a`
	s.Require().NoError(s.db.Raw(state).Scan(&before).Error)

	out := filepath.Join(s.T().TempDir(), "report.json")
	opts := options{dumpDir: s.download(), outPath: out}
	var printed bytes.Buffer
	s.Require().NoError(run(context.Background(), s.db, "test", opts, &printed))

	s.Require().NoError(s.db.Raw(state).Scan(&after).Error)
	s.Equal(before, after, "no artist changed, the name-only one included")

	r, err := proposals.Read(out)
	s.Require().NoError(err, "the reader accepts what this command writes")
	s.True(r.DryRun)

	var order []uint
	byID := map[uint]entry{}
	for _, e := range r.Artists {
		order = append(order, e.ArtistID)
		byID[e.ArtistID] = e
	}
	s.Equal([]uint{moon, sun, twin, event, star, echo}, order, "approved, uncancelled and still to come, the soonest first")

	s.Equal(tierLink, byID[sun].Tier)
	s.Equal(sunID, byID[sun].Proposed.MBID)

	m := byID[moon]
	s.Equal(tierFact, m.Tier)
	s.Equal(moonID, m.Proposed.MBID)
	s.Equal("Portland, Oregon, United States", m.Proposed.Place)
	s.Equal("the Oregon one", m.Proposed.Disambiguation)
	s.Equal([]string{forSharedBill, forSharedLabel, forShowsAtHome, forStoredPlace}, kinds(m.Proposed.For))

	s.Equal(tierName, byID[star].Tier, "a link accepted from MusicBrainz proves nothing")
	s.Equal([]string{forStreaming}, kinds(byID[star].Proposed.NotCounted))
	s.Equal("not applied: only the name agrees", byID[star].Status)
	s.Equal(outcomeSeveral, byID[twin].Outcome)
	s.Nil(byID[twin].Proposed)
	s.Len(byID[twin].SameName, 2)
	s.Equal(outcomeNoMatch, byID[event].Outcome)

	e := byID[echo].Proposed
	s.Require().NotNil(e)
	s.Equal([]evidence{{Kind: againstIDInUse, Text: fmt.Sprintf("our artist %d, Echo Holder, already has this id", holder)}}, e.Against)
	s.Equal([]string{forSharedLabel, forStoredPlace}, kinds(e.NotCounted))
	s.Len(e.NotCounted, 2)
	s.Contains(e.NotCounted[1].Text, "Said By MusicBrainz")
	s.Len(e.For, 2)
	s.Contains(e.For[0].Text, "Said By Both")
	s.Contains(e.For[1].Text, "Said By Nobody")

	s.Equal(6, r.Counts.Artists)
	s.Equal([]int{1, 2, 1}, []int{r.Counts.Tiers[0].Artists, r.Counts.Tiers[1].Artists, r.Counts.Tiers[2].Artists})
	s.Equal(map[string]int{forLink: 1}, r.Counts.Tiers[0].OnlyFor)
	s.Equal(map[string]int{forSharedLabel: 1}, r.Counts.Tiers[1].OnlyFor)
	s.Len(r.Sample.Entries, 3)
	s.Contains(r.Database, "cluster ")
	s.Equal("Sun", r.Sample.Entries[0].Name)
	s.Contains(printed.String(), "Nothing was written to the database.")
	s.Contains(printed.String(), "shares a bill")

	s.ErrorContains(run(context.Background(), s.db, "test", opts, &printed), "already exists")
}

func (s *RunSuite) TestLoadSnapshot_RefusesAWritableTransaction() {
	s.Require().NoError(s.db.Transaction(func(tx *gorm.DB) error {
		_, err := loadSnapshot(tx)
		s.ErrorContains(err, "not read-only")
		return nil
	}))
}
