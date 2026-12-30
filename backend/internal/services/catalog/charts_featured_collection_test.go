package catalog

// PSY-1500: public reads over collection_feature_runs — the Broadsheet live
// pick (most recently featured among open runs) and the paginated archive
// (open + closed, newest-first, with featured_at_estimated on the wire).
// Methods hang off ChartsServiceIntegrationTestSuite (charts_service_test.go).

import (
	"time"

	catalogm "psychic-homily-backend/internal/models/catalog"
	communitym "psychic-homily-backend/internal/models/community"
)

func (suite *ChartsServiceIntegrationTestSuite) createCollection(creatorID uint, title, slug string) *communitym.Collection {
	c := &communitym.Collection{
		Title:     title,
		Slug:      slug,
		CreatorID: creatorID,
		IsPublic:  true,
	}
	suite.Require().NoError(suite.db.Create(c).Error)
	return c
}

// insertRun writes a feature run directly so tests control featured_at ordering
// and the open/closed shape without depending on the write-side service.
func (suite *ChartsServiceIntegrationTestSuite) insertRun(collectionID uint, featuredAt time.Time, unfeaturedAt *time.Time, estimated bool) *communitym.CollectionFeatureRun {
	run := &communitym.CollectionFeatureRun{
		CollectionID:        collectionID,
		FeaturedAt:          featuredAt,
		UnfeaturedAt:        unfeaturedAt,
		FeaturedAtEstimated: estimated,
	}
	suite.Require().NoError(suite.db.Create(run).Error)
	return run
}

// subscribe adds a distinct subscriber to a collection so subscriber_count
// enrichment on the featured-run reads is exercised.
func (suite *ChartsServiceIntegrationTestSuite) subscribe(collectionID, userID uint) {
	suite.Require().NoError(suite.db.Create(&communitym.CollectionSubscriber{
		CollectionID: collectionID,
		UserID:       userID,
	}).Error)
}

// item_count matches the collection page, which leaves out a hidden show, on
// the live card and in the archive.
func (suite *ChartsServiceIntegrationTestSuite) TestFeaturedReads_ItemCountCountsVisibleItemsOnly() {
	user := suite.createUser("featcount@test.com")
	c := suite.createCollection(user.ID, "Mixed Pick", "mixed-pick")
	for i, status := range []catalogm.ShowStatus{
		catalogm.ShowStatusApproved,
		catalogm.ShowStatusPending,
		catalogm.ShowStatusRejected,
		catalogm.ShowStatusPrivate,
	} {
		show := &catalogm.Show{Title: string(status), EventDate: time.Now().UTC(), Status: status}
		suite.Require().NoError(suite.db.Create(show).Error)
		suite.Require().NoError(suite.db.Create(&communitym.CollectionItem{
			CollectionID:  c.ID,
			EntityType:    communitym.CollectionEntityShow,
			EntityID:      show.ID,
			Position:      i,
			AddedByUserID: &user.ID,
		}).Error)
	}
	suite.insertRun(c.ID, time.Now().UTC().Add(-time.Hour), nil, false)

	pick, err := suite.chartsService.GetFeaturedCollection()
	suite.Require().NoError(err)
	suite.Require().NotNil(pick)
	suite.Equal(1, pick.ItemCount)

	// A second collection gives offset something to skip, so the page is right
	// only if the item rule's arguments come before limit and offset.
	later := suite.createCollection(user.ID, "Later Pick", "later-pick")
	suite.insertRun(later.ID, time.Now().UTC(), nil, false)
	history, _, err := suite.chartsService.GetFeaturedCollectionHistory(1, 1)
	suite.Require().NoError(err)
	suite.Require().Len(history, 1)
	suite.Equal(c.ID, history[0].CollectionID)
	suite.Equal(1, history[0].ItemCount)
}

// Live pick = the open run with the newest featured_at, even when several
// collections are featured at once (PSY-1411's "most recently featured" lock).
func (suite *ChartsServiceIntegrationTestSuite) TestGetFeaturedCollection_ReturnsMostRecentlyFeaturedOpenRun() {
	user := suite.createUser("featpick@test.com")
	older := suite.createCollection(user.ID, "Older Pick", "older-pick")
	newer := suite.createCollection(user.ID, "Newer Pick", "newer-pick")

	now := time.Now().UTC()
	suite.insertRun(older.ID, now.Add(-72*time.Hour), nil, false)
	suite.insertRun(newer.ID, now.Add(-1*time.Hour), nil, false)
	// Two distinct subscribers on the winning pick so subscriber_count is
	// enriched (and not just defaulted to zero).
	sub1 := suite.createUser("featpick-sub1@test.com")
	sub2 := suite.createUser("featpick-sub2@test.com")
	suite.subscribe(newer.ID, sub1.ID)
	suite.subscribe(newer.ID, sub2.ID)
	// A closed run that is newer than both must NOT win the LIVE pick.
	closedNewer := suite.createCollection(user.ID, "Closed Newer", "closed-newer")
	suite.insertRun(closedNewer.ID, now, featTimePtr(now.Add(30*time.Minute)), false)

	pick, err := suite.chartsService.GetFeaturedCollection()
	suite.Require().NoError(err)
	suite.Require().NotNil(pick)
	suite.Equal(newer.ID, pick.CollectionID)
	suite.Equal("Newer Pick", pick.Title)
	suite.Nil(pick.UnfeaturedAt)
	suite.Equal(2, pick.SubscriberCount)
}

// Nothing featured → nil, not an error (the FE renders no card).
func (suite *ChartsServiceIntegrationTestSuite) TestGetFeaturedCollection_NilWhenNothingOpen() {
	user := suite.createUser("nofeat@test.com")
	coll := suite.createCollection(user.ID, "Once Featured", "once-featured")
	// Only a CLOSED run exists.
	suite.insertRun(coll.ID, time.Now().Add(-10*time.Hour).UTC(), featTimePtr(time.Now().Add(-5*time.Hour).UTC()), false)

	pick, err := suite.chartsService.GetFeaturedCollection()
	suite.Require().NoError(err)
	suite.Nil(pick)
}

// Archive returns open + closed runs newest-first, paginated, with
// featured_at_estimated surfaced on the wire and item counts enriched.
func (suite *ChartsServiceIntegrationTestSuite) TestGetFeaturedCollectionHistory_NewestFirstPaginatedWithEstimated() {
	user := suite.createUser("archive@test.com")
	c1 := suite.createCollection(user.ID, "Run One", "run-one")
	c2 := suite.createCollection(user.ID, "Run Two", "run-two")
	c3 := suite.createCollection(user.ID, "Run Three", "run-three")

	// Give c3 two items so item_count enrichment is exercised.
	suite.Require().NoError(suite.db.Create(&communitym.CollectionItem{CollectionID: c3.ID, EntityType: communitym.CollectionEntityArtist, EntityID: 1, AddedByUserID: &user.ID}).Error)
	suite.Require().NoError(suite.db.Create(&communitym.CollectionItem{CollectionID: c3.ID, EntityType: communitym.CollectionEntityArtist, EntityID: 2, AddedByUserID: &user.ID}).Error)

	now := time.Now().UTC()
	suite.insertRun(c1.ID, now.Add(-100*time.Hour), featTimePtr(now.Add(-90*time.Hour)), true) // oldest, closed, estimated
	suite.insertRun(c2.ID, now.Add(-50*time.Hour), featTimePtr(now.Add(-40*time.Hour)), false) // middle, closed
	suite.insertRun(c3.ID, now.Add(-1*time.Hour), nil, false)                                  // newest, open

	// Page 1 (limit 2): newest two, newest-first.
	page1, total, err := suite.chartsService.GetFeaturedCollectionHistory(2, 0)
	suite.Require().NoError(err)
	suite.Equal(3, total)
	suite.Require().Len(page1, 2)
	suite.Equal(c3.ID, page1[0].CollectionID)
	suite.Nil(page1[0].UnfeaturedAt)
	suite.Equal(2, page1[0].ItemCount)
	suite.Equal(c2.ID, page1[1].CollectionID)
	suite.Require().NotNil(page1[1].UnfeaturedAt)

	// Page 2 (offset 2): the oldest, estimated run.
	page2, total2, err := suite.chartsService.GetFeaturedCollectionHistory(2, 2)
	suite.Require().NoError(err)
	suite.Equal(3, total2)
	suite.Require().Len(page2, 1)
	suite.Equal(c1.ID, page2[0].CollectionID)
	suite.True(page2[0].FeaturedAtEstimated)
}

// The ledger is the closed runs without the archive's newest run, with a total
// of its own, whether or not that newest run is still open.
func (suite *ChartsServiceIntegrationTestSuite) TestGetPreviousFeaturedCollections() {
	user := suite.createUser("ledger@test.com")
	now := time.Now().UTC()
	closed := func(slug string, hoursAgo int) uint {
		c := suite.createCollection(user.ID, slug, slug)
		suite.insertRun(c.ID, now.Add(-time.Duration(hoursAgo)*time.Hour), featTimePtr(now.Add(-time.Duration(hoursAgo-1)*time.Hour)), false)
		return c.ID
	}
	oldest := closed("ledger-oldest", 100)
	middle := closed("ledger-middle", 50)
	newest := closed("ledger-newest", 20)

	runs, total, err := suite.chartsService.GetPreviousFeaturedCollections(50, 0)
	suite.Require().NoError(err)
	suite.Equal(2, total, "the newest closed run is the lead card, not a ledger row")
	suite.Require().Len(runs, 2)
	suite.Equal(middle, runs[0].CollectionID)
	suite.Equal(oldest, runs[1].CollectionID)

	// Two open runs: the newest is the lead, and the other one is no closed run.
	for i, slug := range []string{"ledger-open-old", "ledger-open-new"} {
		c := suite.createCollection(user.ID, slug, slug)
		suite.insertRun(c.ID, now.Add(-time.Duration(3-i)*time.Hour), nil, false)
	}
	// A page size of its own, because the first read is cached.
	page1, total, err := suite.chartsService.GetPreviousFeaturedCollections(2, 0)
	suite.Require().NoError(err)
	suite.Equal(3, total)
	suite.Require().Len(page1, 2)
	suite.Equal(newest, page1[0].CollectionID)
	page2, total, err := suite.chartsService.GetPreviousFeaturedCollections(2, 2)
	suite.Require().NoError(err)
	suite.Equal(3, total)
	suite.Require().Len(page2, 1)
	suite.Equal(oldest, page2[0].CollectionID)
}

// A private collection that gets featured must NEVER leak through the public
// reads — neither the live pick nor the archive (nor the archive total).
func (suite *ChartsServiceIntegrationTestSuite) TestFeaturedReads_ExcludePrivateCollections() {
	user := suite.createUser("private-feat@test.com")
	private := &communitym.Collection{
		Title:     "Secret Pick",
		Slug:      "secret-pick",
		CreatorID: user.ID,
		IsPublic:  false,
	}
	suite.Require().NoError(suite.db.Create(private).Error)
	// GORM omits a false bool on Create (is_public has default:true), so force
	// it off explicitly, then confirm it actually persisted as private.
	suite.Require().NoError(suite.db.Model(private).Update("is_public", false).Error)
	var isPublic bool
	suite.Require().NoError(suite.db.Table("collections").Select("is_public").Where("id = ?", private.ID).Scan(&isPublic).Error)
	suite.Require().False(isPublic, "test setup: collection must be persisted as private")
	suite.insertRun(private.ID, time.Now().UTC(), nil, false)

	pick, err := suite.chartsService.GetFeaturedCollection()
	suite.Require().NoError(err)
	suite.Nil(pick, "private featured collection must not surface as the live pick")

	runs, total, err := suite.chartsService.GetFeaturedCollectionHistory(20, 0)
	suite.Require().NoError(err)
	suite.Equal(0, total, "private featured runs must not count toward the archive total")
	suite.Empty(runs)
}

// Empty archive → empty slice + zero total, no error.
func (suite *ChartsServiceIntegrationTestSuite) TestGetFeaturedCollectionHistory_Empty() {
	runs, total, err := suite.chartsService.GetFeaturedCollectionHistory(20, 0)
	suite.Require().NoError(err)
	suite.Equal(0, total)
	suite.Empty(runs)
}

func featTimePtr(t time.Time) *time.Time { return &t }
