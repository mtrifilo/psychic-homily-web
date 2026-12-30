package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"
	"github.com/stretchr/testify/suite"

	"psychic-homily-backend/internal/api/handlers/shared"
	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
)

type ShowHandlerIntegrationSuite struct {
	suite.Suite
	deps    *testhelpers.IntegrationDeps
	handler *ShowHandler
}

func (s *ShowHandlerIntegrationSuite) SetupSuite() {
	s.deps = testhelpers.SetupIntegrationDeps(s.T())
	s.handler = NewShowHandler(
		s.deps.ShowService,
		s.deps.ShowService,
		s.deps.ShowService,
		s.deps.SavedShowService,
		s.deps.DiscordService,
		s.deps.ExtractionService,
		nil, // revisionService — not exercised in integration tests
		testhelpers.AllShowsVisible(),
		s.deps.AuditLogService,
	)
}

func (s *ShowHandlerIntegrationSuite) TearDownTest() {
	testhelpers.CleanupTables(s.deps.DB)
}

func (s *ShowHandlerIntegrationSuite) TearDownSuite() {
	s.deps.TestDB.Cleanup()
}

func TestShowHandlerIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration test")
	}
	suite.Run(t, new(ShowHandlerIntegrationSuite))
}

// --- CreateShowHandler ---

func (s *ShowHandlerIntegrationSuite) TestCreateShow_Success() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Valley Bar", "Phoenix", "AZ")

	ctx := testhelpers.CtxWithUser(user)
	title := "New Show"
	req := &CreateShowRequest{}
	req.Body.Title = &title
	req.Body.EventDate = time.Now().UTC().AddDate(0, 0, 14)
	req.Body.City = "Phoenix"
	req.Body.State = "AZ"
	req.Body.Venues = []Venue{{ID: &venue.ID}}
	req.Body.Artists = []Artist{{Name: testhelpers.StringPtr("Test Artist")}}

	resp, err := s.handler.CreateShowHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("New Show", resp.Body.Title)
	// Shows with verified venues are auto-approved
	s.Equal("approved", resp.Body.Status)
}

// The auto-save lands in saved_shows for a session submitter and not for an
// API-token principal.
func (s *ShowHandlerIntegrationSuite) TestCreateShow_AutoSavesOnlyForASession() {
	cases := []struct {
		name      string
		ctx       func(*authm.User) context.Context
		wantSaved bool
	}{
		{"api token", testhelpers.CtxWithAPIToken, false},
		{"session", func(u *authm.User) context.Context { return testhelpers.CtxWithSession(u, time.Now()) }, true},
	}
	for _, tc := range cases {
		s.Run(tc.name, func() {
			user := testhelpers.CreateTestUser(s.deps.DB)
			venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Valley Bar "+tc.name, "Phoenix", "AZ")
			title := "Saved Or Not " + tc.name
			req := &CreateShowRequest{}
			req.Body.Title = &title
			req.Body.EventDate = time.Now().UTC().AddDate(0, 0, 14)
			req.Body.City = "Phoenix"
			req.Body.State = "AZ"
			req.Body.Venues = []Venue{{ID: &venue.ID}}
			req.Body.Artists = []Artist{{Name: testhelpers.StringPtr("Saved Or Not Artist " + tc.name)}}

			resp, err := s.handler.CreateShowHandler(tc.ctx(user), req)
			s.Require().NoError(err)

			saved, err := s.deps.SavedShowService.IsShowSaved(user.ID, resp.Body.ID)
			s.Require().NoError(err)
			s.Equal(tc.wantSaved, saved)
		})
	}
}

func (s *ShowHandlerIntegrationSuite) TestCreateShow_AdminAutoApproved() {
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Valley Bar", "Phoenix", "AZ")

	ctx := testhelpers.CtxWithUser(admin)
	title := "Admin Show"
	req := &CreateShowRequest{}
	req.Body.Title = &title
	req.Body.EventDate = time.Now().UTC().AddDate(0, 0, 14)
	req.Body.City = "Phoenix"
	req.Body.State = "AZ"
	req.Body.Venues = []Venue{{ID: &venue.ID}}
	req.Body.Artists = []Artist{{Name: testhelpers.StringPtr("Test Artist")}}

	resp, err := s.handler.CreateShowHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("approved", resp.Body.Status)
}

func (s *ShowHandlerIntegrationSuite) TestCreateShow_UnverifiedEmailBlocked() {
	user := &authm.User{
		Email:         testhelpers.StringPtr("unverified@test.com"),
		FirstName:     testhelpers.StringPtr("Test"),
		LastName:      testhelpers.StringPtr("User"),
		IsActive:      true,
		EmailVerified: false,
	}
	s.deps.DB.Create(user)

	ctx := testhelpers.CtxWithUser(user)
	title := "Blocked Show"
	req := &CreateShowRequest{}
	req.Body.Title = &title
	req.Body.EventDate = time.Now().UTC().AddDate(0, 0, 14)
	req.Body.City = "Phoenix"
	req.Body.State = "AZ"
	req.Body.Venues = []Venue{{Name: testhelpers.StringPtr("Some Venue")}}
	req.Body.Artists = []Artist{{Name: testhelpers.StringPtr("Some Artist")}}

	_, err := s.handler.CreateShowHandler(ctx, req)
	s.Require().Error(err)
	// The specific status, not just any error: this request also names an
	// unverified venue, so a bare s.Error would pass on a later refusal and
	// stop proving that the verification gate fired at all.
	var se huma.StatusError
	s.Require().True(errors.As(err, &se))
	s.Equal(http.StatusForbidden, se.GetStatus())
}

// TestUpdateShow_RejectsTooManyArtists: PSY-1267 — the update path (no Resolve) caps
// the array in the handler, before any DB work, since an update can also create new
// artists (same outbound-enrichment amplification as create). Assert the specific
// 422 from the cap, NOT just any error: ShowID "1" doesn't exist, so without the cap
// the handler would fall through to a 404 and a bare s.Error would still pass
// (false-green) — the 422 status is what proves the cap fired first.
func (s *ShowHandlerIntegrationSuite) TestUpdateShow_RejectsTooManyArtists() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(user)

	req := &UpdateShowRequest{ShowID: "1"}
	artists := make([]Artist, maxShowArtists+1)
	for i := range artists {
		name := fmt.Sprintf("Artist %d", i)
		artists[i] = Artist{Name: &name}
	}
	req.Body.Artists = artists

	_, err := s.handler.UpdateShowHandler(ctx, req)
	s.Require().Error(err, "an update with more than %d artists must be rejected", maxShowArtists)
	var se huma.StatusError
	s.Require().ErrorAs(err, &se)
	s.Equal(http.StatusUnprocessableEntity, se.GetStatus(),
		"must be the cap 422, not a 404 fall-through (guards against the cap being removed)")
}

// --- GetShowHandler ---

func (s *ShowHandlerIntegrationSuite) TestGetShow_ByID() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Test Show")

	req := &GetShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	resp, err := s.handler.GetShowHandler(context.Background(), req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(show.ID, resp.Body.ID)
}

func (s *ShowHandlerIntegrationSuite) TestGetShow_NotFound() {
	req := &GetShowRequest{ShowID: "99999"}
	_, err := s.handler.GetShowHandler(context.Background(), req)
	s.Error(err)
}

func (s *ShowHandlerIntegrationSuite) TestGetShow_PendingShowSubmitterCanView() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreatePendingShow(s.deps.DB, user.ID, "Pending Show")

	ctx := testhelpers.CtxWithUser(user)
	req := &GetShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	resp, err := s.handler.GetShowHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("pending", resp.Body.Status)
}

func (s *ShowHandlerIntegrationSuite) TestGetShow_PendingShowOtherUserDenied() {
	submitter := testhelpers.CreateTestUser(s.deps.DB)
	other := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreatePendingShow(s.deps.DB, submitter.ID, "Pending Show")

	ctx := testhelpers.CtxWithUser(other)
	req := &GetShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	_, err := s.handler.GetShowHandler(ctx, req)
	s.Error(err)
}

// --- GetShowsHandler ---

func (s *ShowHandlerIntegrationSuite) TestGetShows_Success() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Show 1")
	testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Show 2")

	req := &GetShowsRequest{}
	resp, err := s.handler.GetShowsHandler(context.Background(), req)
	s.NoError(err)
	s.NotNil(resp)
	s.GreaterOrEqual(len(resp.Body.Shows), 2)
	s.GreaterOrEqual(resp.Body.Total, int64(2))
}

func (s *ShowHandlerIntegrationSuite) TestGetShows_Empty() {
	req := &GetShowsRequest{}
	resp, err := s.handler.GetShowsHandler(context.Background(), req)
	s.NoError(err)
	s.NotNil(resp)
	s.Empty(resp.Body.Shows)
	s.Equal(int64(0), resp.Body.Total)
}

// The point of PSY-1748: a caller that sends no limit gets a bounded page, not
// the whole approved table. Seeded past the default so "everything" and "one
// page" are distinguishable.
func (s *ShowHandlerIntegrationSuite) TestGetShows_OmittedLimitIsBounded() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	const seeded = defaultShowListLimit + 5
	for i := 0; i < seeded; i++ {
		testhelpers.CreateApprovedShow(s.deps.DB, user.ID, fmt.Sprintf("Bounded Show %02d", i))
	}

	resp, err := s.handler.GetShowsHandler(context.Background(), &GetShowsRequest{})
	s.NoError(err)
	s.Require().NotNil(resp)
	s.Len(resp.Body.Shows, defaultShowListLimit, "an omitted limit must not mean 'all rows'")
	s.Equal(defaultShowListLimit, resp.Body.Limit)
	// The total still describes the whole matching set, so the caller can tell
	// there is more without having asked for it.
	s.GreaterOrEqual(resp.Body.Total, int64(seeded))
}

// Offset walks the ordered list without repeating or dropping a row.
//
// Every seeded show is forced onto the SAME event_date, because that is the
// case offset paging gets wrong without a tiebreak: ordering by event_date
// alone leaves the order among tied rows implementation-defined, and Postgres
// is free to answer two OFFSET windows inconsistently, showing one row twice
// and another never. `shows.id ASC` is what closes it. Left to
// CreateApprovedShow's own `time.Now()` the dates would differ by microseconds
// and the test would pass with or without the fix.
func (s *ShowHandlerIntegrationSuite) TestGetShows_OffsetPagesWithoutOverlap() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	const seeded = 7
	for i := 0; i < seeded; i++ {
		testhelpers.CreateApprovedShow(s.deps.DB, user.ID, fmt.Sprintf("Paged Show %02d", i))
	}
	tied := time.Now().UTC().AddDate(0, 0, 7).Truncate(time.Hour)
	s.Require().NoError(
		s.deps.DB.Model(&catalogm.Show{}).
			Where("title LIKE ?", "Paged Show%").
			Update("event_date", tied).Error,
	)

	seen := make(map[uint]bool)
	for offset := 0; offset < seeded; offset += 3 {
		resp, err := s.handler.GetShowsHandler(context.Background(), &GetShowsRequest{
			Limit:  3,
			Offset: offset,
		})
		s.Require().NoError(err)
		s.Equal(int64(seeded), resp.Body.Total)
		for _, show := range resp.Body.Shows {
			s.False(seen[show.ID], "show %d returned on two pages", show.ID)
			seen[show.ID] = true
		}
	}
	s.Len(seen, seeded, "offset paging must reach every row exactly once")
}

// An offset past the end is an ordinary request under offset paging, not an
// error: empty page, real total.
func (s *ShowHandlerIntegrationSuite) TestGetShows_OffsetPastEndIsEmptyNotError() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Only Show")

	resp, err := s.handler.GetShowsHandler(context.Background(), &GetShowsRequest{
		Limit:  10,
		Offset: 5000,
	})
	s.NoError(err)
	s.Require().NotNil(resp)
	s.NotNil(resp.Body.Shows, "an empty page must serialize as [] rather than null")
	s.Empty(resp.Body.Shows)
	s.Equal(int64(1), resp.Body.Total)
}

// --- GetUpcomingShowsHandler ---

func (s *ShowHandlerIntegrationSuite) TestGetUpcomingShows_Success() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	testhelpers.CreateFutureApprovedShow(s.deps.DB, user.ID, "Future Show", 7)

	req := &GetUpcomingShowsRequest{Timezone: "UTC", Limit: 50}
	resp, err := s.handler.GetUpcomingShowsHandler(context.Background(), req)
	s.NoError(err)
	s.NotNil(resp)
	s.GreaterOrEqual(len(resp.Body.Shows), 1)
}

func (s *ShowHandlerIntegrationSuite) TestGetUpcomingShows_ExcludesPast() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	testhelpers.CreatePastApprovedShow(s.deps.DB, user.ID, "Past Show", 30)

	req := &GetUpcomingShowsRequest{Timezone: "UTC", Limit: 50}
	resp, err := s.handler.GetUpcomingShowsHandler(context.Background(), req)
	s.NoError(err)
	// Past shows should not appear
	for _, show := range resp.Body.Shows {
		s.NotEqual("Past Show", show.Title)
	}
}

func (s *ShowHandlerIntegrationSuite) TestGetUpcomingShows_Empty() {
	req := &GetUpcomingShowsRequest{Timezone: "UTC", Limit: 50}
	resp, err := s.handler.GetUpcomingShowsHandler(context.Background(), req)
	s.NoError(err)
	s.Empty(resp.Body.Shows)
}

// --- UpdateShowHandler ---

func (s *ShowHandlerIntegrationSuite) TestUpdateShow_OwnerSuccess() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Original Title")

	ctx := testhelpers.CtxWithUser(user)
	newTitle := "Updated Title"
	req := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	req.Body.Title = &newTitle

	resp, err := s.handler.UpdateShowHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("Updated Title", resp.Body.Title)
}

// TestCreateShow_CarriesShowTimes covers the handler-level wiring of
// doors_at/music_at from the request body into the service request. Without
// this, both lines can be deleted and the whole suite still passes: the API
// would accept the fields, return 200, and silently discard them.
func (s *ShowHandlerIntegrationSuite) TestCreateShow_CarriesShowTimes() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Valley Bar", "Phoenix", "AZ")

	eventDate := time.Now().UTC().AddDate(0, 0, 14)
	doors := eventDate.Add(-time.Hour)
	music := eventDate

	ctx := testhelpers.CtxWithUser(user)
	title := "Show With Times"
	req := &CreateShowRequest{}
	req.Body.Title = &title
	req.Body.EventDate = eventDate
	req.Body.DoorsAt = &doors
	req.Body.MusicAt = &music
	req.Body.City = "Phoenix"
	req.Body.State = "AZ"
	req.Body.Venues = []Venue{{ID: &venue.ID}}
	req.Body.Artists = []Artist{{Name: testhelpers.StringPtr("Test Artist")}}

	resp, err := s.handler.CreateShowHandler(ctx, req)
	s.Require().NoError(err)
	s.Require().NotNil(resp.Body.DoorsAt, "doors_at must reach the service, not be dropped")
	s.Require().NotNil(resp.Body.MusicAt, "music_at must reach the service, not be dropped")
	s.Equal(doors.Unix(), resp.Body.DoorsAt.Unix())
	s.Equal(music.Unix(), resp.Body.MusicAt.Unix())
}

// PSY-1943 through the create endpoint as Huma runs it: Resolve first, then the
// handler. A bill that curates an opener and says nothing about the top act must
// still name a headliner, which requires Resolve to leave the nil flag nil.
//
// Resolve is called explicitly because these suites invoke the handler function
// directly; without it the request never passes through the code this pins.
func (s *ShowHandlerIntegrationSuite) TestCreateShowEndpoint_PartiallyCuratedBillKeepsAHeadlineSlot() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Partial Curation Room", "Phoenix", "AZ")

	ctx := testhelpers.CtxWithUser(user)
	title := "Endpoint Partially Curated Bill"
	opener := "opener"
	req := &CreateShowRequest{}
	req.Body.Title = &title
	req.Body.EventDate = time.Now().UTC().AddDate(0, 0, 21)
	req.Body.City = "Phoenix"
	req.Body.State = "AZ"
	req.Body.Venues = []Venue{{ID: &venue.ID}}
	req.Body.Artists = []Artist{
		{Name: testhelpers.StringPtr("Endpoint Silent Top Act")},
		{Name: testhelpers.StringPtr("Endpoint Curated Opener"), SetType: &opener},
	}
	s.Require().Empty(req.Body.Resolve(nil))

	resp, err := s.handler.CreateShowHandler(ctx, req)
	s.Require().NoError(err)
	s.Require().Len(resp.Body.Artists, 2)
	s.True(*resp.Body.Artists[0].IsHeadliner, "a bill nobody topped must still read position 0 as the headliner")

	var setTypes []string
	s.Require().NoError(s.deps.DB.Model(&catalogm.ShowArtist{}).
		Where("show_id = ?", resp.Body.ID).
		Order("position ASC").
		Pluck("set_type", &setTypes).Error)
	s.Equal([]string{"headliner", "opener"}, setTypes)
}

// The create endpoint's twin of TestUpdateShow_StatedBillDoesNotInferASecondHeadliner,
// so both endpoints pin the shared suppression rule end to end rather than only
// the service pinning create. Its pair above is what stops a defaulted flag being
// reintroduced here: an edit that defaults the flag leaves THIS test green and
// breaks that one.
func (s *ShowHandlerIntegrationSuite) TestCreateShowEndpoint_StatedBillDoesNotInferASecondHeadliner() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "Stated Bill Create Room", "Phoenix", "AZ")

	ctx := testhelpers.CtxWithUser(user)
	title := "Endpoint Stated Bill"
	headliner := "headliner"
	req := &CreateShowRequest{}
	req.Body.Title = &title
	req.Body.EventDate = time.Now().UTC().AddDate(0, 0, 28)
	req.Body.City = "Phoenix"
	req.Body.State = "AZ"
	req.Body.Venues = []Venue{{ID: &venue.ID}}
	req.Body.Artists = []Artist{
		{Name: testhelpers.StringPtr("Endpoint Earth")},
		{Name: testhelpers.StringPtr("Endpoint Boris"), SetType: &headliner},
	}
	s.Require().Empty(req.Body.Resolve(nil))

	resp, err := s.handler.CreateShowHandler(ctx, req)
	s.Require().NoError(err)
	s.Require().Len(resp.Body.Artists, 2)
	s.False(*resp.Body.Artists[0].IsHeadliner, "the act nobody designated must not be promoted")
	s.True(*resp.Body.Artists[1].IsHeadliner)

	var headlinerRows int64
	s.Require().NoError(s.deps.DB.Model(&catalogm.ShowArtist{}).
		Where("show_id = ? AND set_type = ?", resp.Body.ID, "headliner").
		Count(&headlinerRows).Error)
	s.EqualValues(1, headlinerRows, "a create must write exactly the headliner the caller stated")
}

// TestCreateShow_RejectsMusicBeforeDoors pins the one ordering rule that is
// true by definition. Any window against event_date is deliberately not
// enforced.
func (s *ShowHandlerIntegrationSuite) TestCreateShow_RejectsMusicBeforeDoors() {
	eventDate := time.Now().UTC().AddDate(0, 0, 14)
	doors := eventDate
	music := eventDate.Add(-time.Hour)

	body := &CreateShowRequestBody{
		EventDate: eventDate,
		DoorsAt:   &doors,
		MusicAt:   &music,
	}
	errs := body.Resolve(nil)

	s.Require().NotEmpty(errs, "music before doors must be rejected")
	found := false
	for _, e := range errs {
		var detail *huma.ErrorDetail
		if errors.As(e, &detail) && detail.Location == "body.music_at" {
			found = true
		}
	}
	s.True(found, "expected a body.music_at validation error, got %v", errs)
}

// TestUpdateShow_CarriesShowTimes is the update-path analog, and additionally
// pins that an omitted time is left alone rather than cleared.
func (s *ShowHandlerIntegrationSuite) TestUpdateShow_CarriesShowTimes() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Timed Show")

	doors := show.EventDate.Add(-time.Hour)
	music := show.EventDate

	ctx := testhelpers.CtxWithUser(user)
	req := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	req.Body.DoorsAt = shared.NullableInputSet(doors)
	req.Body.MusicAt = shared.NullableInputSet(music)

	resp, err := s.handler.UpdateShowHandler(ctx, req)
	s.Require().NoError(err)
	s.Require().NotNil(resp.Body.DoorsAt, "doors_at must reach the service, not be dropped")
	s.Require().NotNil(resp.Body.MusicAt, "music_at must reach the service, not be dropped")
	s.Equal(doors.Unix(), resp.Body.DoorsAt.Unix())
	s.Equal(music.Unix(), resp.Body.MusicAt.Unix())

	newTitle := "Retitled Only"
	titleOnly := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	titleOnly.Body.Title = &newTitle
	resp, err = s.handler.UpdateShowHandler(ctx, titleOnly)
	s.Require().NoError(err)
	s.Require().NotNil(resp.Body.DoorsAt)
	s.Equal(doors.Unix(), resp.Body.DoorsAt.Unix(), "omitted doors_at must survive an unrelated edit")
}

// TestUpdateShow_ClearsDoorPrice walks the whole product gesture: record a door
// price, then retract it (PSY-1961). Before the tri-state signal, blanking the
// field dropped the key and the backend read that as "unchanged", so the edit
// reported success and changed nothing.
//
// Through the HANDLER rather than the service, because the handler is where a
// clear could still be lost: the price range rail runs here, and a check that
// treated the absent value as out of range would refuse the one gesture that
// removes a price.
func (s *ShowHandlerIntegrationSuite) TestUpdateShow_ClearsDoorPrice() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Priced Show")
	ctx := testhelpers.CtxWithUser(user)

	set := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	set.Body.Price = shared.NullableInputSet(35.0)
	set.Body.DoorPrice = shared.NullableInputSet(40.0)
	resp, err := s.handler.UpdateShowHandler(ctx, set)
	s.Require().NoError(err)
	s.Require().NotNil(resp.Body.DoorPrice)

	clear := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	clear.Body.DoorPrice = shared.NullableInputClear[float64]()
	resp, err = s.handler.UpdateShowHandler(ctx, clear)
	s.Require().NoError(err)
	s.Nil(resp.Body.DoorPrice, "an explicit null must clear the door price")
	s.Require().NotNil(resp.Body.Price, "clearing one price must leave the other alone")
	s.InDelta(35.0, *resp.Body.Price, 0.001)

	// An edit that mentions neither price leaves the cleared state alone rather
	// than resurrecting the old number.
	newTitle := "Retitled After Clear"
	titleOnly := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	titleOnly.Body.Title = &newTitle
	resp, err = s.handler.UpdateShowHandler(ctx, titleOnly)
	s.Require().NoError(err)
	s.Nil(resp.Body.DoorPrice)
}

// Clearing doors_at must not be judged against the music_at it leaves behind:
// an unknown door time cannot be late for anything, and refusing the clear would
// leave a show stuck with a time it cannot remove.
func (s *ShowHandlerIntegrationSuite) TestUpdateShow_ClearingDoorsPassesTimeOrderCheck() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Timed Show")
	ctx := testhelpers.CtxWithUser(user)

	doors := show.EventDate.Add(-time.Hour)
	set := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	set.Body.DoorsAt = shared.NullableInputSet(doors)
	set.Body.MusicAt = shared.NullableInputSet(show.EventDate)
	_, err := s.handler.UpdateShowHandler(ctx, set)
	s.Require().NoError(err)

	clear := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	clear.Body.DoorsAt = shared.NullableInputClear[time.Time]()
	resp, err := s.handler.UpdateShowHandler(ctx, clear)
	s.Require().NoError(err, "clearing doors_at must not be rejected by the order check")
	s.Nil(resp.Body.DoorsAt)
	s.Require().NotNil(resp.Body.MusicAt, "clearing doors must not clear music")
}

// TestUpdateShow_RejectsMusicBeforeStoredDoors covers the partial-update case:
// the body carries only music_at, and it must be judged against the doors_at
// already on the row.
func (s *ShowHandlerIntegrationSuite) TestUpdateShow_RejectsMusicBeforeStoredDoors() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Timed Show")

	doors := show.EventDate
	ctx := testhelpers.CtxWithUser(user)
	setDoors := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	setDoors.Body.DoorsAt = shared.NullableInputSet(doors)
	_, err := s.handler.UpdateShowHandler(ctx, setDoors)
	s.Require().NoError(err)

	earlierMusic := doors.Add(-time.Hour)
	bad := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	bad.Body.MusicAt = shared.NullableInputSet(earlierMusic)
	_, err = s.handler.UpdateShowHandler(ctx, bad)
	s.Require().Error(err, "music before the stored doors_at must be rejected")
}

// TestUpdateShow_StoredDisorderDoesNotBlockUnrelatedEdits pins that the
// ordering rule only applies to requests that touch a show time.
//
// A row can reach an out-of-order state without passing through validation: an
// admin revision rollback, a data import, or two concurrent PUTs each checking
// against its own pre-write snapshot. If the check ran on every update, such a
// row would reject every later edit, including title-only ones, citing a field
// the caller never sent. No UI writes these times yet, so there would be no
// in-product way to repair it.
func (s *ShowHandlerIntegrationSuite) TestUpdateShow_StoredDisorderDoesNotBlockUnrelatedEdits() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Disordered Show")

	// Write an out-of-order pair straight to the row, bypassing the handler.
	doors := show.EventDate
	music := show.EventDate.Add(-2 * time.Hour)
	s.Require().NoError(s.deps.DB.Model(&catalogm.Show{}).Where("id = ?", show.ID).
		Updates(map[string]interface{}{"doors_at": doors, "music_at": music}).Error)

	ctx := testhelpers.CtxWithUser(user)
	newTitle := "Retitled Despite Disorder"
	req := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	req.Body.Title = &newTitle

	resp, err := s.handler.UpdateShowHandler(ctx, req)
	s.Require().NoError(err, "a title-only edit must not be blocked by pre-existing stored time disorder")
	s.Equal("Retitled Despite Disorder", resp.Body.Title)

	// Touching a time on the same row is still validated.
	worse := doors.Add(-3 * time.Hour)
	bad := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	bad.Body.MusicAt = shared.NullableInputSet(worse)
	_, err = s.handler.UpdateShowHandler(ctx, bad)
	s.Require().Error(err, "a request that does touch a show time is still checked")
}

func (s *ShowHandlerIntegrationSuite) TestUpdateShow_AdminSuccess() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	admin := testhelpers.CreateAdminUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Original Title")

	ctx := testhelpers.CtxWithUser(admin)
	newTitle := "Admin Updated"
	req := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	req.Body.Title = &newTitle

	resp, err := s.handler.UpdateShowHandler(ctx, req)
	s.NoError(err)
	s.Equal("Admin Updated", resp.Body.Title)
}

func (s *ShowHandlerIntegrationSuite) TestUpdateShow_NotOwnerForbidden() {
	submitter := testhelpers.CreateTestUser(s.deps.DB)
	other := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, submitter.ID, "Test Show")

	ctx := testhelpers.CtxWithUser(other)
	newTitle := "Hacked Title"
	req := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	req.Body.Title = &newTitle

	_, err := s.handler.UpdateShowHandler(ctx, req)
	s.Error(err)
}

func (s *ShowHandlerIntegrationSuite) TestUpdateShow_NotFound() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(user)

	newTitle := "Updated"
	req := &UpdateShowRequest{ShowID: "99999"}
	req.Body.Title = &newTitle

	_, err := s.handler.UpdateShowHandler(ctx, req)
	s.Error(err)
}

// --- DeleteShowHandler ---

func (s *ShowHandlerIntegrationSuite) TestDeleteShow_OwnerSuccess() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Delete Me")

	ctx := testhelpers.CtxWithUser(user)
	req := &DeleteShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}

	_, err := s.handler.DeleteShowHandler(ctx, req)
	s.NoError(err)
}

func (s *ShowHandlerIntegrationSuite) TestDeleteShow_NotOwnerForbidden() {
	submitter := testhelpers.CreateTestUser(s.deps.DB)
	other := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, submitter.ID, "Test Show")

	ctx := testhelpers.CtxWithUser(other)
	req := &DeleteShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}

	_, err := s.handler.DeleteShowHandler(ctx, req)
	s.Error(err)
}

func (s *ShowHandlerIntegrationSuite) TestDeleteShow_NotFound() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(user)

	req := &DeleteShowRequest{ShowID: "99999"}
	_, err := s.handler.DeleteShowHandler(ctx, req)
	s.Error(err)
}

// --- CreateShowHandler with InstagramHandle ---

func (s *ShowHandlerIntegrationSuite) TestCreateShow_WithInstagramHandle() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "IG Test Venue", "Phoenix", "AZ")

	ctx := testhelpers.CtxWithUser(user)
	title := "IG Show"
	igHandle := "@new_ig"
	req := &CreateShowRequest{}
	req.Body.Title = &title
	req.Body.EventDate = time.Now().UTC().AddDate(0, 0, 14)
	req.Body.City = "Phoenix"
	req.Body.State = "AZ"
	req.Body.Venues = []Venue{{ID: &venue.ID}}
	req.Body.Artists = []Artist{{Name: testhelpers.StringPtr("New IG Artist"), InstagramHandle: &igHandle}}

	resp, err := s.handler.CreateShowHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Require().Len(resp.Body.Artists, 1)
	s.Require().NotNil(resp.Body.Artists[0].Socials.Instagram)
	// PSY-1118: the bare "@new_ig" handle is normalized to the canonical
	// instagram.com URL form (same as the artist/venue/label edit paths).
	s.Equal("https://instagram.com/new_ig", *resp.Body.Artists[0].Socials.Instagram)

	// Verify in DB
	var artist catalogm.Artist
	s.NoError(s.deps.DB.Where("name = ?", "New IG Artist").First(&artist).Error)
	s.Require().NotNil(artist.Social.Instagram)
	s.Equal("https://instagram.com/new_ig", *artist.Social.Instagram)
}

// PSY-1118: a URL-shaped instagram_handle on show-create must be rejected (it
// previously bypassed the social-host anchor and rendered as an off-platform
// href). The create path returns a precise field-located 422 via Resolve.
func (s *ShowHandlerIntegrationSuite) TestCreateShow_RejectsURLShapedInstagramHandle() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, "IG Reject Venue", "Phoenix", "AZ")

	ctx := testhelpers.CtxWithUser(user)
	title := "IG Reject Show"
	badHandle := "https://evil.test"
	req := &CreateShowRequest{}
	req.Body.Title = &title
	req.Body.EventDate = time.Now().UTC().AddDate(0, 0, 14)
	req.Body.City = "Phoenix"
	req.Body.State = "AZ"
	req.Body.Venues = []Venue{{ID: &venue.ID}}
	req.Body.Artists = []Artist{{Name: testhelpers.StringPtr("Evil IG Artist"), InstagramHandle: &badHandle}}

	resp, err := s.handler.CreateShowHandler(ctx, req)
	s.Error(err)
	s.Nil(resp)

	// No artist should have been created with the attacker host.
	var count int64
	s.deps.DB.Model(&catalogm.Artist{}).Where("name = ?", "Evil IG Artist").Count(&count)
	s.Equal(int64(0), count)
}

func (s *ShowHandlerIntegrationSuite) TestUpdateShow_WithInstagramOnNewArtist() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Update IG Show")

	ctx := testhelpers.CtxWithUser(user)
	igHandle := "@updated_ig"
	req := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	req.Body.Artists = []Artist{
		{Name: testhelpers.StringPtr("Updated IG Artist"), InstagramHandle: &igHandle},
	}

	resp, err := s.handler.UpdateShowHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Require().Len(resp.Body.Artists, 1)
	s.Require().NotNil(resp.Body.Artists[0].Socials.Instagram)
	// PSY-1118: normalized to the canonical instagram.com URL form.
	s.Equal("https://instagram.com/updated_ig", *resp.Body.Artists[0].Socials.Instagram)

	// Verify in DB
	var artist catalogm.Artist
	s.NoError(s.deps.DB.Where("name = ?", "Updated IG Artist").First(&artist).Error)
	s.Require().NotNil(artist.Social.Instagram)
	// PSY-1118: normalized to the canonical instagram.com URL form.
	s.Equal("https://instagram.com/updated_ig", *artist.Social.Instagram)
}

// PSY-1118: the update path shares associateArtists with create, so a
// URL-shaped handle must be rejected there too. UpdateShow has no Resolve, so
// the rejection comes from the service chokepoint (surfaced as an error).
func (s *ShowHandlerIntegrationSuite) TestUpdateShow_RejectsURLShapedInstagramHandle() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Update IG Reject Show")

	ctx := testhelpers.CtxWithUser(user)
	badHandle := "https://evil.test"
	req := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	req.Body.Artists = []Artist{
		{Name: testhelpers.StringPtr("Evil Update IG Artist"), InstagramHandle: &badHandle},
	}

	resp, err := s.handler.UpdateShowHandler(ctx, req)
	s.Error(err)
	s.Nil(resp)

	var count int64
	s.deps.DB.Model(&catalogm.Artist{}).Where("name = ?", "Evil Update IG Artist").Count(&count)
	s.Equal(int64(0), count)
}

// PSY-1860 at the endpoint the ticket names. A nil is_headliner reaches
// resolveArtistRole, whose position-0 fallback would promote the act the caller
// said nothing about, giving the show TWO set_type='headliner' rows with the
// undesignated one winning every `ORDER BY position ASC LIMIT 1` headliner read.
//
// Asserted through the HTTP handler rather than the service alone to cover the
// endpoint the ticket actually names, end to end: the handler's artist mapping,
// the service rule, and the stored rows.
//
// It does NOT by itself guard the handler mapping. Its pair below
// (TestUpdateShow_UndescribedBillStillInfersPositionZero) is what catches an
// edit that defaults the flag in this handler: such an edit leaves THIS test
// green (every act would then state a role, so the service skips suppression and
// still writes one headliner) while silently killing position inference on
// undescribed bills. The two are only a guard together.
func (s *ShowHandlerIntegrationSuite) TestUpdateShow_StatedBillDoesNotInferASecondHeadliner() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Stated Bill Show")

	ctx := testhelpers.CtxWithUser(user)
	headliner := "headliner"
	req := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	req.Body.Artists = []Artist{
		// States nothing at all.
		{Name: testhelpers.StringPtr("Earth")},
		{Name: testhelpers.StringPtr("Boris"), SetType: &headliner},
	}

	resp, err := s.handler.UpdateShowHandler(ctx, req)
	s.Require().NoError(err)
	s.Require().Len(resp.Body.Artists, 2)
	s.False(*resp.Body.Artists[0].IsHeadliner, "the act nobody designated must not be promoted")
	s.True(*resp.Body.Artists[1].IsHeadliner)

	var headlinerRows int64
	s.Require().NoError(s.deps.DB.Model(&catalogm.ShowArtist{}).
		Where("show_id = ? AND set_type = ?", show.ID, "headliner").
		Count(&headlinerRows).Error)
	s.EqualValues(1, headlinerRows, "an update must write exactly the headliner the caller stated")
}

// The guard against relocating the fix into this handler. Defaulting a nil
// is_headliner here would make every act "stated", so the service's suppression
// never arms and a bill nobody described would be written with NO headliner row
// at all instead of reading position 0.
func (s *ShowHandlerIntegrationSuite) TestUpdateShow_UndescribedBillStillInfersPositionZero() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Undescribed Bill Show")

	ctx := testhelpers.CtxWithUser(user)
	req := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	req.Body.Artists = []Artist{
		// Neither act states set_type or is_headliner.
		{Name: testhelpers.StringPtr("Undescribed Top")},
		{Name: testhelpers.StringPtr("Undescribed Support")},
	}

	resp, err := s.handler.UpdateShowHandler(ctx, req)
	s.Require().NoError(err)
	s.Require().Len(resp.Body.Artists, 2)
	s.True(*resp.Body.Artists[0].IsHeadliner, "an undescribed bill must still read position 0 as the headliner")
	s.False(*resp.Body.Artists[1].IsHeadliner)

	var headlinerRows int64
	s.Require().NoError(s.deps.DB.Model(&catalogm.ShowArtist{}).
		Where("show_id = ? AND set_type = ?", show.ID, "headliner").
		Count(&headlinerRows).Error)
	s.EqualValues(1, headlinerRows, "an undescribed bill must not lose its headline slot")
}

// --- GetMySubmissionsHandler ---

func (s *ShowHandlerIntegrationSuite) TestGetMySubmissions_Success() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "My Show 1")
	testhelpers.CreatePendingShow(s.deps.DB, user.ID, "My Show 2")

	ctx := testhelpers.CtxWithUser(user)
	req := &GetMySubmissionsRequest{Limit: 50, Offset: 0}
	resp, err := s.handler.GetMySubmissionsHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(2, resp.Body.Total)
	s.Len(resp.Body.Shows, 2)
}

func (s *ShowHandlerIntegrationSuite) TestGetMySubmissions_Empty() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(user)

	req := &GetMySubmissionsRequest{Limit: 50, Offset: 0}
	resp, err := s.handler.GetMySubmissionsHandler(ctx, req)
	s.NoError(err)
	s.Equal(0, resp.Body.Total)
}

// --- GetShowCitiesHandler ---

func (s *ShowHandlerIntegrationSuite) TestGetShowCities_Success() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	testhelpers.CreateFutureApprovedShow(s.deps.DB, user.ID, "Phoenix Show", 7)

	req := &GetShowCitiesRequest{Timezone: "UTC"}
	resp, err := s.handler.GetShowCitiesHandler(context.Background(), req)
	s.NoError(err)
	s.NotNil(resp)
}

// A request no show answers is a 200 whose `cities` is an empty array on the
// wire, never `null`: clients reject `null` as a malformed list. Asserted on
// the served body through the real service, because a nil slice and an empty
// one only differ once encoded.
func (s *ShowHandlerIntegrationSuite) TestGetShowCities_NoMatchingShowsIsEmptyArrayNotNull() {
	_, api := humatest.New(s.T())
	huma.Get(api, "/shows/cities", s.handler.GetShowCitiesHandler)

	citiesOf := func(path string) string {
		s.T().Helper()
		resp := api.Get(path)
		s.Require().Equal(http.StatusOK, resp.Code, "GET %s: %s", path, resp.Body.String())
		var body map[string]json.RawMessage
		s.Require().NoError(json.Unmarshal(resp.Body.Bytes(), &body), "GET %s", path)
		cities, ok := body["cities"]
		s.Require().True(ok, "GET %s: body has no cities key: %s", path, resp.Body.String())
		return string(cities)
	}

	s.Equal("[]", citiesOf("/shows/cities"), "an empty catalog")

	user := testhelpers.CreateTestUser(s.deps.DB)
	testhelpers.CreateFutureApprovedShow(s.deps.DB, user.ID, "Phoenix Show", 7)
	s.Contains(citiesOf("/shows/cities"), `"city":"Phoenix"`, "the one upcoming show must be counted")

	// The window and the tag each exclude the seeded show; they are sent
	// together so the filtered query path is the one answering.
	filtered := fmt.Sprintf("/shows/cities?year=%d&month=1&day=15&days=7&tags=no-such-tag",
		time.Now().UTC().Year()+2)
	s.Equal("[]", citiesOf(filtered), "a window and tag no show matches")
}

// --- UnpublishShowHandler ---

func (s *ShowHandlerIntegrationSuite) TestUnpublishShow_OwnerSuccess() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Approved Show")

	ctx := testhelpers.CtxWithUser(user)
	req := &UnpublishShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	resp, err := s.handler.UnpublishShowHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal("private", resp.Body.Status)
}

func (s *ShowHandlerIntegrationSuite) TestUnpublishShow_NotFound() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	ctx := testhelpers.CtxWithUser(user)

	req := &UnpublishShowRequest{ShowID: "99999"}
	_, err := s.handler.UnpublishShowHandler(ctx, req)
	s.Error(err)
}

// --- SetShowSoldOutHandler ---

func (s *ShowHandlerIntegrationSuite) TestSetShowSoldOut_OwnerSuccess() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Test Show")

	ctx := testhelpers.CtxWithUser(user)
	req := &SetShowSoldOutRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	req.Body.Value = true

	resp, err := s.handler.SetShowSoldOutHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
}

func (s *ShowHandlerIntegrationSuite) TestSetShowSoldOut_NonOwnerForbidden() {
	submitter := testhelpers.CreateTestUser(s.deps.DB)
	other := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, submitter.ID, "Test Show")

	ctx := testhelpers.CtxWithUser(other)
	req := &SetShowSoldOutRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	req.Body.Value = true

	_, err := s.handler.SetShowSoldOutHandler(ctx, req)
	s.Error(err)
}

// The frontend finds the cached page to refresh from the slug in this reply, and
// a flag missing from it reads as "not sold out" or "not cancelled".
func (s *ShowHandlerIntegrationSuite) TestUpdateShow_ReplyCarriesSlugAndStatusFlags() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Test Show")
	s.Require().NoError(s.deps.DB.Model(show).Updates(map[string]any{
		"slug": "reply-slug-show", "is_sold_out": true, "is_cancelled": true,
	}).Error)

	age := "21+"
	req := &UpdateShowRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	req.Body.AgeRequirement = &age
	resp, err := s.handler.UpdateShowHandler(testhelpers.CtxWithUser(user), req)
	s.Require().NoError(err)
	s.Equal("reply-slug-show", resp.Body.Slug)
	s.True(resp.Body.IsSoldOut)
	s.True(resp.Body.IsCancelled)
}

// --- SetShowTicketLinkHandler ---

// showWithTicketLink returns an admin's context, the submitter's context and an
// approved show carrying link.
func (s *ShowHandlerIntegrationSuite) showWithTicketLink(link string) (admin, owner context.Context, showID string) {
	submitter := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, submitter.ID, "Test Show")
	s.Require().NoError(s.deps.DB.Model(show).Update("ticket_url", link).Error)
	return testhelpers.CtxWithUser(testhelpers.CreateAdminUser(s.deps.DB)),
		testhelpers.CtxWithUser(submitter), fmt.Sprintf("%d", show.ID)
}

func (s *ShowHandlerIntegrationSuite) TestSetShowTicketLink_AdminShowsAndHides() {
	const link = "https://tickets.example.com/a?pl=x"
	admin, _, showID := s.showWithTicketLink(link)

	req := &SetShowTicketLinkRequest{ShowID: showID}
	req.Body.Value = true
	req.Body.TicketURL = link
	resp, err := s.handler.SetShowTicketLinkHandler(admin, req)
	s.Require().NoError(err)
	s.True(resp.Body.ShowTicketLink)

	hide := &SetShowTicketLinkRequest{ShowID: showID}
	resp, err = s.handler.SetShowTicketLinkHandler(admin, hide)
	s.Require().NoError(err)
	s.False(resp.Body.ShowTicketLink)
}

func (s *ShowHandlerIntegrationSuite) TestSetShowTicketLink_OwnerForbidden() {
	const link = "https://tickets.example.com/a"
	_, owner, showID := s.showWithTicketLink(link)

	req := &SetShowTicketLinkRequest{ShowID: showID}
	req.Body.Value = true
	req.Body.TicketURL = link
	_, err := s.handler.SetShowTicketLinkHandler(owner, req)
	testhelpers.AssertHumaError(s.T(), err, 403)
}

func (s *ShowHandlerIntegrationSuite) TestSetShowTicketLink_RefusesALinkTheShowDoesNotCarry() {
	admin, _, showID := s.showWithTicketLink("https://tickets.example.com/new")

	for _, link := range []string{"https://tickets.example.com/old", ""} {
		req := &SetShowTicketLinkRequest{ShowID: showID}
		req.Body.Value = true
		req.Body.TicketURL = link
		_, err := s.handler.SetShowTicketLinkHandler(admin, req)
		testhelpers.AssertHumaError(s.T(), err, 409)
	}
}

func (s *ShowHandlerIntegrationSuite) TestSetShowTicketLink_UnknownShow() {
	admin := testhelpers.CtxWithUser(testhelpers.CreateAdminUser(s.deps.DB))
	for _, value := range []bool{true, false} {
		req := &SetShowTicketLinkRequest{ShowID: "99999"}
		req.Body.Value = value
		req.Body.TicketURL = "https://tickets.example.com/a"
		_, err := s.handler.SetShowTicketLinkHandler(admin, req)
		testhelpers.AssertHumaError(s.T(), err, 404)
	}
}

// The submitter can edit ticket_url, so an approval that outlived the link it
// was given for would let them publish any address.
func (s *ShowHandlerIntegrationSuite) TestSetShowTicketLink_LapsesWhenTheSubmitterChangesTheLink() {
	const link = "https://tickets.example.com/a"
	admin, owner, showID := s.showWithTicketLink(link)

	approve := &SetShowTicketLinkRequest{ShowID: showID}
	approve.Body.Value = true
	approve.Body.TicketURL = link
	_, err := s.handler.SetShowTicketLinkHandler(admin, approve)
	s.Require().NoError(err)

	title := "New title"
	edit := &UpdateShowRequest{ShowID: showID}
	edit.Body.Title = &title
	resp, err := s.handler.UpdateShowHandler(owner, edit)
	s.Require().NoError(err)
	s.True(resp.Body.ShowTicketLink, "an edit that leaves the link alone keeps the approval")

	other := "https://elsewhere.example.com/b"
	edit = &UpdateShowRequest{ShowID: showID}
	edit.Body.TicketURL = &other
	resp, err = s.handler.UpdateShowHandler(owner, edit)
	s.Require().NoError(err)
	s.False(resp.Body.ShowTicketLink)

	approved := link
	edit = &UpdateShowRequest{ShowID: showID}
	edit.Body.TicketURL = &approved
	resp, err = s.handler.UpdateShowHandler(owner, edit)
	s.Require().NoError(err)
	s.False(resp.Body.ShowTicketLink, "restoring the old link must not restore its approval")
}

// --- SetShowCancelledHandler ---

func (s *ShowHandlerIntegrationSuite) TestSetShowCancelled_OwnerSuccess() {
	user := testhelpers.CreateTestUser(s.deps.DB)
	show := testhelpers.CreateApprovedShow(s.deps.DB, user.ID, "Test Show")

	ctx := testhelpers.CtxWithUser(user)
	req := &SetShowCancelledRequest{ShowID: fmt.Sprintf("%d", show.ID)}
	req.Body.Value = true

	resp, err := s.handler.SetShowCancelledHandler(ctx, req)
	s.NoError(err)
	s.NotNil(resp)
}

// --- SearchShowsHandler (PSY-520) ---

// createShowForSearch creates a show with the given title, headliner artist
// name, supporting artist names, venue name, and event_date — minimal helper
// to set up search-test fixtures with deterministic ordering. Returns the
// created show.
//
// Seeds the headliner as `set_type='headliner'` at position 0 so the winner is
// unambiguous for the display resolvers under test, which rank a curated
// 'headliner' first and fall back to lowest position. That pairing is a fixture
// convenience, not a codebase-wide definition of "headliner":
// internal/services/catalog/headline_slot.go owns the rule and groups the sites
// that diverge. These rows are raw INSERTs with the denormalised dedup columns
// left NULL, so no duplicate guard and no unique index sees them.
// There is no `is_headliner` column on show_artists.
func (s *ShowHandlerIntegrationSuite) createShowForSearch(
	title, headlinerName string,
	supportingArtistNames []string,
	venueName string,
	eventDate time.Time,
) *catalogm.Show {
	user := testhelpers.CreateTestUser(s.deps.DB)
	venue := testhelpers.CreateVerifiedVenue(s.deps.DB, venueName, "Phoenix", "AZ")
	headliner := testhelpers.CreateArtist(s.deps.DB, headlinerName)

	show := &catalogm.Show{
		Title:       title,
		EventDate:   eventDate,
		City:        testhelpers.StringPtr("Phoenix"),
		State:       testhelpers.StringPtr("AZ"),
		Status:      catalogm.ShowStatusApproved,
		SubmittedBy: &user.ID,
	}
	s.deps.DB.Create(show)
	// Slug — required to mirror the production format (auto-set in
	// CreateShow but raw inserts skip that).
	slug := fmt.Sprintf("show-%d", show.ID)
	s.deps.DB.Model(show).Update("slug", slug)

	s.deps.DB.Exec("INSERT INTO show_venues (show_id, venue_id) VALUES (?, ?)", show.ID, venue.ID)
	s.deps.DB.Exec(
		"INSERT INTO show_artists (show_id, artist_id, position, set_type) VALUES (?, ?, 0, 'headliner')",
		show.ID, headliner.ID,
	)

	for i, name := range supportingArtistNames {
		support := testhelpers.CreateArtist(s.deps.DB, name)
		// Position starts at 1 for openers; set_type='opener' so headliner
		// resolution doesn't pick up support artists.
		s.deps.DB.Exec(
			"INSERT INTO show_artists (show_id, artist_id, position, set_type) VALUES (?, ?, ?, 'opener')",
			show.ID, support.ID, i+1,
		)
	}

	return show
}

func (s *ShowHandlerIntegrationSuite) TestSearchShows_TitleMatch() {
	now := time.Now().UTC()
	s.createShowForSearch("Valley Bar Showcase", "The Headliners", nil, "Valley Bar", now.AddDate(0, 0, 7))
	s.createShowForSearch("Crescent Ballroom Night", "Other Band", nil, "Crescent Ballroom", now.AddDate(0, 0, 14))

	req := &SearchShowsRequest{Query: "Valley"}
	resp, err := s.handler.SearchShowsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(1, resp.Body.Count)
	s.Equal("Valley Bar Showcase", resp.Body.Shows[0].Title)
	s.Equal("The Headliners", resp.Body.Shows[0].HeadlinerName)
	s.Equal("Valley Bar", resp.Body.Shows[0].VenueName)
}

func (s *ShowHandlerIntegrationSuite) TestSearchShows_HeadlinerMatch() {
	now := time.Now().UTC()
	s.createShowForSearch("Generic Title", "Radiohead", nil, "Some Venue", now.AddDate(0, 0, 7))
	s.createShowForSearch("Another Show", "Different Band", nil, "Other Venue", now.AddDate(0, 0, 14))

	req := &SearchShowsRequest{Query: "radiohead"}
	resp, err := s.handler.SearchShowsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(1, resp.Body.Count)
	s.Equal("Radiohead", resp.Body.Shows[0].HeadlinerName)
}

func (s *ShowHandlerIntegrationSuite) TestSearchShows_SupportArtistMatch() {
	now := time.Now().UTC()
	// "Sleater-Kinney" appears as a support artist (set_type='opener',
	// position=1), not as the headliner — we still want this show to come
	// up in the search.
	s.createShowForSearch(
		"Headliner Tour",
		"Big Headliner",
		[]string{"Sleater-Kinney", "Mid-Card"},
		"Crescent Ballroom",
		now.AddDate(0, 0, 7),
	)

	req := &SearchShowsRequest{Query: "Sleater"}
	resp, err := s.handler.SearchShowsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(1, resp.Body.Count)
	// Headliner field is the show's headliner — NOT the artist that
	// matched the search. This is the canonical behaviour the frontend
	// expects ("{Headliner} @ {Venue} · {Date}" format).
	s.Equal("Big Headliner", resp.Body.Shows[0].HeadlinerName)
	s.Equal("Headliner Tour", resp.Body.Shows[0].Title)
}

// One matching show per status: only the approved one comes back, whichever
// side of the match finds it and whoever asks. An unapproved show is also asked
// for by its own name, because a search that names it must answer like a search
// that matches nothing.
func (s *ShowHandlerIntegrationSuite) TestSearchShows_ApprovedOnly() {
	eventDate := time.Now().UTC().AddDate(0, 0, 7)
	statuses := []catalogm.ShowStatus{
		catalogm.ShowStatusApproved,
		catalogm.ShowStatusPending,
		catalogm.ShowStatusRejected,
		catalogm.ShowStatusPrivate,
	}
	callers := map[string]context.Context{
		"anonymous": s.deps.Ctx,
		"admin":     testhelpers.CtxWithUser(testhelpers.CreateAdminUser(s.deps.DB)),
	}
	shows := map[catalogm.ShowStatus]*catalogm.Show{}
	for _, status := range statuses {
		name := string(status)
		show := s.createShowForSearch(
			"Tidepool "+name, "Lanternfish "+name, []string{"Driftwood " + name}, "Venue "+name, eventDate,
		)
		s.Require().NoError(s.deps.DB.Model(show).Update("status", status).Error)
		shows[status] = show

		var submitter authm.User
		s.Require().NoError(s.deps.DB.First(&submitter, *show.SubmittedBy).Error)
		callers["submitter of "+name] = testhelpers.CtxWithUser(&submitter)
	}

	for caller, ctx := range callers {
		for _, term := range []string{"Tidepool", "Lanternfish", "Driftwood"} {
			resp, err := s.handler.SearchShowsHandler(ctx, &SearchShowsRequest{Query: term})
			s.Require().NoError(err)
			s.Equal(1, resp.Body.Count, "%s searching %q", caller, term)
			s.Require().Len(resp.Body.Shows, 1, "%s searching %q", caller, term)
			s.Equal(shows[catalogm.ShowStatusApproved].ID, resp.Body.Shows[0].ID)

			for _, status := range statuses[1:] {
				query := term + " " + string(status)
				resp, err := s.handler.SearchShowsHandler(ctx, &SearchShowsRequest{Query: query})
				s.Require().NoError(err)
				s.Zero(resp.Body.Count, "%s searching %q", caller, query)
				s.Empty(resp.Body.Shows, "%s searching %q", caller, query)
			}
		}
	}
}

func (s *ShowHandlerIntegrationSuite) TestSearchShows_NoMatch() {
	now := time.Now().UTC()
	s.createShowForSearch("Some Show", "Some Band", nil, "Some Venue", now.AddDate(0, 0, 7))

	req := &SearchShowsRequest{Query: "zzznonexistent"}
	resp, err := s.handler.SearchShowsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(0, resp.Body.Count)
	s.Empty(resp.Body.Shows)
}

func (s *ShowHandlerIntegrationSuite) TestSearchShows_EmptyQuery() {
	now := time.Now().UTC()
	// Even with shows in the DB, empty query must return [] — we never want
	// "search with no q" to return all shows (that would be a footgun if
	// the frontend ever sent an empty input).
	s.createShowForSearch("Whatever Show", "Whatever Band", nil, "Whatever Venue", now.AddDate(0, 0, 7))

	req := &SearchShowsRequest{Query: ""}
	resp, err := s.handler.SearchShowsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(0, resp.Body.Count)
}

func (s *ShowHandlerIntegrationSuite) TestSearchShows_WhitespaceQuery() {
	now := time.Now().UTC()
	s.createShowForSearch("Whatever Show", "Whatever Band", nil, "Whatever Venue", now.AddDate(0, 0, 7))

	req := &SearchShowsRequest{Query: "   "}
	resp, err := s.handler.SearchShowsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(0, resp.Body.Count)
}

func (s *ShowHandlerIntegrationSuite) TestSearchShows_DedupesTitleAndArtistMatch() {
	now := time.Now().UTC()
	// Show whose title AND headliner both match "Radiohead" — must appear
	// exactly once. Tests the DISTINCT ON (shows.id) clause in the query.
	s.createShowForSearch(
		"Radiohead Tour 2026",
		"Radiohead",
		[]string{"Radiohead Tribute Band"}, // even more matches on the bill
		"Some Venue",
		now.AddDate(0, 0, 7),
	)

	req := &SearchShowsRequest{Query: "radiohead"}
	resp, err := s.handler.SearchShowsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(1, resp.Body.Count, "show matching both title and artist should appear exactly once")
}

func (s *ShowHandlerIntegrationSuite) TestSearchShows_OrderingByEventDateDesc() {
	now := time.Now().UTC()
	// Three matching shows on three different dates. Most-recent (= latest
	// event_date) should come first. Each show needs a unique headliner
	// because artists.name has a UNIQUE constraint — match via the title
	// instead (all three include "Festival" in the title).
	earliest := s.createShowForSearch("Early Festival Show", "Headliner Early", nil, "Venue A", now.AddDate(0, 0, 7))
	latest := s.createShowForSearch("Late Festival Show", "Headliner Late", nil, "Venue B", now.AddDate(0, 0, 60))
	middle := s.createShowForSearch("Middle Festival Show", "Headliner Middle", nil, "Venue C", now.AddDate(0, 0, 30))

	req := &SearchShowsRequest{Query: "Festival"}
	resp, err := s.handler.SearchShowsHandler(s.deps.Ctx, req)
	s.NoError(err)
	s.NotNil(resp)
	s.Equal(3, resp.Body.Count)

	// Order: latest, middle, earliest.
	s.Equal(latest.ID, resp.Body.Shows[0].ID)
	s.Equal(middle.ID, resp.Body.Shows[1].ID)
	s.Equal(earliest.ID, resp.Body.Shows[2].ID)
}

func (s *ShowHandlerIntegrationSuite) TestSearchShows_CaseInsensitive() {
	now := time.Now().UTC()
	s.createShowForSearch("Mixed Case Show", "ALLCAPS BAND", nil, "Venue", now.AddDate(0, 0, 7))

	for _, query := range []string{"mixed", "MIXED", "MiXeD", "allcaps", "AllCaps"} {
		req := &SearchShowsRequest{Query: query}
		resp, err := s.handler.SearchShowsHandler(s.deps.Ctx, req)
		s.NoError(err, "query %q failed", query)
		s.Equal(1, resp.Body.Count, "query %q should return 1 result", query)
	}
}
