package user

import (
	authm "psychic-homily-backend/internal/models/auth"
)

// The two facts behind the deletion dialog's line about what stays on the
// site: comments a visitor can still read, and edits.

func (suite *UserServiceIntegrationTestSuite) summaryAccount(email string) uint {
	suite.T().Helper()
	user := &authm.User{Email: stringPtr(email), IsActive: true}
	suite.Require().NoError(suite.db.Create(user).Error)
	return user.ID
}

func (suite *UserServiceIntegrationTestSuite) insertComment(userID uint, entityType string, entityID uint, kind, visibility string) {
	suite.T().Helper()
	suite.Require().NoError(suite.db.Exec(
		`INSERT INTO comments (entity_type, entity_id, kind, user_id, body, body_html, visibility)
		VALUES (?, ?, ?, ?, 'text', '<p>text</p>', ?)`,
		entityType, entityID, kind, userID, visibility).Error)
}

func (suite *UserServiceIntegrationTestSuite) TestGetDeletionSummary_CountsOnlyCommentsAnyoneCanRead() {
	author := suite.summaryAccount("summary-comments@example.com")
	other := suite.summaryAccount("summary-comments-other@example.com")

	var hiddenShow uint
	suite.Require().NoError(suite.db.Raw(
		`INSERT INTO shows (title, event_date, status, created_at, updated_at) VALUES ('Unapproved', NOW(), 'pending', NOW(), NOW()) RETURNING id`,
	).Scan(&hiddenShow).Error)

	summary, err := suite.userService.GetDeletionSummary(author)
	suite.Require().NoError(err)
	suite.Zero(summary.CommentsCount)

	suite.insertComment(author, "artist", 1, "comment", "visible")
	suite.insertComment(author, "venue", 1, "comment", "visible")
	suite.insertComment(author, "artist", 1, "comment", "hidden_by_user")
	suite.insertComment(author, "artist", 1, "comment", "hidden_by_mod")
	suite.insertComment(author, "artist", 1, "comment", "pending_review")
	suite.insertComment(author, "artist", 1, "field_note", "visible")
	suite.insertComment(author, "show", hiddenShow, "comment", "visible")
	suite.insertComment(other, "artist", 1, "comment", "visible")

	summary, err = suite.userService.GetDeletionSummary(author)
	suite.Require().NoError(err)
	suite.Equal(int64(2), summary.CommentsCount)
	suite.False(summary.HasEdits, "a comment is not an edit")
}

func (suite *UserServiceIntegrationTestSuite) TestGetDeletionSummary_HasEditsFromEitherTable() {
	none := suite.summaryAccount("summary-no-edits@example.com")
	revised := suite.summaryAccount("summary-revision@example.com")
	suite.Require().NoError(suite.db.Exec(
		`INSERT INTO revisions (entity_type, entity_id, user_id, field_changes) VALUES ('artist', 1, ?, '[]')`, revised).Error)
	submitted := func(status string) uint {
		account := suite.summaryAccount("summary-" + status + "-edit@example.com")
		suite.Require().NoError(suite.db.Exec(
			`INSERT INTO pending_entity_edits (entity_type, entity_id, submitted_by, field_changes, summary, status) VALUES ('artist', 1, ?, '[]', 'fix', ?)`,
			account, status).Error)
		return account
	}

	for userID, want := range map[uint]bool{
		none:                  false,
		revised:               true,
		submitted("pending"):  true,
		submitted("approved"): true,
		submitted("rejected"): false,
	} {
		summary, err := suite.userService.GetDeletionSummary(userID)
		suite.Require().NoError(err)
		suite.Equal(want, summary.HasEdits, "account %d", userID)
		suite.Zero(summary.CommentsCount)
	}
}
