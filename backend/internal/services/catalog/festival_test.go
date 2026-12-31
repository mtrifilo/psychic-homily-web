package catalog

import (
	"testing"

	"github.com/stretchr/testify/suite"
	"gorm.io/gorm"

	apperrors "psychic-homily-backend/internal/errors"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/geo"
	"psychic-homily-backend/internal/testutil"
	"psychic-homily-backend/internal/utils"
)

// =============================================================================
// UNIT TESTS (No Database Required)
// =============================================================================

// =============================================================================
// INTEGRATION TESTS (With Real Database)
// =============================================================================

type FestivalServiceIntegrationTestSuite struct {
	suite.Suite
	testDB          *testutil.TestDatabase
	db              *gorm.DB
	festivalService *FestivalService
	artistService   *ArtistService
	venueService    *VenueService
}

func (suite *FestivalServiceIntegrationTestSuite) SetupSuite() {
	suite.testDB = testutil.SetupTestPostgres(suite.T())
	suite.db = suite.testDB.DB

	// geocoder mirrors NewFestivalService — the metro write paths (PSY-1278)
	// derive festivals.metro through it.
	suite.festivalService = &FestivalService{db: suite.testDB.DB, geocoder: geo.Default()}
	suite.artistService = &ArtistService{db: suite.testDB.DB}
	suite.venueService = &VenueService{db: suite.testDB.DB}
}

func (suite *FestivalServiceIntegrationTestSuite) TearDownSuite() {
	suite.testDB.Cleanup()
}

// TearDownTest cleans up data between tests for isolation
func (suite *FestivalServiceIntegrationTestSuite) TearDownTest() {
	sqlDB, err := suite.db.DB()
	suite.Require().NoError(err)
	// Delete in FK-safe order
	_, _ = sqlDB.Exec("DELETE FROM festival_artists")
	_, _ = sqlDB.Exec("DELETE FROM festival_venues")
	_, _ = sqlDB.Exec("DELETE FROM festivals")
	_, _ = sqlDB.Exec("DELETE FROM show_artists")
	_, _ = sqlDB.Exec("DELETE FROM show_venues")
	_, _ = sqlDB.Exec("DELETE FROM shows")
	_, _ = sqlDB.Exec("DELETE FROM artists")
	_, _ = sqlDB.Exec("DELETE FROM venues")
}

func TestFestivalServiceIntegrationTestSuite(t *testing.T) {
	suite.Run(t, new(FestivalServiceIntegrationTestSuite))
}

// =============================================================================
// HELPERS
// =============================================================================

func (suite *FestivalServiceIntegrationTestSuite) createTestArtistForFestival(name string) *catalogm.Artist {
	artist := &catalogm.Artist{
		Name: name,
	}
	err := suite.db.Create(artist).Error
	suite.Require().NoError(err)
	return artist
}

func (suite *FestivalServiceIntegrationTestSuite) createTestVenue(name, city, state string) *catalogm.Venue {
	venue := &catalogm.Venue{
		Name:     name,
		City:     city,
		State:    state,
		Verified: true,
	}
	err := suite.db.Create(venue).Error
	suite.Require().NoError(err)
	return venue
}

var festivalCounter int

func (suite *FestivalServiceIntegrationTestSuite) createBasicFestival(name string) *contracts.FestivalDetailResponse {
	festivalCounter++
	city := "Phoenix"
	state := "AZ"
	slug := utils.GenerateArtistSlug(name)
	req := &contracts.CreateFestivalRequest{
		Name:        name,
		SeriesSlug:  slug,
		EditionYear: 2026 + festivalCounter,
		City:        &city,
		State:       &state,
		StartDate:   "2026-03-06",
		EndDate:     "2026-03-08",
	}
	resp, err := suite.festivalService.CreateFestival(req)
	suite.Require().NoError(err)
	return resp
}

func strPtrFestival(s string) *string {
	return &s
}

// =============================================================================
// Group 1: CreateFestival
// =============================================================================

func (suite *FestivalServiceIntegrationTestSuite) TestCreateFestival_Success() {
	city := "Phoenix"
	state := "AZ"
	req := &contracts.CreateFestivalRequest{
		Name:        "M3F Festival",
		SeriesSlug:  "m3f",
		EditionYear: 2026,
		City:        &city,
		State:       &state,
		StartDate:   "2026-03-06",
		EndDate:     "2026-03-08",
	}

	resp, err := suite.festivalService.CreateFestival(req)

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.NotZero(resp.ID)
	suite.Equal("M3F Festival", resp.Name)
	suite.Equal("m3f-festival", resp.Slug)
	suite.Equal("m3f", resp.SeriesSlug)
	suite.Equal(2026, resp.EditionYear)
	suite.Equal("Phoenix", *resp.City)
	suite.Equal("AZ", *resp.State)
	suite.Equal("2026-03-06", resp.StartDate)
	suite.Equal("2026-03-08", resp.EndDate)
	suite.Equal("announced", resp.Status)
	suite.Equal(0, resp.ArtistCount)
	suite.Equal(0, resp.VenueCount)
}

func (suite *FestivalServiceIntegrationTestSuite) TestCreateFestival_DefaultStatus() {
	req := &contracts.CreateFestivalRequest{
		Name:        "Default Status Fest",
		SeriesSlug:  "default-fest",
		EditionYear: 2026,
		StartDate:   "2026-06-01",
		EndDate:     "2026-06-03",
	}

	resp, err := suite.festivalService.CreateFestival(req)

	suite.Require().NoError(err)
	suite.Equal("announced", resp.Status)
	suite.Equal("unknown", resp.LineupOrder)
}

func (suite *FestivalServiceIntegrationTestSuite) TestCreateFestival_LineupOrderSource() {
	resp, err := suite.festivalService.CreateFestival(&contracts.CreateFestivalRequest{
		Name:        "Poster Order Fest",
		SeriesSlug:  "poster-order-fest",
		EditionYear: 2026,
		StartDate:   "2026-06-01",
		EndDate:     "2026-06-03",
		LineupOrder: "source",
	})

	suite.Require().NoError(err)
	suite.Equal("source", resp.LineupOrder)
}

func (suite *FestivalServiceIntegrationTestSuite) TestCreateFestival_InvalidLineupOrder() {
	resp, err := suite.festivalService.CreateFestival(&contracts.CreateFestivalRequest{
		Name:        "Bad Order Fest",
		SeriesSlug:  "bad-order-fest",
		EditionYear: 2026,
		StartDate:   "2026-06-01",
		EndDate:     "2026-06-03",
		LineupOrder: "poster",
	})

	suite.Require().Error(err)
	suite.Nil(resp)
	var festErr *apperrors.FestivalError
	suite.Require().ErrorAs(err, &festErr)
	suite.Equal(apperrors.CodeFestivalInvalidLineupOrder, festErr.Code)
}

func (suite *FestivalServiceIntegrationTestSuite) TestCreateFestival_CustomStatus() {
	req := &contracts.CreateFestivalRequest{
		Name:        "Confirmed Fest",
		SeriesSlug:  "confirmed-fest",
		EditionYear: 2026,
		StartDate:   "2026-06-01",
		EndDate:     "2026-06-03",
		Status:      "confirmed",
	}

	resp, err := suite.festivalService.CreateFestival(req)

	suite.Require().NoError(err)
	suite.Equal("confirmed", resp.Status)
}

func (suite *FestivalServiceIntegrationTestSuite) TestCreateFestival_UniqueSlug() {
	req1 := &contracts.CreateFestivalRequest{
		Name:        "Lollapalooza",
		SeriesSlug:  "lollapalooza",
		EditionYear: 2025,
		StartDate:   "2025-08-01",
		EndDate:     "2025-08-04",
	}
	resp1, err := suite.festivalService.CreateFestival(req1)
	suite.Require().NoError(err)

	req2 := &contracts.CreateFestivalRequest{
		Name:        "Lollapalooza",
		SeriesSlug:  "lollapalooza",
		EditionYear: 2026,
		StartDate:   "2026-08-01",
		EndDate:     "2026-08-04",
	}
	resp2, err := suite.festivalService.CreateFestival(req2)
	suite.Require().NoError(err)

	suite.NotEqual(resp1.Slug, resp2.Slug)
	suite.Equal("lollapalooza", resp1.Slug)
	suite.Equal("lollapalooza-2", resp2.Slug)
}

// A second festival for the same (series_slug, edition_year) is a duplicate
// edition: the unique constraint must surface as a typed FESTIVAL_EXISTS error
// (→ 409) instead of a raw DB constraint violation (→ 500). Matters for the
// entity_request fulfill path (PSY-998), where two approved festival requests
// for the same name + year derive the same series_slug.
func (suite *FestivalServiceIntegrationTestSuite) TestCreateFestival_DuplicateEditionConflict() {
	req := &contracts.CreateFestivalRequest{
		Name:        "Repeat Fest",
		SeriesSlug:  "repeat-fest",
		EditionYear: 2026,
		StartDate:   "2026-09-01",
		EndDate:     "2026-09-03",
	}
	_, err := suite.festivalService.CreateFestival(req)
	suite.Require().NoError(err)

	// Same series_slug + same edition_year → typed conflict, not a 500.
	dup := &contracts.CreateFestivalRequest{
		Name:        "Repeat Fest",
		SeriesSlug:  "repeat-fest",
		EditionYear: 2026,
		StartDate:   "2026-09-01",
		EndDate:     "2026-09-03",
	}
	_, err = suite.festivalService.CreateFestival(dup)
	suite.Require().Error(err)
	var festErr *apperrors.FestivalError
	suite.ErrorAs(err, &festErr)
	suite.Equal(apperrors.CodeFestivalExists, festErr.Code)
}

// Two distinct festivals whose names slugify to "" (e.g. non-Latin) in the same
// year must NOT collide: an empty series_slug falls back to the unique display
// slug, so each gets a distinct series_slug instead of both becoming "" and
// tripping the (series_slug, edition_year) unique constraint. PSY-998.
func (suite *FestivalServiceIntegrationTestSuite) TestCreateFestival_EmptySeriesSlugNoCollision() {
	first, err := suite.festivalService.CreateFestival(&contracts.CreateFestivalRequest{
		Name:        "東京フェス",
		SeriesSlug:  "", // unsluggable name → empty derived series_slug
		EditionYear: 2026,
		StartDate:   "2026-07-01",
		EndDate:     "2026-07-03",
	})
	suite.Require().NoError(err)

	second, err := suite.festivalService.CreateFestival(&contracts.CreateFestivalRequest{
		Name:        "中文フェス",
		SeriesSlug:  "",
		EditionYear: 2026,
		StartDate:   "2026-08-01",
		EndDate:     "2026-08-03",
	})
	suite.Require().NoError(err)

	// Distinct series_slugs (fell back to distinct unique display slugs), so no
	// spurious FESTIVAL_EXISTS collision.
	suite.NotEqual(first.SeriesSlug, second.SeriesSlug)
}

// =============================================================================
// Group 2: GetFestival / GetFestivalBySlug
// =============================================================================

func (suite *FestivalServiceIntegrationTestSuite) TestGetFestival_Success() {
	created := suite.createBasicFestival("Get Test Festival")

	resp, err := suite.festivalService.GetFestival(created.ID)

	suite.Require().NoError(err)
	suite.Equal(created.ID, resp.ID)
	suite.Equal("Get Test Festival", resp.Name)
}

func (suite *FestivalServiceIntegrationTestSuite) TestGetFestival_NotFound() {
	resp, err := suite.festivalService.GetFestival(99999)

	suite.Require().Error(err)
	suite.Nil(resp)
	var festivalErr *apperrors.FestivalError
	suite.ErrorAs(err, &festivalErr)
	suite.Equal(apperrors.CodeFestivalNotFound, festivalErr.Code)
}

func (suite *FestivalServiceIntegrationTestSuite) TestGetFestivalBySlug_Success() {
	created := suite.createBasicFestival("Slug Test Festival")

	resp, err := suite.festivalService.GetFestivalBySlug(created.Slug)

	suite.Require().NoError(err)
	suite.Equal(created.ID, resp.ID)
	suite.Equal(created.Slug, resp.Slug)
}

func (suite *FestivalServiceIntegrationTestSuite) TestGetFestivalBySlug_NotFound() {
	resp, err := suite.festivalService.GetFestivalBySlug("nonexistent-slug-xyz")

	suite.Require().Error(err)
	suite.Nil(resp)
	var festivalErr *apperrors.FestivalError
	suite.ErrorAs(err, &festivalErr)
	suite.Equal(apperrors.CodeFestivalNotFound, festivalErr.Code)
}

// =============================================================================
// Group 3: ListFestivals
// =============================================================================

func (suite *FestivalServiceIntegrationTestSuite) TestListFestivals_All() {
	suite.createBasicFestival("Festival A")
	suite.createBasicFestival("Festival B")
	suite.createBasicFestival("Festival C")

	resp, _, err := suite.festivalService.ListFestivals(map[string]interface{}{}, 0, 0)

	suite.Require().NoError(err)
	suite.Require().Len(resp, 3)
}

func (suite *FestivalServiceIntegrationTestSuite) TestListFestivals_FilterByStatus() {
	// Create a confirmed festival
	city := "Phoenix"
	state := "AZ"
	_, err := suite.festivalService.CreateFestival(&contracts.CreateFestivalRequest{
		Name: "Confirmed Fest", SeriesSlug: "cf", EditionYear: 2026,
		City: &city, State: &state, StartDate: "2026-03-01", EndDate: "2026-03-03", Status: "confirmed",
	})
	suite.Require().NoError(err)
	_, err = suite.festivalService.CreateFestival(&contracts.CreateFestivalRequest{
		Name: "Announced Fest", SeriesSlug: "af", EditionYear: 2026,
		StartDate: "2026-04-01", EndDate: "2026-04-03",
	})
	suite.Require().NoError(err)

	resp, _, err := suite.festivalService.ListFestivals(map[string]interface{}{"status": "confirmed"}, 0, 0)

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal("Confirmed Fest", resp[0].Name)
}

func (suite *FestivalServiceIntegrationTestSuite) TestListFestivals_FilterByYear() {
	_, err := suite.festivalService.CreateFestival(&contracts.CreateFestivalRequest{
		Name: "2025 Fest", SeriesSlug: "f25", EditionYear: 2025, StartDate: "2025-06-01", EndDate: "2025-06-03",
	})
	suite.Require().NoError(err)
	_, err = suite.festivalService.CreateFestival(&contracts.CreateFestivalRequest{
		Name: "2026 Fest", SeriesSlug: "f26", EditionYear: 2026, StartDate: "2026-06-01", EndDate: "2026-06-03",
	})
	suite.Require().NoError(err)

	resp, _, err := suite.festivalService.ListFestivals(map[string]interface{}{"year": 2026}, 0, 0)

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal("2026 Fest", resp[0].Name)
}

func (suite *FestivalServiceIntegrationTestSuite) TestListFestivals_FilterByCity() {
	city1 := "Phoenix"
	city2 := "Chicago"
	_, err := suite.festivalService.CreateFestival(&contracts.CreateFestivalRequest{
		Name: "PHX Fest", SeriesSlug: "phx", EditionYear: 2026, City: &city1, StartDate: "2026-03-01", EndDate: "2026-03-03",
	})
	suite.Require().NoError(err)
	_, err = suite.festivalService.CreateFestival(&contracts.CreateFestivalRequest{
		Name: "CHI Fest", SeriesSlug: "chi", EditionYear: 2026, City: &city2, StartDate: "2026-07-01", EndDate: "2026-07-03",
	})
	suite.Require().NoError(err)

	resp, _, err := suite.festivalService.ListFestivals(map[string]interface{}{"city": "Phoenix"}, 0, 0)

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal("PHX Fest", resp[0].Name)
}

func (suite *FestivalServiceIntegrationTestSuite) TestListFestivals_FilterBySeriesSlug() {
	_, err := suite.festivalService.CreateFestival(&contracts.CreateFestivalRequest{
		Name: "M3F 2025", SeriesSlug: "m3f", EditionYear: 2025, StartDate: "2025-03-01", EndDate: "2025-03-03",
	})
	suite.Require().NoError(err)
	_, err = suite.festivalService.CreateFestival(&contracts.CreateFestivalRequest{
		Name: "M3F 2026", SeriesSlug: "m3f", EditionYear: 2026, StartDate: "2026-03-01", EndDate: "2026-03-03",
	})
	suite.Require().NoError(err)
	_, err = suite.festivalService.CreateFestival(&contracts.CreateFestivalRequest{
		Name: "Other Fest", SeriesSlug: "other", EditionYear: 2026, StartDate: "2026-06-01", EndDate: "2026-06-03",
	})
	suite.Require().NoError(err)

	resp, _, err := suite.festivalService.ListFestivals(map[string]interface{}{"series_slug": "m3f"}, 0, 0)

	suite.Require().NoError(err)
	suite.Require().Len(resp, 2)
}

// Two editions share a start date and a name, so only the id tie-break keeps the
// page boundary between them stable.
func (suite *FestivalServiceIntegrationTestSuite) TestListFestivals_Pages() {
	cancelledSource := "https://example.com/cancelled"
	for _, req := range []contracts.CreateFestivalRequest{
		{Name: "Earlier", SeriesSlug: "earlier", StartDate: "2026-03-01"},
		{Name: "Same Fest", SeriesSlug: "same-a", StartDate: "2026-06-01"},
		{Name: "Same Fest", SeriesSlug: "same-b", StartDate: "2026-06-01"},
		{Name: "Called Off", SeriesSlug: "called-off", StartDate: "2026-06-01", Status: "cancelled", CancelledSourceURL: &cancelledSource},
		{Name: "Later", SeriesSlug: "later", StartDate: "2026-09-01"},
	} {
		req.EditionYear = 2026
		req.EndDate = req.StartDate
		_, err := suite.festivalService.CreateFestival(&req)
		suite.Require().NoError(err)
	}
	list := func(filters map[string]interface{}, limit, offset int) ([]*contracts.FestivalListResponse, int64) {
		rows, total, err := suite.festivalService.ListFestivals(filters, limit, offset)
		suite.Require().NoError(err)
		return rows, total
	}

	none := map[string]interface{}{}
	all, total := list(none, 0, 0)
	names := make([]string, len(all))
	for i, row := range all {
		names[i] = row.Name
	}
	suite.Equal([]string{"Later", "Called Off", "Same Fest", "Same Fest", "Earlier"}, names)
	suite.EqualValues(5, total, "a cancelled edition counts")
	suite.Less(all[2].ID, all[3].ID, "equal dates and names order by id")

	paged := []*contracts.FestivalListResponse{}
	for offset := 0; offset < 6; offset += 3 {
		page, total := list(none, 3, offset)
		suite.EqualValues(5, total)
		paged = append(paged, page...)
	}
	suite.Equal(all, paged)

	past, total := list(none, 2, 50)
	suite.Empty(past)
	suite.EqualValues(5, total, "a page past the end still reports the total")

	filtered, total := list(map[string]interface{}{"status": "announced"}, 3, 0)
	suite.Len(filtered, 3)
	suite.EqualValues(4, total, "the total counts the filtered set")
}

// =============================================================================
// Group 4: UpdateFestival
// =============================================================================

func (suite *FestivalServiceIntegrationTestSuite) TestUpdateFestival_BasicFields() {
	created := suite.createBasicFestival("Original Festival")

	newName := "Updated Festival"
	newStatus := "confirmed"
	resp, err := suite.festivalService.UpdateFestival(created.ID, &contracts.UpdateFestivalRequest{
		Name:   &newName,
		Status: &newStatus,
	})

	suite.Require().NoError(err)
	suite.Equal("Updated Festival", resp.Name)
	suite.Equal("confirmed", resp.Status)
}

func (suite *FestivalServiceIntegrationTestSuite) TestUpdateFestival_LineupOrder() {
	created := suite.createBasicFestival("Order Update Festival")
	suite.Equal("unknown", created.LineupOrder)

	source := "source"
	resp, err := suite.festivalService.UpdateFestival(created.ID, &contracts.UpdateFestivalRequest{LineupOrder: &source})
	suite.Require().NoError(err)
	suite.Equal("source", resp.LineupOrder)

	bad := "alphabetical"
	_, err = suite.festivalService.UpdateFestival(created.ID, &contracts.UpdateFestivalRequest{LineupOrder: &bad})
	var festErr *apperrors.FestivalError
	suite.Require().ErrorAs(err, &festErr)
	suite.Equal(apperrors.CodeFestivalInvalidLineupOrder, festErr.Code)

	reread, err := suite.festivalService.GetFestival(created.ID)
	suite.Require().NoError(err)
	suite.Equal("source", reread.LineupOrder, "a rejected update must not change the stored order")
}

// TestFestivalMetroWritePaths covers the PSY-1278 derived-metro stamps: create
// sets it from the location, a relocating update recomputes it from the
// EFFECTIVE merged location, and relocating to an unresolvable place clears it
// to NULL (not the stale value). Asserted on the DB row — metro is an internal
// derived key, not part of the response contract.
func (suite *FestivalServiceIntegrationTestSuite) TestFestivalMetroWritePaths() {
	created := suite.createBasicFestival("Metro Fest") // Phoenix, AZ

	loadMetro := func() *string {
		var f catalogm.Festival
		suite.Require().NoError(suite.db.First(&f, created.ID).Error)
		return f.Metro
	}

	// Create stamped the Phoenix CBSA.
	phoenixMetro := loadMetro()
	suite.Require().NotNil(phoenixMetro, "create must stamp metro for a resolvable US city")

	// Relocate to another metro: state unchanged in the request, so the
	// recompute must merge the changed city over the stored state.
	newCity := "Tucson"
	_, err := suite.festivalService.UpdateFestival(created.ID, &contracts.UpdateFestivalRequest{City: &newCity})
	suite.Require().NoError(err)
	tucsonMetro := loadMetro()
	suite.Require().NotNil(tucsonMetro, "relocation must recompute metro")
	suite.NotEqual(*phoenixMetro, *tucsonMetro, "Tucson is a different CBSA than Phoenix")

	// Relocate to an unresolvable place: metro clears to NULL, not the stale value.
	nowhere := "Nowheresville Xyzzy"
	_, err = suite.festivalService.UpdateFestival(created.ID, &contracts.UpdateFestivalRequest{City: &nowhere})
	suite.Require().NoError(err)
	suite.Nil(loadMetro(), "unresolvable location must clear metro to NULL")

	// A non-location update must NOT touch metro (no key in the updates map).
	newName := "Renamed Metro Fest"
	_, err = suite.festivalService.UpdateFestival(created.ID, &contracts.UpdateFestivalRequest{Name: &newName})
	suite.Require().NoError(err)
	suite.Nil(loadMetro(), "non-location update leaves metro untouched")
}

func (suite *FestivalServiceIntegrationTestSuite) TestUpdateFestival_NameChangeRegeneratesSlug() {
	created := suite.createBasicFestival("Old Festival Name")
	oldSlug := created.Slug

	newName := "New Festival Name"
	resp, err := suite.festivalService.UpdateFestival(created.ID, &contracts.UpdateFestivalRequest{
		Name: &newName,
	})

	suite.Require().NoError(err)
	suite.Equal("New Festival Name", resp.Name)
	suite.NotEqual(oldSlug, resp.Slug)
	suite.Equal("new-festival-name", resp.Slug)
}

func (suite *FestivalServiceIntegrationTestSuite) TestUpdateFestival_NotFound() {
	newName := "Anything"
	resp, err := suite.festivalService.UpdateFestival(99999, &contracts.UpdateFestivalRequest{Name: &newName})

	suite.Require().Error(err)
	suite.Nil(resp)
	var festivalErr *apperrors.FestivalError
	suite.ErrorAs(err, &festivalErr)
	suite.Equal(apperrors.CodeFestivalNotFound, festivalErr.Code)
}

func (suite *FestivalServiceIntegrationTestSuite) TestUpdateFestival_NoChanges() {
	created := suite.createBasicFestival("Stable Festival")

	resp, err := suite.festivalService.UpdateFestival(created.ID, &contracts.UpdateFestivalRequest{})

	suite.Require().NoError(err)
	suite.Equal("Stable Festival", resp.Name)
}

// =============================================================================
// Group 5: DeleteFestival
// =============================================================================

func (suite *FestivalServiceIntegrationTestSuite) TestDeleteFestival_Success() {
	created := suite.createBasicFestival("Delete Me Festival")

	err := suite.festivalService.DeleteFestival(created.ID)

	suite.Require().NoError(err)

	// Verify it's gone
	_, err = suite.festivalService.GetFestival(created.ID)
	suite.Error(err)
}

func (suite *FestivalServiceIntegrationTestSuite) TestDeleteFestival_NotFound() {
	err := suite.festivalService.DeleteFestival(99999)

	suite.Require().Error(err)
	var festivalErr *apperrors.FestivalError
	suite.ErrorAs(err, &festivalErr)
	suite.Equal(apperrors.CodeFestivalNotFound, festivalErr.Code)
}

func (suite *FestivalServiceIntegrationTestSuite) TestDeleteFestival_CascadesJunctions() {
	created := suite.createBasicFestival("Cascade Festival")
	artist := suite.createTestArtistForFestival("Cascade Artist")
	venue := suite.createTestVenue("Cascade Venue", "Phoenix", "AZ")

	_, err := suite.festivalService.AddFestivalArtist(created.ID, &contracts.AddFestivalArtistRequest{
		ArtistID:    artist.ID,
		BillingTier: "headliner",
	})
	suite.Require().NoError(err)
	_, err = suite.festivalService.AddFestivalVenue(created.ID, &contracts.AddFestivalVenueRequest{
		VenueID:   venue.ID,
		IsPrimary: true,
	})
	suite.Require().NoError(err)

	err = suite.festivalService.DeleteFestival(created.ID)
	suite.Require().NoError(err)

	// Verify junction records cleaned up
	var faCount int64
	suite.db.Model(&catalogm.FestivalArtist{}).Where("festival_id = ?", created.ID).Count(&faCount)
	suite.Equal(int64(0), faCount)

	var fvCount int64
	suite.db.Model(&catalogm.FestivalVenue{}).Where("festival_id = ?", created.ID).Count(&fvCount)
	suite.Equal(int64(0), fvCount)
}

// =============================================================================
// Group 6: Festival Artists (Lineup Management)
// =============================================================================

func (suite *FestivalServiceIntegrationTestSuite) TestGetFestivalArtists_Empty() {
	created := suite.createBasicFestival("Empty Lineup Festival")

	resp, err := suite.festivalService.GetFestivalArtists(created.ID, nil)

	suite.Require().NoError(err)
	suite.Empty(resp)
}

func (suite *FestivalServiceIntegrationTestSuite) TestGetFestivalArtists_FestivalNotFound() {
	resp, err := suite.festivalService.GetFestivalArtists(99999, nil)

	suite.Require().Error(err)
	suite.Nil(resp)
	var festivalErr *apperrors.FestivalError
	suite.ErrorAs(err, &festivalErr)
}

func (suite *FestivalServiceIntegrationTestSuite) TestAddFestivalArtist_Success() {
	festival := suite.createBasicFestival("Lineup Festival")
	artist := suite.createTestArtistForFestival("Headliner Band")

	resp, err := suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
		ArtistID:    artist.ID,
		BillingTier: "headliner",
		Position:    intPtr(0),
		DayDate:     strPtrFestival("2026-03-07"),
		Stage:       strPtrFestival("Main Stage"),
	})

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.NotZero(resp.ID)
	suite.Equal(&artist.ID, resp.ArtistID)
	suite.False(resp.TextOnly)
	suite.Equal("Headliner Band", resp.ArtistName)
	suite.Equal("headliner", resp.BillingTier)
	suite.Equal(0, resp.Position)
	suite.Equal("2026-03-07", *resp.DayDate)
	suite.Equal("Main Stage", *resp.Stage)
}

func (suite *FestivalServiceIntegrationTestSuite) TestAddFestivalArtist_DefaultBillingTier() {
	festival := suite.createBasicFestival("Default Tier Festival")
	artist := suite.createTestArtistForFestival("Default Tier Band")

	resp, err := suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
		ArtistID: artist.ID,
	})

	suite.Require().NoError(err)
	suite.Equal("not_stated", resp.BillingTier)
}

func (suite *FestivalServiceIntegrationTestSuite) TestAddFestivalArtist_RejectsGuessedLevels() {
	festival := suite.createBasicFestival("Guessed Level Festival")
	artist := suite.createTestArtistForFestival("Guessed Level Band")

	for _, tier := range []string{"sub_headliner", "mid_card", "undercard", "local", "Headliner"} {
		resp, err := suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
			ArtistID: artist.ID, BillingTier: tier,
		})
		suite.Require().Error(err, tier)
		suite.Nil(resp, tier)
		var festErr *apperrors.FestivalError
		suite.Require().ErrorAs(err, &festErr, tier)
		suite.Equal(apperrors.CodeFestivalInvalidBillingTier, festErr.Code, tier)
	}

	lineup, err := suite.festivalService.GetFestivalArtists(festival.ID, nil)
	suite.Require().NoError(err)
	suite.Empty(lineup)
}

func (suite *FestivalServiceIntegrationTestSuite) TestAddFestivalArtist_FestivalNotFound() {
	artist := suite.createTestArtistForFestival("Orphan Band")

	resp, err := suite.festivalService.AddFestivalArtist(99999, &contracts.AddFestivalArtistRequest{ArtistID: artist.ID})

	suite.Require().Error(err)
	suite.Nil(resp)
}

func (suite *FestivalServiceIntegrationTestSuite) TestAddFestivalArtist_ArtistNotFound() {
	festival := suite.createBasicFestival("Missing Artist Festival")

	resp, err := suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{ArtistID: 99999})

	suite.Require().Error(err)
	suite.Nil(resp)
	suite.Contains(err.Error(), "artist not found")
}

// Re-adding an artist already on the lineup must return a typed
// FESTIVAL_ARTIST_ALREADY_IN_LINEUP error (→ 409), not a raw unique-constraint
// violation (→ 500). PSY-1571.
func (suite *FestivalServiceIntegrationTestSuite) TestAddFestivalArtist_DuplicateConflict() {
	festival := suite.createBasicFestival("Dup Lineup Festival")
	artist := suite.createTestArtistForFestival("Already Booked")

	_, err := suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
		ArtistID: artist.ID, BillingTier: "not_stated",
	})
	suite.Require().NoError(err)

	resp, err := suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
		ArtistID: artist.ID, BillingTier: "headliner",
	})
	suite.Require().Error(err)
	suite.Nil(resp)
	var festErr *apperrors.FestivalError
	suite.ErrorAs(err, &festErr)
	suite.Equal(apperrors.CodeFestivalArtistAlreadyInLineup, festErr.Code)
}

// In a source-order edition the lineup reads headliners first, then the
// source's order (position), then A to Z; not_stated, dj and host interleave
// by position because only a headliner is a stated rank.
func (suite *FestivalServiceIntegrationTestSuite) TestGetFestivalArtists_HeadlinersThenPositionThenName() {
	festival := suite.createBasicFestival("Ordered Lineup Festival")
	source := "source"
	_, err := suite.festivalService.UpdateFestival(festival.ID, &contracts.UpdateFestivalRequest{LineupOrder: &source})
	suite.Require().NoError(err)
	add := func(name, tier string, position int) {
		artist := suite.createTestArtistForFestival(name)
		_, err := suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
			ArtistID: artist.ID, BillingTier: tier, Position: intPtr(position),
		})
		suite.Require().NoError(err)
	}
	// Added out of order so insertion order cannot pass for the sort.
	add("Zebra Not Stated", "not_stated", 2)
	add("Second Headliner", "headliner", 1)
	add("Host Act", "host", 1)
	add("Apple Not Stated", "not_stated", 2)
	add("First Headliner", "headliner", 0)
	add("DJ Act", "dj", 3)
	add("Mango Not Stated", "not_stated", 0)

	resp, err := suite.festivalService.GetFestivalArtists(festival.ID, nil)

	suite.Require().NoError(err)
	names := make([]string, len(resp))
	for i, r := range resp {
		names[i] = r.ArtistName
	}
	suite.Equal([]string{
		"First Headliner",
		"Second Headliner",
		"Mango Not Stated",
		"Host Act",
		"Apple Not Stated",
		"Zebra Not Stated",
		"DJ Act",
	}, names)
	suite.Equal("not_stated", resp[2].BillingTier)
	suite.Equal(0, resp[2].Position)
}

// A set-time edition reads like a source-order one: within a day, stated
// headliners first, then the schedule (position). The stored set_time does not
// sort: rows added with positions keep them.
func (suite *FestivalServiceIntegrationTestSuite) TestGetFestivalArtists_SetTimeOrder() {
	festival, err := suite.festivalService.CreateFestival(&contracts.CreateFestivalRequest{
		Name: "Set Time Festival", SeriesSlug: "set-time-festival", EditionYear: 2026,
		StartDate: "2026-09-25", EndDate: "2026-09-26", LineupOrder: "set_time",
	})
	suite.Require().NoError(err)
	suite.Equal("set_time", festival.LineupOrder)

	friday, saturday := "2026-09-25", "2026-09-26"
	add := func(name, tier, day, setTime string, position *int) *contracts.FestivalArtistResponse {
		artist := suite.createTestArtistForFestival(name)
		row, err := suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
			ArtistID: artist.ID, BillingTier: tier, DayDate: &day, SetTime: &setTime, Position: position,
		})
		suite.Require().NoError(err)
		return row
	}
	// Names run against the schedule, so an A to Z read cannot pass for it.
	add("Zebra Opens Friday", "", friday, "18:00", intPtr(0))
	add("Mango Friday Headliner", "headliner", friday, "22:00", intPtr(2))
	add("Yak Friday", "", friday, "19:00", intPtr(1))
	add("Apple After Midnight", "", friday, "00:30", intPtr(3))
	add("Xylo Opens Saturday", "", saturday, "14:00", intPtr(4))
	add("Banana Saturday", "", saturday, "13:00", intPtr(5))

	names := func(day string) []string {
		lineup, err := suite.festivalService.GetFestivalArtists(festival.ID, &day)
		suite.Require().NoError(err)
		out := make([]string, len(lineup))
		for i, row := range lineup {
			out[i] = row.ArtistName
		}
		return out
	}
	suite.Equal([]string{"Mango Friday Headliner", "Zebra Opens Friday", "Yak Friday", "Apple After Midnight"}, names(friday))
	suite.Equal([]string{"Xylo Opens Saturday", "Banana Saturday"}, names(saturday))

}

// An act added without a position to a source-order edition goes after the
// current last act, so a later addition never jumps ahead of the poster's
// order; an explicit position is kept as given.
func (suite *FestivalServiceIntegrationTestSuite) TestAddFestivalArtist_OmittedPositionAppendsInSourceOrder() {
	festival := suite.createBasicFestival("Append Festival")
	source := "source"
	_, err := suite.festivalService.UpdateFestival(festival.ID, &contracts.UpdateFestivalRequest{LineupOrder: &source})
	suite.Require().NoError(err)

	add := func(name string, position *int) int {
		artist := suite.createTestArtistForFestival(name)
		resp, err := suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
			ArtistID: artist.ID, Position: position,
		})
		suite.Require().NoError(err)
		return resp.Position
	}

	suite.Equal(0, add("Zed First", nil))
	suite.Equal(1, add("Yak Second", nil))
	suite.Equal(5, add("Xylo Explicit", intPtr(5)))
	suite.Equal(6, add("Aardvark Late", nil))

	lineup, err := suite.festivalService.GetFestivalArtists(festival.ID, nil)
	suite.Require().NoError(err)
	names := make([]string, len(lineup))
	for i, fa := range lineup {
		names[i] = fa.ArtistName
	}
	suite.Equal([]string{"Zed First", "Yak Second", "Xylo Explicit", "Aardvark Late"}, names)
}

// In an edition whose order is unknown an omitted position stays 0.
func (suite *FestivalServiceIntegrationTestSuite) TestAddFestivalArtist_OmittedPositionIsZeroWhenOrderUnknown() {
	festival := suite.createBasicFestival("Unknown Order Festival")
	for _, name := range []string{"First Act", "Second Act"} {
		artist := suite.createTestArtistForFestival(name)
		resp, err := suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{ArtistID: artist.ID})
		suite.Require().NoError(err)
		suite.Equal(0, resp.Position)
	}
}

// An edition whose order is unknown reads A to Z after the headliners, even
// when its rows carry positions nobody has checked against a source.
func (suite *FestivalServiceIntegrationTestSuite) TestGetFestivalArtists_NoOrderReadsAToZ() {
	festival := suite.createBasicFestival("Alphabetical Lineup Festival")
	suite.Equal("unknown", festival.LineupOrder)
	for i, name := range []string{"Cherry", "Apple", "Banana"} {
		artist := suite.createTestArtistForFestival(name)
		_, err := suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
			ArtistID: artist.ID, Position: intPtr(i),
		})
		suite.Require().NoError(err)
	}
	headliner := suite.createTestArtistForFestival("Zed Headliner")
	_, err := suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
		ArtistID: headliner.ID, BillingTier: "headliner",
	})
	suite.Require().NoError(err)

	resp, err := suite.festivalService.GetFestivalArtists(festival.ID, nil)

	suite.Require().NoError(err)
	names := make([]string, len(resp))
	for i, r := range resp {
		names[i] = r.ArtistName
	}
	suite.Equal([]string{"Zed Headliner", "Apple", "Banana", "Cherry"}, names)
	for _, r := range resp[1:] {
		suite.Equal("not_stated", r.BillingTier)
	}

	// The festival graph shares the lineup order.
	graphRows, err := suite.festivalService.queryFestivalLineup(festival.ID)
	suite.Require().NoError(err)
	graphNames := make([]string, len(graphRows))
	for i, r := range graphRows {
		graphNames[i] = r.Name
	}
	suite.Equal(names, graphNames)
}

func (suite *FestivalServiceIntegrationTestSuite) TestGetFestivalArtists_FilterByDay() {
	festival := suite.createBasicFestival("Multi Day Festival")
	day1Artist := suite.createTestArtistForFestival("Day 1 Artist")
	day2Artist := suite.createTestArtistForFestival("Day 2 Artist")

	_, err := suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
		ArtistID: day1Artist.ID, BillingTier: "headliner", DayDate: strPtrFestival("2026-03-06"),
	})
	suite.Require().NoError(err)
	_, err = suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
		ArtistID: day2Artist.ID, BillingTier: "headliner", DayDate: strPtrFestival("2026-03-07"),
	})
	suite.Require().NoError(err)

	dayFilter := "2026-03-07"
	resp, err := suite.festivalService.GetFestivalArtists(festival.ID, &dayFilter)

	suite.Require().NoError(err)
	suite.Require().Len(resp, 1)
	suite.Equal("Day 2 Artist", resp[0].ArtistName)
}

func (suite *FestivalServiceIntegrationTestSuite) TestUpdateLineupEntry_Success() {
	festival := suite.createBasicFestival("Update Artist Festival")
	artist := suite.createTestArtistForFestival("Promoted Band")

	row, err := suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
		ArtistID:    artist.ID,
		BillingTier: "not_stated",
	})
	suite.Require().NoError(err)

	newTier := "headliner"
	newStage := "Main Stage"
	resp, err := suite.festivalService.UpdateLineupEntry(festival.ID, row.ID, &contracts.UpdateLineupEntryRequest{
		BillingTier: &newTier,
		Stage:       &newStage,
	})

	suite.Require().NoError(err)
	suite.Equal("headliner", resp.BillingTier)
	suite.Equal("Main Stage", *resp.Stage)
}

func (suite *FestivalServiceIntegrationTestSuite) TestUpdateLineupEntry_RejectsGuessedLevel() {
	festival := suite.createBasicFestival("Update Guess Festival")
	artist := suite.createTestArtistForFestival("Update Guess Band")
	row, err := suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{ArtistID: artist.ID})
	suite.Require().NoError(err)

	guess := "sub_headliner"
	resp, err := suite.festivalService.UpdateLineupEntry(festival.ID, row.ID, &contracts.UpdateLineupEntryRequest{
		BillingTier: &guess,
	})

	suite.Require().Error(err)
	suite.Nil(resp)
	var festErr *apperrors.FestivalError
	suite.Require().ErrorAs(err, &festErr)
	suite.Equal(apperrors.CodeFestivalInvalidBillingTier, festErr.Code)

	lineup, err := suite.festivalService.GetFestivalArtists(festival.ID, nil)
	suite.Require().NoError(err)
	suite.Require().Len(lineup, 1)
	suite.Equal("not_stated", lineup[0].BillingTier)
}

func (suite *FestivalServiceIntegrationTestSuite) TestUpdateLineupEntry_NotFound() {
	newTier := "headliner"
	resp, err := suite.festivalService.UpdateLineupEntry(99999, 99999, &contracts.UpdateLineupEntryRequest{
		BillingTier: &newTier,
	})

	suite.Require().Error(err)
	suite.Nil(resp)
	suite.Contains(err.Error(), "lineup entry not found in festival")
}

func (suite *FestivalServiceIntegrationTestSuite) TestRemoveLineupEntry_Success() {
	festival := suite.createBasicFestival("Remove Artist Festival")
	artist := suite.createTestArtistForFestival("Removed Band")

	row, err := suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
		ArtistID: artist.ID,
	})
	suite.Require().NoError(err)

	err = suite.festivalService.RemoveLineupEntry(festival.ID, row.ID)

	suite.Require().NoError(err)

	// Verify removal
	lineup, err := suite.festivalService.GetFestivalArtists(festival.ID, nil)
	suite.Require().NoError(err)
	suite.Empty(lineup)
}

func (suite *FestivalServiceIntegrationTestSuite) TestRemoveLineupEntry_NotFound() {
	err := suite.festivalService.RemoveLineupEntry(99999, 99999)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "lineup entry not found in festival")
}

// =============================================================================
// Group 7: Festival Venues
// =============================================================================

func (suite *FestivalServiceIntegrationTestSuite) TestGetFestivalVenues_Empty() {
	festival := suite.createBasicFestival("No Venue Festival")

	resp, err := suite.festivalService.GetFestivalVenues(festival.ID)

	suite.Require().NoError(err)
	suite.Empty(resp)
}

func (suite *FestivalServiceIntegrationTestSuite) TestGetFestivalVenues_FestivalNotFound() {
	resp, err := suite.festivalService.GetFestivalVenues(99999)

	suite.Require().Error(err)
	suite.Nil(resp)
}

func (suite *FestivalServiceIntegrationTestSuite) TestAddFestivalVenue_Success() {
	festival := suite.createBasicFestival("Venue Festival")
	venue := suite.createTestVenue("Main Park", "Phoenix", "AZ")

	resp, err := suite.festivalService.AddFestivalVenue(festival.ID, &contracts.AddFestivalVenueRequest{
		VenueID:   venue.ID,
		IsPrimary: true,
	})

	suite.Require().NoError(err)
	suite.Require().NotNil(resp)
	suite.NotZero(resp.ID)
	suite.Equal(venue.ID, resp.VenueID)
	suite.Equal("Main Park", resp.VenueName)
	suite.True(resp.IsPrimary)
}

func (suite *FestivalServiceIntegrationTestSuite) TestAddFestivalVenue_FestivalNotFound() {
	venue := suite.createTestVenue("Orphan Venue", "Phoenix", "AZ")

	resp, err := suite.festivalService.AddFestivalVenue(99999, &contracts.AddFestivalVenueRequest{VenueID: venue.ID})

	suite.Require().Error(err)
	suite.Nil(resp)
}

func (suite *FestivalServiceIntegrationTestSuite) TestAddFestivalVenue_VenueNotFound() {
	festival := suite.createBasicFestival("Missing Venue Festival")

	resp, err := suite.festivalService.AddFestivalVenue(festival.ID, &contracts.AddFestivalVenueRequest{VenueID: 99999})

	suite.Require().Error(err)
	suite.Nil(resp)
	suite.Contains(err.Error(), "venue not found")
}

// Re-adding a venue already linked must return a typed
// FESTIVAL_VENUE_ALREADY_IN_FESTIVAL error (→ 409), not a raw unique-constraint
// violation (→ 500). PSY-1571.
func (suite *FestivalServiceIntegrationTestSuite) TestAddFestivalVenue_DuplicateConflict() {
	festival := suite.createBasicFestival("Dup Venue Festival")
	venue := suite.createTestVenue("Already Linked Park", "Phoenix", "AZ")

	_, err := suite.festivalService.AddFestivalVenue(festival.ID, &contracts.AddFestivalVenueRequest{
		VenueID: venue.ID, IsPrimary: true,
	})
	suite.Require().NoError(err)

	resp, err := suite.festivalService.AddFestivalVenue(festival.ID, &contracts.AddFestivalVenueRequest{
		VenueID: venue.ID, IsPrimary: false,
	})
	suite.Require().Error(err)
	suite.Nil(resp)
	var festErr *apperrors.FestivalError
	suite.ErrorAs(err, &festErr)
	suite.Equal(apperrors.CodeFestivalVenueAlreadyInFestival, festErr.Code)
}

func (suite *FestivalServiceIntegrationTestSuite) TestRemoveFestivalVenue_Success() {
	festival := suite.createBasicFestival("Remove Venue Festival")
	venue := suite.createTestVenue("Removable Venue", "Phoenix", "AZ")

	_, err := suite.festivalService.AddFestivalVenue(festival.ID, &contracts.AddFestivalVenueRequest{VenueID: venue.ID})
	suite.Require().NoError(err)

	err = suite.festivalService.RemoveFestivalVenue(festival.ID, venue.ID)

	suite.Require().NoError(err)

	// Verify removal
	venues, err := suite.festivalService.GetFestivalVenues(festival.ID)
	suite.Require().NoError(err)
	suite.Empty(venues)
}

func (suite *FestivalServiceIntegrationTestSuite) TestRemoveFestivalVenue_NotFound() {
	err := suite.festivalService.RemoveFestivalVenue(99999, 99999)

	suite.Require().Error(err)
	suite.Contains(err.Error(), "venue not found in festival")
}

func (suite *FestivalServiceIntegrationTestSuite) TestGetFestivalVenues_PrimaryFirst() {
	festival := suite.createBasicFestival("Multi Venue Festival")
	venue1 := suite.createTestVenue("Secondary Venue", "Phoenix", "AZ")
	venue2 := suite.createTestVenue("Primary Venue", "Phoenix", "AZ")

	_, err := suite.festivalService.AddFestivalVenue(festival.ID, &contracts.AddFestivalVenueRequest{
		VenueID: venue1.ID, IsPrimary: false,
	})
	suite.Require().NoError(err)
	_, err = suite.festivalService.AddFestivalVenue(festival.ID, &contracts.AddFestivalVenueRequest{
		VenueID: venue2.ID, IsPrimary: true,
	})
	suite.Require().NoError(err)

	resp, err := suite.festivalService.GetFestivalVenues(festival.ID)

	suite.Require().NoError(err)
	suite.Require().Len(resp, 2)
	suite.True(resp[0].IsPrimary)
	suite.False(resp[1].IsPrimary)
}

// =============================================================================
// Group 8: GetFestivalsForArtist (cross-entity query)
// =============================================================================

func (suite *FestivalServiceIntegrationTestSuite) TestGetFestivalsForArtist_Success() {
	artist := suite.createTestArtistForFestival("Multi Festival Artist")

	fest1 := suite.createBasicFestival("Festival One")
	fest2 := suite.createBasicFestival("Festival Two")
	suite.createBasicFestival("Festival Three") // not associated

	_, err := suite.festivalService.AddFestivalArtist(fest1.ID, &contracts.AddFestivalArtistRequest{
		ArtistID: artist.ID, BillingTier: "headliner",
	})
	suite.Require().NoError(err)
	_, err = suite.festivalService.AddFestivalArtist(fest2.ID, &contracts.AddFestivalArtistRequest{
		ArtistID: artist.ID,
	})
	suite.Require().NoError(err)

	resp, err := suite.festivalService.GetFestivalsForArtist(artist.ID)

	suite.Require().NoError(err)
	suite.Require().Len(resp, 2)

	// Verify billing tier is included
	tierMap := make(map[string]string)
	for _, f := range resp {
		tierMap[f.Name] = f.BillingTier
	}
	suite.Equal("headliner", tierMap["Festival One"])
	suite.Equal("not_stated", tierMap["Festival Two"])
}

func (suite *FestivalServiceIntegrationTestSuite) TestGetFestivalsForArtist_ArtistNotFound() {
	resp, err := suite.festivalService.GetFestivalsForArtist(99999)

	suite.Require().Error(err)
	suite.Nil(resp)
	var artistErr *apperrors.ArtistError
	suite.ErrorAs(err, &artistErr)
	suite.Equal(apperrors.CodeArtistNotFound, artistErr.Code)
}

func (suite *FestivalServiceIntegrationTestSuite) TestGetFestivalsForArtist_Empty() {
	artist := suite.createTestArtistForFestival("No Festivals Artist")

	resp, err := suite.festivalService.GetFestivalsForArtist(artist.ID)

	suite.Require().NoError(err)
	suite.Empty(resp)
}

// =============================================================================
// Group 9: Artist and Venue counts on list/detail
// =============================================================================

func (suite *FestivalServiceIntegrationTestSuite) TestFestival_ArtistAndVenueCounts() {
	festival := suite.createBasicFestival("Counted Festival")
	artist1 := suite.createTestArtistForFestival("Count Artist 1")
	artist2 := suite.createTestArtistForFestival("Count Artist 2")
	venue := suite.createTestVenue("Count Venue", "Phoenix", "AZ")

	_, err := suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{ArtistID: artist1.ID})
	suite.Require().NoError(err)
	_, err = suite.festivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{ArtistID: artist2.ID})
	suite.Require().NoError(err)
	_, err = suite.festivalService.AddFestivalVenue(festival.ID, &contracts.AddFestivalVenueRequest{VenueID: venue.ID})
	suite.Require().NoError(err)

	// Test detail response counts
	detail, err := suite.festivalService.GetFestival(festival.ID)
	suite.Require().NoError(err)
	suite.Equal(2, detail.ArtistCount)
	suite.Equal(1, detail.VenueCount)

	// Test list response counts
	list, _, err := suite.festivalService.ListFestivals(map[string]interface{}{}, 0, 0)
	suite.Require().NoError(err)
	suite.Require().Len(list, 1)
	suite.Equal(2, list[0].ArtistCount)
	suite.Equal(1, list[0].VenueCount)
}
