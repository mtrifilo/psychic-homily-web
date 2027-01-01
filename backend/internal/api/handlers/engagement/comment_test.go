package engagement

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"psychic-homily-backend/internal/api/handlers/shared/testhelpers"
	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	"psychic-homily-backend/internal/services/contracts"
)

// ============================================================================
// Test helpers
// ============================================================================

func testCommentHandler() *CommentHandler {
	return NewCommentHandler(nil, nil, nil, nil, testhelpers.AllShowsVisible())
}

func commentUserCtx() context.Context {
	return testhelpers.CtxWithUser(&authm.User{ID: 10, IsAdmin: false})
}

func commentAdminCtx() context.Context {
	return testhelpers.CtxWithUser(&authm.User{ID: 1, IsAdmin: true})
}

func makeCommentResponse(id uint, entityType string, entityID uint, userID uint) *contracts.CommentResponse {
	return &contracts.CommentResponse{
		ID:              id,
		EntityType:      entityType,
		EntityID:        entityID,
		Kind:            "comment",
		UserID:          &userID,
		Depth:           0,
		Body:            "Test comment body",
		BodyHTML:        "<p>Test comment body</p>",
		Visibility:      "visible",
		ReplyPermission: "anyone",
		Ups:             0,
		Downs:           0,
		Score:           0,
		CreatedAt:       time.Now(),
		UpdatedAt:       time.Now(),
	}
}

func makeReplyResponse(id uint, parentID uint, rootID uint, entityType string, entityID uint, userID uint) *contracts.CommentResponse {
	resp := makeCommentResponse(id, entityType, entityID, userID)
	resp.ParentID = &parentID
	resp.RootID = &rootID
	resp.Depth = 1
	return resp
}

// ============================================================================
// Tests: ListComments — Auth & Validation
// ============================================================================

func TestListComments_InvalidEntityID(t *testing.T) {
	h := testCommentHandler()
	_, err := h.ListCommentsHandler(context.Background(), &ListCommentsRequest{
		EntityType: "show",
		EntityID:   "abc",
	})
	testhelpers.AssertHumaError(t, err, 400)
}

// An entity type with no registered visibility rule reads as an EMPTY thread,
// not as an error, because that is the shape this route already answers for an
// id with no comments and the two must be indistinguishable.
func TestListComments_UnregisteredEntityTypeReadsEmpty(t *testing.T) {
	serviceCalled := false
	mock := &testhelpers.MockCommentService{
		ListCommentsForEntityFn: func(entityType string, entityID uint, filters contracts.CommentListFilters) (*contracts.CommentListResponse, error) {
			serviceCalled = true
			return nil, nil
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	resp, err := h.ListCommentsHandler(context.Background(), &ListCommentsRequest{
		EntityType: "invalid_type",
		EntityID:   "1",
	})
	if err != nil {
		t.Fatalf("listing an unregistered entity type errored: %v", err)
	}
	if len(resp.Body.Comments) != 0 || resp.Body.Total != 0 {
		t.Errorf("listing an unregistered entity type returned %d comments / total %d",
			len(resp.Body.Comments), resp.Body.Total)
	}
	if serviceCalled {
		t.Error("the comment service ran for an unregistered entity type — the gate did not refuse it")
	}
}

// The service's invalid-entity-type error still maps to 400, through a type the
// gate recognises.
func TestListComments_InvalidEntityTypeFromTheService(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		ListCommentsForEntityFn: func(entityType string, entityID uint, filters contracts.CommentListFilters) (*contracts.CommentListResponse, error) {
			return nil, apperrors.ErrCommentInvalidEntityType(entityType)
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	_, err := h.ListCommentsHandler(context.Background(), &ListCommentsRequest{
		EntityType: "artist",
		EntityID:   "1",
	})
	testhelpers.AssertHumaError(t, err, 400)
}

func TestListComments_Success(t *testing.T) {
	comments := []*contracts.CommentResponse{makeCommentResponse(1, "show", 5, 10)}
	mock := &testhelpers.MockCommentService{
		ListCommentsForEntityFn: func(entityType string, entityID uint, filters contracts.CommentListFilters) (*contracts.CommentListResponse, error) {
			if entityType != "show" || entityID != 5 {
				t.Errorf("unexpected entity: %s/%d", entityType, entityID)
			}
			if filters.Sort != "new" {
				t.Errorf("expected sort=new, got %s", filters.Sort)
			}
			if filters.Limit != 25 {
				t.Errorf("expected limit=25, got %d", filters.Limit)
			}
			return &contracts.CommentListResponse{
				Comments: comments,
				Total:    1,
				HasMore:  false,
			}, nil
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	resp, err := h.ListCommentsHandler(context.Background(), &ListCommentsRequest{
		EntityType: "show",
		EntityID:   "5",
		Sort:       "new",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.Total != 1 {
		t.Errorf("expected total=1, got %d", resp.Body.Total)
	}
	if len(resp.Body.Comments) != 1 {
		t.Errorf("expected 1 comment, got %d", len(resp.Body.Comments))
	}
}

func TestListComments_DefaultLimit(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		ListCommentsForEntityFn: func(entityType string, entityID uint, filters contracts.CommentListFilters) (*contracts.CommentListResponse, error) {
			if filters.Limit != 25 {
				t.Errorf("expected default limit=25, got %d", filters.Limit)
			}
			return &contracts.CommentListResponse{Comments: []*contracts.CommentResponse{}, Total: 0}, nil
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	_, err := h.ListCommentsHandler(context.Background(), &ListCommentsRequest{
		EntityType: "artist",
		EntityID:   "1",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestListComments_LimitCap(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		ListCommentsForEntityFn: func(entityType string, entityID uint, filters contracts.CommentListFilters) (*contracts.CommentListResponse, error) {
			if filters.Limit != 100 {
				t.Errorf("expected capped limit=100, got %d", filters.Limit)
			}
			return &contracts.CommentListResponse{Comments: []*contracts.CommentResponse{}, Total: 0}, nil
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	_, err := h.ListCommentsHandler(context.Background(), &ListCommentsRequest{
		EntityType: "artist",
		EntityID:   "1",
		Limit:      500,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestListComments_ServiceError(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		ListCommentsForEntityFn: func(entityType string, entityID uint, filters contracts.CommentListFilters) (*contracts.CommentListResponse, error) {
			return nil, fmt.Errorf("database error")
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	_, err := h.ListCommentsHandler(context.Background(), &ListCommentsRequest{
		EntityType: "show",
		EntityID:   "1",
	})
	testhelpers.AssertHumaError(t, err, 500)
}

func TestListComments_PopulatesUserVote_WhenAuthenticated(t *testing.T) {
	up := 1
	c1 := makeCommentResponse(1, "show", 5, 10)
	c2 := makeCommentResponse(2, "show", 5, 11)
	commentSvc := &testhelpers.MockCommentService{
		ListCommentsForEntityFn: func(_ string, _ uint, _ contracts.CommentListFilters) (*contracts.CommentListResponse, error) {
			return &contracts.CommentListResponse{
				Comments: []*contracts.CommentResponse{c1, c2},
				Total:    2,
			}, nil
		},
	}
	var receivedUserID uint
	var receivedIDs []uint
	voteSvc := &testhelpers.MockCommentVoteService{
		GetUserVotesForCommentsFn: func(userID uint, ids []uint) (map[uint]int, error) {
			receivedUserID = userID
			receivedIDs = ids
			return map[uint]int{1: up}, nil
		},
	}
	h := NewCommentHandler(commentSvc, commentSvc, voteSvc, nil, testhelpers.AllShowsVisible())
	resp, err := h.ListCommentsHandler(commentUserCtx(), &ListCommentsRequest{
		EntityType: "show",
		EntityID:   "5",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if receivedUserID != 10 {
		t.Errorf("expected voteSvc called with userID=10, got %d", receivedUserID)
	}
	if len(receivedIDs) != 2 {
		t.Errorf("expected voteSvc called with 2 ids, got %d", len(receivedIDs))
	}
	if resp.Body.Comments[0].UserVote == nil || *resp.Body.Comments[0].UserVote != 1 {
		t.Errorf("expected UserVote=1 on comment 1, got %v", resp.Body.Comments[0].UserVote)
	}
	if resp.Body.Comments[1].UserVote != nil {
		t.Errorf("expected UserVote=nil on comment 2 (not voted), got %v", resp.Body.Comments[1].UserVote)
	}
}

func TestListComments_DoesNotPopulateUserVote_WhenAnonymous(t *testing.T) {
	c1 := makeCommentResponse(1, "show", 5, 10)
	commentSvc := &testhelpers.MockCommentService{
		ListCommentsForEntityFn: func(_ string, _ uint, _ contracts.CommentListFilters) (*contracts.CommentListResponse, error) {
			return &contracts.CommentListResponse{
				Comments: []*contracts.CommentResponse{c1},
				Total:    1,
			}, nil
		},
	}
	voteCalled := false
	voteSvc := &testhelpers.MockCommentVoteService{
		GetUserVotesForCommentsFn: func(_ uint, _ []uint) (map[uint]int, error) {
			voteCalled = true
			return nil, nil
		},
	}
	h := NewCommentHandler(commentSvc, commentSvc, voteSvc, nil, testhelpers.AllShowsVisible())
	resp, err := h.ListCommentsHandler(context.Background(), &ListCommentsRequest{
		EntityType: "show",
		EntityID:   "5",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if voteCalled {
		t.Error("expected voteSvc not to be called for anonymous request")
	}
	if resp.Body.Comments[0].UserVote != nil {
		t.Errorf("expected UserVote=nil for anonymous request, got %v", resp.Body.Comments[0].UserVote)
	}
}

func TestListComments_SwallowsVoteLookupError(t *testing.T) {
	c1 := makeCommentResponse(1, "show", 5, 10)
	commentSvc := &testhelpers.MockCommentService{
		ListCommentsForEntityFn: func(_ string, _ uint, _ contracts.CommentListFilters) (*contracts.CommentListResponse, error) {
			return &contracts.CommentListResponse{Comments: []*contracts.CommentResponse{c1}, Total: 1}, nil
		},
	}
	voteSvc := &testhelpers.MockCommentVoteService{
		GetUserVotesForCommentsFn: func(_ uint, _ []uint) (map[uint]int, error) {
			return nil, fmt.Errorf("vote lookup failed")
		},
	}
	h := NewCommentHandler(commentSvc, commentSvc, voteSvc, nil, testhelpers.AllShowsVisible())
	resp, err := h.ListCommentsHandler(commentUserCtx(), &ListCommentsRequest{
		EntityType: "show",
		EntityID:   "5",
	})
	if err != nil {
		t.Fatalf("expected vote-lookup error to be swallowed, got %v", err)
	}
	if resp.Body.Comments[0].UserVote != nil {
		t.Errorf("expected UserVote=nil on vote-lookup failure, got %v", resp.Body.Comments[0].UserVote)
	}
}

// ============================================================================
// Tests: GetComment
// ============================================================================

func TestGetComment_InvalidID(t *testing.T) {
	h := testCommentHandler()
	_, err := h.GetCommentHandler(context.Background(), &GetCommentRequest{CommentID: "abc"})
	testhelpers.AssertHumaError(t, err, 400)
}

func TestGetComment_NotFound(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		GetCommentFn: func(commentID uint) (*contracts.CommentResponse, error) {
			return nil, apperrors.ErrCommentNotFound()
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	_, err := h.GetCommentHandler(context.Background(), &GetCommentRequest{CommentID: "99"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestGetComment_Success(t *testing.T) {
	expected := makeCommentResponse(1, "show", 5, 10)
	mock := &testhelpers.MockCommentService{
		GetCommentFn: func(commentID uint) (*contracts.CommentResponse, error) {
			if commentID != 1 {
				t.Errorf("expected commentID=1, got %d", commentID)
			}
			return expected, nil
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	resp, err := h.GetCommentHandler(context.Background(), &GetCommentRequest{CommentID: "1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.ID != 1 {
		t.Errorf("expected ID=1, got %d", resp.Body.ID)
	}
}

// ============================================================================
// Tests: GetThread
// ============================================================================

func TestGetThread_InvalidID(t *testing.T) {
	h := testCommentHandler()
	_, err := h.GetThreadHandler(context.Background(), &GetThreadRequest{CommentID: "abc"})
	testhelpers.AssertHumaError(t, err, 400)
}

func TestGetThread_NotFound(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		GetThreadFn: func(rootID uint) ([]*contracts.CommentResponse, error) {
			return nil, apperrors.ErrCommentThreadRootNotFound()
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	_, err := h.GetThreadHandler(context.Background(), &GetThreadRequest{CommentID: "99"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestGetThread_NotARoot(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		GetThreadFn: func(rootID uint) ([]*contracts.CommentResponse, error) {
			return nil, apperrors.ErrCommentNotThreadRoot()
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	_, err := h.GetThreadHandler(context.Background(), &GetThreadRequest{CommentID: "5"})
	testhelpers.AssertHumaError(t, err, 400)
}

func TestGetThread_Success(t *testing.T) {
	root := makeCommentResponse(1, "show", 5, 10)
	reply := makeReplyResponse(2, 1, 1, "show", 5, 11)
	mock := &testhelpers.MockCommentService{
		GetThreadFn: func(rootID uint) ([]*contracts.CommentResponse, error) {
			if rootID != 1 {
				t.Errorf("expected rootID=1, got %d", rootID)
			}
			return []*contracts.CommentResponse{root, reply}, nil
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	resp, err := h.GetThreadHandler(context.Background(), &GetThreadRequest{CommentID: "1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Body.Comments) != 2 {
		t.Errorf("expected 2 comments, got %d", len(resp.Body.Comments))
	}
}

// ============================================================================
// Tests: CreateComment — Auth & Validation
// ============================================================================

func TestCreateComment_NoUser(t *testing.T) {
	h := testCommentHandler()
	_, err := h.CreateCommentHandler(context.Background(), &CreateCommentRequest{
		EntityType: "show",
		EntityID:   "1",
	})
	testhelpers.AssertHumaError(t, err, 401)
}

func TestCreateComment_InvalidEntityID(t *testing.T) {
	h := testCommentHandler()
	_, err := h.CreateCommentHandler(commentUserCtx(), &CreateCommentRequest{
		EntityType: "show",
		EntityID:   "abc",
	})
	testhelpers.AssertHumaError(t, err, 400)
}

func TestCreateComment_EmptyBody(t *testing.T) {
	h := testCommentHandler()
	req := &CreateCommentRequest{EntityType: "show", EntityID: "1"}
	req.Body.Body = "   "
	_, err := h.CreateCommentHandler(commentUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 400)
}

// Posting to an entity type with no registered visibility rule is refused as a
// missing entity, at the gate, before the writer runs.
func TestCreateComment_UnregisteredEntityTypeIsRefusedAtTheGate(t *testing.T) {
	serviceCalled := false
	mock := &testhelpers.MockCommentService{
		CreateCommentFn: func(userID uint, req *contracts.CreateCommentRequest) (*contracts.CommentResponse, error) {
			serviceCalled = true
			return nil, nil
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	req := &CreateCommentRequest{EntityType: "nope", EntityID: "1"}
	req.Body.Body = "Hello"
	_, err := h.CreateCommentHandler(commentUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 404)
	if serviceCalled {
		t.Error("the comment writer ran for an unregistered entity type — the gate did not refuse it")
	}
}

// The writer's invalid-entity-type error still maps to 400, through a type the
// gate recognises.
func TestCreateComment_InvalidEntityTypeFromTheService(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		CreateCommentFn: func(userID uint, req *contracts.CreateCommentRequest) (*contracts.CommentResponse, error) {
			return nil, apperrors.ErrCommentInvalidEntityType(req.EntityType)
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	req := &CreateCommentRequest{EntityType: "artist", EntityID: "1"}
	req.Body.Body = "Hello"
	_, err := h.CreateCommentHandler(commentUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 400)
}

func TestCreateComment_EntityNotFound(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		CreateCommentFn: func(userID uint, req *contracts.CreateCommentRequest) (*contracts.CommentResponse, error) {
			return nil, apperrors.ErrCommentEntityNotFound("show", 999)
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	req := &CreateCommentRequest{EntityType: "show", EntityID: "999"}
	req.Body.Body = "Hello"
	_, err := h.CreateCommentHandler(commentUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 404)
}

func TestCreateComment_Success(t *testing.T) {
	expected := makeCommentResponse(1, "show", 5, 10)
	mock := &testhelpers.MockCommentService{
		CreateCommentFn: func(userID uint, req *contracts.CreateCommentRequest) (*contracts.CommentResponse, error) {
			if userID != 10 {
				t.Errorf("expected userID=10, got %d", userID)
			}
			if req.EntityType != "show" || req.EntityID != 5 {
				t.Errorf("unexpected entity: %s/%d", req.EntityType, req.EntityID)
			}
			if req.Body != "Great show!" {
				t.Errorf("unexpected body: %s", req.Body)
			}
			return expected, nil
		},
	}
	h := NewCommentHandler(mock, mock, nil, &testhelpers.MockAuditLogService{}, testhelpers.AllShowsVisible())
	req := &CreateCommentRequest{EntityType: "show", EntityID: "5"}
	req.Body.Body = "Great show!"
	resp, err := h.CreateCommentHandler(commentUserCtx(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.ID != 1 {
		t.Errorf("expected ID=1, got %d", resp.Body.ID)
	}
}

func TestCreateComment_WithReplyPermission(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		CreateCommentFn: func(userID uint, req *contracts.CreateCommentRequest) (*contracts.CommentResponse, error) {
			if req.ReplyPermission != "author_only" {
				t.Errorf("expected reply_permission=author_only, got %s", req.ReplyPermission)
			}
			return makeCommentResponse(1, "show", 5, 10), nil
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	req := &CreateCommentRequest{EntityType: "show", EntityID: "5"}
	req.Body.Body = "My thoughts"
	req.Body.ReplyPermission = "author_only"
	_, err := h.CreateCommentHandler(commentUserCtx(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCreateComment_ServiceError(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		CreateCommentFn: func(userID uint, req *contracts.CreateCommentRequest) (*contracts.CommentResponse, error) {
			return nil, fmt.Errorf("database error")
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	req := &CreateCommentRequest{EntityType: "show", EntityID: "1"}
	req.Body.Body = "Hello"
	_, err := h.CreateCommentHandler(commentUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 500)
}

// ============================================================================
// Tests: CreateReply — Auth & Validation
// ============================================================================

func TestCreateReply_NoUser(t *testing.T) {
	h := testCommentHandler()
	_, err := h.CreateReplyHandler(context.Background(), &CreateReplyRequest{CommentID: "1"})
	testhelpers.AssertHumaError(t, err, 401)
}

func TestCreateReply_InvalidCommentID(t *testing.T) {
	h := testCommentHandler()
	_, err := h.CreateReplyHandler(commentUserCtx(), &CreateReplyRequest{CommentID: "abc"})
	testhelpers.AssertHumaError(t, err, 400)
}

func TestCreateReply_EmptyBody(t *testing.T) {
	h := testCommentHandler()
	req := &CreateReplyRequest{CommentID: "1"}
	req.Body.Body = ""
	_, err := h.CreateReplyHandler(commentUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 400)
}

func TestCreateReply_ParentNotFound(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		GetCommentFn: func(commentID uint) (*contracts.CommentResponse, error) {
			return nil, apperrors.ErrCommentNotFound()
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	req := &CreateReplyRequest{CommentID: "99"}
	req.Body.Body = "Replying..."
	_, err := h.CreateReplyHandler(commentUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 404)
}

func TestCreateReply_MaxDepthExceeded(t *testing.T) {
	parent := makeCommentResponse(1, "show", 5, 10)
	mock := &testhelpers.MockCommentService{
		GetCommentFn: func(commentID uint) (*contracts.CommentResponse, error) {
			return parent, nil
		},
		CreateCommentFn: func(userID uint, req *contracts.CreateCommentRequest) (*contracts.CommentResponse, error) {
			return nil, apperrors.ErrCommentMaxDepthExceeded(2)
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	req := &CreateReplyRequest{CommentID: "1"}
	req.Body.Body = "Deep reply"
	_, err := h.CreateReplyHandler(commentUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 400)
}

func TestCreateReply_Success(t *testing.T) {
	parent := makeCommentResponse(1, "show", 5, 10)
	reply := makeReplyResponse(2, 1, 1, "show", 5, 10)
	mock := &testhelpers.MockCommentService{
		GetCommentFn: func(commentID uint) (*contracts.CommentResponse, error) {
			return parent, nil
		},
		CreateCommentFn: func(userID uint, req *contracts.CreateCommentRequest) (*contracts.CommentResponse, error) {
			if req.ParentID == nil || *req.ParentID != 1 {
				t.Errorf("expected parent_id=1")
			}
			if req.EntityType != "show" || req.EntityID != 5 {
				t.Errorf("expected entity_type=show, entity_id=5")
			}
			return reply, nil
		},
	}
	h := NewCommentHandler(mock, mock, nil, &testhelpers.MockAuditLogService{}, testhelpers.AllShowsVisible())
	req := &CreateReplyRequest{CommentID: "1"}
	req.Body.Body = "Nice reply!"
	resp, err := h.CreateReplyHandler(commentUserCtx(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.ID != 2 {
		t.Errorf("expected ID=2, got %d", resp.Body.ID)
	}
	if resp.Body.ParentID == nil || *resp.Body.ParentID != 1 {
		t.Errorf("expected parent_id=1")
	}
}

// ============================================================================
// Tests: UpdateComment — Auth & Validation
// ============================================================================

func TestUpdateComment_NoUser(t *testing.T) {
	h := testCommentHandler()
	_, err := h.UpdateCommentHandler(context.Background(), &UpdateCommentRequest{CommentID: "1"})
	testhelpers.AssertHumaError(t, err, 401)
}

func TestUpdateComment_InvalidID(t *testing.T) {
	h := testCommentHandler()
	_, err := h.UpdateCommentHandler(commentUserCtx(), &UpdateCommentRequest{CommentID: "abc"})
	testhelpers.AssertHumaError(t, err, 400)
}

func TestUpdateComment_EmptyBody(t *testing.T) {
	h := testCommentHandler()
	req := &UpdateCommentRequest{CommentID: "1"}
	req.Body.Body = "  "
	_, err := h.UpdateCommentHandler(commentUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 400)
}

func TestUpdateComment_NotFound(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		GetCommentFn: writeGateParent,
		UpdateCommentFn: func(userID uint, commentID uint, req *contracts.UpdateCommentRequest) (*contracts.CommentResponse, error) {
			return nil, apperrors.ErrCommentNotFound()
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	req := &UpdateCommentRequest{CommentID: "99"}
	req.Body.Body = "Updated text"
	_, err := h.UpdateCommentHandler(commentUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 404)
}

func TestUpdateComment_ForbiddenNotAuthor(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		GetCommentFn: writeGateParent,
		UpdateCommentFn: func(userID uint, commentID uint, req *contracts.UpdateCommentRequest) (*contracts.CommentResponse, error) {
			return nil, apperrors.ErrCommentForbidden("only the comment author can edit this comment")
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	req := &UpdateCommentRequest{CommentID: "1"}
	req.Body.Body = "Trying to edit someone else's comment"
	_, err := h.UpdateCommentHandler(commentUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 403)
}

func TestUpdateComment_Success(t *testing.T) {
	updated := makeCommentResponse(1, "show", 5, 10)
	updated.Body = "Updated body"
	updated.IsEdited = true
	updated.EditCount = 1
	mock := &testhelpers.MockCommentService{
		GetCommentFn: writeGateParent,
		UpdateCommentFn: func(userID uint, commentID uint, req *contracts.UpdateCommentRequest) (*contracts.CommentResponse, error) {
			if userID != 10 {
				t.Errorf("expected userID=10, got %d", userID)
			}
			if commentID != 1 {
				t.Errorf("expected commentID=1, got %d", commentID)
			}
			if req.Body != "Updated body" {
				t.Errorf("unexpected body: %s", req.Body)
			}
			return updated, nil
		},
	}
	h := NewCommentHandler(mock, mock, nil, &testhelpers.MockAuditLogService{}, testhelpers.AllShowsVisible())
	req := &UpdateCommentRequest{CommentID: "1"}
	req.Body.Body = "Updated body"
	resp, err := h.UpdateCommentHandler(commentUserCtx(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.Body != "Updated body" {
		t.Errorf("expected updated body, got %s", resp.Body.Body)
	}
	if !resp.Body.IsEdited {
		t.Error("expected is_edited=true")
	}
}

// ============================================================================
// Tests: DeleteComment — Auth & Validation
// ============================================================================

func TestDeleteComment_NoUser(t *testing.T) {
	h := testCommentHandler()
	_, err := h.DeleteCommentHandler(context.Background(), &DeleteCommentRequest{CommentID: "1"})
	testhelpers.AssertHumaError(t, err, 401)
}

func TestDeleteComment_InvalidID(t *testing.T) {
	h := testCommentHandler()
	_, err := h.DeleteCommentHandler(commentUserCtx(), &DeleteCommentRequest{CommentID: "abc"})
	testhelpers.AssertHumaError(t, err, 400)
}

func TestDeleteComment_NotFound(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		GetCommentFn: writeGateParent,
		DeleteCommentFn: func(userID uint, commentID uint, isAdmin bool) (bool, error) {
			return false, apperrors.ErrCommentNotFound()
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	_, err := h.DeleteCommentHandler(commentUserCtx(), &DeleteCommentRequest{CommentID: "99"})
	testhelpers.AssertHumaError(t, err, 404)
}

func TestDeleteComment_ForbiddenNotAuthorOrAdmin(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		GetCommentFn: writeGateParent,
		DeleteCommentFn: func(userID uint, commentID uint, isAdmin bool) (bool, error) {
			return false, apperrors.ErrCommentForbidden("only the comment author or an admin can delete this comment")
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	_, err := h.DeleteCommentHandler(commentUserCtx(), &DeleteCommentRequest{CommentID: "1"})
	testhelpers.AssertHumaError(t, err, 403)
}

func TestDeleteComment_SuccessOwn(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		GetCommentFn: writeGateParent,
		DeleteCommentFn: func(userID uint, commentID uint, isAdmin bool) (bool, error) {
			if userID != 10 {
				t.Errorf("expected userID=10, got %d", userID)
			}
			if commentID != 1 {
				t.Errorf("expected commentID=1, got %d", commentID)
			}
			if isAdmin {
				t.Error("expected isAdmin=false")
			}
			return false, nil
		},
	}
	h := NewCommentHandler(mock, mock, nil, &testhelpers.MockAuditLogService{}, testhelpers.AllShowsVisible())
	_, err := h.DeleteCommentHandler(commentUserCtx(), &DeleteCommentRequest{CommentID: "1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeleteComment_SuccessAdmin(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		GetCommentFn: writeGateParent,
		DeleteCommentFn: func(userID uint, commentID uint, isAdmin bool) (bool, error) {
			if !isAdmin {
				t.Error("expected isAdmin=true for admin delete")
			}
			return false, nil
		},
	}
	h := NewCommentHandler(mock, mock, nil, &testhelpers.MockAuditLogService{}, testhelpers.AllShowsVisible())
	_, err := h.DeleteCommentHandler(commentAdminCtx(), &DeleteCommentRequest{CommentID: "1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDeleteComment_ServiceError(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		GetCommentFn: writeGateParent,
		DeleteCommentFn: func(userID uint, commentID uint, isAdmin bool) (bool, error) {
			return false, fmt.Errorf("database error")
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	_, err := h.DeleteCommentHandler(commentUserCtx(), &DeleteCommentRequest{CommentID: "1"})
	testhelpers.AssertHumaError(t, err, 500)
}

// ============================================================================
// Tests: UpdateReplyPermission — PSY-296
// ============================================================================

func TestUpdateReplyPermission_NoUser(t *testing.T) {
	h := testCommentHandler()
	req := &UpdateReplyPermissionRequest{CommentID: "1"}
	req.Body.Permission = "anyone"
	_, err := h.UpdateReplyPermissionHandler(context.Background(), req)
	testhelpers.AssertHumaError(t, err, 401)
}

func TestUpdateReplyPermission_InvalidID(t *testing.T) {
	h := testCommentHandler()
	req := &UpdateReplyPermissionRequest{CommentID: "abc"}
	req.Body.Permission = "anyone"
	_, err := h.UpdateReplyPermissionHandler(commentUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 400)
}

func TestUpdateReplyPermission_EmptyPermission(t *testing.T) {
	h := testCommentHandler()
	req := &UpdateReplyPermissionRequest{CommentID: "1"}
	req.Body.Permission = "   "
	_, err := h.UpdateReplyPermissionHandler(commentUserCtx(), req)
	testhelpers.AssertHumaErrorWithDetail(t, err, 400, "permission is required")
}

// TestUpdateReplyPermission_InvalidEnum: an unrecognized value must
// be rejected with the explicit-list message, NOT "permission is
// required" (which implies the field was absent). The service mock
// fails the test if invoked — the handler-level enum check must
// short-circuit before the service is called.
func TestUpdateReplyPermission_InvalidEnum(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		GetCommentFn: writeGateParent,
		UpdateReplyPermissionFn: func(userID, commentID uint, permission string) (*contracts.CommentResponse, error) {
			t.Fatalf("service must not be invoked for invalid enum value; got call with permission=%q", permission)
			return nil, nil
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	req := &UpdateReplyPermissionRequest{CommentID: "1"}
	req.Body.Permission = "garbage"
	_, err := h.UpdateReplyPermissionHandler(commentUserCtx(), req)
	testhelpers.AssertHumaErrorWithDetail(t, err, 400, "permission must be one of: anyone, followers, author_only")
}

func TestUpdateReplyPermission_Forbidden(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		GetCommentFn: writeGateParent,
		UpdateReplyPermissionFn: func(userID, commentID uint, permission string) (*contracts.CommentResponse, error) {
			return nil, apperrors.ErrCommentForbidden("only the comment author can change reply permission")
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	req := &UpdateReplyPermissionRequest{CommentID: "1"}
	req.Body.Permission = "author_only"
	_, err := h.UpdateReplyPermissionHandler(commentUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 403)
}

func TestUpdateReplyPermission_NotFound(t *testing.T) {
	mock := &testhelpers.MockCommentService{
		GetCommentFn: writeGateParent,
		UpdateReplyPermissionFn: func(userID, commentID uint, permission string) (*contracts.CommentResponse, error) {
			return nil, apperrors.ErrCommentNotFound()
		},
	}
	h := NewCommentHandler(mock, mock, nil, nil, testhelpers.AllShowsVisible())
	req := &UpdateReplyPermissionRequest{CommentID: "99"}
	req.Body.Permission = "followers"
	_, err := h.UpdateReplyPermissionHandler(commentUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 404)
}

func TestUpdateReplyPermission_Success(t *testing.T) {
	updated := makeCommentResponse(1, "show", 5, 10)
	updated.ReplyPermission = "followers"
	mock := &testhelpers.MockCommentService{
		GetCommentFn: writeGateParent,
		UpdateReplyPermissionFn: func(userID, commentID uint, permission string) (*contracts.CommentResponse, error) {
			if userID != 10 {
				t.Errorf("expected userID=10, got %d", userID)
			}
			if commentID != 1 {
				t.Errorf("expected commentID=1, got %d", commentID)
			}
			if permission != "followers" {
				t.Errorf("expected permission=followers, got %q", permission)
			}
			return updated, nil
		},
	}
	h := NewCommentHandler(mock, mock, nil, &testhelpers.MockAuditLogService{}, testhelpers.AllShowsVisible())
	req := &UpdateReplyPermissionRequest{CommentID: "1"}
	req.Body.Permission = "followers"
	resp, err := h.UpdateReplyPermissionHandler(commentUserCtx(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Body.ReplyPermission != "followers" {
		t.Errorf("expected reply_permission=followers, got %q", resp.Body.ReplyPermission)
	}
}

// TestUpdateReplyPermission_AcceptsAllValidEnumValues: all three
// recognized enum values must clear the handler-level enum check and
// reach the service layer. Complements the _InvalidEnum and
// _EmptyPermission negative cases above.
func TestUpdateReplyPermission_AcceptsAllValidEnumValues(t *testing.T) {
	for _, perm := range []string{"anyone", "followers", "author_only"} {
		t.Run(perm, func(t *testing.T) {
			updated := makeCommentResponse(1, "show", 5, 10)
			updated.ReplyPermission = perm
			mock := &testhelpers.MockCommentService{
				GetCommentFn: writeGateParent,
				UpdateReplyPermissionFn: func(userID, commentID uint, permission string) (*contracts.CommentResponse, error) {
					if permission != perm {
						t.Errorf("expected permission=%q, got %q", perm, permission)
					}
					return updated, nil
				},
			}
			h := NewCommentHandler(mock, mock, nil, &testhelpers.MockAuditLogService{}, testhelpers.AllShowsVisible())
			req := &UpdateReplyPermissionRequest{CommentID: "1"}
			req.Body.Permission = perm
			resp, err := h.UpdateReplyPermissionHandler(commentUserCtx(), req)
			if err != nil {
				t.Fatalf("unexpected error for permission=%q: %v", perm, err)
			}
			if resp.Body.ReplyPermission != perm {
				t.Errorf("expected reply_permission=%q, got %q", perm, resp.Body.ReplyPermission)
			}
		})
	}
}

// ============================================================================
// Tests: CreateReply — reply-gate error propagation (PSY-296)
// ============================================================================

func TestCreateReply_RepliesDisabled(t *testing.T) {
	reader := &testhelpers.MockCommentService{
		GetCommentFn: func(id uint) (*contracts.CommentResponse, error) {
			return makeCommentResponse(id, "show", 5, 99), nil
		},
	}
	writer := &testhelpers.MockCommentService{
		CreateCommentFn: func(uid uint, req *contracts.CreateCommentRequest) (*contracts.CommentResponse, error) {
			return nil, apperrors.ErrCommentForbidden("replies to this comment are disabled")
		},
	}
	h := NewCommentHandler(reader, writer, nil, nil, testhelpers.AllShowsVisible())
	req := &CreateReplyRequest{CommentID: "1"}
	req.Body.Body = "trying to reply"
	_, err := h.CreateReplyHandler(commentUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 403)
}

func TestCreateReply_FollowersOnlyRejected(t *testing.T) {
	reader := &testhelpers.MockCommentService{
		GetCommentFn: func(id uint) (*contracts.CommentResponse, error) {
			return makeCommentResponse(id, "show", 5, 99), nil
		},
	}
	writer := &testhelpers.MockCommentService{
		CreateCommentFn: func(uid uint, req *contracts.CreateCommentRequest) (*contracts.CommentResponse, error) {
			return nil, apperrors.ErrCommentForbidden("only followers of the author can reply to this comment")
		},
	}
	h := NewCommentHandler(reader, writer, nil, nil, testhelpers.AllShowsVisible())
	req := &CreateReplyRequest{CommentID: "1"}
	req.Body.Body = "trying to reply"
	_, err := h.CreateReplyHandler(commentUserCtx(), req)
	testhelpers.AssertHumaError(t, err, 403)
}

// A FAILED PARENT LOOKUP IS A 500, NOT "Comment not found".
//
// The three comment-id writes gate on the parent the comment names, and the
// visibility answer fails closed. A database error is not that answer: rendered
// as a not-found it tells the caller their comment is gone, tells the operator
// nothing, and is indistinguishable from the gate doing its job.
func TestCommentIDWrites_ParentLookupFailureIs500(t *testing.T) {
	broken := &testhelpers.MockCommentService{
		GetCommentFn: func(uint) (*contracts.CommentResponse, error) {
			return nil, errors.New("connection reset by peer")
		},
	}

	t.Run("edit the comment", func(t *testing.T) {
		h := NewCommentHandler(broken, broken, nil, nil, testhelpers.AllShowsVisible())
		req := &UpdateCommentRequest{CommentID: "1"}
		req.Body.Body = "an edit that never reaches the writer"
		_, err := h.UpdateCommentHandler(commentUserCtx(), req)
		testhelpers.AssertHumaError(t, err, 500)
	})

	t.Run("change the reply permission", func(t *testing.T) {
		h := NewCommentHandler(broken, broken, nil, nil, testhelpers.AllShowsVisible())
		req := &UpdateReplyPermissionRequest{CommentID: "1"}
		req.Body.Permission = "author_only"
		_, err := h.UpdateReplyPermissionHandler(commentUserCtx(), req)
		testhelpers.AssertHumaError(t, err, 500)
	})

	t.Run("delete the comment", func(t *testing.T) {
		h := NewCommentHandler(broken, broken, nil, nil, testhelpers.AllShowsVisible())
		_, err := h.DeleteCommentHandler(commentUserCtx(), &DeleteCommentRequest{CommentID: "1"})
		testhelpers.AssertHumaError(t, err, 500)
	})
}

// writeGateParent resolves the comment the three comment-id WRITES decide their
// parent from. Those routes refuse a comment whose parent the caller may not
// see, and they answer the service's own not-found for it, so a mock that
// resolved nothing would refuse every write and every assertion below would pass
// for the wrong reason. The parent is a show, which testhelpers.AllShowsVisible
// grants.
func writeGateParent(commentID uint) (*contracts.CommentResponse, error) {
	return makeCommentResponse(commentID, "show", 5, 10), nil
}
