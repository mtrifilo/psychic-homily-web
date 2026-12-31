package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	apperrors "psychic-homily-backend/internal/errors"
	adminm "psychic-homily-backend/internal/models/admin"
	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services/contracts"
)

func testShowHandler() *ShowHandler {
	return NewShowHandler(nil, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
}

// --- CreateShowHandler ---

func TestCreateShowHandler_UnverifiedEmail(t *testing.T) {
	h := testShowHandler()
	user := &authm.User{ID: 1, IsAdmin: false, EmailVerified: false}
	ctx := testhelpers.CtxWithUser(user)
	req := &CreateShowRequest{}

	_, err := h.CreateShowHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 403)
}

// createShowSideEffects records what CreateShowHandler did besides creating the
// show: the Discord posts and the saves to a user's list.
type createShowSideEffects struct {
	showsAnnounced  []uint
	venuesAnnounced []uint
	saves           [][2]uint // {userID, showID}
}

// newCreateShowSideEffectsHandler returns a handler whose show service creates
// a show on a new unverified venue and an existing verified one, so every
// Discord post the create path can make has a reason to fire.
func newCreateShowSideEffectsHandler(effects *createShowSideEffects) *ShowHandler {
	showService := &testhelpers.MockShowService{
		CreateShowFn: func(*contracts.CreateShowRequest) (*contracts.ShowResponse, error) {
			isNew, isExisting := true, false
			return &contracts.ShowResponse{
				ID: 77,
				Venues: []contracts.VenueResponse{
					{ID: 5, Name: "New Room", City: "Phoenix", State: "AZ", IsNewVenue: &isNew},
					{ID: 6, Name: "Valley Bar", City: "Phoenix", State: "AZ", Verified: true, IsNewVenue: &isExisting},
				},
			}, nil
		},
	}
	discord := &testhelpers.MockDiscordService{
		NotifyNewShowFn: func(show *contracts.ShowResponse) {
			effects.showsAnnounced = append(effects.showsAnnounced, show.ID)
		},
		NotifyNewVenueFn: func(venueID uint, _, _, _ string, _ *string) {
			effects.venuesAnnounced = append(effects.venuesAnnounced, venueID)
		},
	}
	saved := &testhelpers.MockSavedShowService{
		SaveSubmittedShowFn: func(userID, showID uint) error {
			effects.saves = append(effects.saves, [2]uint{userID, showID})
			return nil
		},
	}
	return NewShowHandler(showService, nil, nil, saved, discord, nil, nil, testhelpers.AllShowsVisible(), nil)
}

func TestCreateShowHandler_APITokenNeitherAnnouncesNorAutoSaves(t *testing.T) {
	var effects createShowSideEffects
	h := newCreateShowSideEffectsHandler(&effects)
	ctx := testhelpers.CtxWithAPIToken(&authm.User{ID: 9, IsAdmin: true, EmailVerified: true})

	resp, err := h.CreateShowHandler(ctx, &CreateShowRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.ID != 77 {
		t.Fatalf("expected the created show in the response, got ID=%d", resp.Body.ID)
	}
	if len(effects.showsAnnounced) != 0 {
		t.Errorf("NotifyNewShow called for an API-token create: %v", effects.showsAnnounced)
	}
	if len(effects.venuesAnnounced) != 0 {
		t.Errorf("NotifyNewVenue called for an API-token create: %v", effects.venuesAnnounced)
	}
	if len(effects.saves) != 0 {
		t.Errorf("SaveSubmittedShow called for an API-token create: %v", effects.saves)
	}
}

func TestCreateShowHandler_SessionAnnouncesAndAutoSaves(t *testing.T) {
	var effects createShowSideEffects
	h := newCreateShowSideEffectsHandler(&effects)
	ctx := testhelpers.CtxWithSession(&authm.User{ID: 9, EmailVerified: true}, time.Now())

	if _, err := h.CreateShowHandler(ctx, &CreateShowRequest{}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(effects.showsAnnounced) != 1 || effects.showsAnnounced[0] != 77 {
		t.Errorf("expected NotifyNewShow once for show 77, got %v", effects.showsAnnounced)
	}
	if len(effects.venuesAnnounced) != 1 || effects.venuesAnnounced[0] != 5 {
		t.Errorf("expected NotifyNewVenue once, for the new unverified venue 5, got %v", effects.venuesAnnounced)
	}
	if len(effects.saves) != 1 || effects.saves[0] != [2]uint{9, 77} {
		t.Errorf("expected SaveSubmittedShow(9, 77) once, got %v", effects.saves)
	}
}

func TestCreateShowHandler_SessionAutoSaveFailureStillSucceeds(t *testing.T) {
	var effects createShowSideEffects
	h := newCreateShowSideEffectsHandler(&effects)
	saveAttempts := 0
	h.savedShowService = &testhelpers.MockSavedShowService{
		SaveSubmittedShowFn: func(uint, uint) error {
			saveAttempts++
			return errors.New("db down")
		},
	}
	ctx := testhelpers.CtxWithSession(&authm.User{ID: 9, EmailVerified: true}, time.Now())

	resp, err := h.CreateShowHandler(ctx, &CreateShowRequest{})
	if err != nil {
		t.Fatalf("a failed auto-save must not fail the create: %v", err)
	}
	if resp.Body.ID != 77 {
		t.Errorf("expected the created show in the response, got ID=%d", resp.Body.ID)
	}
	if saveAttempts != 1 {
		t.Errorf("expected one SaveSubmittedShow attempt, got %d", saveAttempts)
	}
}

// --- UpdateShowHandler ---

func TestUpdateShowHandler_NoAuth(t *testing.T) {
	h := testShowHandler()
	req := &UpdateShowRequest{ShowID: "1"}

	_, err := h.UpdateShowHandler(context.Background(), req)
	testhelpers.AssertHumaError(t, err, 401)
}

func TestUpdateShowHandler_InvalidID(t *testing.T) {
	h := testShowHandler()
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	req := &UpdateShowRequest{ShowID: "abc"}

	_, err := h.UpdateShowHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 400)
}

// --- DeleteShowHandler ---

func TestDeleteShowHandler_NoAuth(t *testing.T) {
	h := testShowHandler()
	req := &DeleteShowRequest{ShowID: "1"}

	_, err := h.DeleteShowHandler(context.Background(), req)
	testhelpers.AssertHumaError(t, err, 401)
}

func TestDeleteShowHandler_InvalidID(t *testing.T) {
	h := testShowHandler()
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	req := &DeleteShowRequest{ShowID: "abc"}

	_, err := h.DeleteShowHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 400)
}

// --- UnpublishShowHandler ---

func TestUnpublishShowHandler_NoAuth(t *testing.T) {
	h := testShowHandler()
	req := &UnpublishShowRequest{ShowID: "1"}

	_, err := h.UnpublishShowHandler(context.Background(), req)
	testhelpers.AssertHumaError(t, err, 401)
}

func TestUnpublishShowHandler_InvalidID(t *testing.T) {
	h := testShowHandler()
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	req := &UnpublishShowRequest{ShowID: "abc"}

	_, err := h.UnpublishShowHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 400)
}

// --- MakePrivateShowHandler ---

func TestMakePrivateShowHandler_NoAuth(t *testing.T) {
	h := testShowHandler()
	req := &MakePrivateShowRequest{ShowID: "1"}

	_, err := h.MakePrivateShowHandler(context.Background(), req)
	testhelpers.AssertHumaError(t, err, 401)
}

func TestMakePrivateShowHandler_InvalidID(t *testing.T) {
	h := testShowHandler()
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	req := &MakePrivateShowRequest{ShowID: "abc"}

	_, err := h.MakePrivateShowHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 400)
}

// --- PublishShowHandler ---

func TestPublishShowHandler_NoAuth(t *testing.T) {
	h := testShowHandler()
	req := &PublishShowRequest{ShowID: "1"}

	_, err := h.PublishShowHandler(context.Background(), req)
	testhelpers.AssertHumaError(t, err, 401)
}

func TestPublishShowHandler_InvalidID(t *testing.T) {
	h := testShowHandler()
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	req := &PublishShowRequest{ShowID: "abc"}

	_, err := h.PublishShowHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 400)
}

// --- GetMySubmissionsHandler ---

func TestGetMySubmissionsHandler_NoAuth(t *testing.T) {
	h := testShowHandler()
	req := &GetMySubmissionsRequest{}

	_, err := h.GetMySubmissionsHandler(context.Background(), req)
	testhelpers.AssertHumaError(t, err, 401)
}

// --- SetShowSoldOutHandler ---

func TestSetShowSoldOutHandler_NoAuth(t *testing.T) {
	h := testShowHandler()
	req := &SetShowSoldOutRequest{ShowID: "1"}

	_, err := h.SetShowSoldOutHandler(context.Background(), req)
	testhelpers.AssertHumaError(t, err, 401)
}

func TestSetShowSoldOutHandler_InvalidID(t *testing.T) {
	h := testShowHandler()
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	req := &SetShowSoldOutRequest{ShowID: "abc"}

	_, err := h.SetShowSoldOutHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 400)
}

// --- SetShowCancelledHandler ---

func TestSetShowCancelledHandler_NoAuth(t *testing.T) {
	h := testShowHandler()
	req := &SetShowCancelledRequest{ShowID: "1"}

	_, err := h.SetShowCancelledHandler(context.Background(), req)
	testhelpers.AssertHumaError(t, err, 401)
}

func TestSetShowCancelledHandler_InvalidID(t *testing.T) {
	h := testShowHandler()
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	req := &SetShowCancelledRequest{ShowID: "abc"}

	_, err := h.SetShowCancelledHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 400)
}

// --- Resolve validation: InstagramHandle ---

// hasErrorAt reports whether errs contains a huma.ErrorDetail at the given location.
func hasErrorAt(errs []error, location string) bool {
	for _, e := range errs {
		var detail *huma.ErrorDetail
		if errors.As(e, &detail) && detail.Location == location {
			return true
		}
	}
	return false
}

func namedArtists(n int) []Artist {
	out := make([]Artist, n)
	for i := range out {
		name := fmt.Sprintf("Artist %d", i)
		out[i] = Artist{Name: &name}
	}
	return out
}

func namedVenues(n int) []Venue {
	out := make([]Venue, n)
	for i := range out {
		name := fmt.Sprintf("Venue %d", i)
		out[i] = Venue{Name: &name}
	}
	return out
}

// --- Resolve validation: the advance/door price rail (PSY-1864) ---

// messageAt returns the message of the first huma.ErrorDetail at location.
func messageAt(errs []error, location string) string {
	for _, e := range errs {
		var detail *huma.ErrorDetail
		if errors.As(e, &detail) && detail.Location == location {
			return detail.Message
		}
	}
	return ""
}

func priceBody(price, doorPrice *float64) *CreateShowRequestBody {
	return &CreateShowRequestBody{
		EventDate: time.Now().UTC().AddDate(0, 0, 7),
		City:      "Phoenix",
		State:     "AZ",
		Venues:    namedVenues(1),
		Artists:   namedArtists(1),
		Price:     price,
		DoorPrice: doorPrice,
	}
}

// Both prices ride one shared rail through showPriceFields, which pairs each
// value with its own wire key and label. That pairing is positional and both
// params are *float64, so a transposition compiles silently — these tests are
// what catches it: an out-of-range ADVANCE price must be reported at
// body.price, never at body.door_price, or the 422 sends a submitter to fix
// the wrong input.
func TestResolve_PriceOutOfRangeIsLocatedAndLabelled(t *testing.T) {
	over := float64(contracts.MaxShowPrice + 1)
	errs := priceBody(&over, nil).Resolve(nil)

	if !hasErrorAt(errs, "body.price") {
		t.Fatalf("expected a body.price range error for %v, got: %v", over, errs)
	}
	if hasErrorAt(errs, "body.door_price") {
		t.Errorf("an out-of-range advance price must not be reported at body.door_price: %v", errs)
	}
	if got := messageAt(errs, "body.price"); got != "Price must be between 0 and 10000" {
		t.Errorf("unexpected advance-price message: %q", got)
	}
}

func TestResolve_DoorPriceOutOfRangeIsLocatedAndLabelled(t *testing.T) {
	over := float64(contracts.MaxShowPrice + 1)
	errs := priceBody(nil, &over).Resolve(nil)

	if !hasErrorAt(errs, "body.door_price") {
		t.Fatalf("expected a body.door_price range error for %v, got: %v", over, errs)
	}
	if hasErrorAt(errs, "body.price") {
		t.Errorf("an out-of-range door price must not be reported at body.price: %v", errs)
	}
	if got := messageAt(errs, "body.door_price"); got != "Door price must be between 0 and 10000" {
		t.Errorf("unexpected door-price message: %q", got)
	}
}

func TestResolve_NegativeDoorPriceRejected(t *testing.T) {
	under := float64(contracts.MinShowPrice - 1)
	if !hasErrorAt(priceBody(nil, &under).Resolve(nil), "body.door_price") {
		t.Errorf("expected a body.door_price range error for %v", under)
	}
}

// The rail's endpoints are inclusive, and zero is FREE — a real fact the ticket
// line prints, not an absent value.
func TestResolve_PriceRailEndpointsAllowed(t *testing.T) {
	free := float64(contracts.MinShowPrice)
	ceiling := float64(contracts.MaxShowPrice)
	errs := priceBody(&free, &ceiling).Resolve(nil)

	if hasErrorAt(errs, "body.price") || hasErrorAt(errs, "body.door_price") {
		t.Errorf("prices at the rail endpoints must be allowed, got: %v", errs)
	}
}

// TestResolve_TooManyArtists: PSY-1267 — an artist array over the cap is rejected
// with a field-located error (bounds outbound-enrichment amplification).
func TestResolve_TooManyArtists(t *testing.T) {
	body := &CreateShowRequestBody{
		EventDate: time.Now().UTC().AddDate(0, 0, 7),
		City:      "Phoenix",
		State:     "AZ",
		Venues:    namedVenues(1),
		Artists:   namedArtists(maxShowArtists + 1),
	}
	if !hasErrorAt(body.Resolve(nil), "body.artists") {
		t.Errorf("expected a body.artists cap error for %d artists", maxShowArtists+1)
	}
}

// TestResolve_PreservesUnstatedHeadlinerFlag: Resolve must leave a nil
// is_headliner nil. A defaulted false is indistinguishable from a caller that
// chose false, and the show service reads the difference: a silent act keeps the
// position-0 headliner fallback, an act pinned false is held out of it.
//
// The pair below is what makes this a guard rather than a snapshot: defaulting
// the flag again would leave a stated flag untouched, so only the nil case
// catches it.
func TestResolve_PreservesUnstatedHeadlinerFlag(t *testing.T) {
	stated := false
	body := &CreateShowRequestBody{
		EventDate: time.Now().UTC().AddDate(0, 0, 7),
		City:      "Phoenix",
		State:     "AZ",
		Venues:    namedVenues(1),
		Artists: []Artist{
			{Name: testhelpers.StringPtr("Silent Act")},
			{Name: testhelpers.StringPtr("Stated Act"), IsHeadliner: &stated},
		},
	}

	errs := body.Resolve(nil)
	if hasErrorAt(errs, "body.artists") {
		t.Fatalf("valid bill must resolve cleanly, got: %v", errs)
	}
	if body.Artists[0].IsHeadliner != nil {
		t.Errorf("an act that stated nothing must keep a nil is_headliner, got %v", *body.Artists[0].IsHeadliner)
	}
	if body.Artists[1].IsHeadliner == nil || *body.Artists[1].IsHeadliner {
		t.Errorf("an explicit false must survive Resolve unchanged")
	}
}

// TestResolve_TooManyVenues: same cap for venues.
func TestResolve_TooManyVenues(t *testing.T) {
	body := &CreateShowRequestBody{
		EventDate: time.Now().UTC().AddDate(0, 0, 7),
		City:      "Phoenix",
		State:     "AZ",
		Venues:    namedVenues(maxShowVenues + 1),
		Artists:   namedArtists(1),
	}
	if !hasErrorAt(body.Resolve(nil), "body.venues") {
		t.Errorf("expected a body.venues cap error for %d venues", maxShowVenues+1)
	}
}

// TestResolve_AtCapAllowed: exactly at the caps is fine (off-by-one guard).
func TestResolve_AtCapAllowed(t *testing.T) {
	body := &CreateShowRequestBody{
		EventDate: time.Now().UTC().AddDate(0, 0, 7),
		City:      "Phoenix",
		State:     "AZ",
		Venues:    namedVenues(maxShowVenues),
		Artists:   namedArtists(maxShowArtists),
	}
	errs := body.Resolve(nil)
	if hasErrorAt(errs, "body.artists") || hasErrorAt(errs, "body.venues") {
		t.Errorf("exactly %d artists / %d venues must be allowed, got: %v", maxShowArtists, maxShowVenues, errs)
	}
}

func TestResolve_InstagramHandleTooLong(t *testing.T) {
	longHandle := make([]byte, 101)
	for i := range longHandle {
		longHandle[i] = 'x'
	}
	handleStr := string(longHandle)
	name := "Test Artist"
	body := &CreateShowRequestBody{
		EventDate: time.Now().UTC().AddDate(0, 0, 7),
		City:      "Phoenix",
		State:     "AZ",
		Venues:    []Venue{{Name: &name}},
		Artists:   []Artist{{Name: &name, InstagramHandle: &handleStr}},
	}

	errs := body.Resolve(nil)

	found := false
	for _, e := range errs {
		var detail *huma.ErrorDetail
		if errors.As(e, &detail) && detail.Location == "body.artists[0].instagram_handle" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected validation error at body.artists[0].instagram_handle, got errors: %v", errs)
	}
}

func TestResolve_InstagramHandleValid(t *testing.T) {
	handle := "@valid_handle"
	name := "Test Artist"
	venueName := "Test Venue"
	body := &CreateShowRequestBody{
		EventDate: time.Now().UTC().AddDate(0, 0, 7),
		City:      "Phoenix",
		State:     "AZ",
		Venues:    []Venue{{Name: &venueName}},
		Artists:   []Artist{{Name: &name, InstagramHandle: &handle}},
	}

	errs := body.Resolve(nil)

	for _, e := range errs {
		var detail *huma.ErrorDetail
		if errors.As(e, &detail) && detail.Location == "body.artists[0].instagram_handle" {
			t.Errorf("unexpected instagram_handle validation error: %v", detail)
		}
	}
}

// --- ExportShowHandler ---

func TestExportShowHandler_NonDevEnvironment(t *testing.T) {
	h := testShowHandler()
	t.Setenv("ENVIRONMENT", "production")
	req := &ExportShowRequest{ShowID: "1"}

	_, err := h.ExportShowHandler(context.Background(), req)
	testhelpers.AssertHumaError(t, err, 404)
}

// The export is a full markdown dump of a show, so it answers the detail
// route's visibility question. A gated show and a show that does not exist must
// be indistinguishable through it: same status, same detail string, and no
// export call in either case (PSY-1939).
//
// All three cases live in one test so a regression that re-opens the gate, or
// that gives the gated case its own message, fails against the approved control
// in the same run.
func TestExportShowHandler_GatedShowAnswersLikeMissing(t *testing.T) {
	const notFoundDetail = "Show not found"

	// The gate answers false for a gated show and for a show id that carries no
	// row, so both cases reach this handler identically. The three names below
	// are the three ways that happens in production; the handler cannot tell them
	// apart, and that is the property under test.
	cases := []string{"pending", "rejected", "nonexistent"}

	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("ENVIRONMENT", "development")
			exported := false
			var gateAskedFor uint
			var gateViewer contracts.ShowViewer
			gate := &testhelpers.MockShowVisibility{
				ShowVisibleToFn: func(showID uint, viewer contracts.ShowViewer) bool {
					gateAskedFor = showID
					gateViewer = viewer
					return false
				},
			}
			importMock := &testhelpers.MockShowImportService{
				ExportShowToMarkdownFn: func(_ uint) ([]byte, string, error) {
					exported = true
					return []byte("# leaked"), "leaked.md", nil
				},
			}
			// showService is nil on purpose: reaching it would mean the handler
			// loads the show before deciding, which is the round trip the gate
			// replaced. A nil-pointer panic here is the assertion.
			h := NewShowHandler(nil, nil, importMock, nil, nil, nil, nil, gate, nil)

			_, err := h.ExportShowHandler(context.Background(), &ExportShowRequest{ShowID: "7"})
			testhelpers.AssertHumaErrorWithDetail(t, err, 404, notFoundDetail)
			if exported {
				t.Error("the export must not run for a show the caller may not see")
			}
			if gateAskedFor != 7 {
				t.Errorf("gate was asked about show %d, want 7", gateAskedFor)
			}
			// The route carries no auth middleware, so the only viewer it can
			// pass is the public tier. A non-zero one here would mean the handler
			// invented an identity.
			if gateViewer != (contracts.ShowViewer{}) {
				t.Errorf("gate was passed viewer %+v, want the public tier", gateViewer)
			}
		})
	}
}

// An admin is not a special case here: the export route carries no auth
// middleware, so the gate is the public tier for whoever asks, and an approved
// show is the only thing it streams.
func TestExportShowHandler_ApprovedShowExports(t *testing.T) {
	t.Setenv("ENVIRONMENT", "development")
	importMock := &testhelpers.MockShowImportService{
		ExportShowToMarkdownFn: func(_ uint) ([]byte, string, error) {
			return []byte("# Show"), "show-7.md", nil
		},
	}
	h := NewShowHandler(nil, nil, importMock, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)

	resp, err := h.ExportShowHandler(context.Background(), &ExportShowRequest{ShowID: "7"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp == nil || resp.Body == nil {
		t.Fatal("expected a streaming body for an approved show")
	}
}

// ============================================================================
// Mock-based tests: GetShowHandler
// ============================================================================

func TestGetShowHandler_ByID(t *testing.T) {
	mock := &testhelpers.MockShowService{
		GetShowFn: func(showID uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: showID, Status: "approved"}, nil
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)

	resp, err := h.GetShowHandler(context.Background(), &GetShowRequest{ShowID: "42"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.ID != 42 {
		t.Errorf("expected ID=42, got %d", resp.Body.ID)
	}
}

func TestGetShowHandler_BySlug(t *testing.T) {
	mock := &testhelpers.MockShowService{
		GetShowBySlugFn: func(slug string) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 10, Slug: slug, Status: "approved"}, nil
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)

	resp, err := h.GetShowHandler(context.Background(), &GetShowRequest{ShowID: "cool-show"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.Slug != "cool-show" {
		t.Errorf("expected slug='cool-show', got %q", resp.Body.Slug)
	}
}

func TestGetShowHandler_NotFound(t *testing.T) {
	mock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return nil, fmt.Errorf("not found")
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)

	_, err := h.GetShowHandler(context.Background(), &GetShowRequest{ShowID: "99"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestGetShowHandler_NonApproved_Admin(t *testing.T) {
	mock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 1, Status: "pending"}, nil
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1, IsAdmin: true})

	resp, err := h.GetShowHandler(ctx, &GetShowRequest{ShowID: "1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.Status != "pending" {
		t.Errorf("expected status='pending', got %q", resp.Body.Status)
	}
}

func TestGetShowHandler_NonApproved_Submitter(t *testing.T) {
	userID := uint(5)
	mock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 1, Status: "pending", SubmittedBy: &userID}, nil
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 5})

	resp, err := h.GetShowHandler(ctx, &GetShowRequest{ShowID: "1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.ID != 1 {
		t.Errorf("expected ID=1, got %d", resp.Body.ID)
	}
}

func TestGetShowHandler_NonApproved_Denied(t *testing.T) {
	otherUser := uint(99)
	mock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 1, Status: "pending", SubmittedBy: &otherUser}, nil
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 5})

	_, err := h.GetShowHandler(ctx, &GetShowRequest{ShowID: "1"})
	testhelpers.AssertHumaError(t, err, 404)
}

// THE TWO REFUSALS ARE ONE RESPONSE.
//
// GET /shows/{id} is the rule every other show gate mirrors, and its own two
// 404s used different bodies: the access refusal said "Show not found" and the
// lookup failure said "Show not found [SHOW_NOT_FOUND]". Show ids are dense and
// sequential, so a caller who can tell the pair apart walks the id space and
// learns which unpublished shows exist, which is the disclosure the 404 was
// chosen over a 403 to prevent.
func TestGetShowHandler_GatedAndMissingAnswerAlike(t *testing.T) {
	otherUser := uint(99)
	gated := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 1, Status: "pending", SubmittedBy: &otherUser}, nil
		},
	}
	missing := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return nil, fmt.Errorf("record not found")
		},
	}
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 5})

	// The injected gate is the ZERO MockShowVisibility, which refuses everything,
	// and it is not consulted on this path: the detail route holds the row it is
	// deciding about, so it evaluates the rule from that row's own status and
	// submitter. Passing the permissive helper here would suggest the refusal
	// came from the checker.
	refusal := func(svc *testhelpers.MockShowService, id string) error {
		h := NewShowHandler(svc, nil, nil, nil, nil, nil, nil, &testhelpers.MockShowVisibility{}, nil)
		_, err := h.GetShowHandler(ctx, &GetShowRequest{ShowID: id})
		return err
	}

	testhelpers.AssertSameRefusal(t, refusal(gated, "1"), refusal(missing, "99999999"), nil)
}

// ============================================================================
// Mock-based tests: GetShowsHandler
// ============================================================================

func TestGetShowsHandler_Success(t *testing.T) {
	mock := &testhelpers.MockShowService{
		GetShowsFn: func(filters map[string]interface{}, _ contracts.ShowsQuery) ([]*contracts.ShowResponse, int64, error) {
			return []*contracts.ShowResponse{{ID: 1}, {ID: 2}}, 2, nil
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)

	resp, err := h.GetShowsHandler(context.Background(), &GetShowsRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Body.Shows) != 2 {
		t.Errorf("expected 2 shows, got %d", len(resp.Body.Shows))
	}
	if resp.Body.Total != 2 {
		t.Errorf("expected total 2, got %d", resp.Body.Total)
	}
}

func TestGetShowsHandler_ServiceError(t *testing.T) {
	mock := &testhelpers.MockShowService{
		GetShowsFn: func(_ map[string]interface{}, _ contracts.ShowsQuery) ([]*contracts.ShowResponse, int64, error) {
			return nil, 0, fmt.Errorf("db error")
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)

	_, err := h.GetShowsHandler(context.Background(), &GetShowsRequest{})
	testhelpers.AssertHumaError(t, err, 500)
}

// A zero limit reaching the handler must become the endpoint's default, not be
// passed through as "no rows". Huma supplies `default:"50"` for an absent HTTP
// parameter, so this pins the guard that covers every other route into the
// handler: the one that stops the fix for a 10 MB response from turning into
// an always-empty one (PSY-1748).
func TestGetShowsHandler_ZeroLimitTakesDefault(t *testing.T) {
	var got contracts.ShowsQuery
	mock := &testhelpers.MockShowService{
		GetShowsFn: func(_ map[string]interface{}, page contracts.ShowsQuery) ([]*contracts.ShowResponse, int64, error) {
			got = page
			return []*contracts.ShowResponse{}, 0, nil
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)

	resp, err := h.GetShowsHandler(context.Background(), &GetShowsRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Limit != defaultShowListLimit {
		t.Errorf("expected service to receive limit %d, got %d", defaultShowListLimit, got.Limit)
	}
	if resp.Body.Limit != defaultShowListLimit {
		t.Errorf("expected response to echo limit %d, got %d", defaultShowListLimit, resp.Body.Limit)
	}
}

// The page window reaches the service verbatim and is echoed back, so a caller
// can page without restating what it asked for.
func TestGetShowsHandler_PassesAndEchoesPageWindow(t *testing.T) {
	var got contracts.ShowsQuery
	mock := &testhelpers.MockShowService{
		GetShowsFn: func(_ map[string]interface{}, page contracts.ShowsQuery) ([]*contracts.ShowResponse, int64, error) {
			got = page
			return []*contracts.ShowResponse{{ID: 7}}, 931, nil
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)

	resp, err := h.GetShowsHandler(context.Background(), &GetShowsRequest{Limit: 25, Offset: 100})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Limit != 25 || got.Offset != 100 {
		t.Errorf("expected service to receive {25,100}, got {%d,%d}", got.Limit, got.Offset)
	}
	if resp.Body.Limit != 25 || resp.Body.Offset != 100 {
		t.Errorf("expected echo {25,100}, got {%d,%d}", resp.Body.Limit, resp.Body.Offset)
	}
	if resp.Body.Total != 931 {
		t.Errorf("expected total 931, got %d", resp.Body.Total)
	}
}

// ============================================================================
// Mock-based tests: GetShowCitiesHandler
// ============================================================================

func TestGetShowCitiesHandler_Success(t *testing.T) {
	// PSY-981: the city carries its geocoded centroid; assert the handler
	// surfaces lat/long unchanged so the wire response includes them.
	lat, lng := 33.4484, -112.0740
	mock := &testhelpers.MockShowService{
		GetShowCitiesFn: func(timezone string, _ *contracts.UpcomingShowsFilter, _ contracts.ShowCalendarWindow) ([]contracts.ShowCityResponse, error) {
			return []contracts.ShowCityResponse{
				{City: "Phoenix", State: "AZ", ShowCount: 5, Latitude: &lat, Longitude: &lng},
			}, nil
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)

	resp, err := h.GetShowCitiesHandler(context.Background(), &GetShowCitiesRequest{Timezone: "America/Phoenix"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Body.Cities) != 1 {
		t.Fatalf("expected 1 city, got %d", len(resp.Body.Cities))
	}
	got := resp.Body.Cities[0]
	if got.Latitude == nil || got.Longitude == nil {
		t.Fatalf("expected centroid to pass through, got lat=%v lng=%v", got.Latitude, got.Longitude)
	}
	if *got.Latitude != lat || *got.Longitude != lng {
		t.Errorf("centroid mismatch: got (%v, %v), want (%v, %v)", *got.Latitude, *got.Longitude, lat, lng)
	}
}

// A nil slice from the service is "no cities", and the body has to say so as
// `[]`: encoding a nil slice gives `null`, which clients reject as a malformed
// list.
func TestGetShowCitiesHandler_NoCitiesIsEmptyArrayNotNull(t *testing.T) {
	mock := &testhelpers.MockShowService{
		GetShowCitiesFn: func(_ string, _ *contracts.UpcomingShowsFilter, _ contracts.ShowCalendarWindow) ([]contracts.ShowCityResponse, error) {
			return nil, nil
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)

	resp, err := h.GetShowCitiesHandler(context.Background(), &GetShowCitiesRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	encoded, err := json.Marshal(resp.Body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	if got, want := string(encoded), `{"cities":[]}`; got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
}

func TestGetShowCitiesHandler_ServiceError(t *testing.T) {
	mock := &testhelpers.MockShowService{
		GetShowCitiesFn: func(_ string, _ *contracts.UpcomingShowsFilter, _ contracts.ShowCalendarWindow) ([]contracts.ShowCityResponse, error) {
			return nil, fmt.Errorf("db error")
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)

	_, err := h.GetShowCitiesHandler(context.Background(), &GetShowCitiesRequest{})
	testhelpers.AssertHumaError(t, err, 500)
}

// ============================================================================
// Mock-based tests: GetUpcomingShowsHandler
// ============================================================================

func TestGetUpcomingShowsHandler_Success(t *testing.T) {
	nextCursor := "abc123"
	mock := &testhelpers.MockShowService{
		GetUpcomingShowsFn: func(timezone, cursor string, limit int, includeNonApproved bool, filters *contracts.UpcomingShowsFilter) ([]*contracts.ShowResponse, *string, int64, error) {
			return []*contracts.ShowResponse{{ID: 1}}, &nextCursor, 1, nil
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)

	resp, err := h.GetUpcomingShowsHandler(context.Background(), &GetUpcomingShowsRequest{Limit: 50})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Body.Shows) != 1 {
		t.Errorf("expected 1 show, got %d", len(resp.Body.Shows))
	}
	if !resp.Body.Pagination.HasMore {
		t.Error("expected has_more=true")
	}
	if resp.Body.Total != 1 {
		t.Errorf("expected total=1, got %d", resp.Body.Total)
	}
}

func TestGetUpcomingShowsHandler_ThreadsExcludePartyNights(t *testing.T) {
	var got *contracts.UpcomingShowsFilter
	mock := &testhelpers.MockShowService{
		GetUpcomingShowsFn: func(_, _ string, _ int, _ bool, filters *contracts.UpcomingShowsFilter) ([]*contracts.ShowResponse, *string, int64, error) {
			got = filters
			return nil, nil, 0, nil
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)

	_, err := h.GetUpcomingShowsHandler(context.Background(), &GetUpcomingShowsRequest{Limit: 50, ExcludePartyNights: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got == nil || !got.ExcludePartyNights {
		t.Errorf("exclude_party_nights did not reach the service: %+v", got)
	}
}

func TestGetUpcomingShowsHandler_ServiceError(t *testing.T) {
	mock := &testhelpers.MockShowService{
		GetUpcomingShowsFn: func(_, _ string, _ int, _ bool, _ *contracts.UpcomingShowsFilter) ([]*contracts.ShowResponse, *string, int64, error) {
			return nil, nil, 0, fmt.Errorf("db error")
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)

	_, err := h.GetUpcomingShowsHandler(context.Background(), &GetUpcomingShowsRequest{Limit: 50})
	testhelpers.AssertHumaError(t, err, 500)
}

// ============================================================================
// Mock-based tests: CreateShowHandler
// ============================================================================

func TestCreateShowHandler_Success(t *testing.T) {
	showMock := &testhelpers.MockShowService{
		CreateShowFn: func(req *contracts.CreateShowRequest) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 100, Title: req.Title, Status: "pending"}, nil
		},
	}
	h := NewShowHandler(showMock, nil, nil, &testhelpers.MockSavedShowService{}, &testhelpers.MockDiscordService{}, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1, EmailVerified: true})

	venueID := uint(1)
	artistName := "Test Band"
	req := &CreateShowRequest{}
	req.Body.EventDate = time.Now().Add(24 * time.Hour)
	req.Body.City = "Phoenix"
	req.Body.State = "AZ"
	req.Body.Venues = []Venue{{ID: &venueID}}
	req.Body.Artists = []Artist{{Name: &artistName}}

	resp, err := h.CreateShowHandler(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.ID != 100 {
		t.Errorf("expected ID=100, got %d", resp.Body.ID)
	}
}

func TestCreateShowHandler_AutoSave(t *testing.T) {
	var savedUserID, savedShowID uint
	showMock := &testhelpers.MockShowService{
		CreateShowFn: func(_ *contracts.CreateShowRequest) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 50, Status: "pending"}, nil
		},
	}
	savedShowMock := &testhelpers.MockSavedShowService{
		SaveSubmittedShowFn: func(userID, showID uint) error {
			savedUserID = userID
			savedShowID = showID
			return nil
		},
	}
	h := NewShowHandler(showMock, nil, nil, savedShowMock, &testhelpers.MockDiscordService{}, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithSession(&authm.User{ID: 7, EmailVerified: true}, time.Now())

	venueID := uint(1)
	artistName := "Band"
	req := &CreateShowRequest{}
	req.Body.EventDate = time.Now().Add(24 * time.Hour)
	req.Body.City = "Phoenix"
	req.Body.State = "AZ"
	req.Body.Venues = []Venue{{ID: &venueID}}
	req.Body.Artists = []Artist{{Name: &artistName}}

	_, err := h.CreateShowHandler(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if savedUserID != 7 {
		t.Errorf("expected auto-save userID=7, got %d", savedUserID)
	}
	if savedShowID != 50 {
		t.Errorf("expected auto-save showID=50, got %d", savedShowID)
	}
}

func TestCreateShowHandler_ServiceError(t *testing.T) {
	showMock := &testhelpers.MockShowService{
		CreateShowFn: func(_ *contracts.CreateShowRequest) (*contracts.ShowResponse, error) {
			return nil, fmt.Errorf("db error")
		},
	}
	h := NewShowHandler(showMock, nil, nil, nil, &testhelpers.MockDiscordService{}, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1, EmailVerified: true})

	venueID := uint(1)
	artistName := "Band"
	req := &CreateShowRequest{}
	req.Body.EventDate = time.Now().Add(24 * time.Hour)
	req.Body.City = "Phoenix"
	req.Body.State = "AZ"
	req.Body.Venues = []Venue{{ID: &venueID}}
	req.Body.Artists = []Artist{{Name: &artistName}}

	_, err := h.CreateShowHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 422)
}

// ============================================================================
// Mock-based tests: UpdateShowHandler
// ============================================================================

func TestUpdateShowHandler_OwnerSuccess(t *testing.T) {
	userID := uint(5)
	showMock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 1, SubmittedBy: &userID, Status: "pending"}, nil
		},
		UpdateShowWithRelationsFn: func(showID uint, _ *contracts.UpdateShowRequest, _ []contracts.CreateShowVenue, _ []contracts.CreateShowArtist, _ contracts.EntityDeleteActor) (*contracts.ShowResponse, []contracts.OrphanedArtist, error) {
			return &contracts.ShowResponse{ID: showID, Title: "Updated"}, nil, nil
		},
	}
	h := NewShowHandler(showMock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 5})
	title := "Updated"
	req := &UpdateShowRequest{ShowID: "1"}
	req.Body.Title = &title

	resp, err := h.UpdateShowHandler(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.Title != "Updated" {
		t.Errorf("expected title='Updated', got %q", resp.Body.Title)
	}
}

func TestUpdateShowHandler_AdminSuccess(t *testing.T) {
	otherUser := uint(99)
	showMock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 1, SubmittedBy: &otherUser, Status: "approved"}, nil
		},
		UpdateShowWithRelationsFn: func(showID uint, _ *contracts.UpdateShowRequest, _ []contracts.CreateShowVenue, _ []contracts.CreateShowArtist, _ contracts.EntityDeleteActor) (*contracts.ShowResponse, []contracts.OrphanedArtist, error) {
			return &contracts.ShowResponse{ID: showID}, nil, nil
		},
	}
	h := NewShowHandler(showMock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1, IsAdmin: true})
	title := "Admin Update"
	req := &UpdateShowRequest{ShowID: "1"}
	req.Body.Title = &title

	_, err := h.UpdateShowHandler(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestUpdateShowHandler_NotFound(t *testing.T) {
	showMock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return nil, fmt.Errorf("not found")
		},
	}
	h := NewShowHandler(showMock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})

	_, err := h.UpdateShowHandler(ctx, &UpdateShowRequest{ShowID: "99"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestUpdateShowHandler_Unauthorized(t *testing.T) {
	otherUser := uint(99)
	showMock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 1, SubmittedBy: &otherUser, Status: "approved"}, nil
		},
	}
	h := NewShowHandler(showMock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 5})

	_, err := h.UpdateShowHandler(ctx, &UpdateShowRequest{ShowID: "1"})
	testhelpers.AssertHumaError(t, err, 403)
}

func TestUpdateShowHandler_ServiceError(t *testing.T) {
	userID := uint(1)
	showMock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 1, SubmittedBy: &userID}, nil
		},
		UpdateShowWithRelationsFn: func(_ uint, _ *contracts.UpdateShowRequest, _ []contracts.CreateShowVenue, _ []contracts.CreateShowArtist, _ contracts.EntityDeleteActor) (*contracts.ShowResponse, []contracts.OrphanedArtist, error) {
			return nil, nil, fmt.Errorf("update failed")
		},
	}
	h := NewShowHandler(showMock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	title := "New"
	req := &UpdateShowRequest{ShowID: "1"}
	req.Body.Title = &title

	_, err := h.UpdateShowHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 422)
}

// PSY-563: Summary field is accepted on the request body and passed through
// to RecordRevision. Validation rejects oversized summaries.

func TestUpdateShowHandler_SummaryTooLong(t *testing.T) {
	userID := uint(1)
	showMock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 1, SubmittedBy: &userID}, nil
		},
	}
	h := NewShowHandler(showMock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})

	longSummary := make([]byte, 5001)
	for i := range longSummary {
		longSummary[i] = 'a'
	}
	summary := string(longSummary)
	req := &UpdateShowRequest{ShowID: "1"}
	req.Body.Summary = &summary

	_, err := h.UpdateShowHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 422)
}

// PSY-563: when fields change and revisionService is wired, the handler
// records a revision row with the diff and the user-supplied Summary.
func TestUpdateShowHandler_RecordsRevisionOnChange(t *testing.T) {
	userID := uint(5)
	oldDescription := "Old description"
	showMock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{
				ID:          1,
				SubmittedBy: &userID,
				Title:       "Original Title",
				Description: &oldDescription,
				Status:      "pending",
			}, nil
		},
		UpdateShowWithRelationsFn: func(showID uint, _ *contracts.UpdateShowRequest, _ []contracts.CreateShowVenue, _ []contracts.CreateShowArtist, _ contracts.EntityDeleteActor) (*contracts.ShowResponse, []contracts.OrphanedArtist, error) {
			newDescription := "New description"
			return &contracts.ShowResponse{
				ID:          showID,
				Title:       "Updated Title",
				Description: &newDescription,
			}, nil, nil
		},
	}

	var (
		mu              sync.Mutex
		recordedType    string
		recordedID      uint
		recordedUserID  uint
		recordedChanges []adminm.FieldChange
		recordedSummary string
	)
	wg := sync.WaitGroup{}
	wg.Add(1)
	revisionMock := &testhelpers.MockRevisionService{
		RecordRevisionFn: func(entityType string, entityID uint, uID uint, changes []adminm.FieldChange, summary string) error {
			mu.Lock()
			recordedType = entityType
			recordedID = entityID
			recordedUserID = uID
			recordedChanges = changes
			recordedSummary = summary
			mu.Unlock()
			wg.Done()
			return nil
		},
	}

	h := NewShowHandler(showMock, nil, nil, nil, nil, nil, revisionMock, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 5})
	title := "Updated Title"
	desc := "New description"
	summary := "Fixed misspelled title"
	req := &UpdateShowRequest{ShowID: "1"}
	req.Body.Title = &title
	req.Body.Description = &desc
	req.Body.Summary = &summary

	_, err := h.UpdateShowHandler(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if recordedType != "show" {
		t.Errorf("expected entityType='show', got %q", recordedType)
	}
	if recordedID != 1 {
		t.Errorf("expected entityID=1, got %d", recordedID)
	}
	if recordedUserID != 5 {
		t.Errorf("expected userID=5, got %d", recordedUserID)
	}
	if recordedSummary != "Fixed misspelled title" {
		t.Errorf("expected summary='Fixed misspelled title', got %q", recordedSummary)
	}
	if len(recordedChanges) != 2 {
		t.Fatalf("expected 2 field changes (title, description), got %d", len(recordedChanges))
	}
	// Verify the two expected fields are present (order may vary).
	gotFields := map[string]bool{}
	for _, c := range recordedChanges {
		gotFields[c.Field] = true
	}
	if !gotFields["title"] {
		t.Error("expected 'title' in change diff")
	}
	if !gotFields["description"] {
		t.Error("expected 'description' in change diff")
	}
}

// PSY-563: when no fields change, RecordRevision is NOT called (the
// revisionService.RecordRevision short-circuits on len(changes)==0; we
// short-circuit one level up to avoid the goroutine entirely).
func TestUpdateShowHandler_SkipsRevisionWhenNoChanges(t *testing.T) {
	userID := uint(5)
	showMock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{
				ID:          1,
				SubmittedBy: &userID,
				Title:       "Same Title",
				Status:      "pending",
			}, nil
		},
		UpdateShowWithRelationsFn: func(showID uint, _ *contracts.UpdateShowRequest, _ []contracts.CreateShowVenue, _ []contracts.CreateShowArtist, _ contracts.EntityDeleteActor) (*contracts.ShowResponse, []contracts.OrphanedArtist, error) {
			return &contracts.ShowResponse{
				ID:    showID,
				Title: "Same Title",
			}, nil, nil
		},
	}

	var called bool
	revisionMock := &testhelpers.MockRevisionService{
		RecordRevisionFn: func(_ string, _ uint, _ uint, _ []adminm.FieldChange, _ string) error {
			called = true
			return nil
		},
	}

	h := NewShowHandler(showMock, nil, nil, nil, nil, nil, revisionMock, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 5})
	title := "Same Title"
	summary := "Pointless save"
	req := &UpdateShowRequest{ShowID: "1"}
	req.Body.Title = &title
	req.Body.Summary = &summary

	_, err := h.UpdateShowHandler(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Give the goroutine a chance — but it should never fire because
	// computeShowChanges returns []. We sleep briefly to make sure no async
	// call slips in.
	time.Sleep(20 * time.Millisecond)
	if called {
		t.Error("expected RecordRevision to NOT be called when no fields changed")
	}
}

// Show revision-diff field semantics (PSY-563) are now exercised directly
// against the shared comparator in
// internal/services/shared/revisiondiff/revisiondiff_test.go
// (TestCompare_ShowAllFields / _NoChanges / _NilPtrToValue) since the
// per-entity computeShowChanges helper was replaced by revisiondiff.Compare
// (PSY-759).

// ============================================================================
// Mock-based tests: DeleteShowHandler
// ============================================================================

func TestDeleteShowHandler_OwnerSuccess(t *testing.T) {
	userID := uint(5)
	showMock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 1, SubmittedBy: &userID}, nil
		},
		DeleteShowFn: func(showID uint) error {
			if showID != 1 {
				t.Errorf("expected showID=1, got %d", showID)
			}
			return nil
		},
	}
	h := NewShowHandler(showMock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 5})

	_, err := h.DeleteShowHandler(ctx, &DeleteShowRequest{ShowID: "1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeleteShowHandler_AdminSuccess(t *testing.T) {
	otherUser := uint(99)
	showMock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 1, SubmittedBy: &otherUser, Status: "approved"}, nil
		},
		DeleteShowFn: func(_ uint) error { return nil },
	}
	h := NewShowHandler(showMock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1, IsAdmin: true})

	_, err := h.DeleteShowHandler(ctx, &DeleteShowRequest{ShowID: "1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeleteShowHandler_NotFound(t *testing.T) {
	showMock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return nil, fmt.Errorf("not found")
		},
	}
	h := NewShowHandler(showMock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})

	_, err := h.DeleteShowHandler(ctx, &DeleteShowRequest{ShowID: "99"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestDeleteShowHandler_Unauthorized(t *testing.T) {
	otherUser := uint(99)
	showMock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 1, SubmittedBy: &otherUser, Status: "approved"}, nil
		},
	}
	h := NewShowHandler(showMock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 5})

	_, err := h.DeleteShowHandler(ctx, &DeleteShowRequest{ShowID: "1"})
	testhelpers.AssertHumaError(t, err, 403)
}

func TestDeleteShowHandler_ServiceError(t *testing.T) {
	userID := uint(1)
	showMock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 1, SubmittedBy: &userID}, nil
		},
		DeleteShowFn: func(_ uint) error { return fmt.Errorf("delete failed") },
	}
	h := NewShowHandler(showMock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})

	_, err := h.DeleteShowHandler(ctx, &DeleteShowRequest{ShowID: "1"})
	testhelpers.AssertHumaError(t, err, 422)
}

// ============================================================================
// Mock-based tests: UnpublishShowHandler
// ============================================================================

func TestUnpublishShowHandler_Success(t *testing.T) {
	stateMock := &testhelpers.MockShowStateService{
		UnpublishShowFn: func(showID, userID uint, isAdmin bool) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: showID, Status: "private", Title: "Test"}, nil
		},
	}
	// The Discord service is nil: any notice sent would panic.
	h := NewShowHandler(nil, stateMock, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})

	resp, err := h.UnpublishShowHandler(ctx, &UnpublishShowRequest{ShowID: "42"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.Status != "private" {
		t.Errorf("expected status='private', got %q", resp.Body.Status)
	}
}

func TestUnpublishShowHandler_NotFound(t *testing.T) {
	stateMock := &testhelpers.MockShowStateService{
		UnpublishShowFn: func(_, _ uint, _ bool) (*contracts.ShowResponse, error) {
			return nil, apperrors.ErrShowNotFound(42)
		},
	}
	h := NewShowHandler(nil, stateMock, nil, nil, &testhelpers.MockDiscordService{}, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})

	_, err := h.UnpublishShowHandler(ctx, &UnpublishShowRequest{ShowID: "42"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestUnpublishShowHandler_Unauthorized(t *testing.T) {
	stateMock := &testhelpers.MockShowStateService{
		UnpublishShowFn: func(_, _ uint, _ bool) (*contracts.ShowResponse, error) {
			return nil, apperrors.ErrShowUnpublishUnauthorized(42)
		},
	}
	h := NewShowHandler(nil, stateMock, nil, nil, &testhelpers.MockDiscordService{}, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 5})

	_, err := h.UnpublishShowHandler(ctx, &UnpublishShowRequest{ShowID: "42"})
	testhelpers.AssertHumaError(t, err, 403)
}

// ============================================================================
// Mock-based tests: MakePrivateShowHandler
// ============================================================================

func TestMakePrivateShowHandler_Success(t *testing.T) {
	stateMock := &testhelpers.MockShowStateService{
		MakePrivateShowFn: func(showID, userID uint, isAdmin bool) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: showID, Status: "private", Title: "Test"}, nil
		},
	}
	// The Discord service is nil: any notice sent would panic.
	h := NewShowHandler(nil, stateMock, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})

	resp, err := h.MakePrivateShowHandler(ctx, &MakePrivateShowRequest{ShowID: "42"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.Status != "private" {
		t.Errorf("expected status='private', got %q", resp.Body.Status)
	}
}

func TestMakePrivateShowHandler_NotFound(t *testing.T) {
	stateMock := &testhelpers.MockShowStateService{
		MakePrivateShowFn: func(_, _ uint, _ bool) (*contracts.ShowResponse, error) {
			return nil, apperrors.ErrShowNotFound(42)
		},
	}
	h := NewShowHandler(nil, stateMock, nil, nil, &testhelpers.MockDiscordService{}, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})

	_, err := h.MakePrivateShowHandler(ctx, &MakePrivateShowRequest{ShowID: "42"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestMakePrivateShowHandler_Unauthorized(t *testing.T) {
	stateMock := &testhelpers.MockShowStateService{
		MakePrivateShowFn: func(_, _ uint, _ bool) (*contracts.ShowResponse, error) {
			return nil, apperrors.ErrShowMakePrivateUnauthorized(42)
		},
	}
	h := NewShowHandler(nil, stateMock, nil, nil, &testhelpers.MockDiscordService{}, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 5})

	_, err := h.MakePrivateShowHandler(ctx, &MakePrivateShowRequest{ShowID: "42"})
	testhelpers.AssertHumaError(t, err, 403)
}

// ============================================================================
// Mock-based tests: PublishShowHandler
// ============================================================================

func TestPublishShowHandler_Success(t *testing.T) {
	stateMock := &testhelpers.MockShowStateService{
		PublishShowFn: func(showID, userID uint, isAdmin bool) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: showID, Status: "approved", Title: "Test"}, nil
		},
	}
	// The Discord service is nil: any notice sent would panic.
	h := NewShowHandler(nil, stateMock, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})

	resp, err := h.PublishShowHandler(ctx, &PublishShowRequest{ShowID: "42"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.Status != "approved" {
		t.Errorf("expected status='approved', got %q", resp.Body.Status)
	}
}

func TestPublishShowHandler_NotFound(t *testing.T) {
	stateMock := &testhelpers.MockShowStateService{
		PublishShowFn: func(_, _ uint, _ bool) (*contracts.ShowResponse, error) {
			return nil, apperrors.ErrShowNotFound(42)
		},
	}
	h := NewShowHandler(nil, stateMock, nil, nil, &testhelpers.MockDiscordService{}, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})

	_, err := h.PublishShowHandler(ctx, &PublishShowRequest{ShowID: "42"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestPublishShowHandler_Unauthorized(t *testing.T) {
	stateMock := &testhelpers.MockShowStateService{
		PublishShowFn: func(_, _ uint, _ bool) (*contracts.ShowResponse, error) {
			return nil, apperrors.ErrShowPublishUnauthorized(42)
		},
	}
	h := NewShowHandler(nil, stateMock, nil, nil, &testhelpers.MockDiscordService{}, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 5})

	_, err := h.PublishShowHandler(ctx, &PublishShowRequest{ShowID: "42"})
	testhelpers.AssertHumaError(t, err, 403)
}

// ============================================================================
// Mock-based tests: SetShowSoldOutHandler
// ============================================================================

func TestSetShowSoldOutHandler_Success(t *testing.T) {
	userID := uint(5)
	showMock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 1, SubmittedBy: &userID}, nil
		},
	}
	stateMock := &testhelpers.MockShowStateService{
		SetShowSoldOutFn: func(showID uint, value bool) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: showID, IsSoldOut: value}, nil
		},
	}
	h := NewShowHandler(showMock, stateMock, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 5})
	req := &SetShowSoldOutRequest{ShowID: "1"}
	req.Body.Value = true

	resp, err := h.SetShowSoldOutHandler(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !resp.Body.IsSoldOut {
		t.Error("expected is_sold_out=true")
	}
}

func TestSetShowSoldOutHandler_NotOwner(t *testing.T) {
	otherUser := uint(99)
	showMock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 1, SubmittedBy: &otherUser, Status: "approved"}, nil
		},
	}
	h := NewShowHandler(showMock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 5})
	req := &SetShowSoldOutRequest{ShowID: "1"}
	req.Body.Value = true

	_, err := h.SetShowSoldOutHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 403)
}

// ============================================================================
// Mock-based tests: SetShowCancelledHandler
// ============================================================================

func TestSetShowCancelledHandler_Success(t *testing.T) {
	userID := uint(5)
	showMock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 1, SubmittedBy: &userID}, nil
		},
	}
	stateMock := &testhelpers.MockShowStateService{
		SetShowCancelledFn: func(showID uint, value bool) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: showID, IsCancelled: value}, nil
		},
	}
	h := NewShowHandler(showMock, stateMock, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 5})
	req := &SetShowCancelledRequest{ShowID: "1"}
	req.Body.Value = true

	resp, err := h.SetShowCancelledHandler(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !resp.Body.IsCancelled {
		t.Error("expected is_cancelled=true")
	}
}

func TestSetShowCancelledHandler_NotOwner(t *testing.T) {
	otherUser := uint(99)
	showMock := &testhelpers.MockShowService{
		GetShowFn: func(_ uint) (*contracts.ShowResponse, error) {
			return &contracts.ShowResponse{ID: 1, SubmittedBy: &otherUser, Status: "approved"}, nil
		},
	}
	h := NewShowHandler(showMock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 5})
	req := &SetShowCancelledRequest{ShowID: "1"}
	req.Body.Value = true

	_, err := h.SetShowCancelledHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 403)
}

// ============================================================================
// Mock-based tests: GetMySubmissionsHandler
// ============================================================================

func TestGetMySubmissionsHandler_Success(t *testing.T) {
	showMock := &testhelpers.MockShowService{
		GetUserSubmissionsFn: func(userID uint, limit, offset int) ([]contracts.ShowResponse, int, error) {
			return []contracts.ShowResponse{{ID: 1}, {ID: 2}}, 2, nil
		},
	}
	h := NewShowHandler(showMock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})

	resp, err := h.GetMySubmissionsHandler(ctx, &GetMySubmissionsRequest{Limit: 50})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.Total != 2 {
		t.Errorf("expected total=2, got %d", resp.Body.Total)
	}
}

func TestGetMySubmissionsHandler_ServiceError(t *testing.T) {
	showMock := &testhelpers.MockShowService{
		GetUserSubmissionsFn: func(_ uint, _, _ int) ([]contracts.ShowResponse, int, error) {
			return nil, 0, fmt.Errorf("db error")
		},
	}
	h := NewShowHandler(showMock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})

	_, err := h.GetMySubmissionsHandler(ctx, &GetMySubmissionsRequest{Limit: 50})
	testhelpers.AssertHumaError(t, err, 500)
}

// ============================================================================
// Mock-based tests: AIProcessShowHandler
// ============================================================================

func TestAIProcessShowHandler_Success(t *testing.T) {
	extractMock := &testhelpers.MockExtractionService{
		ExtractShowFn: func(req *contracts.ExtractShowRequest) (*contracts.ExtractShowResponse, error) {
			return &contracts.ExtractShowResponse{Success: true}, nil
		},
	}
	h := NewShowHandler(nil, nil, nil, nil, nil, extractMock, nil, testhelpers.AllShowsVisible(), nil)

	req := &AIProcessShowRequest{}
	req.Body.Type = "text"
	req.Body.Text = "Band at Venue tonight"

	resp, err := h.AIProcessShowHandler(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !resp.Body.Success {
		t.Error("expected success=true")
	}
}

// ============================================================================
// ID Parsing Boundary Tests
// ============================================================================

func TestGetShowHandler_ZeroID(t *testing.T) {
	mock := &testhelpers.MockShowService{
		GetShowFn: func(showID uint) (*contracts.ShowResponse, error) {
			if showID != 0 {
				t.Errorf("expected showID=0, got %d", showID)
			}
			return nil, fmt.Errorf("not found")
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	_, err := h.GetShowHandler(context.Background(), &GetShowRequest{ShowID: "0"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestGetShowHandler_VeryLargeID(t *testing.T) {
	mock := &testhelpers.MockShowService{
		GetShowFn: func(showID uint) (*contracts.ShowResponse, error) {
			return nil, fmt.Errorf("not found")
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	_, err := h.GetShowHandler(context.Background(), &GetShowRequest{ShowID: "4294967295"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestGetShowHandler_OverflowID(t *testing.T) {
	mock := &testhelpers.MockShowService{
		GetShowBySlugFn: func(slug string) (*contracts.ShowResponse, error) {
			return nil, fmt.Errorf("not found")
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	_, err := h.GetShowHandler(context.Background(), &GetShowRequest{ShowID: "99999999999"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestUpdateShowHandler_ZeroID(t *testing.T) {
	mock := &testhelpers.MockShowService{
		GetShowFn: func(showID uint) (*contracts.ShowResponse, error) {
			return nil, fmt.Errorf("not found")
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	_, err := h.UpdateShowHandler(ctx, &UpdateShowRequest{ShowID: "0"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestDeleteShowHandler_ZeroID(t *testing.T) {
	mock := &testhelpers.MockShowService{
		GetShowFn: func(showID uint) (*contracts.ShowResponse, error) {
			return nil, fmt.Errorf("not found")
		},
	}
	h := NewShowHandler(mock, nil, nil, nil, nil, nil, nil, testhelpers.AllShowsVisible(), nil)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	_, err := h.DeleteShowHandler(ctx, &DeleteShowRequest{ShowID: "0"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestDeleteShowHandler_OverflowID(t *testing.T) {
	h := testShowHandler()
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	_, err := h.DeleteShowHandler(ctx, &DeleteShowRequest{ShowID: "99999999999"})
	testhelpers.AssertHumaError(t, err, 400)
}

func TestAIProcessShowHandler_ServiceError(t *testing.T) {
	extractMock := &testhelpers.MockExtractionService{
		ExtractShowFn: func(_ *contracts.ExtractShowRequest) (*contracts.ExtractShowResponse, error) {
			return nil, fmt.Errorf("AI service down")
		},
	}
	h := NewShowHandler(nil, nil, nil, nil, nil, extractMock, nil, testhelpers.AllShowsVisible(), nil)

	req := &AIProcessShowRequest{}
	req.Body.Type = "text"
	req.Body.Text = "test"

	resp, err := h.AIProcessShowHandler(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// AI errors return success=false in body, not huma errors
	if resp.Body.Success {
		t.Error("expected success=false on extraction error")
	}
}
