package catalog

import (
	"encoding/json"
	"fmt"
	"strings"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
)

// createNumberedArtist is createArtist for a name reused within a test.
func (suite *TagServiceIntegrationTestSuite) createNumberedArtist(name string) uint {
	var n int64
	suite.Require().NoError(suite.db.Model(&catalogm.Artist{}).Count(&n).Error)
	return suite.createArtist(fmt.Sprintf("%s %d", name, n))
}

func (suite *TagServiceIntegrationTestSuite) createPrivateCollection(creatorID uint, n int) uint {
	coll := &communitym.Collection{
		Title: "Private", Slug: fmt.Sprintf("private-%d-%d", creatorID, n), CreatorID: creatorID, DisplayMode: "unranked",
	}
	suite.Require().NoError(suite.db.Create(coll).Error)
	suite.Require().NoError(suite.db.Model(coll).Update("is_public", false).Error)
	return coll.ID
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
		// Long enough for the spelling pattern, and all operators to it.
		"c+++": nil,
		"((((": nil,
		"****": nil,
		"....": nil,
		"p|||": nil,
		"[[]]": nil,
	} {
		picker, _ := suite.tagSearchNames(query)
		suite.Assert().Equal(want, picker, query)
	}
}

// Dropping punctuation must not make a short name part of longer ones, nor run
// two words together. A wrong hit is what the picker applies on Enter, and any
// hit hides its offer to create the tag.
func (suite *TagServiceIntegrationTestSuite) TestTagSearch_FoldingAddsNoUnrelatedMatches() {
	for _, name := range []string{"hardcore", "Latin American", "ukulele", "alt rap", "D.I.Y."} {
		suite.createTag(name, "genre")
	}
	for _, query := range []string{"D.C.", "L.A.", "U.K.", "trap", "t-rap"} {
		picker, _ := suite.tagSearchNames(query)
		suite.Assert().Empty(picker, query)
	}
	picker, _ := suite.tagSearchNames("DIY")
	suite.Assert().Equal([]string{"D.I.Y."}, picker)
}

// The alias credited in Go is one the SQL matched, whatever the characters, and
// an alias that is the query beats one that contains it.
func (suite *TagServiceIntegrationTestSuite) TestTagSearch_AliasCreditAgreesWithSQL() {
	tag := suite.createTag("zzz", "genre")
	for _, alias := range []string{"acid c++", "c++", "a drum & bass", "Drum & Bass", `odd [x]^y\z-w`, "caf\u00e9 noir"} {
		_, err := suite.tagService.CreateAlias(tag.ID, alias)
		suite.Require().NoError(err)
	}
	for query, want := range map[string]string{
		"c++":         "c++",
		"C++":         "c++",
		"drum bass":   "Drum & Bass",
		"m & b":       "a drum & bass",
		"xyzw":        `odd [x]^y\z-w`,
		`]^y\z`:       `odd [x]^y\z-w`,
		"caf\u00e9-n": "caf\u00e9 noir",
	} {
		results, err := suite.tagService.SearchTags(query, 10, "")
		suite.Require().NoError(err, query)
		suite.Require().Len(results, 1, query)
		suite.Assert().Equal(want, results[0].MatchedAlias, query)
	}

	every := "aZ" + tagTextIgnored + "\u00e9 9"
	var folded string
	suite.Require().NoError(suite.db.Raw("SELECT "+foldedTagTextSQL("v.text")+" FROM (VALUES (CAST(@text AS text))) AS v(text)",
		map[string]any{"text": every, "ignored": tagTextIgnored}).Scan(&folded).Error)
	suite.Assert().Equal(foldTagText(strings.ToLower(every)), folded)

	results, err := suite.tagService.SearchTags(strings.Repeat("long query ", 18), 10, "")
	suite.Require().NoError(err)
	suite.Assert().Empty(results)
}

// An alias that is the query is credited although the name contains the query,
// but not when the name is the query too, and a looser alias never is.
func (suite *TagServiceIntegrationTestSuite) TestTagSearch_ExactAliasCreditedBesideNameMatch() {
	for name, alias := range map[string]string{
		"electronic": "electro",
		"shoe-gaze":  "shoegaze",
		"noise rock": "noise rock music",
	} {
		_, err := suite.tagService.CreateAlias(suite.createTag(name, "genre").ID, alias)
		suite.Require().NoError(err)
	}
	for query, want := range map[string]string{
		"electro":  "electro",
		"electron": "",
		"shoegaze": "",
		"noise":    "",
	} {
		results, err := suite.tagService.SearchTags(query, 10, "")
		suite.Require().NoError(err, query)
		suite.Require().Len(results, 1, query)
		suite.Assert().Equal(want, results[0].MatchedAlias, query)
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
		// Letters that meet only across a space are not a match.
		"kr":    {"krautrock"},
		"krock": nil,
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
	tempe := suite.createTag("Tempe, AZ", "locale")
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

	// A request that names no category reaches every descriptive one.
	for typed, want := range map[string]uint{"hiphop": hipHop.ID, "tempe az": tempe.ID, "drum-bass": jungle.ID} {
		et, err := suite.tagService.AddTagToEntity(0, typed, "artist", suite.createNumberedArtist("Variant Band"), user.ID, "")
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
		var err error
		for _, category := range []string{catalogm.TagCategoryGenre, ""} {
			_, err = suite.tagService.AddTagToEntity(0, typed, "artist", suite.createNumberedArtist("Crew Variant"), newUser.ID, category)
			suite.requireTagErrorCode(err, apperrors.CodeTagCreationForbidden, typed)
		}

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

// The creator is saved whatever they tagged, and named only where that says
// nothing the reader could not already see.
func (suite *TagServiceIntegrationTestSuite) TestGetTagDetail_CreatorNamedOnlyWhenPublic() {
	creator := suite.createTestUserWithUsername("private-creator", "privatecreator")
	suite.Require().NoError(suite.db.Model(creator).Update("user_tier", "contributor").Error)
	et, err := suite.tagService.AddTagToEntity(0, "secret sound", "collection", suite.createPrivateCollection(creator.ID, 0), creator.ID, "genre")
	suite.Require().NoError(err)

	creditedID := func() *uint {
		resp, err := suite.tagService.GetTagDetail(et.TagID)
		suite.Require().NoError(err)
		if resp.CreatedByUserID == nil {
			suite.Assert().Nil(resp.CreatedBy)
			suite.Assert().Nil(resp.CreatedByUsername)
		} else {
			suite.Require().NotNil(resp.CreatedBy)
			suite.Assert().Equal("privatecreator", resp.CreatedBy.Username)
		}
		return resp.CreatedByUserID
	}
	suite.Assert().Nil(creditedID(), "only a private collection carries the tag")

	_, err = suite.tagService.AddTagToEntity(et.TagID, "", "artist", suite.createNumberedArtist("Public Band"), creator.ID, "")
	suite.Require().NoError(err)
	suite.Require().NotNil(creditedID())
	suite.Assert().Equal(creator.ID, *creditedID())

	suite.Require().NoError(suite.db.Model(creator).Update("privacy_settings", json.RawMessage(`{"contributions":"hidden"}`)).Error)
	suite.Assert().Nil(creditedID(), "the creator hides their contributions")
}

func (suite *TagServiceIntegrationTestSuite) TestListEntityTags_Order() {
	user := suite.createTestUser("order-tagger")
	voters := []uint{user.ID, suite.createTestUser("order-b").ID, suite.createTestUser("order-c").ID}
	artistID := suite.createNumberedArtist("Ordered Band")

	for _, fixture := range []struct {
		name      string
		otherUses int
		// On private collections, which must not lift the tag.
		privateUses int
		votes       []bool
	}{
		{name: "disputed popular", otherUses: 3, votes: []bool{true, false, false}},
		{name: "downvoted", otherUses: 2, votes: []bool{false}},
		{name: "zither"},
		{name: "Ambient"},
		{name: "used", otherUses: 1},
		{name: "upvoted", votes: []bool{true}},
		{name: "private use", privateUses: 4},
	} {
		tag := suite.createTag(fixture.name, "genre")
		_, err := suite.tagService.AddTagToEntity(tag.ID, "", "artist", artistID, user.ID, "")
		suite.Require().NoError(err)
		for range fixture.otherUses {
			_, err := suite.tagService.AddTagToEntity(tag.ID, "", "artist", suite.createNumberedArtist("Other Band"), user.ID, "")
			suite.Require().NoError(err)
		}
		for i := range fixture.privateUses {
			_, err := suite.tagService.AddTagToEntity(tag.ID, "", "collection", suite.createPrivateCollection(user.ID, i), user.ID, "")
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
	suite.Assert().Equal([]string{"upvoted", "used", "Ambient", "private use", "zither", "disputed popular", "downvoted"}, names)
}
