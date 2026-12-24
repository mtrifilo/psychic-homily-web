package catalog

import (
	"fmt"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

// The edit rule on a collection that is public and not collaborative. It stops
// at collections: an artist sharing the collection's id takes anybody's tag.
func (suite *TagServiceIntegrationTestSuite) TestAddTagToEntity_CollectionEditRule() {
	creator := suite.createTestUser("edit-rule-creator")
	stranger := suite.createTestUserWithTier("edit-rule-stranger", "local_ambassador")
	admin := suite.createAdminUser("edit-rule-admin")
	coll := suite.createCollection(creator.ID, "Edit Rule", true)
	setCollaborative := func(on bool) {
		suite.Require().NoError(suite.db.Model(coll).Update("collaborative", on).Error)
	}
	setCollaborative(false)
	tag := suite.createTag("edit-rule", catalogm.TagCategoryGenre)
	add := func(tagID, userID uint) error {
		_, err := suite.tagService.AddTagToEntity(tagID, "", catalogm.TagEntityCollection, coll.ID, userID, "")
		return err
	}
	requireForbidden := func(err error, label string) {
		var collErr *apperrors.CollectionError
		suite.Require().ErrorAs(err, &collErr, label)
		suite.Require().Equal(apperrors.CodeCollectionForbidden, collErr.Code, label)
	}

	requireForbidden(add(tag.ID, stranger.ID), "stranger")
	suite.Require().Zero(suite.entityTagCount(tag.ID, catalogm.TagEntityCollection, coll.ID))
	_, err := suite.tagService.AddTagToEntity(tag.ID, "", catalogm.TagEntityArtist, coll.ID, stranger.ID, "")
	suite.Require().NoError(err, "an artist has no edit rule")

	suite.Require().NoError(add(tag.ID, creator.ID), "creator")
	suite.Require().NoError(add(suite.createTag("edit-rule-admin", catalogm.TagCategoryGenre).ID, admin.ID), "admin")

	for i := 2; i < contracts.MaxCollectionTags; i++ {
		suite.Require().NoError(add(suite.createTag(fmt.Sprintf("edit-rule-fill-%d", i), catalogm.TagCategoryGenre).ID, creator.ID))
	}
	extra := suite.createTag("edit-rule-extra", catalogm.TagCategoryGenre)
	requireForbidden(add(extra.ID, stranger.ID), "stranger on a full collection")

	setCollaborative(true)
	suite.Require().NoError(suite.tagService.RemoveTagFromEntity(tag.ID, catalogm.TagEntityCollection, coll.ID, creator.ID))
	suite.Require().NoError(add(extra.ID, stranger.ID), "stranger on a collaborative collection")
}

// The service answers a collection that is missing, or private to somebody
// else, as the routes answer an entity the caller may not see. Collaborative
// and admin open neither.
func (suite *TagServiceIntegrationTestSuite) TestAddTagToEntity_UnseenCollectionAnswersMissing() {
	creator := suite.createTestUser("unseen-creator")
	stranger := suite.createTestUser("unseen-stranger")
	admin := suite.createAdminUser("unseen-admin")
	private := suite.createCollection(creator.ID, "Unseen", false)
	suite.Require().NoError(suite.db.Model(private).Update("collaborative", true).Error)
	tag := suite.createTag("unseen", catalogm.TagCategoryGenre)

	for label, target := range map[string]struct{ collectionID, userID uint }{
		"private, stranger": {private.ID, stranger.ID},
		"private, admin":    {private.ID, admin.ID},
		"missing, admin":    {99999999, admin.ID},
	} {
		_, err := suite.tagService.AddTagToEntity(tag.ID, "", catalogm.TagEntityCollection, target.collectionID, target.userID, "")
		suite.requireTagErrorCode(err, apperrors.CodeEntityTagNotFound, label)
		suite.Assert().Zero(suite.entityTagCount(tag.ID, catalogm.TagEntityCollection, target.collectionID), label)
	}
}
