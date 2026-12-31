package catalog

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

type placeholderFixture struct {
	Names []string `json:"names"`
	Cases []struct {
		Name        string `json:"name"`
		Placeholder bool   `json:"placeholder"`
	} `json:"cases"`
}

func readPlaceholderFixture(t *testing.T) (fixture placeholderFixture) {
	raw, err := os.ReadFile("testdata/placeholder_artist_names.json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &fixture))
	return fixture
}

// The fixture is also read by the ph CLI's and the frontend's tests, which hold
// their own copies of the list to it.
func TestPlaceholderArtistNames_MatchTheSharedFixture(t *testing.T) {
	fixture := readPlaceholderFixture(t)
	assert.Equal(t, fixture.Names, placeholderArtistNames)
	require.NotEmpty(t, fixture.Cases)
	for _, c := range fixture.Cases {
		assert.Equal(t, c.Placeholder, IsPlaceholderArtistName(c.Name), "%q", c.Name)
	}
}

func TestCreditNamesPlaceholder(t *testing.T) {
	for credit, want := range map[string]bool{
		"Various Artists":          true,
		"Preymo & Various Artists": true,
		"Boris, Unknown Artist":    true,
		"Boris & Merzbow":          false,
		"Untitled Band":            false,
		"":                         false,
	} {
		assert.Equal(t, want, CreditNamesPlaceholder(credit), "%q", credit)
	}
}

// A release link names no artist: a compilation play keeps its release while its
// artist stays unlinked.
func TestPickReleaseLink_PlaceholderCreditStillLinksACompilation(t *testing.T) {
	candidates := []releaseLinkCandidate{{ReleaseID: 10, Credits: []releaseCredit{{ArtistID: 1, ArtistName: "Various Artists"}}}}
	assert.NotNil(t, pickReleaseLink(nil, "Various Artists", candidates))
}

// An artist row exists for every placeholder name, and an alias spells one, so
// each path has something to resolve to.
func (suite *RadioMatchingIntegrationTestSuite) seedPlaceholderPlays() (plays []uint, control uint, controlArtist uint) {
	episodeID := suite.createStationShowEpisode()
	for i, name := range placeholderArtistNames {
		// No slug: "v/a" and "va" share one.
		suite.Require().NoError(suite.db.Create(&catalogm.Artist{Name: name}).Error)
		plays = append(plays, suite.createPlay(episodeID, i+1, name, nil, nil).ID)
	}
	alias := suite.createArtist("Some Band")
	suite.createAlias(alias.ID, "[Unknown]")
	unknownBand := suite.createArtist("The Unknown")
	return plays, suite.createPlay(episodeID, 50, "the unknown", nil, nil).ID, unknownBand.ID
}

func (suite *RadioMatchingIntegrationTestSuite) TestPlaceholderCredit_BulkLinkSkipsEveryName() {
	const mbid = "4e46dd54-81a6-4a75-a666-d0e447861e3f"
	plays, control, controlArtist := suite.seedPlaceholderPlays()
	suite.Require().NoError(suite.db.Exec("UPDATE artists SET musicbrainz_artist_id = ? WHERE name = 'various artists'", mbid).Error)
	suite.Require().NoError(suite.db.Exec("UPDATE radio_plays SET musicbrainz_artist_id = ? WHERE id = ?", mbid, plays[0]).Error)

	bulk, err := suite.engine.BulkLinkUnmatchedArtistPlays(context.Background())
	suite.Require().NoError(err)

	suite.Equal(int64(1), bulk.TotalLinked(), "only the control play")
	for i, id := range plays {
		suite.Nil(suite.reloadPlay(id).ArtistID, placeholderArtistNames[i])
	}
	suite.Require().NotNil(suite.reloadPlay(control).ArtistID)
	suite.Equal(controlArtist, *suite.reloadPlay(control).ArtistID)
}

func (suite *RadioMatchingIntegrationTestSuite) TestPlaceholderCredit_MatcherLinksNoName() {
	const mbid = "4e46dd54-81a6-4a75-a666-d0e447861e3f"
	plays, control, controlArtist := suite.seedPlaceholderPlays()
	suite.Require().NoError(suite.db.Exec("UPDATE artists SET musicbrainz_artist_id = ? WHERE name = 'various artists'", mbid).Error)
	suite.Require().NoError(suite.db.Exec("UPDATE radio_plays SET musicbrainz_artist_id = ? WHERE id = ?", mbid, plays[0]).Error)

	var all []catalogm.RadioPlay
	suite.Require().NoError(suite.db.Find(&all).Error)
	_, err := suite.engine.matchPlays(all)
	suite.Require().NoError(err)

	for i, id := range plays {
		got := suite.reloadPlay(id)
		suite.Nil(got.ArtistID, placeholderArtistNames[i])
		suite.Equal(catalogm.RadioPlayMatchStateNoMatch, got.MatchState, placeholderArtistNames[i])
	}
	suite.Require().NotNil(suite.reloadPlay(control).ArtistID)
	suite.Equal(controlArtist, *suite.reloadPlay(control).ArtistID)
}

// An artist named by a placeholder is not reached through the MusicBrainz id it
// carries, whatever the play's credit says.
func (suite *RadioMatchingIntegrationTestSuite) TestPlaceholderArtist_IsNotReachedByMBID() {
	mbid := "4e46dd54-81a6-4a75-a666-d0e447861e3f"
	suite.Require().NoError(suite.db.Create(&catalogm.Artist{Name: "Various Artists", MusicBrainzArtistID: &mbid}).Error)
	episodeID := suite.createStationShowEpisode()
	for i, credit := range []string{"V.A.", "Preymo & Various Artists"} {
		play := suite.createPlay(episodeID, i+1, credit, nil, nil)
		suite.Require().NoError(suite.db.Model(play).Update("musicbrainz_artist_id", mbid).Error)
		play.MusicBrainzArtistID = &mbid

		bulk, err := suite.engine.BulkLinkUnmatchedArtistPlays(context.Background())
		suite.Require().NoError(err)
		suite.Zero(bulk.TotalLinked(), credit)
		suite.False(suite.engine.matchPlay(play), credit)
		suite.Nil(suite.reloadPlay(play.ID).ArtistID, credit)
	}
}

// radio_normalize_name drops the characters it cannot fold, so these names have
// a placeholder's key without being one.
func (suite *RadioMatchingIntegrationTestSuite) TestPlaceholderKey_NameWithNonLatinTextStillLinks() {
	artist := suite.createArtist("Untitled 東京")
	episodeID := suite.createStationShowEpisode()
	play := suite.createPlay(episodeID, 1, "Untitled 東京", nil, nil)

	bulk, err := suite.engine.BulkLinkUnmatchedArtistPlays(context.Background())
	suite.Require().NoError(err)
	suite.Equal(int64(1), bulk.NameLinked)
	suite.Equal(artist.ID, *suite.reloadPlay(play.ID).ArtistID)
}

// Such a credit shares its key with the artist named by the placeholder, which
// neither receives the play nor makes the real artist's match ambiguous.
func (suite *RadioMatchingIntegrationTestSuite) TestPlaceholderKey_DoesNotReachThePlaceholderArtist() {
	suite.createArtist("Unknown")
	aliased := suite.createArtist("Some Band")
	suite.createAlias(aliased.ID, "[TBA]")
	// No slug: the two would share one.
	suite.Require().NoError(suite.db.Create(&catalogm.Artist{Name: "Untitled"}).Error)
	real := &catalogm.Artist{Name: "Untitled 東京"}
	suite.Require().NoError(suite.db.Create(real).Error)
	episodeID := suite.createStationShowEpisode()
	byName := suite.createPlay(episodeID, 1, "Unknown 不明", nil, nil)
	byAlias := suite.createPlay(episodeID, 2, "TBA 東京", nil, nil)
	own := suite.createPlay(episodeID, 3, "Untitled 東京", nil, nil)

	bulk, err := suite.engine.BulkLinkUnmatchedArtistPlays(context.Background())
	suite.Require().NoError(err)
	suite.Equal(int64(1), bulk.TotalLinked())
	suite.Nil(suite.reloadPlay(byName.ID).ArtistID)
	suite.Nil(suite.reloadPlay(byAlias.ID).ArtistID)
	suite.Require().NotNil(suite.reloadPlay(own.ID).ArtistID)
	suite.Equal(real.ID, *suite.reloadPlay(own.ID).ArtistID)
}

func (suite *RadioMatchingIntegrationTestSuite) TestPlaceholderCredit_OrdinaryArtistsMBIDDoesNotLink() {
	mbid := "a74b1b7f-71a5-4011-9441-d0b5e4122711"
	suite.Require().NoError(suite.db.Create(&catalogm.Artist{Name: "Real Band", MusicBrainzArtistID: &mbid}).Error)
	play := suite.createPlay(suite.createStationShowEpisode(), 1, "Unknown Artist", nil, nil)
	suite.Require().NoError(suite.db.Model(play).Update("musicbrainz_artist_id", mbid).Error)
	play.MusicBrainzArtistID = &mbid

	bulk, err := suite.engine.BulkLinkUnmatchedArtistPlays(context.Background())
	suite.Require().NoError(err)
	suite.Zero(bulk.TotalLinked())
	suite.False(suite.engine.matchPlay(play))
}

// placeholderNameSQL and IsPlaceholderArtistName are one rule.
func (suite *RadioMatchingIntegrationTestSuite) TestPlaceholderNameSQL_AgreesWithGo() {
	for _, c := range readPlaceholderFixture(suite.T()).Cases {
		var got bool
		suite.Require().NoError(suite.db.Raw(
			"SELECT "+placeholderNameSQL("n.name")+" FROM (SELECT ?::text AS name) n", c.Name).Scan(&got).Error)
		suite.Equal(c.Placeholder, got, "%q", c.Name)
	}
}

// Both sides of the bulk pass share the key "unknown", and neither is a
// placeholder.
func (suite *RadioMatchingIntegrationTestSuite) TestPlaceholderKey_FoldedLetterStillLinks() {
	act := suite.createArtist("Unknøwn")
	play := suite.createPlay(suite.createStationShowEpisode(), 1, "Unknøwn", nil, nil)
	_, err := suite.engine.BulkLinkUnmatchedArtistPlays(context.Background())
	suite.Require().NoError(err)
	suite.Require().NotNil(suite.reloadPlay(play.ID).ArtistID)
	suite.Equal(act.ID, *suite.reloadPlay(play.ID).ArtistID)
}

func (suite *RadioMatchingIntegrationTestSuite) TestPlaceholderCredit_NowPlayingLinksNothing() {
	suite.createArtist("Various Artists")
	band := suite.createArtist("The Unknown")
	svc := NewRadioService(suite.db)
	suite.Nil(svc.buildLiveTrack(&RadioPlayImport{ArtistName: "Various Artists"}).ArtistID)
	suite.Equal(band.ID, *svc.buildLiveTrack(&RadioPlayImport{ArtistName: "The Unknown"}).ArtistID)
	recent := svc.liveRecentArtists(&RadioLiveNowPlaying{RecentTracks: []RadioPlayImport{{ArtistName: "Various Artists"}}})
	suite.Require().Len(recent, 1)
	suite.Nil(recent[0].ArtistID)
}

func (suite *RadioMatchingIntegrationTestSuite) TestPlaceholderCredit_RematchByNameLinksNothing() {
	plays, _, _ := suite.seedPlaceholderPlays()
	for _, name := range placeholderArtistNames {
		result, err := suite.engine.MatchUnmatchedPlaysForArtistName(name)
		suite.Require().NoError(err)
		suite.Zero(result.Matched, name)
	}
	for _, id := range plays {
		suite.Nil(suite.reloadPlay(id).ArtistID)
	}
}

func (suite *RadioMatchingIntegrationTestSuite) TestPlaceholderCredit_JoinedCreditLinksTheNamedPartOnly() {
	suite.createArtist("Various Artists")
	episodeID := suite.createStationShowEpisode()
	play := suite.createPlay(episodeID, 1, "Preymo & Various Artists", nil, nil)

	suite.False(suite.engine.matchPlay(play))
	suite.Nil(suite.reloadPlay(play.ID).ArtistID)

	preymo := suite.createArtist("Preymo")
	suite.True(suite.engine.matchPlay(play))
	suite.Equal(preymo.ID, *suite.reloadPlay(play.ID).ArtistID)
}

func (suite *RadioMatchingIntegrationTestSuite) TestPlaceholderCredit_AdminLinksByIDStillWork() {
	various := suite.createArtist("Various Artists")
	episodeID := suite.createStationShowEpisode()
	one := suite.createPlay(episodeID, 1, "Various Artists", nil, nil)
	svc := NewRadioService(suite.db)

	suite.Require().NoError(svc.LinkPlay(one.ID, &contracts.LinkPlayRequest{ArtistID: &various.ID}))
	suite.Equal(various.ID, *suite.reloadPlay(one.ID).ArtistID)

	two := suite.createPlay(episodeID, 2, "Various Artists", nil, nil)
	result, err := svc.BulkLinkPlays(&contracts.BulkLinkRequest{ArtistName: "Various Artists", ArtistID: various.ID})
	suite.Require().NoError(err)
	suite.Equal(1, result.Updated)
	suite.Equal(various.ID, *suite.reloadPlay(two.ID).ArtistID)
}

func (s *RadioCandidatesIntegrationSuite) TestPlaceholderNamesAreNotCandidates() {
	// No exclusion rule names TBA: the placeholder list keeps it out.
	s.addAcross(candidatePlay{artist: "TBA"}, 5)
	s.NotContains(s.all(), "tba")
	// Not a placeholder: only its key equals one.
	s.addAcross(candidatePlay{artist: "TBA 東京"}, 3)
	s.Require().Contains(s.all(), "tba")
	s.Equal(6, s.all()["tba"].PlayCount, "the TBA plays are not counted with it")
	s.createArtist("Some Band", nil)
	s.Require().NoError(s.db.Exec("INSERT INTO artist_aliases (artist_id, alias) SELECT id, '[TBA]' FROM artists WHERE name = 'Some Band'").Error)
	placeholder := catalogm.Artist{Name: "TBA"}
	s.Require().NoError(s.db.Create(&placeholder).Error)
	s.Require().NoError(s.db.Exec("UPDATE radio_plays SET artist_id = ? WHERE id = (SELECT min(id) FROM radio_plays WHERE artist_name = 'TBA')", placeholder.ID).Error)
	s.Require().Contains(s.all(), "tba", "neither the artist TBA nor a play linked to it is this act")
	s.Equal("TBA 東京", s.all()["tba"].DisplayName, "the evidence leaves the TBA plays out too")

	s.Require().NoError(s.db.Create(&catalogm.Artist{Name: "TBA 東京"}).Error)
	s.NotContains(s.all(), "tba", "the catalog has the artist")

	var known []string
	s.Require().NoError(s.db.Raw(radioCatalogNamesSQL, pq.StringArray{"tba", "t nobody"}).Scan(&known).Error)
	s.Empty(known, "no artist makes the placeholder part of a joined credit known")
}

func (s *FindOrCreateArtistTestSuite) TestPlaceholderNameIsRefusedWhetherOrNotAnArtistCarriesIt() {
	refuse := func(name string) {
		_, created, err := FindOrCreateArtistTx(s.db, name, nil)
		var artistErr *apperrors.ArtistError
		s.Require().ErrorAs(err, &artistErr, name)
		s.Equal(apperrors.CodeArtistPlaceholderName, artistErr.Code)
		s.False(created)
	}
	for _, name := range placeholderArtistNames {
		refuse(name)
		_, created, err := FindOrCreateBillArtistTx(s.db, name, nil)
		s.Require().NoError(err)
		s.True(created, "a bill creates %q", name)
		refuse(name)
	}
	_, created, err := FindOrCreateArtistTx(s.db, "Untitled Band", nil)
	s.Require().NoError(err)
	s.True(created)
}

func (suite *ArtistServiceIntegrationTestSuite) TestPlaceholderName_IsNeitherAnArtistNorAnAlias() {
	var artistErr *apperrors.ArtistError
	_, err := suite.artistService.CreateArtist(&contracts.CreateArtistRequest{Name: "Various Artists"})
	suite.Require().ErrorAs(err, &artistErr)
	suite.Equal(apperrors.CodeArtistPlaceholderName, artistErr.Code)

	act, err := suite.artistService.CreateArtist(&contracts.CreateArtistRequest{Name: "TBD", BillAct: true})
	suite.Require().NoError(err)
	suite.Equal("TBD", act.Name)

	artist, err := suite.artistService.CreateArtist(&contracts.CreateArtistRequest{Name: "Alias Holder"})
	suite.Require().NoError(err)
	_, err = suite.artistService.AddArtistAlias(artist.ID, "V/A")
	suite.Require().ErrorAs(err, &artistErr)
	suite.Equal(apperrors.CodeArtistPlaceholderName, artistErr.Code)
}

// Bills keep placeholder acts: the first bill to name one creates it, the next
// links the same artist, and an edit keeps it.
func (suite *ShowServiceIntegrationTestSuite) TestPlaceholderActsStayOnTheBill() {
	bill := []contracts.CreateShowArtist{{Name: "Headline Act", IsHeadliner: boolPtr(true)}}
	want := []string{"Headline Act"}
	for _, name := range placeholderArtistNames {
		bill = append(bill, contracts.CreateShowArtist{Name: name})
		want = append(want, name)
	}
	names := func(acts []contracts.ArtistResponse) []string {
		out := make([]string, len(acts))
		for i, a := range acts {
			out[i] = a.Name
		}
		return out
	}

	first := suite.createTestShow(func(r *contracts.CreateShowRequest) { r.Artists = bill })
	suite.Equal(want, names(first.Artists))
	second := suite.createTestShow(func(r *contracts.CreateShowRequest) {
		r.EventDate = r.EventDate.Add(24 * time.Hour)
		r.Artists = bill
	})
	suite.Equal(want, names(second.Artists))
	suite.Equal(first.Artists[7].ID, second.Artists[7].ID)

	only := suite.createTestShow(func(r *contracts.CreateShowRequest) {
		r.EventDate = r.EventDate.Add(48 * time.Hour)
		r.Artists = []contracts.CreateShowArtist{{Name: "TBA"}}
	})
	suite.Equal([]string{"TBA"}, names(only.Artists))

	edited, _, err := suite.showService.UpdateShowWithRelations(only.ID, &contracts.UpdateShowRequest{}, nil, bill, deleteAsAdmin())
	suite.Require().NoError(err)
	suite.Equal(want, names(edited.Artists))
}
