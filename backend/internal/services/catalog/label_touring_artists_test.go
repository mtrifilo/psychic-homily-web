package catalog

import (
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// One row per touring artist, run as part of LabelServiceIntegrationTestSuite
// and held to the label's list of shows by date.

func touringNames(rows []contracts.LabelTouringArtist) []string {
	names := make([]string, len(rows))
	for i, row := range rows {
		names[i] = row.Name
	}
	return names
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelTouringArtists_GroupsAndCounts() {
	label := suite.createTestLabel("Touring")
	venue := suite.createRosterVenue("Touring Room", "Honolulu", "HI")
	approved := catalogm.ShowStatusApproved
	phoenix := []contracts.CityStateFilter{{City: "Phoenix", State: "AZ"}}

	busy := suite.createRosterArtist("Busy", label.ID)
	mate := suite.createRosterArtist("Mate", label.ID)
	single := suite.createRosterArtist("Single", label.ID)
	suite.createRosterArtist("Quiet", label.ID)
	guest := suite.createTestArtistForLabel("Guest From Elsewhere")

	away := suite.createRosterShow(busy.ID, venue.ID, suite.rosterEvening(1), approved)
	suite.placeShow(away, "Chicago", "IL")
	shared := suite.createRosterShow(busy.ID, venue.ID, suite.rosterEvening(4), approved)
	suite.placeShow(shared, "Phoenix", "AZ")
	suite.bill(shared, mate)
	suite.bill(shared, guest)
	suite.placeShow(suite.createRosterShow(busy.ID, venue.ID, suite.rosterEvening(6), approved), "Phoenix", "AZ")
	only := suite.createRosterShow(single.ID, venue.ID, suite.rosterEvening(2), approved)
	suite.placeShow(only, "Chicago", "IL")
	for i, status := range []catalogm.ShowStatus{catalogm.ShowStatusPending, catalogm.ShowStatusRejected, catalogm.ShowStatusPrivate} {
		suite.placeShow(suite.createRosterShow(single.ID, venue.ID, suite.rosterEvening(7+i), status), "Phoenix", "AZ")
	}
	cancelled := suite.createRosterShow(single.ID, venue.ID, suite.rosterEvening(3), approved)
	suite.placeShow(cancelled, "Phoenix", "AZ")
	suite.Require().NoError(suite.db.Model(cancelled).Update("is_cancelled", true).Error)

	near, err := suite.labelService.GetLabelTouringArtists(label.ID, contracts.LabelTouringArtistsQuery{NearCities: phoenix, NearLimit: 5, Limit: 10})
	suite.Require().NoError(err)
	suite.Equal([]string{"Busy", "Mate"}, touringNames(near.Near), "one row each, though they share a show")
	suite.Equal([]string{"Single"}, touringNames(near.Everywhere), "near artists are not repeated, idle ones are absent")
	first := near.Near[0]
	suite.Equal(shared.ID, first.Show.ID, "the near show, though a show elsewhere is sooner")
	suite.Equal(2, first.OtherShowCount)
	suite.Equal([]string{"Mate"}, first.BilledWithNames, "an act from outside the roster is not named")
	suite.Equal(1, first.BilledWithCount)
	suite.Equal([]string{"Busy"}, near.Near[1].BilledWithNames)
	suite.Zero(near.Near[1].OtherShowCount)
	suite.Equal([]string{}, near.Everywhere[0].BilledWithNames)
	suite.Equal("Touring Room", near.Everywhere[0].Show.VenueName)
	suite.Equal(suite.rosterEvening(2).Format("2006-01-02"), near.Everywhere[0].Show.EventDate, "the venue's own day")

	capped, err := suite.labelService.GetLabelTouringArtists(label.ID, contracts.LabelTouringArtistsQuery{NearCities: phoenix, NearLimit: 1, Limit: 10})
	suite.Require().NoError(err)
	suite.Equal([]string{"Busy"}, touringNames(capped.Near))
	suite.Equal([]string{"Single", "Mate"}, touringNames(capped.Everywhere), "an artist past the near cap is still listed")

	anywhere, err := suite.labelService.GetLabelTouringArtists(label.ID, contracts.LabelTouringArtistsQuery{NearLimit: 5, Limit: 2})
	suite.Require().NoError(err)
	suite.Empty(anywhere.Near, "no cities is no near group")
	suite.Zero(anywhere.NearShows)
	suite.Equal([]string{"Busy", "Single"}, touringNames(anywhere.Everywhere), "soonest first, cut at the limit")
	suite.Equal(away.ID, anywhere.Everywhere[0].Show.ID)

	byDate, err := NewShowService(suite.db).GetLabelUpcomingShows(label.ID, contracts.LabelUpcomingShowsQuery{NearCities: phoenix, Limit: 10})
	suite.Require().NoError(err)
	for _, read := range []*contracts.LabelTouringArtistsResult{near, capped} {
		suite.Equal([5]int64{byDate.TotalShows, byDate.TotalCities, byDate.Near.Total, 3, 2},
			[5]int64{read.TotalShows, read.TotalCities, read.NearShows, read.TotalArtists, read.NearArtists})
	}
	suite.EqualValues(4, byDate.TotalShows)

	others, err := NewShowService(suite.db).GetLabelUpcomingShows(label.ID, contracts.LabelUpcomingShowsQuery{ArtistID: busy.ID, Limit: 100})
	suite.Require().NoError(err)
	suite.EqualValues(first.OtherShowCount+1, others.TotalShows, "the count and the dates behind it")
	suite.Len(others.Everywhere.Shows, 3)
	stranger, err := NewShowService(suite.db).GetLabelUpcomingShows(label.ID, contracts.LabelUpcomingShowsQuery{ArtistID: guest.ID, Limit: 100})
	suite.Require().NoError(err)
	suite.Zero(stranger.TotalShows, "an artist who is not on the roster has none")
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelTouringArtists_ManyLabelMates() {
	label := suite.createTestLabel("Showcase")
	venue := suite.createRosterVenue("Showcase Room", "Honolulu", "HI")
	head := suite.createRosterArtist("Head", label.ID)
	show := suite.createRosterShow(head.ID, venue.ID, suite.rosterEvening(2), catalogm.ShowStatusApproved)
	for _, name := range []string{"One", "Two", "Three"} {
		suite.bill(show, suite.createRosterArtist(name, label.ID))
	}
	read, err := suite.labelService.GetLabelTouringArtists(label.ID, contracts.LabelTouringArtistsQuery{Limit: 10})
	suite.Require().NoError(err)
	suite.Equal([]string{"Head", "One", "Three", "Two"}, touringNames(read.Everywhere))
	suite.Equal([]string{"One", "Two"}, read.Everywhere[0].BilledWithNames)
	suite.Equal(3, read.Everywhere[0].BilledWithCount)
	suite.EqualValues(1, read.TotalShows)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelTouringArtists_NothingBooked() {
	label := suite.createTestLabel("Idle")
	suite.createRosterArtist("Idle Band", label.ID)
	read, err := suite.labelService.GetLabelTouringArtists(label.ID, contracts.LabelTouringArtistsQuery{NearLimit: 5, Limit: 10})
	suite.Require().NoError(err)
	suite.Equal(&contracts.LabelTouringArtistsResult{Near: []contracts.LabelTouringArtist{}, Everywhere: []contracts.LabelTouringArtist{}}, read)

	_, err = suite.labelService.GetLabelTouringArtists(label.ID+1000, contracts.LabelTouringArtistsQuery{Limit: 10})
	suite.Error(err)
}

func (suite *LabelServiceIntegrationTestSuite) TestGetLabelRosterPage_SortByName() {
	label := suite.createTestLabel("By Name")
	venue := suite.createRosterVenue("Name Room", "Honolulu", "HI")
	for _, name := range []string{"Charlie", "Alpha", "Bravo"} {
		suite.createRosterArtist(name, label.ID)
	}
	last := suite.createRosterArtist("Zulu", label.ID)
	suite.createRosterShow(last.ID, venue.ID, suite.rosterEvening(1), catalogm.ShowStatusApproved)

	head, total, err := suite.labelService.GetLabelRosterPage(label.ID, contracts.LabelRosterSortName, 2, 0)
	suite.Require().NoError(err)
	suite.EqualValues(4, total)
	suite.Equal([]string{"Alpha", "Bravo"}, rosterNames(head))
	tail, _, err := suite.labelService.GetLabelRosterPage(label.ID, contracts.LabelRosterSortName, 2, 2)
	suite.Require().NoError(err)
	suite.Equal([]string{"Charlie", "Zulu"}, rosterNames(tail))
	suite.NotNil(tail[1].NextShow)
	_, _, err = suite.labelService.GetLabelRosterPage(label.ID, "bogus", 2, 0)
	suite.Error(err)
}
