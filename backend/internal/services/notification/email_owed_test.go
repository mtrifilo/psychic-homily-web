package notification

import (
	"time"

	notificationm "psychic-homily-backend/internal/models/notification"
	"psychic-homily-backend/internal/services/contracts"
)

// One person gets at most one email and one bell entry per show, and only an
// email may cancel an email they switched on.

const (
	alertsBellOnly  = `{"alerts":{"shows":{"scope":"everywhere","email":false}}}`
	alertsWithEmail = `{"alerts":{"shows":{"scope":"everywhere","email":true}}}`
	alertsEmailOnly = `{"alerts":{"shows":{"scope":"everywhere","in_app":false,"email":true}}}`
)

// owedFixture is one user, one artist and one show at one venue, with every
// email captured.
type owedFixture struct {
	*NotificationFilterSuite
	capture                           *capturingEmailService
	userID, artistID, venueID, showID uint
}

func (s *NotificationFilterSuite) newOwedFixture(artist string) owedFixture {
	f := owedFixture{NotificationFilterSuite: s, capture: s.withCapturedEmail(), userID: s.createTestUser()}
	f.artistID = s.createTestArtist(artist)
	f.venueID = s.createTestVenue(artist + " Room")
	f.showID = s.createTestShow(artist+" live", []uint{f.artistID}, []uint{f.venueID})
	return f
}

func (f owedFixture) filterOnArtist(email bool) {
	_, err := f.svc.CreateFilter(f.userID, contracts.CreateFilterInput{
		Name: "Oneida shows", ArtistIDs: []int64{int64(f.artistID)}, NotifyEmail: email, NotifyInApp: true,
	})
	f.Require().NoError(err)
}

// requireTold asserts the emails sent, the bell entries listed and the unread
// badge, then that running everything again changes none of them.
func (f owedFixture) requireTold(emails, bellEntries int) {
	check := func(when string) {
		f.Len(f.capture.sent, emails, "emails, %s", when)
		entries, err := f.svc.GetUserNotifications(inboxViewer(f.userID), 20, 0)
		f.Require().NoError(err)
		f.Len(entries, bellEntries, "bell entries, %s", when)
		unread, err := f.svc.GetUnreadCount(inboxViewer(f.userID))
		f.Require().NoError(err)
		f.Equal(int64(bellEntries), int64(unread), "unread badge, %s", when)
	}
	check("first run")
	f.announce(f.showID)
	f.flushNow()
	check("after a retry")
}

func (s *NotificationFilterSuite) TestEmailOwed_InAppArtistAlertLeavesTheVenueEmail() {
	f := s.newOwedFixture("Oneida")
	f.followArtistWithAlerts(f.userID, f.artistID, alertsBellOnly)
	f.followVenueWithAlerts(f.userID, f.venueID, alertsWithEmail)

	f.announce(f.showID)
	f.Require().Empty(f.capture.sent)
	f.flushNow()

	f.requireTold(1, 1)
}

func (s *NotificationFilterSuite) TestEmailOwed_FilterWithoutEmailLeavesTheArtistEmail() {
	f := s.newOwedFixture("Oneida")
	f.filterOnArtist(false)
	f.followArtistWithAlerts(f.userID, f.artistID, alertsWithEmail)

	f.announce(f.showID)

	f.requireTold(1, 1)
}

func (s *NotificationFilterSuite) TestEmailOwed_FilterWithoutEmailLeavesTheVenueEmail() {
	f := s.newOwedFixture("Oneida")
	f.filterOnArtist(false)
	f.followVenueWithAlerts(f.userID, f.venueID, alertsWithEmail)

	f.announce(f.showID)
	f.flushNow()

	f.requireTold(1, 1)
}

func (s *NotificationFilterSuite) TestEmailOwed_InAppVenueAlertLeavesTheFilterEmailOfARetry() {
	f := s.newOwedFixture("Oneida")
	f.filterOnArtist(true)
	f.followVenueWithAlerts(f.userID, f.venueID, alertsBellOnly)

	allowFilterRows := f.rejectFilterRows()
	f.Require().Error(f.svc.MatchAndNotify(f.loadShow(f.showID)))
	f.Require().Equal(1, f.flushNow())
	f.Require().Empty(f.capture.sent)
	allowFilterRows()

	f.announce(f.showID)

	f.requireTold(1, 1)
}

func (s *NotificationFilterSuite) TestEmailOwed_InAppArtistAlertLeavesTheFilterEmailOfARetry() {
	f := s.newOwedFixture("Oneida")
	f.filterOnArtist(true)
	f.followArtistWithAlerts(f.userID, f.artistID, alertsBellOnly)

	allowFilterRows := f.rejectFilterRows()
	f.Require().Error(f.svc.MatchAndNotify(f.loadShow(f.showID)))
	f.Require().Empty(f.capture.sent)
	allowFilterRows()

	f.announce(f.showID)

	f.requireTold(1, 1)
	f.Equal(int64(1), f.inAppAlerts(f.userID, f.showID), "the artist alert keeps the bell entry")
}

func (s *NotificationFilterSuite) TestEmailOwed_EveryAlertWithEmailSendsOne() {
	f := s.newOwedFixture("Oneida")
	f.filterOnArtist(true)
	f.followArtistWithAlerts(f.userID, f.artistID, alertsWithEmail)
	f.followVenueWithAlerts(f.userID, f.venueID, alertsWithEmail)

	f.announce(f.showID)
	f.flushNow()

	f.requireTold(1, 1)
}

func (s *NotificationFilterSuite) TestEmailOwed_EveryAlertWithoutEmailSendsNone() {
	f := s.newOwedFixture("Oneida")
	f.filterOnArtist(false)
	f.followArtistWithAlerts(f.userID, f.artistID, alertsBellOnly)
	f.followVenueWithAlerts(f.userID, f.venueID, alertsBellOnly)

	f.announce(f.showID)
	f.flushNow()

	f.requireTold(0, 1)
}

// The venue's email went out first, so the retry owes the bell and no email.
func (s *NotificationFilterSuite) TestEmailOwed_VenueEmailCancelsTheEmailOfARetry() {
	for _, tc := range []struct {
		name  string
		setUp func(f owedFixture)
		fail  func() (restore func())
	}{
		{"filter", func(f owedFixture) { f.filterOnArtist(true) }, s.rejectFilterRows},
		{"artist", func(f owedFixture) {
			f.followArtistWithAlerts(f.userID, f.artistID, alertsWithEmail)
		}, s.breakArtistFollowerQuery},
	} {
		s.Run(tc.name, func() {
			f := s.newOwedFixture("Oneida " + tc.name)
			tc.setUp(f)
			f.followVenueWithAlerts(f.userID, f.venueID, alertsEmailOnly)

			restore := tc.fail()
			f.Require().Error(f.svc.MatchAndNotify(f.loadShow(f.showID)))
			restore()
			f.Require().Equal(1, f.flushNow())
			f.Require().Len(f.capture.sent, 1, "the venue email")

			f.announce(f.showID)

			f.requireTold(1, 1)
		})
	}
}

func (s *NotificationFilterSuite) TestEmailOwed_OneVenueEmailSettlesTheOther() {
	capture, userID := s.withCapturedEmail(), s.createTestUser()
	small, large := s.createTestVenue("Small Room"), s.createTestVenue("Large Room")
	showID := s.createTestShow("Two rooms", nil, []uint{small, large})
	s.followVenueWithAlerts(userID, small, alertsEmailOnly)
	s.followVenueWithAlerts(userID, large, alertsEmailOnly)

	s.announce(showID)
	s.Require().Equal(2, s.flushNow())

	s.Len(capture.sent, 1)
}

// A venue email that would list only edited shows is never sent, so it cancels
// nothing.
func (s *NotificationFilterSuite) TestEmailOwed_WithheldVenueEmailLeavesTheEmailOfARetry() {
	f := s.newOwedFixture("Oneida")
	f.followArtistWithAlerts(f.userID, f.artistID, alertsWithEmail)
	f.followVenueWithAlerts(f.userID, f.venueID, alertsEmailOnly)

	restore := f.breakArtistFollowerQuery()
	f.Require().Error(f.svc.MatchAndNotify(f.loadShow(f.showID)))
	restore()
	f.Require().NoError(f.db.Exec(
		`UPDATE shows SET updated_at = now() + interval '1 minute' WHERE id = ?`, f.showID).Error)
	f.Require().Equal(1, f.flushNow())
	f.Require().Empty(f.capture.sent, "the edited show is left out of the venue email")

	f.announce(f.showID)

	f.requireTold(1, 1)
}

func (s *NotificationFilterSuite) TestEmailOwed_InAppVenueAlertLeavesTheArtistEmailOfARetry() {
	f := s.newOwedFixture("Oneida")
	f.followArtistWithAlerts(f.userID, f.artistID, alertsWithEmail)
	f.followVenueWithAlerts(f.userID, f.venueID, alertsBellOnly)

	restore := f.breakArtistFollowerQuery()
	f.Require().Error(f.svc.MatchAndNotify(f.loadShow(f.showID)))
	restore()
	f.Require().Equal(1, f.flushNow())
	f.Require().Empty(f.capture.sent)

	f.announce(f.showID)

	// The artist pass does not defer to the venue's bell entry, so there are two.
	f.requireTold(1, 2)
}

type unconfiguredEmailService struct{ mockEmailService }

func (*unconfiguredEmailService) IsConfigured() bool { return false }

// Without an email service nothing is sent, so the row must not claim an email.
func (s *NotificationFilterSuite) TestEmailOwed_UnconfiguredEmailServiceClaimsNoEmail() {
	f := s.newOwedFixture("Oneida")
	f.filterOnArtist(true)

	f.svc.emailService = &unconfiguredEmailService{}
	f.announce(f.showID)
	f.svc.emailService = f.capture

	f.announce(f.showID)

	f.requireTold(1, 1)
}

// A filter row states whether an email went with it.
func (s *NotificationFilterSuite) TestEmailOwed_FilterRowSaysWhetherItEmailed() {
	for _, tc := range []struct {
		name  string
		email bool
		want  string
	}{
		{"email on", true, notificationm.NotificationChannelEmail},
		{"email off", false, notificationm.NotificationChannelInApp},
	} {
		s.Run(tc.name, func() {
			f := s.newOwedFixture("Oneida " + tc.name)
			f.filterOnArtist(tc.email)
			f.announce(f.showID)

			var row notificationm.NotificationLog
			f.Require().NoError(f.db.Where("user_id = ?", f.userID).First(&row).Error)
			f.Equal(tc.want, row.Channel)
		})
	}
}

// Rows of an in-app-only filter do not use up the daily email allowance.
func (s *NotificationFilterSuite) TestEmailOwed_InAppFilterRowsLeaveTheDailyCap() {
	f := s.newOwedFixture("Oneida")
	f.filterOnArtist(true)
	seed := func(channel string) {
		for i := range maxFilterEmailsPerDay {
			f.Require().NoError(f.db.Create(&notificationm.NotificationLog{
				UserID: f.userID, EntityType: notificationm.NotificationEntityShow, EntityID: uint(900000 + i),
				Channel: channel, SentAt: time.Now().UTC(),
			}).Error)
		}
	}
	seed(notificationm.NotificationChannelInApp)
	f.True(f.svc.withinDailyShowEmailCap(f.userID))

	seed(notificationm.NotificationChannelEmailOnly)
	f.announce(f.showID)
	f.Empty(f.capture.sent, "a day's worth of emails is already recorded")
}
