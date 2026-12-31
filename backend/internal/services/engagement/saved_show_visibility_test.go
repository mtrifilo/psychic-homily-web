package engagement

import (
	"fmt"
	"time"

	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	engagementm "psychic-homily-backend/internal/models/engagement"
)

var hiddenShowStatuses = []catalogm.ShowStatus{
	catalogm.ShowStatusPending, catalogm.ShowStatusPrivate, catalogm.ShowStatusRejected,
}

func (suite *SavedShowServiceIntegrationTestSuite) createAdmin() *authm.User {
	admin := suite.createTestUser()
	suite.Require().NoError(suite.db.Model(admin).Update("is_admin", true).Error)
	return admin
}

func (suite *SavedShowServiceIntegrationTestSuite) setShowStatus(showID uint, status catalogm.ShowStatus) {
	suite.Require().NoError(suite.db.Model(&catalogm.Show{}).Where("id = ?", showID).Update("status", status).Error)
}

func (suite *SavedShowServiceIntegrationTestSuite) savedRows(userID, showID uint) int64 {
	var rows int64
	suite.Require().NoError(suite.db.Model(&engagementm.UserBookmark{}).
		Where("user_id = ? AND entity_type = 'show' AND entity_id = ? AND action = 'save'", userID, showID).
		Count(&rows).Error)
	return rows
}

func (suite *SavedShowServiceIntegrationTestSuite) TestSaveShow_HiddenShowAnswersLikeMissing() {
	submitter, stranger, admin := suite.createTestUser(), suite.createTestUser(), suite.createAdmin()

	for _, status := range hiddenShowStatuses {
		show := suite.createApprovedShow("Unseen "+string(status), submitter.ID)
		suite.setShowStatus(show.ID, status)

		suite.Equal(apperrors.ErrShowNotFound(show.ID), suite.savedShowService.SaveShow(stranger.ID, show.ID), status)
		suite.Zero(suite.savedRows(stranger.ID, show.ID), status)

		for name, user := range map[string]*authm.User{"submitter": submitter, "admin": admin} {
			suite.NoError(suite.savedShowService.SaveShow(user.ID, show.ID), "%s, %s", status, name)
			suite.EqualValues(1, suite.savedRows(user.ID, show.ID), "%s, %s", status, name)
		}
	}

	// An id past the range of the id column names no show either.
	suite.Equal(apperrors.ErrShowNotFound(3_000_000_000), suite.savedShowService.SaveShow(stranger.ID, 3_000_000_000))
}

// Every page is full until the last one and the total counts the rows the pages
// hold, with hidden shows saved in between the visible ones.
func (suite *SavedShowServiceIntegrationTestSuite) TestGetUserSavedShows_HiddenShowsFollowTheViewer() {
	other, stranger, admin := suite.createTestUser(), suite.createTestUser(), suite.createAdmin()

	now := time.Now().UTC()
	for _, tc := range []struct {
		filter    string
		direction int
	}{{"", 1}, {"upcoming", 1}, {"past", -1}} {
		// Saved in this order, each a day further from today than the one before.
		var all, seenByStranger []uint
		for i := range 8 {
			submitter := other.ID
			hidden := i%2 == 1
			if i == 5 {
				submitter = stranger.ID
			}
			show := suite.createShowAt(fmt.Sprintf("%s bill %d", tc.filter, i), submitter,
				now.AddDate(0, 0, tc.direction*(i+3)), nil)
			for _, user := range []*authm.User{stranger, admin} {
				suite.Require().NoError(suite.db.Create(&engagementm.UserBookmark{
					UserID: user.ID, EntityType: engagementm.BookmarkEntityShow, EntityID: show.ID,
					Action: engagementm.BookmarkActionSave, CreatedAt: now.Add(-time.Duration(i) * time.Minute),
				}).Error)
			}
			if hidden {
				suite.setShowStatus(show.ID, hiddenShowStatuses[i/2%len(hiddenShowStatuses)])
			}
			all = append(all, show.ID)
			if !hidden || submitter == stranger.ID {
				seenByStranger = append(seenByStranger, show.ID)
			}
		}
		suite.Require().Len(seenByStranger, 5)

		for user, want := range map[*authm.User][]uint{stranger: seenByStranger, admin: all} {
			var got []uint
			for offset := 0; offset < len(want); offset += 2 {
				page, total, err := suite.savedShowService.GetUserSavedShows(user.ID, 2, offset, tc.filter)
				suite.Require().NoError(err)
				suite.EqualValues(len(want), total, "%q", tc.filter)
				suite.Len(page, min(2, len(want)-offset), "%q", tc.filter)
				for _, show := range page {
					got = append(got, show.ID)
				}
			}
			suite.Equal(want, got, "%q", tc.filter)
		}
		suite.Require().NoError(suite.db.Exec("DELETE FROM user_bookmarks").Error)
	}
}

// A show hidden after it was saved is not saved, for whoever may no longer see
// it, until it is visible again. It can still be unsaved.
func (suite *SavedShowServiceIntegrationTestSuite) TestSavedAnswers_ShowHiddenAfterSaving() {
	submitter, stranger, admin := suite.createTestUser(), suite.createTestUser(), suite.createAdmin()
	svc := suite.savedShowService

	for _, status := range hiddenShowStatuses {
		show := suite.createApprovedShow("Withdrawn "+string(status), submitter.ID)
		kept := suite.createApprovedShow("Kept "+string(status), submitter.ID)
		for _, user := range []*authm.User{submitter, stranger, admin} {
			suite.Require().NoError(svc.SaveShow(user.ID, show.ID))
			suite.Require().NoError(svc.SaveShow(user.ID, kept.ID))
		}

		assertSaved := func(user *authm.User, want bool, label string) {
			saved, err := svc.IsShowSaved(user.ID, show.ID)
			suite.Require().NoError(err)
			suite.Equal(want, saved, "%s: %s", status, label)

			wantIDs := map[uint]bool{kept.ID: true}
			if want {
				wantIDs[show.ID] = true
			}
			ids, err := svc.GetSavedShowIDs(user.ID, []uint{show.ID, kept.ID})
			suite.Require().NoError(err)
			suite.Equal(wantIDs, ids, "%s: %s", status, label)
		}

		assertSaved(stranger, true, "stranger, before")
		suite.setShowStatus(show.ID, status)
		assertSaved(stranger, false, "stranger, hidden")
		assertSaved(submitter, true, "submitter, hidden")
		assertSaved(admin, true, "admin, hidden")

		suite.setShowStatus(show.ID, catalogm.ShowStatusApproved)
		assertSaved(stranger, true, "stranger, visible again")

		suite.setShowStatus(show.ID, status)
		suite.Require().NoError(svc.UnsaveShow(stranger.ID, show.ID))
		suite.Zero(suite.savedRows(stranger.ID, show.ID), status)
	}
}

// The calendar carries public shows only, the viewer's own unpublished one
// included in what it leaves out.
func (suite *SavedShowServiceIntegrationTestSuite) TestSavedShowsCalendar_LeavesOutHiddenShows() {
	submitter, stranger := suite.createTestUser(), suite.createTestUser()
	calendar := NewCalendarService(suite.db, suite.savedShowService)

	visible := suite.createApprovedShow("Seen Bill", submitter.ID)
	saved := []*catalogm.Show{visible}
	for _, status := range hiddenShowStatuses {
		saved = append(saved, suite.createApprovedShow("Unseen Bill "+string(status), submitter.ID))
	}
	for _, show := range saved {
		suite.Require().NoError(suite.savedShowService.SaveShow(stranger.ID, show.ID))
		suite.Require().NoError(suite.savedShowService.SaveShow(submitter.ID, show.ID))
	}
	for i, status := range hiddenShowStatuses {
		suite.setShowStatus(saved[i+1].ID, status)
	}

	// Left out by the query, so a hidden save takes no place in the bounded feed.
	read, err := calendar.upcomingSavedShows(stranger.ID)
	suite.Require().NoError(err)
	suite.Require().Len(read, 1)
	suite.Equal(visible.ID, read[0].ID)

	for _, userID := range []uint{stranger.ID, submitter.ID} {
		data, err := calendar.GenerateICSFeed(userID, "https://psychichomily.com")
		suite.Require().NoError(err)
		suite.Contains(string(data), "Seen Bill")
		suite.NotContains(string(data), "Unseen Bill")
	}
}
