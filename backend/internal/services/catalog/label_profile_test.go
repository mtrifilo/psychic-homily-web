package catalog

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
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
		"entity_tags", "tags", "labels", "artist_releases", "releases", "venues", "artists",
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
		suite.room(city, state, seedMetro(city, state))
	}
}

func (suite *LabelProfileIntegrationTestSuite) profile(labelID uint) *contracts.LabelProfile {
	p, err := suite.labelService.GetLabelProfile(labelID)
	suite.Require().NoError(err)
	suite.Require().NotNil(p)
	suite.Require().NotNil(p.Sound, "sound must be [] when empty, never null")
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

// basedInSummary prints a city with a scene page by its slug and any other by
// its name, and its state if it has one, in quotes.
func basedInSummary(p *contracts.LabelProfile) []string {
	out := []string{}
	for _, c := range p.BasedIn {
		place := c.Slug
		if place == "" {
			place = c.City
			if c.State != "" {
				place += ", " + c.State
			}
			place = strconv.Quote(place)
		}
		out = append(out, fmt.Sprintf("%s=%d", place, c.ArtistCount))
	}
	return out
}

// ---------------------------------------------------------------------------
// Empty and missing
// ---------------------------------------------------------------------------

func (suite *LabelProfileIntegrationTestSuite) TestEmptyLabel_AllListsEmpty() {
	label := suite.label("Empty Label")
	p := suite.profile(label.ID)
	suite.Empty(p.Sound)
	suite.Empty(p.BasedIn)
	suite.Empty(p.HeardOn)
	suite.Empty(p.LabelMates)
	suite.Zero(p.LabelMateTotal)
}

func (suite *LabelProfileIntegrationTestSuite) TestMissingLabel_NotFound() {
	_, err := suite.labelService.GetLabelProfile(999999)
	var labelErr *apperrors.LabelError
	suite.Require().ErrorAs(err, &labelErr)
	suite.Equal(apperrors.CodeLabelNotFound, labelErr.Code)
}

// ---------------------------------------------------------------------------
// Sound
// ---------------------------------------------------------------------------

// tag seeds a tag and puts it on the given entities.
func (suite *LabelProfileIntegrationTestSuite) tag(name, category, entityType string, entityIDs ...uint) {
	t := &catalogm.Tag{Name: name, Slug: name, Category: category}
	suite.Require().NoError(suite.db.Create(t).Error)
	suite.seq++
	email := fmt.Sprintf("tagger-%d@test.local", suite.seq)
	user := &authm.User{Email: &email, IsActive: true}
	suite.Require().NoError(suite.db.Create(user).Error)
	for _, id := range entityIDs {
		suite.Require().NoError(suite.db.Create(&catalogm.EntityTag{
			TagID: t.ID, EntityType: entityType, EntityID: id, AddedByUserID: &user.ID,
		}).Error)
	}
}

func soundSummary(p *contracts.LabelProfile) []string {
	out := []string{}
	for _, t := range p.Sound {
		out = append(out, fmt.Sprintf("%s=%d", t.Slug, t.ArtistCount))
	}
	return out
}

func (suite *LabelProfileIntegrationTestSuite) rosterIDs(labelID uint, n int) []uint {
	ids := make([]uint, n)
	for i, a := range suite.signedIn(labelID, n, "", "") {
		ids[i] = a.ID
	}
	return ids
}

func (suite *LabelProfileIntegrationTestSuite) TestSound_MostArtistsFirstWithFloorAndCap() {
	label := suite.label("Tagged Label")
	ids := suite.rosterIDs(label.ID, 4)
	suite.tag("lone", catalogm.TagCategoryGenre, catalogm.TagEntityArtist, ids[0])
	for _, name := range []string{"folk", "emo", "drone", "noise", "zeal"} {
		suite.tag(name, catalogm.TagCategoryGenre, catalogm.TagEntityArtist, ids[:2]...)
	}
	suite.tag("shoegaze", catalogm.TagCategoryGenre, catalogm.TagEntityArtist, ids...)

	// The name breaks the tie at 2, and the cap drops the last of them.
	suite.Equal([]string{"shoegaze=4", "drone=2", "emo=2", "folk=2", "noise=2"}, soundSummary(suite.profile(label.ID)))
}

func (suite *LabelProfileIntegrationTestSuite) TestSound_GenreTagsOfTheRosterOnly() {
	label := suite.label("Genre Label")
	ids := suite.rosterIDs(label.ID, 2)
	suite.tag("phoenix", catalogm.TagCategoryLocale, catalogm.TagEntityArtist, ids...)
	// Carried by two artists, one of them on another label's roster.
	stranger := suite.rosterIDs(suite.label("Elsewhere").ID, 1)
	suite.tag("techno", catalogm.TagCategoryGenre, catalogm.TagEntityArtist, ids[0], stranger[0])
	// Same ids, another entity type.
	suite.tag("jazz", catalogm.TagCategoryGenre, catalogm.TagEntityVenue, ids...)

	suite.Empty(suite.profile(label.ID).Sound)
}

func (suite *LabelProfileIntegrationTestSuite) TestSound_OwnGenreTagReplacesTheRosters() {
	label := suite.label("Own Tag Label")
	ids := suite.rosterIDs(label.ID, 2)
	suite.tag("shoegaze", catalogm.TagCategoryGenre, catalogm.TagEntityArtist, ids...)
	suite.tag("seattle", catalogm.TagCategoryLocale, catalogm.TagEntityLabel, label.ID)
	suite.Equal([]string{"shoegaze=2"}, soundSummary(suite.profile(label.ID)), "a place tag says nothing about the sound")

	suite.tag("grunge", catalogm.TagCategoryGenre, catalogm.TagEntityLabel, label.ID)
	suite.Empty(suite.profile(label.ID).Sound)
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

// Linked and plain cities share one order and one cap.
func (suite *LabelProfileIntegrationTestSuite) TestBasedIn_MetroWithNoScenePageIsListedByItsPrincipalCity() {
	label := suite.label("No Scene Label")
	// The Chicago metro has the most artists but no verified rooms: its page 404s.
	suite.signedIn(label.ID, 5, "Evanston", "IL")
	suite.scene("Phoenix", "AZ")
	suite.scene("Seattle", "WA")
	suite.scene("Denver", "CO")
	suite.signedIn(label.ID, 4, "Phoenix", "AZ")
	suite.signedIn(label.ID, 3, "Seattle", "WA")
	suite.signedIn(label.ID, 2, "Denver", "CO")

	p := suite.profile(label.ID)
	suite.Equal([]string{`"Chicago, IL"=5`, "phoenix-az=4", "seattle-wa=3"}, basedInSummary(p))
	suite.Equal("IL", p.BasedIn[0].State)
}

// room seeds one verified room, with or without its metro stored.
func (suite *LabelProfileIntegrationTestSuite) room(city, state string, metro *string) {
	suite.seq++
	v := &catalogm.Venue{Name: fmt.Sprintf("Room %d", suite.seq), City: city, State: state, Metro: metro}
	suite.Require().NoError(suite.db.Create(v).Error)
	suite.Require().NoError(suite.db.Model(v).Update("verified", true).Error)
}

// A city whose rooms have no metro stored still serves its scene page.
func (suite *LabelProfileIntegrationTestSuite) TestBasedIn_RoomsWithNoMetroStoredStillServeThePage() {
	label := suite.label("Unbackfilled Rooms Label")
	suite.room("Phoenix", "AZ", nil)
	suite.room("Phoenix", "AZ", nil)
	suite.signedIn(label.ID, 2, "Phoenix", "AZ")

	suite.Equal([]string{"phoenix-az=2"}, basedInSummary(suite.profile(label.ID)))
}

// Two rooms under one slug but in two venue groups publish no page, so the room
// count alone never makes a link.
func (suite *LabelProfileIntegrationTestSuite) TestBasedIn_RoomsSplitAcrossGroupsAreNotAPage() {
	label := suite.label("Split Rooms Label")
	suite.room("Phoenix", "AZ", nil)
	suite.room("Phoenix", "AZ", seedMetro("Phoenix", "AZ"))
	suite.signedIn(label.ID, 3, "Phoenix", "AZ")
	suite.scene("Chicago", "IL")
	suite.signedIn(label.ID, 2, "Chicago", "IL")

	suite.Equal([]string{`"Phoenix, AZ"=3`, "chicago-il=2"}, basedInSummary(suite.profile(label.ID)))
}

func (suite *LabelProfileIntegrationTestSuite) TestBasedIn_ArtistsWithNoCityCountNowhere() {
	label := suite.label("Placeless Label")
	suite.signedIn(label.ID, 2, "", "")
	suite.stored(label.ID, 2, "", "", "United Kingdom")
	suite.stored(label.ID, 2, "  ", "AZ", "")
	suite.Empty(suite.profile(label.ID).BasedIn)
}

// stored signs n artists whose place is stored exactly as given, blanks as
// NULL, with no metro.
func (suite *LabelProfileIntegrationTestSuite) stored(labelID uint, n int, city, state, country string) {
	orNull := func(v string) *string {
		if v == "" {
			return nil
		}
		return &v
	}
	for i := 0; i < n; i++ {
		suite.seq++
		a := &catalogm.Artist{
			Name: fmt.Sprintf("Profile Artist %d", suite.seq),
			City: orNull(city), State: orNull(state), Country: orNull(country),
		}
		suite.Require().NoError(suite.db.Create(a).Error)
		suite.sign(labelID, a)
	}
}

// A stored metro the dataset does not hold falls back to the place.
func (suite *LabelProfileIntegrationTestSuite) TestBasedIn_UnknownStoredMetroCountsByItsPlace() {
	label := suite.label("Stale Metro Label")
	suite.scene("Phoenix", "AZ")
	suite.signedIn(label.ID, 1, "Phoenix", "AZ")
	stale := suite.signedIn(label.ID, 1, "Tempe", "AZ")
	suite.Require().NoError(suite.db.Model(stale[0]).Update("metro", "99999").Error)
	suite.Equal([]string{"phoenix-az=2"}, basedInSummary(suite.profile(label.ID)))
}

// The state sent is a US state or absent.
func (suite *LabelProfileIntegrationTestSuite) TestBasedIn_StateIsOnlyEverAUSState() {
	label := suite.label("States Label")
	suite.stored(label.ID, 3, "Montreal", "QC", "Canada")
	suite.stored(label.ID, 2, "Alpine", "tx", "")
	p := suite.profile(label.ID)
	suite.Require().Len(p.BasedIn, 2)
	suite.Empty(p.BasedIn[0].State)
	suite.Equal("TX", p.BasedIn[1].State)
}

// Cities share a name whatever spelling each is printed with.
func (suite *LabelProfileIntegrationTestSuite) TestBasedIn_SharesNameAcrossSpellings() {
	label := suite.label("Spellings Label")
	suite.stored(label.ID, 4, "Mt. Vernon", "WA", "")
	suite.stored(label.ID, 3, "Phoenix", "AZ", "")
	suite.stored(label.ID, 2, "Mount Vernon", "TX", "")
	got := map[string]bool{}
	for _, c := range suite.profile(label.ID).BasedIn {
		got[c.State] = c.SharesName
	}
	suite.Equal(map[string]bool{"WA": true, "AZ": false, "TX": true}, got)
}

// A failed scene lookup ends the list: a city that may have a page is never
// printed as one that has none.
func (suite *LabelProfileIntegrationTestSuite) TestBasedIn_FailedSceneLookupEndsTheList() {
	label := suite.label("Failed Lookup Label")
	suite.scene("Phoenix", "AZ")
	suite.stored(label.ID, 4, "London", "", "United Kingdom")
	suite.signedIn(label.ID, 3, "Phoenix", "AZ")
	suite.stored(label.ID, 2, "Bristol", "", "United Kingdom")

	broken := suite.db.Session(&gorm.Session{NewDB: true})
	tx := broken.Begin()
	defer tx.Rollback()
	suite.Require().NoError(tx.Exec("ALTER TABLE venues RENAME TO venues_gone").Error)
	got, err := (&LabelService{db: tx}).labelBasedIn(label.ID)
	suite.Require().NoError(err)
	suite.Equal([]string{`"London"=4`}, basedInSummary(&contracts.LabelProfile{BasedIn: got}))
}

// Each case is one label's roster rows as they are stored. Phoenix, Portland
// (Oregon), Seattle and Marfa have scene pages.
func (suite *LabelProfileIntegrationTestSuite) TestBasedIn_StoredCities() {
	suite.scene("Phoenix", "AZ")
	suite.scene("Portland", "OR")
	suite.scene("Seattle", "WA")
	suite.Require().Nil(seedMetro("Marfa", "TX"), "Marfa must be outside every metro")
	suite.Require().Nil(seedMetro("Alpine", "TX"), "Alpine must be outside every metro")
	suite.scene("Marfa", "TX")

	type rows struct {
		n                    int
		city, state, country string
	}
	for _, tc := range []struct {
		name string
		rows []rows
		want []string
	}{
		{"one artist hides a city", []rows{{1, "London", "", "United Kingdom"}}, []string{}},
		{"a city abroad is listed", []rows{{2, "London", "", "United Kingdom"}}, []string{`"London"=2`}},
		{"plain and linked cities share the order", []rows{
			{2, "Bristol", "", "United Kingdom"}, {3, "Phoenix", "AZ", ""}, {4, "London", "", "United Kingdom"},
		}, []string{`"London"=4`, "phoenix-az=3", `"Bristol"=2`}},
		{"plain and linked cities share the cap", []rows{
			{5, "London", "", "UK"}, {4, "Bristol", "", "UK"}, {3, "Glasgow", "", "UK"}, {2, "Phoenix", "AZ", ""},
		}, []string{`"London"=5`, `"Bristol"=4`, `"Glasgow"=3`}},
		{"a US city outside every metro", []rows{{2, "Alpine", "TX", ""}}, []string{`"Alpine, TX"=2`}},
		{"a US city outside every metro with a scene page", []rows{{2, "Marfa", "TX", ""}}, []string{"marfa-tx=2"}},

		{"a blank country joins the one country named", []rows{
			{1, "London", "", "United Kingdom"}, {1, "London", "", ""},
		}, []string{`"London"=2`}},
		{"spellings of one country are one country", []rows{
			{1, "London", "", "United Kingdom"}, {1, "London", "", "England"}, {1, "London", "", ""},
		}, []string{`"London"=3`}},
		{"a blank country stays apart when two are named", []rows{
			{2, "London", "", "United Kingdom"}, {1, "London", "", "Canada"}, {1, "London", "", ""},
		}, []string{`"London"=2`}},
		{"a metro row names its country too", []rows{
			{2, "London", "", "United Kingdom"}, {1, "London", "KY", ""}, {1, "London", "", ""},
		}, []string{`"London"=2`}},
		{"no row names a country", []rows{{2, "Glasgow", "", ""}}, []string{`"Glasgow"=2`}},
		{"a state abroad does not split a city", []rows{
			{1, "London", "England", "United Kingdom"}, {1, "London", "", "United Kingdom"},
		}, []string{`"London"=2`}},
		{"a country the geocoder does not know is still a country", []rows{
			{3, "Portland", "", "Christiania"}, {2, "Portland", "OR", ""},
		}, []string{`"Portland"=3`, "portland-or=2"}},
		{"a script the geocoder does not fold", []rows{{2, "東京", "", "Japan"}, {1, "大阪", "", "Japan"}}, []string{`"東京"=2`}},

		{"one US place with and without its country", []rows{
			{1, "Los Angeles", "", "United States"}, {1, "Los Angeles", "", ""},
		}, []string{`"Los Angeles, CA"=2`}},
		{"a bare US name that is one place links", []rows{{2, "Seattle", "", ""}}, []string{"seattle-wa=2"}},
		{"a spelled-out US state is the state", []rows{
			{1, "Portland", "Oregon", ""}, {1, "Portland", "Oregon", "United States"},
		}, []string{"portland-or=2"}},
		{"a spelled-out US state does not count abroad", []rows{
			{1, "Birmingham", "Alabama", ""}, {1, "Birmingham", "", "United Kingdom"},
		}, []string{}},
		{"a state code that is not the city's names no country", []rows{
			{1, "Berlin", "DE", ""}, {1, "Berlin", "", "Germany"}, {1, "Regina", "SK", "Canada"}, {1, "Regina", "SK", ""},
		}, []string{`"Berlin"=2`, `"Regina"=2`}},
		{"a state that is a country's name is the country", []rows{
			{2, "Portland", "England", ""}, {1, "Portland", "UK", "United Kingdom"}, {2, "Portland", "OR", ""},
		}, []string{`"Portland"=3`, "portland-or=2"}},
		{"a province code names its country", []rows{
			{1, "London", "ON", ""}, {1, "London", "", "United Kingdom"},
		}, []string{}},

		{"a bare name does not repeat a listed scene city", []rows{
			{3, "Portland", "OR", ""}, {2, "Portland", "", ""},
		}, []string{"portland-or=3"}},
		{"nor with the US as its country", []rows{
			{3, "Portland", "OR", ""}, {2, "Portland", "", "United States"},
		}, []string{"portland-or=3"}},
		{"even when more artists have the bare name", []rows{
			{4, "Portland", "", "USA"}, {3, "London", "", "UK"}, {3, "Portland", "OR", ""}, {2, "Phoenix", "AZ", ""},
		}, []string{`"London"=3`, "portland-or=3", "phoenix-az=2"}},
		{"a scene city past the cap is not listed, so the bare name stays", []rows{
			{4, "Portland", "", "USA"}, {3, "London", "", "UK"}, {3, "Phoenix", "AZ", ""}, {2, "Portland", "OR", ""},
		}, []string{`"Portland"=4`, `"London"=3`, "phoenix-az=3"}},
		{"or as many", []rows{
			{2, "Portland", "", ""}, {2, "Portland", "OR", ""},
		}, []string{"portland-or=2"}},
		{"a bare name never adds to the scene city's count", []rows{
			{1, "Portland", "OR", ""}, {1, "Portland", "", "United States"},
		}, []string{}},
		{"a bare US name with no scene city listed is plain", []rows{
			{2, "Portland", "", "United States"}, {1, "Portland", "OR", ""},
		}, []string{`"Portland"=2`}},
		{"a bare US name does not join a stated one", []rows{
			{1, "Alpine", "TX", ""}, {1, "Alpine", "", "United States"},
		}, []string{}},
		{"one name in two states, one of them with a scene page", []rows{
			{3, "Portland", "ME", ""}, {2, "Portland", "OR", ""},
		}, []string{`"Portland, ME"=3`, "portland-or=2"}},
		{"one name in two states past the cap", []rows{
			{5, "London", "", "UK"}, {4, "Portland", "ME", ""}, {3, "Phoenix", "AZ", ""}, {2, "Portland", "OR", ""},
		}, []string{`"London"=5`, `"Portland, ME"=4`, "phoenix-az=3"}},
		{"one name abroad and in a state", []rows{
			{3, "London", "", "United Kingdom"}, {2, "London", "KY", ""},
		}, []string{`"London"=3`, `"London, KY"=2`}},
		{"one name in two countries abroad is listed once", []rows{
			{3, "London", "", "United Kingdom"}, {2, "London", "ON", "Canada"}, {2, "Phoenix", "AZ", ""},
		}, []string{`"London"=3`, "phoenix-az=2"}},
		{"a bare name is not listed beside a city with no scene page", []rows{
			{3, "Portland", "ME", ""}, {2, "Portland", "", ""},
		}, []string{`"Portland, ME"=3`}},
		{"nor a city with no scene page beside a bare name", []rows{
			{3, "Portland", "", ""}, {2, "Portland", "ME", ""},
		}, []string{`"Portland"=3`}},
		{"a bare name stays when the scene city would miss the cap", []rows{
			{6, "Portland", "", ""}, {5, "Portland", "ME", ""}, {4, "Portland", "ND", ""}, {3, "Phoenix", "AZ", ""}, {2, "Portland", "OR", ""},
		}, []string{`"Portland"=6`, "phoenix-az=3"}},
		{"a bare name gives way to every fuller city once one links", []rows{
			{4, "Portland", "", ""}, {3, "Portland", "ME", ""}, {2, "Portland", "OR", ""}, {2, "Phoenix", "AZ", ""},
		}, []string{`"Portland, ME"=3`, "phoenix-az=2", "portland-or=2"}},

		{"a stored country outranks a state code", []rows{
			{2, "Marfa", "TX", "Australia"},
		}, []string{`"Marfa"=2`}},
		{"the most stored spelling is printed", []rows{
			{1, "Montreal", "QC", "Canada"}, {2, " Montréal", "", "Canada"},
		}, []string{`"Montréal"=3`}},
	} {
		suite.Run(tc.name, func() {
			label := suite.label("Stored Cities " + tc.name)
			for _, r := range tc.rows {
				suite.stored(label.ID, r.n, r.city, r.state, r.country)
			}
			p := suite.profile(label.ID)
			suite.Equal(tc.want, basedInSummary(p))
		})
	}
}

// A roster spread over many cities reads with the same number of statements as
// a small one.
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
	// Cities that clear the floor below the three the list holds.
	suite.signedIn(small.ID, 1, "Phoenix", "AZ")
	suite.signedIn(small.ID, 1, "Chicago", "IL")
	suite.signedIn(small.ID, 1, "Seattle", "WA")
	suite.signedIn(big.ID, 4, "Phoenix", "AZ")
	suite.signedIn(big.ID, 4, "Chicago", "IL")
	suite.signedIn(big.ID, 4, "Seattle", "WA")
	for _, place := range [][2]string{
		{"Denver", "CO"}, {"Austin", "TX"}, {"Portland", "OR"}, {"Atlanta", "GA"},
		{"Nashville", "TN"}, {"Detroit", "MI"}, {"Boston", "MA"}, {"Philadelphia", "PA"},
	} {
		suite.scene(place[0], place[1])
		suite.signedIn(big.ID, 3, place[0], place[1])
	}
	for _, city := range []string{"London", "Bristol", "Glasgow", "Leeds"} {
		suite.stored(big.ID, 3, city, "", "United Kingdom")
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
	suite.Equal([]string{"chicago-il=3", "phoenix-az=3", "seattle-wa=3"}, basedInSummary(smallP))
	suite.Equal([]string{"chicago-il=6", "phoenix-az=6", "seattle-wa=6"}, basedInSummary(bigP))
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

func (suite *LabelProfileIntegrationTestSuite) TestLabelMates_MostSharedFirstAndNeverItself() {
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
	// Mate E and Mate F tie at 2; the name breaks it.
	suite.Equal([]string{"Mate A=6", "Mate B=5", "Mate C=4", "Mate D=3", "Mate E=2", "Mate F=2"}, mateSummary(p))
	suite.Equal(6, p.LabelMateTotal)
	for _, m := range p.LabelMates {
		suite.NotEqual(label.ID, m.ID, "a label is never its own mate")
	}
}

func (suite *LabelProfileIntegrationTestSuite) TestLabelMates_CapLeavesTheTotalWhole() {
	label := suite.label("Hub Label")
	roster := suite.signedIn(label.ID, 2, "", "")
	for i := 0; i <= contracts.LabelProfileMaxLabelMates; i++ {
		suite.sign(suite.label(fmt.Sprintf("Mate %03d", i)).ID, roster...)
	}

	p := suite.profile(label.ID)
	suite.Len(p.LabelMates, contracts.LabelProfileMaxLabelMates)
	suite.Equal(contracts.LabelProfileMaxLabelMates+1, p.LabelMateTotal)
}

func (suite *LabelProfileIntegrationTestSuite) TestLabelMates_NamesTheFirstTwoSharedArtistsAToZ() {
	label, mate := suite.label("Naming Label"), suite.label("Named Mate")
	for _, name := range []string{"cold Cave", "Zola", "Boards, of \"Canada\""} {
		a := &catalogm.Artist{Name: name}
		suite.Require().NoError(suite.db.Create(a).Error)
		suite.sign(label.ID, a)
		suite.sign(mate.ID, a)
	}
	// On this roster only, so never named as shared.
	suite.signedIn(label.ID, 1, "", "")

	p := suite.profile(label.ID)
	suite.Require().Len(p.LabelMates, 1)
	suite.Equal(3, p.LabelMates[0].SharedArtistCount)
	suite.Equal([]string{"Boards, of \"Canada\"", "cold Cave"}, p.LabelMates[0].SharedArtistNames)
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
