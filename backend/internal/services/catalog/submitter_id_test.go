package catalog

import (
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/testutil"
)

// Every show and venue read withholds the submitter's id while that account is
// closed, and serves it again once the account is recovered.

func (suite *ShowServiceIntegrationTestSuite) TestShowReads_WithholdAClosedSubmittersID() {
	user := suite.createTestUser()
	venue := suite.createTestVenue("Closed Submitter Room", "Phoenix", "AZ", true)
	show := suite.createApprovedShowAt(venue.ID, user.ID, "Phoenix", "AZ", time.Now().AddDate(0, 0, 3))
	served := func() []*uint {
		one, err := suite.showService.GetShow(show.ID)
		suite.Require().NoError(err)
		many, _, err := suite.showService.GetShows(map[string]interface{}{}, contracts.ShowsQuery{Limit: 50})
		suite.Require().NoError(err)
		suite.Require().Len(many, 1)
		updated, err := suite.showService.buildUpdatedShowResponse(suite.db, show, nil, nil, nil, nil)
		suite.Require().NoError(err)
		return []*uint{one.SubmittedBy, many[0].SubmittedBy, updated.SubmittedBy}
	}

	open := []*uint{&user.ID, &user.ID, &user.ID}
	suite.Equal(open, served())
	testutil.SoftDeleteAccount(suite.T(), suite.db, user.ID)
	suite.Equal([]*uint{nil, nil, nil}, served())
	testutil.ReopenAccount(suite.T(), suite.db, user.ID)
	suite.Equal(open, served())
}

func (suite *VenueServiceIntegrationTestSuite) TestVenueReads_WithholdAClosedSubmittersID() {
	user := suite.createTestUser()
	venue := suite.createTestVenue("Closed Submitter Venue", "Phoenix", "AZ", true)
	suite.Require().NoError(suite.db.Model(&catalogm.Venue{}).Where("id = ?", venue.ID).
		Update("submitted_by", user.ID).Error)
	served := func() []*uint {
		one, err := suite.venueService.GetVenue(venue.ID)
		suite.Require().NoError(err)
		many, err := suite.venueService.GetVenues(map[string]interface{}{})
		suite.Require().NoError(err)
		found, err := suite.venueService.SearchVenues("Closed Submitter Venue")
		suite.Require().NoError(err)
		counted, _, err := suite.venueService.GetVenuesWithShowCounts(contracts.VenueListFilters{}, 10, 0)
		suite.Require().NoError(err)
		suite.Require().Equal([]int{1, 1, 1}, []int{len(many), len(found), len(counted)})
		return []*uint{one.SubmittedBy, many[0].SubmittedBy, found[0].SubmittedBy, counted[0].SubmittedBy}
	}

	open := []*uint{&user.ID, &user.ID, &user.ID, &user.ID}
	suite.Equal(open, served())
	testutil.SoftDeleteAccount(suite.T(), suite.db, user.ID)
	suite.Equal([]*uint{nil, nil, nil, nil}, served())
	testutil.ReopenAccount(suite.T(), suite.db, user.ID)
	suite.Equal(open, served())
}
