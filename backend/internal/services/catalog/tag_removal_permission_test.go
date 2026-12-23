package catalog

import (
	"fmt"

	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
)

// =============================================================================
// Who may remove a descriptive tag
// =============================================================================

// tagApplicationState is everything a removal may change, so a refusal can be
// compared whole.
type tagApplicationState struct {
	applications int64
	votes        int64
	usageCount   int
}

func (suite *TagServiceIntegrationTestSuite) tagApplicationState(tagID uint, entityType string, entityID uint) tagApplicationState {
	state := tagApplicationState{applications: suite.entityTagCount(tagID, entityType, entityID)}
	suite.Require().NoError(suite.db.Model(&catalogm.TagVote{}).
		Where("tag_id = ? AND entity_type = ? AND entity_id = ?", tagID, entityType, entityID).
		Count(&state.votes).Error)
	var tag catalogm.Tag
	suite.Require().NoError(suite.db.First(&tag, tagID).Error)
	state.usageCount = tag.UsageCount
	return state
}

func (suite *TagServiceIntegrationTestSuite) requireTagErrorCode(err error, code string, label string) {
	suite.Require().Error(err, label)
	var tagErr *apperrors.TagError
	suite.Require().ErrorAs(err, &tagErr, label)
	suite.Require().Equal(code, tagErr.Code, label)
}

// No trust tier stands in for having applied the tag: the tiers govern crew
// tags, and ownership or admin governs the rest.
func (suite *TagServiceIntegrationTestSuite) TestRemoveTagFromEntity_OnlyAdderOrAdmin() {
	adder := suite.createTestUserWithTier("removal-adder", "new_user")
	voter := suite.createTestUser("removal-voter")

	cases := []struct {
		name    string
		caller  *authm.User
		allowed bool
	}{
		{name: "adder", caller: adder, allowed: true},
		{name: "admin", caller: suite.createAdminUser("removal-admin"), allowed: true},
		{name: "new user", caller: suite.createTestUserWithTier("removal-new", "new_user")},
		{name: "contributor", caller: suite.createTestUserWithTier("removal-contributor", "contributor")},
		{name: "trusted contributor", caller: suite.createTestUserWithTier("removal-trusted", "trusted_contributor")},
		{name: "local ambassador", caller: suite.createTestUserWithTier("removal-ambassador", "local_ambassador")},
	}

	for i, category := range []string{catalogm.TagCategoryGenre, catalogm.TagCategoryLocale, catalogm.TagCategoryOther} {
		for j, tc := range cases {
			label := category + "/" + tc.name
			tag := suite.createTag(fmt.Sprintf("removal-%d-%d", i, j), category)
			artistID := suite.createArtist(fmt.Sprintf("Removal Band %d %d", i, j))
			_, err := suite.tagService.AddTagToEntity(tag.ID, "", "artist", artistID, adder.ID, "")
			suite.Require().NoError(err, label)
			suite.Require().NoError(suite.tagService.VoteOnTag(tag.ID, "artist", artistID, voter.ID, true), label)
			before := suite.tagApplicationState(tag.ID, "artist", artistID)
			suite.Require().Equal(tagApplicationState{applications: 1, votes: 1, usageCount: 1}, before, label)

			err = suite.tagService.RemoveTagFromEntity(tag.ID, "artist", artistID, tc.caller.ID)
			after := suite.tagApplicationState(tag.ID, "artist", artistID)

			if tc.allowed {
				suite.Require().NoError(err, label)
				suite.Assert().Equal(tagApplicationState{}, after, label)
				continue
			}
			suite.requireTagErrorCode(err, apperrors.CodeEntityTagRemoveForbidden, label)
			suite.Assert().Equal(before, after, label)
		}
	}
}

// A tag that is not applied answers "not applied" to everybody, including a
// caller who could not have removed it.
func (suite *TagServiceIntegrationTestSuite) TestRemoveTagFromEntity_NotAppliedAnswersNotFound() {
	tag := suite.createTag("never-applied", catalogm.TagCategoryGenre)
	artistID := suite.createArtist("Untagged Band")

	for name, user := range map[string]*authm.User{
		"admin":     suite.createAdminUser("not-applied-admin"),
		"non-admin": suite.createTestUser("not-applied-user"),
	} {
		err := suite.tagService.RemoveTagFromEntity(tag.ID, "artist", artistID, user.ID)
		suite.requireTagErrorCode(err, apperrors.CodeEntityTagNotFound, name)
	}
}

// The application the caller was authorized against is the only one the delete
// may take. Here it is replaced by somebody else's between the two, which must
// leave the replacement, its vote and the usage count alone.
func (suite *TagServiceIntegrationTestSuite) TestRemoveTagFromEntity_SparesApplicationReplacedAfterCheck() {
	adder := suite.createTestUser("replaced-adder")
	successor := suite.createTestUser("replaced-successor")
	tag := suite.createTag("replaced-tag", catalogm.TagCategoryGenre)
	artistID := suite.createArtist("Replaced Band")
	_, err := suite.tagService.AddTagToEntity(tag.ID, "", "artist", artistID, adder.ID, "")
	suite.Require().NoError(err)

	// Runs on a second connection, after the ownership check and before the
	// delete it guards.
	sqlDB, err := suite.db.DB()
	suite.Require().NoError(err)
	const callbackName = "test:replace_entity_tag"
	var replaceErr error
	replaced := false
	suite.Require().NoError(suite.db.Callback().Delete().Before("gorm:delete").Register(callbackName, func(tx *gorm.DB) {
		if replaced || tx.Statement.Table != "entity_tags" {
			return
		}
		replaced = true
		for _, statement := range []struct {
			sql  string
			args []any
		}{
			{"DELETE FROM entity_tags WHERE tag_id = $1 AND entity_type = 'artist' AND entity_id = $2", []any{tag.ID, artistID}},
			{"INSERT INTO entity_tags (tag_id, entity_type, entity_id, added_by_user_id) VALUES ($1, 'artist', $2, $3)", []any{tag.ID, artistID, successor.ID}},
			{"INSERT INTO tag_votes (tag_id, entity_type, entity_id, user_id, vote) VALUES ($1, 'artist', $2, $3, 1)", []any{tag.ID, artistID, successor.ID}},
		} {
			if _, replaceErr = sqlDB.Exec(statement.sql, statement.args...); replaceErr != nil {
				return
			}
		}
	}))
	defer func() { suite.Require().NoError(suite.db.Callback().Delete().Remove(callbackName)) }()

	err = suite.tagService.RemoveTagFromEntity(tag.ID, "artist", artistID, adder.ID)
	suite.Require().True(replaced, "the replacement must have run for this test to mean anything")
	suite.Require().NoError(replaceErr)
	suite.requireTagErrorCode(err, apperrors.CodeEntityTagNotFound, "replaced")

	suite.Assert().Equal(tagApplicationState{applications: 1, votes: 1, usageCount: 1},
		suite.tagApplicationState(tag.ID, "artist", artistID))
	var survivor catalogm.EntityTag
	suite.Require().NoError(suite.db.Where("tag_id = ? AND entity_id = ?", tag.ID, artistID).First(&survivor).Error)
	suite.Assert().Equal(successor.ID, survivor.AddedByUserID)
}
