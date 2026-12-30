package catalog

import (
	"fmt"

	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
	"psychic-homily-backend/internal/testutil"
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

// The creator's right reaches the tags on their own collection and stops there:
// not an entity of another type that shares the collection's id, and not a crew
// tag, which takes the trusted tier whoever owns the collection.
func (suite *TagServiceIntegrationTestSuite) TestRemoveTagFromEntity_CollectionCreatorScope() {
	creator := suite.createTestUserWithTier("scope-creator", "contributor")
	adder := suite.createTestUserWithTier("scope-adder", "trusted_contributor")
	coll := &communitym.Collection{
		Title: "Scope", Slug: fmt.Sprintf("scope-%d", creator.ID), CreatorID: creator.ID, IsPublic: true, DisplayMode: "unranked",
	}
	suite.Require().NoError(suite.db.Create(coll).Error)
	genre := suite.createTag("scope-genre", catalogm.TagCategoryGenre)
	crew := suite.createTag("Scope Crew", catalogm.TagCategoryCrew)

	for _, tc := range []struct {
		name       string
		tagID      uint
		entityType string
		refusal    string
	}{
		{name: "own collection", tagID: genre.ID, entityType: catalogm.TagEntityCollection},
		{name: "artist with the same id", tagID: genre.ID, entityType: catalogm.TagEntityArtist, refusal: apperrors.CodeEntityTagRemoveForbidden},
		{name: "crew tag on own collection", tagID: crew.ID, entityType: catalogm.TagEntityCollection, refusal: apperrors.CodeTagCategoryTierOnly},
	} {
		_, err := suite.tagService.AddTagToEntity(tc.tagID, "", tc.entityType, coll.ID, adder.ID, "")
		suite.Require().NoError(err, tc.name)
		suite.Require().NoError(suite.tagService.VoteOnTag(tc.tagID, tc.entityType, coll.ID, adder.ID, true), tc.name)
		before := suite.tagApplicationState(tc.tagID, tc.entityType, coll.ID)

		err = suite.tagService.RemoveTagFromEntity(tc.tagID, tc.entityType, coll.ID, creator.ID)
		after := suite.tagApplicationState(tc.tagID, tc.entityType, coll.ID)
		if tc.refusal == "" {
			suite.Require().NoError(err, tc.name)
			suite.Assert().Equal(tagApplicationState{}, after, tc.name)
			continue
		}
		suite.requireTagErrorCode(err, tc.refusal, tc.name)
		suite.Assert().Equal(before, after, tc.name)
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

	// The removal's only UPDATE is its first write, so this lands after the
	// ownership check and before the delete.
	hooked, replaced := testutil.WithWriteBeforeItsFirst(suite.T(), suite.db, func(*gorm.DB) {
		suite.Require().NoError(suite.tagService.RemoveTagFromEntity(tag.ID, "artist", artistID, adder.ID))
		_, addErr := suite.tagService.AddTagToEntity(tag.ID, "", "artist", artistID, successor.ID, "")
		suite.Require().NoError(addErr)
		suite.Require().NoError(suite.tagService.VoteOnTag(tag.ID, "artist", artistID, successor.ID, true))
	}, testutil.BeforeUpdate)

	err = NewTagService(hooked).RemoveTagFromEntity(tag.ID, "artist", artistID, adder.ID)
	suite.Require().True(*replaced, "the replacement must have run for this test to mean anything")
	suite.requireTagErrorCode(err, apperrors.CodeEntityTagNotFound, "replaced")

	suite.Assert().Equal(tagApplicationState{applications: 1, votes: 1, usageCount: 1},
		suite.tagApplicationState(tag.ID, "artist", artistID))
	var survivor catalogm.EntityTag
	suite.Require().NoError(suite.db.Where("tag_id = ? AND entity_id = ?", tag.ID, artistID).First(&survivor).Error)
	suite.Assert().Equal(&successor.ID, survivor.AddedByUserID)
}

// A merge keeps the application's row id and moves it to another tag, so the id
// alone does not identify what the caller was authorized to remove.
func (suite *TagServiceIntegrationTestSuite) TestRemoveTagFromEntity_SparesApplicationMergedAfterCheck() {
	admin := suite.createAdminUser("merged-admin")
	adder := suite.createTestUser("merged-adder")
	source := suite.createTag("merged-source", catalogm.TagCategoryGenre)
	target := suite.createTag("merged-target", catalogm.TagCategoryGenre)
	artistID := suite.createArtist("Merged Band")
	_, err := suite.tagService.AddTagToEntity(source.ID, "", "artist", artistID, adder.ID, "")
	suite.Require().NoError(err)
	suite.Require().NoError(suite.tagService.VoteOnTag(source.ID, "artist", artistID, adder.ID, true))

	hooked, merged := testutil.WithWriteBeforeItsFirst(suite.T(), suite.db, func(*gorm.DB) {
		_, mergeErr := suite.tagService.MergeTags(source.ID, target.ID, admin.ID)
		suite.Require().NoError(mergeErr)
	}, testutil.BeforeUpdate)

	err = NewTagService(hooked).RemoveTagFromEntity(source.ID, "artist", artistID, adder.ID)
	suite.Require().True(*merged, "the merge must have run for this test to mean anything")
	suite.requireTagErrorCode(err, apperrors.CodeEntityTagNotFound, "merged")
	suite.Assert().Equal(tagApplicationState{applications: 1, votes: 1, usageCount: 1},
		suite.tagApplicationState(target.ID, "artist", artistID))
}

// Deleting an entity while a tag is being removed from it must wait, not
// deadlock: the sweep starts once the removal holds the tag and application
// rows and has yet to reach the votes.
func (suite *TagServiceIntegrationTestSuite) TestRemoveTagFromEntity_DoesNotDeadlockWithEntityDelete() {
	adder := suite.createTestUser("deadlock-adder")
	tag := suite.createTag("deadlock-tag", catalogm.TagCategoryGenre)
	artistID := suite.createArtist("Deadlock Band")
	_, err := suite.tagService.AddTagToEntity(tag.ID, "", "artist", artistID, adder.ID, "")
	suite.Require().NoError(err)
	suite.Require().NoError(suite.tagService.VoteOnTag(tag.ID, "artist", artistID, adder.ID, true))

	beforeVoteDelete := func(hooked *gorm.DB, callback func(*gorm.DB)) error {
		return hooked.Callback().Delete().Before("gorm:delete").Register("test:before_vote_delete", func(tx *gorm.DB) {
			if tx.Statement.Table == "tag_votes" {
				callback(tx)
			}
		})
	}
	var sweep <-chan error
	sweepWaited := false
	hooked, started := testutil.WithWriteBeforeItsFirst(suite.T(), suite.db, func(*gorm.DB) {
		sweep = testutil.StartOnAnotherConnection(suite.T(), suite.db, func() error {
			return suite.db.Transaction(func(tx *gorm.DB) error {
				_, sweepErr := deleteEntityRefs(tx, entityTypeArtist, artistID)
				return sweepErr
			})
		})
		sweepWaited = len(sweep) == 0
	}, beforeVoteDelete)

	removeErr := NewTagService(hooked).RemoveTagFromEntity(tag.ID, "artist", artistID, adder.ID)
	suite.Require().True(*started, "the sweep must have started for this test to mean anything")
	suite.Require().NoError(testutil.AwaitConcurrentWrite(suite.T(), sweep))
	suite.Require().NoError(removeErr)
	suite.Assert().True(sweepWaited, "the sweep must wait for the removal holding the tag row")
	suite.Assert().Equal(tagApplicationState{}, suite.tagApplicationState(tag.ID, "artist", artistID))
}
