package notification

import (
	"fmt"
	catalogm "psychic-homily-backend/internal/models/catalog"
	notificationm "psychic-homily-backend/internal/models/notification"
	"psychic-homily-backend/internal/services/contracts"
	"time"
)

// Scene-follow fan-out tests (PSY-1341) — run inside NotificationFilterSuite
// (real Postgres, all migrations). Scene rows + follows are seeded directly:
// the registry's get-or-create is catalog's concern (tested there); this suite
// owns the notify semantics.

// seedSceneFollow creates a fallback-scope scene row for Phoenix/AZ (matching
// createTestVenue's city/state, no metro) and a follow for the user, with the
// optional notify mode stored in settings.
func (s *NotificationFilterSuite) seedSceneFollow(userID uint, mode string) uint {
	var sceneID uint
	s.Require().NoError(s.db.Raw(`
		INSERT INTO scenes (metro, city, state, slug)
		VALUES (NULL, 'Phoenix', 'AZ', 'phoenix-az')
		ON CONFLICT DO NOTHING
		RETURNING id`).Scan(&sceneID).Error)
	if sceneID == 0 {
		s.Require().NoError(s.db.Raw(`SELECT id FROM scenes WHERE slug = 'phoenix-az'`).Scan(&sceneID).Error)
	}
	if mode == "" {
		s.Require().NoError(s.db.Exec(`
			INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action, created_at)
			VALUES (?, 'scene', ?, 'follow', now())`, userID, sceneID).Error)
	} else {
		s.Require().NoError(s.db.Exec(`
			INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action, created_at, settings)
			VALUES (?, 'scene', ?, 'follow', now(), jsonb_build_object('scene_notify_mode', ?::text))`,
			userID, sceneID, mode).Error)
	}
	return sceneID
}

func (s *NotificationFilterSuite) followArtist(userID, artistID uint) {
	s.Require().NoError(s.db.Exec(`
		INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action, created_at)
		VALUES (?, 'artist', ?, 'follow', now())`, userID, artistID).Error)
}

func (s *NotificationFilterSuite) sceneLogCount(userID, showID uint) int64 {
	var n int64
	s.Require().NoError(s.db.Model(&notificationm.NotificationLog{}).
		Where("user_id = ? AND entity_type = 'show' AND entity_id = ?", userID, showID).
		Count(&n).Error)
	return n
}

func (s *NotificationFilterSuite) loadShow(showID uint) *catalogm.Show {
	var show catalogm.Show
	s.Require().NoError(s.db.First(&show, showID).Error)
	return &show
}

func (s *NotificationFilterSuite) TestSceneFollow_DefaultModeNotifiesAllShows() {
	userID := s.createTestUser()
	s.seedSceneFollow(userID, "")

	artistID := s.createTestArtist("Some Band")
	venueID := s.createTestVenue("The Rebel Lounge")
	showID := s.createTestShow("Scene Show", []uint{artistID}, []uint{venueID})

	// No filters exist at all — the scene fan-out must still run (the filter
	// pass's zero-match case must not early-return past it).
	s.Require().NoError(s.svc.MatchAndNotify(s.loadShow(showID)))
	s.Equal(int64(1), s.sceneLogCount(userID, showID))

	// Idempotent on re-approval: the dedup check, not the UNIQUE constraint
	// (filter_id NULLs compare distinct), prevents a second row.
	s.Require().NoError(s.svc.MatchAndNotify(s.loadShow(showID)))
	s.Equal(int64(1), s.sceneLogCount(userID, showID))
}

// No notify mode sends an email: a follower has no way to opt in to one. The
// in-app row must still be written.
func (s *NotificationFilterSuite) TestSceneFollow_NeverSendsEmail() {
	for _, mode := range []string{"", "all", "followed_bands_only"} {
		s.Run("mode="+mode, func() {
			capture := s.withCapturedEmail()
			userID := s.createTestUser()
			s.seedSceneFollow(userID, mode)
			artistID := s.createTestArtist("Quiet Band " + mode)
			if mode == "followed_bands_only" {
				// Followed with its own alerts off, so only the scene pass can
				// reach the user.
				s.followArtistWithAlerts(userID, artistID, `{"alerts":{"shows":{"in_app":false,"email":false}}}`)
			}
			venueID := s.createTestVenue("The Rebel Lounge " + mode)
			showID := s.createTestShow("Quiet Show "+mode, []uint{artistID}, []uint{venueID})

			s.Require().NoError(s.svc.MatchAndNotify(s.loadShow(showID)))
			s.Equal(int64(1), s.sceneLogCount(userID, showID))
			s.Empty(capture.sent)
		})
	}
}

// A scene row written when these notices also went out by email carries that
// channel. It still means the follower was told.
func (s *NotificationFilterSuite) TestSceneFollow_EarlierEmailRowStillCountsAsTold() {
	userID := s.createTestUser()
	s.seedSceneFollow(userID, "")
	venueID := s.createTestVenue("The Rebel Lounge")
	showID := s.createTestShow("Told Before", nil, []uint{venueID})
	s.Require().NoError(s.db.Create(&notificationm.NotificationLog{
		UserID: userID, EntityType: "show", EntityID: showID,
		Channel: notificationm.NotificationChannelEmail, SentAt: time.Now().UTC(),
	}).Error)

	s.Require().NoError(s.svc.MatchAndNotify(s.loadShow(showID)))
	s.Equal(int64(1), s.sceneLogCount(userID, showID))
}

// A busy scene must not use up the daily allowance of a custom alert whose
// email the user asked for.
func (s *NotificationFilterSuite) TestSceneFollow_RowsDoNotSpendFilterEmailAllowance() {
	capture := s.withCapturedEmail()
	userID := s.createTestUser()
	s.seedSceneFollow(userID, "")
	busyVenueID := s.createTestVenue("Busy Room")
	for i := 0; i < maxFilterEmailsPerDay; i++ {
		s.announce(s.createTestShow(fmt.Sprintf("Busy Show %d", i), nil, []uint{busyVenueID}))
	}
	s.Require().Empty(capture.sent)

	artistID := s.createTestArtist("Wanted Band")
	_, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name: "Wanted Band shows", ArtistIDs: []int64{int64(artistID)}, NotifyEmail: true, NotifyInApp: true,
	})
	s.Require().NoError(err)
	venueID := s.createTestVenue("The Rebel Lounge")
	showID := s.createTestShow("Wanted Show", []uint{artistID}, []uint{venueID})

	s.Require().NoError(s.svc.MatchAndNotify(s.loadShow(showID)))
	s.Len(capture.sent, 1)
}

// PSY-1466: "off" must suppress the immediate new-show notification entirely
// — no dedup log row, no email — regardless of the show's artists.
func (s *NotificationFilterSuite) TestSceneFollow_OffModeSuppressesNotification() {
	userID := s.createTestUser()
	s.seedSceneFollow(userID, "off")

	artistID := s.createTestArtist("Muted Band")
	s.followArtist(userID, artistID) // even a followed-band match must not override "off"
	venueID := s.createTestVenue("The Rebel Lounge")
	showID := s.createTestShow("Muted Show", []uint{artistID}, []uint{venueID})

	s.Require().NoError(s.svc.MatchAndNotify(s.loadShow(showID)))
	s.Equal(int64(0), s.sceneLogCount(userID, showID))
}

// PSY-1466: a show mapping to two scenes the user follows — one "off", one
// qualifying ("all") — must still produce exactly one notification. The "off"
// row must not veto the qualifying row regardless of iteration order.
func (s *NotificationFilterSuite) TestSceneFollow_OffFollowDoesNotVetoAnotherQualifyingFollow() {
	userID := s.createTestUser()
	s.seedSceneFollow(userID, "off") // phoenix-az

	var tucsonID uint
	s.Require().NoError(s.db.Raw(`
		INSERT INTO scenes (metro, city, state, slug)
		VALUES (NULL, 'Tucson', 'AZ', 'tucson-az') RETURNING id`).Scan(&tucsonID).Error)
	s.Require().NoError(s.db.Exec(`
		INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action, created_at)
		VALUES (?, 'scene', ?, 'follow', now())`, userID, tucsonID).Error)

	artistID := s.createTestArtist("Two City Band")
	phxVenue := s.createTestVenue("The Rebel Lounge")
	tucsonVenue := catalogm.Venue{Name: "Club Congress", City: "Tucson", State: "AZ"}
	s.Require().NoError(s.db.Create(&tucsonVenue).Error)

	showID := s.createTestShow("Off Plus All Show", []uint{artistID}, []uint{phxVenue, tucsonVenue.ID})
	s.Require().NoError(s.svc.MatchAndNotify(s.loadShow(showID)))
	s.Equal(int64(1), s.sceneLogCount(userID, showID))
}

// PSY-1466: when EVERY matching follow for a user is "off", the followed-
// bands gate must not be consulted at all — an artist match on an "off"
// scene follow must not accidentally qualify the user.
func (s *NotificationFilterSuite) TestSceneFollow_AllOffFollowsNeverNotify() {
	userID := s.createTestUser()
	s.seedSceneFollow(userID, "off")

	artistID := s.createTestArtist("Off Only Band")
	s.followArtist(userID, artistID)
	venueID := s.createTestVenue("The Rebel Lounge")
	showID := s.createTestShow("Off Only Show", []uint{artistID}, []uint{venueID})

	s.Require().NoError(s.svc.MatchAndNotify(s.loadShow(showID)))
	s.Equal(int64(0), s.sceneLogCount(userID, showID))
}

// The gate itself: only a scene follower who also follows a band on the bill
// qualifies.
//
// Since PSY-1896 the fan is reached by the ARTIST-follow pass, which runs first
// and is the more specific of the two — an artist follow is what makes them
// qualify here, so telling them "a band you follow announced a show" instead of
// "a show is on in Phoenix" spends the one per-(user, show) slot on the better
// sentence. The gate is unchanged; what moved is which system delivers.
func (s *NotificationFilterSuite) TestSceneFollow_FollowedBandsOnlyGate() {
	fan := s.createTestUser()     // follows the artist → notified
	tourist := s.createTestUser() // follows only the scene → gated out
	s.seedSceneFollow(fan, "followed_bands_only")
	s.seedSceneFollow(tourist, "followed_bands_only")

	artistID := s.createTestArtist("Followed Band")
	s.followArtist(fan, artistID)

	venueID := s.createTestVenue("The Rebel Lounge")
	showID := s.createTestShow("Gated Show", []uint{artistID}, []uint{venueID})

	s.Require().NoError(s.svc.MatchAndNotify(s.loadShow(showID)))

	s.Equal(int64(1), s.artistAlertRows(fan, showID, notificationm.NotificationChannelInApp),
		"the artist-follow pass claims the fan first")
	s.Equal(int64(0), s.sceneLogCount(fan, showID),
		"and the scene pass must not add a second notification on top of it")

	// The tourist follows no band on the bill, so neither system reaches them.
	s.Equal(int64(0), s.artistAlertRows(tourist, showID, notificationm.NotificationChannelInApp))
	s.Equal(int64(0), s.sceneLogCount(tourist, showID))
}

func (s *NotificationFilterSuite) TestSceneFollow_DedupsAgainstFilterMatch() {
	userID := s.createTestUser()
	s.seedSceneFollow(userID, "")

	artistID := s.createTestArtist("Filtered Band")
	venueID := s.createTestVenue("The Rebel Lounge")

	// A filter matching the artist — the user would match via BOTH systems.
	_, err := s.svc.CreateFilter(userID, contracts.CreateFilterInput{
		Name:        "Filtered Band shows",
		ArtistIDs:   []int64{int64(artistID)},
		NotifyEmail: true,
		NotifyInApp: true,
	})
	s.Require().NoError(err)

	showID := s.createTestShow("Doubly Matched Show", []uint{artistID}, []uint{venueID})
	s.Require().NoError(s.svc.MatchAndNotify(s.loadShow(showID)))

	// Exactly one notification: the filter's. The scene pass defers.
	s.Equal(int64(1), s.sceneLogCount(userID, showID))
}

func (s *NotificationFilterSuite) TestSceneFollow_AnyQualifyingFollowWins() {
	// User follows TWO scenes a multi-venue show maps to: one gated
	// (followed_bands_only, no matching artist follow) and one "all". The
	// explicit "all" subscription must win regardless of row order.
	userID := s.createTestUser()
	s.seedSceneFollow(userID, "followed_bands_only") // phoenix-az

	var tucsonID uint
	s.Require().NoError(s.db.Raw(`
		INSERT INTO scenes (metro, city, state, slug)
		VALUES (NULL, 'Tucson', 'AZ', 'tucson-az') RETURNING id`).Scan(&tucsonID).Error)
	s.Require().NoError(s.db.Exec(`
		INSERT INTO user_bookmarks (user_id, entity_type, entity_id, action, created_at)
		VALUES (?, 'scene', ?, 'follow', now())`, userID, tucsonID).Error)

	artistID := s.createTestArtist("Unfollowed Band")
	phxVenue := s.createTestVenue("The Rebel Lounge")
	tucsonVenue := catalogm.Venue{Name: "Club Congress", City: "Tucson", State: "AZ"}
	s.Require().NoError(s.db.Create(&tucsonVenue).Error)

	showID := s.createTestShow("Two City Show", []uint{artistID}, []uint{phxVenue, tucsonVenue.ID})
	s.Require().NoError(s.svc.MatchAndNotify(s.loadShow(showID)))
	s.Equal(int64(1), s.sceneLogCount(userID, showID))
}

func (s *NotificationFilterSuite) TestSceneFollow_SubmitterIsNotSelfNotified() {
	userID := s.createTestUser()
	s.seedSceneFollow(userID, "")

	artistID := s.createTestArtist("My Own Band")
	venueID := s.createTestVenue("The Rebel Lounge")
	showID := s.createTestShow("My Own Show", []uint{artistID}, []uint{venueID})
	s.Require().NoError(s.db.Exec(`UPDATE shows SET submitted_by = ? WHERE id = ?`, userID, showID).Error)

	s.Require().NoError(s.svc.MatchAndNotify(s.loadShow(showID)))
	s.Equal(int64(0), s.sceneLogCount(userID, showID))
}

func (s *NotificationFilterSuite) TestSceneFollow_FallbackRowMatchesMetroStampedVenue() {
	// Scope drift: a fallback scene row predates a venue-metro backfill. The
	// join must still connect them (normalized city/state, regardless of the
	// venue's new metro) so existing followers aren't stranded.
	userID := s.createTestUser()
	s.seedSceneFollow(userID, "")

	metro := "38060"
	venue := catalogm.Venue{Name: "Stamped Venue", City: "phoenix", State: "az", Metro: &metro}
	s.Require().NoError(s.db.Create(&venue).Error)
	artistID := s.createTestArtist("Drift Band")
	showID := s.createTestShow("Drift Show", []uint{artistID}, []uint{venue.ID})

	s.Require().NoError(s.svc.MatchAndNotify(s.loadShow(showID)))
	s.Equal(int64(1), s.sceneLogCount(userID, showID))
}
