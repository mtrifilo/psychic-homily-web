package catalog

import (
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
	notificationm "psychic-homily-backend/internal/models/notification"
)

// The venue page marks the shows of one venue-day's alert batch that are still
// on. These tests hold the fences the batch rows themselves do not: a batch row
// survives a show being pulled, cancelled or moved, and only this read keeps
// those shows from being marked.

// accrueAlertDay files shows into a venue's alert batch for a day, the way
// accrual does: one row per (venue, day, show).
func (suite *VenueServiceIntegrationTestSuite) accrueAlertDay(venueID uint, day string, showIDs ...uint) {
	for _, id := range showIDs {
		suite.Require().NoError(suite.db.Exec(`
			INSERT INTO venue_show_alert_batch (venue_id, alert_day, show_id)
			VALUES (?, ?::date, ?)`, venueID, day, id).Error)
	}
}

func alertDay(day string) time.Time {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		panic(err)
	}
	return t
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenueAnnouncedShowIDs_SoonestFirstForThatVenueAndDay() {
	venue := suite.createTestVenue("Valley Bar", "Phoenix", "AZ", true)
	other := suite.createTestVenue("Crescent Ballroom", "Phoenix", "AZ", true)
	user := suite.createTestUser()
	now := time.Now().UTC()

	later := suite.createApprovedShowAt(venue.ID, user.ID, now.AddDate(0, 2, 0))
	sooner := suite.createApprovedShowAt(venue.ID, user.ID, now.AddDate(0, 1, 0))
	nextDay := suite.createApprovedShowAt(venue.ID, user.ID, now.AddDate(0, 3, 0))
	elsewhere := suite.createApprovedShowAt(other.ID, user.ID, now.AddDate(0, 1, 0))

	suite.accrueAlertDay(venue.ID, "2026-11-19", later.ID, sooner.ID)
	suite.accrueAlertDay(venue.ID, "2026-11-20", nextDay.ID)
	suite.accrueAlertDay(other.ID, "2026-11-19", elsewhere.ID)

	ids, err := suite.venueService.GetVenueAnnouncedShowIDs(venue.ID, alertDay("2026-11-19"))
	suite.Require().NoError(err)
	suite.Equal([]uint{sooner.ID, later.ID}, ids,
		"only this venue's batch for this day, soonest first")
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenueAnnouncedShowIDs_LeavesOutShowsThatAreNoLongerOn() {
	venue := suite.createTestVenue("Valley Bar", "Phoenix", "AZ", true)
	other := suite.createTestVenue("Crescent Ballroom", "Phoenix", "AZ", true)
	user := suite.createTestUser()
	when := time.Now().UTC().AddDate(0, 1, 0)

	kept := suite.createApprovedShowAt(venue.ID, user.ID, when)
	cancelled := suite.createApprovedShowAt(venue.ID, user.ID, when)
	suite.Require().NoError(suite.db.Model(&catalogm.Show{}).
		Where("id = ?", cancelled.ID).Update("is_cancelled", true).Error)
	takenDown := suite.createApprovedShowAt(venue.ID, user.ID, when)
	suite.Require().NoError(suite.db.Model(&catalogm.Show{}).
		Where("id = ?", takenDown.ID).Update("status", catalogm.ShowStatusRejected).Error)
	madePrivate := suite.createApprovedShowAt(venue.ID, user.ID, when)
	suite.Require().NoError(suite.db.Model(&catalogm.Show{}).
		Where("id = ?", madePrivate.ID).Update("status", catalogm.ShowStatusPrivate).Error)
	moved := suite.createApprovedShowAt(venue.ID, user.ID, when)
	suite.Require().NoError(suite.db.Model(&catalogm.ShowVenue{}).
		Where("show_id = ?", moved.ID).Update("venue_id", other.ID).Error)
	partyNight := suite.createApprovedShowAt(venue.ID, user.ID, when)
	suite.Require().NoError(suite.db.Exec("DELETE FROM show_artists WHERE show_id = ?", partyNight.ID).Error)
	suite.Require().NoError(suite.db.Model(&catalogm.Show{}).
		Where("id = ?", partyNight.ID).Update("is_party_night", true).Error)

	suite.accrueAlertDay(venue.ID, "2026-11-19",
		kept.ID, cancelled.ID, takenDown.ID, madePrivate.ID, moved.ID, partyNight.ID)

	ids, err := suite.venueService.GetVenueAnnouncedShowIDs(venue.ID, alertDay("2026-11-19"))
	suite.Require().NoError(err)
	suite.Equal([]uint{kept.ID}, ids,
		"a cancelled, taken-down, private or moved show, or a party night, keeps its batch row but is not marked")
}

// The marks are the venue's, not one reader's: a show a reader already heard
// about through an artist alert is left out of THAT reader's venue alert, and
// is still marked on the page.
func (suite *VenueServiceIntegrationTestSuite) TestGetVenueAnnouncedShowIDs_IsNotNarrowedToOneReader() {
	venue := suite.createTestVenue("Valley Bar", "Phoenix", "AZ", true)
	user := suite.createTestUser()
	show := suite.createApprovedShowAt(venue.ID, user.ID, time.Now().UTC().AddDate(0, 1, 0))
	suite.accrueAlertDay(venue.ID, "2026-11-19", show.ID)

	told := &notificationm.NotificationLog{
		UserID:     user.ID,
		EntityType: notificationm.NotificationEntityArtistShowAlert,
		EntityID:   show.ID,
		Channel:    notificationm.NotificationChannelInApp,
		SentAt:     time.Now().UTC(),
	}
	suite.Require().NoError(suite.db.Create(told).Error)
	// TearDownTest does not know notification_log, and its users delete would
	// fail on this row's reference. A defer runs before TearDownTest does.
	defer suite.db.Delete(told)

	ids, err := suite.venueService.GetVenueAnnouncedShowIDs(venue.ID, alertDay("2026-11-19"))
	suite.Require().NoError(err)
	suite.Equal([]uint{show.ID}, ids)
}

func (suite *VenueServiceIntegrationTestSuite) TestGetVenueAnnouncedShowIDs_NoBatchIsAnEmptyList() {
	venue := suite.createTestVenue("Valley Bar", "Phoenix", "AZ", true)

	ids, err := suite.venueService.GetVenueAnnouncedShowIDs(venue.ID, alertDay("2026-11-19"))
	suite.Require().NoError(err)
	suite.Empty(ids)

	ids, err = suite.venueService.GetVenueAnnouncedShowIDs(venue.ID+1000, alertDay("2026-11-19"))
	suite.Require().NoError(err, "an unknown venue has no batches, which is not an error")
	suite.Empty(ids)
}
