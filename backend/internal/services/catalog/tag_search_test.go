package catalog

import (
	"fmt"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
)

// createNumberedArtist is createArtist for a name reused within a test.
func (suite *TagServiceIntegrationTestSuite) createNumberedArtist(name string) uint {
	var n int64
	suite.Require().NoError(suite.db.Model(&catalogm.Artist{}).Count(&n).Error)
	return suite.createArtist(fmt.Sprintf("%s %d", name, n))
}

// tagSearchNames runs one query through both searches and requires them to
// agree on membership, returning each one's order.
func (suite *TagServiceIntegrationTestSuite) tagSearchNames(query string) (picker, browse []string) {
	results, err := suite.tagService.SearchTags(query, 50, "")
	suite.Require().NoError(err, query)
	for _, r := range results {
		picker = append(picker, r.Tag.Name)
	}
	tags, total, err := suite.tagService.ListTags("", query, nil, "usage", 50, 0, "", nil)
	suite.Require().NoError(err, query)
	suite.Require().Equal(int64(len(tags)), total, query)
	for _, tag := range tags {
		browse = append(browse, tag.Name)
	}
	suite.Require().ElementsMatch(picker, browse, query)
	return picker, browse
}

func (suite *TagServiceIntegrationTestSuite) TestTagSearch_IgnoresSpacingAndPunctuation() {
	suite.createTag("post-punk", "genre")
	suite.createTag("hip hop", "genre")
	suite.createTag("rock'n'roll", "genre")
	drum := suite.createTag("jungle", "genre")
	_, err := suite.tagService.CreateAlias(drum.ID, "drum & bass")
	suite.Require().NoError(err)

	for query, want := range map[string]string{
		"post punk":    "post-punk",
		" PostPunk ":   "post-punk",
		"post_punk":    "post-punk",
		"hiphop":       "hip hop",
		"hip-hop":      "hip hop",
		"rock n roll":  "rock'n'roll",
		"rock\u2019n":  "rock'n'roll",
		"drum-bass":    "jungle",
		"post%punk":    "post-punk",
		"post\\punk":   "post-punk",
		"post\u2013pu": "post-punk",
	} {
		picker, browse := suite.tagSearchNames(query)
		suite.Assert().Equal([]string{want}, picker, query)
		suite.Assert().Equal([]string{want}, browse, query)
	}

	results, err := suite.tagService.SearchTags("drumbass", 10, "")
	suite.Require().NoError(err)
	suite.Require().Len(results, 1)
	suite.Assert().Equal("drum & bass", results[0].MatchedAlias)
	results, err = suite.tagService.SearchTags("post punk", 10, "")
	suite.Require().NoError(err)
	suite.Require().Len(results, 1)
	suite.Assert().Empty(results[0].MatchedAlias)
}

// A query that is only punctuation, or keeps one letter once punctuation is
// dropped, matches literally: ignoring it would match nearly every tag.
func (suite *TagServiceIntegrationTestSuite) TestTagSearch_PunctuationOnlyQueryMatchesLiterally() {
	suite.createTag("punk", "genre")
	suite.createTag("c-pop", "genre")
	suite.createTag("100% vinyl", "other")

	for query, want := range map[string][]string{
		"%":   {"100% vinyl"},
		"_":   nil,
		"-":   {"c-pop"},
		"c++": nil,
	} {
		picker, _ := suite.tagSearchNames(query)
		suite.Assert().Equal(want, picker, query)
	}
}

// Closeness outranks use, and use still orders tags of equal closeness.
func (suite *TagServiceIntegrationTestSuite) TestTagSearch_ExactMatchFirst() {
	user := suite.createTestUser("search-order")
	use := func(tag *catalogm.Tag, times int) {
		for range times {
			_, err := suite.tagService.AddTagToEntity(tag.ID, "", "artist", suite.createNumberedArtist("Order Band"), user.ID, "")
			suite.Require().NoError(err)
		}
	}
	use(suite.createTag("punk rock", "genre"), 4)
	use(suite.createTag("indie rock", "genre"), 3)
	use(suite.createTag("indie", "genre"), 1)
	use(suite.createTag("indie pop", "genre"), 2)
	suite.createTag("krautrock", "genre")
	suite.createTag("synth pop", "genre")
	use(suite.createTag("synth-pop", "genre"), 2)
	suite.createTag("synthpop", "genre")
	aliased := suite.createTag("dream pop", "genre")
	_, err := suite.tagService.CreateAlias(aliased.ID, "indie-pop-ish")
	suite.Require().NoError(err)
	_, err = suite.tagService.CreateAlias(aliased.ID, "rock")
	suite.Require().NoError(err)

	for query, want := range map[string][]string{
		"indie":     {"indie", "indie rock", "indie pop", "dream pop"},
		"synthpop":  {"synthpop", "synth-pop", "synth pop"},
		"synth pop": {"synth pop", "synth-pop", "synthpop"},
		"rock":      {"dream pop", "punk rock", "indie rock", "krautrock"},
		// "punk rock" matches only across its space.
		"kr": {"krautrock", "punk rock"},
	} {
		picker, browse := suite.tagSearchNames(query)
		suite.Assert().Equal(want, picker, query)
		suite.Assert().Equal(want, browse, query)
	}

	// The limit is applied after the order.
	results, err := suite.tagService.SearchTags("indie", 1, "")
	suite.Require().NoError(err)
	suite.Require().Len(results, 1)
	suite.Assert().Equal("indie", results[0].Tag.Name)

	byName, _, err := suite.tagService.ListTags("", "synthpop", nil, "name", 1, 0, "", nil)
	suite.Require().NoError(err)
	suite.Require().Len(byName, 1)
	suite.Assert().Equal("synthpop", byName[0].Name)
}

// Applying an existing tag needs no tier, however the caller spells it. The
// refusal stands where nothing matches.
func (suite *TagServiceIntegrationTestSuite) TestAddTagToEntity_NewUserReachesExistingTag() {
	user := suite.createTestUserWithTier("variant-new", "new_user")
	postPunk := suite.createTag("post-punk", "genre")
	hipHop := suite.createTag("hip hop", "genre")
	jungle := suite.createTag("jungle", "genre")
	_, err := suite.tagService.CreateAlias(jungle.ID, "drum & bass")
	suite.Require().NoError(err)
	before := suite.countTags()

	for typed, want := range map[string]uint{
		"post punk":     postPunk.ID,
		"  Post Punk  ": postPunk.ID,
		"postpunk":      postPunk.ID,
		"hiphop":        hipHop.ID,
		"Hip-Hop":       hipHop.ID,
		"drum & bass":   jungle.ID,
		" drum-bass ":   jungle.ID,
	} {
		et, err := suite.tagService.AddTagToEntity(0, typed, "artist", suite.createNumberedArtist("Variant Band"), user.ID, "genre")
		suite.Require().NoError(err, typed)
		suite.Assert().Equal(want, et.TagID, typed)
	}

	for _, typed := range []string{"post", "post punk revival", "!!", "x"} {
		_, err := suite.tagService.AddTagToEntity(0, typed, "artist", suite.createNumberedArtist("Variant Band"), user.ID, "genre")
		suite.requireTagErrorCode(err, apperrors.CodeTagCreationForbidden, typed)
	}
	suite.Assert().Equal(before, suite.countTags())
}

// The loose spellings answer only within the requested category, so no genre
// request is answered with a crew tag, and a crew request that finds its tag
// still meets the membership gate.
func (suite *TagServiceIntegrationTestSuite) TestAddTagToEntity_VariantLookupKeepsCrewGates() {
	newUser := suite.createTestUserWithTier("variant-crew-new", "new_user")
	contributor := suite.createTestUserWithTier("variant-crew-contributor", "contributor")
	trusted := suite.createTestUserWithTier("variant-crew-trusted", "trusted_contributor")
	crew := suite.createTag("Desert Trash", catalogm.TagCategoryCrew)
	_, err := suite.tagService.CreateAlias(crew.ID, "D.T. Presents")
	suite.Require().NoError(err)
	before := suite.countTags()

	for _, typed := range []string{"desert-trash", "deserttrash", "dt presents"} {
		_, err := suite.tagService.AddTagToEntity(0, typed, "artist", suite.createNumberedArtist("Crew Variant"), newUser.ID, catalogm.TagCategoryGenre)
		suite.requireTagErrorCode(err, apperrors.CodeTagCreationForbidden, typed)

		for _, userID := range []uint{newUser.ID, contributor.ID} {
			_, err = suite.tagService.AddTagToEntity(0, typed, "artist", suite.createNumberedArtist("Crew Variant"), userID, catalogm.TagCategoryCrew)
			suite.requireTagErrorCode(err, apperrors.CodeTagCategoryTierOnly, typed)
		}

		et, err := suite.tagService.AddTagToEntity(0, typed, "artist", suite.createNumberedArtist("Crew Variant"), trusted.ID, catalogm.TagCategoryCrew)
		suite.Require().NoError(err, typed)
		suite.Assert().Equal(crew.ID, et.TagID, typed)
	}
	suite.Assert().Equal(before, suite.countTags())

	et, err := suite.tagService.AddTagToEntity(0, "deserttrash", "artist", suite.createNumberedArtist("Crew Variant"), contributor.ID, catalogm.TagCategoryGenre)
	suite.Require().NoError(err)
	suite.Assert().NotEqual(crew.ID, et.TagID)
}

func (suite *TagServiceIntegrationTestSuite) TestAddTagToEntity_InlineCreate_SavesCreator() {
	creator := suite.createTestUserWithTier("inline-creator", "contributor")
	later := suite.createTestUserWithTier("inline-later", "contributor")

	et, err := suite.tagService.AddTagToEntity(0, "egg punk", "artist", suite.createNumberedArtist("Egg One"), creator.ID, "genre")
	suite.Require().NoError(err)
	_, err = suite.tagService.AddTagToEntity(0, "egg-punk", "artist", suite.createNumberedArtist("Egg Two"), later.ID, "genre")
	suite.Require().NoError(err)

	var tag catalogm.Tag
	suite.Require().NoError(suite.db.First(&tag, et.TagID).Error)
	suite.Require().NotNil(tag.CreatedByUserID)
	suite.Assert().Equal(creator.ID, *tag.CreatedByUserID)
}

func (suite *TagServiceIntegrationTestSuite) TestListEntityTags_Order() {
	user := suite.createTestUser("order-tagger")
	voters := []uint{user.ID, suite.createTestUser("order-b").ID, suite.createTestUser("order-c").ID}
	artistID := suite.createNumberedArtist("Ordered Band")

	for _, fixture := range []struct {
		name      string
		otherUses int
		votes     []bool
	}{
		{name: "disputed popular", otherUses: 3, votes: []bool{true, false, false}},
		{name: "downvoted", otherUses: 2, votes: []bool{false}},
		{name: "zither"},
		{name: "Ambient"},
		{name: "used", otherUses: 1},
		{name: "upvoted", votes: []bool{true}},
	} {
		tag := suite.createTag(fixture.name, "genre")
		_, err := suite.tagService.AddTagToEntity(tag.ID, "", "artist", artistID, user.ID, "")
		suite.Require().NoError(err)
		for range fixture.otherUses {
			_, err := suite.tagService.AddTagToEntity(tag.ID, "", "artist", suite.createNumberedArtist("Other Band"), user.ID, "")
			suite.Require().NoError(err)
		}
		for i, up := range fixture.votes {
			suite.Require().NoError(suite.tagService.VoteOnTag(tag.ID, "artist", artistID, voters[i], up))
		}
	}

	tags, err := suite.tagService.ListEntityTags("artist", artistID, voters[1])
	suite.Require().NoError(err)
	var names []string
	for _, tag := range tags {
		names = append(names, tag.Name)
		if tag.Name == "disputed popular" {
			suite.Assert().Equal([]int{1, 2}, []int{tag.Upvotes, tag.Downvotes})
			suite.Require().NotNil(tag.UserVote)
			suite.Assert().Equal(-1, *tag.UserVote)
		} else {
			suite.Assert().Nil(tag.UserVote, tag.Name)
		}
	}
	suite.Assert().Equal([]string{"upvoted", "used", "Ambient", "zither", "disputed popular", "downvoted"}, names)
}
