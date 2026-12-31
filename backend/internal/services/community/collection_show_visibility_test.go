package community

import (
	"fmt"
	"time"

	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
	"psychic-homily-backend/internal/services/contracts"
)

// The collection page leaves out a show the public may not see. Every count,
// filter, search and graph over the same items must agree with it, for every
// viewer, the owner and admins included.

var hiddenShowStatuses = []catalogm.ShowStatus{
	catalogm.ShowStatusPending,
	catalogm.ShowStatusPrivate,
	catalogm.ShowStatusRejected,
}

const (
	visibleShowNote = "openly told anecdote"
	hiddenShowNote  = "whispered anecdote"
)

// addShowItem adds a show with a note, dated now so it is new to a subscriber
// whose cursor lies in the past.
func (suite *CollectionServiceIntegrationTestSuite) addShowItem(collectionID, showID, adderID uint, note string) {
	suite.Require().NoError(suite.db.Create(&communitym.CollectionItem{
		CollectionID:  collectionID,
		EntityType:    communitym.CollectionEntityShow,
		EntityID:      showID,
		AddedByUserID: &adderID,
		Notes:         &note,
	}).Error)
}

type hiddenShowCollection struct {
	*contracts.CollectionDetailResponse
	owner      *authm.User
	subscriber *authm.User
}

// createCollectionWithHiddenShows seeds a public collection the owner filled
// with one approved show and one artist, and a second person with one show of
// every hidden status. The artist shares its id with a hidden show, so a rule
// that read the id without the type would drop it.
func (suite *CollectionServiceIntegrationTestSuite) createCollectionWithHiddenShows() hiddenShowCollection {
	owner := suite.createTestUserWithUsername("HiddenOwner", fmt.Sprintf("hidden-owner-%d", time.Now().UnixNano()))
	helper := suite.createTestUser("HiddenHelper")
	subscriber := suite.createTestUser("HiddenSubscriber")
	coll := suite.createPublicCollection(owner, "Mixed Visibility")

	approved := suite.createTestShowWithStatus("Seen Bill", catalogm.ShowStatusApproved)
	suite.addShowItem(coll.ID, approved.ID, owner.ID, visibleShowNote)

	const sharedID = uint(7_000_001)
	suite.Require().NoError(suite.db.Create(&catalogm.Artist{ID: sharedID, Name: "Shares A Number"}).Error)
	suite.addArtistItemToCollection(coll.ID, sharedID, owner.ID)
	for i, status := range hiddenShowStatuses {
		show := &catalogm.Show{
			ID: sharedID + uint(i), Title: "Unseen Bill", EventDate: time.Now().UTC(), Status: status,
		}
		suite.Require().NoError(suite.db.Create(show).Error)
		suite.addShowItem(coll.ID, show.ID, helper.ID, hiddenShowNote)
	}

	stale := time.Now().Add(-time.Hour)
	suite.Require().NoError(suite.db.Create(&communitym.CollectionSubscriber{
		CollectionID: coll.ID, UserID: subscriber.ID, LastVisitedAt: &stale,
	}).Error)

	return hiddenShowCollection{CollectionDetailResponse: coll, owner: owner, subscriber: subscriber}
}

func (suite *CollectionServiceIntegrationTestSuite) TestCounts_MatchThePageWhenAShowIsHidden() {
	coll := suite.createCollectionWithHiddenShows()
	svc := suite.collectionService
	wantTypes := map[string]int{communitym.CollectionEntityShow: 1, communitym.CollectionEntityArtist: 1}

	for name, viewerID := range map[string]uint{"anonymous": 0, "owner": coll.owner.ID} {
		page, err := svc.GetBySlug(coll.Slug, viewerID)
		suite.Require().NoError(err)
		suite.Len(page.Items, 2, name)
		suite.Equal(2, page.ItemCount, name)
		suite.Equal(1, page.ContributorCount, "%s: only the owner added something the page shows", name)

		stats, err := svc.GetStats(coll.Slug, viewerID)
		suite.Require().NoError(err)
		suite.Equal(page.ItemCount, stats.ItemCount, name)
		suite.Equal(page.ContributorCount, stats.ContributorCount, name)
		suite.Equal(wantTypes, stats.EntityTypeCounts, name)
	}

	publicRows, _, err := svc.ListCollections(contracts.CollectionFilters{PublicOnly: true}, 20, 0)
	suite.Require().NoError(err)
	ownRows, _, err := svc.GetUserCollections(coll.owner.ID, "", 20, 0)
	suite.Require().NoError(err)
	profileRows, _, err := svc.GetUserPublicCollections(coll.owner.ID, 20, 0)
	suite.Require().NoError(err)
	entityRows, err := svc.GetEntityCollections(communitym.CollectionEntityArtist, 7_000_001, 0, 10)
	suite.Require().NoError(err)
	subscriberRows, _, err := svc.GetUserCollections(coll.subscriber.ID, "", 20, 0)
	suite.Require().NoError(err)
	for name, rows := range map[string][]*contracts.CollectionListResponse{
		"browse": publicRows, "own": ownRows, "profile": profileRows, "entity": entityRows, "subscribed": subscriberRows,
	} {
		suite.Require().Len(rows, 1, name)
		suite.Equal(2, rows[0].ItemCount, name)
		suite.Equal(1, rows[0].ContributorCount, name)
		suite.Equal(wantTypes, rows[0].EntityTypeCounts, name)
	}
	suite.Equal(2, subscriberRows[0].NewSinceLastVisit)
}

// A show that is approved again counts again: nothing is stored.
func (suite *CollectionServiceIntegrationTestSuite) TestCounts_FollowTheShowsCurrentStatus() {
	coll := suite.createCollectionWithHiddenShows()
	suite.Require().NoError(suite.db.Model(&catalogm.Show{}).
		Where("title = ?", "Unseen Bill").Update("status", catalogm.ShowStatusApproved).Error)

	stats, err := suite.collectionService.GetStats(coll.Slug, 0)
	suite.Require().NoError(err)
	suite.Equal(5, stats.ItemCount)
	suite.Equal(4, stats.EntityTypeCounts[communitym.CollectionEntityShow])
	suite.Equal(2, stats.ContributorCount)
}

func (suite *CollectionServiceIntegrationTestSuite) TestSearch_IgnoresNotesOnHiddenShows() {
	coll := suite.createCollectionWithHiddenShows()
	svc := suite.collectionService

	for note, want := range map[string]int{visibleShowNote: 1, hiddenShowNote: 0} {
		rows, total, err := svc.ListCollections(contracts.CollectionFilters{PublicOnly: true, Search: note}, 20, 0)
		suite.Require().NoError(err)
		suite.Len(rows, want, "browse: %s", note)
		suite.EqualValues(want, total, "browse: %s", note)

		rows, total, err = svc.GetUserCollections(coll.owner.ID, note, 20, 0)
		suite.Require().NoError(err)
		suite.Len(rows, want, "own: %s", note)
		suite.EqualValues(want, total, "own: %s", note)
	}
}

func (suite *CollectionServiceIntegrationTestSuite) TestEntityTypeFilter_IgnoresHiddenShows() {
	owner := suite.createTestUser("FilterOwner")
	onlyHidden := suite.createPublicCollection(owner, "Only Hidden")
	withVisible := suite.createPublicCollection(owner, "With Visible")
	hidden := suite.createTestShowWithStatus("Filter Hidden", catalogm.ShowStatusPrivate)
	visible := suite.createTestShowWithStatus("Filter Visible", catalogm.ShowStatusApproved)
	suite.addShowItem(onlyHidden.ID, hidden.ID, owner.ID, hiddenShowNote)
	suite.addShowItem(withVisible.ID, visible.ID, owner.ID, visibleShowNote)

	rows, total, err := suite.collectionService.ListCollections(
		contracts.CollectionFilters{EntityType: communitym.CollectionEntityShow}, 20, 0)
	suite.Require().NoError(err)
	suite.EqualValues(1, total)
	suite.Require().Len(rows, 1)
	suite.Equal(withVisible.ID, rows[0].ID)
}

// An artist is linked to a venue only through a show everyone may see, and the
// graph's totals do not report that something was left out.
func (suite *CollectionServiceIntegrationTestSuite) TestGetCollectionGraph_IgnoresHiddenShows() {
	owner := suite.createTestUser("GraphOwner")
	coll := suite.createPublicCollection(owner, "Graph Hidden")
	venue := suite.createTestVenueForCollection("Graph Venue")
	suite.addNonArtistItemToCollection(coll.ID, venue.ID, owner.ID, communitym.CollectionEntityVenue)

	played := func(status catalogm.ShowStatus) *catalogm.Artist {
		artist := suite.createTestArtist(fmt.Sprintf("Graph Artist %s", status))
		show := suite.createTestShowWithStatus(fmt.Sprintf("Graph Bill %s", status), status)
		suite.Require().NoError(suite.db.Create(&catalogm.ShowArtist{ShowID: show.ID, ArtistID: artist.ID}).Error)
		suite.Require().NoError(suite.db.Create(&catalogm.ShowVenue{ShowID: show.ID, VenueID: venue.ID}).Error)
		suite.addArtistItemToCollection(coll.ID, artist.ID, owner.ID)
		suite.addShowItem(coll.ID, show.ID, owner.ID, "")
		return artist
	}
	approvedArtist := played(catalogm.ShowStatusApproved)
	for _, status := range hiddenShowStatuses {
		played(status)
	}

	for name, viewerID := range map[string]uint{"anonymous": 0, "owner": owner.ID} {
		graph, err := suite.collectionService.GetCollectionGraph(coll.Slug, viewerID, nil)
		suite.Require().NoError(err)

		names := map[uint]string{}
		upcoming := map[string]int{}
		for _, n := range graph.Nodes {
			names[n.ID] = n.Name
			if n.UpcomingShowCount > 0 {
				upcoming[n.Name] = n.UpcomingShowCount
			}
		}
		suite.Equal(map[string]int{approvedArtist.Name: 1}, upcoming, name)
		playedAt := []string{}
		for _, l := range graph.Links {
			if l.Type == CollectionEdgePlayedAt {
				playedAt = append(playedAt, names[l.SourceID])
			}
		}
		suite.Equal([]string{approvedArtist.Name}, playedAt, name)

		// Four artists, the venue and the one visible show.
		suite.Len(graph.Nodes, 6, name)
		suite.Equal(6, graph.Collection.NodeTotal, name)
		suite.False(graph.Collection.NodesTruncated, name)
	}
}

// A hidden show takes none of the places the graph build allows, so the last
// visible item that fits keeps its edge.
func (suite *CollectionServiceIntegrationTestSuite) TestGetCollectionGraph_HiddenShowTakesNoBuildSlot() {
	owner := suite.createTestUser("SlotOwner")
	coll := suite.createPublicCollection(owner, "Full Build")

	hidden := suite.createTestShowWithStatus("Unseen Bill", catalogm.ShowStatusPending)
	artists := make([]catalogm.Artist, collectionGraphBuildMaxItems)
	for i := range artists {
		artists[i] = catalogm.Artist{Name: fmt.Sprintf("Slot Artist %04d", i)}
	}
	suite.Require().NoError(suite.db.Create(&artists).Error)

	items := []communitym.CollectionItem{{
		CollectionID:  coll.ID,
		EntityType:    communitym.CollectionEntityShow,
		EntityID:      hidden.ID,
		AddedByUserID: &owner.ID,
		Position:      0,
	}}
	for i, artist := range artists {
		items = append(items, communitym.CollectionItem{
			CollectionID:  coll.ID,
			EntityType:    communitym.CollectionEntityArtist,
			EntityID:      artist.ID,
			AddedByUserID: &owner.ID,
			Position:      i + 1,
		})
	}
	suite.Require().NoError(suite.db.Create(&items).Error)
	suite.seedArtistRelationship(&artists[0], &artists[len(artists)-1], catalogm.RelationshipTypeSharedBills, 5.0)

	graph, err := suite.collectionService.GetCollectionGraph(coll.Slug, owner.ID, nil)
	suite.Require().NoError(err)
	suite.Equal(collectionGraphBuildMaxItems, graph.Collection.NodeTotal)
	suite.Equal(1, graph.Collection.EdgeCount)
}

// A copy holds the items the source's page shows and no others, whoever makes
// it. The rows are read from the table, because the copy's page would leave a
// hidden show out even if it had been copied.
func (suite *CollectionServiceIntegrationTestSuite) TestCloneCollection_LeavesOutHiddenShows() {
	coll := suite.createCollectionWithHiddenShows()

	for name, clonerID := range map[string]uint{
		"stranger": suite.createTierUser("CopyStranger", "new_user").ID,
		"owner":    coll.owner.ID,
		"admin":    suite.createTestUser("CopyAdmin").ID,
	} {
		clone, err := suite.collectionService.CloneCollection(coll.Slug, clonerID)
		suite.Require().NoError(err, name)
		suite.Equal(2, clone.ItemCount, name)
		suite.Len(clone.Items, 2, name)

		var stored []communitym.CollectionItem
		suite.Require().NoError(suite.db.Where("collection_id = ?", clone.ID).Find(&stored).Error)
		suite.Require().Len(stored, 2, name)
		for _, item := range stored {
			if item.Notes != nil {
				suite.Equal(visibleShowNote, *item.Notes, name)
			}
		}
	}
}

// hiddenShowMembership is one public collection holding a hidden show, seen by
// four callers who all may add to it and all subscribe to it.
type hiddenShowMembership struct {
	coll       *contracts.CollectionDetailResponse
	showID     uint
	itemID     uint
	owner      *authm.User
	submitter  *authm.User
	admin      *authm.User
	subscriber *authm.User
}

// missingShowID is an id no test show carries.
const missingShowID = uint(8_999_999)

func (suite *CollectionServiceIntegrationTestSuite) createHiddenShowMembership(status catalogm.ShowStatus) hiddenShowMembership {
	m := hiddenShowMembership{
		owner:      suite.createTierUser("MemberOwner", "new_user"),
		submitter:  suite.createTierUser("MemberSubmitter", "new_user"),
		admin:      suite.createTestUser("MemberAdmin"),
		subscriber: suite.createTierUser("MemberSubscriber", "new_user"),
	}
	m.coll = suite.createPublicCollection(m.owner, fmt.Sprintf("Membership %s", status))
	show := suite.createTestShowWithStatus(fmt.Sprintf("Member Bill %s", status), status)
	suite.Require().NoError(suite.db.Model(show).Update("submitted_by", m.submitter.ID).Error)
	m.showID = show.ID
	suite.Require().NoError(suite.db.Model(&communitym.Collection{}).
		Where("id = ?", m.coll.ID).Update("collaborative", true).Error)
	suite.addShowItem(m.coll.ID, show.ID, m.submitter.ID, hiddenShowNote)
	var item communitym.CollectionItem
	suite.Require().NoError(suite.db.Where("collection_id = ?", m.coll.ID).First(&item).Error)
	m.itemID = item.ID
	for _, u := range []*authm.User{m.submitter, m.admin, m.subscriber} {
		suite.Require().NoError(suite.collectionService.Subscribe(m.coll.Slug, u.ID))
	}
	return m
}

func (suite *CollectionServiceIntegrationTestSuite) bulkAddShows(slug string, userID uint, showIDs ...uint) *contracts.BulkAddCollectionItemsResponse {
	req := &contracts.BulkAddCollectionItemsRequest{}
	for _, id := range showIDs {
		req.Items = append(req.Items, contracts.AddCollectionItemRequest{
			EntityType: communitym.CollectionEntityShow, EntityID: id,
		})
	}
	resp, _, err := suite.collectionService.BulkAddItems(slug, userID, req)
	suite.Require().NoError(err)
	return resp
}

// Adding a show and asking which collections hold it say the same about a show
// the caller may not see as about one that does not exist, whether or not the
// collection holds it.
func (suite *CollectionServiceIntegrationTestSuite) TestMembershipAnswers_HiddenShowAnswersLikeMissing() {
	svc := suite.collectionService
	for _, status := range hiddenShowStatuses {
		m := suite.createHiddenShowMembership(status)
		absent := suite.createTestShowWithStatus(fmt.Sprintf("Absent Bill %s", status), status)

		for name, callerID := range map[string]uint{"owner": m.owner.ID, "subscriber": m.subscriber.ID} {
			label := fmt.Sprintf("%s, %s", status, name)
			add := func(showID uint) error {
				_, _, err := svc.AddItem(m.coll.Slug, callerID, &contracts.AddCollectionItemRequest{
					EntityType: communitym.CollectionEntityShow, EntityID: showID,
				})
				return err
			}
			missingErr := add(missingShowID)
			suite.Require().Error(missingErr, label)
			suite.Equal(missingErr, add(m.showID), "held: %s", label)
			suite.Equal(missingErr, add(absent.ID), "not held: %s", label)

			bulk := suite.bulkAddShows(m.coll.Slug, callerID, missingShowID, m.showID, absent.ID, m.showID)
			suite.Empty(bulk.Added, label)
			suite.Require().Len(bulk.Errors, 4, label)
			for i, rowErr := range bulk.Errors {
				want := bulk.Errors[0]
				want.RowIndex = i
				suite.Equal(want, rowErr, label)
			}
			suite.Equal(contracts.BulkAddItemErrorValidation, bulk.Errors[0].ErrorCode, label)

			held, err := svc.GetUserCollectionsContainingEntity(callerID, communitym.CollectionEntityShow, m.showID)
			suite.Require().NoError(err)
			missing, err := svc.GetUserCollectionsContainingEntity(callerID, communitym.CollectionEntityShow, missingShowID)
			suite.Require().NoError(err)
			suite.Equal(missing, held, label)
		}

		var count int64
		suite.Require().NoError(suite.db.Model(&communitym.CollectionItem{}).
			Where("collection_id = ?", m.coll.ID).Count(&count).Error)
		suite.EqualValues(1, count, "nothing was added: %s", status)
	}
}

// A caller who may see the show, its submitter or an admin, keeps every answer:
// the duplicate, the membership, and adding it to another collection.
func (suite *CollectionServiceIntegrationTestSuite) TestMembershipAnswers_KeptForWhoeverMaySeeTheShow() {
	svc := suite.collectionService
	for _, status := range append([]catalogm.ShowStatus{catalogm.ShowStatusApproved}, hiddenShowStatuses...) {
		m := suite.createHiddenShowMembership(status)

		for name, caller := range map[string]*authm.User{"submitter": m.submitter, "admin": m.admin} {
			label := fmt.Sprintf("%s, %s", status, name)
			req := &contracts.AddCollectionItemRequest{EntityType: communitym.CollectionEntityShow, EntityID: m.showID}

			_, _, err := svc.AddItem(m.coll.Slug, caller.ID, req)
			var collErr *apperrors.CollectionError
			suite.Require().ErrorAs(err, &collErr, label)
			suite.Equal(apperrors.CodeCollectionItemExists, collErr.Code, label)

			bulk := suite.bulkAddShows(m.coll.Slug, caller.ID, m.showID)
			suite.Require().Len(bulk.Errors, 1, label)
			suite.Equal(contracts.BulkAddItemErrorDuplicate, bulk.Errors[0].ErrorCode, label)

			held, err := svc.GetUserCollectionsContainingEntity(caller.ID, communitym.CollectionEntityShow, m.showID)
			suite.Require().NoError(err)
			suite.Equal([]contracts.ContainingCollectionItem{{CollectionID: m.coll.ID, ItemID: m.itemID}}, held, label)

			single := suite.createPublicCollection(caller, fmt.Sprintf("Single %s %s", status, name))
			item, _, err := svc.AddItem(single.Slug, caller.ID, req)
			suite.Require().NoError(err, label)
			suite.Equal(m.showID, item.EntityID, label)

			batch := suite.createPublicCollection(caller, fmt.Sprintf("Batch %s %s", status, name))
			suite.Empty(suite.bulkAddShows(batch.Slug, caller.ID, m.showID).Errors, label)
			var stored int64
			suite.Require().NoError(suite.db.Model(&communitym.CollectionItem{}).
				Where("collection_id = ? AND entity_type = ? AND entity_id = ?",
					batch.ID, communitym.CollectionEntityShow, m.showID).
				Count(&stored).Error)
			suite.EqualValues(1, stored, label)
		}
	}
}

// An item whose show the caller may not see answers as an item that does not
// exist, so its show id and note are not handed back. Removing it stays open to
// whoever may remove items.
func (suite *CollectionServiceIntegrationTestSuite) TestItemWrites_HiddenShowAnswersLikeMissing() {
	svc := suite.collectionService
	m := suite.createHiddenShowMembership(catalogm.ShowStatusPrivate)
	note := "rewritten"
	update := &contracts.UpdateCollectionItemRequest{Notes: &note}

	for name, callerID := range map[string]uint{"owner": m.owner.ID, "subscriber": m.subscriber.ID} {
		_, _, err := svc.UpdateItem(m.coll.Slug, m.itemID, callerID, false, update)
		suite.Equal(apperrors.ErrCollectionItemNotFound(m.itemID), err, name)
	}
	_, err := svc.RemoveItem(m.coll.Slug, m.itemID, m.subscriber.ID, false)
	suite.Equal(apperrors.ErrCollectionItemNotFound(m.itemID), err)

	var stored communitym.CollectionItem
	suite.Require().NoError(suite.db.First(&stored, m.itemID).Error)
	suite.Equal(hiddenShowNote, *stored.Notes)

	for name, caller := range map[string]*authm.User{"submitter": m.submitter, "admin": m.admin} {
		item, _, err := svc.UpdateItem(m.coll.Slug, m.itemID, caller.ID, name == "admin", update)
		suite.Require().NoError(err, name)
		suite.Equal(note, *item.Notes, name)
	}

	_, err = svc.RemoveItem(m.coll.Slug, m.itemID, m.owner.ID, false)
	suite.Require().NoError(err)
}
