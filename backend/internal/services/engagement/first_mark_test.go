package engagement

import (
	"psychic-homily-backend/internal/services/signupsteps"
)

// firstMarks is today's and every other day's first_mark total.
func (suite *SavedReleaseServiceIntegrationTestSuite) firstMarks() int64 {
	var total int64
	suite.Require().NoError(suite.db.Raw(
		"SELECT COALESCE(SUM(count), 0) FROM signup_step_counts WHERE step = 'first_mark'").Scan(&total).Error)
	return total
}

// Each way of marking counts an account's first mark, and nothing after it
// does: another kind of mark, a repeat, or the same one removed and made again.
func (suite *SavedReleaseServiceIntegrationTestSuite) TestFirstMark_CountedOnceWhicheverWayItIsMade() {
	suite.T().Cleanup(func() { suite.db.Exec("DELETE FROM signup_step_counts") })
	steps := signupsteps.NewSynchronousRecorder(suite.db)
	savedRelease := NewSavedReleaseService(suite.db, suite.releaseService)
	savedShow := NewSavedShowService(suite.db)
	follow := NewFollowService(suite.db)
	savedRelease.SetSignupSteps(steps)
	savedShow.SetSignupSteps(steps)
	follow.SetSignupSteps(steps)

	release := suite.createRelease("first-mark")
	var showID uint
	suite.Require().NoError(suite.db.Raw(
		"INSERT INTO shows (title, event_date, status) VALUES ('', NOW(), 'approved') RETURNING id").Scan(&showID).Error)
	suite.T().Cleanup(func() { suite.db.Exec("DELETE FROM shows WHERE id = ?", showID) })

	marks := []struct {
		name         string
		mark, unmark func(userID uint) error
	}{
		{"save a release",
			func(id uint) error { return savedRelease.SaveRelease(id, release.ID) },
			func(id uint) error { return savedRelease.UnsaveRelease(id, release.ID) }},
		{"save a show",
			func(id uint) error { return savedShow.SaveShow(id, showID) },
			func(id uint) error { return savedShow.UnsaveShow(id, showID) }},
		{"follow",
			func(id uint) error { return follow.Follow(id, "artist", 1) },
			func(id uint) error { return follow.Unfollow(id, "artist", 1) }},
	}
	for i, first := range marks {
		suite.Run(first.name, func() {
			user := suite.createUser(700 + i)
			before := suite.firstMarks()

			suite.Require().NoError(first.mark(user.ID))
			suite.Equal(before+1, suite.firstMarks())

			suite.Require().NoError(first.unmark(user.ID))
			for _, later := range marks {
				suite.Require().NoError(later.mark(user.ID))
				suite.Require().NoError(later.mark(user.ID))
			}
			suite.Equal(before+1, suite.firstMarks())
		})
	}
}

// A save that is refused is not a mark.
func (suite *SavedReleaseServiceIntegrationTestSuite) TestFirstMark_RefusedSaveIsNotOne() {
	steps := signupsteps.NewSynchronousRecorder(suite.db)
	savedRelease := NewSavedReleaseService(suite.db, suite.releaseService)
	savedRelease.SetSignupSteps(steps)
	user := suite.createUser(710)

	suite.Require().Error(savedRelease.SaveRelease(user.ID, 987654321))
	suite.Zero(suite.firstMarks())
}

// A mark is saved whether or not it can be counted.
func (suite *SavedReleaseServiceIntegrationTestSuite) TestFirstMark_FailedCountLeavesTheSave() {
	suite.Require().NoError(suite.db.Exec("ALTER TABLE signup_step_counts RENAME TO signup_step_counts_away").Error)
	savedRelease := NewSavedReleaseService(suite.db, suite.releaseService)
	savedRelease.SetSignupSteps(signupsteps.NewSynchronousRecorder(suite.db))
	user := suite.createUser(711)
	release := suite.createRelease("uncounted")

	err := savedRelease.SaveRelease(user.ID, release.ID)
	suite.Require().NoError(suite.db.Exec("ALTER TABLE signup_step_counts_away RENAME TO signup_step_counts").Error)
	suite.Require().NoError(err)
	suite.T().Cleanup(func() { suite.db.Exec("DELETE FROM signup_step_counts") })

	// The failed count did not use up the account's first mark.
	suite.Require().NoError(savedRelease.SaveRelease(user.ID, release.ID))
	suite.Equal(int64(1), suite.firstMarks())
}

// Submitting a show saves it by itself. That save is not a first mark, and the
// account's next deliberate one still is.
func (suite *SavedReleaseServiceIntegrationTestSuite) TestFirstMark_SubmittedShowIsNotOne() {
	suite.T().Cleanup(func() { suite.db.Exec("DELETE FROM signup_step_counts") })
	savedShow := NewSavedShowService(suite.db)
	savedShow.SetSignupSteps(signupsteps.NewSynchronousRecorder(suite.db))
	user := suite.createUser(712)
	var showID uint
	suite.Require().NoError(suite.db.Raw(
		"INSERT INTO shows (title, event_date, status) VALUES ('', NOW(), 'approved') RETURNING id").Scan(&showID).Error)
	suite.T().Cleanup(func() { suite.db.Exec("DELETE FROM shows WHERE id = ?", showID) })

	suite.Require().NoError(savedShow.SaveSubmittedShow(user.ID, showID))
	saved, err := savedShow.IsShowSaved(user.ID, showID)
	suite.Require().NoError(err)
	suite.True(saved)
	suite.Zero(suite.firstMarks())

	suite.Require().NoError(savedShow.SaveShow(user.ID, showID))
	suite.Equal(int64(1), suite.firstMarks())
}
