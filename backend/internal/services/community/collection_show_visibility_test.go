package community

import (
	"fmt"
	"time"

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
