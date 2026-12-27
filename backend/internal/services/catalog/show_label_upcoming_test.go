package catalog

import (
	"fmt"
	"time"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// Upcoming shows by a label's roster artists, read for the label page.

// labelUpcomingFixture seeds a label and roster artists against this suite's db.
type labelUpcomingFixture struct {
	suite  *ShowServiceIntegrationTestSuite
	label  *catalogm.Label
	userID uint
	venue  *catalogm.Venue
}

func (suite *ShowServiceIntegrationTestSuite) newLabelUpcomingFixture() *labelUpcomingFixture {
	label := &catalogm.Label{Name: fmt.Sprintf("Label-%d", time.Now().UnixNano())}
	suite.Require().NoError(suite.db.Create(label).Error)
	return &labelUpcomingFixture{
		suite:  suite,
		label:  label,
		userID: suite.createTestUser().ID,
		venue:  newVenueInZone(suite.T(), suite.db, "Label Room", "AZ", "America/Phoenix", true),
	}
}

func (f *labelUpcomingFixture) artist(onRoster bool) *catalogm.Artist {
	artist := &catalogm.Artist{Name: fmt.Sprintf("Artist-%d", time.Now().UnixNano())}
	f.suite.Require().NoError(f.suite.db.Create(artist).Error)
	if onRoster {
		f.suite.Require().NoError(f.suite.db.Exec(
			"INSERT INTO artist_labels (artist_id, label_id) VALUES (?, ?)", artist.ID, f.label.ID).Error)
	}
	return artist
}

// show books an approved show `daysAhead` days out at 20:00 in the fixture
// venue's zone, in the given city, billing the artists in order.
func (f *labelUpcomingFixture) show(city, state string, daysAhead int, artists ...*catalogm.Artist) *catalogm.Show {
	at := venueLocalInstant(f.suite.T(), "America/Phoenix", daysAhead, 20)
	return f.showAt(city, state, at, artists...)
}

func (f *labelUpcomingFixture) showAt(city, state string, at time.Time, artists ...*catalogm.Artist) *catalogm.Show {
	show := newApprovedShowAt(f.suite.T(), f.suite.db, f.venue.ID, f.userID, city, state, at)
	for i, a := range artists {
		f.suite.Require().NoError(f.suite.db.Create(&catalogm.ShowArtist{ShowID: show.ID, ArtistID: a.ID, Position: i}).Error)
	}
	return show
}

func (f *labelUpcomingFixture) read(q contracts.LabelUpcomingShowsQuery) *contracts.LabelUpcomingShowsResult {
	result, err := f.suite.showService.GetLabelUpcomingShows(f.label.ID, q)
	f.suite.Require().NoError(err)
	return result
}

func labelShowIDs(shows []*contracts.ShowResponse) []uint {
	ids := make([]uint, len(shows))
	for i, s := range shows {
		ids[i] = s.ID
	}
	return ids
}

var everywherePage = contracts.LabelUpcomingShowsQuery{NearLimit: 2, Limit: 50}

func (suite *ShowServiceIntegrationTestSuite) TestGetLabelUpcomingShows_RosterOnly() {
	f := suite.newLabelUpcomingFixture()
	rostered := f.artist(true)
	rosteredToo := f.artist(true)
	creditOnly := f.artist(false)
	stranger := f.artist(false)

	// creditOnly has a release on the label but is not on its roster.
	release := &catalogm.Release{Title: fmt.Sprintf("Release-%d", time.Now().UnixNano())}
	suite.Require().NoError(suite.db.Create(release).Error)
	defer func() {
		suite.db.Exec("DELETE FROM release_labels WHERE release_id = ?", release.ID)
		suite.db.Exec("DELETE FROM artist_releases WHERE release_id = ?", release.ID)
		suite.db.Exec("DELETE FROM releases WHERE id = ?", release.ID)
	}()
	suite.Require().NoError(suite.db.Create(&catalogm.ArtistRelease{ArtistID: creditOnly.ID, ReleaseID: release.ID, Role: "main"}).Error)
	suite.Require().NoError(suite.db.Create(&catalogm.ReleaseLabel{ReleaseID: release.ID, LabelID: f.label.ID}).Error)

	rosterShow := f.show("Phoenix", "AZ", 3, rostered)
	sharedBill := f.show("Phoenix", "AZ", 4, stranger, rostered)
	f.show("Phoenix", "AZ", 5, creditOnly)
	f.show("Phoenix", "AZ", 6, stranger)
	twoRostered := f.show("Phoenix", "AZ", 7, rostered, rosteredToo)

	got := f.read(everywherePage)
	suite.Equal([]uint{rosterShow.ID, sharedBill.ID, twoRostered.ID}, labelShowIDs(got.Everywhere.Shows),
		"a roster artist's shows only, each once however many roster acts it bills; a release-credit-only artist's show is out")
	suite.Equal(int64(3), got.TotalShows)
	suite.Equal(int64(3), got.Everywhere.Total)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetLabelUpcomingShows_ExcludesCancelledUnapprovedAndPast() {
	f := suite.newLabelUpcomingFixture()
	a := f.artist(true)

	kept := f.show("Phoenix", "AZ", 2, a)
	cancelled := f.show("Phoenix", "AZ", 3, a)
	suite.Require().NoError(suite.db.Model(cancelled).Update("is_cancelled", true).Error)
	for i, status := range []catalogm.ShowStatus{
		catalogm.ShowStatusPending, catalogm.ShowStatusRejected, catalogm.ShowStatusPrivate,
	} {
		s := f.show("Phoenix", "AZ", 4+i, a)
		suite.Require().NoError(suite.db.Model(s).Update("status", status).Error)
	}
	f.show("Phoenix", "AZ", -2, a)

	got := f.read(everywherePage)
	suite.Equal([]uint{kept.ID}, labelShowIDs(got.Everywhere.Shows))
	suite.Equal(int64(1), got.TotalShows)
	suite.Equal(int64(1), got.TotalCities)
}

// The boundary is each show's own venue-local day: a show that started at
// venue-local midnight today is still upcoming, and 23:00 yesterday in
// Honolulu is gone although UTC already calls that instant today.
func (suite *ShowServiceIntegrationTestSuite) TestGetLabelUpcomingShows_VenueLocalDayBoundary() {
	const zone = "Pacific/Honolulu"
	f := suite.newLabelUpcomingFixture()
	f.venue = newVenueInZone(suite.T(), suite.db, "Honolulu Room", "HI", zone, true)
	a := f.artist(true)

	yesterdayLate := venueLocalInstant(suite.T(), zone, -1, 23)
	requireLocalAndUTCDatesDiffer(suite.T(), yesterdayLate, zone)
	f.showAt("Honolulu", "HI", yesterdayLate, a)
	startedToday := f.showAt("Honolulu", "HI", venueLocalInstant(suite.T(), zone, 0, 0), a)

	got := f.read(everywherePage)
	suite.Equal([]uint{startedToday.ID}, labelShowIDs(got.Everywhere.Shows))
	suite.Equal(int64(1), got.TotalShows)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetLabelUpcomingShows_NearThenEverywhereWithoutRepeats() {
	f := suite.newLabelUpcomingFixture()
	a := f.artist(true)

	chicago1 := f.show("Chicago", "IL", 1, a)
	phoenix1 := f.show("Phoenix", "AZ", 2, a)
	mesa := f.show("Mesa", "AZ", 3, a)
	chicago2 := f.show("Chicago", "IL", 4, a)
	phoenix2 := f.show("Phoenix", "AZ", 5, a)
	phoenix3 := f.show("Phoenix", "AZ", 6, a)

	got := f.read(contracts.LabelUpcomingShowsQuery{
		NearCities: []contracts.CityStateFilter{{City: "Phoenix", State: "AZ"}, {City: "Mesa", State: "AZ"}},
		NearLimit:  2,
		Limit:      50,
	})

	suite.Equal([]uint{phoenix1.ID, mesa.ID}, labelShowIDs(got.Near.Shows), "the soonest near shows, capped")
	suite.Equal(int64(4), got.Near.Total, "every near show counts, past the cap too")
	suite.Equal([]uint{chicago1.ID, chicago2.ID, phoenix2.ID, phoenix3.ID}, labelShowIDs(got.Everywhere.Shows),
		"everything but the returned Near rows, in date order")
	suite.Equal(int64(4), got.Everywhere.Total)
	suite.Equal(int64(6), got.TotalShows)
	suite.Equal(int64(3), got.TotalCities)

	// With no near cities there is no Near group and Everywhere is everything.
	none := f.read(everywherePage)
	suite.Empty(none.Near.Shows)
	suite.NotNil(none.Near.Shows)
	suite.Equal(int64(0), none.Near.Total)
	suite.Len(none.Everywhere.Shows, 6)
	suite.Equal(int64(6), none.Everywhere.Total)

	// Near cities with no show in them give an empty Near group, not an error.
	unmatched := f.read(contracts.LabelUpcomingShowsQuery{
		NearCities: []contracts.CityStateFilter{{City: "Tucson", State: "AZ"}},
		NearLimit:  2,
		Limit:      50,
	})
	suite.Empty(unmatched.Near.Shows)
	suite.NotNil(unmatched.Near.Shows)
	suite.Equal(int64(0), unmatched.Near.Total)
	suite.Len(unmatched.Everywhere.Shows, 6)

	// A Near cap of zero still counts the near shows and repeats nothing.
	countOnly := f.read(contracts.LabelUpcomingShowsQuery{
		NearCities: []contracts.CityStateFilter{{City: "Phoenix", State: "AZ"}},
		Limit:      50,
	})
	suite.Empty(countOnly.Near.Shows)
	suite.Equal(int64(3), countOnly.Near.Total)
	suite.Len(countOnly.Everywhere.Shows, 6)
}

func (suite *ShowServiceIntegrationTestSuite) TestGetLabelUpcomingShows_TotalCities() {
	f := suite.newLabelUpcomingFixture()
	a := f.artist(true)

	f.show("Portland", "OR", 1, a)
	f.show("Portland", "OR", 2, a)
	f.show("Portland", "ME", 3, a)
	f.show("Berlin", "", 4, a)
	nullState := f.show("Berlin", "", 5, a)
	suite.Require().NoError(suite.db.Model(nullState).Update("state", nil).Error)
	f.show("", "", 6, a)

	got := f.read(everywherePage)
	suite.Equal(int64(6), got.TotalShows)
	suite.Equal(int64(3), got.TotalCities,
		"same name in two states is two cities; a NULL and an empty state are one city; a show with no city adds none")
}

func (suite *ShowServiceIntegrationTestSuite) TestGetLabelUpcomingShows_PagesEverywhere() {
	f := suite.newLabelUpcomingFixture()
	a := f.artist(true)
	var want []uint
	for day := 1; day <= 5; day++ {
		want = append(want, f.show("Phoenix", "AZ", day, a).ID)
	}
	near := []contracts.CityStateFilter{{City: "Phoenix", State: "AZ"}}

	var paged []uint
	for offset := 0; offset < 10; offset += 2 {
		page := f.read(contracts.LabelUpcomingShowsQuery{NearCities: near, NearLimit: 1, Limit: 2, Offset: offset})
		suite.Equal([]uint{want[0]}, labelShowIDs(page.Near.Shows), "offset %d: Near rows come back on every page", offset)
		suite.Equal(int64(4), page.Everywhere.Total, "offset %d", offset)
		paged = append(paged, labelShowIDs(page.Everywhere.Shows)...)
	}
	suite.Equal(want[1:], paged, "pages cover Everywhere once each, in order, without the Near row")
}

func (suite *ShowServiceIntegrationTestSuite) TestGetLabelUpcomingShows_EmptyAndMissingLabels() {
	f := suite.newLabelUpcomingFixture()
	got := f.read(everywherePage)
	suite.NotNil(got.Near.Shows)
	suite.NotNil(got.Everywhere.Shows)
	suite.Empty(got.Everywhere.Shows)
	suite.Equal(int64(0), got.TotalShows)
	suite.Equal(int64(0), got.TotalCities)

	_, err := suite.showService.GetLabelUpcomingShows(f.label.ID+1000, everywherePage)
	var labelErr *apperrors.LabelError
	suite.Require().ErrorAs(err, &labelErr)
	suite.Equal(apperrors.CodeLabelNotFound, labelErr.Code)
}

// The statement count does not grow with the rows read: each read (totals,
// rows, venue preloads, bills) covers every row at once.
func (suite *ShowServiceIntegrationTestSuite) TestGetLabelUpcomingShows_NoPerRowQueries() {
	f := suite.newLabelUpcomingFixture()
	near := []contracts.CityStateFilter{{City: "Phoenix", State: "AZ"}}
	q := contracts.LabelUpcomingShowsQuery{NearCities: near, NearLimit: 2, Limit: 50}

	count := func() int {
		counter := &statementCounter{Interface: gormlogger.Discard}
		svc := NewShowService(suite.db.Session(&gorm.Session{Logger: counter}))
		_, err := svc.GetLabelUpcomingShows(f.label.ID, q)
		suite.Require().NoError(err)
		return counter.count
	}

	first, second := f.artist(true), f.artist(true)
	f.show("Phoenix", "AZ", 1, first)
	f.show("Chicago", "IL", 2, second)
	small := count()

	for day := 3; day <= 20; day++ {
		f.show("Phoenix", "AZ", day, first, second)
		f.show("Chicago", "IL", day, f.artist(true))
	}
	large := count()

	suite.Greater(small, 4, "the counter sees the read's statements")
	suite.Equal(small, large, "statements for 2 shows and for 38 must match")
}
