package catalog

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

type ArtistHandlerIntegrationSuite struct {
	suite.Suite
	deps     *testhelpers.IntegrationDeps
	handler  *ArtistHandler
	bandcamp *refusingBandcampTransport
}

// SetupSuite gives the artist service a Bandcamp resolver whose every request
// is refused in-process. An update that sets a Bandcamp profile still
// dispatches the background resolve the way production does; the resolve just
// cannot reach bandcamp.com.
func (s *ArtistHandlerIntegrationSuite) SetupSuite() {
	s.deps = testhelpers.SetupIntegrationDeps(s.T())
	s.bandcamp = &refusingBandcampTransport{}
	s.deps.ArtistService.SetBandcampResolver(
		catalog.NewBandcampProfileResolverWithClient(&http.Client{Transport: s.bandcamp}),
	)
	s.handler = NewArtistHandler(s.deps.ArtistService, s.deps.AuditLogService, nil, nil)
}

func (s *ArtistHandlerIntegrationSuite) TearDownTest() {
	testhelpers.CleanupTables(s.deps.DB)
}

func (s *ArtistHandlerIntegrationSuite) TearDownSuite() {
	s.deps.TestDB.Cleanup()
}

func TestArtistHandlerIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	suite.Run(t, new(ArtistHandlerIntegrationSuite))
}

// createArtistWithSlug creates an artist using the service (which generates a slug)
func (s *ArtistHandlerIntegrationSuite) createArtistViaService(name string) uint {
	resp, err := s.deps.ArtistService.CreateArtist(&contracts.CreateArtistRequest{Name: name})
	s.Require().NoError(err)
	return resp.ID
}

// createArtistWithCity creates an artist with city and state via raw insert + slug
func (s *ArtistHandlerIntegrationSuite) createArtistWithCity(name, city, state string) *catalogm.Artist {
	artist := &catalogm.Artist{
		Name:  name,
		City:  &city,
		State: &state,
	}
	s.deps.DB.Create(artist)
	// Set a slug so slug-based lookups work
	slug := fmt.Sprintf("%s-slug", name)
	s.deps.DB.Model(artist).Update("slug", slug)
	return artist
}

// --- SearchArtistsHandler ---

func (s *ArtistHandlerIntegrationSuite) TestSearchArtists_Success() {
	s.createArtistViaService("Radiohead")
	s.createArtistViaService("Radio Moscow")
	s.createArtistViaService("Unrelated Band")

	req := &SearchArtistsRequest{Query: "radio"}
	resp, err := s.handler.SearchArtistsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.GreaterOrEqual(resp.Body.Count, 2)
}

func (s *ArtistHandlerIntegrationSuite) TestSearchArtists_NoResults() {
	s.createArtistViaService("Radiohead")

	req := &SearchArtistsRequest{Query: "zzzznonexistent"}
	resp, err := s.handler.SearchArtistsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(0, resp.Body.Count)
}

// createArtistWithUpcomingShow creates an artist and gives it an upcoming approved show
func (s *ArtistHandlerIntegrationSuite) createArtistWithUpcomingShow(name string) uint {
	artistID := s.createArtistViaService(name)
	user := testhelpers.CreateTestUser(s.deps.DB)
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, fmt.Sprintf("Venue for %s", name), "Phoenix", "AZ")

	show := &catalogm.Show{
		Title:       fmt.Sprintf("Show for %s", name),
		EventDate:   time.Now().UTC().AddDate(0, 0, 30),
		City:        testhelpers.StringPtr("Phoenix"),
		State:       testhelpers.StringPtr("AZ"),
		Status:      catalogm.ShowStatusApproved,
		SubmittedBy: &user.ID,
	}
	s.deps.DB.Create(show)
	s.deps.DB.Exec("INSERT INTO show_venues (show_id, venue_id) VALUES (?, ?)", show.ID, venue.ID)
	s.deps.DB.Exec("INSERT INTO show_artists (show_id, artist_id, position, set_type) VALUES (?, ?, 0, 'headliner')", show.ID, artistID)
	return artistID
}

// --- ListArtistsHandler ---

func (s *ArtistHandlerIntegrationSuite) TestListArtists_Success() {
	s.createArtistWithUpcomingShow("Artist A")
	s.createArtistWithUpcomingShow("Artist B")
	s.createArtistWithUpcomingShow("Artist C")

	req := &ListArtistsRequest{}
	resp, err := s.handler.ListArtistsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.GreaterOrEqual(resp.Body.Total, int64(3))
	// Should include upcoming show counts
	s.GreaterOrEqual(resp.Body.Artists[0].UpcomingShowCount, 1)
}

func (s *ArtistHandlerIntegrationSuite) TestListArtists_Empty() {
	// Artists without upcoming shows should not appear
	s.createArtistViaService("No Shows Artist")

	req := &ListArtistsRequest{}
	resp, err := s.handler.ListArtistsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(int64(0), resp.Body.Total)
}

func (s *ArtistHandlerIntegrationSuite) TestListArtists_CityFilter() {
	// Create artist with city + upcoming show
	artist := s.createArtistWithCity("Phoenix Band", "Phoenix", "AZ")
	s.createArtistWithCity("Tucson Band", "Tucson", "AZ")

	// Give Phoenix Band an upcoming show
	user := testhelpers.CreateTestUser(s.deps.DB)
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "PHX Venue", "Phoenix", "AZ")
	show := &catalogm.Show{
		Title:       "PHX Show",
		EventDate:   time.Now().UTC().AddDate(0, 0, 30),
		City:        testhelpers.StringPtr("Phoenix"),
		State:       testhelpers.StringPtr("AZ"),
		Status:      catalogm.ShowStatusApproved,
		SubmittedBy: &user.ID,
	}
	s.deps.DB.Create(show)
	s.deps.DB.Exec("INSERT INTO show_venues (show_id, venue_id) VALUES (?, ?)", show.ID, venue.ID)
	s.deps.DB.Exec("INSERT INTO show_artists (show_id, artist_id, position, set_type) VALUES (?, ?, 0, 'headliner')", show.ID, artist.ID)

	req := &ListArtistsRequest{City: "Phoenix"}
	resp, err := s.handler.ListArtistsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(int64(1), resp.Body.Total)
	s.Equal("Phoenix Band", resp.Body.Artists[0].Name)
}

// --- ListArtists with Tag Filter (PSY-495) ---

// tagArtist is a low-level helper that tags an existing artist with the given
// tag slug, creating the tag row and entity_tags row if needed. It does NOT
// bump tags.usage_count — PSY-495 tests only exercise the tag-filter query
// path, not the count-rollup trigger.
func (s *ArtistHandlerIntegrationSuite) tagArtist(artistID uint, tagSlug string) {
	// upsert tag
	var tag catalogm.Tag
	if err := s.deps.DB.Where("slug = ?", tagSlug).First(&tag).Error; err != nil {
		tag = catalogm.Tag{
			Name:     tagSlug,
			Slug:     tagSlug,
			Category: catalogm.TagCategoryGenre,
		}
		s.Require().NoError(s.deps.DB.Create(&tag).Error)
	}

	// need an AddedByUserID: grab or create a throwaway user
	adder := testhelpers.CreateTestUser(s.deps.DB)

	entityTag := catalogm.EntityTag{
		TagID:         tag.ID,
		EntityType:    catalogm.TagEntityArtist,
		EntityID:      artistID,
		AddedByUserID: &adder.ID,
	}
	s.Require().NoError(s.deps.DB.Create(&entityTag).Error)
}

// TestListArtists_TagFilter_DropsActivityGate is the PSY-495 contract.
// Without a tag filter, /artists gates on "has upcoming shows". With a tag
// filter engaged, we follow the Bandcamp model — every artist tagged `X`
// surfaces, active or not. Facet-chip count parity is what the fix is for.
func (s *ArtistHandlerIntegrationSuite) TestListArtists_TagFilter_DropsActivityGate() {
	// Three artists tagged `punk`: one with an upcoming show, two without
	activeID := s.createArtistWithUpcomingShow("Punk Active Band")
	inactiveID1 := s.createArtistViaService("Punk Dormant One")
	inactiveID2 := s.createArtistViaService("Punk Dormant Two")

	s.tagArtist(activeID, "punk")
	s.tagArtist(inactiveID1, "punk")
	s.tagArtist(inactiveID2, "punk")

	// One artist tagged `rock` to make sure the filter actually narrows
	s.createArtistWithUpcomingShow("Rock Noise")

	// With no tag filter: default activity gate applies → only the active
	// punk band and the rock band show up (2 total)
	unfiltered, err := s.handler.ListArtistsHandler(s.deps.Ctx, &ListArtistsRequest{})
	s.Require().NoError(err)
	s.Equal(int64(2), unfiltered.Body.Total, "unfiltered list should exclude dormant artists")

	// With tags=punk: activity gate drops → all 3 punk-tagged artists
	// surface regardless of upcoming-show status (facet count parity)
	req := &ListArtistsRequest{Tags: "punk"}
	resp, err := s.handler.ListArtistsHandler(s.deps.Ctx, req)
	s.Require().NoError(err)
	s.Equal(int64(3), resp.Body.Total, "tag-filtered list must return all 3 punk artists")

	// Sort order: upcoming_show_count DESC, then name ASC. The active band
	// sits first; the two dormant ones follow in alphabetical order.
	s.Equal("Punk Active Band", resp.Body.Artists[0].Name)
	s.Equal(1, resp.Body.Artists[0].UpcomingShowCount)
	s.Equal("Punk Dormant One", resp.Body.Artists[1].Name)
	s.Equal(0, resp.Body.Artists[1].UpcomingShowCount)
	s.Equal("Punk Dormant Two", resp.Body.Artists[2].Name)
	s.Equal(0, resp.Body.Artists[2].UpcomingShowCount)
}

// TestListArtists_TagFilter_SurfacesLastShowDate verifies that evergreen mode
// populates `last_show_date` for dormant artists so cards can render a
// "no upcoming shows · last show <Mon Year>" affordance.
func (s *ArtistHandlerIntegrationSuite) TestListArtists_TagFilter_SurfacesLastShowDate() {
	dormantID := s.createArtistViaService("Old Shoegaze Band")
	// Give the dormant artist a past approved show 400 days ago
	user := testhelpers.CreateTestUser(s.deps.DB)
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Past Venue", "Phoenix", "AZ")
	pastShow := &catalogm.Show{
		Title:       "Past Gig",
		EventDate:   time.Now().UTC().AddDate(0, 0, -400),
		City:        testhelpers.StringPtr("Phoenix"),
		State:       testhelpers.StringPtr("AZ"),
		Status:      catalogm.ShowStatusApproved,
		SubmittedBy: &user.ID,
	}
	s.deps.DB.Create(pastShow)
	s.deps.DB.Exec("INSERT INTO show_venues (show_id, venue_id) VALUES (?, ?)", pastShow.ID, venue.ID)
	s.deps.DB.Exec("INSERT INTO show_artists (show_id, artist_id, position, set_type) VALUES (?, ?, 0, 'headliner')", pastShow.ID, dormantID)

	s.tagArtist(dormantID, "shoegaze")

	resp, err := s.handler.ListArtistsHandler(s.deps.Ctx, &ListArtistsRequest{Tags: "shoegaze"})
	s.Require().NoError(err)
	s.Equal(int64(1), resp.Body.Total)
	s.Equal("Old Shoegaze Band", resp.Body.Artists[0].Name)
	s.Equal(0, resp.Body.Artists[0].UpcomingShowCount)
	s.Require().NotNil(resp.Body.Artists[0].LastShowDate, "last_show_date should populate for dormant artists in evergreen mode")
}

// --- GetArtistHandler ---

func (s *ArtistHandlerIntegrationSuite) TestGetArtist_ByID() {
	id := s.createArtistViaService("The National")

	req := &GetArtistRequest{ArtistID: fmt.Sprintf("%d", id)}
	resp, err := s.handler.GetArtistHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("The National", resp.Body.Name)
}

func (s *ArtistHandlerIntegrationSuite) TestGetArtist_BySlug() {
	s.createArtistViaService("The National")

	req := &GetArtistRequest{ArtistID: "the-national"}
	resp, err := s.handler.GetArtistHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("The National", resp.Body.Name)
}

func (s *ArtistHandlerIntegrationSuite) TestGetArtist_NotFound() {
	req := &GetArtistRequest{ArtistID: "99999"}
	_, err := s.handler.GetArtistHandler(s.deps.Ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

// --- GetArtistShowsHandler ---

func (s *ArtistHandlerIntegrationSuite) TestGetArtistShows_Success() {
	artistID := s.createArtistViaService("Show Artist")
	s.bookArtist(artistID, "Future Gig", 30)

	req := &GetArtistShowsRequest{ArtistID: fmt.Sprintf("%d", artistID), TimeFilter: "upcoming"}
	resp, err := s.handler.GetArtistShowsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(int64(1), resp.Body.Total)
	s.Equal("Future Gig", resp.Body.Shows[0].Title)
}

func (s *ArtistHandlerIntegrationSuite) TestGetArtistShows_Empty() {
	artistID := s.createArtistViaService("Lonely Artist")

	req := &GetArtistShowsRequest{ArtistID: fmt.Sprintf("%d", artistID), TimeFilter: "upcoming"}
	resp, err := s.handler.GetArtistShowsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(int64(0), resp.Body.Total)
}

func (s *ArtistHandlerIntegrationSuite) TestGetArtistShows_BySlug() {
	artistID := s.createArtistViaService("Slug Artist")
	s.bookArtist(artistID, "Slug Show", 30)

	req := &GetArtistShowsRequest{ArtistID: "slug-artist", TimeFilter: "upcoming"}
	resp, err := s.handler.GetArtistShowsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(int64(1), resp.Body.Total)
}

func (s *ArtistHandlerIntegrationSuite) TestGetArtistShows_NotFound() {
	req := &GetArtistShowsRequest{ArtistID: "99999", TimeFilter: "upcoming"}
	_, err := s.handler.GetArtistShowsHandler(s.deps.Ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

// bookArtist creates an approved show `daysOut` days from now, at a venue, with
// the artist on the bill, and returns it. The three-row shape is what every
// artist-shows assertion in this file needs.
func (s *ArtistHandlerIntegrationSuite) bookArtist(artistID uint, title string, daysOut int) *catalogm.Show {
	user := testhelpers.CreateTestUser(s.deps.DB)
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, fmt.Sprintf("%s Venue", title), "Phoenix", "AZ")
	show := &catalogm.Show{
		Title:       title,
		EventDate:   time.Now().UTC().AddDate(0, 0, daysOut),
		City:        testhelpers.StringPtr("Phoenix"),
		State:       testhelpers.StringPtr("AZ"),
		Status:      catalogm.ShowStatusApproved,
		SubmittedBy: &user.ID,
	}
	s.deps.DB.Create(show)
	s.deps.DB.Exec("INSERT INTO show_venues (show_id, venue_id) VALUES (?, ?)", show.ID, venue.ID)
	s.deps.DB.Exec("INSERT INTO show_artists (show_id, artist_id, position, set_type) VALUES (?, ?, 0, 'headliner')", show.ID, artistID)
	return show
}

// The envelope has to echo the window the server actually used, not the window
// the caller typed: a client computing "is there a next page" from its own
// request cannot see the handler's default-limit substitution (PSY-1751).
func (s *ArtistHandlerIntegrationSuite) TestGetArtistShows_EchoesTheWindowActuallyUsed() {
	artistID := s.createArtistViaService("Echo Artist")
	for i := 0; i < 3; i++ {
		s.bookArtist(artistID, fmt.Sprintf("Echo Show %d", i), 7+i)
	}

	req := &GetArtistShowsRequest{
		ArtistID:   fmt.Sprintf("%d", artistID),
		Limit:      2,
		Offset:     2,
		TimeFilter: "upcoming",
	}
	resp, err := s.handler.GetArtistShowsHandler(s.deps.Ctx, req)
	s.Require().NoError(err)
	s.Equal(2, resp.Body.Limit)
	s.Equal(2, resp.Body.Offset)
	s.Equal(0, resp.Body.Year)
	s.Equal(int64(3), resp.Body.Total, "total spans every page, not just this one")
	s.Len(resp.Body.Shows, 1, "the third show is the whole last page")

	// An omitted limit is substituted server-side, and the echo must say 20
	// rather than the 0 the caller sent.
	defaulted, err := s.handler.GetArtistShowsHandler(s.deps.Ctx, &GetArtistShowsRequest{
		ArtistID: fmt.Sprintf("%d", artistID), TimeFilter: "upcoming",
	})
	s.Require().NoError(err)
	s.Equal(20, defaulted.Body.Limit)
	s.Equal(0, defaulted.Body.Offset)
}

// --- GetArtistShowYearsHandler ---

func (s *ArtistHandlerIntegrationSuite) TestGetArtistShowYears_ResolvesBySlugAndEchoesFilter() {
	artistID := s.createArtistViaService("Years Artist")
	s.bookArtist(artistID, "Years Show", 14)

	resp, err := s.handler.GetArtistShowYearsHandler(s.deps.Ctx, &GetArtistShowYearsRequest{
		ArtistID: "years-artist", TimeFilter: "upcoming",
	})
	s.Require().NoError(err)
	s.Equal(artistID, resp.Body.ArtistID, "the slug must resolve to the same artist the list uses")
	s.Equal("upcoming", resp.Body.TimeFilter)
	s.Require().Len(resp.Body.Years, 1)
	s.Equal(int64(1), resp.Body.Years[0].Count)

	// An omitted time_filter must land on the same default the list uses, or the
	// picker and the list it drives would be counting different sets.
	defaulted, err := s.handler.GetArtistShowYearsHandler(s.deps.Ctx, &GetArtistShowYearsRequest{
		ArtistID: fmt.Sprintf("%d", artistID),
	})
	s.Require().NoError(err)
	s.Equal("upcoming", defaulted.Body.TimeFilter)
	s.Equal(resp.Body.Years, defaulted.Body.Years)
}

func (s *ArtistHandlerIntegrationSuite) TestGetArtistShowYears_ArtistNotFound() {
	_, err := s.handler.GetArtistShowYearsHandler(s.deps.Ctx, &GetArtistShowYearsRequest{
		ArtistID: "no-such-artist-slug", TimeFilter: "all",
	})
	testhelpers.AssertHumaError(s.T(), err, 404)
}

// --- GetArtistShowMonthsHandler (PSY-1842) ---

func (s *ArtistHandlerIntegrationSuite) TestGetArtistShowMonths_ResolvesBySlugAndEchoesFilter() {
	artistID := s.createArtistViaService("Months Artist")
	s.bookArtist(artistID, "Months Show", 14)

	resp, err := s.handler.GetArtistShowMonthsHandler(s.deps.Ctx, &GetArtistShowMonthsRequest{
		ArtistID: "months-artist", TimeFilter: "upcoming",
	})
	s.Require().NoError(err)
	s.Equal(artistID, resp.Body.ArtistID, "the slug must resolve to the same artist the list uses")
	s.Equal("upcoming", resp.Body.TimeFilter)
	s.Require().Len(resp.Body.Months, 1)
	s.Equal(int64(1), resp.Body.Months[0].Count)
	s.GreaterOrEqual(resp.Body.Months[0].Month, 1)
	s.LessOrEqual(resp.Body.Months[0].Month, 12)

	// Same default as the list and the year picker. The labels this drives sit on
	// the pager for a specific set of rows; counted under a different filter they
	// would name months the pager is not paging.
	defaulted, err := s.handler.GetArtistShowMonthsHandler(s.deps.Ctx, &GetArtistShowMonthsRequest{
		ArtistID: fmt.Sprintf("%d", artistID),
	})
	s.Require().NoError(err)
	s.Equal("upcoming", defaulted.Body.TimeFilter)
	s.Equal(resp.Body.Months, defaulted.Body.Months)
}

// The cache policy must match the venue twin's exactly: both histograms label the
// same shared pager, so a difference here would be a difference in how stale a
// page label may be depending on which archive the reader opened.
func (s *ArtistHandlerIntegrationSuite) TestGetArtistShowMonths_CarriesTheSameCachePolicyAsTheVenueTwin() {
	artistID := s.createArtistViaService("Cached Months Artist")
	s.bookArtist(artistID, "Cached Months Show", 14)

	resp, err := s.handler.GetArtistShowMonthsHandler(s.deps.Ctx, &GetArtistShowMonthsRequest{
		ArtistID: fmt.Sprintf("%d", artistID), TimeFilter: "upcoming",
	})
	s.Require().NoError(err)
	s.Equal(showMonthHistogramCacheControl, resp.CacheControl)
}

func (s *ArtistHandlerIntegrationSuite) TestGetArtistShowMonths_ArtistNotFound() {
	_, err := s.handler.GetArtistShowMonthsHandler(s.deps.Ctx, &GetArtistShowMonthsRequest{
		ArtistID: "no-such-artist-slug", TimeFilter: "all",
	})
	testhelpers.AssertHumaError(s.T(), err, 404)
}

// --- DeleteArtistHandler ---

func (s *ArtistHandlerIntegrationSuite) TestDeleteArtist_Success() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	artistID := s.createArtistViaService("Deletable Artist")

	ctx := testhelpers.CtxWithUser(user)
	req := &DeleteArtistRequest{ArtistID: fmt.Sprintf("%d", artistID)}
	_, err := s.handler.DeleteArtistHandler(ctx, req)
	s.NoError(err)

	// Verify artist is gone
	getReq := &GetArtistRequest{ArtistID: fmt.Sprintf("%d", artistID)}
	_, err = s.handler.GetArtistHandler(s.deps.Ctx, getReq)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

func (s *ArtistHandlerIntegrationSuite) TestDeleteArtist_HasShows() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Show Venue", "Phoenix", "AZ")
	artistID := s.createArtistViaService("Busy Artist")

	show := &catalogm.Show{
		Title:       "Active Show",
		EventDate:   time.Now().UTC().AddDate(0, 0, 30),
		City:        testhelpers.StringPtr("Phoenix"),
		State:       testhelpers.StringPtr("AZ"),
		Status:      catalogm.ShowStatusApproved,
		SubmittedBy: &user.ID,
	}
	s.deps.DB.Create(show)
	s.deps.DB.Exec("INSERT INTO show_venues (show_id, venue_id) VALUES (?, ?)", show.ID, venue.ID)
	s.deps.DB.Exec("INSERT INTO show_artists (show_id, artist_id, position, set_type) VALUES (?, ?, 0, 'headliner')", show.ID, artistID)

	ctx := testhelpers.CtxWithUser(user)
	req := &DeleteArtistRequest{ArtistID: fmt.Sprintf("%d", artistID)}
	_, err := s.handler.DeleteArtistHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 409)
}

func (s *ArtistHandlerIntegrationSuite) TestDeleteArtist_NotFound() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(user)
	req := &DeleteArtistRequest{ArtistID: "99999"}

	_, err := s.handler.DeleteArtistHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

// --- AdminUpdateArtistHandler ---

func (s *ArtistHandlerIntegrationSuite) TestAdminUpdateArtist_Success() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	artistID := s.createArtistViaService("Original Name")

	ctx := testhelpers.CtxWithUser(admin)
	newName := "Updated Name"
	req := &AdminUpdateArtistRequest{ArtistID: fmt.Sprintf("%d", artistID)}
	req.Body.Name = &newName

	resp, err := s.handler.AdminUpdateArtistHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("Updated Name", resp.Body.Name)
}

func (s *ArtistHandlerIntegrationSuite) TestAdminUpdateArtist_SocialLinks() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	artistID := s.createArtistViaService("Social Artist")

	ctx := testhelpers.CtxWithUser(admin)
	instagram := "https://instagram.com/artist"
	website := "https://artist.com"
	req := &AdminUpdateArtistRequest{ArtistID: fmt.Sprintf("%d", artistID)}
	req.Body.Instagram = &instagram
	req.Body.Website = &website

	resp, err := s.handler.AdminUpdateArtistHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.NotNil(resp.Body.Social.Instagram)
	s.Equal("https://instagram.com/artist", *resp.Body.Social.Instagram)
	s.NotNil(resp.Body.Social.Website)
	s.Equal("https://artist.com", *resp.Body.Social.Website)
}

// TestAdminUpdateArtist_RefusesUserinfo: artists reach the same shared social
// validator a crew tag does, so the userinfo rule covers this column too and
// the refused value leaves the row alone.
func (s *ArtistHandlerIntegrationSuite) TestAdminUpdateArtist_RefusesUserinfo() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	artistID := s.createArtistViaService("Userinfo Artist")

	ctx := testhelpers.CtxWithUser(admin)
	userinfo := "https://evil.test@instagram.com/artist"
	req := &AdminUpdateArtistRequest{ArtistID: fmt.Sprintf("%d", artistID)}
	req.Body.Instagram = &userinfo

	_, err := s.handler.AdminUpdateArtistHandler(ctx, req)
	s.Require().Error(err)
	s.Contains(err.Error(), "must not carry a username before the host")

	var stored catalogm.Artist
	s.Require().NoError(s.deps.DB.First(&stored, artistID).Error)
	s.Nil(stored.Social.Instagram)
}

func (s *ArtistHandlerIntegrationSuite) TestAdminUpdateArtist_NotFound() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(admin)
	newName := "New Name"
	req := &AdminUpdateArtistRequest{ArtistID: "99999"}
	req.Body.Name = &newName

	_, err := s.handler.AdminUpdateArtistHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

// --- UpdateArtistBandcampHandler ---

func (s *ArtistHandlerIntegrationSuite) TestUpdateBandcamp_AdminSuccess() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	artistID := s.createArtistViaService("Bandcamp Artist")

	ctx := testhelpers.CtxWithUser(admin)
	url := "https://artist.bandcamp.com/album/cool-album"
	req := &UpdateArtistBandcampRequest{ArtistID: fmt.Sprintf("%d", artistID)}
	req.Body.BandcampEmbedURL = &url

	resp, err := s.handler.UpdateArtistBandcampHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.NotNil(resp.Body.BandcampEmbedURL)
	s.Equal(url, *resp.Body.BandcampEmbedURL)
	// Profile URL should also be set
	s.NotNil(resp.Body.Social.Bandcamp)
	s.Equal("https://artist.bandcamp.com", *resp.Body.Social.Bandcamp)
}

func (s *ArtistHandlerIntegrationSuite) TestUpdateBandcamp_ClearURL() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	artistID := s.createArtistViaService("Clearable Artist")

	// First set a bandcamp URL
	ctx := testhelpers.CtxWithUser(admin)
	url := "https://artist.bandcamp.com/album/cool-album"
	setReq := &UpdateArtistBandcampRequest{ArtistID: fmt.Sprintf("%d", artistID)}
	setReq.Body.BandcampEmbedURL = &url
	_, err := s.handler.UpdateArtistBandcampHandler(ctx, setReq)
	s.NoError(err)

	// Now clear it
	empty := ""
	clearReq := &UpdateArtistBandcampRequest{ArtistID: fmt.Sprintf("%d", artistID)}
	clearReq.Body.BandcampEmbedURL = &empty

	resp, err := s.handler.UpdateArtistBandcampHandler(ctx, clearReq)
	s.NoError(err)
	s.NotNil(resp)
	s.Nil(resp.Body.BandcampEmbedURL)
}

func (s *ArtistHandlerIntegrationSuite) TestUpdateBandcamp_NotFound() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(admin)
	url := "https://artist.bandcamp.com/album/cool-album"
	req := &UpdateArtistBandcampRequest{ArtistID: "99999"}
	req.Body.BandcampEmbedURL = &url

	_, err := s.handler.UpdateArtistBandcampHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}

// TestBandcampResolve_RefusedInProcess shows the service resolves Bandcamp
// profiles through the refusing transport SetupSuite installed: a resolve for
// an artist with no embed reaches that transport, every request is refused, and
// the embed stays unset.
func (s *ArtistHandlerIntegrationSuite) TestBandcampResolve_RefusedInProcess() {
	artistID := s.createArtistViaService("Resolve Refused Artist")
	before := s.bandcamp.refused.Load()

	s.deps.ArtistService.FillProfileResolvedEmbedFromBandcamp(artistID, "https://artist.bandcamp.com")

	s.Eventually(func() bool { return s.bandcamp.refused.Load() > before },
		5*time.Second, 10*time.Millisecond,
		"the background resolve must reach the suite's refusing transport")

	var artist catalogm.Artist
	s.Require().NoError(s.deps.DB.First(&artist, artistID).Error)
	s.Nil(artist.BandcampEmbedURL)
}

// --- UpdateArtistSpotifyHandler ---

func (s *ArtistHandlerIntegrationSuite) TestUpdateSpotify_AdminSuccess() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	artistID := s.createArtistViaService("Spotify Artist")

	ctx := testhelpers.CtxWithUser(admin)
	url := "https://open.spotify.com/artist/0WThQFCFaU1YR5s0bNLvtP"
	req := &UpdateArtistSpotifyRequest{ArtistID: fmt.Sprintf("%d", artistID)}
	req.Body.SpotifyURL = &url

	resp, err := s.handler.UpdateArtistSpotifyHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.NotNil(resp.Body.Social.Spotify)
	s.Equal(url, *resp.Body.Social.Spotify)
}

func (s *ArtistHandlerIntegrationSuite) TestUpdateSpotify_ClearURL() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	artistID := s.createArtistViaService("Spotify Clear Artist")

	ctx := testhelpers.CtxWithUser(admin)
	url := "https://open.spotify.com/artist/0WThQFCFaU1YR5s0bNLvtP"
	setReq := &UpdateArtistSpotifyRequest{ArtistID: fmt.Sprintf("%d", artistID)}
	setReq.Body.SpotifyURL = &url
	_, err := s.handler.UpdateArtistSpotifyHandler(ctx, setReq)
	s.NoError(err)

	// Clear
	empty := ""
	clearReq := &UpdateArtistSpotifyRequest{ArtistID: fmt.Sprintf("%d", artistID)}
	clearReq.Body.SpotifyURL = &empty

	resp, err := s.handler.UpdateArtistSpotifyHandler(ctx, clearReq)
	s.NoError(err)
	s.NotNil(resp)
	s.Nil(resp.Body.Social.Spotify)
}

func (s *ArtistHandlerIntegrationSuite) TestUpdateSpotify_NotFound() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(admin)
	url := "https://open.spotify.com/artist/0WThQFCFaU1YR5s0bNLvtP"
	req := &UpdateArtistSpotifyRequest{ArtistID: "99999"}
	req.Body.SpotifyURL = &url

	_, err := s.handler.UpdateArtistSpotifyHandler(ctx, req)
	testhelpers.AssertHumaError(s.T(), err, 404)
}
