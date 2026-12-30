package catalog

import (
	"errors"
	"time"

	apperrors "psychic-homily-backend/internal/errors"
	adminm "psychic-homily-backend/internal/models/admin"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/utils"
)

// storeVenue writes a row as it is, past the check that would refuse a twin.
func (suite *VenueServiceIntegrationTestSuite) storeVenue(name, city, state, address string) *catalogm.Venue {
	slug := utils.GenerateArtistSlug(name + " " + city + " " + state + " " + time.Now().Format("150405.000000000"))
	v := &catalogm.Venue{Name: name, City: city, State: state, Slug: &slug, Address: utils.NilIfBlankPtr(&address)}
	suite.Require().NoError(suite.db.Create(v).Error)
	return v
}

func (suite *VenueServiceIntegrationTestSuite) TestBothCreatePathsRecogniseAStoredRoom() {
	casbah := suite.storeVenue("Casbah", "San Diego", "CA", "2501 Kettner Blvd")
	cityInName := suite.storeVenue("House of Blues Dallas", "Dallas", "TX", "2200 N Lamar St")
	saint := suite.storeVenue("Myth Live", "St. Paul", "MN", "")
	for _, tc := range []struct {
		name, city, state string
		want              *catalogm.Venue
	}{
		{"The Casbah", "San Diego", "CA", casbah},
		{"Casbah San Diego", "san diego", "California", casbah},
		{"House of Blues", "Dallas", "TX", cityInName},
		{"Myth Live", "Saint Paul", "MN", saint},
	} {
		venue, created, err := suite.venueService.FindOrCreateVenue(tc.name, tc.city, tc.state, nil, nil, nil, true)
		suite.Require().NoError(err, tc.name)
		suite.False(created, tc.name)
		suite.Equal(tc.want.ID, venue.ID, tc.name)

		_, err = suite.venueService.CreateVenue(&contracts.CreateVenueRequest{Name: tc.name, City: tc.city, State: tc.state}, true)
		var venueErr *apperrors.VenueError
		suite.Require().True(errors.As(err, &venueErr), tc.name)
		suite.Equal(apperrors.CodeVenueExists, venueErr.Code)
		suite.Contains(venueErr.Message, "'"+tc.want.Name+"'", "the refusal names the stored venue")
	}
	suite.assertVenueCount(3)
}

func (suite *VenueServiceIntegrationTestSuite) TestBothCreatePathsKeepDifferentRoomsApart() {
	suite.storeVenue("House of Blues", "Dallas", "TX", "2200 N Lamar St")
	suite.storeVenue("Rose Music Hall", "Columbia", "MO", "1013 Park Ave")
	suite.storeVenue("White Oak Music Hall", "Houston", "TX", "2915 N Main St")

	address := "2915 N Main St"
	for _, tc := range []struct{ name, city, state string }{
		{"House of Blues", "Chicago", "IL"},
		{"Richmond Music Hall", "Richmond", "VA"},
		{"The Lawn", "Houston", "TX"}, // an equal address is not enough
	} {
		venue, created, err := suite.venueService.FindOrCreateVenue(tc.name, tc.city, tc.state, &address, nil, nil, true)
		suite.Require().NoError(err, tc.name)
		suite.True(created, tc.name)
		suite.Equal(tc.name, venue.Name)
	}
	_, err := suite.venueService.CreateVenue(&contracts.CreateVenueRequest{
		Name: "White Oak Music Hall Upstairs", City: "Houston", State: "TX", Address: &address,
	}, true)
	suite.Require().NoError(err)
	suite.assertVenueCount(7)
}

// The unique index has no state, so the second room can be neither created nor
// taken for the first.
func (suite *VenueServiceIntegrationTestSuite) TestSameNameInASameNamedCityElsewhereIsRefused() {
	suite.storeVenue("Crystal Ballroom", "Portland", "OR", "")

	_, _, err := suite.venueService.FindOrCreateVenue("Crystal Ballroom", "Portland", "ME", nil, nil, nil, true)

	var venueErr *apperrors.VenueError
	suite.Require().True(errors.As(err, &venueErr))
	suite.Equal("venue with name 'Crystal Ballroom' already exists in Portland, OR", venueErr.Message)

	var showErr *apperrors.ShowError
	suite.Require().True(errors.As(asShowVenueError(err), &showErr), "a submitted show answers it as a refusal, not a fault")
	suite.Equal(apperrors.CodeShowValidationFailed, showErr.Code)

	// A state is another region than a country it is not in.
	for _, tc := range []struct{ city, stored, stated string }{
		{"Paris", "France", "TX"},
		{"Venice", "Italy", "CA"},
		{"Florence", "AL", "Italy"},
		{"Valencia", "Spain", "VE"},
	} {
		suite.storeVenue("The Garage", tc.city, tc.stored, "")
		_, _, err = suite.venueService.FindOrCreateVenue("The Garage", tc.city, tc.stated, nil, nil, nil, true)
		venueErr = nil
		suite.True(errors.As(err, &venueErr), tc.city)
	}

	// The room itself, stored under another spelling, is still found.
	here := suite.storeVenue("The Crystal Ballroom", "Portland", "ME", "")
	venue, created, err := suite.venueService.FindOrCreateVenue("Crystal Ballroom", "Portland", "ME", nil, nil, nil, true)
	suite.Require().NoError(err)
	suite.False(created)
	suite.Equal(here.ID, venue.ID)
}

// A stored place and a stated one that cannot be compared are not a refusal: the
// person who submits a show cannot settle it.
func (suite *VenueServiceIntegrationTestSuite) TestAnExactNameInAnUnclearRegionIsTheStoredVenue() {
	munich := suite.storeVenue("Muffathalle", "Munich", "", "")
	suite.Require().NoError(suite.db.Model(munich).Update("country", "Germany").Error)
	milan := suite.storeVenue("Santeria Toscana 31", "Milan", "MI", "")
	suite.Require().NoError(suite.db.Model(milan).Update("country", "Italy").Error)

	boston := suite.storeVenue("Paradise Rock Club", "Boston", "MA", "")
	toronto := suite.storeVenue("The Garrison", "Toronto", "ON", "")
	berlin := suite.storeVenue("SO36", "Berlin", "Germany", "")
	backstage := suite.storeVenue("Backstage", "Munich", "Germany", "")
	magazzini := suite.storeVenue("Magazzini Generali", "Milan", "Italy", "")
	tijuana := suite.storeVenue("Black Box", "Tijuana", "Mexico", "")
	bern := suite.storeVenue("Dachstock", "Bern", "CH", "")
	barcelona := suite.storeVenue("Razzmatazz", "Barcelona", "Spain", "")
	unstated := suite.storeVenue("Mohawk", "Austin", "", "")
	unknown := suite.storeVenue("Valley Bar", "Phoenix", "XX", "")

	for _, tc := range []struct {
		name, city, state string
		want              uint
	}{
		{"Paradise Rock Club", "Boston", "Mass.", boston.ID},
		{"The Garrison", "Toronto", "Canada", toronto.ID},
		{"SO36", "Berlin", "BE", berlin.ID},
		{"Backstage", "Munich", "BY", backstage.ID},
		{"Magazzini Generali", "Milan", "MI", magazzini.ID},
		{"Black Box", "Tijuana", "BC", tijuana.ID},
		{"Dachstock", "Bern", "BE", bern.ID},
		{"Razzmatazz", "Barcelona", "CT", barcelona.ID},
		{"Mohawk", "Austin", "TX", unstated.ID},
		{"Valley Bar", "Phoenix", "AZ", unknown.ID},
		{"Muffathalle", "Munich", "Bavaria", munich.ID},
		{"Santeria Toscana 31", "Milan", "MI", milan.ID},
	} {
		venue, created, err := suite.venueService.FindOrCreateVenue(tc.name, tc.city, tc.state, nil, nil, nil, false)
		suite.Require().NoError(err, tc.name)
		suite.False(created, tc.name)
		suite.Equal(tc.want, venue.ID, tc.name)
	}
}

func (suite *VenueServiceIntegrationTestSuite) TestTheStatedNameWinsOverAnotherSpelling() {
	suite.storeVenue("Rialto Theatre", "Tucson", "AZ", "")
	respelled := suite.storeVenue("The Rialto Theater Tucson", "Tucson", "AZ", "")
	stated := suite.storeVenue("Rialto Theatre Tucson", "Tucson", "AZ", "")

	for name, want := range map[string]uint{"rialto theatre tucson": stated.ID, "Rialto Theater, Tucson": respelled.ID} {
		venue, _, err := suite.venueService.FindOrCreateVenue(name, "Tucson", "AZ", nil, nil, nil, true)
		suite.Require().NoError(err)
		suite.Equal(want, venue.ID, name)
	}
}

func (suite *VenueServiceIntegrationTestSuite) TestPossibleVenueTwins() {
	casbah := suite.storeVenue("The Casbah", "San Diego", "CA", "2501 Kettner Blvd")
	twin := suite.storeVenue("Casbah", "San Diego", "CA", "2501 Kettner Boulevard")
	oak := suite.storeVenue("White Oak Music Hall", "Houston", "TX", "2915 N Main St")
	lawn := suite.storeVenue("The Lawn", "Houston", "TX", "2915 N. Main Street")
	upstairs := suite.storeVenue("White Oak Music Hall Upstairs", "Houston", "TX", "")
	eye := suite.storeVenue("TV Eye", "Brooklyn", "NY", "")
	eyeToo := suite.storeVenue("TV Eye", "Ridgewood", "NY", "")
	suite.storeVenue("House of Blues", "Dallas", "TX", "")
	suite.storeVenue("House of Blues", "Chicago", "IL", "")

	fonda := suite.storeVenue("Fonda", "Hollywood", "CA", "6126 Hollywood Blvd")
	fondaToo := suite.storeVenue("The Fonda Theatre", "Los Angeles", "CA", "6126 Hollywood Boulevard")
	rialto := suite.storeVenue("Rialto Theater", "Tucson", "AZ", "")
	rialtoRoom := suite.storeVenue("Rialto Theatre Main Room", "Tucson", "AZ", "")
	garrison := suite.storeVenue("The Garrison", "Toronto", "ON", "")
	garrisonToo := suite.storeVenue("Garrison", "Toronto", "Canada", "")
	drake := suite.storeVenue("Drake Hotel", "Toronto", "ON", "1150 Queen St W")
	underground := suite.storeVenue("The Underground", "Toronto", "Canada", "1150 Queen Street W")

	user := suite.createTestUser()
	suite.createApprovedShow(twin.ID, user.ID)
	source := &adminm.SourceConfig{EntityType: adminm.SourceEntityVenue, EntityID: twin.ID}
	suite.Require().NoError(suite.db.Create(source).Error)
	defer suite.db.Delete(source)
	suite.Require().NoError(suite.db.Model(twin).Update("verified", true).Error)

	pairs, err := suite.venueService.PossibleVenueTwins()

	suite.Require().NoError(err)
	type row struct {
		reason        string
		first, second uint
	}
	got := make([]row, len(pairs))
	for i, p := range pairs {
		got[i] = row{p.Reason, p.First.ID, p.Second.ID}
	}
	suite.Equal([]row{
		{contracts.VenueTwinSameName, casbah.ID, twin.ID},
		{contracts.VenueTwinSameName, garrison.ID, garrisonToo.ID}, // a region that is not clear
		{contracts.VenueTwinSameAddress, oak.ID, lawn.ID},
		{contracts.VenueTwinSameAddress, drake.ID, underground.ID},
		{contracts.VenueTwinSimilarName, oak.ID, upstairs.ID},
		{contracts.VenueTwinSimilarName, rialto.ID, rialtoRoom.ID},
		{contracts.VenueTwinOtherCity, eye.ID, eyeToo.ID},
		{contracts.VenueTwinAddressOtherCity, fonda.ID, fondaToo.ID},
	}, got)
	// What decides which of the two is kept.
	suite.Equal(contracts.PossibleTwinVenue{
		ID: casbah.ID, Name: "The Casbah", City: "San Diego", State: "CA", Address: "2501 Kettner Blvd",
	}, pairs[0].First)
	suite.Equal(contracts.PossibleTwinVenue{
		ID: twin.ID, Name: "Casbah", City: "San Diego", State: "CA", Address: "2501 Kettner Boulevard",
		Verified: true, HasCalendarSource: true, ShowCount: 1,
	}, pairs[0].Second)
	suite.assertVenueCount(17)
}

func (suite *VenueServiceIntegrationTestSuite) TestPossibleVenueTwins_EmptyCatalogueIsAnEmptyList() {
	pairs, err := suite.venueService.PossibleVenueTwins()
	suite.Require().NoError(err)
	suite.NotNil(pairs)
	suite.Empty(pairs)
}
