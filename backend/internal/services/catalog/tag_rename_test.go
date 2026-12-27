package catalog

import (
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/testutil"
)

// noTagLinks leaves every link column alone in an UpdateTag call.
var noTagLinks = catalogm.TagLinks{}

func (suite *TagServiceIntegrationTestSuite) renameTag(tagID uint, name string) {
	_, err := suite.tagService.UpdateTag(tagID, &name, nil, nil, nil, nil, noTagLinks)
	suite.Require().NoError(err)
}

func (suite *TagServiceIntegrationTestSuite) aliasNames(tagID uint) []string {
	aliases, err := suite.tagService.ListAliases(tagID)
	suite.Require().NoError(err)
	names := make([]string, len(aliases))
	for i, a := range aliases {
		names[i] = a.Alias
	}
	return names
}

func (suite *TagServiceIntegrationTestSuite) TestRenameTag_OldNameFindsTheRenamedTag() {
	user := suite.createTestUser("renamer")
	artistID := suite.createArtist("Renamed Tag Band")
	tag := suite.createTag("Shoe Gaze", "genre")
	suite.renameTag(tag.ID, "dream pop")

	results, err := suite.tagService.SearchTags("shoe gaze", 10, "")
	suite.Require().NoError(err)
	suite.Require().Len(results, 1)
	suite.Equal(tag.ID, results[0].Tag.ID)
	suite.Equal("Shoe Gaze", results[0].MatchedAlias)

	applied, err := suite.tagService.AddTagToEntity(0, "shoe gaze", "artist", artistID, user.ID, "")
	suite.Require().NoError(err)
	suite.Equal(tag.ID, applied.TagID)
}

func (suite *TagServiceIntegrationTestSuite) TestRenameTag_ToOneOfItsOwnNames() {
	tag := suite.createTag("first", "genre")
	_, err := suite.tagService.CreateAlias(tag.ID, "third")
	suite.Require().NoError(err)

	suite.renameTag(tag.ID, "second")
	suite.Equal([]string{"first", "third"}, suite.aliasNames(tag.ID))
	suite.renameTag(tag.ID, "FIRST")
	suite.Equal([]string{"second", "third"}, suite.aliasNames(tag.ID), "renamed back")
	suite.renameTag(tag.ID, "Third")
	suite.Equal([]string{"FIRST", "second"}, suite.aliasNames(tag.ID), "renamed to its own alias")
	suite.renameTag(tag.ID, "third")
	suite.renameTag(tag.ID, "third")
	suite.Equal([]string{"FIRST", "second"}, suite.aliasNames(tag.ID), "a change of case leaves no alias")
}

// The old name is already another tag's alias, so it keeps meaning that tag.
func (suite *TagServiceIntegrationTestSuite) TestRenameTag_OldNameIsAnotherTagsAlias() {
	other := suite.createTag("noise", "genre")
	_, err := suite.tagService.CreateAlias(other.ID, "racket")
	suite.Require().NoError(err)
	tag := suite.createTag("Racket", "genre")

	suite.renameTag(tag.ID, "din")
	suite.Empty(suite.aliasNames(tag.ID))
	suite.Equal([]string{"racket"}, suite.aliasNames(other.ID))
}

func (suite *TagServiceIntegrationTestSuite) TestRenameTag_RefusedRenameChangesNoAlias() {
	suite.createTag("taken", "genre")
	tag := suite.createTag("original", "genre")
	_, err := suite.tagService.CreateAlias(tag.ID, "kept alias")
	suite.Require().NoError(err)

	name := "Taken"
	_, err = suite.tagService.UpdateTag(tag.ID, &name, nil, nil, nil, nil, noTagLinks)
	suite.Require().Error(err)
	suite.Equal([]string{"kept alias"}, suite.aliasNames(tag.ID))
}

// Once a tag bears the old name, the name means that tag, in search and when it
// is typed onto an entity.
func (suite *TagServiceIntegrationTestSuite) TestRenameTag_OldNameTakenByANewTag() {
	user := suite.createTestUser("retaker")
	artistID := suite.createArtist("Retaken Tag Band")
	renamed := suite.createTag("shoegaze", "genre")
	suite.renameTag(renamed.ID, "dream pop")
	taker := suite.createTag("Shoegaze", "genre")

	results, err := suite.tagService.SearchTags("shoegaze", 10, "")
	suite.Require().NoError(err)
	suite.Require().Len(results, 2)
	suite.Equal(taker.ID, results[0].Tag.ID)

	applied, err := suite.tagService.AddTagToEntity(0, "shoegaze", "artist", artistID, user.ID, "")
	suite.Require().NoError(err)
	suite.Equal(taker.ID, applied.TagID)
}

// A rename that cannot store the old name does not happen: nothing else keeps
// that name.
func (suite *TagServiceIntegrationTestSuite) TestRenameTag_FailedAliasUndoesTheRename() {
	tag := suite.createTag("original", "genre")
	testutil.FailInserts(suite.T(), suite.db, "tag_aliases")

	name := "renamed"
	_, err := suite.tagService.UpdateTag(tag.ID, &name, nil, nil, nil, nil, noTagLinks)
	suite.Require().ErrorContains(err, testutil.FailedInsertMessage)

	found, err := suite.tagService.GetTag(tag.ID)
	suite.Require().NoError(err)
	suite.Equal("original", found.Name)
	suite.Equal(tag.Slug, found.Slug)
}
