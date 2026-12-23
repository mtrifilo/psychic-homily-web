package catalog

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/testutil"
)

// LabelProfileIntegrationTestSuite runs GetLabelProfile against real Postgres
// with every migration applied.
type LabelProfileIntegrationTestSuite struct {
	suite.Suite
	testDB       *testutil.TestDatabase
	db           *gorm.DB
	labelService *LabelService
	radioService *RadioService
	seq          int
}

func TestLabelProfileIntegrationTestSuite(t *testing.T) {
	suite.Run(t, new(LabelProfileIntegrationTestSuite))
}

func (suite *LabelProfileIntegrationTestSuite) SetupSuite() {
	suite.testDB = testutil.SetupTestPostgres(suite.T())
	suite.db = suite.testDB.DB
	suite.labelService = &LabelService{db: suite.db}
	suite.radioService = &RadioService{db: suite.db}
}

func (suite *LabelProfileIntegrationTestSuite) TearDownSuite() {
	suite.testDB.Cleanup()
}

func (suite *LabelProfileIntegrationTestSuite) SetupTest() {
	sqlDB, err := suite.db.DB()
	suite.Require().NoError(err)
	// FK-safe order. Migrations seed radio stations, which the station tests
	// must not inherit.
	for _, table := range []string{
		"radio_artist_affinity", "radio_plays", "radio_episodes", "radio_shows",
		"radio_stations", "radio_networks", "release_labels", "artist_labels",
		"labels", "artist_releases", "releases", "venues", "artists",
	} {
		_, err := sqlDB.Exec("DELETE FROM " + table)
		suite.Require().NoError(err, "clean %s", table)
	}
}

func (suite *LabelProfileIntegrationTestSuite) label(name string) *contracts.LabelDetailResponse {
	resp, err := suite.labelService.CreateLabel(&contracts.CreateLabelRequest{Name: name})
	suite.Require().NoError(err)
	return resp
}

// artist seeds an artist at a home place, with its metro stored the way the
// write path stores it. An empty city leaves the artist with no location.
func (suite *LabelProfileIntegrationTestSuite) artist(city, state string) *catalogm.Artist {
	suite.seq++
	a := &catalogm.Artist{Name: fmt.Sprintf("Profile Artist %d", suite.seq)}
	if city != "" {
		a.City, a.State, a.Metro = stringPtr(city), stringPtr(state), seedMetro(city, state)
	}
	suite.Require().NoError(suite.db.Create(a).Error)
	return a
}

// artistNullMetro seeds an artist whose home place pins a CBSA but whose metro
// column the backfill has not filled.
func (suite *LabelProfileIntegrationTestSuite) artistNullMetro(city, state string) *catalogm.Artist {
	suite.Require().NotNil(seedMetro(city, state))
	suite.seq++
	a := &catalogm.Artist{Name: fmt.Sprintf("Profile Artist %d", suite.seq), City: stringPtr(city), State: stringPtr(state)}
	suite.Require().NoError(suite.db.Create(a).Error)
	suite.Require().Nil(a.Metro)
	return a
}

func (suite *LabelProfileIntegrationTestSuite) sign(labelID uint, artists ...*catalogm.Artist) {
	for _, a := range artists {
		suite.Require().NoError(suite.db.Exec(
			"INSERT INTO artist_labels (artist_id, label_id, source) VALUES (?, ?, 'unknown')", a.ID, labelID).Error)
	}
}

// signedIn seeds n artists at a place and signs them to the label.
func (suite *LabelProfileIntegrationTestSuite) signedIn(labelID uint, n int, city, state string) []*catalogm.Artist {
	out := make([]*catalogm.Artist, n)
	for i := range out {
		out[i] = suite.artist(city, state)
	}
	suite.sign(labelID, out...)
	return out
}

// scene gives a place enough verified rooms for its scene page to serve.
func (suite *LabelProfileIntegrationTestSuite) scene(city, state string) {
	for i := 0; i < sceneMinVenues; i++ {
		suite.seq++
		v := &catalogm.Venue{
			Name: fmt.Sprintf("Room %d", suite.seq), City: city, State: state,
			Metro: seedMetro(city, state), Verified: true,
		}
		suite.Require().NoError(suite.db.Create(v).Error)
		suite.Require().NoError(suite.db.Model(v).Update("verified", true).Error)
	}
}

func (suite *LabelProfileIntegrationTestSuite) profile(labelID uint) *contracts.LabelProfile {
	p, err := suite.labelService.GetLabelProfile(labelID)
	suite.Require().NoError(err)
	suite.Require().NotNil(p)
	suite.Require().NotNil(p.BasedIn, "based_in must be [] when empty, never null")
	suite.Require().NotNil(p.HeardOn, "heard_on must be [] when empty, never null")
	suite.Require().NotNil(p.LabelMates, "label_mates must be [] when empty, never null")
	return p
}

// countingLogger counts the statements gorm runs through it.
type countingLogger struct {
	gormlogger.Interface
	n *int
}

func (l countingLogger) Trace(context.Context, time.Time, func() (string, int64), error) { *l.n++ }

func basedInSummary(p *contracts.LabelProfile) []string {
	out := []string{}
	for _, s := range p.BasedIn {
		out = append(out, fmt.Sprintf("%s=%d", s.Slug, s.ArtistCount))
	}
	return out
}

// ---------------------------------------------------------------------------
// Empty and missing
// ---------------------------------------------------------------------------

func (suite *LabelProfileIntegrationTestSuite) TestEmptyLabel_AllListsEmpty() {
	label := suite.label("Empty Label")
	p := suite.profile(label.ID)
	suite.Empty(p.BasedIn)
	suite.Empty(p.HeardOn)
	suite.Empty(p.LabelMates)
}

func (suite *LabelProfileIntegrationTestSuite) TestMissingLabel_NotFound() {
	_, err := suite.labelService.GetLabelProfile(999999)
	var labelErr *apperrors.LabelError
	suite.Require().ErrorAs(err, &labelErr)
	suite.Equal(apperrors.CodeLabelNotFound, labelErr.Code)
}

// ---------------------------------------------------------------------------
// Artists based in
// ---------------------------------------------------------------------------

func (suite *LabelProfileIntegrationTestSuite) TestBasedIn_OneArtistHidesTwoShows() {
	label := suite.label("Threshold Label")
	suite.scene("Phoenix", "AZ")
	suite.scene("Chicago", "IL")
	suite.signedIn(label.ID, 1, "Phoenix", "AZ")
	suite.signedIn(label.ID, 2, "Chicago", "IL")

	p := suite.profile(label.ID)
	suite.Equal([]string{"chicago-il=2"}, basedInSummary(p))
	suite.Equal("Chicago", p.BasedIn[0].City)
	suite.Equal("IL", p.BasedIn[0].State)
}

func (suite *LabelProfileIntegrationTestSuite) TestBasedIn_MostArtistsFirstCappedAtThree() {
	label := suite.label("Cap Label")
	for _, place := range [][2]string{{"Phoenix", "AZ"}, {"Chicago", "IL"}, {"Seattle", "WA"}, {"Denver", "CO"}} {
		suite.scene(place[0], place[1])
	}
	suite.signedIn(label.ID, 2, "Denver", "CO")
	suite.signedIn(label.ID, 4, "Phoenix", "AZ")
	suite.signedIn(label.ID, 2, "Seattle", "WA")
	suite.signedIn(label.ID, 3, "Chicago", "IL")

	p := suite.profile(label.ID)
	// Denver and Seattle tie at 2; the city name breaks it, and the cap drops
	// the fourth.
	suite.Equal([]string{"phoenix-az=4", "chicago-il=3", "denver-co=2"}, basedInSummary(p))
}

func (suite *LabelProfileIntegrationTestSuite) TestBasedIn_MetroRollsUpMemberCities() {
	label := suite.label("Metro Label")
	suite.scene("Phoenix", "AZ")
	suite.signedIn(label.ID, 1, "Tempe", "AZ")
	suite.signedIn(label.ID, 1, "Mesa", "AZ")

	p := suite.profile(label.ID)
	suite.Equal([]string{"phoenix-az=2"}, basedInSummary(p), "Tempe and Mesa are both the Phoenix metro")
}

func (suite *LabelProfileIntegrationTestSuite) TestBasedIn_NullMetroArtistCountsByItsPlace() {
	label := suite.label("Null Metro Label")
	suite.scene("Phoenix", "AZ")
	suite.signedIn(label.ID, 1, "Phoenix", "AZ")
	suite.sign(label.ID, suite.artistNullMetro("Tempe", "AZ"))

	p := suite.profile(label.ID)
	suite.Equal([]string{"phoenix-az=2"}, basedInSummary(p))
}

func (suite *LabelProfileIntegrationTestSuite) TestBasedIn_RosterOnly() {
	label := suite.label("Roster Label")
	suite.scene("Phoenix", "AZ")
	suite.signedIn(label.ID, 1, "Phoenix", "AZ")
	// Based in Phoenix but on no roster, and on another label's roster.
	suite.artist("Phoenix", "AZ")
	other := suite.label("Other Label")
	suite.signedIn(other.ID, 1, "Phoenix", "AZ")
	// A release on the label does not put its artist on the roster.
	releaseArtist := suite.artist("Phoenix", "AZ")
	release := &catalogm.Release{Title: "Licensed Record"}
	suite.Require().NoError(suite.db.Create(release).Error)
	suite.Require().NoError(suite.db.Exec("INSERT INTO artist_releases (artist_id, release_id) VALUES (?, ?)", releaseArtist.ID, release.ID).Error)
	suite.Require().NoError(suite.db.Exec("INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)", release.ID, label.ID).Error)

	suite.Empty(suite.profile(label.ID).BasedIn)
}

func (suite *LabelProfileIntegrationTestSuite) TestBasedIn_MetroWithNoScenePageGivesWayToTheNext() {
	label := suite.label("No Scene Label")
	// Chicago has the most artists but no verified rooms: its page 404s.
	suite.signedIn(label.ID, 5, "Chicago", "IL")
	suite.scene("Phoenix", "AZ")
	suite.scene("Seattle", "WA")
	suite.scene("Denver", "CO")
	suite.scene("Austin", "TX")
	suite.signedIn(label.ID, 4, "Phoenix", "AZ")
	suite.signedIn(label.ID, 3, "Seattle", "WA")
	suite.signedIn(label.ID, 2, "Denver", "CO")
	suite.signedIn(label.ID, 2, "Austin", "TX")

	p := suite.profile(label.ID)
	suite.Equal([]string{"phoenix-az=4", "seattle-wa=3", "austin-tx=2"}, basedInSummary(p))
}

func (suite *LabelProfileIntegrationTestSuite) TestBasedIn_ArtistsWithNoMetroCountNowhere() {
	label := suite.label("Placeless Label")
	suite.signedIn(label.ID, 2, "", "")
	for i := 0; i < 2; i++ {
		suite.seq++
		abroad := &catalogm.Artist{
			Name: fmt.Sprintf("Profile Artist %d", suite.seq),
			City: stringPtr("London"), Country: stringPtr("United Kingdom"),
		}
		suite.Require().NoError(suite.db.Create(abroad).Error)
		suite.sign(label.ID, abroad)
	}
	suite.Empty(suite.profile(label.ID).BasedIn)
}

// A roster spread over many metros reads with the same number of statements as
// a small one: the scene lookups are bounded by the cap, not the roster.
func (suite *LabelProfileIntegrationTestSuite) TestProfile_StatementCountDoesNotGrowWithTheRoster() {
	for _, place := range [][2]string{{"Phoenix", "AZ"}, {"Chicago", "IL"}, {"Seattle", "WA"}} {
		suite.scene(place[0], place[1])
	}
	small, big := suite.label("Small Label"), suite.label("Spread Label")
	for _, id := range []uint{small.ID, big.ID} {
		suite.signedIn(id, 2, "Phoenix", "AZ")
		suite.signedIn(id, 2, "Chicago", "IL")
		suite.signedIn(id, 2, "Seattle", "WA")
	}
	// Metros with more artists than the three that have scene pages.
	for _, place := range [][2]string{
		{"Denver", "CO"}, {"Austin", "TX"}, {"Portland", "OR"}, {"Atlanta", "GA"},
		{"Nashville", "TN"}, {"Detroit", "MI"}, {"Boston", "MA"}, {"Philadelphia", "PA"},
	} {
		suite.signedIn(big.ID, 5, place[0], place[1])
	}

	statements := func(labelID uint) (int, *contracts.LabelProfile) {
		n := 0
		counted := suite.db.Session(&gorm.Session{NewDB: true, Logger: countingLogger{Interface: suite.db.Logger, n: &n}})
		p, err := (&LabelService{db: counted}).GetLabelProfile(labelID)
		suite.Require().NoError(err)
		return n, p
	}
	smallN, smallP := statements(small.ID)
	bigN, bigP := statements(big.ID)
	suite.NotZero(smallN)
	suite.Equal(smallN, bigN)
	suite.Equal(basedInSummary(smallP), basedInSummary(bigP))
	suite.Len(bigP.BasedIn, 3)
}

// ---------------------------------------------------------------------------
// Heard on
// ---------------------------------------------------------------------------

// plays seeds n plays matched to the label (nil for unmatched) on one station,
// one per episode.
func (suite *LabelProfileIntegrationTestSuite) plays(stationName string, labelID *uint, n int) uint {
	var station catalogm.RadioStation
	err := suite.db.Where("name = ?", stationName).First(&station).Error
	if err != nil {
		resp, createErr := suite.radioService.CreateStation(&contracts.CreateRadioStationRequest{
			Name: stationName, BroadcastType: catalogm.BroadcastTypeBoth,
		})
		suite.Require().NoError(createErr)
		station.ID = resp.ID
	}
	show, err := suite.radioService.CreateShow(station.ID, &contracts.CreateRadioShowRequest{
		Name: fmt.Sprintf("%s show %d", stationName, suite.seq),
	})
	suite.Require().NoError(err)
	suite.seq++
	for i := 0; i < n; i++ {
		ep := &catalogm.RadioEpisode{ShowID: show.ID, AirDate: fmt.Sprintf("2026-01-%02d", i+1)}
		suite.Require().NoError(suite.db.Create(ep).Error)
		title := fmt.Sprintf("Track %d", i)
		suite.Require().NoError(suite.db.Create(&catalogm.RadioPlay{
			EpisodeID: ep.ID, Position: 1, ArtistName: "Someone", TrackTitle: &title, LabelID: labelID,
		}).Error)
	}
	return station.ID
}

func heardOnSummary(p *contracts.LabelProfile) []string {
	out := []string{}
	for _, s := range p.HeardOn {
		out = append(out, fmt.Sprintf("%s=%d", s.StationName, s.PlayCount))
	}
	return out
}

func (suite *LabelProfileIntegrationTestSuite) TestHeardOn_OnePlayHidesTwoShows() {
	label := suite.label("Radio Label")
	suite.plays("WONE", &label.ID, 1)
	suite.plays("WTWO", &label.ID, 2)

	p := suite.profile(label.ID)
	suite.Equal([]string{"WTWO=2"}, heardOnSummary(p))
	suite.NotEmpty(p.HeardOn[0].StationSlug)
	suite.NotZero(p.HeardOn[0].StationID)
}

func (suite *LabelProfileIntegrationTestSuite) TestHeardOn_CountsAcrossShowsMostPlaysFirstCappedAtThree() {
	label := suite.label("Busy Label")
	// Two shows on one station add up to the station's count.
	suite.plays("KAAA", &label.ID, 2)
	suite.plays("KAAA", &label.ID, 3)
	suite.plays("KBBB", &label.ID, 4)
	suite.plays("KDDD", &label.ID, 2)
	suite.plays("KCCC", &label.ID, 2)

	p := suite.profile(label.ID)
	// KCCC and KDDD tie at 2; the name breaks it and the cap drops KDDD.
	suite.Equal([]string{"KAAA=5", "KBBB=4", "KCCC=2"}, heardOnSummary(p))
}

func (suite *LabelProfileIntegrationTestSuite) TestHeardOn_OnlyThisLabelsPlays() {
	label := suite.label("Quiet Label")
	other := suite.label("Loud Label")
	suite.plays("KXXX", &label.ID, 1)
	suite.plays("KXXX", &other.ID, 5)
	suite.plays("KXXX", nil, 5)

	suite.Empty(suite.profile(label.ID).HeardOn)
}

// ---------------------------------------------------------------------------
// Label mates
// ---------------------------------------------------------------------------

func mateSummary(p *contracts.LabelProfile) []string {
	out := []string{}
	for _, m := range p.LabelMates {
		out = append(out, fmt.Sprintf("%s=%d", m.Name, m.SharedArtistCount))
	}
	return out
}

func (suite *LabelProfileIntegrationTestSuite) TestLabelMates_OneSharedHidesTwoShows() {
	label := suite.label("Home Label")
	one := suite.label("One Shared")
	two := suite.label("Two Shared")
	roster := suite.signedIn(label.ID, 3, "", "")
	suite.sign(one.ID, roster[0])
	suite.sign(two.ID, roster[1], roster[2])

	p := suite.profile(label.ID)
	suite.Equal([]string{"Two Shared=2"}, mateSummary(p))
	suite.Equal(two.ID, p.LabelMates[0].ID)
	suite.Equal(two.Slug, p.LabelMates[0].Slug)
}

func (suite *LabelProfileIntegrationTestSuite) TestLabelMates_MostSharedFirstCappedAtFiveAndNeverItself() {
	label := suite.label("Big Label")
	roster := suite.signedIn(label.ID, 8, "", "")
	mates := []struct {
		name   string
		shared int
	}{
		{"Mate F", 2}, {"Mate A", 6}, {"Mate B", 5}, {"Mate C", 4}, {"Mate E", 2}, {"Mate D", 3},
	}
	for _, m := range mates {
		mate := suite.label(m.name)
		suite.sign(mate.ID, roster[:m.shared]...)
	}

	p := suite.profile(label.ID)
	// Mate E and Mate F tie at 2; the name breaks it and the cap drops Mate F.
	suite.Equal([]string{"Mate A=6", "Mate B=5", "Mate C=4", "Mate D=3", "Mate E=2"}, mateSummary(p))
	for _, m := range p.LabelMates {
		suite.NotEqual(label.ID, m.ID, "a label is never its own mate")
	}
}

func (suite *LabelProfileIntegrationTestSuite) TestLabelMates_RosterOnlyOnBothSides() {
	label := suite.label("Roster Side")
	mate := suite.label("Release Side")
	roster := suite.signedIn(label.ID, 2, "", "")
	// Both artists have a release on the other label, but neither is on its
	// roster.
	for _, a := range roster {
		release := &catalogm.Release{Title: fmt.Sprintf("Release by %d", a.ID)}
		suite.Require().NoError(suite.db.Create(release).Error)
		suite.Require().NoError(suite.db.Exec("INSERT INTO artist_releases (artist_id, release_id) VALUES (?, ?)", a.ID, release.ID).Error)
		suite.Require().NoError(suite.db.Exec("INSERT INTO release_labels (release_id, label_id) VALUES (?, ?)", release.ID, mate.ID).Error)
	}

	suite.Empty(suite.profile(label.ID).LabelMates)
}
