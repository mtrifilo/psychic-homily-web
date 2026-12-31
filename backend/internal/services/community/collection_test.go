package community

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/testutil"
)

// =============================================================================
// INTEGRATION TESTS (With Real Database)
// =============================================================================

type CollectionServiceIntegrationTestSuite struct {
	suite.Suite
	testDB            *testutil.TestDatabase
	db                *gorm.DB
	collectionService *CollectionService
	// tagService is wired into collectionService so the PSY-354 test paths
	// (tag rendering on detail/list, AddTagToCollection, RemoveTagFromCollection)
	// exercise the same code production uses.
	tagService *catalog.TagService
}

func (suite *CollectionServiceIntegrationTestSuite) SetupSuite() {
	suite.testDB = testutil.SetupTestPostgres(suite.T())
	suite.db = suite.testDB.DB

	suite.tagService = catalog.NewTagService(suite.testDB.DB)
	suite.collectionService = &CollectionService{db: suite.testDB.DB, tagService: suite.tagService}
}

func (suite *CollectionServiceIntegrationTestSuite) TearDownSuite() {
	suite.testDB.Cleanup()
}

func (suite *CollectionServiceIntegrationTestSuite) TearDownTest() {
	sqlDB, err := suite.db.DB()
	suite.Require().NoError(err)
	// Delete in FK-safe order
	// PSY-354: clear polymorphic tag links + votes before users (added_by FKs
	// are NOT ON DELETE CASCADE, so leaked rows would block user deletion).
	_, _ = sqlDB.Exec("DELETE FROM tag_votes")
	_, _ = sqlDB.Exec("DELETE FROM entity_tags")
	_, _ = sqlDB.Exec("DELETE FROM collection_likes")
	_, _ = sqlDB.Exec("DELETE FROM collection_subscribers")
	_, _ = sqlDB.Exec("DELETE FROM collection_items")
	// PSY-1500: feature runs FK-cascade off collections, but delete explicitly
	// so featured_by/unfeatured_by (ON DELETE SET NULL) never leave rows that
	// outlive the users deleted below.
	_, _ = sqlDB.Exec("DELETE FROM collection_feature_runs")
	_, _ = sqlDB.Exec("DELETE FROM collections")
	_, _ = sqlDB.Exec("DELETE FROM show_artists")
	_, _ = sqlDB.Exec("DELETE FROM show_venues")
	_, _ = sqlDB.Exec("DELETE FROM shows")
	// PSY-366: artist_relationships before artists — FK has no ON DELETE
	// CASCADE (migration 000052), so artists can't be deleted while
	// relationship rows reference them.
	_, _ = sqlDB.Exec("DELETE FROM artist_relationships")
	_, _ = sqlDB.Exec("DELETE FROM artists")
	_, _ = sqlDB.Exec("DELETE FROM venues")
	_, _ = sqlDB.Exec("DELETE FROM release_labels")
	_, _ = sqlDB.Exec("DELETE FROM artist_releases")
	_, _ = sqlDB.Exec("DELETE FROM releases")
	_, _ = sqlDB.Exec("DELETE FROM artist_labels")
	_, _ = sqlDB.Exec("DELETE FROM labels")
	_, _ = sqlDB.Exec("DELETE FROM festival_artists")
	_, _ = sqlDB.Exec("DELETE FROM festival_venues")
	_, _ = sqlDB.Exec("DELETE FROM festivals")
	// Tag corpus last — LOWER(name) unique would collide between tests.
	_, _ = sqlDB.Exec("DELETE FROM tag_aliases")
	_, _ = sqlDB.Exec("DELETE FROM tags")
	_, _ = sqlDB.Exec("DELETE FROM users")
}

func TestCollectionServiceIntegrationTestSuite(t *testing.T) {
	suite.Run(t, new(CollectionServiceIntegrationTestSuite))
}

// =============================================================================
// HELPERS
// =============================================================================

// createTestUser creates a user marked IsAdmin=true so the PSY-358
// rank-gated collection cap (default new_user → 2 collections) doesn't
// reject existing tests that legitimately create many collections per
// user (search/list/pagination/batch fixtures). The PSY-358 cap itself
// is covered by dedicated tests further down (search for
// "TestCreateCollection_TierLimit_*"). Tests that need a non-admin or
// tier-specific user should call createTierUser instead.
func (suite *CollectionServiceIntegrationTestSuite) createTestUser(name string) *authm.User {
	user := &authm.User{
		Email:         strPtrCollection(fmt.Sprintf("%s-%d@test.com", name, time.Now().UnixNano())),
		FirstName:     strPtrCollection(name),
		LastName:      strPtrCollection("User"),
		IsActive:      true,
		EmailVerified: true,
		IsAdmin:       true,
	}
	err := suite.db.Create(user).Error
	suite.Require().NoError(err)
	return user
}

// createTestUserWithUsername mirrors createTestUser; admin-by-default for
// the same reason — see createTestUser's comment.
func (suite *CollectionServiceIntegrationTestSuite) createTestUserWithUsername(name, username string) *authm.User {
	user := &authm.User{
		Email:         strPtrCollection(fmt.Sprintf("%s-%d@test.com", name, time.Now().UnixNano())),
		Username:      strPtrCollection(username),
		FirstName:     strPtrCollection(name),
		LastName:      strPtrCollection("User"),
		IsActive:      true,
		EmailVerified: true,
		IsAdmin:       true,
	}
	err := suite.db.Create(user).Error
	suite.Require().NoError(err)
	return user
}

// createTierUser creates a NON-admin user pinned to the given tier. Used
// by the PSY-358 rank-gated collection-limit tests where we need the
// cap to actually trigger. tier must be one of the
// services.collectionTierLimits keys ("new_user" / "contributor" /
// "trusted_contributor" / "local_ambassador").
func (suite *CollectionServiceIntegrationTestSuite) createTierUser(name, tier string) *authm.User {
	user := &authm.User{
		Email:         strPtrCollection(fmt.Sprintf("%s-%d@test.com", name, time.Now().UnixNano())),
		FirstName:     strPtrCollection(name),
		LastName:      strPtrCollection("User"),
		IsActive:      true,
		EmailVerified: true,
		IsAdmin:       false,
		UserTier:      tier,
	}
	err := suite.db.Create(user).Error
	suite.Require().NoError(err)
	return user
}

func (suite *CollectionServiceIntegrationTestSuite) createTestArtist(name string) *catalogm.Artist {
	artist := &catalogm.Artist{Name: name}
	err := suite.db.Create(artist).Error
	suite.Require().NoError(err)
	return artist
}

func (suite *CollectionServiceIntegrationTestSuite) createTestVenueForCollection(name string) *catalogm.Venue {
	venue := &catalogm.Venue{Name: name, City: "Phoenix", State: "AZ", Verified: true}
	err := suite.db.Create(venue).Error
	suite.Require().NoError(err)
	return venue
}

// createBasicCollection creates a private collection (no items, no
// description). Use createPublicCollection when the test needs the
// collection to be publicly visible.
func (suite *CollectionServiceIntegrationTestSuite) createBasicCollection(user *authm.User, title string) *contracts.CollectionDetailResponse {
	resp, err := suite.collectionService.CreateCollection(user.ID, &contracts.CreateCollectionRequest{
		Title:    title,
		IsPublic: false,
	})
	suite.Require().NoError(err)
	return resp
}

// createPublicCollection creates a public collection with the given title.
// Use this when a test depends on the collection being publicly visible
// (anonymous viewer access, browse listing, etc.).
func (suite *CollectionServiceIntegrationTestSuite) createPublicCollection(user *authm.User, title string) *contracts.CollectionDetailResponse {
	resp, err := suite.collectionService.CreateCollection(user.ID, &contracts.CreateCollectionRequest{
		Title:    title,
		IsPublic: true,
	})
	suite.Require().NoError(err)
	return resp
}

func strPtrCollection(s string) *string {
	return &s
}

// =============================================================================
// Group 1: CreateCollection
// =============================================================================

// TestCreateCollection_Success creates a private collection and verifies
// the usual fields are persisted. Public-creation success is covered by
// TestCreateCollection_PublicAtCreateSucceeds.
func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_Success() {
	user := suite.createTestUser("Creator")

	desc := "My favorite artists"
	req := &contracts.CreateCollectionRequest{
		Title:         "Best Artists",
		Description:   &desc,
		Collaborative: true,
		IsPublic:      false,
	}

	resp, err := suite.collectionService.CreateCollection(user.ID, req)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.NotZero(resp.ID)
	suite.Equal("Best Artists", resp.Title)
	suite.Equal("best-artists", resp.Slug)
	suite.Equal("My favorite artists", resp.Description)
	suite.Equal(user.ID, resp.CreatorID)
	suite.True(resp.Collaborative)
	suite.False(resp.IsPublic)
	suite.False(resp.IsFeatured)
	suite.Equal(0, resp.ItemCount)
	suite.Equal(1, resp.SubscriberCount) // Creator auto-subscribed
	suite.True(resp.IsSubscribed)        // Viewer is creator
}

func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_Private() {
	user := suite.createTestUser("PrivateCreator")

	req := &contracts.CreateCollectionRequest{
		Title:    "Private List",
		IsPublic: false,
	}

	resp, err := suite.collectionService.CreateCollection(user.ID, req)

	suite.Require().NoError(err)
	suite.False(resp.IsPublic)
}

func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_UniqueSlug() {
	user := suite.createTestUser("SlugCreator")

	resp1 := suite.createBasicCollection(user, "My Collection")
	resp2 := suite.createBasicCollection(user, "My Collection")

	suite.NotEqual(resp1.Slug, resp2.Slug)
	suite.Equal("my-collection", resp1.Slug)
	suite.Equal("my-collection-2", resp2.Slug)
}

func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_CreatorNameResolution() {
	user := suite.createTestUserWithUsername("Alex", "alexrocks")
	resp := suite.createBasicCollection(user, "Name Test")
	suite.Equal("alexrocks", resp.CreatorName)
}

// PSY-353: detail responses must surface creator_username so the frontend
// can link the attribution to /users/:username. When the creator has no
// username, the field is null (not the empty string) so the frontend can
// distinguish "linkable" from "render unlinked".
func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_CreatorUsername() {
	user := suite.createTestUserWithUsername("Bea", "beam")
	resp := suite.createBasicCollection(user, "Username Test")
	suite.Require().NotNil(resp.CreatorUsername)
	suite.Equal("beam", *resp.CreatorUsername)
}

func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_CreatorUsername_NilWhenAbsent() {
	user := suite.createTestUser("NoUsernameCreator")
	resp := suite.createBasicCollection(user, "No Username Test")
	suite.Nil(resp.CreatorUsername)
}

// PSY-353: list responses must surface creator_username for the same
// reason as detail responses — collection cards link the attribution.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_CreatorUsername() {
	withUsername := suite.createTestUserWithUsername("Cara", "carac")
	withoutUsername := suite.createTestUser("NoNameLister")

	suite.createBasicCollection(withUsername, "List Username With")
	suite.createBasicCollection(withoutUsername, "List Username Without")

	resps, _, err := suite.collectionService.ListCollections(contracts.CollectionFilters{}, 50, 0)
	suite.Require().NoError(err)

	byCreator := map[uint]*contracts.CollectionListResponse{}
	for _, r := range resps {
		byCreator[r.CreatorID] = r
	}

	withResp := byCreator[withUsername.ID]
	suite.Require().NotNil(withResp)
	suite.Require().NotNil(withResp.CreatorUsername)
	suite.Equal("carac", *withResp.CreatorUsername)

	withoutResp := byCreator[withoutUsername.ID]
	suite.Require().NotNil(withoutResp)
	suite.Nil(withoutResp.CreatorUsername)
}

func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_DefaultDisplayModeUnranked() {
	user := suite.createTestUser("DefaultModeCreator")
	resp := suite.createBasicCollection(user, "Default Mode")
	suite.Equal(communitym.CollectionDisplayModeUnranked, resp.DisplayMode)
}

func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_OptInRankedMode() {
	user := suite.createTestUser("RankedCreator")
	mode := communitym.CollectionDisplayModeRanked
	req := &contracts.CreateCollectionRequest{
		Title:       "Top Albums of 2026",
		IsPublic:    false,
		DisplayMode: &mode,
	}

	resp, err := suite.collectionService.CreateCollection(user.ID, req)

	suite.Require().NoError(err)
	suite.Equal(communitym.CollectionDisplayModeRanked, resp.DisplayMode)
}

func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_InvalidDisplayMode() {
	user := suite.createTestUser("InvalidModeCreator")
	bogus := "best-of"
	req := &contracts.CreateCollectionRequest{
		Title:       "Bogus Mode",
		IsPublic:    false,
		DisplayMode: &bogus,
	}

	resp, err := suite.collectionService.CreateCollection(user.ID, req)

	suite.Require().Error(err)
	suite.Nil(resp)
	var collErr *apperrors.CollectionError
	suite.ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionInvalidRequest, collErr.Code)
}

// =============================================================================
// Group 2: GetBySlug
// =============================================================================

func (suite *CollectionServiceIntegrationTestSuite) TestGetBySlug_Success() {
	user := suite.createTestUser("Getter")
	created := suite.createBasicCollection(user, "Get Test Collection")

	resp, err := suite.collectionService.GetBySlug(created.Slug, user.ID)

	suite.Require().NoError(err)
	suite.Equal(created.ID, resp.ID)
	suite.Equal("Get Test Collection", resp.Title)
	suite.True(resp.IsSubscribed) // Creator is subscribed
}

func (suite *CollectionServiceIntegrationTestSuite) TestGetBySlug_NotFound() {
	resp, err := suite.collectionService.GetBySlug("nonexistent-slug-xyz", 0)

	suite.Require().Error(err)
	suite.Nil(resp)
	var collErr *apperrors.CollectionError
	suite.ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionNotFound, collErr.Code)
}

func (suite *CollectionServiceIntegrationTestSuite) TestGetBySlug_PrivateCollectionByCreator() {
	user := suite.createTestUser("PrivateViewer")
	req := &contracts.CreateCollectionRequest{Title: "Private Collection", IsPublic: false}
	created, err := suite.collectionService.CreateCollection(user.ID, req)
	suite.Require().NoError(err)

	resp, err := suite.collectionService.GetBySlug(created.Slug, user.ID)
	suite.Require().NoError(err)
	suite.Equal(created.ID, resp.ID)
}

func (suite *CollectionServiceIntegrationTestSuite) TestGetBySlug_PrivateCollectionByOtherUser() {
	creator := suite.createTestUser("PrivateOwner")
	other := suite.createTestUser("OtherViewer")
	req := &contracts.CreateCollectionRequest{Title: "Secret Collection", IsPublic: false}
	created, err := suite.collectionService.CreateCollection(creator.ID, req)
	suite.Require().NoError(err)

	resp, err := suite.collectionService.GetBySlug(created.Slug, other.ID)
	suite.Require().Error(err)
	suite.Nil(resp)
	var collErr *apperrors.CollectionError
	suite.ErrorAs(err, &collErr)
	// NOT FOUND: a private collection and a slug nobody has used answer alike,
	// because the slug is derived from the title and the route is also reachable
	// by a dense integer id.
	suite.Equal(apperrors.CodeCollectionNotFound, collErr.Code)
}

func (suite *CollectionServiceIntegrationTestSuite) TestGetBySlug_PublicCollectionByAnonymous() {
	user := suite.createTestUser("PubCreator")
	created := suite.createPublicCollection(user, "Public Collection")

	resp, err := suite.collectionService.GetBySlug(created.Slug, 0) // viewerID=0 = anonymous
	suite.Require().NoError(err)
	suite.Equal(created.ID, resp.ID)
	suite.False(resp.IsSubscribed) // Anonymous can't be subscribed
}

// =============================================================================
// Group 3: ListCollections
// =============================================================================

func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_All() {
	user := suite.createTestUser("Lister")
	suite.createBasicCollection(user, "Collection A")
	suite.createBasicCollection(user, "Collection B")

	resp, total, err := suite.collectionService.ListCollections(contracts.CollectionFilters{}, 20, 0)

	suite.Require().NoError(err)
	suite.Equal(int64(2), total)
	suite.Len(resp, 2)
}

func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_PublicOnly() {
	user := suite.createTestUser("MixedLister")
	suite.createPublicCollection(user, "Public One")

	privateReq := &contracts.CreateCollectionRequest{Title: "Private One", IsPublic: false}
	_, err := suite.collectionService.CreateCollection(user.ID, privateReq)
	suite.Require().NoError(err)

	resp, total, err := suite.collectionService.ListCollections(contracts.CollectionFilters{PublicOnly: true}, 20, 0)

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Len(resp, 1)
	suite.Equal("Public One", resp[0].Title)
}

func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_FilterByCreator() {
	user1 := suite.createTestUser("Creator1")
	user2 := suite.createTestUser("Creator2")
	suite.createBasicCollection(user1, "User1 Collection")
	suite.createBasicCollection(user2, "User2 Collection")

	resp, total, err := suite.collectionService.ListCollections(contracts.CollectionFilters{CreatorID: user1.ID}, 20, 0)

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Len(resp, 1)
	suite.Equal("User1 Collection", resp[0].Title)
}

func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_FilterBySearch() {
	user := suite.createTestUser("Searcher")
	suite.createBasicCollection(user, "Phoenix Punk Bands")
	suite.createBasicCollection(user, "Chicago Jazz Venues")

	resp, total, err := suite.collectionService.ListCollections(contracts.CollectionFilters{Search: "punk"}, 20, 0)

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Len(resp, 1)
	suite.Equal("Phoenix Punk Bands", resp[0].Title)
}

// =============================================================================
// PSY-355: expanded search across description, item notes, and tag names
// =============================================================================

// updateCollectionDescription patches a collection's description without
// flipping visibility. Used by search tests that seed a description
// containing the search term.
func (suite *CollectionServiceIntegrationTestSuite) updateCollectionDescription(slug string, userID uint, description string) {
	desc := description
	_, _, err := suite.collectionService.UpdateCollection(slug, userID, false,
		&contracts.UpdateCollectionRequest{Description: &desc})
	suite.Require().NoError(err)
}

// addItemWithNotes seeds a collection_item with the given notes so search
// tests can exercise the notes-tier match. Uses a fresh artist per call so
// the duplicate-item guard in AddItem doesn't reject repeated calls.
func (suite *CollectionServiceIntegrationTestSuite) addItemWithNotes(slug string, userID uint, notes string) {
	artist := suite.createTestArtist(fmt.Sprintf("notes-seed-%d", time.Now().UnixNano()))
	notesPtr := notes
	_, _, err := suite.collectionService.AddItem(slug, userID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist,
		EntityID:   artist.ID,
		Notes:      &notesPtr,
	})
	suite.Require().NoError(err)
}

// TestListCollections_FilterBySearch_DescriptionMatch covers the
// description-tier branch of the OR-clause: a collection whose title doesn't
// match but whose description does should appear in the result set.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_FilterBySearch_DescriptionMatch() {
	user := suite.createTestUser("DescriptionSearcher")
	target := suite.createBasicCollection(user, "Generic Title One")
	suite.createBasicCollection(user, "Generic Title Two")

	suite.updateCollectionDescription(target.Slug, user.ID,
		"a curated dive into shoegaze classics from the 90s")

	resp, total, err := suite.collectionService.ListCollections(
		contracts.CollectionFilters{Search: "shoegaze"}, 20, 0,
	)

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(resp, 1)
	suite.Equal(target.ID, resp[0].ID)
}

// TestListCollections_FilterBySearch_NotesMatch covers the notes-tier branch:
// match when only an item's notes contain the term.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_FilterBySearch_NotesMatch() {
	user := suite.createTestUser("NotesSearcher")
	target := suite.createBasicCollection(user, "Boring Title")
	suite.createBasicCollection(user, "Other Boring Title")

	suite.addItemWithNotes(target.Slug, user.ID,
		"saw them open for slowdive at the warehouse — wall of sound")

	resp, total, err := suite.collectionService.ListCollections(
		contracts.CollectionFilters{Search: "slowdive"}, 20, 0,
	)

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(resp, 1)
	suite.Equal(target.ID, resp[0].ID)
}

// TestListCollections_FilterBySearch_TagNameMatch covers the tag-name branch
// of the OR-clause and confirms the polymorphic entity_tags subquery
// resolves correctly for entity_type='collection'.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_FilterBySearch_TagNameMatch() {
	user := suite.createTestUser("TagSearcher")
	suite.promoteContributor(user)

	target := suite.createBasicCollection(user, "Untitled Mix")
	suite.createBasicCollection(user, "Other Untitled")

	_, _, err := suite.collectionService.AddTagToCollection(target.Slug, user.ID,
		&contracts.AddCollectionTagRequest{TagName: "post-punk"})
	suite.Require().NoError(err)

	resp, total, err := suite.collectionService.ListCollections(
		contracts.CollectionFilters{Search: "post-punk"}, 20, 0,
	)

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(resp, 1)
	suite.Equal(target.ID, resp[0].ID)
}

// TestListCollections_FilterBySearch_TagAliasMatch verifies that the
// LEFT JOIN tag_aliases branch resolves alias matches. Seed a tag with an
// alias row, then query by the alias text — the collection tagged with the
// canonical name should surface.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_FilterBySearch_TagAliasMatch() {
	user := suite.createTestUser("AliasSearcher")
	suite.promoteContributor(user)

	target := suite.createBasicCollection(user, "Alias Target")
	suite.createBasicCollection(user, "Alias Distractor")

	tag, err := suite.tagService.CreateTag("psychedelic-rock", nil, nil, catalogm.TagCategoryGenre, false, &user.ID, catalogm.TagLinks{})
	suite.Require().NoError(err)

	// Seed an alias row directly — the tag service's public surface for
	// alias creation isn't exercised here; we just need the row.
	suite.Require().NoError(suite.db.Create(&catalogm.TagAlias{
		TagID: tag.ID,
		Alias: "psych-rock",
	}).Error)

	_, _, err = suite.collectionService.AddTagToCollection(target.Slug, user.ID,
		&contracts.AddCollectionTagRequest{TagID: tag.ID})
	suite.Require().NoError(err)

	resp, total, err := suite.collectionService.ListCollections(
		contracts.CollectionFilters{Search: "psych-rock"}, 20, 0,
	)

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(resp, 1)
	suite.Equal(target.ID, resp[0].ID)
}

// TestListCollections_FilterBySearch_DistinctMultiFieldMatch verifies that a
// collection matching the term in multiple fields (title + description, in
// this case) appears exactly once. The OR-clause on its own would not
// duplicate rows, but the tag/notes EXISTS subqueries can return multiple
// rows for collections with multiple items / tags — confirm we don't
// accidentally regress to a JOIN-style fan-out.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_FilterBySearch_DistinctMultiFieldMatch() {
	user := suite.createTestUser("DistinctSearcher")
	suite.promoteContributor(user)

	target := suite.createBasicCollection(user, "Krautrock Essentials")
	suite.updateCollectionDescription(target.Slug, user.ID,
		"a tour through krautrock for the curious listener")
	// Add a tag and a noted item that also reference the same term to make
	// sure the multi-tier match still de-duplicates to a single row.
	_, _, err := suite.collectionService.AddTagToCollection(target.Slug, user.ID,
		&contracts.AddCollectionTagRequest{TagName: "krautrock"})
	suite.Require().NoError(err)
	suite.addItemWithNotes(target.Slug, user.ID, "krautrock cornerstone")

	resp, total, err := suite.collectionService.ListCollections(
		contracts.CollectionFilters{Search: "krautrock"}, 20, 0,
	)

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(resp, 1)
	suite.Equal(target.ID, resp[0].ID)
}

// TestListCollections_FilterBySearch_RelevanceTierOrder seeds four
// collections each matched in a different tier (title / description / notes
// / tag) and verifies the result order: title > description > notes > tag.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_FilterBySearch_RelevanceTierOrder() {
	user := suite.createTestUser("RelevanceSearcher")
	suite.promoteContributor(user)

	// Tier 4 — only tag matches.
	tagOnly := suite.createBasicCollection(user, "Tag Only Collection")
	_, _, err := suite.collectionService.AddTagToCollection(tagOnly.Slug, user.ID,
		&contracts.AddCollectionTagRequest{TagName: "rocketship"})
	suite.Require().NoError(err)

	// Tier 3 — only item notes match.
	notesOnly := suite.createBasicCollection(user, "Notes Only Collection")
	suite.addItemWithNotes(notesOnly.Slug, user.ID, "rocketship-only-note-here")

	// Tier 2 — only description matches.
	descOnly := suite.createBasicCollection(user, "Description Only Collection")
	suite.updateCollectionDescription(descOnly.Slug, user.ID, "a deep dive into rocketship sounds")

	// Tier 1 — title matches.
	titleOnly := suite.createBasicCollection(user, "Rocketship Best Of")

	resp, total, err := suite.collectionService.ListCollections(
		contracts.CollectionFilters{Search: "rocketship"}, 20, 0,
	)

	suite.Require().NoError(err)
	suite.Equal(int64(4), total)
	suite.Require().Len(resp, 4)
	suite.Equal(titleOnly.ID, resp[0].ID, "tier 1: title match leads")
	suite.Equal(descOnly.ID, resp[1].ID, "tier 2: description match second")
	suite.Equal(notesOnly.ID, resp[2].ID, "tier 3: notes match third")
	suite.Equal(tagOnly.ID, resp[3].ID, "tier 4: tag match last")
}

// TestListCollections_FilterBySearch_EscapesLikeWildcards confirms that
// `%` in a user-supplied search term is matched as a literal character,
// not as the SQL ANY-substring wildcard. Without escaping, `foo%bar`
// would silently match `foothing-bar`; we want it to match only rows
// whose title (or description / notes / tag) actually contains the
// literal text `foo%bar`.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_FilterBySearch_EscapesLikeWildcards() {
	user := suite.createTestUser("WildcardSearcher")

	// Decoy: this title would match `foo%bar` if `%` were treated as the
	// wildcard. With escaping, it must NOT match.
	suite.createBasicCollection(user, "foothing-and-bar")
	// Target: a literal `%` in the title — the only correct match.
	target := suite.createBasicCollection(user, "Mix Tape: foo%bar Edition")

	resp, total, err := suite.collectionService.ListCollections(
		contracts.CollectionFilters{Search: "foo%bar"}, 20, 0,
	)

	suite.Require().NoError(err)
	suite.Equal(int64(1), total, "wildcard `%` in search term must be literal, not ANY-substring")
	suite.Require().Len(resp, 1)
	suite.Equal(target.ID, resp[0].ID)
}

// TestListCollections_FilterBySearch_EmptyShortCircuits confirms an empty
// string disables the search predicate. (The handler also short-circuits
// before reaching the service; this guards the service-direct path used by
// internal callers and tests.)
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_FilterBySearch_EmptyShortCircuits() {
	user := suite.createTestUser("EmptySearch")
	suite.createBasicCollection(user, "Alpha")
	suite.createBasicCollection(user, "Beta")

	resp, total, err := suite.collectionService.ListCollections(
		contracts.CollectionFilters{Search: ""}, 20, 0,
	)

	suite.Require().NoError(err)
	suite.Equal(int64(2), total)
	suite.Len(resp, 2)
}

// TestListCollections_FilterBySearch_WhitespaceShortCircuits is the same as
// the empty case but with a whitespace-only query — the service trims it
// and skips the predicate. Mirrors PSY-520's whitespace guard.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_FilterBySearch_WhitespaceShortCircuits() {
	user := suite.createTestUser("WhitespaceSearch")
	suite.createBasicCollection(user, "Alpha")
	suite.createBasicCollection(user, "Beta")

	resp, total, err := suite.collectionService.ListCollections(
		contracts.CollectionFilters{Search: "   \t  "}, 20, 0,
	)

	suite.Require().NoError(err)
	suite.Equal(int64(2), total)
	suite.Len(resp, 2)
}

// TestListCollections_FilterBySearch_PopularSortOverridesRelevance verifies
// that an explicit ?sort=popular wins over relevance ranking when both
// search and sort are set. Both collections match "indie" but in different
// tiers — titleMatch is tier 1, descMatch is tier 2 — so relevance would
// surface titleMatch first. We then like descMatch so HN gravity flips the
// order; if a regression silently routed through applySearchRelevanceOrder
// despite Sort=popular, the title-tier match would still win and the
// assertion would fail.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_FilterBySearch_PopularSortOverridesRelevance() {
	creator := suite.createTestUser("SortOverrideCreator")
	liker := suite.createTestUser("SortOverrideLiker")

	titleMatch := suite.createPublicCollection(creator, "Indie Anthems")
	descMatch := suite.createPublicCollection(creator, "Eclectic Mix")
	suite.updateCollectionDescription(descMatch.Slug, creator.ID, "indie playlist seed for the year")

	// Bias gravity toward descMatch so the popular ordering inverts the
	// relevance ordering. titleMatch keeps zero likes.
	_, err := suite.collectionService.Like(descMatch.Slug, liker.ID)
	suite.Require().NoError(err)

	resp, total, err := suite.collectionService.ListCollections(
		contracts.CollectionFilters{
			Search: "indie",
			Sort:   contracts.CollectionSortPopular,
		}, 20, 0,
	)

	suite.Require().NoError(err)
	suite.Equal(int64(2), total)
	suite.Require().Len(resp, 2)
	suite.Equal(descMatch.ID, resp[0].ID,
		"popular sort must win: descMatch has likes and should outrank the title-tier match")
	suite.Equal(titleMatch.ID, resp[1].ID)
}

// TestListCollections_RecentSort: newest created first, whatever was updated
// last or matches a search best, one collection per page row.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_RecentSort() {
	creator := suite.createTestUser("RecentSortCreator")
	older := suite.createPublicCollection(creator, "Indie Anthems")
	newer := suite.createPublicCollection(creator, "Eclectic Mix")
	suite.updateCollectionDescription(newer.Slug, creator.ID, "indie")
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	suite.Require().NoError(suite.db.Exec(
		"UPDATE collections SET created_at = ?, updated_at = ? WHERE id = ?", created, created.AddDate(0, 6, 0), older.ID).Error)
	suite.Require().NoError(suite.db.Exec(
		"UPDATE collections SET created_at = ?, updated_at = ? WHERE id = ?", created.AddDate(0, 1, 0), created.AddDate(0, 1, 0), newer.ID).Error)

	for _, search := range []string{"", "indie"} {
		var ids []uint
		for offset := range 2 {
			page, total, err := suite.collectionService.ListCollections(
				contracts.CollectionFilters{Sort: contracts.CollectionSortRecent, Search: search}, 1, offset)
			suite.Require().NoError(err)
			suite.Equal(int64(2), total)
			suite.Require().Len(page, 1)
			ids = append(ids, page[0].ID)
		}
		suite.Equal([]uint{newer.ID, older.ID}, ids, "search %q", search)
	}
}

// TestListCollections_FilterBySearch_CaseInsensitive confirms ILIKE behavior:
// searching for "PUNK" (uppercase) matches a collection titled "Phoenix punk
// bands" (lowercase). Existing case test for the title only; this widens the
// guarantee.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_FilterBySearch_CaseInsensitive() {
	user := suite.createTestUser("CaseSearcher")
	target := suite.createBasicCollection(user, "Generic Title")
	suite.updateCollectionDescription(target.Slug, user.ID,
		"a deep look at GLITCH electronics from Berlin")

	resp, total, err := suite.collectionService.ListCollections(
		contracts.CollectionFilters{Search: "glitch"}, 20, 0,
	)

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(resp, 1)
	suite.Equal(target.ID, resp[0].ID)
}

func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_FilterByFeatured() {
	user := suite.createTestUser("FeaturedLister")
	coll := suite.createBasicCollection(user, "Featured Collection")
	suite.createBasicCollection(user, "Normal Collection")

	_, writeErr := suite.collectionService.SetFeatured(coll.Slug, true, user.ID)
	suite.Require().NoError(writeErr)

	resp, total, err := suite.collectionService.ListCollections(contracts.CollectionFilters{Featured: true}, 20, 0)

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Len(resp, 1)
	suite.Equal("Featured Collection", resp[0].Title)
}

func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_Pagination() {
	user := suite.createTestUser("Paginator")
	for i := 0; i < 5; i++ {
		suite.createBasicCollection(user, fmt.Sprintf("Collection %d", i))
	}

	resp, total, err := suite.collectionService.ListCollections(contracts.CollectionFilters{}, 2, 0)

	suite.Require().NoError(err)
	suite.Equal(int64(5), total)
	suite.Len(resp, 2)
}

func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_DefaultLimit() {
	user := suite.createTestUser("DefaultLimit")
	suite.createBasicCollection(user, "Single")

	resp, _, err := suite.collectionService.ListCollections(contracts.CollectionFilters{}, 0, 0)

	suite.Require().NoError(err)
	suite.Len(resp, 1) // Default limit 20, but only 1 exists
}

// =============================================================================
// Group 4: UpdateCollection
// =============================================================================

func (suite *CollectionServiceIntegrationTestSuite) TestUpdateCollection_BasicFields() {
	user := suite.createTestUser("Updater")
	created := suite.createBasicCollection(user, "Original Title")

	newTitle := "Updated Title"
	newDesc := "Updated description"
	resp, _, err := suite.collectionService.UpdateCollection(created.Slug, user.ID, false, &contracts.UpdateCollectionRequest{
		Title:       &newTitle,
		Description: &newDesc,
	})

	suite.Require().NoError(err)
	suite.Equal("Updated Title", resp.Title)
	suite.Equal("Updated description", resp.Description)
}

func (suite *CollectionServiceIntegrationTestSuite) TestUpdateCollection_TitleChangesSlug() {
	user := suite.createTestUser("SlugUpdater")
	created := suite.createBasicCollection(user, "Old Title")
	oldSlug := created.Slug

	newTitle := "Brand New Title"
	resp, _, err := suite.collectionService.UpdateCollection(created.Slug, user.ID, false, &contracts.UpdateCollectionRequest{
		Title: &newTitle,
	})

	suite.Require().NoError(err)
	suite.Equal("Brand New Title", resp.Title)
	suite.NotEqual(oldSlug, resp.Slug)
	suite.Equal("brand-new-title", resp.Slug)
}

func (suite *CollectionServiceIntegrationTestSuite) TestUpdateCollection_BoolFields() {
	user := suite.createTestUser("BoolUpdater")
	created := suite.createBasicCollection(user, "Bool Test")

	collab := false
	pub := false
	resp, _, err := suite.collectionService.UpdateCollection(created.Slug, user.ID, false, &contracts.UpdateCollectionRequest{
		Collaborative: &collab,
		IsPublic:      &pub,
	})

	suite.Require().NoError(err)
	suite.False(resp.Collaborative)
	suite.False(resp.IsPublic)
}

func (suite *CollectionServiceIntegrationTestSuite) TestUpdateCollection_NotFound() {
	newTitle := "Anything"
	resp, _, err := suite.collectionService.UpdateCollection("nonexistent-slug", 1, false, &contracts.UpdateCollectionRequest{
		Title: &newTitle,
	})

	suite.Require().Error(err)
	suite.Nil(resp)
	var collErr *apperrors.CollectionError
	suite.ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionNotFound, collErr.Code)
}

func (suite *CollectionServiceIntegrationTestSuite) TestUpdateCollection_Forbidden() {
	creator := suite.createTestUser("RealOwner")
	other := suite.createTestUser("Intruder")
	// PUBLIC, because forbidden is the answer for a collection the caller CAN
	// see and may not edit. A private one answers not-found, which
	// collection_privacy_test.go asserts.
	created := suite.createPublicCollection(creator, "Protected Collection")

	newTitle := "Hacked!"
	resp, _, err := suite.collectionService.UpdateCollection(created.Slug, other.ID, false, &contracts.UpdateCollectionRequest{
		Title: &newTitle,
	})

	suite.Require().Error(err)
	suite.Nil(resp)
	var collErr *apperrors.CollectionError
	suite.ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionForbidden, collErr.Code)
}

func (suite *CollectionServiceIntegrationTestSuite) TestUpdateCollection_AdminCanUpdate() {
	creator := suite.createTestUser("AdminUpdateOwner")
	admin := suite.createTestUser("AdminUpdater")
	// Public so the trailing GetBySlug call (with admin's user ID) is allowed.
	created := suite.createPublicCollection(creator, "Admin Editable")

	newTitle := "Admin Updated"
	resp, _, err := suite.collectionService.UpdateCollection(created.Slug, admin.ID, true, &contracts.UpdateCollectionRequest{
		Title: &newTitle,
	})

	suite.Require().NoError(err)
	suite.Equal("Admin Updated", resp.Title)
}

// Hiding or publishing somebody else's collection counts as moderation, and so
// does hiding one that is already private. Other edits do not.
func (suite *CollectionServiceIntegrationTestSuite) TestUpdateCollection_ReportsModeratedVisibility() {
	creator := suite.createTestUser("VisibilityOwner")
	admin := suite.createTestUser("VisibilityAdmin")
	shown, hidden, title := true, false, "Renamed"
	public, private := suite.createPublicCollection, suite.createBasicCollection

	cases := []struct {
		name    string
		create  func(*authm.User, string) *contracts.CollectionDetailResponse
		userID  uint
		isAdmin bool
		req     contracts.UpdateCollectionRequest
		want    bool
	}{
		{"admin hides", public, admin.ID, true, contracts.UpdateCollectionRequest{IsPublic: &hidden}, true},
		{"admin hides and renames", public, admin.ID, true, contracts.UpdateCollectionRequest{IsPublic: &hidden, Title: &title}, true},
		{"admin renames, same visibility sent", public, admin.ID, true, contracts.UpdateCollectionRequest{IsPublic: &shown, Title: &title}, false},
		{"admin renames", public, admin.ID, true, contracts.UpdateCollectionRequest{Title: &title}, false},
		{"admin hides a private one", private, admin.ID, true, contracts.UpdateCollectionRequest{IsPublic: &hidden}, true},
		{"admin renames a private one", private, admin.ID, true, contracts.UpdateCollectionRequest{Title: &title}, false},
		{"admin publishes", private, admin.ID, true, contracts.UpdateCollectionRequest{IsPublic: &shown}, true},
		{"creator hides", public, creator.ID, false, contracts.UpdateCollectionRequest{IsPublic: &hidden}, false},
		{"creator who is an admin hides", public, creator.ID, true, contracts.UpdateCollectionRequest{IsPublic: &hidden}, false},
	}
	for _, tc := range cases {
		suite.Run(tc.name, func() {
			c := tc.create(creator, "Visibility "+tc.name)
			_, updated, err := suite.collectionService.UpdateCollection(c.Slug, tc.userID, tc.isAdmin, &tc.req)
			suite.Require().NoError(err)
			suite.Equal(contracts.UpdatedCollection{ID: c.ID, VisibilityModerated: tc.want}, updated)
		})
	}
}

func (suite *CollectionServiceIntegrationTestSuite) TestUpdateCollection_NoChanges() {
	user := suite.createTestUser("NoopUpdater")
	created := suite.createBasicCollection(user, "Stable Collection")

	resp, _, err := suite.collectionService.UpdateCollection(created.Slug, user.ID, false, &contracts.UpdateCollectionRequest{})

	suite.Require().NoError(err)
	suite.Equal("Stable Collection", resp.Title)
}

// PSY-349: description and per-item notes are stored as raw markdown but
// returned with rendered+sanitized HTML. The renderer reuses utils.MarkdownRenderer
// (goldmark + bluemonday) which is the same policy used by comments and field
// notes, so allowed tags and XSS safety match exactly.
func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_RendersDescriptionMarkdown() {
	user := suite.createTestUser("MarkdownAuthor")

	desc := "**bold** and *italic* and [link](https://example.com)"
	req := &contracts.CreateCollectionRequest{
		Title:       "Markdown Description",
		Description: &desc,
		IsPublic:    false,
	}

	resp, err := suite.collectionService.CreateCollection(user.ID, req)
	suite.Require().NoError(err)

	// Raw markdown is preserved on the response so the editor can re-populate it.
	suite.Equal(desc, resp.Description)
	// Rendered HTML is sanitized + populated.
	suite.Contains(resp.DescriptionHTML, "<strong>bold</strong>")
	suite.Contains(resp.DescriptionHTML, "<em>italic</em>")
	suite.Contains(resp.DescriptionHTML, `href="https://example.com"`)
}

func (suite *CollectionServiceIntegrationTestSuite) TestGetBySlug_RendersDescriptionMarkdownOnEachRead() {
	user := suite.createTestUser("MarkdownReader")
	desc := "> a quote\n\n- bullet one"
	created, err := suite.collectionService.CreateCollection(user.ID, &contracts.CreateCollectionRequest{
		Title:       "Quoted",
		Description: &desc,
		IsPublic:    false,
	})
	suite.Require().NoError(err)

	resp, err := suite.collectionService.GetBySlug(created.Slug, user.ID)
	suite.Require().NoError(err)
	suite.Contains(resp.DescriptionHTML, "<blockquote>")
	suite.Contains(resp.DescriptionHTML, "<ul>")
	suite.Contains(resp.DescriptionHTML, "<li>")
}

func (suite *CollectionServiceIntegrationTestSuite) TestGetBySlug_DescriptionXSSStripped() {
	user := suite.createTestUser("XSSAuthor")
	desc := "Trust me <script>alert('pwn')</script>"
	created, err := suite.collectionService.CreateCollection(user.ID, &contracts.CreateCollectionRequest{
		Title:       "XSS Attempt",
		Description: &desc,
		IsPublic:    false,
	})
	suite.Require().NoError(err)

	resp, err := suite.collectionService.GetBySlug(created.Slug, user.ID)
	suite.Require().NoError(err)
	// Raw markdown is preserved (the editor will show what was typed); the
	// rendered HTML must strip <script> per the bluemonday policy. Inner text
	// of stripped tags becomes plain visible text — harmless without the
	// surrounding executable tag — so we assert the tags themselves are gone,
	// not the inner text.
	suite.NotContains(resp.DescriptionHTML, "<script>")
	suite.NotContains(resp.DescriptionHTML, "</script>")
}

func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_DescriptionTooLong() {
	user := suite.createTestUser("TooLong")

	longDesc := strings.Repeat("a", contracts.MaxCollectionDescriptionLength+1)
	resp, err := suite.collectionService.CreateCollection(user.ID, &contracts.CreateCollectionRequest{
		Title:       "Too Long",
		Description: &longDesc,
		IsPublic:    true,
	})

	suite.Require().Error(err)
	suite.Nil(resp)
	suite.Contains(err.Error(), "exceeds maximum length")
}

func (suite *CollectionServiceIntegrationTestSuite) TestUpdateCollection_DescriptionTooLong() {
	user := suite.createTestUser("UpdaterTooLong")
	created := suite.createBasicCollection(user, "Will Reject Long Update")

	longDesc := strings.Repeat("b", contracts.MaxCollectionDescriptionLength+1)
	resp, _, err := suite.collectionService.UpdateCollection(created.Slug, user.ID, false, &contracts.UpdateCollectionRequest{
		Description: &longDesc,
	})

	suite.Require().Error(err)
	suite.Nil(resp)
	suite.Contains(err.Error(), "exceeds maximum length")
}

func (suite *CollectionServiceIntegrationTestSuite) TestUpdateCollection_DisplayModeToggle() {
	user := suite.createTestUser("ToggleUpdater")
	created := suite.createBasicCollection(user, "Toggle Mode")

	// Add an item so we can verify positions survive the mode flip.
	artist := suite.createTestArtist("Toggle Artist")
	_, _, err := suite.collectionService.AddItem(created.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: artist.ID,
	})
	suite.Require().NoError(err)

	// Default → ranked
	mode := communitym.CollectionDisplayModeRanked
	resp, _, err := suite.collectionService.UpdateCollection(created.Slug, user.ID, false, &contracts.UpdateCollectionRequest{
		DisplayMode: &mode,
	})
	suite.Require().NoError(err)
	suite.Equal(communitym.CollectionDisplayModeRanked, resp.DisplayMode)
	suite.Equal(1, resp.ItemCount, "items should survive mode toggle")

	// Ranked → unranked (data preserved)
	mode = communitym.CollectionDisplayModeUnranked
	resp, _, err = suite.collectionService.UpdateCollection(resp.Slug, user.ID, false, &contracts.UpdateCollectionRequest{
		DisplayMode: &mode,
	})
	suite.Require().NoError(err)
	suite.Equal(communitym.CollectionDisplayModeUnranked, resp.DisplayMode)
	suite.Equal(1, resp.ItemCount, "items should survive mode toggle")
}

func (suite *CollectionServiceIntegrationTestSuite) TestUpdateCollection_InvalidDisplayMode() {
	user := suite.createTestUser("BadModeUpdater")
	created := suite.createBasicCollection(user, "Bad Mode")

	bogus := "ranked-by-vibes"
	resp, _, err := suite.collectionService.UpdateCollection(created.Slug, user.ID, false, &contracts.UpdateCollectionRequest{
		DisplayMode: &bogus,
	})

	suite.Require().Error(err)
	suite.Nil(resp)
	var collErr *apperrors.CollectionError
	suite.ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionInvalidRequest, collErr.Code)
}

// =============================================================================
// Group 5: DeleteCollection
// =============================================================================

func (suite *CollectionServiceIntegrationTestSuite) TestDeleteCollection_Success() {
	user := suite.createTestUser("Deleter")
	created := suite.createBasicCollection(user, "Delete Me")

	_, err := suite.collectionService.DeleteCollection(created.Slug, user.ID, false)
	suite.Require().NoError(err)

	// Verify it's gone
	_, err = suite.collectionService.GetBySlug(created.Slug, user.ID)
	suite.Error(err)
}

func (suite *CollectionServiceIntegrationTestSuite) TestDeleteCollection_NotFound() {
	_, err := suite.collectionService.DeleteCollection("nonexistent-slug", 1, false)

	suite.Require().Error(err)
	var collErr *apperrors.CollectionError
	suite.ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionNotFound, collErr.Code)
}

func (suite *CollectionServiceIntegrationTestSuite) TestDeleteCollection_Forbidden() {
	creator := suite.createTestUser("DeleteOwner")
	other := suite.createTestUser("DeleteIntruder")
	// PUBLIC: forbidden is the answer for a collection the caller can see. The
	// private case is collection_privacy_test.go's.
	created := suite.createPublicCollection(creator, "Cannot Delete")

	_, err := suite.collectionService.DeleteCollection(created.Slug, other.ID, false)

	suite.Require().Error(err)
	var collErr *apperrors.CollectionError
	suite.ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionForbidden, collErr.Code)
}

func (suite *CollectionServiceIntegrationTestSuite) TestDeleteCollection_AdminCanDelete() {
	creator := suite.createTestUser("AdminDeleteOwner")
	admin := suite.createTestUser("AdminDeleter")
	created := suite.createBasicCollection(creator, "Admin Deletable")

	_, err := suite.collectionService.DeleteCollection(created.Slug, admin.ID, true)
	suite.Require().NoError(err)
}

func (suite *CollectionServiceIntegrationTestSuite) TestDeleteCollection_CascadesItemsAndSubscribers() {
	user := suite.createTestUser("CascadeDeleter")
	created := suite.createBasicCollection(user, "Cascade Delete")

	artist := suite.createTestArtist("Cascade Artist")
	_, _, err := suite.collectionService.AddItem(created.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist,
		EntityID:   artist.ID,
	})
	suite.Require().NoError(err)

	_, err = suite.collectionService.DeleteCollection(created.Slug, user.ID, false)
	suite.Require().NoError(err)

	// Verify items and subscribers are cleaned up
	var itemCount int64
	suite.db.Model(&communitym.CollectionItem{}).Where("collection_id = ?", created.ID).Count(&itemCount)
	suite.Equal(int64(0), itemCount)

	var subCount int64
	suite.db.Model(&communitym.CollectionSubscriber{}).Where("collection_id = ?", created.ID).Count(&subCount)
	suite.Equal(int64(0), subCount)
}

// =============================================================================
// Group 6: AddItem
// =============================================================================

func (suite *CollectionServiceIntegrationTestSuite) TestAddItem_Artist() {
	user := suite.createTestUser("ItemAdder")
	coll := suite.createBasicCollection(user, "Artist Collection")
	artist := suite.createTestArtist("Test Artist")

	resp, _, err := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist,
		EntityID:   artist.ID,
	})

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.NotZero(resp.ID)
	suite.Equal(communitym.CollectionEntityArtist, resp.EntityType)
	suite.Equal(artist.ID, resp.EntityID)
	suite.Equal("Test Artist", resp.EntityName)
	suite.Equal(0, resp.Position)
	suite.Equal(&user.ID, resp.AddedByUserID)
}

func (suite *CollectionServiceIntegrationTestSuite) TestAddItem_Venue() {
	user := suite.createTestUser("VenueAdder")
	coll := suite.createBasicCollection(user, "Venue Collection")
	venue := suite.createTestVenueForCollection("The Rebel Lounge")

	resp, _, err := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityVenue,
		EntityID:   venue.ID,
	})

	suite.Require().NoError(err)
	suite.Equal("The Rebel Lounge", resp.EntityName)
}

func (suite *CollectionServiceIntegrationTestSuite) TestAddItem_AutoIncrementPosition() {
	user := suite.createTestUser("PositionAdder")
	coll := suite.createBasicCollection(user, "Ordered Collection")

	a1 := suite.createTestArtist("First")
	a2 := suite.createTestArtist("Second")
	a3 := suite.createTestArtist("Third")

	resp1, _, _ := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: a1.ID,
	})
	resp2, _, _ := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: a2.ID,
	})
	resp3, _, _ := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: a3.ID,
	})

	suite.Equal(0, resp1.Position)
	suite.Equal(1, resp2.Position)
	suite.Equal(2, resp3.Position)
}

func (suite *CollectionServiceIntegrationTestSuite) TestAddItem_WithNotes() {
	user := suite.createTestUser("NoteAdder")
	coll := suite.createBasicCollection(user, "Notes Collection")
	artist := suite.createTestArtist("Noted Artist")

	notes := "Saw them live, amazing set"
	resp, _, err := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist,
		EntityID:   artist.ID,
		Notes:      &notes,
	})

	suite.Require().NoError(err)
	suite.Require().NotNil(resp.Notes)
	suite.Equal("Saw them live, amazing set", *resp.Notes)
	// Plain-text notes also pass through the renderer (plain text is valid markdown).
	suite.NotEmpty(resp.NotesHTML)
	suite.Contains(resp.NotesHTML, "Saw them live")
}

// PSY-349: per-item notes accept markdown and respond with sanitized HTML.
func (suite *CollectionServiceIntegrationTestSuite) TestAddItem_RendersMarkdownNotes() {
	user := suite.createTestUser("MdNoteAdder")
	coll := suite.createBasicCollection(user, "MD Notes")
	artist := suite.createTestArtist("MD Artist")

	notes := "**must-see** band — see [their site](https://example.com)"
	resp, _, err := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist,
		EntityID:   artist.ID,
		Notes:      &notes,
	})

	suite.Require().NoError(err)
	suite.Contains(resp.NotesHTML, "<strong>must-see</strong>")
	suite.Contains(resp.NotesHTML, `href="https://example.com"`)
}

func (suite *CollectionServiceIntegrationTestSuite) TestAddItem_NotesXSSStripped() {
	user := suite.createTestUser("XSSNoteAdder")
	coll := suite.createBasicCollection(user, "XSS Notes")
	artist := suite.createTestArtist("XSS Artist")

	notes := "<script>alert('hax')</script>nice band"
	resp, _, err := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist,
		EntityID:   artist.ID,
		Notes:      &notes,
	})

	suite.Require().NoError(err)
	suite.NotContains(resp.NotesHTML, "<script>")
	suite.NotContains(resp.NotesHTML, "</script>")
}

func (suite *CollectionServiceIntegrationTestSuite) TestAddItem_NotesTooLong() {
	user := suite.createTestUser("LongNoteAdder")
	coll := suite.createBasicCollection(user, "Too Long Notes")
	artist := suite.createTestArtist("Long Artist")

	long := strings.Repeat("a", contracts.MaxCollectionItemNotesLength+1)
	_, _, err := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist,
		EntityID:   artist.ID,
		Notes:      &long,
	})

	suite.Require().Error(err)
	suite.Contains(err.Error(), "exceed maximum length")
}

func (suite *CollectionServiceIntegrationTestSuite) TestUpdateItem_RendersMarkdownNotesAndEnforcesLimit() {
	user := suite.createTestUser("UpdateNoteAdder")
	coll := suite.createBasicCollection(user, "Update Notes")
	artist := suite.createTestArtist("Update Notes Artist")

	added, _, err := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist,
		EntityID:   artist.ID,
	})
	suite.Require().NoError(err)

	updatedNotes := "*italic update*"
	resp, _, err := suite.collectionService.UpdateItem(coll.Slug, added.ID, user.ID, false, &contracts.UpdateCollectionItemRequest{
		Notes: &updatedNotes,
	})
	suite.Require().NoError(err)
	suite.Contains(resp.NotesHTML, "<em>italic update</em>")

	// Length-limit enforcement on update.
	long := strings.Repeat("z", contracts.MaxCollectionItemNotesLength+1)
	_, _, err = suite.collectionService.UpdateItem(coll.Slug, added.ID, user.ID, false, &contracts.UpdateCollectionItemRequest{
		Notes: &long,
	})
	suite.Require().Error(err)
	suite.Contains(err.Error(), "exceed maximum length")
}

func (suite *CollectionServiceIntegrationTestSuite) TestAddItem_Duplicate() {
	user := suite.createTestUser("DupAdder")
	coll := suite.createBasicCollection(user, "Dup Collection")
	artist := suite.createTestArtist("Unique Artist")

	_, _, err := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: artist.ID,
	})
	suite.Require().NoError(err)

	_, _, err = suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: artist.ID,
	})
	suite.Require().Error(err)
	var collErr *apperrors.CollectionError
	suite.ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionItemExists, collErr.Code)
}

func (suite *CollectionServiceIntegrationTestSuite) TestAddItem_CollaborativeByOtherUser() {
	creator := suite.createTestUser("CollabOwner")
	collaborator := suite.createTestUser("Collaborator")

	req := &contracts.CreateCollectionRequest{Title: "Collab Collection", IsPublic: true, Collaborative: true}
	coll, err := suite.collectionService.CreateCollection(creator.ID, req)
	suite.Require().NoError(err)

	artist := suite.createTestArtist("Collab Artist")
	resp, _, err := suite.collectionService.AddItem(coll.Slug, collaborator.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: artist.ID,
	})

	suite.Require().NoError(err)
	suite.Equal(&collaborator.ID, resp.AddedByUserID)
}

func (suite *CollectionServiceIntegrationTestSuite) TestAddItem_NonCollaborativeForbidden() {
	creator := suite.createTestUser("SoloOwner")
	other := suite.createTestUser("Outsider")

	req := &contracts.CreateCollectionRequest{Title: "Solo Collection", IsPublic: true, Collaborative: false}
	coll, err := suite.collectionService.CreateCollection(creator.ID, req)
	suite.Require().NoError(err)

	artist := suite.createTestArtist("Blocked Artist")
	resp, _, err := suite.collectionService.AddItem(coll.Slug, other.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: artist.ID,
	})

	suite.Require().Error(err)
	suite.Nil(resp)
	var collErr *apperrors.CollectionError
	suite.ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionForbidden, collErr.Code)
}

func (suite *CollectionServiceIntegrationTestSuite) TestAddItem_CollectionNotFound() {
	resp, _, err := suite.collectionService.AddItem("nonexistent-slug", 1, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: 1,
	})

	suite.Require().Error(err)
	suite.Nil(resp)
}

// =============================================================================
// Group 7: RemoveItem
// =============================================================================

func (suite *CollectionServiceIntegrationTestSuite) TestRemoveItem_ByCreator() {
	user := suite.createTestUser("Remover")
	coll := suite.createBasicCollection(user, "Remove Collection")
	artist := suite.createTestArtist("Removable Artist")

	item, _, _ := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: artist.ID,
	})

	_, err := suite.collectionService.RemoveItem(coll.Slug, item.ID, user.ID, false)
	suite.Require().NoError(err)

	// Verify removal
	detail, err := suite.collectionService.GetBySlug(coll.Slug, user.ID)
	suite.Require().NoError(err)
	suite.Equal(0, detail.ItemCount)
}

func (suite *CollectionServiceIntegrationTestSuite) TestRemoveItem_ByItemAdder() {
	creator := suite.createTestUser("RemoveOwner")
	adder := suite.createTestUser("ItemAdderRemover")

	req := &contracts.CreateCollectionRequest{Title: "Collab Remove", IsPublic: true, Collaborative: true}
	coll, _ := suite.collectionService.CreateCollection(creator.ID, req)

	artist := suite.createTestArtist("Adder Artist")
	item, _, _ := suite.collectionService.AddItem(coll.Slug, adder.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: artist.ID,
	})

	// The adder should be able to remove their own item
	_, err := suite.collectionService.RemoveItem(coll.Slug, item.ID, adder.ID, false)
	suite.Require().NoError(err)
}

func (suite *CollectionServiceIntegrationTestSuite) TestRemoveItem_Forbidden() {
	creator := suite.createTestUser("RemoveCreator")
	adder := suite.createTestUser("RemoveAdder")
	other := suite.createTestUser("RemoveOther")

	req := &contracts.CreateCollectionRequest{Title: "Remove Forbidden", IsPublic: true, Collaborative: true}
	coll, _ := suite.collectionService.CreateCollection(creator.ID, req)

	artist := suite.createTestArtist("Forbidden Remove Artist")
	item, _, _ := suite.collectionService.AddItem(coll.Slug, adder.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: artist.ID,
	})

	// User who is neither creator nor adder should be forbidden
	_, err := suite.collectionService.RemoveItem(coll.Slug, item.ID, other.ID, false)
	suite.Require().Error(err)
	var collErr *apperrors.CollectionError
	suite.ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionForbidden, collErr.Code)
}

func (suite *CollectionServiceIntegrationTestSuite) TestRemoveItem_AdminCanRemove() {
	creator := suite.createTestUser("AdminRemoveCreator")
	admin := suite.createTestUser("AdminRemover")

	// PUBLIC. An admin holds the item writes on a collection they may see and
	// is refused them on a private one, which collection_privacy_test.go
	// asserts: no collection read grants an admin a private collection, and the
	// item response carries the entity's name and the adder's display name.
	coll := suite.createPublicCollection(creator, "Admin Remove")
	artist := suite.createTestArtist("Admin Removable")
	item, _, _ := suite.collectionService.AddItem(coll.Slug, creator.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: artist.ID,
	})

	_, err := suite.collectionService.RemoveItem(coll.Slug, item.ID, admin.ID, true)
	suite.Require().NoError(err)
}

func (suite *CollectionServiceIntegrationTestSuite) TestRemoveItem_ItemNotFound() {
	user := suite.createTestUser("ItemNotFoundRemover")
	coll := suite.createBasicCollection(user, "Empty Remove")

	_, err := suite.collectionService.RemoveItem(coll.Slug, 99999, user.ID, false)
	suite.Require().Error(err)
	var collErr *apperrors.CollectionError
	suite.ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionItemNotFound, collErr.Code)
}

// =============================================================================
// Group 8: ReorderItems
// =============================================================================

func (suite *CollectionServiceIntegrationTestSuite) TestReorderItems_Success() {
	user := suite.createTestUser("Reorderer")
	coll := suite.createBasicCollection(user, "Reorder Collection")

	a1 := suite.createTestArtist("Reorder First")
	a2 := suite.createTestArtist("Reorder Second")
	a3 := suite.createTestArtist("Reorder Third")

	item1, _, _ := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: a1.ID,
	})
	item2, _, _ := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: a2.ID,
	})
	item3, _, _ := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: a3.ID,
	})

	// Reverse the order
	err := suite.collectionService.ReorderItems(coll.Slug, user.ID, &contracts.ReorderCollectionItemsRequest{
		Items: []contracts.ReorderItem{
			{ItemID: item3.ID, Position: 0},
			{ItemID: item2.ID, Position: 1},
			{ItemID: item1.ID, Position: 2},
		},
	})

	suite.Require().NoError(err)

	// Verify new order
	detail, err := suite.collectionService.GetBySlug(coll.Slug, user.ID)
	suite.Require().NoError(err)
	suite.Require().Len(detail.Items, 3)
	suite.Equal("Reorder Third", detail.Items[0].EntityName)
	suite.Equal("Reorder Second", detail.Items[1].EntityName)
	suite.Equal("Reorder First", detail.Items[2].EntityName)
}

// Items are locked in ascending id whatever order the client lists them in, and
// an item listed twice takes its last position. While the lowest is held
// elsewhere the reorder waits for it without holding a higher one.
func (suite *CollectionServiceIntegrationTestSuite) TestReorderItems_LocksInAscendingID() {
	user := suite.createTestUser("LockOrder")
	coll := suite.createBasicCollection(user, "Lock Order")
	var ids []uint
	for _, name := range []string{"Lock A", "Lock B", "Lock C"} {
		item, _, err := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
			EntityType: communitym.CollectionEntityArtist, EntityID: suite.createTestArtist(name).ID,
		})
		suite.Require().NoError(err)
		ids = append(ids, item.ID)
	}

	testutil.RequireLocksAscending(suite.T(), suite.db, "collection_items", ids[0], ids[2], func() error {
		return suite.collectionService.ReorderItems(coll.Slug, user.ID, &contracts.ReorderCollectionItemsRequest{
			Items: []contracts.ReorderItem{
				{ItemID: ids[2], Position: 9}, {ItemID: ids[1], Position: 1},
				{ItemID: ids[0], Position: 2}, {ItemID: ids[2], Position: 0},
			},
		})
	})

	var positions []int
	suite.Require().NoError(suite.db.Model(&communitym.CollectionItem{}).
		Where("collection_id = ?", coll.ID).Order("id").Pluck("position", &positions).Error)
	suite.Equal([]int{2, 1, 0}, positions)
}

func (suite *CollectionServiceIntegrationTestSuite) TestReorderItems_Forbidden() {
	creator := suite.createTestUser("ReorderOwner")
	other := suite.createTestUser("ReorderOther")
	// PUBLIC: forbidden is the answer for a collection the caller can see.
	coll := suite.createPublicCollection(creator, "Reorder Forbidden")

	err := suite.collectionService.ReorderItems(coll.Slug, other.ID, &contracts.ReorderCollectionItemsRequest{
		Items: []contracts.ReorderItem{},
	})

	suite.Require().Error(err)
	var collErr *apperrors.CollectionError
	suite.ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionForbidden, collErr.Code)
}

func (suite *CollectionServiceIntegrationTestSuite) TestReorderItems_CollectionNotFound() {
	err := suite.collectionService.ReorderItems("nonexistent-slug", 1, &contracts.ReorderCollectionItemsRequest{})
	suite.Require().Error(err)
}

// =============================================================================
// Group 9: Subscribe / Unsubscribe
// =============================================================================

func (suite *CollectionServiceIntegrationTestSuite) TestSubscribe_Success() {
	creator := suite.createTestUser("SubCreator")
	subscriber := suite.createTestUser("Subscriber")
	// Public so a non-creator subscriber can read the result via GetBySlug.
	coll := suite.createPublicCollection(creator, "Sub Collection")

	err := suite.collectionService.Subscribe(coll.Slug, subscriber.ID)
	suite.Require().NoError(err)

	// Verify subscriber sees it
	detail, err := suite.collectionService.GetBySlug(coll.Slug, subscriber.ID)
	suite.Require().NoError(err)
	suite.True(detail.IsSubscribed)
	suite.Equal(2, detail.SubscriberCount) // Creator + subscriber
}

func (suite *CollectionServiceIntegrationTestSuite) TestSubscribe_Idempotent() {
	creator := suite.createTestUser("IdempCreator")
	subscriber := suite.createTestUser("IdempSubscriber")
	coll := suite.createPublicCollection(creator, "Idemp Collection")

	err := suite.collectionService.Subscribe(coll.Slug, subscriber.ID)
	suite.Require().NoError(err)

	// Subscribe again — should not error
	err = suite.collectionService.Subscribe(coll.Slug, subscriber.ID)
	suite.Require().NoError(err)

	// Still only 2 subscribers
	detail, err := suite.collectionService.GetBySlug(coll.Slug, subscriber.ID)
	suite.Require().NoError(err)
	suite.Equal(2, detail.SubscriberCount)
}

func (suite *CollectionServiceIntegrationTestSuite) TestSubscribe_PrivateCollectionForbidden() {
	creator := suite.createTestUser("PrivSubCreator")
	other := suite.createTestUser("PrivSubOther")

	req := &contracts.CreateCollectionRequest{Title: "Private Sub", IsPublic: false}
	coll, _ := suite.collectionService.CreateCollection(creator.ID, req)

	err := suite.collectionService.Subscribe(coll.Slug, other.ID)
	suite.Require().Error(err)
	var collErr *apperrors.CollectionError
	suite.ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionNotFound, collErr.Code)
}

func (suite *CollectionServiceIntegrationTestSuite) TestUnsubscribe_Success() {
	creator := suite.createTestUser("UnsubCreator")
	subscriber := suite.createTestUser("Unsubscriber")
	coll := suite.createPublicCollection(creator, "Unsub Collection")

	suite.Require().NoError(suite.collectionService.Subscribe(coll.Slug, subscriber.ID))

	err := suite.collectionService.Unsubscribe(coll.Slug, subscriber.ID)
	suite.Require().NoError(err)

	// Verify
	detail, err := suite.collectionService.GetBySlug(coll.Slug, subscriber.ID)
	suite.Require().NoError(err)
	suite.False(detail.IsSubscribed)
	suite.Equal(1, detail.SubscriberCount) // Only creator remains
}

func (suite *CollectionServiceIntegrationTestSuite) TestUnsubscribe_NotSubscribed() {
	creator := suite.createTestUser("NoSubCreator")
	other := suite.createTestUser("NeverSubbed")
	coll := suite.createBasicCollection(creator, "No Sub Collection")

	// Unsubscribe without being subscribed — should not error
	err := suite.collectionService.Unsubscribe(coll.Slug, other.ID)
	suite.Require().NoError(err)
}

// UNSUBSCRIBING NEVER REPORTS WHETHER THE SLUG EXISTS. It deletes by subquery
// and answers success whatever the slug names, so it cannot be used to sort real
// slugs from unused ones. collection_privacy_test.go asserts the pair directly.
func (suite *CollectionServiceIntegrationTestSuite) TestUnsubscribe_UnusedSlugAnswersSuccess() {
	suite.Require().NoError(suite.collectionService.Unsubscribe("nonexistent-slug", 1))
}

// =============================================================================
// Group 10: MarkVisited
// =============================================================================

func (suite *CollectionServiceIntegrationTestSuite) TestMarkVisited_Success() {
	user := suite.createTestUser("Visitor")
	coll := suite.createBasicCollection(user, "Visit Collection")

	// Creator is auto-subscribed, so marking visited should work
	err := suite.collectionService.MarkVisited(coll.Slug, user.ID)
	suite.Require().NoError(err)

	// Verify timestamp was updated
	var subscriber communitym.CollectionSubscriber
	err = suite.db.Where("collection_id = ? AND user_id = ?", coll.ID, user.ID).First(&subscriber).Error
	suite.Require().NoError(err)
	suite.Require().NotNil(subscriber.LastVisitedAt)
}

// MARKING A VISIT NEVER REPORTS WHETHER THE SLUG EXISTS. It writes only to the
// caller's own subscription row and deletes by subquery, so an unused slug and a
// private collection's guessable name answer alike.
func (suite *CollectionServiceIntegrationTestSuite) TestMarkVisited_UnusedSlugAnswersSuccess() {
	creator := suite.createTestUser("MarkVisitedOracleOwner")
	stranger := suite.createTestUser("MarkVisitedStranger")
	shut := suite.createBasicCollection(creator, "Mark Visited Shut")

	suite.Require().NoError(suite.collectionService.MarkVisited("nonexistent-slug", stranger.ID))
	suite.Require().NoError(suite.collectionService.MarkVisited(shut.Slug, stranger.ID))

	// And nothing was written for a caller with no subscription row, which is
	// what makes the successes above about the answer rather than about a write.
	var touched int64
	suite.Require().NoError(suite.db.Table("collection_subscribers").
		Where("user_id = ?", stranger.ID).Count(&touched).Error)
	suite.Zero(touched)
}

// =============================================================================
// Group 11: GetStats
// =============================================================================

func (suite *CollectionServiceIntegrationTestSuite) TestGetStats_Success() {
	user := suite.createTestUser("StatsUser")
	coll := suite.createBasicCollection(user, "Stats Collection")

	a1 := suite.createTestArtist("Stats Artist 1")
	a2 := suite.createTestArtist("Stats Artist 2")
	v1 := suite.createTestVenueForCollection("Stats Venue")

	_, _, err := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: a1.ID,
	})
	suite.Require().NoError(err)
	_, _, err = suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: a2.ID,
	})
	suite.Require().NoError(err)
	_, _, err = suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityVenue, EntityID: v1.ID,
	})
	suite.Require().NoError(err)

	stats, err := suite.collectionService.GetStats(coll.Slug, coll.CreatorID)

	suite.Require().NoError(err)
	suite.Equal(3, stats.ItemCount)
	suite.Equal(1, stats.SubscriberCount) // Creator
	suite.Equal(1, stats.ContributorCount)
	suite.Equal(2, stats.EntityTypeCounts[communitym.CollectionEntityArtist])
	suite.Equal(1, stats.EntityTypeCounts[communitym.CollectionEntityVenue])
}

func (suite *CollectionServiceIntegrationTestSuite) TestGetStats_EmptyCollection() {
	user := suite.createTestUser("EmptyStatsUser")
	coll := suite.createBasicCollection(user, "Empty Stats")

	stats, err := suite.collectionService.GetStats(coll.Slug, coll.CreatorID)

	suite.Require().NoError(err)
	suite.Equal(0, stats.ItemCount)
	suite.Equal(1, stats.SubscriberCount) // Creator
	suite.Equal(0, stats.ContributorCount)
	suite.Empty(stats.EntityTypeCounts)
}

func (suite *CollectionServiceIntegrationTestSuite) TestGetStats_NotFound() {
	resp, err := suite.collectionService.GetStats("nonexistent-slug", 0)
	suite.Require().Error(err)
	suite.Nil(resp)
}

// =============================================================================
// Group 12: GetUserCollections
// =============================================================================

func (suite *CollectionServiceIntegrationTestSuite) TestGetUserCollections_Created() {
	user := suite.createTestUser("UserCollCreator")
	suite.createBasicCollection(user, "My Collection 1")
	suite.createBasicCollection(user, "My Collection 2")

	resp, total, err := suite.collectionService.GetUserCollections(user.ID, "", 20, 0)

	suite.Require().NoError(err)
	suite.Equal(int64(2), total)
	suite.Len(resp, 2)
}

func (suite *CollectionServiceIntegrationTestSuite) TestGetUserCollections_IncludesSubscribed() {
	creator := suite.createTestUser("SubCollCreator")
	subscriber := suite.createTestUser("SubCollSubscriber")

	// Public so the non-creator subscriber can subscribe.
	coll := suite.createPublicCollection(creator, "Subscribed Collection")
	suite.Require().NoError(suite.collectionService.Subscribe(coll.Slug, subscriber.ID))

	// Subscriber's own collection
	suite.createBasicCollection(subscriber, "Own Collection")

	resp, total, err := suite.collectionService.GetUserCollections(subscriber.ID, "", 20, 0)

	suite.Require().NoError(err)
	suite.Equal(int64(2), total) // 1 created + 1 subscribed
	suite.Len(resp, 2)
}

func (suite *CollectionServiceIntegrationTestSuite) TestGetUserCollections_Empty() {
	user := suite.createTestUser("EmptyUserColl")

	resp, total, err := suite.collectionService.GetUserCollections(user.ID, "", 20, 0)

	suite.Require().NoError(err)
	suite.Equal(int64(0), total)
	suite.Empty(resp)
}

// =============================================================================
// PSY-580: Yours-tab search applies the same field-expansion as the public
// browse listing (PSY-355). Mirrors the public-browse search test cases so
// the two paths stay in sync via the shared applyCollectionSearchWhere +
// applySearchRelevanceOrder helpers.
// =============================================================================

// TestGetUserCollections_Search_TitleMatch confirms a title-only match wins
// when the search box is non-empty on the Yours tab — the bug repro from the
// ticket (typing nonsense yields all of the user's collections) is gone.
func (suite *CollectionServiceIntegrationTestSuite) TestGetUserCollections_Search_TitleMatch() {
	user := suite.createTestUser("YoursTitleSearcher")
	suite.createBasicCollection(user, "Phoenix Punk Bands")
	suite.createBasicCollection(user, "Chicago Jazz Venues")

	resp, total, err := suite.collectionService.GetUserCollections(user.ID, "punk", 20, 0)

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(resp, 1)
	suite.Equal("Phoenix Punk Bands", resp[0].Title)
}

// TestGetUserCollections_Search_NotesMatch covers the per-item notes branch
// (PSY-355 tier 3) — the second high-impact match type the ticket called out.
func (suite *CollectionServiceIntegrationTestSuite) TestGetUserCollections_Search_NotesMatch() {
	user := suite.createTestUser("YoursNotesSearcher")
	target := suite.createBasicCollection(user, "Generic Title")
	suite.createBasicCollection(user, "Other Generic Title")

	suite.addItemWithNotes(target.Slug, user.ID,
		"saw them open for slowdive at the warehouse — wall of sound")

	resp, total, err := suite.collectionService.GetUserCollections(
		user.ID, "slowdive", 20, 0,
	)

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(resp, 1)
	suite.Equal(target.ID, resp[0].ID)
}

// TestGetUserCollections_Search_TagAliasMatch verifies tag-name and
// tag-alias resolution works on the Yours-tab path. The test seeds an alias
// row and queries by the alias text — the polymorphic entity_tags subquery
// must surface the collection tagged with the canonical name.
func (suite *CollectionServiceIntegrationTestSuite) TestGetUserCollections_Search_TagAliasMatch() {
	user := suite.createTestUser("YoursAliasSearcher")
	suite.promoteContributor(user)

	target := suite.createBasicCollection(user, "Untitled Yours Mix")
	suite.createBasicCollection(user, "Other Untitled")

	tag, err := suite.tagService.CreateTag("psychedelic-rock", nil, nil, catalogm.TagCategoryGenre, false, &user.ID, catalogm.TagLinks{})
	suite.Require().NoError(err)
	suite.Require().NoError(suite.db.Create(&catalogm.TagAlias{
		TagID: tag.ID,
		Alias: "psych-rock",
	}).Error)

	_, _, err = suite.collectionService.AddTagToCollection(target.Slug, user.ID,
		&contracts.AddCollectionTagRequest{TagID: tag.ID})
	suite.Require().NoError(err)

	resp, total, err := suite.collectionService.GetUserCollections(
		user.ID, "psych-rock", 20, 0,
	)

	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(resp, 1)
	suite.Equal(target.ID, resp[0].ID)
}

// TestGetUserCollections_Search_NoMatch covers the original ticket repro:
// typing nonsense returns an empty list (not the full library).
func (suite *CollectionServiceIntegrationTestSuite) TestGetUserCollections_Search_NoMatch() {
	user := suite.createTestUser("YoursNoMatchSearcher")
	suite.createBasicCollection(user, "Alpha")
	suite.createBasicCollection(user, "Beta")
	suite.createBasicCollection(user, "Gamma")

	resp, total, err := suite.collectionService.GetUserCollections(
		user.ID, "qzxqzxqzxnonsense", 20, 0,
	)

	suite.Require().NoError(err)
	suite.Equal(int64(0), total, "nonsense search must return zero matches")
	suite.Empty(resp, "rendered list must be empty for a no-match search")
}

// TestGetUserCollections_Search_Empty_ShortCircuits confirms that clearing
// the search box re-shows all of the user's collections — the ticket's
// "Clearing the search re-shows all of the user's collections" AC.
func (suite *CollectionServiceIntegrationTestSuite) TestGetUserCollections_Search_Empty_ShortCircuits() {
	user := suite.createTestUser("YoursEmptySearch")
	suite.createBasicCollection(user, "Alpha")
	suite.createBasicCollection(user, "Beta")
	suite.createBasicCollection(user, "Gamma")

	resp, total, err := suite.collectionService.GetUserCollections(user.ID, "", 20, 0)

	suite.Require().NoError(err)
	suite.Equal(int64(3), total)
	suite.Len(resp, 3)
}

// TestGetUserCollections_Search_Whitespace_ShortCircuits guards the
// service-direct path (the handler trims at the boundary too) — a
// whitespace-only query must not fragment the SQL OR clause.
func (suite *CollectionServiceIntegrationTestSuite) TestGetUserCollections_Search_Whitespace_ShortCircuits() {
	user := suite.createTestUser("YoursWhitespace")
	suite.createBasicCollection(user, "Alpha")
	suite.createBasicCollection(user, "Beta")

	resp, total, err := suite.collectionService.GetUserCollections(user.ID, "   \t  ", 20, 0)

	suite.Require().NoError(err)
	suite.Equal(int64(2), total)
	suite.Len(resp, 2)
}

// TestGetUserCollections_Search_OwnPrivateNotLeaked guards the privacy
// invariant: search must only widen the match within the user's own +
// subscribed-to set, never leak some other user's private collections.
func (suite *CollectionServiceIntegrationTestSuite) TestGetUserCollections_Search_OwnPrivateNotLeaked() {
	owner := suite.createTestUser("YoursPrivacyOwner")
	stranger := suite.createTestUser("YoursPrivacyStranger")

	// Owner's own private collection — should appear when owner searches.
	ownTarget := suite.createBasicCollection(owner, "Owner Private Punk")

	// Stranger's private collection with a matching title — must NOT appear
	// in the owner's Yours list, even though the search would otherwise hit
	// it. is_public=false on creation; no subscription link.
	suite.createBasicCollection(stranger, "Stranger Private Punk")

	resp, total, err := suite.collectionService.GetUserCollections(
		owner.ID, "punk", 20, 0,
	)

	suite.Require().NoError(err)
	suite.Equal(int64(1), total, "owner's search must not surface stranger's private collection")
	suite.Require().Len(resp, 1)
	suite.Equal(ownTarget.ID, resp[0].ID)
}

// TestGetUserCollections_Search_RelevanceTierOrder mirrors the public-browse
// tier-rank test on the Yours-tab path. Confirms the shared
// applySearchRelevanceOrder helper kicks in on the user-library query too,
// so a title hit beats a description hit beats a notes hit beats a tag hit.
func (suite *CollectionServiceIntegrationTestSuite) TestGetUserCollections_Search_RelevanceTierOrder() {
	user := suite.createTestUser("YoursRelevance")
	suite.promoteContributor(user)

	tagOnly := suite.createBasicCollection(user, "Tag Only Yours")
	_, _, err := suite.collectionService.AddTagToCollection(tagOnly.Slug, user.ID,
		&contracts.AddCollectionTagRequest{TagName: "rocketship"})
	suite.Require().NoError(err)

	notesOnly := suite.createBasicCollection(user, "Notes Only Yours")
	suite.addItemWithNotes(notesOnly.Slug, user.ID, "rocketship-only-yours")

	descOnly := suite.createBasicCollection(user, "Description Only Yours")
	suite.updateCollectionDescription(descOnly.Slug, user.ID, "a deep dive into rocketship sounds")

	titleOnly := suite.createBasicCollection(user, "Rocketship Yours Best Of")

	resp, total, err := suite.collectionService.GetUserCollections(
		user.ID, "rocketship", 20, 0,
	)

	suite.Require().NoError(err)
	suite.Equal(int64(4), total)
	suite.Require().Len(resp, 4)
	suite.Equal(titleOnly.ID, resp[0].ID, "tier 1: title match leads")
	suite.Equal(descOnly.ID, resp[1].ID, "tier 2: description match second")
	suite.Equal(notesOnly.ID, resp[2].ID, "tier 3: notes match third")
	suite.Equal(tagOnly.ID, resp[3].ID, "tier 4: tag match last")
}

// =============================================================================
// Group 13: SetFeatured
// =============================================================================

func (suite *CollectionServiceIntegrationTestSuite) TestSetFeatured_Success() {
	user := suite.createTestUser("FeaturedCreator")
	coll := suite.createBasicCollection(user, "Feature Me")

	_, err := suite.collectionService.SetFeatured(coll.Slug, true, user.ID)
	suite.Require().NoError(err)

	detail, err := suite.collectionService.GetBySlug(coll.Slug, user.ID)
	suite.Require().NoError(err)
	suite.True(detail.IsFeatured)
}

func (suite *CollectionServiceIntegrationTestSuite) TestSetFeatured_Unfeature() {
	user := suite.createTestUser("UnfeatureCreator")
	coll := suite.createBasicCollection(user, "Unfeature Me")

	_, writeErr := suite.collectionService.SetFeatured(coll.Slug, true, user.ID)
	suite.Require().NoError(writeErr)

	_, err := suite.collectionService.SetFeatured(coll.Slug, false, user.ID)
	suite.Require().NoError(err)

	detail, err := suite.collectionService.GetBySlug(coll.Slug, user.ID)
	suite.Require().NoError(err)
	suite.False(detail.IsFeatured)
}

func (suite *CollectionServiceIntegrationTestSuite) TestSetFeatured_NotFound() {
	_, err := suite.collectionService.SetFeatured("nonexistent-slug", true, 0)
	suite.Require().Error(err)
	var collErr *apperrors.CollectionError
	suite.ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionNotFound, collErr.Code)
}

// =============================================================================
// Group 14: Entity name resolution
// =============================================================================

func (suite *CollectionServiceIntegrationTestSuite) TestGetBySlug_ItemEntityNamesResolved() {
	user := suite.createTestUser("NameResolver")
	coll := suite.createBasicCollection(user, "Name Resolution")

	artist := suite.createTestArtist("Resolved Artist")
	venue := suite.createTestVenueForCollection("Resolved Venue")

	_, _, err := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: artist.ID,
	})
	suite.Require().NoError(err)
	_, _, err = suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityVenue, EntityID: venue.ID,
	})
	suite.Require().NoError(err)

	detail, err := suite.collectionService.GetBySlug(coll.Slug, user.ID)
	suite.Require().NoError(err)
	suite.Require().Len(detail.Items, 2)

	// Items are ordered by position
	suite.Equal("Resolved Artist", detail.Items[0].EntityName)
	suite.Equal("Resolved Venue", detail.Items[1].EntityName)
}

func (suite *CollectionServiceIntegrationTestSuite) TestGetBySlug_ContributorCount() {
	creator := suite.createTestUser("ContribOwner")
	collab1 := suite.createTestUser("Contrib1")
	collab2 := suite.createTestUser("Contrib2")

	req := &contracts.CreateCollectionRequest{Title: "Contrib Count", IsPublic: true, Collaborative: true}
	coll, _ := suite.collectionService.CreateCollection(creator.ID, req)

	a1 := suite.createTestArtist("Contrib Artist 1")
	a2 := suite.createTestArtist("Contrib Artist 2")
	a3 := suite.createTestArtist("Contrib Artist 3")

	_, _, err := suite.collectionService.AddItem(coll.Slug, creator.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: a1.ID,
	})
	suite.Require().NoError(err)
	_, _, err = suite.collectionService.AddItem(coll.Slug, collab1.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: a2.ID,
	})
	suite.Require().NoError(err)
	_, _, err = suite.collectionService.AddItem(coll.Slug, collab2.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: a3.ID,
	})
	suite.Require().NoError(err)

	detail, err := suite.collectionService.GetBySlug(coll.Slug, creator.ID)
	suite.Require().NoError(err)
	suite.Equal(3, detail.ContributorCount)
}

// =============================================================================
// Group 13 (PSY-350): GetBySlug bumps last_visited_at for authed subscribers
// =============================================================================

// TestGetBySlug_AuthenticatedSubscriber_BumpsLastVisitedAt verifies the
// fire-and-forget MarkVisited side-effect lands. Done via polling because
// the bump runs in a goroutine.
func (suite *CollectionServiceIntegrationTestSuite) TestGetBySlug_AuthenticatedSubscriber_BumpsLastVisitedAt() {
	creator := suite.createTestUser("Visitor")
	coll := suite.createBasicCollection(creator, "Visit Test")

	// Reset last_visited_at to a known stale value.
	stale := time.Now().Add(-24 * time.Hour)
	suite.Require().NoError(
		suite.db.Model(&communitym.CollectionSubscriber{}).
			Where("collection_id = ? AND user_id = ?", coll.ID, creator.ID).
			Update("last_visited_at", stale).Error,
	)

	_, err := suite.collectionService.GetBySlug(coll.Slug, creator.ID)
	suite.Require().NoError(err)

	// Poll for up to ~250ms — the goroutine should have run by then.
	var subscriber communitym.CollectionSubscriber
	deadline := time.Now().Add(250 * time.Millisecond)
	for time.Now().Before(deadline) {
		err = suite.db.Where("collection_id = ? AND user_id = ?", coll.ID, creator.ID).First(&subscriber).Error
		suite.Require().NoError(err)
		if subscriber.LastVisitedAt != nil && subscriber.LastVisitedAt.After(stale) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	suite.Require().NotNil(subscriber.LastVisitedAt)
	suite.True(subscriber.LastVisitedAt.After(stale),
		"expected LastVisitedAt to advance past the stale value")
}

// TestGetBySlug_NonSubscriber_NoSideEffect — viewing a public collection
// without being subscribed must NOT create a subscription row.
func (suite *CollectionServiceIntegrationTestSuite) TestGetBySlug_NonSubscriber_NoSideEffect() {
	creator := suite.createTestUser("Creator")
	viewer := suite.createTestUser("Viewer")
	coll := suite.createPublicCollection(creator, "Public Collection")

	_, err := suite.collectionService.GetBySlug(coll.Slug, viewer.ID)
	suite.Require().NoError(err)

	var count int64
	suite.db.Model(&communitym.CollectionSubscriber{}).
		Where("collection_id = ? AND user_id = ?", coll.ID, viewer.ID).
		Count(&count)
	suite.Equal(int64(0), count, "viewing without subscribing must not create a subscription row")
}

// =============================================================================
// Group 14 (PSY-350): GetUserCollections.NewSinceLastVisit
// =============================================================================

// TestGetUserCollections_NewSinceLastVisit_CountsItemsAfterLastVisit verifies
// the library tab "N new since last visit" badge math. PSY-350.
func (suite *CollectionServiceIntegrationTestSuite) TestGetUserCollections_NewSinceLastVisit_CountsItemsAfterLastVisit() {
	creator := suite.createTestUser("Creator")
	subscriber := suite.createTestUser("Subscriber")
	// Use a PUBLIC collaborative collection: the subscriber has to be able to
	// add items AND to see the collection in their library, and the library
	// listing applies the detail route's visibility rule to the subscribed
	// branch.
	collResp, err := suite.collectionService.CreateCollection(creator.ID, &contracts.CreateCollectionRequest{
		Title:         "Tracked Collection",
		IsPublic:      true,
		Collaborative: true,
	})
	suite.Require().NoError(err)
	coll := collResp

	// Subscribe the second user with a fixed last_visited_at.
	visitedAt := time.Now().Add(-1 * time.Hour)
	sub := &communitym.CollectionSubscriber{
		CollectionID:  coll.ID,
		UserID:        subscriber.ID,
		LastVisitedAt: &visitedAt,
	}
	suite.Require().NoError(suite.db.Create(sub).Error)

	a1 := suite.createTestArtist("A1")
	a2 := suite.createTestArtist("A2")
	a3 := suite.createTestArtist("A3")

	// Item 1 added BEFORE visit — should not count.
	item1, _, err := suite.collectionService.AddItem(coll.Slug, creator.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: a1.ID,
	})
	suite.Require().NoError(err)
	suite.Require().NoError(suite.db.Model(&communitym.CollectionItem{}).
		Where("id = ?", item1.ID).
		Update("created_at", visitedAt.Add(-30*time.Minute)).Error)

	// Item 2 added AFTER visit by creator — should count.
	item2, _, err := suite.collectionService.AddItem(coll.Slug, creator.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: a2.ID,
	})
	suite.Require().NoError(err)
	suite.Require().NoError(suite.db.Model(&communitym.CollectionItem{}).
		Where("id = ?", item2.ID).
		Update("created_at", visitedAt.Add(15*time.Minute)).Error)

	// Item 3 added AFTER visit by subscriber themselves — should NOT count
	// (we exclude the viewer's own additions to keep the badge meaningful).
	item3, _, err := suite.collectionService.AddItem(coll.Slug, subscriber.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: a3.ID,
	})
	suite.Require().NoError(err)
	suite.Require().NoError(suite.db.Model(&communitym.CollectionItem{}).
		Where("id = ?", item3.ID).
		Update("created_at", visitedAt.Add(45*time.Minute)).Error)

	// Item 4 added AFTER visit by somebody whose account is deleted since:
	// it has no adder, and should count.
	suite.Require().NoError(suite.db.Create(&communitym.CollectionItem{
		CollectionID: coll.ID, EntityType: communitym.CollectionEntityArtist,
		EntityID: suite.createTestArtist("A4").ID,
	}).Error)

	// Fetch via the user-collections endpoint.
	resp, _, err := suite.collectionService.GetUserCollections(subscriber.ID, "", 20, 0)
	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal(2, resp[0].NewSinceLastVisit, "items 2 and 4: after the visit and not the viewer's own")
}

// TestGetUserCollections_NewSinceLastVisit_NeverVisited_FallsBackToSubscriptionStart
// verifies that subscribers who have never visited get the count of items
// added after the subscription's created_at (excluding self).
func (suite *CollectionServiceIntegrationTestSuite) TestGetUserCollections_NewSinceLastVisit_NeverVisited_FallsBackToSubscriptionStart() {
	creator := suite.createTestUser("Creator")
	subscriber := suite.createTestUser("Sub")
	// PUBLIC: the library listing applies the detail route's visibility rule to
	// the subscribed branch, so a subscriber only sees what they may read.
	coll := suite.createPublicCollection(creator, "Coll")

	// Subscribe the second user with NULL last_visited_at.
	sub := &communitym.CollectionSubscriber{
		CollectionID:  coll.ID,
		UserID:        subscriber.ID,
		LastVisitedAt: nil,
	}
	suite.Require().NoError(suite.db.Create(sub).Error)

	// Add one item after subscribing — should count.
	a := suite.createTestArtist("A")
	_, _, err := suite.collectionService.AddItem(coll.Slug, creator.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist, EntityID: a.ID,
	})
	suite.Require().NoError(err)

	resp, _, err := suite.collectionService.GetUserCollections(subscriber.ID, "", 20, 0)
	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal(1, resp[0].NewSinceLastVisit)
}

// =============================================================================
// PSY-352: Likes + popular sort
// =============================================================================

// TestLike_Success verifies a fresh like creates the row, returns the correct
// aggregate, and surfaces in subsequent GetBySlug responses.
func (suite *CollectionServiceIntegrationTestSuite) TestLike_Success() {
	creator := suite.createTestUser("Creator")
	liker := suite.createTestUser("Liker")
	coll := suite.createPublicCollection(creator, "Likeable")

	resp, err := suite.collectionService.Like(coll.Slug, liker.ID)
	suite.Require().NoError(err)
	suite.Equal(1, resp.LikeCount)
	suite.True(resp.UserLikesThis)

	detail, err := suite.collectionService.GetBySlug(coll.Slug, liker.ID)
	suite.Require().NoError(err)
	suite.Equal(1, detail.LikeCount)
	suite.True(detail.UserLikesThis)
}

// TestLike_Idempotent verifies that liking twice does not error and the count
// does not double — composite-PK + ON CONFLICT DO NOTHING is the contract.
func (suite *CollectionServiceIntegrationTestSuite) TestLike_Idempotent() {
	creator := suite.createTestUser("Creator")
	liker := suite.createTestUser("Liker")
	coll := suite.createPublicCollection(creator, "Idempotent")

	r1, err := suite.collectionService.Like(coll.Slug, liker.ID)
	suite.Require().NoError(err)
	suite.Equal(1, r1.LikeCount)

	r2, err := suite.collectionService.Like(coll.Slug, liker.ID)
	suite.Require().NoError(err)
	suite.Equal(1, r2.LikeCount)
	suite.True(r2.UserLikesThis)
}

// TestLike_NotFound returns a CollectionNotFound error for unknown slugs.
func (suite *CollectionServiceIntegrationTestSuite) TestLike_NotFound() {
	user := suite.createTestUser("User")

	_, err := suite.collectionService.Like("does-not-exist", user.ID)
	suite.Require().Error(err)
	var collErr *apperrors.CollectionError
	suite.ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionNotFound, collErr.Code)
}

// TestLike_PrivateCollection_OtherUser blocks likes on private collections
// the caller does not own.
func (suite *CollectionServiceIntegrationTestSuite) TestLike_PrivateCollection_OtherUser() {
	creator := suite.createTestUser("Creator")
	other := suite.createTestUser("Other")

	private := false
	req := &contracts.CreateCollectionRequest{
		Title:    "Private",
		IsPublic: private,
	}
	coll, err := suite.collectionService.CreateCollection(creator.ID, req)
	suite.Require().NoError(err)
	// CreateCollection's bool gotcha workaround leaves IsPublic true on
	// initial create then updates to false — assert post-state.
	suite.Require().False(coll.IsPublic)

	_, err = suite.collectionService.Like(coll.Slug, other.ID)
	suite.Require().Error(err)
	var collErr *apperrors.CollectionError
	suite.ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionNotFound, collErr.Code)
}

// TestUnlike_Success verifies that unliking decrements the count.
func (suite *CollectionServiceIntegrationTestSuite) TestUnlike_Success() {
	creator := suite.createTestUser("Creator")
	liker := suite.createTestUser("Liker")
	coll := suite.createPublicCollection(creator, "Unlikeable")

	_, err := suite.collectionService.Like(coll.Slug, liker.ID)
	suite.Require().NoError(err)

	resp, err := suite.collectionService.Unlike(coll.Slug, liker.ID)
	suite.Require().NoError(err)
	suite.Equal(0, resp.LikeCount)
	suite.False(resp.UserLikesThis)
}

// TestUnlike_Idempotent verifies that unliking when no like exists is a no-op.
func (suite *CollectionServiceIntegrationTestSuite) TestUnlike_Idempotent() {
	creator := suite.createTestUser("Creator")
	user := suite.createTestUser("User")
	coll := suite.createPublicCollection(creator, "NoOp")

	resp, err := suite.collectionService.Unlike(coll.Slug, user.ID)
	suite.Require().NoError(err)
	suite.Equal(0, resp.LikeCount)
	suite.False(resp.UserLikesThis)
}

// TestListCollections_PopulatesLikeAggregates verifies aggregate counts and
// per-viewer like state on the public list response.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_PopulatesLikeAggregates() {
	creator := suite.createTestUser("Creator")
	liker1 := suite.createTestUser("L1")
	liker2 := suite.createTestUser("L2")
	coll := suite.createPublicCollection(creator, "Aggregated")

	_, err := suite.collectionService.Like(coll.Slug, liker1.ID)
	suite.Require().NoError(err)
	_, err = suite.collectionService.Like(coll.Slug, liker2.ID)
	suite.Require().NoError(err)

	// Anonymous viewer: count populated, user_likes_this false.
	resp, _, err := suite.collectionService.ListCollections(contracts.CollectionFilters{}, 20, 0)
	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal(2, resp[0].LikeCount)
	suite.False(resp[0].UserLikesThis)

	// Liker viewer: count populated, user_likes_this true.
	resp, _, err = suite.collectionService.ListCollections(
		contracts.CollectionFilters{ViewerID: liker1.ID}, 20, 0,
	)
	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal(2, resp[0].LikeCount)
	suite.True(resp[0].UserLikesThis)
}

// TestListCollections_PopularSort orders by HN gravity. A young collection
// with a few likes should outrank an old collection with many likes when
// the age delta is large enough.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_PopularSort() {
	creator := suite.createTestUser("Creator")

	// Old collection: created 30 days ago, 5 likes.
	old := suite.createPublicCollection(creator, "Old Hits")
	thirtyDaysAgo := time.Now().Add(-30 * 24 * time.Hour)
	suite.Require().NoError(
		suite.db.Model(&communitym.Collection{}).Where("id = ?", old.ID).
			Update("created_at", thirtyDaysAgo).Error,
	)
	for i := 0; i < 5; i++ {
		liker := suite.createTestUser(fmt.Sprintf("Old%d", i))
		_, err := suite.collectionService.Like(old.Slug, liker.ID)
		suite.Require().NoError(err)
	}

	// Young collection: created now, 3 likes.
	young := suite.createPublicCollection(creator, "Young Buzz")
	for i := 0; i < 3; i++ {
		liker := suite.createTestUser(fmt.Sprintf("Young%d", i))
		_, err := suite.collectionService.Like(young.Slug, liker.ID)
		suite.Require().NoError(err)
	}

	resp, _, err := suite.collectionService.ListCollections(
		contracts.CollectionFilters{Sort: contracts.CollectionSortPopular}, 20, 0,
	)
	suite.Require().NoError(err)
	suite.Require().GreaterOrEqual(len(resp), 2)
	// Young Buzz should beat Old Hits under HN gravity:
	//   young: 3 / (0 + 2)^1.8     ≈ 3 / 3.48   ≈ 0.86
	//   old:   5 / (720 + 2)^1.8   ≈ 5 / 188400 ≈ 0.000027
	suite.Equal(young.ID, resp[0].ID, "expected young collection ranked first under HN gravity")
}

// TestListCollections_DefaultSort_PreservedAfterPopularAdded verifies that
// the default ordering remains updated_at DESC when sort is empty.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_DefaultSort_PreservedAfterPopularAdded() {
	creator := suite.createTestUser("Creator")

	first := suite.createPublicCollection(creator, "First")
	time.Sleep(20 * time.Millisecond)
	second := suite.createPublicCollection(creator, "Second")

	resp, _, err := suite.collectionService.ListCollections(contracts.CollectionFilters{}, 20, 0)
	suite.Require().NoError(err)
	suite.Require().Len(resp, 2)
	suite.Equal(second.ID, resp[0].ID)
	suite.Equal(first.ID, resp[1].ID)
}

// TestBatchCountLikes returns correct counts for multiple collections.
func (suite *CollectionServiceIntegrationTestSuite) TestBatchCountLikes() {
	creator := suite.createTestUser("Creator")
	a := suite.createPublicCollection(creator, "A")
	b := suite.createPublicCollection(creator, "B")
	c := suite.createPublicCollection(creator, "C")

	l1 := suite.createTestUser("L1")
	l2 := suite.createTestUser("L2")
	_, _ = suite.collectionService.Like(a.Slug, l1.ID)
	_, _ = suite.collectionService.Like(a.Slug, l2.ID)
	_, _ = suite.collectionService.Like(b.Slug, l1.ID)
	// c gets no likes.

	counts := suite.collectionService.batchCountLikes([]uint{a.ID, b.ID, c.ID})
	suite.Equal(2, counts[a.ID])
	suite.Equal(1, counts[b.ID])
	suite.Equal(0, counts[c.ID]) // missing key returns zero, which is correct
}

// TestBatchCheckUserLikes returns the correct set of liked collection IDs.
func (suite *CollectionServiceIntegrationTestSuite) TestBatchCheckUserLikes() {
	creator := suite.createTestUser("Creator")
	a := suite.createPublicCollection(creator, "A")
	b := suite.createPublicCollection(creator, "B")
	c := suite.createPublicCollection(creator, "C")

	user := suite.createTestUser("Viewer")
	_, _ = suite.collectionService.Like(a.Slug, user.ID)
	_, _ = suite.collectionService.Like(c.Slug, user.ID)

	result := suite.collectionService.batchCheckUserLikes(user.ID, []uint{a.ID, b.ID, c.ID})
	suite.True(result[a.ID])
	suite.False(result[b.ID])
	suite.True(result[c.ID])

	// Anonymous viewer (userID == 0) returns empty.
	result = suite.collectionService.batchCheckUserLikes(0, []uint{a.ID, b.ID, c.ID})
	suite.Empty(result)
}

// =============================================================================
// Group 15: Public-visibility behavior (no-gate model)
// =============================================================================
//
// Collections can be public from creation with zero items and an empty
// description. ListCollections(PublicOnly=true) surfaces all public
// collections; the user's own library (GetUserCollections) surfaces all
// owned collections regardless of visibility.

// TestCreateCollection_PublicAtCreateSucceeds confirms that creating a public
// collection from scratch — with zero items and an empty description —
// succeeds. Matches What.cd / Gazelle's no-gate model.
func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_PublicAtCreateSucceeds() {
	user := suite.createTestUser("CreatePublicEmpty")
	resp, err := suite.collectionService.CreateCollection(user.ID, &contracts.CreateCollectionRequest{
		Title:    "Public From Day One",
		IsPublic: true,
	})
	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.True(resp.IsPublic)
	suite.Equal("Public From Day One", resp.Title)
}

// TestPublicOnly_IncludesEmptyAndShort confirms the browse listing surfaces
// public collections with zero items and empty descriptions.
func (suite *CollectionServiceIntegrationTestSuite) TestPublicOnly_IncludesEmptyAndShort() {
	user := suite.createTestUser("BrowseIncludesEmpty")
	suite.createPublicCollection(user, "Empty Public")

	resp, total, err := suite.collectionService.ListCollections(contracts.CollectionFilters{PublicOnly: true}, 20, 0)
	suite.Require().NoError(err)
	suite.Equal(int64(1), total, "empty public collections must appear in browse")
	suite.Require().Len(resp, 1)
	suite.Equal("Empty Public", resp[0].Title)
}

func (suite *CollectionServiceIntegrationTestSuite) TestPublicOnly_IncludesPublic() {
	user := suite.createTestUser("BrowseIncludesPublic")
	suite.createPublicCollection(user, "Visible Public")

	resp, total, err := suite.collectionService.ListCollections(contracts.CollectionFilters{PublicOnly: true}, 20, 0)
	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(resp, 1)
	suite.Equal("Visible Public", resp[0].Title)
}

// TestUserLibrary_IncludesAllOwned ensures the curator's own library surfaces
// every collection they own — empty, short, public, private. The library
// view has never been gated; this test guards that contract.
func (suite *CollectionServiceIntegrationTestSuite) TestUserLibrary_IncludesAllOwned() {
	user := suite.createTestUser("LibraryOwner")
	suite.createBasicCollection(user, "Empty Private Collection")

	resp, total, err := suite.collectionService.GetUserCollections(user.ID, "", 20, 0)
	suite.Require().NoError(err)
	suite.Equal(int64(1), total, "user's own library must include empty collections")
	suite.Require().Len(resp, 1)
	suite.Equal("Empty Private Collection", resp[0].Title)
}

// TestUpdateCollection_PrivateToPublic_Accepts confirms a private collection
// can be flipped to public without satisfying any item-count or description
// threshold.
func (suite *CollectionServiceIntegrationTestSuite) TestUpdateCollection_PrivateToPublic_Accepts() {
	user := suite.createTestUser("FlipPublic")
	priv := suite.createBasicCollection(user, "Flip Empty")

	pub := true
	resp, _, err := suite.collectionService.UpdateCollection(priv.Slug, user.ID, false, &contracts.UpdateCollectionRequest{
		IsPublic: &pub,
	})
	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.True(resp.IsPublic)
}

// TestUpdateCollection_PublicToPrivate_AlwaysAllowed: reverting a public
// collection to private always succeeds, including for empty collections.
func (suite *CollectionServiceIntegrationTestSuite) TestUpdateCollection_PublicToPrivate_AlwaysAllowed() {
	user := suite.createTestUser("UnpublishOwner")
	pub := suite.createPublicCollection(user, "Initially Public")

	makePrivate := false
	resp, _, err := suite.collectionService.UpdateCollection(pub.Slug, user.ID, false, &contracts.UpdateCollectionRequest{
		IsPublic: &makePrivate,
	})
	suite.Require().NoError(err)
	suite.False(resp.IsPublic)
}

// TestUpdateCollection_PublicEmptyEditable: an empty public collection can
// be edited (e.g. title change) without restrictions.
func (suite *CollectionServiceIntegrationTestSuite) TestUpdateCollection_PublicEmptyEditable() {
	user := suite.createTestUser("EmptyPublicEditor")
	pub := suite.createPublicCollection(user, "Edit Me")

	newTitle := "Edited Title"
	resp, _, err := suite.collectionService.UpdateCollection(pub.Slug, user.ID, false, &contracts.UpdateCollectionRequest{
		Title: &newTitle,
	})
	suite.Require().NoError(err)
	suite.Equal("Edited Title", resp.Title)
	suite.True(resp.IsPublic)
}

// TestCloneCollection_VisibleInBrowse: a clone of a public collection is
// itself public and appears in the browse listing.
func (suite *CollectionServiceIntegrationTestSuite) TestCloneCollection_VisibleInBrowse() {
	owner := suite.createTestUser("CloneSource")
	cloner := suite.createTestUser("Cloner")

	src := suite.createPublicCollection(owner, "Source Coll")
	cloned, err := suite.collectionService.CloneCollection(src.Slug, cloner.ID)
	suite.Require().NoError(err)
	suite.Require().NotNil(cloned)
	suite.True(cloned.IsPublic)

	resp, total, err := suite.collectionService.ListCollections(contracts.CollectionFilters{PublicOnly: true}, 20, 0)
	suite.Require().NoError(err)
	suite.Equal(int64(2), total, "source + clone both visible in browse")
	suite.Len(resp, 2)
}

// =============================================================================
// PSY-358: Rank-gated collection creation limits
// =============================================================================
//
// Per-tier owned-collection cap. Forks have a separate soft cap. Admins
// bypass entirely. Tier upgrade takes effect immediately on next create
// (no caching) — covered by TestCreateCollection_TierUpgradeAppliesImmediately.

// TestCreateCollection_TierLimit_NewUser_BlocksThird verifies the new_user
// limit (2) rejects the 3rd owned collection with a structured error.
func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_TierLimit_NewUser_BlocksThird() {
	user := suite.createTierUser("NewUserCap", "new_user")

	// First two creates succeed.
	for i := 0; i < 2; i++ {
		_, err := suite.collectionService.CreateCollection(user.ID, &contracts.CreateCollectionRequest{
			Title:    fmt.Sprintf("New User Coll %d", i),
			IsPublic: false,
		})
		suite.Require().NoError(err, "create %d should succeed", i)
	}

	// Third is rejected with the structured tier/used/limit/kind fields.
	_, err := suite.collectionService.CreateCollection(user.ID, &contracts.CreateCollectionRequest{
		Title:    "Third Should Fail",
		IsPublic: false,
	})
	suite.Require().Error(err)

	var collErr *apperrors.CollectionError
	suite.Require().ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionLimitExceeded, collErr.Code)
	suite.Equal("new_user", collErr.Tier)
	suite.Equal(2, collErr.Used)
	suite.Equal(2, collErr.Limit)
	suite.Equal(apperrors.CollectionLimitKindOwned, collErr.SoftCapKind)
	suite.Contains(collErr.Message, "new_user")
	suite.Contains(collErr.Message, "/help/tiers")
}

// TestCreateCollection_TierLimit_Contributor_BlocksSixth verifies the
// contributor limit (5) rejects the 6th owned collection.
func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_TierLimit_Contributor_BlocksSixth() {
	user := suite.createTierUser("ContribCap", "contributor")

	for i := 0; i < 5; i++ {
		_, err := suite.collectionService.CreateCollection(user.ID, &contracts.CreateCollectionRequest{
			Title:    fmt.Sprintf("Contrib Coll %d", i),
			IsPublic: false,
		})
		suite.Require().NoError(err, "create %d should succeed", i)
	}

	_, err := suite.collectionService.CreateCollection(user.ID, &contracts.CreateCollectionRequest{
		Title:    "Sixth Should Fail",
		IsPublic: false,
	})
	suite.Require().Error(err)

	var collErr *apperrors.CollectionError
	suite.Require().ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionLimitExceeded, collErr.Code)
	suite.Equal("contributor", collErr.Tier)
	suite.Equal(5, collErr.Used)
	suite.Equal(5, collErr.Limit)
}

// TestCreateCollection_TierLimit_LocalAmbassadorUnlimited verifies that the
// curator/local_ambassador tier has no cap — well past contributor's 5.
func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_TierLimit_LocalAmbassadorUnlimited() {
	user := suite.createTierUser("AmbCap", "local_ambassador")

	for i := 0; i < 12; i++ {
		_, err := suite.collectionService.CreateCollection(user.ID, &contracts.CreateCollectionRequest{
			Title:    fmt.Sprintf("Amb Coll %d", i),
			IsPublic: false,
		})
		suite.Require().NoError(err, "create %d should succeed for local_ambassador", i)
	}
}

// TestCreateCollection_AdminBypassesCap verifies admins are exempt from
// the tier cap regardless of UserTier.
func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_AdminBypassesCap() {
	// Manually craft a non-admin new_user so we know the DB default kicks in,
	// then flip is_admin=true.
	user := suite.createTierUser("AdminBypass", "new_user")
	suite.Require().NoError(suite.db.Model(&authm.User{}).
		Where("id = ?", user.ID).
		Update("is_admin", true).Error)

	// Create 5 — well past new_user's 2 cap. All should succeed.
	for i := 0; i < 5; i++ {
		_, err := suite.collectionService.CreateCollection(user.ID, &contracts.CreateCollectionRequest{
			Title:    fmt.Sprintf("Admin Coll %d", i),
			IsPublic: false,
		})
		suite.Require().NoError(err, "create %d should succeed for admin", i)
	}
}

// TestCreateCollection_TierUpgradeAppliesImmediately verifies that
// promoting a user to a higher tier between Create calls increases the
// effective limit on the very next call — confirms there is no in-memory
// cache that would defeat tier upgrades.
func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_TierUpgradeAppliesImmediately() {
	user := suite.createTierUser("TierUp", "new_user")

	// Hit the new_user cap.
	for i := 0; i < 2; i++ {
		_, err := suite.collectionService.CreateCollection(user.ID, &contracts.CreateCollectionRequest{
			Title:    fmt.Sprintf("TierUp Coll %d", i),
			IsPublic: false,
		})
		suite.Require().NoError(err)
	}
	// 3rd is rejected.
	_, err := suite.collectionService.CreateCollection(user.ID, &contracts.CreateCollectionRequest{
		Title:    "Pre-Upgrade Third",
		IsPublic: false,
	})
	suite.Require().Error(err)

	// Promote to contributor (limit 5).
	suite.Require().NoError(suite.db.Model(&authm.User{}).
		Where("id = ?", user.ID).
		Update("user_tier", "contributor").Error)

	// 3rd now succeeds (used=2 < limit=5).
	_, err = suite.collectionService.CreateCollection(user.ID, &contracts.CreateCollectionRequest{
		Title:    "Post-Upgrade Third",
		IsPublic: false,
	})
	suite.Require().NoError(err, "tier upgrade must apply immediately on next create")
}

// TestCreateCollection_ForksDoNotCountTowardOwnedCap verifies that forks
// (collections with forked_from_collection_id set) are excluded from the
// per-tier owned cap. A new_user with 2 owned + several forks must still
// be at-cap for owned and CAN'T create another owned collection — but
// the forks themselves don't bump the owned count past 2.
func (suite *CollectionServiceIntegrationTestSuite) TestCreateCollection_ForksDoNotCountTowardOwnedCap() {
	source := suite.createTestUser("ForkSource") // admin — can create freely.
	src := suite.createBasicCollection(source, "Source For Fork")
	// Make source public so the new_user clone path passes visibility.
	suite.Require().NoError(suite.db.Model(&communitym.Collection{}).
		Where("id = ?", src.ID).
		Update("is_public", true).Error)

	user := suite.createTierUser("ForkUser", "new_user")
	// Owned: 2 — at cap.
	for i := 0; i < 2; i++ {
		_, err := suite.collectionService.CreateCollection(user.ID, &contracts.CreateCollectionRequest{
			Title:    fmt.Sprintf("Owned %d", i),
			IsPublic: false,
		})
		suite.Require().NoError(err)
	}
	// Two forks — should NOT count against the owned cap.
	for i := 0; i < 2; i++ {
		_, err := suite.collectionService.CloneCollection(src.Slug, user.ID)
		suite.Require().NoError(err, "fork %d should not be blocked by owned cap", i)
	}

	// 3rd OWNED still rejected — the cap is on owned, not on fork count.
	_, err := suite.collectionService.CreateCollection(user.ID, &contracts.CreateCollectionRequest{
		Title:    "Third Owned",
		IsPublic: false,
	})
	suite.Require().Error(err)
	var collErr *apperrors.CollectionError
	suite.Require().ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionLimitExceeded, collErr.Code)
	suite.Equal(2, collErr.Used, "owned count is 2, not 4 (forks excluded)")
}

// TestCloneCollection_ForkSoftCap_Blocks21st verifies the 20-fork soft cap
// rejects the 21st clone. Pin the user to local_ambassador so the per-tier
// cap can't fire first.
func (suite *CollectionServiceIntegrationTestSuite) TestCloneCollection_ForkSoftCap_Blocks21st() {
	source := suite.createTestUser("ForkCapSource")
	src := suite.createBasicCollection(source, "Cap Source")
	suite.Require().NoError(suite.db.Model(&communitym.Collection{}).
		Where("id = ?", src.ID).
		Update("is_public", true).Error)

	user := suite.createTierUser("ForkCapUser", "local_ambassador")
	for i := 0; i < 20; i++ {
		_, err := suite.collectionService.CloneCollection(src.Slug, user.ID)
		suite.Require().NoError(err, "fork %d should succeed", i)
	}

	_, err := suite.collectionService.CloneCollection(src.Slug, user.ID)
	suite.Require().Error(err)

	var collErr *apperrors.CollectionError
	suite.Require().ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionLimitExceeded, collErr.Code)
	suite.Equal(20, collErr.Used)
	suite.Equal(20, collErr.Limit)
	suite.Equal(apperrors.CollectionLimitKindFork, collErr.SoftCapKind)
	suite.Contains(collErr.Message, "Fork limit")
}

// TestCloneCollection_AdminBypassesForkCap verifies admins can clone past
// the 20-fork cap.
func (suite *CollectionServiceIntegrationTestSuite) TestCloneCollection_AdminBypassesForkCap() {
	source := suite.createTestUser("AdminForkSource")
	src := suite.createBasicCollection(source, "Admin Fork Source")
	suite.Require().NoError(suite.db.Model(&communitym.Collection{}).
		Where("id = ?", src.ID).
		Update("is_public", true).Error)

	admin := suite.createTestUser("AdminForker") // already admin via helper.
	// 21 successful clones for an admin.
	for i := 0; i < 21; i++ {
		_, err := suite.collectionService.CloneCollection(src.Slug, admin.ID)
		suite.Require().NoError(err, "admin fork %d should succeed", i)
	}
}

// =============================================================================
// PSY-354: Collection tags
// =============================================================================
//
// Tags reuse the polymorphic entity_tags table. Coverage:
//   - Add by free-form name creates the tag inline + applies it.
//   - Add reuses an existing tag when one is found by name.
//   - Add enforces MaxCollectionTags (rejects 11th).
//   - Permission rule: creator OR collaborative-and-authenticated; otherwise 403.
//   - Remove unapplies the tag and decrements usage_count.
//   - Detail / list responses surface tags.
//   - ListCollections accepts ?tag=<slug> and filters correctly.

// promoteContributor flips a test user's tier to "contributor" so the tag
// service's createTagInline gate (new_user → 403) doesn't reject the test
// path. createTestUser doesn't set UserTier, so the DB default ("new_user")
// applies — identical to the dogfooded gate, which we want to side-step
// for the bulk of these tests since the trust-tier gate is covered in
// catalog/tag_service_test.go.
func (suite *CollectionServiceIntegrationTestSuite) promoteContributor(user *authm.User) {
	suite.Require().NoError(suite.db.Model(&authm.User{}).
		Where("id = ?", user.ID).
		Update("user_tier", "contributor").Error)
}

// TestAddTagToCollection_ByName_HappyPath creates the tag inline and surfaces
// it on the post-mutation response.
func (suite *CollectionServiceIntegrationTestSuite) TestAddTagToCollection_ByName_HappyPath() {
	creator := suite.createTestUser("TagCreator")
	suite.promoteContributor(creator)
	coll := suite.createBasicCollection(creator, "Tagged Collection")

	resp, _, err := suite.collectionService.AddTagToCollection(coll.Slug, creator.ID,
		&contracts.AddCollectionTagRequest{TagName: "best-of-2026"})
	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.Require().Len(resp.Tags, 1)
	suite.Equal("best-of-2026", resp.Tags[0].Name)
	suite.Equal("other", resp.Tags[0].Category, "default category for new collection tags is 'other'")
}

// TestAddTagToCollection_ByID applies an existing tag without creating a new one.
func (suite *CollectionServiceIntegrationTestSuite) TestAddTagToCollection_ByID() {
	creator := suite.createTestUser("TagCreator")
	suite.promoteContributor(creator)
	coll := suite.createBasicCollection(creator, "By ID Collection")

	// Pre-create a tag.
	tag, err := suite.tagService.CreateTag("phoenix", nil, nil, catalogm.TagCategoryLocale, false, &creator.ID, catalogm.TagLinks{})
	suite.Require().NoError(err)

	resp, _, err := suite.collectionService.AddTagToCollection(coll.Slug, creator.ID,
		&contracts.AddCollectionTagRequest{TagID: tag.ID})
	suite.Require().NoError(err)
	suite.Require().Len(resp.Tags, 1)
	suite.Equal(tag.ID, resp.Tags[0].TagID)
	suite.Equal("phoenix", resp.Tags[0].Name)
	suite.Equal("locale", resp.Tags[0].Category, "category preserved when applying an existing tag")
}

// TestAddTagToCollection_DefaultCategory_OtherForFreeForm verifies that a
// free-form tag name without a category gets "other" rather than picking
// up "genre" by default — the rest of the tag system defaults to genre,
// but collection meta-tags rarely fit that taxonomy.
func (suite *CollectionServiceIntegrationTestSuite) TestAddTagToCollection_DefaultCategory_OtherForFreeForm() {
	creator := suite.createTestUser("TagCreator")
	suite.promoteContributor(creator)
	coll := suite.createBasicCollection(creator, "Default Category Test")

	resp, _, err := suite.collectionService.AddTagToCollection(coll.Slug, creator.ID,
		&contracts.AddCollectionTagRequest{TagName: "post-show-essentials"})
	suite.Require().NoError(err)
	suite.Require().Len(resp.Tags, 1)
	suite.Equal("other", resp.Tags[0].Category)
}

// TestAddTagToCollection_MaxLimit_Rejects11th hits the cap and verifies the
// 400 carries the cap + current count.
func (suite *CollectionServiceIntegrationTestSuite) TestAddTagToCollection_MaxLimit_Rejects11th() {
	creator := suite.createTestUser("CapCreator")
	suite.promoteContributor(creator)
	coll := suite.createBasicCollection(creator, "Capped Collection")

	for i := 0; i < contracts.MaxCollectionTags; i++ {
		_, _, err := suite.collectionService.AddTagToCollection(coll.Slug, creator.ID,
			&contracts.AddCollectionTagRequest{TagName: fmt.Sprintf("cap-tag-%d", i)})
		suite.Require().NoError(err, "failed adding tag %d", i)
	}

	_, _, err := suite.collectionService.AddTagToCollection(coll.Slug, creator.ID,
		&contracts.AddCollectionTagRequest{TagName: "one-too-many"})
	suite.Require().Error(err)
	var collErr *apperrors.CollectionError
	suite.Require().ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionTagLimitExceeded, collErr.Code)
	suite.Contains(collErr.Message, "10 tags")
}

// TestAddTagToCollection_NonOwner_NonCollaborative_Rejected covers the
// permission gate: a non-creator on a non-collaborative collection cannot
// add tags. PSY-354. createBasicCollection's GORM-bool dance lands the
// collection as Collaborative=false by default, which is the state we want.
func (suite *CollectionServiceIntegrationTestSuite) TestAddTagToCollection_NonOwner_NonCollaborative_Rejected() {
	creator := suite.createTestUser("Owner")
	stranger := suite.createTestUser("Stranger")
	suite.promoteContributor(stranger)

	coll := suite.createPublicCollection(creator, "Solo Curator")
	suite.Require().False(coll.Collaborative, "expected default Collaborative=false")

	_, _, err := suite.collectionService.AddTagToCollection(coll.Slug, stranger.ID,
		&contracts.AddCollectionTagRequest{TagName: "intruder-tag"})
	suite.Require().Error(err)
	var collErr *apperrors.CollectionError
	suite.Require().ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionForbidden, collErr.Code)
}

// TestAddTagToCollection_Collaborator_Allowed verifies the open path: any
// authenticated user can tag a PUBLIC collaborative collection.
// createPublicCollection defaults to Collaborative=false (per CreateCollection's
// GORM-bool dance); flip it explicitly with UpdateCollection so the test
// exercises the collaborative branch of Collection.TagsEditableBy.
//
// PUBLIC is load-bearing: Collection.TagsEditableBy refuses a collection the caller
// cannot read before it considers `collaborative`, because the write returns the
// collection's tag list and is therefore also a read. The private case is
// collection_privacy_test.go's.
func (suite *CollectionServiceIntegrationTestSuite) TestAddTagToCollection_Collaborator_Allowed() {
	creator := suite.createTestUser("Owner")
	collaborator := suite.createTestUser("Helper")
	suite.promoteContributor(collaborator)

	coll := suite.createPublicCollection(creator, "Collab Curator")
	collab := true
	_, _, err := suite.collectionService.UpdateCollection(coll.Slug, creator.ID, false,
		&contracts.UpdateCollectionRequest{Collaborative: &collab})
	suite.Require().NoError(err)

	resp, _, err := suite.collectionService.AddTagToCollection(coll.Slug, collaborator.ID,
		&contracts.AddCollectionTagRequest{TagName: "community-pick"})
	suite.Require().NoError(err)
	suite.Require().Len(resp.Tags, 1)
	suite.Equal("community-pick", resp.Tags[0].Name)
}

// TestAddTagToCollection_NotFound returns 404-shaped error.
func (suite *CollectionServiceIntegrationTestSuite) TestAddTagToCollection_NotFound() {
	user := suite.createTestUser("AnyUser")
	suite.promoteContributor(user)
	_, _, err := suite.collectionService.AddTagToCollection("does-not-exist-slug", user.ID,
		&contracts.AddCollectionTagRequest{TagName: "tag"})
	suite.Require().Error(err)
	var collErr *apperrors.CollectionError
	suite.Require().ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionNotFound, collErr.Code)
}

// TestAddTagToCollection_MissingArgs rejects bodies without tag_id or tag_name.
func (suite *CollectionServiceIntegrationTestSuite) TestAddTagToCollection_MissingArgs() {
	creator := suite.createTestUser("Owner")
	suite.promoteContributor(creator)
	coll := suite.createBasicCollection(creator, "Missing Args")

	_, _, err := suite.collectionService.AddTagToCollection(coll.Slug, creator.ID,
		&contracts.AddCollectionTagRequest{})
	suite.Require().Error(err)
	var collErr *apperrors.CollectionError
	suite.Require().ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionInvalidRequest, collErr.Code)
}

// TestRemoveTagFromCollection_Success removes the application and the tag
// disappears from the detail response.
func (suite *CollectionServiceIntegrationTestSuite) TestRemoveTagFromCollection_Success() {
	creator := suite.createTestUser("Owner")
	suite.promoteContributor(creator)
	coll := suite.createBasicCollection(creator, "Remove Tag Test")

	resp, _, err := suite.collectionService.AddTagToCollection(coll.Slug, creator.ID,
		&contracts.AddCollectionTagRequest{TagName: "to-be-removed"})
	suite.Require().NoError(err)
	suite.Require().Len(resp.Tags, 1)
	tagID := resp.Tags[0].TagID

	_, writeErr := suite.collectionService.RemoveTagFromCollection(coll.Slug, tagID, creator.ID)
	suite.Require().NoError(writeErr)

	detail, err := suite.collectionService.GetBySlug(coll.Slug, creator.ID)
	suite.Require().NoError(err)
	suite.Empty(detail.Tags, "removed tag must drop from the detail response")
}

// TestRemoveTagFromCollection_NonOwner_Rejected mirrors the add gate.
func (suite *CollectionServiceIntegrationTestSuite) TestRemoveTagFromCollection_NonOwner_Rejected() {
	creator := suite.createTestUser("Owner")
	stranger := suite.createTestUser("Stranger")
	suite.promoteContributor(creator)

	coll := suite.createPublicCollection(creator, "Solo Curator Removal")
	suite.Require().False(coll.Collaborative, "expected default Collaborative=false")

	resp, _, err := suite.collectionService.AddTagToCollection(coll.Slug, creator.ID,
		&contracts.AddCollectionTagRequest{TagName: "owner-only"})
	suite.Require().NoError(err)
	tagID := resp.Tags[0].TagID

	_, err = suite.collectionService.RemoveTagFromCollection(coll.Slug, tagID, stranger.ID)
	suite.Require().Error(err)
	var collErr *apperrors.CollectionError
	suite.Require().ErrorAs(err, &collErr)
	suite.Equal(apperrors.CodeCollectionForbidden, collErr.Code)
}

// TestGetBySlug_PopulatesTags verifies tags surface on the detail response.
func (suite *CollectionServiceIntegrationTestSuite) TestGetBySlug_PopulatesTags() {
	creator := suite.createTestUser("Curator")
	suite.promoteContributor(creator)
	coll := suite.createBasicCollection(creator, "Detail With Tags")

	for _, name := range []string{"genre-foo", "vibe-bar"} {
		_, _, err := suite.collectionService.AddTagToCollection(coll.Slug, creator.ID,
			&contracts.AddCollectionTagRequest{TagName: name})
		suite.Require().NoError(err)
	}

	detail, err := suite.collectionService.GetBySlug(coll.Slug, creator.ID)
	suite.Require().NoError(err)
	suite.Require().Len(detail.Tags, 2)

	names := []string{detail.Tags[0].Name, detail.Tags[1].Name}
	suite.Contains(names, "genre-foo")
	suite.Contains(names, "vibe-bar")
}

// TestListCollections_PopulatesTagSummaries verifies tag chips appear on
// list cards.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_PopulatesTagSummaries() {
	creator := suite.createTestUser("Curator")
	suite.promoteContributor(creator)
	coll := suite.createPublicCollection(creator, "List With Tags")

	_, _, err := suite.collectionService.AddTagToCollection(coll.Slug, creator.ID,
		&contracts.AddCollectionTagRequest{TagName: "card-tag"})
	suite.Require().NoError(err)

	resp, _, err := suite.collectionService.ListCollections(contracts.CollectionFilters{PublicOnly: true}, 20, 0)
	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Require().Len(resp[0].Tags, 1)
	suite.Equal("card-tag", resp[0].Tags[0].Name)
}

// TestListCollections_FilterByTag returns only collections matching the
// given tag slug.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_FilterByTag() {
	creator := suite.createTestUser("Curator")
	suite.promoteContributor(creator)

	tagged := suite.createPublicCollection(creator, "Tagged List")
	suite.createPublicCollection(creator, "Untagged List")

	addResp, _, err := suite.collectionService.AddTagToCollection(tagged.Slug, creator.ID,
		&contracts.AddCollectionTagRequest{TagName: "indie-2026"})
	suite.Require().NoError(err)
	suite.Require().Len(addResp.Tags, 1)

	resp, total, err := suite.collectionService.ListCollections(
		contracts.CollectionFilters{PublicOnly: true, Tag: "indie-2026"}, 20, 0,
	)
	suite.Require().NoError(err)
	suite.Equal(int64(1), total)
	suite.Require().Len(resp, 1)
	suite.Equal(tagged.ID, resp[0].ID)
}

// TestListCollections_FilterByTag_Unknown returns empty when no collection
// has the requested tag.
func (suite *CollectionServiceIntegrationTestSuite) TestListCollections_FilterByTag_Unknown() {
	creator := suite.createTestUser("Curator")
	suite.createPublicCollection(creator, "Some Collection")

	resp, total, err := suite.collectionService.ListCollections(
		contracts.CollectionFilters{PublicOnly: true, Tag: "no-such-tag-slug-xyz"}, 20, 0,
	)
	suite.Require().NoError(err)
	suite.Equal(int64(0), total)
	suite.Empty(resp)
}

// =============================================================================
// PSY-360: ImageURL surfacing on collection items
// =============================================================================

// TestGetBySlug_ImageURL_PopulatedForReleaseAndFestival verifies that the
// CollectionItemResponse.ImageURL field is wired up for release/festival
// (the original PSY-360 entity types) and that artist/venue/show/label
// (which post-PSY-521 also have an image_url column) surface as nil when
// the curator has not yet added a URL.
//
// This is the contract the frontend grid (PSY-360) depends on: image when
// available, nil so the frontend renders a typed Lucide icon fallback.
func (suite *CollectionServiceIntegrationTestSuite) TestGetBySlug_ImageURL_PopulatedForReleaseAndFestival() {
	user := suite.createTestUser("ImageURLOwner")
	coll := suite.createBasicCollection(user, "Visual Grid Test")

	// Release with cover art → image_url should surface.
	releaseSlug := fmt.Sprintf("test-release-%d", time.Now().UnixNano())
	coverURL := "https://example.com/cover.jpg"
	release := &catalogm.Release{
		Title:       "Test Release",
		Slug:        &releaseSlug,
		ReleaseType: catalogm.ReleaseTypeLP,
		CoverArtURL: &coverURL,
	}
	suite.Require().NoError(suite.db.Create(release).Error)

	// Festival with flyer → image_url should surface.
	flyerURL := "https://example.com/flyer.jpg"
	festival := &catalogm.Festival{
		Name:        "Test Festival",
		Slug:        fmt.Sprintf("test-festival-%d", time.Now().UnixNano()),
		SeriesSlug:  "test-festival",
		EditionYear: 2026,
		StartDate:   "2026-06-01",
		EndDate:     "2026-06-03",
		FlyerURL:    &flyerURL,
	}
	suite.Require().NoError(suite.db.Create(festival).Error)

	// Artist (image_url column exists post-PSY-521 but unset here) → nil.
	artist := suite.createTestArtist("Test Artist For Image")
	// Venue (image_url column exists post-PSY-521 but unset here) → nil.
	venue := suite.createTestVenueForCollection("Test Venue For Image")
	// Label (image_url column exists post-PSY-521 but unset here) → nil.
	labelSlug := fmt.Sprintf("test-label-%d", time.Now().UnixNano())
	label := &catalogm.Label{
		Name: "Test Label For Image",
		Slug: &labelSlug,
	}
	suite.Require().NoError(suite.db.Create(label).Error)
	// Show (image_url column exists post-PSY-521 but unset here) → nil.
	showSlug := fmt.Sprintf("test-show-%d", time.Now().UnixNano())
	show := &catalogm.Show{
		Title:     "Test Show For Image",
		Slug:      &showSlug,
		EventDate: time.Now().Add(7 * 24 * time.Hour),
	}
	suite.Require().NoError(suite.db.Create(show).Error)

	// Add all six entity types in a stable order so we can assert by index.
	for _, item := range []struct {
		entityType string
		entityID   uint
	}{
		{communitym.CollectionEntityRelease, release.ID},
		{communitym.CollectionEntityFestival, festival.ID},
		{communitym.CollectionEntityArtist, artist.ID},
		{communitym.CollectionEntityVenue, venue.ID},
		{communitym.CollectionEntityLabel, label.ID},
		{communitym.CollectionEntityShow, show.ID},
	} {
		_, _, err := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
			EntityType: item.entityType,
			EntityID:   item.entityID,
		})
		suite.Require().NoError(err)
	}

	detail, err := suite.collectionService.GetBySlug(coll.Slug, user.ID)
	suite.Require().NoError(err)
	suite.Require().Len(detail.Items, 6)

	// Index by entity_type for clarity — order is by position but we want
	// the assertions readable regardless.
	byType := make(map[string]contracts.CollectionItemResponse)
	for _, it := range detail.Items {
		byType[it.EntityType] = it
	}

	// Release: image_url populated.
	suite.Require().NotNil(byType[communitym.CollectionEntityRelease].ImageURL,
		"release with cover_art_url should surface image_url")
	suite.Equal(coverURL, *byType[communitym.CollectionEntityRelease].ImageURL)

	// Festival: image_url populated.
	suite.Require().NotNil(byType[communitym.CollectionEntityFestival].ImageURL,
		"festival with flyer_url should surface image_url")
	suite.Equal(flyerURL, *byType[communitym.CollectionEntityFestival].ImageURL)

	// Artist/venue/label/show: image_url column exists (PSY-521) but
	// curator has not added a URL on these fixtures → image_url is nil.
	suite.Nil(byType[communitym.CollectionEntityArtist].ImageURL,
		"artist with no image_url should surface nil")
	suite.Nil(byType[communitym.CollectionEntityVenue].ImageURL,
		"venue with no image_url should surface nil")
	suite.Nil(byType[communitym.CollectionEntityLabel].ImageURL,
		"label with no image_url should surface nil")
	suite.Nil(byType[communitym.CollectionEntityShow].ImageURL,
		"show with no image_url should surface nil")
}

// TestGetBySlug_ImageURL_PopulatedForArtistVenueShowLabel verifies that the
// PSY-521 image_url column on artist/venue/show/label is wired through the
// batch resolver and surfaces on CollectionItemResponse.ImageURL exactly the
// way release.cover_art_url and festival.flyer_url do.
func (suite *CollectionServiceIntegrationTestSuite) TestGetBySlug_ImageURL_PopulatedForArtistVenueShowLabel() {
	user := suite.createTestUser("PSY521ImageOwner")
	coll := suite.createBasicCollection(user, "PSY-521 Imagery Test")

	artistImg := "https://example.com/artist-promo.jpg"
	artist := suite.createTestArtist("PSY521 Artist")
	suite.Require().NoError(
		suite.db.Model(&catalogm.Artist{}).Where("id = ?", artist.ID).
			Update("image_url", artistImg).Error,
	)

	venueImg := "https://example.com/venue-exterior.jpg"
	venue := suite.createTestVenueForCollection("PSY521 Venue")
	suite.Require().NoError(
		suite.db.Model(&catalogm.Venue{}).Where("id = ?", venue.ID).
			Update("image_url", venueImg).Error,
	)

	labelImg := "https://example.com/label-logo.png"
	labelSlug := fmt.Sprintf("psy521-label-%d", time.Now().UnixNano())
	label := &catalogm.Label{
		Name:     "PSY521 Label",
		Slug:     &labelSlug,
		ImageURL: &labelImg,
	}
	suite.Require().NoError(suite.db.Create(label).Error)

	showImg := "https://example.com/show-flyer.jpg"
	showSlug := fmt.Sprintf("psy521-show-%d", time.Now().UnixNano())
	show := &catalogm.Show{
		Title:     "PSY521 Show",
		Slug:      &showSlug,
		EventDate: time.Now().Add(14 * 24 * time.Hour),
		ImageURL:  &showImg,
	}
	suite.Require().NoError(suite.db.Create(show).Error)

	for _, item := range []struct {
		entityType string
		entityID   uint
	}{
		{communitym.CollectionEntityArtist, artist.ID},
		{communitym.CollectionEntityVenue, venue.ID},
		{communitym.CollectionEntityLabel, label.ID},
		{communitym.CollectionEntityShow, show.ID},
	} {
		_, _, err := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
			EntityType: item.entityType,
			EntityID:   item.entityID,
		})
		suite.Require().NoError(err)
	}

	detail, err := suite.collectionService.GetBySlug(coll.Slug, user.ID)
	suite.Require().NoError(err)
	suite.Require().Len(detail.Items, 4)

	byType := make(map[string]contracts.CollectionItemResponse)
	for _, it := range detail.Items {
		byType[it.EntityType] = it
	}

	suite.Require().NotNil(byType[communitym.CollectionEntityArtist].ImageURL)
	suite.Equal(artistImg, *byType[communitym.CollectionEntityArtist].ImageURL)

	suite.Require().NotNil(byType[communitym.CollectionEntityVenue].ImageURL)
	suite.Equal(venueImg, *byType[communitym.CollectionEntityVenue].ImageURL)

	suite.Require().NotNil(byType[communitym.CollectionEntityLabel].ImageURL)
	suite.Equal(labelImg, *byType[communitym.CollectionEntityLabel].ImageURL)

	suite.Require().NotNil(byType[communitym.CollectionEntityShow].ImageURL)
	suite.Equal(showImg, *byType[communitym.CollectionEntityShow].ImageURL)
}

// TestGetBySlug_ImageURL_NilWhenSourceColumnIsNull verifies that releases
// and festivals without an image column value yield image_url = nil (not
// pointer-to-empty-string). Catches the foot-gun of accidentally surfacing
// `""` to the frontend, which would render as `<img src="">` and trip a
// broken-image icon.
func (suite *CollectionServiceIntegrationTestSuite) TestGetBySlug_ImageURL_NilWhenSourceColumnIsNull() {
	user := suite.createTestUser("NullImageOwner")
	coll := suite.createBasicCollection(user, "Null Image Test")

	// Release without cover_art_url.
	releaseSlug := fmt.Sprintf("nullimg-release-%d", time.Now().UnixNano())
	release := &catalogm.Release{
		Title:       "No Cover",
		Slug:        &releaseSlug,
		ReleaseType: catalogm.ReleaseTypeLP,
		// CoverArtURL intentionally nil.
	}
	suite.Require().NoError(suite.db.Create(release).Error)

	// Festival without flyer_url.
	festival := &catalogm.Festival{
		Name:        "No Flyer",
		Slug:        fmt.Sprintf("nullimg-festival-%d", time.Now().UnixNano()),
		SeriesSlug:  "nullimg-festival",
		EditionYear: 2026,
		StartDate:   "2026-07-01",
		EndDate:     "2026-07-03",
		// FlyerURL intentionally nil.
	}
	suite.Require().NoError(suite.db.Create(festival).Error)

	for _, it := range []struct {
		entityType string
		entityID   uint
	}{
		{communitym.CollectionEntityRelease, release.ID},
		{communitym.CollectionEntityFestival, festival.ID},
	} {
		_, _, err := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
			EntityType: it.entityType,
			EntityID:   it.entityID,
		})
		suite.Require().NoError(err)
	}

	detail, err := suite.collectionService.GetBySlug(coll.Slug, user.ID)
	suite.Require().NoError(err)
	suite.Require().Len(detail.Items, 2)

	for _, it := range detail.Items {
		suite.Nil(it.ImageURL,
			"image_url must be nil (not pointer-to-empty) when source column is null; entity_type=%s", it.EntityType)
	}
}

// TestGetBySlug_ImageURL_NilWhenSourceColumnIsWhitespace verifies that a
// release with a stored image URL of "   " (whitespace-only) surfaces nil,
// not a useless string. Defense in depth against bad seed data.
func (suite *CollectionServiceIntegrationTestSuite) TestGetBySlug_ImageURL_NilWhenSourceColumnIsWhitespace() {
	user := suite.createTestUser("WhitespaceImageOwner")
	coll := suite.createBasicCollection(user, "Whitespace Image Test")

	releaseSlug := fmt.Sprintf("ws-release-%d", time.Now().UnixNano())
	whitespace := "   "
	release := &catalogm.Release{
		Title:       "Whitespace Cover",
		Slug:        &releaseSlug,
		ReleaseType: catalogm.ReleaseTypeLP,
		CoverArtURL: &whitespace,
	}
	suite.Require().NoError(suite.db.Create(release).Error)

	_, _, err := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityRelease,
		EntityID:   release.ID,
	})
	suite.Require().NoError(err)

	detail, err := suite.collectionService.GetBySlug(coll.Slug, user.ID)
	suite.Require().NoError(err)
	suite.Require().Len(detail.Items, 1)

	suite.Nil(detail.Items[0].ImageURL,
		"whitespace-only image URLs should normalize to nil so the frontend renders the typed-icon fallback")
}

// =============================================================================
// Group 16 (PSY-583): GetEntityCollections privacy filter
// =============================================================================
//
// The "In Collections" backlinks block is built from GetEntityCollections.
// Public collections are visible to everyone. Private collections are
// visible only to their creator — anonymous viewers and authenticated
// non-owners must NOT see them in the entity backlinks.
//
// The fixture seeds one public + one private collection by the same
// owner, both containing the same artist, and asserts what each viewer
// class sees.

// TestGetEntityCollections_AnonymousViewerSeesOnlyPublic verifies that
// an unauthenticated caller (viewerID == 0) sees public collections but
// NOT the owner's private collection containing the same entity.
func (suite *CollectionServiceIntegrationTestSuite) TestGetEntityCollections_AnonymousViewerSeesOnlyPublic() {
	owner := suite.createTestUser("BacklinkOwner")
	artist := suite.createTestArtist(fmt.Sprintf("Backlink Anon %d", time.Now().UnixNano()))

	pub := suite.createPublicCollection(owner, "Backlink Public")
	_, _, err := suite.collectionService.AddItem(pub.Slug, owner.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist,
		EntityID:   artist.ID,
	})
	suite.Require().NoError(err)

	priv := suite.createBasicCollection(owner, "Backlink Private")
	_, _, err = suite.collectionService.AddItem(priv.Slug, owner.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist,
		EntityID:   artist.ID,
	})
	suite.Require().NoError(err)

	resp, err := suite.collectionService.GetEntityCollections(
		communitym.CollectionEntityArtist, artist.ID, 0, 10,
	)
	suite.Require().NoError(err)
	suite.Require().Len(resp, 1, "anonymous viewer must see exactly the public collection")
	suite.Equal(pub.ID, resp[0].ID)
}

// TestGetEntityCollections_NonOwnerSeesOnlyPublic verifies that an
// authenticated viewer who is NOT the creator sees public collections
// but not the creator's private collection.
func (suite *CollectionServiceIntegrationTestSuite) TestGetEntityCollections_NonOwnerSeesOnlyPublic() {
	owner := suite.createTestUser("BacklinkOwnerNonOwnerCase")
	other := suite.createTestUser("BacklinkOtherViewer")
	artist := suite.createTestArtist(fmt.Sprintf("Backlink NonOwner %d", time.Now().UnixNano()))

	pub := suite.createPublicCollection(owner, "Backlink Public NonOwner Case")
	_, _, err := suite.collectionService.AddItem(pub.Slug, owner.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist,
		EntityID:   artist.ID,
	})
	suite.Require().NoError(err)

	priv := suite.createBasicCollection(owner, "Backlink Private NonOwner Case")
	_, _, err = suite.collectionService.AddItem(priv.Slug, owner.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist,
		EntityID:   artist.ID,
	})
	suite.Require().NoError(err)

	resp, err := suite.collectionService.GetEntityCollections(
		communitym.CollectionEntityArtist, artist.ID, other.ID, 10,
	)
	suite.Require().NoError(err)
	suite.Require().Len(resp, 1, "non-owner authenticated viewer must see only the public collection")
	suite.Equal(pub.ID, resp[0].ID)
}

// TestGetEntityCollections_OwnerSeesPublicAndOwnPrivate verifies that
// the creator sees their own private collections in the entity backlinks
// — the bug PSY-583 fixes. Public collections continue to appear too.
func (suite *CollectionServiceIntegrationTestSuite) TestGetEntityCollections_OwnerSeesPublicAndOwnPrivate() {
	owner := suite.createTestUser("BacklinkOwnerCase")
	artist := suite.createTestArtist(fmt.Sprintf("Backlink Owner %d", time.Now().UnixNano()))

	pub := suite.createPublicCollection(owner, "Backlink Public Owner Case")
	_, _, err := suite.collectionService.AddItem(pub.Slug, owner.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist,
		EntityID:   artist.ID,
	})
	suite.Require().NoError(err)

	priv := suite.createBasicCollection(owner, "Backlink Private Owner Case")
	_, _, err = suite.collectionService.AddItem(priv.Slug, owner.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist,
		EntityID:   artist.ID,
	})
	suite.Require().NoError(err)

	resp, err := suite.collectionService.GetEntityCollections(
		communitym.CollectionEntityArtist, artist.ID, owner.ID, 10,
	)
	suite.Require().NoError(err)
	suite.Require().Len(resp, 2, "owner must see both their public and private collections containing the entity")

	ids := map[uint]bool{resp[0].ID: true, resp[1].ID: true}
	suite.True(ids[pub.ID], "owner result set must include the public collection")
	suite.True(ids[priv.ID], "owner result set must include their own private collection (PSY-583)")
}

// TestGetEntityCollections_OtherUsersPrivateInvisible_ToOwner ensures
// the privacy filter is scoped to the viewer's OWN private collections —
// a viewer who happens to also own private collections does not gain
// visibility into a different user's private collections.
func (suite *CollectionServiceIntegrationTestSuite) TestGetEntityCollections_OtherUsersPrivateInvisible_ToOwner() {
	ownerA := suite.createTestUser("BacklinkOwnerA")
	ownerB := suite.createTestUser("BacklinkOwnerB")
	artist := suite.createTestArtist(fmt.Sprintf("Backlink Cross %d", time.Now().UnixNano()))

	// Owner A has a private collection containing the artist.
	privA := suite.createBasicCollection(ownerA, "A Private")
	_, _, err := suite.collectionService.AddItem(privA.Slug, ownerA.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist,
		EntityID:   artist.ID,
	})
	suite.Require().NoError(err)

	// Owner B has a private collection ALSO containing the artist.
	privB := suite.createBasicCollection(ownerB, "B Private")
	_, _, err = suite.collectionService.AddItem(privB.Slug, ownerB.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist,
		EntityID:   artist.ID,
	})
	suite.Require().NoError(err)

	// Owner A queries — should see only their own private, not B's.
	resp, err := suite.collectionService.GetEntityCollections(
		communitym.CollectionEntityArtist, artist.ID, ownerA.ID, 10,
	)
	suite.Require().NoError(err)
	suite.Require().Len(resp, 1, "owner A must see only their own private collection, not owner B's")
	suite.Equal(privA.ID, resp[0].ID)
}

// =============================================================================
// Group 17 (PSY-823): BulkAddItems — partial-success semantics
// =============================================================================

// TestBulkAddItems_Success commits a 3-item batch end-to-end: positions
// auto-increment, Added carries the resolved entity names + slugs, Errors
// is empty.
func (suite *CollectionServiceIntegrationTestSuite) TestBulkAddItems_Success() {
	user := suite.createTestUser("BulkAdder")
	coll := suite.createBasicCollection(user, "Bulk Test")
	a := suite.createTestArtist("Bulk A")
	b := suite.createTestArtist("Bulk B")
	c := suite.createTestArtist("Bulk C")

	notes := "rec one"
	resp, _, err := suite.collectionService.BulkAddItems(coll.Slug, user.ID, &contracts.BulkAddCollectionItemsRequest{
		Items: []contracts.AddCollectionItemRequest{
			{EntityType: communitym.CollectionEntityArtist, EntityID: a.ID, Notes: &notes},
			{EntityType: communitym.CollectionEntityArtist, EntityID: b.ID},
			{EntityType: communitym.CollectionEntityArtist, EntityID: c.ID},
		},
	})

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.Require().Len(resp.Added, 3)
	suite.Empty(resp.Errors)
	suite.Equal(0, resp.Added[0].Position)
	suite.Equal(1, resp.Added[1].Position)
	suite.Equal(2, resp.Added[2].Position)
	suite.Equal("Bulk A", resp.Added[0].EntityName)
	suite.Require().NotNil(resp.Added[0].Notes)
	suite.Equal("rec one", *resp.Added[0].Notes)
}

// TestBulkAddItems_PartialSuccess submits a mix of valid + invalid rows and
// verifies that valid rows commit while invalid rows surface in Errors keyed
// by their original index.
func (suite *CollectionServiceIntegrationTestSuite) TestBulkAddItems_PartialSuccess() {
	user := suite.createTestUser("PartialAdder")
	coll := suite.createBasicCollection(user, "Partial Test")
	a := suite.createTestArtist("Partial A")
	b := suite.createTestArtist("Partial B")

	resp, _, err := suite.collectionService.BulkAddItems(coll.Slug, user.ID, &contracts.BulkAddCollectionItemsRequest{
		Items: []contracts.AddCollectionItemRequest{
			{EntityType: communitym.CollectionEntityArtist, EntityID: a.ID}, // 0 — ok
			{EntityType: "", EntityID: 1},                                   // 1 — missing entity_type
			{EntityType: "unknown_thing", EntityID: 1},                      // 2 — unsupported entity_type
			{EntityType: communitym.CollectionEntityArtist, EntityID: 0},    // 3 — missing entity_id
			{EntityType: communitym.CollectionEntityArtist, EntityID: b.ID}, // 4 — ok
		},
	})

	suite.Require().NoError(err)
	suite.Require().Len(resp.Added, 2)
	suite.Require().Len(resp.Errors, 3)

	// Errors are keyed by the original input index so the UI can light up
	// the right per-row chip.
	indices := []int{resp.Errors[0].RowIndex, resp.Errors[1].RowIndex, resp.Errors[2].RowIndex}
	suite.ElementsMatch([]int{1, 2, 3}, indices)
	for _, e := range resp.Errors {
		suite.Equal(contracts.BulkAddItemErrorValidation, e.ErrorCode)
	}
}

// TestBulkAddItems_RejectsEmpty 400s on an empty input list — there's nothing
// for the caller to want from an empty submit.
func (suite *CollectionServiceIntegrationTestSuite) TestBulkAddItems_RejectsEmpty() {
	user := suite.createTestUser("EmptyBulkAdder")
	coll := suite.createBasicCollection(user, "Empty Test")

	_, _, err := suite.collectionService.BulkAddItems(coll.Slug, user.ID, &contracts.BulkAddCollectionItemsRequest{
		Items: []contracts.AddCollectionItemRequest{},
	})

	suite.Require().Error(err)
	var ce *apperrors.CollectionError
	suite.Require().ErrorAs(err, &ce)
	suite.Equal(apperrors.CodeCollectionInvalidRequest, ce.Code)
}

// TestBulkAddItems_RejectsOverCap rejects payloads above
// MaxBulkAddCollectionItems. We don't need to actually create that many
// entities — the cap is enforced before any DB lookup.
func (suite *CollectionServiceIntegrationTestSuite) TestBulkAddItems_RejectsOverCap() {
	user := suite.createTestUser("OverCapAdder")
	coll := suite.createBasicCollection(user, "Cap Test")

	items := make([]contracts.AddCollectionItemRequest, contracts.MaxBulkAddCollectionItems+1)
	for i := range items {
		items[i] = contracts.AddCollectionItemRequest{
			EntityType: communitym.CollectionEntityArtist,
			EntityID:   uint(i + 1),
		}
	}

	_, _, err := suite.collectionService.BulkAddItems(coll.Slug, user.ID, &contracts.BulkAddCollectionItemsRequest{
		Items: items,
	})

	suite.Require().Error(err)
	var ce *apperrors.CollectionError
	suite.Require().ErrorAs(err, &ce)
	suite.Equal(apperrors.CodeCollectionInvalidRequest, ce.Code)
}

// TestBulkAddItems_Forbidden — non-creator can't add to a private,
// non-collaborative collection (mirrors AddItem's permission gate).
func (suite *CollectionServiceIntegrationTestSuite) TestBulkAddItems_Forbidden() {
	owner := suite.createTestUser("OwnerBulk")
	stranger := suite.createTestUser("StrangerBulk")
	coll := suite.createPublicCollection(owner, "Locked Down")
	a := suite.createTestArtist("Forbidden A")

	_, _, err := suite.collectionService.BulkAddItems(coll.Slug, stranger.ID, &contracts.BulkAddCollectionItemsRequest{
		Items: []contracts.AddCollectionItemRequest{
			{EntityType: communitym.CollectionEntityArtist, EntityID: a.ID},
		},
	})

	suite.Require().Error(err)
	var ce *apperrors.CollectionError
	suite.Require().ErrorAs(err, &ce)
	suite.Equal(apperrors.CodeCollectionForbidden, ce.Code)
}

// TestBulkAddItems_DedupAgainstExisting — items already in the collection
// surface as DUPLICATE errors and do not roll back valid rows.
func (suite *CollectionServiceIntegrationTestSuite) TestBulkAddItems_DedupAgainstExisting() {
	user := suite.createTestUser("DedupAdder")
	coll := suite.createBasicCollection(user, "Dedup Test")
	a := suite.createTestArtist("Dedup A")
	b := suite.createTestArtist("Dedup B")

	// Pre-load A via single-add path.
	_, _, err := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityArtist,
		EntityID:   a.ID,
	})
	suite.Require().NoError(err)

	// Bulk-add tries A (duplicate) + B (new).
	resp, _, err := suite.collectionService.BulkAddItems(coll.Slug, user.ID, &contracts.BulkAddCollectionItemsRequest{
		Items: []contracts.AddCollectionItemRequest{
			{EntityType: communitym.CollectionEntityArtist, EntityID: a.ID},
			{EntityType: communitym.CollectionEntityArtist, EntityID: b.ID},
		},
	})

	suite.Require().NoError(err)
	suite.Require().Len(resp.Added, 1)
	suite.Require().Len(resp.Errors, 1)
	suite.Equal(0, resp.Errors[0].RowIndex)
	suite.Equal(contracts.BulkAddItemErrorDuplicate, resp.Errors[0].ErrorCode)
	suite.Equal(b.ID, resp.Added[0].EntityID)
}

// TestAddItem_RejectsUnsupportedEntityType — PSY-823 parity gate. Single-add
// now rejects typo'd entity_types the same way BulkAddItems does, so the
// polymorphic collection_items.entity_type column doesn't accumulate dead
// rows (no FK on entity_id) that resolve to "Unknown" on every read.
func (suite *CollectionServiceIntegrationTestSuite) TestAddItem_RejectsUnsupportedEntityType() {
	user := suite.createTestUser("UnknownTypeAdder")
	coll := suite.createBasicCollection(user, "Unknown Type Test")

	_, _, err := suite.collectionService.AddItem(coll.Slug, user.ID, &contracts.AddCollectionItemRequest{
		EntityType: "podcast",
		EntityID:   1,
	})

	suite.Require().Error(err)
	var ce *apperrors.CollectionError
	suite.Require().ErrorAs(err, &ce)
	suite.Equal(apperrors.CodeCollectionInvalidRequest, ce.Code)
}

// TestBulkAddItems_DedupWithinBatch — same (entity_type, entity_id) repeated
// in the same submit: first one commits, subsequent ones are DUPLICATE.
func (suite *CollectionServiceIntegrationTestSuite) TestBulkAddItems_DedupWithinBatch() {
	user := suite.createTestUser("BatchDedupAdder")
	coll := suite.createBasicCollection(user, "Batch Dedup")
	a := suite.createTestArtist("Batch A")

	resp, _, err := suite.collectionService.BulkAddItems(coll.Slug, user.ID, &contracts.BulkAddCollectionItemsRequest{
		Items: []contracts.AddCollectionItemRequest{
			{EntityType: communitym.CollectionEntityArtist, EntityID: a.ID},
			{EntityType: communitym.CollectionEntityArtist, EntityID: a.ID},
		},
	})

	suite.Require().NoError(err)
	suite.Require().Len(resp.Added, 1)
	suite.Require().Len(resp.Errors, 1)
	suite.Equal(1, resp.Errors[0].RowIndex)
	suite.Equal(contracts.BulkAddItemErrorDuplicate, resp.Errors[0].ErrorCode)
}

// =============================================================================
// Group 18 (PSY-823): ResolveCollectionItems — paste-URL preview helper
// =============================================================================

// TestResolveCollectionItems_HappyPath — artist + release entries by slug
// return resolved rows with the name + subtitle shape the AddItemsPicker
// preview row expects.
func (suite *CollectionServiceIntegrationTestSuite) TestResolveCollectionItems_HappyPath() {
	artistSlug := fmt.Sprintf("resolved-artist-%d", time.Now().UnixNano())
	city := "Compton"
	state := "CA"
	artist := &catalogm.Artist{
		Name:  "Resolved Artist",
		Slug:  &artistSlug,
		City:  &city,
		State: &state,
	}
	suite.Require().NoError(suite.db.Create(artist).Error)

	releaseSlug := fmt.Sprintf("resolved-release-%d", time.Now().UnixNano())
	year := 2015
	release := &catalogm.Release{
		Title:       "Resolved Release",
		Slug:        &releaseSlug,
		ReleaseType: catalogm.ReleaseTypeLP,
		ReleaseYear: &year,
	}
	suite.Require().NoError(suite.db.Create(release).Error)

	resp, err := suite.collectionService.ResolveCollectionItems(&contracts.ResolveCollectionItemsRequest{
		Entries: []contracts.ResolveCollectionItemEntry{
			{EntityType: communitym.CollectionEntityArtist, Slug: artistSlug},
			{EntityType: communitym.CollectionEntityRelease, Slug: releaseSlug},
		},
	})

	suite.Require().NoError(err)
	suite.Require().Len(resp.Resolved, 2)
	suite.Empty(resp.Unresolved)

	byType := map[string]contracts.ResolvedCollectionItem{}
	for _, r := range resp.Resolved {
		byType[r.EntityType] = r
	}
	artistResolved, ok := byType[communitym.CollectionEntityArtist]
	suite.Require().True(ok)
	suite.Equal(artist.ID, artistResolved.EntityID)
	suite.Equal("Resolved Artist", artistResolved.Name)
	suite.Require().NotNil(artistResolved.Subtitle)
	suite.Equal("Compton, CA", *artistResolved.Subtitle)

	releaseResolved, ok := byType[communitym.CollectionEntityRelease]
	suite.Require().True(ok)
	suite.Equal(release.ID, releaseResolved.EntityID)
	suite.Equal("Resolved Release", releaseResolved.Name)
	suite.Require().NotNil(releaseResolved.Subtitle)
	suite.Contains(*releaseResolved.Subtitle, "2015")
}

// TestResolveCollectionItems_MixedResolvedUnresolved — one real slug, one
// missing slug. The response partitions cleanly so the frontend can render
// matched vs unmatched chips off two separate buckets.
func (suite *CollectionServiceIntegrationTestSuite) TestResolveCollectionItems_MixedResolvedUnresolved() {
	artistSlug := fmt.Sprintf("partial-resolve-%d", time.Now().UnixNano())
	artist := &catalogm.Artist{Name: "Partial Artist", Slug: &artistSlug}
	suite.Require().NoError(suite.db.Create(artist).Error)

	missingSlug := fmt.Sprintf("does-not-exist-%d", time.Now().UnixNano())

	resp, err := suite.collectionService.ResolveCollectionItems(&contracts.ResolveCollectionItemsRequest{
		Entries: []contracts.ResolveCollectionItemEntry{
			{EntityType: communitym.CollectionEntityArtist, Slug: artistSlug},
			{EntityType: communitym.CollectionEntityArtist, Slug: missingSlug},
		},
	})

	suite.Require().NoError(err)
	suite.Require().Len(resp.Resolved, 1)
	suite.Require().Len(resp.Unresolved, 1)
	suite.Equal(artistSlug, resp.Resolved[0].Slug)
	suite.Equal(missingSlug, resp.Unresolved[0].Slug)
}

// TestResolveCollectionItems_UnsupportedEntityType — unknown entity_type
// values land in Unresolved instead of erroring, so the frontend's per-row
// chip handling stays uniform.
func (suite *CollectionServiceIntegrationTestSuite) TestResolveCollectionItems_UnsupportedEntityType() {
	resp, err := suite.collectionService.ResolveCollectionItems(&contracts.ResolveCollectionItemsRequest{
		Entries: []contracts.ResolveCollectionItemEntry{
			{EntityType: "podcast", Slug: "some-show"},
			{EntityType: "", Slug: "no-type"},
		},
	})

	suite.Require().NoError(err)
	suite.Empty(resp.Resolved)
	suite.Require().Len(resp.Unresolved, 2)
}

// =============================================================================
// PSY-1939: show visibility across the collection hydration sites
// =============================================================================

// createTestShowWithStatus creates a show carrying an explicit status.
//
// The status is always stated, never defaulted: the shows column defaults to
// 'approved', so a fixture that omits it silently produces the visible case and
// a gate test written that way would pass with the gate deleted.
func (suite *CollectionServiceIntegrationTestSuite) createTestShowWithStatus(title string, status catalogm.ShowStatus) *catalogm.Show {
	slug := fmt.Sprintf("%s-%d", strings.ToLower(strings.ReplaceAll(title, " ", "-")), time.Now().UnixNano())
	show := &catalogm.Show{
		Title:     title,
		Slug:      &slug,
		EventDate: time.Now().Add(21 * 24 * time.Hour),
		Status:    status,
	}
	suite.Require().NoError(suite.db.Create(show).Error)
	return show
}

// A show whose status is not approved is not published by ANY collection
// surface, and answers exactly as a show that does not exist: absent from the
// resolver's Resolved partition, absent from the item response, no graph node,
// and "Unknown" from the single-row resolver. What adding it and asking for the
// collections that hold it answer is in collection_show_visibility_test.go.
//
// The four hydration sites share one helper (scopeToVisibleShows), so they are
// pinned in one test: a regression that drops the helper from any one of them
// fails here, beside the approved control that must still resolve on every
// surface.
func (suite *CollectionServiceIntegrationTestSuite) TestCollectionShowHydration_GatedShowAnswersLikeMissing() {
	user := suite.createTestUser("ShowGateCurator")
	coll := suite.createPublicCollection(user, "Show Gate")

	approved := suite.createTestShowWithStatus("Approved Bill", catalogm.ShowStatusApproved)
	gated := suite.createTestShowWithStatus("Pending Bill", catalogm.ShowStatusPending)

	suite.addNonArtistItemToCollection(coll.ID, approved.ID, user.ID, communitym.CollectionEntityShow)
	suite.addNonArtistItemToCollection(coll.ID, gated.ID, user.ID, communitym.CollectionEntityShow)

	// Site 1: fillResolvedBySlug. A gated slug lands in Unresolved, the same
	// partition a slug matching no show at all lands in.
	resolveResp, err := suite.collectionService.ResolveCollectionItems(&contracts.ResolveCollectionItemsRequest{
		Entries: []contracts.ResolveCollectionItemEntry{
			{EntityType: communitym.CollectionEntityShow, Slug: *approved.Slug},
			{EntityType: communitym.CollectionEntityShow, Slug: *gated.Slug},
			{EntityType: communitym.CollectionEntityShow, Slug: "no-show-carries-this-slug"},
		},
	})
	suite.Require().NoError(err)
	suite.Require().Len(resolveResp.Resolved, 1, "only the approved show resolves by slug")
	suite.Equal(*approved.Slug, resolveResp.Resolved[0].Slug)
	unresolvedSlugs := []string{}
	for _, e := range resolveResp.Unresolved {
		unresolvedSlugs = append(unresolvedSlugs, e.Slug)
	}
	suite.ElementsMatch([]string{*gated.Slug, "no-show-carries-this-slug"}, unresolvedSlugs,
		"a gated slug and an unknown slug leave by the same door")

	// Site 2: batchResolveEntityNames, through the collection detail response.
	// The item is DROPPED, not emitted nameless. Withholding only the title
	// would still publish the gated show's ID, and a blank name beside a real id
	// positively marks it — "a show is here and you may not see it" — which is a
	// louder signal than the title was.
	detail, err := suite.collectionService.GetBySlug(coll.Slug, 0)
	suite.Require().NoError(err)
	byEntityID := map[uint]contracts.CollectionItemResponse{}
	for _, it := range detail.Items {
		byEntityID[it.EntityID] = it
	}
	suite.Require().Contains(byEntityID, approved.ID)
	suite.Equal("Approved Bill", byEntityID[approved.ID].EntityName)
	suite.NotContains(byEntityID, gated.ID,
		"a gated show's id must not reach a public collection at all")

	// Site 3: loadEntityDetailsForGraph. No node at all for the gated show.
	graph, err := suite.collectionService.GetCollectionGraph(coll.Slug, 0, nil)
	suite.Require().NoError(err)
	// Nodes are keyed by collection_item id, not entity id, so the show is
	// identified here by the name the node would publish.
	graphShowNames := []string{}
	for _, n := range graph.Nodes {
		if n.EntityType == communitym.CollectionEntityShow {
			graphShowNames = append(graphShowNames, n.Name)
		}
	}
	suite.ElementsMatch([]string{"Approved Bill"}, graphShowNames,
		"the graph names only the shows the public tier may see")

	// Site 4: resolveEntityNameAndSlug, through AddItem's response. The gated
	// show's submitter may add it, and its name is still the ("Unknown", "")
	// every unresolvable entity takes: the response is a collection item, on the
	// collection's public tier.
	submitter := suite.createTierUser("ShowGateSubmitter", "new_user")
	suite.Require().NoError(suite.db.Model(gated).Update("submitted_by", submitter.ID).Error)
	other := suite.createPublicCollection(submitter, "Show Gate Second")
	addedApproved, _, err := suite.collectionService.AddItem(other.Slug, submitter.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityShow,
		EntityID:   approved.ID,
	})
	suite.Require().NoError(err)
	suite.Equal("Approved Bill", addedApproved.EntityName)

	addedGated, _, err := suite.collectionService.AddItem(other.Slug, submitter.ID, &contracts.AddCollectionItemRequest{
		EntityType: communitym.CollectionEntityShow,
		EntityID:   gated.ID,
	})
	suite.Require().NoError(err)
	suite.Equal("Unknown", addedGated.EntityName)
	suite.Empty(addedGated.EntitySlug)
}

// Tags name a collection with no foreign key, so deleting one releases them.
func (suite *CollectionServiceIntegrationTestSuite) TestDeleteCollection_ReleasesItsTags() {
	user := suite.createTestUser("TagOwner")
	doomed := suite.createPublicCollection(user, "Doomed Tags")
	kept := suite.createPublicCollection(user, "Kept Tags")
	tag := &catalogm.Tag{Name: "delete-collection-tag", Slug: "delete-collection-tag", Category: "other", UsageCount: 2}
	suite.Require().NoError(suite.db.Create(tag).Error)
	for _, c := range []uint{doomed.ID, kept.ID} {
		suite.Require().NoError(suite.db.Create(&catalogm.EntityTag{
			TagID: tag.ID, EntityType: catalogm.TagEntityCollection, EntityID: c, AddedByUserID: &user.ID,
		}).Error)
		suite.Require().NoError(suite.db.Create(&catalogm.TagVote{
			TagID: tag.ID, EntityType: catalogm.TagEntityCollection, EntityID: c, UserID: user.ID, Vote: 1,
		}).Error)
	}

	_, err := suite.collectionService.DeleteCollection(doomed.Slug, user.ID, false)
	suite.Require().NoError(err)

	var tagged, voted []uint
	suite.Require().NoError(suite.db.Model(&catalogm.EntityTag{}).Where("tag_id = ?", tag.ID).Pluck("entity_id", &tagged).Error)
	suite.Require().NoError(suite.db.Model(&catalogm.TagVote{}).Where("tag_id = ?", tag.ID).Pluck("entity_id", &voted).Error)
	suite.Equal([]uint{kept.ID}, tagged)
	suite.Equal([]uint{kept.ID}, voted)
	suite.Require().NoError(suite.db.First(tag, tag.ID).Error)
	suite.Equal(1, tag.UsageCount)
}

// The id of whoever added an item is withheld while their account is closed.
func (suite *CollectionServiceIntegrationTestSuite) TestItems_WithholdTheIDOfAClosedAdder() {
	creator := suite.createTestUser("ItemOwner")
	adder := suite.createTestUser("ItemAdder")
	coll := suite.createPublicCollection(creator, "Closed Adder")
	artist := suite.createTestArtist("Closed Adder Artist")
	suite.Require().NoError(suite.db.Create(&communitym.CollectionItem{
		CollectionID: coll.ID, EntityType: communitym.CollectionEntityArtist, EntityID: artist.ID, AddedByUserID: &adder.ID,
	}).Error)
	addedBy := func() *uint {
		got, err := suite.collectionService.GetBySlug(coll.Slug, 0)
		suite.Require().NoError(err)
		suite.Require().Len(got.Items, 1)
		return got.Items[0].AddedByUserID
	}

	suite.Equal(&adder.ID, addedBy())
	testutil.SoftDeleteAccount(suite.T(), suite.db, adder.ID)
	suite.Nil(addedBy())
	testutil.ReopenAccount(suite.T(), suite.db, adder.ID)
	suite.Equal(&adder.ID, addedBy())
}
