package admin

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	apperrors "psychic-homily-backend/internal/errors"
	adminm "psychic-homily-backend/internal/models/admin"
	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/testutil"
)

// ============================================================================
// Test helpers
// ============================================================================

func testPendingEditHandler() *PendingEditHandler {
	return NewPendingEditHandler(nil, nil)
}

func pendingEditAdminCtx() context.Context {
	return testhelpers.CtxWithUser(&authm.User{ID: 1, IsAdmin: true, UserTier: "new_user"})
}

func pendingEditTrustedCtx() context.Context {
	return testhelpers.CtxWithUser(&authm.User{ID: 2, IsAdmin: false, UserTier: "trusted_contributor"})
}

func pendingEditNewUserCtx() context.Context {
	return testhelpers.CtxWithUser(&authm.User{ID: 3, IsAdmin: false, UserTier: "new_user"})
}

func pendingEditContributorCtx() context.Context {
	return testhelpers.CtxWithUser(&authm.User{ID: 4, IsAdmin: false, UserTier: "contributor"})
}

func pendingEditLocalAmbassadorCtx() context.Context {
	return testhelpers.CtxWithUser(&authm.User{ID: 5, IsAdmin: false, UserTier: "local_ambassador"})
}

func makePendingEditResponse(id uint) *contracts.PendingEditResponse {
	now := time.Now()
	return &contracts.PendingEditResponse{
		ID:            id,
		EntityType:    "artist",
		EntityID:      10,
		SubmittedBy:   testutil.Ptr[uint](3),
		SubmitterName: "testuser",
		FieldChanges: []adminm.FieldChange{
			{Field: "name", OldValue: "Old", NewValue: "New"},
		},
		Summary:   "Fix name",
		Status:    adminm.PendingEditStatusPending,
		CreatedAt: now,
		UpdatedAt: now,
	}
}

// ============================================================================
// Tests: SuggestEdit — Auth & Validation
// ============================================================================

func TestSuggestEdit_NoUser(t *testing.T) {
	h := testPendingEditHandler()
	_, err := h.SuggestArtistEditHandler(context.Background(), &SuggestEntityEditRequest{
		EntityID: "1",
	})
	testhelpers.AssertHumaError(t, err, 401)
}

func TestSuggestEdit_InvalidEntityID(t *testing.T) {
	h := testPendingEditHandler()
	_, err := h.SuggestArtistEditHandler(pendingEditNewUserCtx(), &SuggestEntityEditRequest{
		EntityID: "abc",
	})
	testhelpers.AssertHumaError(t, err, 400)
}

func TestSuggestEdit_NoChanges(t *testing.T) {
	h := testPendingEditHandler()
	req := &SuggestEntityEditRequest{EntityID: "1"}
	req.Body.Changes = []adminm.FieldChange{}
	req.Body.Summary = "test"
	_, err := h.SuggestArtistEditHandler(pendingEditNewUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 422)
}

func TestSuggestEdit_NoSummary(t *testing.T) {
	h := testPendingEditHandler()
	req := &SuggestEntityEditRequest{EntityID: "1"}
	req.Body.Changes = []adminm.FieldChange{{Field: "name", OldValue: "a", NewValue: "b"}}
	req.Body.Summary = ""
	_, err := h.SuggestArtistEditHandler(pendingEditNewUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 422)
}

func TestSuggestEdit_DisallowedField(t *testing.T) {
	h := testPendingEditHandler()
	req := &SuggestEntityEditRequest{EntityID: "1"}
	req.Body.Changes = []adminm.FieldChange{{Field: "is_active", OldValue: true, NewValue: false}}
	req.Body.Summary = "hack"
	_, err := h.SuggestArtistEditHandler(pendingEditNewUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 422)
}

func TestSuggestEdit_VenueDisallowedField(t *testing.T) {
	h := testPendingEditHandler()
	req := &SuggestEntityEditRequest{EntityID: "1"}
	req.Body.Changes = []adminm.FieldChange{{Field: "verified", OldValue: false, NewValue: true}}
	req.Body.Summary = "verify"
	_, err := h.SuggestVenueEditHandler(pendingEditNewUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 422)
}

// Capacity IS an allowed venue field, so the field-name allowlist waves it
// through and the VALUE gate is the only thing left. That gate matters more
// here than for any text field: nothing below it objects to a bad numeric
// value: a numeric string or a fraction is accepted and coerced with no error
// at any layer (measurements in the utils.WholeNumber doc comment), so a value
// this handler accepts is a value that gets written.
//
// Asserting through the handler (not just ValidateFieldChangeValue) is the
// point: on the trusted-tier branch an approve failure is logged and the
// response is still 200 "submitted for review", so a validator that quietly
// stopped running would look like success from the outside.
func TestSuggestEdit_VenueRejectsBadCapacityValue(t *testing.T) {
	cases := []struct {
		name  string
		value any
	}{
		{"zero", float64(0)},
		{"negative", float64(-40)},
		{"past the ceiling", float64(contracts.MaxVenueCapacity + 1)},
		{"fraction", 3600.7},
		{"numeric string", "3600"},
		{"boolean", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := NewPendingEditHandler(
				&testhelpers.MockPendingEditService{
					CreatePendingEditFn: func(*contracts.CreatePendingEditRequest) (*contracts.PendingEditResponse, error) {
						t.Error("a rejected capacity must never reach the pending queue")
						return nil, nil
					},
				},
				nil,
			)
			req := &SuggestEntityEditRequest{EntityID: "1"}
			req.Body.Changes = []adminm.FieldChange{{Field: "capacity", OldValue: nil, NewValue: c.value}}
			req.Body.Summary = "set the room capacity"
			_, err := h.SuggestVenueEditHandler(pendingEditNewUserCtx(), req)
			testhelpers.AssertHumaError(t, err, 422)
		})
	}
}

// PSY-1703: the label/release twin of the capacity test above. Same reasoning
// applies verbatim: founded_year and release_year are ALLOWED fields, so the
// name allowlist waves them through and the value gate is all that is left,
// over integer columns whose bad values are written silently rather than
// refused anywhere below.
//
// Asserted through the handlers rather than through ValidateFieldChangeValue
// for the same reason as capacity: on the trusted-tier branch an approve failure
// is logged and the response is still 200, so a validator that quietly stopped
// running would look like success from the outside.
func TestSuggestEdit_RejectsBadCatalogYearValues(t *testing.T) {
	maxYear := contracts.MaxCatalogYear()

	// Both entity types, because founded_year and release_year reach the gate
	// through different handlers and only share the registry entry's bounds.
	entities := map[string]struct {
		field  string
		invoke func(*PendingEditHandler, *SuggestEntityEditRequest) error
	}{
		"label": {
			field: "founded_year",
			invoke: func(h *PendingEditHandler, req *SuggestEntityEditRequest) error {
				_, err := h.SuggestLabelEditHandler(pendingEditNewUserCtx(), req)
				return err
			},
		},
		"release": {
			field: "release_year",
			invoke: func(h *PendingEditHandler, req *SuggestEntityEditRequest) error {
				_, err := h.SuggestReleaseEditHandler(pendingEditNewUserCtx(), req)
				return err
			},
		},
	}

	cases := []struct {
		name  string
		value any
	}{
		{"zero", float64(0)},
		{"negative", float64(-1985)},
		{"below the floor", float64(contracts.MinCatalogYear - 1)},
		{"past the ceiling", float64(maxYear + 1)},
		{"trailing digit typo", float64(19850)},
		{"fraction", 1985.7},
		// The encoding this drawer field used to submit. Rejected so the queue
		// stops accumulating rows in the old shape.
		{"numeric string", "1985"},
		{"boolean", true},
		{"object", map[string]any{"year": 1985}},
	}

	for entity, e := range entities {
		for _, c := range cases {
			t.Run(entity+"/"+c.name, func(t *testing.T) {
				h := NewPendingEditHandler(
					&testhelpers.MockPendingEditService{
						CreatePendingEditFn: func(*contracts.CreatePendingEditRequest) (*contracts.PendingEditResponse, error) {
							t.Error("a rejected year must never reach the pending queue")
							return nil, nil
						},
					},
					nil,
				)
				req := &SuggestEntityEditRequest{EntityID: "1"}
				req.Body.Changes = []adminm.FieldChange{{Field: e.field, OldValue: nil, NewValue: c.value}}
				req.Body.Summary = "correct the year"
				testhelpers.AssertHumaError(t, e.invoke(h, req), 422)
			})
		}
	}
}

// The guard must not overshoot: a real year still reaches the queue, and so does
// the clear gesture. Without this, a validator that rejected everything would
// pass the test above.
func TestSuggestEdit_AcceptsValidCatalogYearValues(t *testing.T) {
	maxYear := contracts.MaxCatalogYear()

	for entity, field := range map[string]string{"label": "founded_year", "release": "release_year"} {
		for _, value := range []any{
			float64(contracts.MinCatalogYear), // the floor
			float64(maxYear),                  // next year: an announced release
			float64(1985),
			nil, // clear the field; the column is nullable
		} {
			t.Run(fmt.Sprintf("%s/%v", entity, value), func(t *testing.T) {
				reached := false
				h := NewPendingEditHandler(
					&testhelpers.MockPendingEditService{
						CreatePendingEditFn: func(*contracts.CreatePendingEditRequest) (*contracts.PendingEditResponse, error) {
							reached = true
							return &contracts.PendingEditResponse{ID: 1}, nil
						},
					},
					nil,
				)
				req := &SuggestEntityEditRequest{EntityID: "1"}
				req.Body.Changes = []adminm.FieldChange{{Field: field, OldValue: nil, NewValue: value}}
				req.Body.Summary = "correct the year"

				var err error
				if entity == "label" {
					_, err = h.SuggestLabelEditHandler(pendingEditNewUserCtx(), req)
				} else {
					_, err = h.SuggestReleaseEditHandler(pendingEditNewUserCtx(), req)
				}
				if err != nil {
					t.Fatalf("%s %v is valid and must pass: %v", field, value, err)
				}
				if !reached {
					t.Errorf("%s %v never reached the pending queue", field, value)
				}
			})
		}
	}
}

func TestSuggestEdit_FestivalDisallowedField(t *testing.T) {
	h := testPendingEditHandler()
	req := &SuggestEntityEditRequest{EntityID: "1"}
	req.Body.Changes = []adminm.FieldChange{{Field: "status", OldValue: "announced", NewValue: "cancelled"}}
	req.Body.Summary = "cancel"
	_, err := h.SuggestFestivalEditHandler(pendingEditNewUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 422)
}

// ============================================================================
// Tests: SuggestEdit — New User (creates pending)
// ============================================================================

func TestSuggestEdit_NewUser_CreatesPending(t *testing.T) {
	expected := makePendingEditResponse(1)
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			CreatePendingEditFn: func(req *contracts.CreatePendingEditRequest) (*contracts.PendingEditResponse, error) {
				if req.EntityType != "artist" || req.EntityID != 10 || req.UserID != 3 {
					t.Errorf("unexpected params: %+v", req)
				}
				return expected, nil
			},
		},
		nil,
	)

	req := &SuggestEntityEditRequest{EntityID: "10"}
	req.Body.Changes = []adminm.FieldChange{{Field: "name", OldValue: "Old", NewValue: "New"}}
	req.Body.Summary = "Fix name"

	resp, err := h.SuggestArtistEditHandler(pendingEditNewUserCtx(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.Applied {
		t.Error("expected applied=false for new_user")
	}
	if resp.Body.PendingEdit == nil {
		t.Fatal("expected pending edit in response")
	}
	if resp.Body.PendingEdit.ID != 1 {
		t.Errorf("expected edit ID=1, got %d", resp.Body.PendingEdit.ID)
	}
}

func TestSuggestEdit_Contributor_CreatesPending(t *testing.T) {
	expected := makePendingEditResponse(2)
	expected.SubmittedBy = testutil.Ptr[uint](4)
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			CreatePendingEditFn: func(req *contracts.CreatePendingEditRequest) (*contracts.PendingEditResponse, error) {
				return expected, nil
			},
		},
		nil,
	)

	req := &SuggestEntityEditRequest{EntityID: "10"}
	req.Body.Changes = []adminm.FieldChange{{Field: "city", OldValue: "", NewValue: "Phoenix"}}
	req.Body.Summary = "Add city"

	resp, err := h.SuggestVenueEditHandler(pendingEditContributorCtx(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.Applied {
		t.Error("expected applied=false for contributor")
	}
}

// ============================================================================
// Tests: SuggestEdit — Trusted User (auto-applies)
// ============================================================================

func TestSuggestEdit_TrustedContributor_AutoApplies(t *testing.T) {
	created := makePendingEditResponse(3)
	approved := makePendingEditResponse(3)
	approved.Status = adminm.PendingEditStatusApproved

	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			CreatePendingEditFn: func(req *contracts.CreatePendingEditRequest) (*contracts.PendingEditResponse, error) {
				return created, nil
			},
			ApprovePendingEditFn: func(_ context.Context, editID, reviewerID uint) (*contracts.PendingEditResponse, error) {
				if editID != 3 {
					t.Errorf("expected approve editID=3, got %d", editID)
				}
				return approved, nil
			},
		},
		nil,
	)

	req := &SuggestEntityEditRequest{EntityID: "10"}
	req.Body.Changes = []adminm.FieldChange{{Field: "name", OldValue: "Old", NewValue: "New"}}
	req.Body.Summary = "Fix name"

	resp, err := h.SuggestArtistEditHandler(pendingEditTrustedCtx(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !resp.Body.Applied {
		t.Error("expected applied=true for trusted_contributor")
	}
	if resp.Body.Message != "Changes applied directly" {
		t.Errorf("expected direct apply message, got: %s", resp.Body.Message)
	}
}

func TestSuggestEdit_LocalAmbassador_AutoApplies(t *testing.T) {
	created := makePendingEditResponse(4)
	approved := makePendingEditResponse(4)
	approved.Status = adminm.PendingEditStatusApproved

	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			CreatePendingEditFn: func(req *contracts.CreatePendingEditRequest) (*contracts.PendingEditResponse, error) {
				return created, nil
			},
			ApprovePendingEditFn: func(_ context.Context, editID, reviewerID uint) (*contracts.PendingEditResponse, error) {
				return approved, nil
			},
		},
		nil,
	)

	req := &SuggestEntityEditRequest{EntityID: "10"}
	req.Body.Changes = []adminm.FieldChange{{Field: "name", OldValue: "Old", NewValue: "New"}}
	req.Body.Summary = "Fix name"

	resp, err := h.SuggestArtistEditHandler(pendingEditLocalAmbassadorCtx(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !resp.Body.Applied {
		t.Error("expected applied=true for local_ambassador")
	}
}

func TestSuggestEdit_Admin_AutoApplies(t *testing.T) {
	created := makePendingEditResponse(5)
	approved := makePendingEditResponse(5)
	approved.Status = adminm.PendingEditStatusApproved

	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			CreatePendingEditFn: func(req *contracts.CreatePendingEditRequest) (*contracts.PendingEditResponse, error) {
				return created, nil
			},
			ApprovePendingEditFn: func(_ context.Context, editID, reviewerID uint) (*contracts.PendingEditResponse, error) {
				return approved, nil
			},
		},
		nil,
	)

	req := &SuggestEntityEditRequest{EntityID: "10"}
	req.Body.Changes = []adminm.FieldChange{{Field: "name", OldValue: "Old", NewValue: "New"}}
	req.Body.Summary = "Fix name"

	resp, err := h.SuggestArtistEditHandler(pendingEditAdminCtx(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !resp.Body.Applied {
		t.Error("expected applied=true for admin")
	}
}

// ============================================================================
// Tests: SuggestEdit — Error Cases
// ============================================================================

func TestSuggestEdit_EntityNotFound(t *testing.T) {
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			CreatePendingEditFn: func(req *contracts.CreatePendingEditRequest) (*contracts.PendingEditResponse, error) {
				return nil, apperrors.ErrPendingEditEntityNotFound("artist", 99999)
			},
		},
		nil,
	)

	req := &SuggestEntityEditRequest{EntityID: "99999"}
	req.Body.Changes = []adminm.FieldChange{{Field: "name", OldValue: "a", NewValue: "b"}}
	req.Body.Summary = "test"

	_, err := h.SuggestArtistEditHandler(pendingEditNewUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 404)
}

func TestSuggestEdit_DuplicatePending(t *testing.T) {
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			CreatePendingEditFn: func(req *contracts.CreatePendingEditRequest) (*contracts.PendingEditResponse, error) {
				return nil, apperrors.ErrPendingEditDuplicate(fmt.Errorf("duplicate key value violates unique constraint"))
			},
		},
		nil,
	)

	req := &SuggestEntityEditRequest{EntityID: "10"}
	req.Body.Changes = []adminm.FieldChange{{Field: "name", OldValue: "a", NewValue: "b"}}
	req.Body.Summary = "test"

	_, err := h.SuggestArtistEditHandler(pendingEditNewUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 409)
}

// ============================================================================
// Tests: GetMyPendingEdits
// ============================================================================

func TestGetMyPendingEdits_NoUser(t *testing.T) {
	h := testPendingEditHandler()
	_, err := h.GetMyPendingEditsHandler(context.Background(), &GetMyPendingEditsRequest{})
	testhelpers.AssertHumaError(t, err, 401)
}

func TestGetMyPendingEdits_Success(t *testing.T) {
	edits := []contracts.PendingEditResponse{*makePendingEditResponse(1), *makePendingEditResponse(2)}
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			GetUserPendingEditsFn: func(userID uint, limit, offset int) ([]contracts.PendingEditResponse, int64, error) {
				if userID != 3 {
					t.Errorf("expected userID=3, got %d", userID)
				}
				return edits, 2, nil
			},
		},
		nil,
	)

	resp, err := h.GetMyPendingEditsHandler(pendingEditNewUserCtx(), &GetMyPendingEditsRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.Total != 2 {
		t.Errorf("expected total=2, got %d", resp.Body.Total)
	}
	if len(resp.Body.Edits) != 2 {
		t.Errorf("expected 2 edits, got %d", len(resp.Body.Edits))
	}
}

// ============================================================================
// Tests: CancelMyPendingEdit
// ============================================================================

func TestCancelMyPendingEdit_NoUser(t *testing.T) {
	h := testPendingEditHandler()
	_, err := h.CancelMyPendingEditHandler(context.Background(), &CancelMyPendingEntityEditRequest{EditID: "1"})
	testhelpers.AssertHumaError(t, err, 401)
}

func TestCancelMyPendingEdit_InvalidID(t *testing.T) {
	h := testPendingEditHandler()
	_, err := h.CancelMyPendingEditHandler(pendingEditNewUserCtx(), &CancelMyPendingEntityEditRequest{EditID: "abc"})
	testhelpers.AssertHumaError(t, err, 400)
}

func TestCancelMyPendingEdit_Success(t *testing.T) {
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			CancelPendingEditFn: func(editID, userID uint) error {
				if editID != 5 || userID != 3 {
					t.Errorf("unexpected params: editID=%d, userID=%d", editID, userID)
				}
				return nil
			},
		},
		nil,
	)

	resp, err := h.CancelMyPendingEditHandler(pendingEditNewUserCtx(), &CancelMyPendingEntityEditRequest{EditID: "5"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !resp.Body.Success {
		t.Error("expected success=true")
	}
}

func TestCancelMyPendingEdit_NotFound(t *testing.T) {
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			CancelPendingEditFn: func(editID, userID uint) error {
				return apperrors.ErrPendingEditNotFound()
			},
		},
		nil,
	)

	_, err := h.CancelMyPendingEditHandler(pendingEditNewUserCtx(), &CancelMyPendingEntityEditRequest{EditID: "99"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestCancelMyPendingEdit_WrongUser(t *testing.T) {
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			CancelPendingEditFn: func(editID, userID uint) error {
				return apperrors.ErrPendingEditNotSubmitter()
			},
		},
		nil,
	)

	_, err := h.CancelMyPendingEditHandler(pendingEditNewUserCtx(), &CancelMyPendingEntityEditRequest{EditID: "5"})
	testhelpers.AssertHumaError(t, err, 403)
}

// ============================================================================
// Tests: Admin — List Pending Edits
// ============================================================================

func TestAdminListPendingEdits_Success(t *testing.T) {
	edits := []contracts.PendingEditResponse{*makePendingEditResponse(1)}
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			ListPendingEditsFn: func(filters *contracts.PendingEditFilters) ([]contracts.PendingEditResponse, int64, error) {
				if filters.Status != "pending" {
					t.Errorf("expected status=pending, got %s", filters.Status)
				}
				return edits, 1, nil
			},
		},
		nil,
	)

	resp, err := h.AdminListPendingEditsHandler(pendingEditAdminCtx(), &AdminListPendingEditsRequest{
		Status: "pending",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.Total != 1 {
		t.Errorf("expected total=1, got %d", resp.Body.Total)
	}
}

// ============================================================================
// Tests: Admin — Get Pending Edit
// ============================================================================

func TestAdminGetPendingEdit_NotFound(t *testing.T) {
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			GetPendingEditFn: func(editID uint) (*contracts.PendingEditResponse, error) {
				return nil, nil
			},
		},
		nil,
	)

	_, err := h.AdminGetPendingEditHandler(pendingEditAdminCtx(), &AdminGetPendingEditRequest{EditID: "99"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestAdminGetPendingEdit_Success(t *testing.T) {
	expected := makePendingEditResponse(1)
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			GetPendingEditFn: func(editID uint) (*contracts.PendingEditResponse, error) {
				if editID != 1 {
					t.Errorf("expected editID=1, got %d", editID)
				}
				return expected, nil
			},
		},
		nil,
	)

	resp, err := h.AdminGetPendingEditHandler(pendingEditAdminCtx(), &AdminGetPendingEditRequest{EditID: "1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.ID != 1 {
		t.Errorf("expected ID=1, got %d", resp.Body.ID)
	}
}

// ============================================================================
// Tests: Admin — Approve
// ============================================================================

func TestAdminApprove_Success(t *testing.T) {
	approved := makePendingEditResponse(1)
	approved.Status = adminm.PendingEditStatusApproved
	reviewerID := uint(1)
	approved.ReviewedBy = &reviewerID

	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			ApprovePendingEditFn: func(_ context.Context, editID, rID uint) (*contracts.PendingEditResponse, error) {
				if editID != 1 || rID != 1 {
					t.Errorf("unexpected params: editID=%d, reviewerID=%d", editID, rID)
				}
				return approved, nil
			},
		},
		&testhelpers.MockAuditLogService{},
	)

	resp, err := h.AdminApprovePendingEditHandler(pendingEditAdminCtx(), &AdminApprovePendingEditRequest{EditID: "1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.Status != adminm.PendingEditStatusApproved {
		t.Errorf("expected approved status, got %s", resp.Body.Status)
	}
}

func TestAdminApprove_NotFound(t *testing.T) {
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			ApprovePendingEditFn: func(_ context.Context, editID, rID uint) (*contracts.PendingEditResponse, error) {
				return nil, apperrors.ErrPendingEditNotFound()
			},
		},
		nil,
	)

	_, err := h.AdminApprovePendingEditHandler(pendingEditAdminCtx(), &AdminApprovePendingEditRequest{EditID: "99"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestAdminApprove_AlreadyReviewed(t *testing.T) {
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			ApprovePendingEditFn: func(_ context.Context, editID, rID uint) (*contracts.PendingEditResponse, error) {
				return nil, apperrors.ErrPendingEditNotPending("approved")
			},
		},
		nil,
	)

	_, err := h.AdminApprovePendingEditHandler(pendingEditAdminCtx(), &AdminApprovePendingEditRequest{EditID: "1"})
	testhelpers.AssertHumaError(t, err, 409)
}

// ============================================================================
// Tests: Admin — Reject
// ============================================================================

func TestAdminReject_EmptyReason(t *testing.T) {
	h := testPendingEditHandler()
	req := &AdminRejectPendingEditRequest{EditID: "1"}
	req.Body.Reason = ""
	_, err := h.AdminRejectPendingEditHandler(pendingEditAdminCtx(), req)
	testhelpers.AssertHumaError(t, err, 422)
}

func TestAdminReject_Success(t *testing.T) {
	rejected := makePendingEditResponse(1)
	rejected.Status = adminm.PendingEditStatusRejected
	reason := "Name should be 'The Rebel Lounge' not 'Rebel Lounge'"
	rejected.RejectionReason = &reason

	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			RejectPendingEditFn: func(editID, rID uint, r string) (*contracts.PendingEditResponse, error) {
				if r != reason {
					t.Errorf("expected reason=%q, got %q", reason, r)
				}
				return rejected, nil
			},
		},
		&testhelpers.MockAuditLogService{},
	)

	req := &AdminRejectPendingEditRequest{EditID: "1"}
	req.Body.Reason = reason

	resp, err := h.AdminRejectPendingEditHandler(pendingEditAdminCtx(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.Status != adminm.PendingEditStatusRejected {
		t.Errorf("expected rejected status, got %s", resp.Body.Status)
	}
	if resp.Body.RejectionReason == nil || *resp.Body.RejectionReason != reason {
		t.Errorf("expected rejection reason")
	}
}

func TestAdminReject_NotFound(t *testing.T) {
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			RejectPendingEditFn: func(editID, rID uint, r string) (*contracts.PendingEditResponse, error) {
				return nil, apperrors.ErrPendingEditNotFound()
			},
		},
		nil,
	)

	req := &AdminRejectPendingEditRequest{EditID: "99"}
	req.Body.Reason = "bad"
	_, err := h.AdminRejectPendingEditHandler(pendingEditAdminCtx(), req)
	testhelpers.AssertHumaError(t, err, 404)
}

// ============================================================================
// Tests: Admin — Get Entity Pending Edits
// ============================================================================

func TestAdminGetEntityPendingEdits_InvalidEntityType(t *testing.T) {
	h := testPendingEditHandler()
	_, err := h.AdminGetEntityPendingEditsHandler(pendingEditAdminCtx(), &AdminGetEntityPendingEditsRequest{
		EntityType: "show", EntityID: "1",
	})
	testhelpers.AssertHumaError(t, err, 422)
}

func TestAdminGetEntityPendingEdits_Success(t *testing.T) {
	edits := []contracts.PendingEditResponse{*makePendingEditResponse(1)}
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			GetPendingEditsForEntityFn: func(entityType string, entityID uint) ([]contracts.PendingEditResponse, error) {
				if entityType != "artist" || entityID != 10 {
					t.Errorf("unexpected params: type=%s, id=%d", entityType, entityID)
				}
				return edits, nil
			},
		},
		nil,
	)

	resp, err := h.AdminGetEntityPendingEditsHandler(pendingEditAdminCtx(), &AdminGetEntityPendingEditsRequest{
		EntityType: "artist", EntityID: "10",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Body.Edits) != 1 {
		t.Errorf("expected 1 edit, got %d", len(resp.Body.Edits))
	}
}

// ============================================================================
// Tests: canEditDirectly
// ============================================================================

func TestCanEditDirectly(t *testing.T) {
	tests := []struct {
		name     string
		user     *authm.User
		expected bool
	}{
		{"admin", &authm.User{IsAdmin: true, UserTier: "new_user"}, true},
		{"trusted_contributor", &authm.User{IsAdmin: false, UserTier: "trusted_contributor"}, true},
		{"local_ambassador", &authm.User{IsAdmin: false, UserTier: "local_ambassador"}, true},
		{"new_user", &authm.User{IsAdmin: false, UserTier: "new_user"}, false},
		{"contributor", &authm.User{IsAdmin: false, UserTier: "contributor"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := canEditDirectly(tt.user); got != tt.expected {
				t.Errorf("canEditDirectly(%s) = %v, want %v", tt.name, got, tt.expected)
			}
		})
	}
}

// ============================================================================
// Tests: Allowed fields validation
// ============================================================================

func TestAllowedEditFields(t *testing.T) {
	// Artist allowed (image_url added in PSY-521)
	artist := allowedEditFields("artist")
	for _, f := range []string{"name", "city", "state", "instagram", "bandcamp", "description", "image_url"} {
		if !artist[f] {
			t.Errorf("expected %s to be allowed for artist", f)
		}
	}
	// Artist disallowed
	for _, f := range []string{"slug", "is_active", "data_source", "created_at"} {
		if artist[f] {
			t.Errorf("expected %s to be disallowed for artist", f)
		}
	}

	// Venue allowed (image_url added in PSY-521)
	venue := allowedEditFields("venue")
	for _, f := range []string{"name", "address", "city", "zipcode", "website", "image_url"} {
		if !venue[f] {
			t.Errorf("expected %s to be allowed for venue", f)
		}
	}
	// Venue disallowed
	for _, f := range []string{"verified", "submitted_by", "auto_approve"} {
		if venue[f] {
			t.Errorf("expected %s to be disallowed for venue", f)
		}
	}

	// Festival allowed
	festival := allowedEditFields("festival")
	for _, f := range []string{"name", "description", "website", "ticket_url", "flyer_url"} {
		if !festival[f] {
			t.Errorf("expected %s to be allowed for festival", f)
		}
	}
	// Festival disallowed
	for _, f := range []string{"status", "slug", "series_slug", "edition_year"} {
		if festival[f] {
			t.Errorf("expected %s to be disallowed for festival", f)
		}
	}

	// Label allowed (image_url added in PSY-521)
	label := allowedEditFields("label")
	for _, f := range []string{"name", "city", "state", "founded_year", "description", "image_url"} {
		if !label[f] {
			t.Errorf("expected %s to be allowed for label", f)
		}
	}
}

// ============================================================================
// Tests: SuggestEdit — URL field value validation (PSY-549)
// ============================================================================
//
// These cover the gate added in PSY-549: contributors (and trusted users on
// the auto-apply path) cannot land non-http/https URLs or oversize strings
// in the pending queue. Without this gate, a bare-handle / javascript: /
// data: URL would sit in pending_entity_edits and be applied verbatim by
// ApprovePendingEdit (which doesn't re-validate).
//
// Tests that exercise the rejection path use testPendingEditHandler() —
// nil services — so a successful service call would nil-panic, proving
// validation rejected the request before any service work happened.

func TestSuggestEdit_RejectsInvalidURLValues(t *testing.T) {
	h := testPendingEditHandler()
	cases := []struct {
		name    string
		entity  string
		field   string
		value   any
		summary string
	}{
		{"javascript scheme on image_url", "artist", "image_url", "javascript:alert(1)", "phishy"},
		{"data scheme on image_url", "venue", "image_url", "data:image/png;base64,AAAA", "data url"},
		{"bare handle on instagram", "artist", "instagram", "@someone", "fix instagram"},
		{"ftp scheme on website", "label", "website", "ftp://example.com", "ftp link"},
		{"oversize instagram", "artist", "instagram", "https://instagram.com/" + strings.Repeat("a", 300), "long"},
		{"non-string website", "venue", "website", 42, "weird value"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := &SuggestEntityEditRequest{EntityID: "1"}
			req.Body.Changes = []adminm.FieldChange{
				{Field: c.field, OldValue: nil, NewValue: c.value},
			}
			req.Body.Summary = c.summary
			var err error
			switch c.entity {
			case "artist":
				_, err = h.SuggestArtistEditHandler(pendingEditNewUserCtx(), req)
			case "venue":
				_, err = h.SuggestVenueEditHandler(pendingEditNewUserCtx(), req)
			case "label":
				_, err = h.SuggestLabelEditHandler(pendingEditNewUserCtx(), req)
			default:
				t.Fatalf("unknown entity %q in test case", c.entity)
			}
			testhelpers.AssertHumaError(t, err, 422)
		})
	}
}

func TestSuggestEdit_AcceptsValidHTTPSImageURL(t *testing.T) {
	expected := makePendingEditResponse(99)
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			CreatePendingEditFn: func(req *contracts.CreatePendingEditRequest) (*contracts.PendingEditResponse, error) {
				return expected, nil
			},
		},
		nil,
	)

	req := &SuggestEntityEditRequest{EntityID: "10"}
	req.Body.Changes = []adminm.FieldChange{
		{Field: "image_url", OldValue: nil, NewValue: "https://example.com/cover.jpg"},
	}
	req.Body.Summary = "add image"

	if _, err := h.SuggestArtistEditHandler(pendingEditNewUserCtx(), req); err != nil {
		t.Fatalf("valid https URL should be accepted: %v", err)
	}
}

func TestSuggestEdit_AcceptsEmptyURL(t *testing.T) {
	// Empty string means "clear the field" — should pass through.
	expected := makePendingEditResponse(100)
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			CreatePendingEditFn: func(req *contracts.CreatePendingEditRequest) (*contracts.PendingEditResponse, error) {
				return expected, nil
			},
		},
		nil,
	)

	req := &SuggestEntityEditRequest{EntityID: "10"}
	req.Body.Changes = []adminm.FieldChange{
		{Field: "instagram", OldValue: "https://instagram.com/old", NewValue: ""},
	}
	req.Body.Summary = "remove socials"

	if _, err := h.SuggestArtistEditHandler(pendingEditNewUserCtx(), req); err != nil {
		t.Fatalf("empty value should clear the field: %v", err)
	}
}

func TestSuggestEdit_NonURLFieldUnaffected(t *testing.T) {
	// Name change with arbitrary text — URL validation must NOT fire.
	expected := makePendingEditResponse(101)
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			CreatePendingEditFn: func(req *contracts.CreatePendingEditRequest) (*contracts.PendingEditResponse, error) {
				return expected, nil
			},
		},
		nil,
	)

	req := &SuggestEntityEditRequest{EntityID: "10"}
	req.Body.Changes = []adminm.FieldChange{
		{Field: "name", OldValue: "Old", NewValue: "New Name (any text is fine here)"},
	}
	req.Body.Summary = "rename"

	if _, err := h.SuggestArtistEditHandler(pendingEditNewUserCtx(), req); err != nil {
		t.Fatalf("non-URL field change should pass: %v", err)
	}
}

func TestSuggestEdit_AutoApplyPathStillGates(t *testing.T) {
	// Both trusted_contributor and admin auto-apply at suggest time.
	// Validation MUST run before the service call, otherwise these users
	// could land javascript: URLs directly into entity rows.
	h := testPendingEditHandler()
	cases := []struct {
		name string
		ctx  context.Context
	}{
		{"trusted_contributor", pendingEditTrustedCtx()},
		{"admin", pendingEditAdminCtx()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := &SuggestEntityEditRequest{EntityID: "1"}
			req.Body.Changes = []adminm.FieldChange{
				{Field: "image_url", OldValue: nil, NewValue: "javascript:alert(1)"},
			}
			req.Body.Summary = "xss attempt"
			_, err := h.SuggestArtistEditHandler(c.ctx, req)
			testhelpers.AssertHumaError(t, err, 422)
		})
	}
}

// ============================================================================
// Tests: SuggestReleaseEditHandler — a thin wrapper over the shared
// suggestEdit path (already exercised by the artist/venue/festival cases).
// One happy path + one error path confirm the release allowlist is wired.
// ============================================================================

func TestSuggestReleaseEditHandler_NewUser_CreatesPending(t *testing.T) {
	expected := makePendingEditResponse(11)
	expected.EntityType = "release"
	h := NewPendingEditHandler(
		&testhelpers.MockPendingEditService{
			CreatePendingEditFn: func(req *contracts.CreatePendingEditRequest) (*contracts.PendingEditResponse, error) {
				if req.EntityType != "release" || req.EntityID != 10 {
					t.Errorf("unexpected params: %+v", req)
				}
				return expected, nil
			},
		},
		nil,
	)

	req := &SuggestEntityEditRequest{EntityID: "10"}
	req.Body.Changes = []adminm.FieldChange{{Field: "title", OldValue: "Old", NewValue: "New"}}
	req.Body.Summary = "Fix title"

	resp, err := h.SuggestReleaseEditHandler(pendingEditNewUserCtx(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.PendingEdit == nil || resp.Body.PendingEdit.ID != 11 {
		t.Errorf("expected pending edit ID=11, got %+v", resp.Body.PendingEdit)
	}
}

func TestSuggestReleaseEditHandler_DisallowedField(t *testing.T) {
	h := testPendingEditHandler()
	req := &SuggestEntityEditRequest{EntityID: "1"}
	// "label_id" is not on the release allowlist (title/release_year/
	// release_date/release_type/cover_art_url/description only).
	req.Body.Changes = []adminm.FieldChange{{Field: "label_id", OldValue: 1, NewValue: 2}}
	req.Body.Summary = "reassign label"
	_, err := h.SuggestReleaseEditHandler(pendingEditNewUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 422)
}
