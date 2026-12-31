package catalog

import (
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/suite"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/utils"
)

type FestivalHandlerIntegrationSuite struct {
	suite.Suite
	deps    *testhelpers.IntegrationDeps
	handler *FestivalHandler
}

func (s *FestivalHandlerIntegrationSuite) SetupSuite() {
	s.deps = testhelpers.SetupIntegrationDeps(s.T())
	s.handler = NewFestivalHandler(s.deps.FestivalService, s.deps.ArtistService, s.deps.AuditLogService, nil)
}

func (s *FestivalHandlerIntegrationSuite) TearDownTest() {
	testhelpers.CleanupTables(s.deps.DB)
}

func (s *FestivalHandlerIntegrationSuite) TearDownSuite() {
	s.deps.TestDB.Cleanup()
}

func TestFestivalHandlerIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	suite.Run(t, new(FestivalHandlerIntegrationSuite))
}

// --- Helpers ---

var handlerFestivalCounter int64

func (s *FestivalHandlerIntegrationSuite) createFestivalViaService(name string) *contracts.FestivalDetailResponse {
	city := "Phoenix"
	state := "AZ"
	counter := atomic.AddInt64(&handlerFestivalCounter, 1)
	resp, err := s.deps.FestivalService.CreateFestival(&contracts.CreateFestivalRequest{
		Name:        name,
		SeriesSlug:  utils.GenerateArtistSlug(name),
		EditionYear: 2026 + int(counter),
		City:        &city,
		State:       &state,
		StartDate:   "2026-03-06",
		EndDate:     "2026-03-08",
	})
	s.Require().NoError(err)
	return resp
}

func (s *FestivalHandlerIntegrationSuite) createArtistViaArtistService(name string) uint {
	resp, err := s.deps.ArtistService.CreateArtist(&contracts.CreateArtistRequest{Name: name})
	s.Require().NoError(err)
	return resp.ID
}

func (s *FestivalHandlerIntegrationSuite) createVenueViaDB(name, city, state string) uint {
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, name, city, state)
	return venue.ID
}

// --- ListFestivalsHandler ---

func (s *FestivalHandlerIntegrationSuite) TestListFestivals_Empty() {
	req := &ListFestivalsRequest{}
	resp, err := s.handler.ListFestivalsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(0, resp.Body.Count)
}

func (s *FestivalHandlerIntegrationSuite) TestListFestivals_FilterByStatus() {
	_, err := s.deps.FestivalService.CreateFestival(&contracts.CreateFestivalRequest{
		Name: "Confirmed Fest", SeriesSlug: "cf", EditionYear: 2026,
		StartDate: "2026-03-01", EndDate: "2026-03-03", Status: "confirmed",
	})
	s.Require().NoError(err)
	_, err = s.deps.FestivalService.CreateFestival(&contracts.CreateFestivalRequest{
		Name: "Announced Fest", SeriesSlug: "af", EditionYear: 2026,
		StartDate: "2026-04-01", EndDate: "2026-04-03",
	})
	s.Require().NoError(err)

	req := &ListFestivalsRequest{Status: "confirmed"}
	resp, err := s.handler.ListFestivalsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.Equal(1, resp.Body.Count)
	s.Equal("Confirmed Fest", resp.Body.Festivals[0].Name)
}

// No limit is the whole list, which a festival page's year strip and the ph CLI
// read.
func (s *FestivalHandlerIntegrationSuite) TestListFestivals_LimitIsOptional() {
	for _, name := range []string{"Festival A", "Festival B", "Festival C"} {
		s.createFestivalViaService(name)
	}

	whole, err := s.handler.ListFestivalsHandler(s.deps.Ctx, &ListFestivalsRequest{})
	s.Require().NoError(err)
	s.Equal(3, whole.Body.Count)
	s.EqualValues(3, whole.Body.Total)

	page, err := s.handler.ListFestivalsHandler(s.deps.Ctx, &ListFestivalsRequest{Limit: 2, Offset: 2})
	s.Require().NoError(err)
	s.Require().Len(page.Body.Festivals, 1)
	s.Equal("Festival C", page.Body.Festivals[0].Name)
	s.Equal(1, page.Body.Count)
	s.EqualValues(3, page.Body.Total)
}

// --- GetFestivalHandler ---

func (s *FestivalHandlerIntegrationSuite) TestGetFestival_ByID() {
	festival := s.createFestivalViaService("Test Festival")

	req := &GetFestivalRequest{FestivalID: fmt.Sprintf("%d", festival.ID)}
	resp, err := s.handler.GetFestivalHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("Test Festival", resp.Body.Name)
}

func (s *FestivalHandlerIntegrationSuite) TestGetFestival_BySlug() {
	s.createFestivalViaService("Slug Festival")

	req := &GetFestivalRequest{FestivalID: "slug-festival"}
	resp, err := s.handler.GetFestivalHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("Slug Festival", resp.Body.Name)
}

func (s *FestivalHandlerIntegrationSuite) TestGetFestival_NotFound() {
	req := &GetFestivalRequest{FestivalID: "99999"}
	_, err := s.handler.GetFestivalHandler(s.deps.Ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

// --- CreateFestivalHandler ---

func (s *FestivalHandlerIntegrationSuite) TestCreateFestival_AdminSuccess() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(admin)

	req := &CreateFestivalRequest{}
	req.Body.Name = "New Festival"
	req.Body.SeriesSlug = "new-fest"
	req.Body.EditionYear = 2026
	req.Body.StartDate = "2026-06-01"
	req.Body.EndDate = "2026-06-03"

	resp, err := s.handler.CreateFestivalHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("New Festival", resp.Body.Name)
	s.Equal("new-fest", resp.Body.SeriesSlug)
	s.Equal(2026, resp.Body.EditionYear)
}

func (s *FestivalHandlerIntegrationSuite) TestCreateFestival_EmptyName() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(admin)

	req := &CreateFestivalRequest{}
	req.Body.Name = ""
	req.Body.SeriesSlug = "empty"
	req.Body.EditionYear = 2026
	req.Body.StartDate = "2026-06-01"
	req.Body.EndDate = "2026-06-03"

	_, err := s.handler.CreateFestivalHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 422)
}

func (s *FestivalHandlerIntegrationSuite) TestCreateFestival_MissingSeriesSlug() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(admin)

	req := &CreateFestivalRequest{}
	req.Body.Name = "Missing Series"
	req.Body.SeriesSlug = ""
	req.Body.EditionYear = 2026
	req.Body.StartDate = "2026-06-01"
	req.Body.EndDate = "2026-06-03"

	_, err := s.handler.CreateFestivalHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 422)
}

// --- UpdateFestivalHandler ---

func (s *FestivalHandlerIntegrationSuite) TestUpdateFestival_Success() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	festival := s.createFestivalViaService("Original Festival")

	ctx := testhelpers.CtxWithUser(admin)
	newName := "Updated Festival"
	req := &UpdateFestivalRequest{FestivalID: fmt.Sprintf("%d", festival.ID)}
	req.Body.Name = &newName

	resp, err := s.handler.UpdateFestivalHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("Updated Festival", resp.Body.Name)
}

func (s *FestivalHandlerIntegrationSuite) TestUpdateFestival_LineupOrder() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	festival := s.createFestivalViaService("Lineup Order Festival")
	ctx := testhelpers.CtxWithUser(admin)

	source := "source"
	req := &UpdateFestivalRequest{FestivalID: fmt.Sprintf("%d", festival.ID)}
	req.Body.LineupOrder = &source
	resp, err := s.handler.UpdateFestivalHandler(ctx, req)
	s.Require().NoError(err)
	s.Equal("source", resp.Body.LineupOrder)

	bad := "poster"
	req.Body.LineupOrder = &bad
	_, err = s.handler.UpdateFestivalHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 422)
}

func (s *FestivalHandlerIntegrationSuite) TestUpdateFestival_NotFound() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(admin)
	newName := "New Name"
	req := &UpdateFestivalRequest{FestivalID: "99999"}
	req.Body.Name = &newName

	_, err := s.handler.UpdateFestivalHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

// --- DeleteFestivalHandler ---

func (s *FestivalHandlerIntegrationSuite) TestDeleteFestival_Success() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	festival := s.createFestivalViaService("Deletable Festival")

	ctx := testhelpers.CtxWithUser(admin)
	req := &DeleteFestivalRequest{FestivalID: fmt.Sprintf("%d", festival.ID)}
	_, err := s.handler.DeleteFestivalHandler(ctx, req)
	s.NoError(err)

	// Verify festival is gone
	getReq := &GetFestivalRequest{FestivalID: fmt.Sprintf("%d", festival.ID)}
	_, err = s.handler.GetFestivalHandler(s.deps.Ctx, getReq)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

func (s *FestivalHandlerIntegrationSuite) TestDeleteFestival_NotFound() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(admin)
	req := &DeleteFestivalRequest{FestivalID: "99999"}

	_, err := s.handler.DeleteFestivalHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

// --- GetFestivalArtistsHandler ---

func (s *FestivalHandlerIntegrationSuite) TestGetFestivalArtists_Success() {
	festival := s.createFestivalViaService("Lineup Festival")
	artistID := s.createArtistViaArtistService("Lineup Artist")

	_, err := s.deps.FestivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
		ArtistID:    artistID,
		BillingTier: "headliner",
	})
	s.Require().NoError(err)

	req := &GetFestivalArtistsRequest{FestivalID: fmt.Sprintf("%d", festival.ID)}
	resp, err := s.handler.GetFestivalArtistsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(1, resp.Body.Count)
	s.Equal("Lineup Artist", resp.Body.Artists[0].ArtistName)
	s.Equal("headliner", resp.Body.Artists[0].BillingTier)
}

func (s *FestivalHandlerIntegrationSuite) TestGetFestivalArtists_BySlug() {
	s.createFestivalViaService("Slug Lineup Festival")

	req := &GetFestivalArtistsRequest{FestivalID: "slug-lineup-festival"}
	resp, err := s.handler.GetFestivalArtistsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(0, resp.Body.Count)
}

func (s *FestivalHandlerIntegrationSuite) TestGetFestivalArtists_NotFound() {
	req := &GetFestivalArtistsRequest{FestivalID: "99999"}
	_, err := s.handler.GetFestivalArtistsHandler(s.deps.Ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

// --- AddFestivalArtistHandler ---

func (s *FestivalHandlerIntegrationSuite) TestAddFestivalArtist_Success() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	festival := s.createFestivalViaService("Add Artist Festival")
	artistID := s.createArtistViaArtistService("Added Artist")

	ctx := testhelpers.CtxWithUser(admin)
	req := &AddFestivalArtistHandlerRequest{FestivalID: fmt.Sprintf("%d", festival.ID)}
	req.Body.ArtistID = artistID
	req.Body.BillingTier = "headliner"

	resp, err := s.handler.AddFestivalArtistHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("Added Artist", resp.Body.ArtistName)
	s.Equal("headliner", resp.Body.BillingTier)
}

func (s *FestivalHandlerIntegrationSuite) TestAddFestivalArtist_MissingArtistID() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	festival := s.createFestivalViaService("Missing Artist ID Festival")

	ctx := testhelpers.CtxWithUser(admin)
	req := &AddFestivalArtistHandlerRequest{FestivalID: fmt.Sprintf("%d", festival.ID)}
	req.Body.ArtistID = 0

	_, err := s.handler.AddFestivalArtistHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 422)
}

func (s *FestivalHandlerIntegrationSuite) TestAddFestivalArtist_TextOnlyAct() {
	ctx := testhelpers.CtxWithUser(testhelpers.CreateAdminUser(s.deps.DB))
	festival := s.createFestivalViaService("Text Only Handler Festival")
	req := &AddFestivalArtistHandlerRequest{FestivalID: fmt.Sprintf("%d", festival.ID)}
	req.Body.ActName = "Jane Doe"
	req.Body.ActKind = "comedy"

	resp, err := s.handler.AddFestivalArtistHandler(ctx, req)
	s.Require().NoError(err)
	body, err := json.Marshal(resp.Body)
	s.Require().NoError(err)
	s.Contains(string(body), `"artist_id":null,"artist_slug":"","artist_name":"Jane Doe","text_only":true,"act_kind":"comedy"`)

	_, err = s.handler.AddFestivalArtistHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 409)
}

func (s *FestivalHandlerIntegrationSuite) TestAddFestivalArtist_GuessedLevelIs422() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	festival := s.createFestivalViaService("Guessed Level Handler Festival")
	artistID := s.createArtistViaArtistService("Guessed Level Artist")

	ctx := testhelpers.CtxWithUser(admin)
	req := &AddFestivalArtistHandlerRequest{FestivalID: fmt.Sprintf("%d", festival.ID)}
	req.Body.ArtistID = artistID
	req.Body.BillingTier = "mid_card"

	_, err := s.handler.AddFestivalArtistHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 422)
}

func (s *FestivalHandlerIntegrationSuite) TestAddFestivalArtist_DefaultsToNotStated() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	festival := s.createFestivalViaService("Default Level Handler Festival")
	artistID := s.createArtistViaArtistService("Default Level Artist")

	ctx := testhelpers.CtxWithUser(admin)
	req := &AddFestivalArtistHandlerRequest{FestivalID: fmt.Sprintf("%d", festival.ID)}
	req.Body.ArtistID = artistID

	resp, err := s.handler.AddFestivalArtistHandler(ctx, req)
	s.Require().NoError(err)
	s.Equal("not_stated", resp.Body.BillingTier)
}

func (s *FestivalHandlerIntegrationSuite) TestAddFestivalArtist_OneEntryPerDay() {
	ctx := testhelpers.CtxWithUser(testhelpers.CreateAdminUser(s.deps.DB))
	festival := s.createFestivalViaService("Two Day Handler Festival")
	add := func(artistID uint, day string) error {
		req := &AddFestivalArtistHandlerRequest{FestivalID: fmt.Sprintf("%d", festival.ID)}
		req.Body.ArtistID = artistID
		if day != "" {
			req.Body.DayDate = &day
		}
		_, err := s.handler.AddFestivalArtistHandler(ctx, req)
		return err
	}

	twoDay := s.createArtistViaArtistService("Two Day Handler Artist")
	s.Require().NoError(add(twoDay, "2026-03-06"))
	s.Require().NoError(add(twoDay, "2026-03-07"))
	testhelpers.AssertHumaError(s.T(), add(twoDay, "2026-03-07"), 409)
	testhelpers.AssertHumaError(s.T(), add(twoDay, "2026-02-30"), 422)

	// Refused rather than reported as a duplicate: the day sent is not stored.
	undated := s.createArtistViaArtistService("Undated Handler Artist")
	s.Require().NoError(add(undated, ""))
	testhelpers.AssertHumaError(s.T(), add(undated, "2026-03-06"), 422)
}

// --- UpdateLineupEntryHandler ---

func (s *FestivalHandlerIntegrationSuite) TestUpdateLineupEntry_Success() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	festival := s.createFestivalViaService("Update Artist Festival")
	artistID := s.createArtistViaArtistService("Promoted Artist")

	row, err := s.deps.FestivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
		ArtistID:    artistID,
		BillingTier: "not_stated",
	})
	s.Require().NoError(err)

	ctx := testhelpers.CtxWithUser(admin)
	newTier := "headliner"
	req := &UpdateLineupEntryRequest{
		FestivalID: fmt.Sprintf("%d", festival.ID),
		EntryID:    fmt.Sprintf("%d", row.ID),
	}
	req.Body.BillingTier = &newTier

	resp, err := s.handler.UpdateLineupEntryHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("headliner", resp.Body.BillingTier)
}

func (s *FestivalHandlerIntegrationSuite) TestUpdateLineupEntry_NotFound() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(admin)
	newTier := "headliner"
	req := &UpdateLineupEntryRequest{
		FestivalID: "99999",
		EntryID:    "99999",
	}
	req.Body.BillingTier = &newTier

	_, err := s.handler.UpdateLineupEntryHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

// --- RemoveLineupEntryHandler ---

func (s *FestivalHandlerIntegrationSuite) TestRemoveLineupEntry_Success() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	festival := s.createFestivalViaService("Remove Artist Festival")
	artistID := s.createArtistViaArtistService("Removed Artist")

	row, err := s.deps.FestivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
		ArtistID: artistID,
	})
	s.Require().NoError(err)

	ctx := testhelpers.CtxWithUser(admin)
	req := &RemoveLineupEntryRequest{
		FestivalID: fmt.Sprintf("%d", festival.ID),
		EntryID:    fmt.Sprintf("%d", row.ID),
	}

	_, err = s.handler.RemoveLineupEntryHandler(ctx, req)
	s.NoError(err)
}

// --- Cancellations ---

func (s *FestivalHandlerIntegrationSuite) TestCancellations() {
	ctx := testhelpers.CtxWithUser(testhelpers.CreateAdminUser(s.deps.DB))
	festival := s.createFestivalViaService("Cancelled Parts Festival")
	id := fmt.Sprintf("%d", festival.ID)
	source, notAURL, blank := "https://example.com/news", "javascript:alert(1)", ""

	// An act, marked as it is added and unmarked later.
	add := &AddFestivalArtistHandlerRequest{FestivalID: id}
	artistID := s.createArtistViaArtistService("Cancelled Artist")
	add.Body.ArtistID = artistID
	add.Body.CancelledSourceURL = &notAURL
	_, err := s.handler.AddFestivalArtistHandler(ctx, add)
	testhelpers.AssertHumaError(s.T(), err, 422)
	add.Body.CancelledSourceURL = &source
	added, err := s.handler.AddFestivalArtistHandler(ctx, add)
	s.Require().NoError(err)
	s.True(added.Body.Cancelled)
	update := &UpdateLineupEntryRequest{FestivalID: id, EntryID: fmt.Sprintf("%d", added.Body.ID)}
	update.Body.CancelledSourceURL = &blank
	updated, err := s.handler.UpdateLineupEntryHandler(ctx, update)
	s.Require().NoError(err)
	s.False(updated.Body.Cancelled)

	// A day.
	cancel := &CancelFestivalDayRequest{FestivalID: festival.Slug, DayDate: "2026-03-07"}
	cancel.Body.SourceURL = notAURL
	_, err = s.handler.CancelFestivalDayHandler(ctx, cancel)
	testhelpers.AssertHumaError(s.T(), err, 422)
	cancel.Body.SourceURL = source
	day, err := s.handler.CancelFestivalDayHandler(ctx, cancel)
	s.Require().NoError(err)
	s.Equal("2026-03-07", day.Body.DayDate)
	cancel.DayDate = "2026-03-09"
	_, err = s.handler.CancelFestivalDayHandler(ctx, cancel)
	testhelpers.AssertHumaError(s.T(), err, 422)
	restore := &RestoreFestivalDayRequest{FestivalID: id, DayDate: "2026-03-07"}
	_, err = s.handler.RestoreFestivalDayHandler(ctx, restore)
	s.Require().NoError(err)
	_, err = s.handler.RestoreFestivalDayHandler(ctx, restore)
	testhelpers.AssertHumaError(s.T(), err, 404)

	// The edition.
	edit := &UpdateFestivalRequest{FestivalID: id}
	cancelled := "cancelled"
	edit.Body.Status = &cancelled
	_, err = s.handler.UpdateFestivalHandler(ctx, edit)
	testhelpers.AssertHumaError(s.T(), err, 422)
	edit.Body.CancelledSourceURL = &source
	edited, err := s.handler.UpdateFestivalHandler(ctx, edit)
	s.Require().NoError(err)
	s.Equal(source, *edited.Body.CancelledSourceURL)
	misspelt := "canceled"
	edit.Body.Status, edit.Body.CancelledSourceURL = &misspelt, nil
	_, err = s.handler.UpdateFestivalHandler(ctx, edit)
	testhelpers.AssertHumaError(s.T(), err, 422)
}

// --- GetFestivalVenuesHandler ---

func (s *FestivalHandlerIntegrationSuite) TestGetFestivalVenues_Success() {
	festival := s.createFestivalViaService("Venue Festival")
	venueID := s.createVenueViaDB("Test Venue", "Phoenix", "AZ")

	_, err := s.deps.FestivalService.AddFestivalVenue(festival.ID, &contracts.AddFestivalVenueRequest{
		VenueID:   venueID,
		IsPrimary: true,
	})
	s.Require().NoError(err)

	req := &GetFestivalVenuesRequest{FestivalID: fmt.Sprintf("%d", festival.ID)}
	resp, err := s.handler.GetFestivalVenuesHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(1, resp.Body.Count)
	s.Equal("Test Venue", resp.Body.Venues[0].VenueName)
	s.True(resp.Body.Venues[0].IsPrimary)
}

func (s *FestivalHandlerIntegrationSuite) TestGetFestivalVenues_NotFound() {
	req := &GetFestivalVenuesRequest{FestivalID: "99999"}
	_, err := s.handler.GetFestivalVenuesHandler(s.deps.Ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

// --- AddFestivalVenueHandler ---

func (s *FestivalHandlerIntegrationSuite) TestAddFestivalVenue_Success() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	festival := s.createFestivalViaService("Add Venue Festival")
	venueID := s.createVenueViaDB("Added Venue", "Phoenix", "AZ")

	ctx := testhelpers.CtxWithUser(admin)
	req := &AddFestivalVenueHandlerRequest{FestivalID: fmt.Sprintf("%d", festival.ID)}
	req.Body.VenueID = venueID
	req.Body.IsPrimary = true

	resp, err := s.handler.AddFestivalVenueHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("Added Venue", resp.Body.VenueName)
	s.True(resp.Body.IsPrimary)
}

func (s *FestivalHandlerIntegrationSuite) TestAddFestivalVenue_MissingVenueID() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	festival := s.createFestivalViaService("Missing Venue ID Festival")

	ctx := testhelpers.CtxWithUser(admin)
	req := &AddFestivalVenueHandlerRequest{FestivalID: fmt.Sprintf("%d", festival.ID)}
	req.Body.VenueID = 0

	_, err := s.handler.AddFestivalVenueHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 422)
}

// --- RemoveFestivalVenueHandler ---

func (s *FestivalHandlerIntegrationSuite) TestRemoveFestivalVenue_Success() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	festival := s.createFestivalViaService("Remove Venue Festival")
	venueID := s.createVenueViaDB("Removable Venue", "Phoenix", "AZ")

	_, err := s.deps.FestivalService.AddFestivalVenue(festival.ID, &contracts.AddFestivalVenueRequest{
		VenueID: venueID,
	})
	s.Require().NoError(err)

	ctx := testhelpers.CtxWithUser(admin)
	req := &RemoveFestivalVenueRequest{
		FestivalID: fmt.Sprintf("%d", festival.ID),
		VenueID:    fmt.Sprintf("%d", venueID),
	}

	_, err = s.handler.RemoveFestivalVenueHandler(ctx, req)
	s.NoError(err)
}

// --- GetArtistFestivalsHandler ---

func (s *FestivalHandlerIntegrationSuite) TestGetArtistFestivals_Success() {
	festival := s.createFestivalViaService("Artist Fest History")
	artistID := s.createArtistViaArtistService("Festival Artist")

	_, err := s.deps.FestivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
		ArtistID:    artistID,
		BillingTier: "headliner",
	})
	s.Require().NoError(err)

	req := &GetArtistFestivalsRequest{ArtistID: fmt.Sprintf("%d", artistID)}
	resp, err := s.handler.GetArtistFestivalsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(1, resp.Body.Count)
	s.Equal("Artist Fest History", resp.Body.Festivals[0].Name)
	s.Equal("headliner", resp.Body.Festivals[0].BillingTier)
}

func (s *FestivalHandlerIntegrationSuite) TestGetArtistFestivals_BySlug() {
	festival := s.createFestivalViaService("Slug Artist Festival")
	artistID := s.createArtistViaArtistService("Slug Festival Artist")

	_, err := s.deps.FestivalService.AddFestivalArtist(festival.ID, &contracts.AddFestivalArtistRequest{
		ArtistID: artistID,
	})
	s.Require().NoError(err)

	req := &GetArtistFestivalsRequest{ArtistID: "slug-festival-artist"}
	resp, err := s.handler.GetArtistFestivalsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(1, resp.Body.Count)
}

func (s *FestivalHandlerIntegrationSuite) TestGetArtistFestivals_ArtistNotFound() {
	req := &GetArtistFestivalsRequest{ArtistID: "99999"}
	_, err := s.handler.GetArtistFestivalsHandler(s.deps.Ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

func (s *FestivalHandlerIntegrationSuite) TestGetArtistFestivals_Empty() {
	artistID := s.createArtistViaArtistService("No Festivals Artist")

	req := &GetArtistFestivalsRequest{ArtistID: fmt.Sprintf("%d", artistID)}
	resp, err := s.handler.GetArtistFestivalsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(0, resp.Body.Count)
}
