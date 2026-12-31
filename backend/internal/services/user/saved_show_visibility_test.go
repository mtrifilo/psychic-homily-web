package user

import (
	"time"

	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	engagementm "psychic-homily-backend/internal/models/engagement"
)

// The export and the deletion dialog hold the saved shows the account's own list
// holds: one it may not see is in neither, one it submitted is in both.
func (suite *UserServiceIntegrationTestSuite) TestSavedShows_HiddenShowsFollowTheAccount() {
	submitter := suite.summaryAccount("saved-visibility-submitter@example.com")
	stranger := suite.summaryAccount("saved-visibility-stranger@example.com")
	admin := suite.summaryAccount("saved-visibility-admin@example.com")
	suite.Require().NoError(suite.db.Model(&authm.User{}).Where("id = ?", admin).Update("is_admin", true).Error)

	var visible, all []uint
	for _, status := range []catalogm.ShowStatus{
		catalogm.ShowStatusApproved, catalogm.ShowStatusPending, catalogm.ShowStatusPrivate, catalogm.ShowStatusRejected,
	} {
		show := &catalogm.Show{
			Title: "Saved " + string(status), EventDate: time.Now().UTC().AddDate(0, 0, 7),
			Status: status, SubmittedBy: &submitter,
		}
		suite.Require().NoError(suite.db.Create(show).Error)
		all = append(all, show.ID)
		if status == catalogm.ShowStatusApproved {
			visible = append(visible, show.ID)
		}
		for _, userID := range []uint{submitter, stranger, admin} {
			suite.Require().NoError(suite.db.Create(&engagementm.UserBookmark{
				UserID: userID, EntityType: engagementm.BookmarkEntityShow, EntityID: show.ID,
				Action: engagementm.BookmarkActionSave, CreatedAt: time.Now(),
			}).Error)
		}
	}

	for userID, want := range map[uint][]uint{submitter: all, stranger: visible, admin: all} {
		export, err := suite.userService.ExportUserData(userID)
		suite.Require().NoError(err)
		var exported []uint
		for _, show := range export.SavedShows {
			exported = append(exported, show.ShowID)
		}
		suite.ElementsMatch(want, exported, "account %d", userID)

		summary, err := suite.userService.GetDeletionSummary(userID)
		suite.Require().NoError(err)
		suite.EqualValues(len(want), summary.SavedShowsCount, "account %d", userID)
	}
}
