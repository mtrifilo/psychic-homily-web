package catalog

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
)

func testArtistRelationshipHandler() *ArtistRelationshipHandler {
	return NewArtistRelationshipHandler(nil, nil)
}

// --- GetArtistGraphHandler ---

func TestGetArtistGraph_InvalidID(t *testing.T) {
	h := testArtistRelationshipHandler()
	req := &GetArtistGraphRequest{ArtistID: "abc"}

	_, err := h.GetArtistGraphHandler(context.Background(), req)
	testhelpers.AssertHumaError(t, err, 400)
}

func TestGetArtistGraph_TypesParsing(t *testing.T) {
	var capturedTypes []string
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			GetArtistGraphFn: func(artistID uint, types []string, userID uint) (*contracts.ArtistGraph, error) {
				capturedTypes = types
				return &contracts.ArtistGraph{}, nil
			},
		},
		nil,
	)
	req := &GetArtistGraphRequest{ArtistID: "1", Types: "similar,shared_bills"}

	_, err := h.GetArtistGraphHandler(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(capturedTypes) != 2 || capturedTypes[0] != "similar" || capturedTypes[1] != "shared_bills" {
		t.Errorf("expected types [similar shared_bills], got %v", capturedTypes)
	}
}

// PSY-363: handler accepts festival_cobill as a valid type filter and
// passes it through to the service unchanged.
func TestGetArtistGraph_FestivalCobillTypePassedThrough(t *testing.T) {
	var capturedTypes []string
	mockGraph := &contracts.ArtistGraph{
		Center: contracts.ArtistGraphNode{ID: 1, Name: "C"},
		Links: []contracts.ArtistGraphLink{
			{
				SourceID: 1,
				TargetID: 2,
				Type:     "festival_cobill",
				Score:    0.4,
				Detail: map[string]interface{}{
					"festival_names":   "Coachella",
					"count":            1,
					"most_recent_year": 2025,
				},
			},
		},
	}
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			GetArtistGraphFn: func(artistID uint, types []string, userID uint) (*contracts.ArtistGraph, error) {
				capturedTypes = types
				return mockGraph, nil
			},
		},
		nil,
	)
	req := &GetArtistGraphRequest{ArtistID: "1", Types: "festival_cobill"}

	resp, err := h.GetArtistGraphHandler(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(capturedTypes) != 1 || capturedTypes[0] != "festival_cobill" {
		t.Errorf("expected types [festival_cobill], got %v", capturedTypes)
	}
	if resp == nil || len(resp.Body.Links) != 1 {
		t.Fatalf("expected 1 link in response, got %v", resp)
	}
	if resp.Body.Links[0].Type != "festival_cobill" {
		t.Errorf("expected link type festival_cobill, got %q", resp.Body.Links[0].Type)
	}
}

// PSY-363: festival_cobill works alongside other types in a multi-value filter.
func TestGetArtistGraph_FestivalCobillCombinedWithOtherTypes(t *testing.T) {
	var capturedTypes []string
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			GetArtistGraphFn: func(artistID uint, types []string, userID uint) (*contracts.ArtistGraph, error) {
				capturedTypes = types
				return &contracts.ArtistGraph{}, nil
			},
		},
		nil,
	)
	req := &GetArtistGraphRequest{ArtistID: "1", Types: "similar,festival_cobill,shared_bills"}

	_, err := h.GetArtistGraphHandler(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"similar", "festival_cobill", "shared_bills"}
	if len(capturedTypes) != len(want) {
		t.Fatalf("expected %v, got %v", want, capturedTypes)
	}
	for i, v := range capturedTypes {
		if v != want[i] {
			t.Errorf("at %d: expected %q, got %q", i, want[i], v)
		}
	}
}

// --- GetRelatedArtistsHandler ---

func TestGetRelatedArtists_InvalidID(t *testing.T) {
	h := testArtistRelationshipHandler()
	req := &GetRelatedArtistsRequest{ArtistID: "abc"}

	_, err := h.GetRelatedArtistsHandler(context.Background(), req)
	testhelpers.AssertHumaError(t, err, 400)
}

// --- CreateRelationshipHandler ---

func TestCreateRelationship_NoAuth(t *testing.T) {
	h := testArtistRelationshipHandler()
	req := &CreateRelationshipRequest{}
	req.Body.SourceArtistID = 1
	req.Body.TargetArtistID = 2
	req.Body.Type = "similar"

	_, err := h.CreateRelationshipHandler(context.Background(), req)
	testhelpers.AssertHumaError(t, err, 401)
}

func TestCreateRelationship_MissingSourceID(t *testing.T) {
	h := testArtistRelationshipHandler()
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	req := &CreateRelationshipRequest{}
	req.Body.TargetArtistID = 2
	req.Body.Type = "similar"

	_, err := h.CreateRelationshipHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 422)
}

func TestCreateRelationship_MissingType(t *testing.T) {
	h := testArtistRelationshipHandler()
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	req := &CreateRelationshipRequest{}
	req.Body.SourceArtistID = 1
	req.Body.TargetArtistID = 2

	_, err := h.CreateRelationshipHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 422)
}

func TestCreateRelationship_MissingTypeKeepsRequiredMessage(t *testing.T) {
	var calls createRelationshipCalls
	h := handlerRecordingCreateCalls(&calls)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	req := &CreateRelationshipRequest{}
	req.Body.SourceArtistID = 1
	req.Body.TargetArtistID = 2

	_, err := h.CreateRelationshipHandler(ctx, req)
	testhelpers.AssertHumaErrorWithDetail(t, err, 422, "Relationship type is required")
	if len(calls.createdTypes) != 0 || len(calls.votedTypes) != 0 {
		t.Errorf("expected no writes, got creates %v and votes %v", calls.createdTypes, calls.votedTypes)
	}
}

// createRelationshipCalls records every service write the create handler makes.
type createRelationshipCalls struct {
	createdTypes   []string
	createdBy      []uint
	votedTypes     []string
}

func handlerRecordingCreateCalls(calls *createRelationshipCalls) *ArtistRelationshipHandler {
	return NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			CreateRelationshipFn: func(sourceID, targetID uint, relType string, assertedByUserID uint) (*catalogm.ArtistRelationship, error) {
				calls.createdTypes = append(calls.createdTypes, relType)
				calls.createdBy = append(calls.createdBy, assertedByUserID)
				return &catalogm.ArtistRelationship{}, nil
			},
			VoteFn: func(artistA, artistB uint, relType string, userID uint, isUpvote bool) error {
				calls.votedTypes = append(calls.votedTypes, relType)
				return nil
			},
		},
		nil,
	)
}

func TestCreateRelationship_UserCreatableTypesSucceed(t *testing.T) {
	for _, relType := range []string{"similar", "side_project", "member_of"} {
		t.Run(relType, func(t *testing.T) {
			var calls createRelationshipCalls
			h := handlerRecordingCreateCalls(&calls)
			ctx := testhelpers.CtxWithUser(&authm.User{ID: 7})
			req := &CreateRelationshipRequest{}
			req.Body.SourceArtistID = 1
			req.Body.TargetArtistID = 2
			req.Body.Type = relType

			resp, err := h.CreateRelationshipHandler(ctx, req)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !resp.Body.Success {
				t.Errorf("expected success")
			}
			if len(calls.createdTypes) != 1 || calls.createdTypes[0] != relType {
				t.Errorf("expected one create of %q, got %v", relType, calls.createdTypes)
			}
			if len(calls.createdBy) != 1 || calls.createdBy[0] != 7 {
				t.Errorf("expected the link asserted by the acting user 7, got %v", calls.createdBy)
			}
			if len(calls.votedTypes) != 1 || calls.votedTypes[0] != relType {
				t.Errorf("expected the creator's upvote on %q, got %v", relType, calls.votedTypes)
			}
		})
	}
}

func TestCreateRelationship_RejectsTypesOutsideAllowedSet(t *testing.T) {
	for _, relType := range []string{
		"shared_label", "radio_cooccurrence", "shared_bills", "festival_cobill",
		"not_a_real_type", "Similar", " similar",
	} {
		t.Run(relType, func(t *testing.T) {
			var calls createRelationshipCalls
			h := handlerRecordingCreateCalls(&calls)
			ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
			req := &CreateRelationshipRequest{}
			req.Body.SourceArtistID = 1
			req.Body.TargetArtistID = 2
			req.Body.Type = relType

			_, err := h.CreateRelationshipHandler(ctx, req)
			testhelpers.AssertHumaErrorWithDetail(t, err, 422,
				"Relationship type must be one of: similar, side_project, member_of")
			if len(calls.createdTypes) != 0 || len(calls.votedTypes) != 0 {
				t.Errorf("expected no writes, got creates %v and votes %v", calls.createdTypes, calls.votedTypes)
			}
		})
	}
}

// A link that is already hand-made answers 409 with the service's message,
// which keeps the words the artist page's suggest form matches on ("already
// exists"), and casts no vote.
func TestCreateRelationship_AlreadyHandMadeIsConflict(t *testing.T) {
	voted := false
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			CreateRelationshipFn: func(sourceID, targetID uint, relType string, assertedByUserID uint) (*catalogm.ArtistRelationship, error) {
				return nil, apperrors.ErrArtistRelationshipExists(sourceID, targetID, relType)
			},
			VoteFn: func(artistA, artistB uint, relType string, userID uint, isUpvote bool) error {
				voted = true
				return nil
			},
		},
		nil,
	)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 3})
	req := &CreateRelationshipRequest{}
	req.Body.SourceArtistID = 1
	req.Body.TargetArtistID = 2
	req.Body.Type = "similar"

	_, err := h.CreateRelationshipHandler(ctx, req)
	testhelpers.AssertHumaErrorWithDetail(t, err, 409,
		"relationship already exists between artists 1 and 2 (type: similar)")
	if voted {
		t.Errorf("a refused create must cast no vote")
	}
}

// Any other service failure stays a 500.
func TestCreateRelationship_OtherFailureIsServerError(t *testing.T) {
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			CreateRelationshipFn: func(sourceID, targetID uint, relType string, assertedByUserID uint) (*catalogm.ArtistRelationship, error) {
				return nil, fmt.Errorf("database unavailable")
			},
		},
		nil,
	)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 3})
	req := &CreateRelationshipRequest{}
	req.Body.SourceArtistID = 1
	req.Body.TargetArtistID = 2
	req.Body.Type = "similar"

	_, err := h.CreateRelationshipHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 500)
}

// --- VoteHandler ---

func TestVote_NoAuth(t *testing.T) {
	h := testArtistRelationshipHandler()
	req := &VoteRelationshipRequest{SourceID: "1", TargetID: "2"}
	req.Body.Type = "similar"
	req.Body.IsUpvote = true

	_, err := h.VoteHandler(context.Background(), req)
	testhelpers.AssertHumaError(t, err, 401)
}

func TestVote_InvalidSourceID(t *testing.T) {
	h := testArtistRelationshipHandler()
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	req := &VoteRelationshipRequest{SourceID: "abc", TargetID: "2"}
	req.Body.Type = "similar"

	_, err := h.VoteHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 400)
}

func TestVote_InvalidTargetID(t *testing.T) {
	h := testArtistRelationshipHandler()
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	req := &VoteRelationshipRequest{SourceID: "1", TargetID: "abc"}
	req.Body.Type = "similar"

	_, err := h.VoteHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 400)
}

func TestVote_MissingType(t *testing.T) {
	h := testArtistRelationshipHandler()
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	req := &VoteRelationshipRequest{SourceID: "1", TargetID: "2"}

	_, err := h.VoteHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 422)
}

// --- RemoveVoteHandler ---

func TestRemoveVote_NoAuth(t *testing.T) {
	h := testArtistRelationshipHandler()
	req := &RemoveRelationshipVoteRequest{SourceID: "1", TargetID: "2", Type: "similar"}

	_, err := h.RemoveVoteHandler(context.Background(), req)
	testhelpers.AssertHumaError(t, err, 401)
}

func TestRemoveVote_MissingType(t *testing.T) {
	h := testArtistRelationshipHandler()
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
	req := &RemoveRelationshipVoteRequest{SourceID: "1", TargetID: "2"}

	_, err := h.RemoveVoteHandler(ctx, req)
	testhelpers.AssertHumaError(t, err, 422)
}

type voteErrorCase struct {
	name   string
	err    error
	status int
}

// voteErrorCases are the service answers both vote handlers translate.
var voteErrorCases = []voteErrorCase{
	{"computed link refused", apperrors.ErrArtistRelationshipComputed(), 422},
	{"relationship not found", apperrors.ErrArtistRelationshipNotFound(), 404},
	{"infrastructure fault", fmt.Errorf("pq: connection reset"), 500},
}

// removeVoteErrorCases adds the answer only RemoveVote gives: the caller has no
// vote to remove.
var removeVoteErrorCases = append(slices.Clone(voteErrorCases),
	voteErrorCase{"vote not found", apperrors.ErrArtistRelationshipVoteNotFound(), 404})

// TestVote_InfrastructureFaultHidesInternalText pins that a 500 from either
// vote endpoint carries a fixed message, never the wrapped database error.
func TestVote_InfrastructureFaultHidesInternalText(t *testing.T) {
	internal := fmt.Errorf("failed to count upvotes: pq: relation does not exist")
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			VoteFn:       func(uint, uint, string, uint, bool) error { return internal },
			RemoveVoteFn: func(uint, uint, string, uint) error { return internal },
		},
		nil,
	)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})

	voteReq := &VoteRelationshipRequest{SourceID: "1", TargetID: "2"}
	voteReq.Body.Type = "similar"
	_, err := h.VoteHandler(ctx, voteReq)
	testhelpers.AssertHumaErrorWithDetail(t, err, 500, "Failed to vote")

	removeReq := &RemoveRelationshipVoteRequest{SourceID: "1", TargetID: "2", Type: "similar"}
	_, err = h.RemoveVoteHandler(ctx, removeReq)
	testhelpers.AssertHumaErrorWithDetail(t, err, 500, "Failed to remove vote")
}

func TestVote_MapsServiceErrors(t *testing.T) {
	for _, tc := range voteErrorCases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewArtistRelationshipHandler(
				&testhelpers.MockArtistRelationshipService{
					VoteFn: func(artistA, artistB uint, relType string, userID uint, isUpvote bool) error {
						return tc.err
					},
				},
				nil,
			)
			ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
			req := &VoteRelationshipRequest{SourceID: "1", TargetID: "2"}
			req.Body.Type = "shared_bills"
			req.Body.IsUpvote = true

			_, err := h.VoteHandler(ctx, req)
			testhelpers.AssertHumaError(t, err, tc.status)
		})
	}
}

func TestRemoveVote_MapsServiceErrors(t *testing.T) {
	for _, tc := range removeVoteErrorCases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewArtistRelationshipHandler(
				&testhelpers.MockArtistRelationshipService{
					RemoveVoteFn: func(artistA, artistB uint, relType string, userID uint) error {
						return tc.err
					},
				},
				nil,
			)
			ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})
			req := &RemoveRelationshipVoteRequest{SourceID: "1", TargetID: "2", Type: "shared_bills"}

			_, err := h.RemoveVoteHandler(ctx, req)
			testhelpers.AssertHumaError(t, err, tc.status)
		})
	}
}

func TestVoteHandlers_SucceedWhenServiceSucceeds(t *testing.T) {
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			VoteFn:       func(uint, uint, string, uint, bool) error { return nil },
			RemoveVoteFn: func(uint, uint, string, uint) error { return nil },
		},
		nil,
	)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1})

	voteReq := &VoteRelationshipRequest{SourceID: "1", TargetID: "2"}
	voteReq.Body.Type = "similar"
	if _, err := h.VoteHandler(ctx, voteReq); err != nil {
		t.Errorf("vote: unexpected error %v", err)
	}
	removeReq := &RemoveRelationshipVoteRequest{SourceID: "1", TargetID: "2", Type: "similar"}
	if _, err := h.RemoveVoteHandler(ctx, removeReq); err != nil {
		t.Errorf("remove vote: unexpected error %v", err)
	}
}

// --- splitAndTrim ---

func TestSplitAndTrim(t *testing.T) {
	tests := []struct {
		input    string
		expected []string
	}{
		{"similar,shared_bills", []string{"similar", "shared_bills"}},
		{"similar, shared_bills , side_project", []string{"similar", "shared_bills", "side_project"}},
		{"", []string{}},
		{"similar", []string{"similar"}},
		{" , , ", []string{}},
	}

	for _, tt := range tests {
		result := splitAndTrim(tt.input)
		if len(result) != len(tt.expected) {
			t.Errorf("splitAndTrim(%q) = %v, want %v", tt.input, result, tt.expected)
		}
		for i, v := range result {
			if v != tt.expected[i] {
				t.Errorf("splitAndTrim(%q)[%d] = %q, want %q", tt.input, i, v, tt.expected[i])
			}
		}
	}
}

// --- GetArtistBillCompositionHandler ---

func TestGetArtistBillComposition_InvalidID(t *testing.T) {
	h := testArtistRelationshipHandler()
	_, err := h.GetArtistBillCompositionHandler(context.Background(), &GetArtistBillCompositionRequest{ArtistID: "abc"})
	testhelpers.AssertHumaError(t, err, 400)
}

func TestGetArtistBillComposition_NegativeMonths(t *testing.T) {
	h := testArtistRelationshipHandler()
	_, err := h.GetArtistBillCompositionHandler(context.Background(), &GetArtistBillCompositionRequest{ArtistID: "1", Months: -1})
	testhelpers.AssertHumaError(t, err, 422)
}

func TestGetArtistBillComposition_Success(t *testing.T) {
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			GetArtistBillCompositionFn: func(artistID uint, months int) (*contracts.ArtistBillComposition, error) {
				if artistID != 1 || months != 12 {
					t.Errorf("unexpected params artistID=%d months=%d", artistID, months)
				}
				bc := &contracts.ArtistBillComposition{}
				bc.Stats.TotalShows = 5
				bc.TimeFilterMonths = months
				return bc, nil
			},
		},
		nil,
	)
	resp, err := h.GetArtistBillCompositionHandler(context.Background(), &GetArtistBillCompositionRequest{ArtistID: "1", Months: 12})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.Stats.TotalShows != 5 {
		t.Errorf("expected total shows=5, got %d", resp.Body.Stats.TotalShows)
	}
}

func TestGetArtistBillComposition_NotFound(t *testing.T) {
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			GetArtistBillCompositionFn: func(_ uint, _ int) (*contracts.ArtistBillComposition, error) {
				// Handler maps the typed ArtistError (not-found) to 404.
				return nil, apperrors.ErrArtistNotFound(99)
			},
		},
		nil,
	)
	_, err := h.GetArtistBillCompositionHandler(context.Background(), &GetArtistBillCompositionRequest{ArtistID: "99"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestGetArtistBillComposition_ServiceError(t *testing.T) {
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			GetArtistBillCompositionFn: func(_ uint, _ int) (*contracts.ArtistBillComposition, error) {
				return nil, fmt.Errorf("db error")
			},
		},
		nil,
	)
	_, err := h.GetArtistBillCompositionHandler(context.Background(), &GetArtistBillCompositionRequest{ArtistID: "1"})
	testhelpers.AssertHumaError(t, err, 500)
}

// --- DeleteRelationshipHandler (admin) ---

func TestDeleteRelationship_Success(t *testing.T) {
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			DeleteRelationshipFn: func(sourceID, targetID uint, relType string) error {
				if sourceID != 1 || targetID != 2 || relType != "similar" {
					t.Errorf("unexpected params source=%d target=%d type=%q", sourceID, targetID, relType)
				}
				return nil
			},
		},
		nil,
	)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1, IsAdmin: true})
	_, err := h.DeleteRelationshipHandler(ctx, &DeleteRelationshipRequest{SourceID: "1", TargetID: "2", Type: "similar"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeleteRelationship_ServiceError(t *testing.T) {
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			DeleteRelationshipFn: func(_, _ uint, _ string) error {
				return fmt.Errorf("db error")
			},
		},
		nil,
	)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1, IsAdmin: true})
	_, err := h.DeleteRelationshipHandler(ctx, &DeleteRelationshipRequest{SourceID: "1", TargetID: "2", Type: "similar"})
	testhelpers.AssertHumaError(t, err, 500)
}

// --- DeriveRelationshipsHandler (admin) ---

func TestDeriveRelationships_Success(t *testing.T) {
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			DeriveSharedBillsFn: func(minShows int) (int64, error) {
				if minShows != contracts.DefaultSharedBillsMinShows {
					t.Errorf("expected minShows=%d, got %d", contracts.DefaultSharedBillsMinShows, minShows)
				}
				return 7, nil
			},
			DeriveSharedLabelsFn: func(minLabels int) (int64, error) {
				if minLabels != contracts.DefaultSharedLabelsMinLabels {
					t.Errorf("expected minLabels=%d, got %d", contracts.DefaultSharedLabelsMinLabels, minLabels)
				}
				return 3, nil
			},
			DeriveMusicBrainzArtistRelsFn: func(_ context.Context) (contracts.MusicBrainzArtistRelsResult, error) {
				return contracts.MusicBrainzArtistRelsResult{MemberOfUpserted: 11}, nil
			},
		},
		nil,
	)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1, IsAdmin: true})
	resp, err := h.DeriveRelationshipsHandler(ctx, &DeriveRelationshipsRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !resp.Body.Success || resp.Body.SharedBillsUpserted != 7 || resp.Body.SharedLabelsUpserted != 3 {
		t.Errorf("unexpected body: %+v", resp.Body)
	}
	if !resp.Body.MBArtistRelsStarted {
		t.Errorf("expected mb_artist_rels_started=true, got %+v", resp.Body)
	}
	// Give the fire-and-forget goroutine a moment so the mock is invoked.
	time.Sleep(50 * time.Millisecond)
}

func TestDeriveRelationships_SharedBillsError(t *testing.T) {
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			DeriveSharedBillsFn: func(_ int) (int64, error) {
				return 0, fmt.Errorf("db error")
			},
		},
		nil,
	)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1, IsAdmin: true})
	_, err := h.DeriveRelationshipsHandler(ctx, &DeriveRelationshipsRequest{})
	testhelpers.AssertHumaError(t, err, 500)
}

func TestDeriveRelationships_SharedLabelsError(t *testing.T) {
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			DeriveSharedBillsFn: func(_ int) (int64, error) {
				return 5, nil
			},
			DeriveSharedLabelsFn: func(_ int) (int64, error) {
				return 0, fmt.Errorf("db error")
			},
		},
		nil,
	)
	ctx := testhelpers.CtxWithUser(&authm.User{ID: 1, IsAdmin: true})
	_, err := h.DeriveRelationshipsHandler(ctx, &DeriveRelationshipsRequest{})
	testhelpers.AssertHumaError(t, err, 500)
}

// --- GetRelationshipProvenanceHandler (PSY-1335) ---

func TestGetRelationshipProvenance_InvalidIDs(t *testing.T) {
	h := testArtistRelationshipHandler()

	_, err := h.GetRelationshipProvenanceHandler(context.Background(),
		&GetRelationshipProvenanceRequest{ArtistID: "abc", OtherID: "2"})
	testhelpers.AssertHumaError(t, err, 400)

	_, err = h.GetRelationshipProvenanceHandler(context.Background(),
		&GetRelationshipProvenanceRequest{ArtistID: "1", OtherID: "abc"})
	testhelpers.AssertHumaError(t, err, 400)
}

func TestGetRelationshipProvenance_NotFoundMapsTo404(t *testing.T) {
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			GetRelationshipProvenanceFn: func(a, b uint) (*contracts.RelationshipProvenance, error) {
				return nil, apperrors.ErrArtistRelationshipNotFound()
			},
		},
		nil,
	)

	_, err := h.GetRelationshipProvenanceHandler(context.Background(),
		&GetRelationshipProvenanceRequest{ArtistID: "1", OtherID: "2"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestGetRelationshipProvenance_UnknownArtistMapsTo404(t *testing.T) {
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			GetRelationshipProvenanceFn: func(a, b uint) (*contracts.RelationshipProvenance, error) {
				return nil, apperrors.ErrArtistNotFound(a)
			},
		},
		nil,
	)

	_, err := h.GetRelationshipProvenanceHandler(context.Background(),
		&GetRelationshipProvenanceRequest{ArtistID: "999", OtherID: "2"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestGetRelationshipProvenance_Success(t *testing.T) {
	var capturedA, capturedB uint
	h := NewArtistRelationshipHandler(
		&testhelpers.MockArtistRelationshipService{
			GetRelationshipProvenanceFn: func(a, b uint) (*contracts.RelationshipProvenance, error) {
				capturedA, capturedB = a, b
				return &contracts.RelationshipProvenance{
					Connections: []contracts.RelationshipProvenanceConnection{
						{
							Type:        "shared_bills",
							Score:       0.8,
							Entities:    []contracts.RelationshipProvenanceEntity{{Kind: "show", ID: 7, Slug: "a-show", Name: "A Show", Date: "2026-05-14"}},
							EntityTotal: 12,
						},
					},
				}, nil
			},
		},
		nil,
	)

	resp, err := h.GetRelationshipProvenanceHandler(context.Background(),
		&GetRelationshipProvenanceRequest{ArtistID: "1", OtherID: "2"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capturedA != 1 || capturedB != 2 {
		t.Errorf("expected service called with (1,2), got (%d,%d)", capturedA, capturedB)
	}
	if len(resp.Body.Connections) != 1 || resp.Body.Connections[0].EntityTotal != 12 {
		t.Errorf("unexpected response body: %+v", resp.Body)
	}
}
