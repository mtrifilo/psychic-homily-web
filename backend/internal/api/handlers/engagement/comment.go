package engagement

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"psychic-homily-backend/internal/api/handlers/shared"
	"psychic-homily-backend/internal/api/middleware"
	apperrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/logger"
	authm "psychic-homily-backend/internal/models/auth"
	engagementm "psychic-homily-backend/internal/models/engagement"
	"psychic-homily-backend/internal/services/contracts"
	servicesshared "psychic-homily-backend/internal/services/shared"
)

// ============================================================================
// Focused interfaces for dependency injection
// ============================================================================

// CommentReader defines the read operations for comments.
type CommentReader interface {
	GetComment(commentID uint) (*contracts.CommentResponse, error)
	ListCommentsForEntity(entityType string, entityID uint, filters contracts.CommentListFilters) (*contracts.CommentListResponse, error)
	GetThread(rootID uint) ([]*contracts.CommentResponse, error)
}

// CommentWriter defines the write operations for comments.
type CommentWriter interface {
	CreateComment(userID uint, req *contracts.CreateCommentRequest) (*contracts.CommentResponse, error)
	UpdateComment(userID uint, commentID uint, req *contracts.UpdateCommentRequest) (*contracts.CommentResponse, error)
	UpdateReplyPermission(userID uint, commentID uint, permission string) (*contracts.CommentResponse, error)
	DeleteComment(userID uint, commentID uint, isAdmin bool) (moderated bool, err error)
}

// CommentVoteReader supplies per-user vote lookups for populating
// `user_vote` on responses. Nil is acceptable — handlers treat a nil
// reader or nil user as "anonymous; don't populate".
type CommentVoteReader interface {
	GetUserVotesForComments(userID uint, commentIDs []uint) (map[uint]int, error)
}

// CommentHandler handles comment-related API requests.
type CommentHandler struct {
	reader          CommentReader
	writer          CommentWriter
	voteReader      CommentVoteReader
	auditLogService contracts.AuditLogServiceInterface
	// showVisibility gates every read whose entity is a show on the rule GET
	// /shows/{id} enforces (PSY-1939). Required; see
	// shared.ShowSubResourceVisible.
	showVisibility contracts.ShowVisibilityInterface
}

// NewCommentHandler creates a new CommentHandler. voteReader may be nil
// in tests that don't exercise the authenticated-read path.
func NewCommentHandler(
	reader CommentReader,
	writer CommentWriter,
	voteReader CommentVoteReader,
	auditLogService contracts.AuditLogServiceInterface,
	showVisibility contracts.ShowVisibilityInterface,
) *CommentHandler {
	return &CommentHandler{
		reader:          reader,
		writer:          writer,
		voteReader:      voteReader,
		auditLogService: auditLogService,
		showVisibility:  showVisibility,
	}
}

// emptyCommentList is the answer a gated show gives on BOTH comment listings,
// the discussion route and the field-note route, which share this response type.
//
// It must stay byte-identical to what the service returns for an entity with no
// rows: an empty (never null) array, a zero total, and has_more false. A gated
// show and an entity nobody has written about are one response.
func emptyCommentList() *contracts.CommentListResponse {
	return &contracts.CommentListResponse{
		Comments: []*contracts.CommentResponse{},
		Total:    0,
		HasMore:  false,
	}
}

// populateUserVotes mutates the provided responses to set user_vote based
// on the authenticated user's existing votes. No-op if the user is
// anonymous, the voteReader is nil, or the response set is empty. Errors
// from the vote lookup are logged and swallowed — vote state is a
// decoration, not a critical path.
func (h *CommentHandler) populateUserVotes(ctx context.Context, user *authm.User, responses []*contracts.CommentResponse) {
	if user == nil || h.voteReader == nil || len(responses) == 0 {
		return
	}
	ids := make([]uint, 0, len(responses))
	for _, r := range responses {
		if r != nil {
			ids = append(ids, r.ID)
		}
	}
	votes, err := h.voteReader.GetUserVotesForComments(user.ID, ids)
	if err != nil {
		logger.FromContext(ctx).Warn("failed_to_populate_user_votes",
			"user_id", user.ID,
			"error", err.Error(),
		)
		return
	}
	for _, r := range responses {
		if r == nil {
			continue
		}
		if dir, ok := votes[r.ID]; ok {
			d := dir
			r.UserVote = &d
		}
	}
}

// ============================================================================
// List Comments for Entity (public, optional auth)
// ============================================================================

// ListCommentsRequest represents the request for listing comments on an entity.
type ListCommentsRequest struct {
	EntityType string `path:"entity_type" doc:"Entity type (artist, venue, show, release, label, festival, collection)" example:"show"`
	EntityID   string `path:"entity_id" doc:"Entity ID" example:"1"`
	Sort       string `query:"sort" required:"false" doc:"Sort order: best, new, top, controversial (default: best)" example:"best"`
	Limit      int    `query:"limit" required:"false" minimum:"1" maximum:"100" doc:"Page size (default 25, max 100)" example:"25"`
	Offset     int    `query:"offset" required:"false" minimum:"0" doc:"Pagination offset" example:"0"`
}

// ListCommentsResponse represents the response for listing comments.
type ListCommentsResponse struct {
	Body *contracts.CommentListResponse
}

// ListCommentsHandler handles GET /entities/{entity_type}/{entity_id}/comments
func (h *CommentHandler) ListCommentsHandler(ctx context.Context, req *ListCommentsRequest) (*ListCommentsResponse, error) {
	entityID, err := strconv.ParseUint(req.EntityID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid entity ID")
	}

	// Discussion on an entity is that entity's own sub-resource, reached by the id
	// its detail route refuses, so it answers to the same viewer rule (PSY-1939,
	// PSY-1987). An entity type with no registered rule is refused rather than
	// waved through.
	//
	// The EMPTY LIST, not a 404: an entity id with no comments already answers
	// that way and the two must be indistinguishable. Total 0 comes with it, or
	// the withheld count is the leak restated.
	if !shared.EntitySubResourceVisible(h.showVisibility, req.EntityType, uint(entityID), middleware.GetShowViewerFromContext(ctx)) {
		return &ListCommentsResponse{Body: emptyCommentList()}, nil
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}

	offset := req.Offset
	if offset < 0 {
		offset = 0
	}

	filters := contracts.CommentListFilters{
		Sort:   req.Sort,
		Limit:  limit,
		Offset: offset,
	}

	result, err := h.reader.ListCommentsForEntity(req.EntityType, uint(entityID), filters)
	if err != nil {
		if mapped := shared.MapCommentError(err); mapped != nil {
			return nil, mapped
		}
		return nil, huma.Error500InternalServerError("Failed to fetch comments")
	}

	// Populate user_vote for the authenticated viewer. Route is on
	// optionalAuthGroup, so user may be nil for anonymous requests.
	h.populateUserVotes(ctx, middleware.GetUserFromContext(ctx), result.Comments)

	return &ListCommentsResponse{Body: result}, nil
}

// ============================================================================
// Get Comment (public)
// ============================================================================

// GetCommentRequest represents the request for getting a single comment.
type GetCommentRequest struct {
	CommentID string `path:"comment_id" doc:"Comment ID" example:"1"`
}

// GetCommentResponse represents the response for a single comment.
type GetCommentResponse struct {
	Body *contracts.CommentResponse
}

// GetCommentHandler handles GET /comments/{comment_id}
func (h *CommentHandler) GetCommentHandler(ctx context.Context, req *GetCommentRequest) (*GetCommentResponse, error) {
	commentID, err := strconv.ParseUint(req.CommentID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid comment ID")
	}

	comment, err := h.reader.GetComment(uint(commentID))
	if err != nil {
		if mapped := shared.MapCommentError(err); mapped != nil {
			return nil, mapped
		}
		return nil, huma.Error500InternalServerError("Failed to fetch comment")
	}

	// Gated after the load, because the comment is what names its entity. Comment
	// ids are dense and sequential, so a caller refused the listing can otherwise
	// walk them until one lands on a gated entity. The answer is the service's own
	// not-found error, so a comment on a gated entity and a comment id that never
	// existed are one response.
	if comment == nil || !shared.EntitySubResourceVisible(h.showVisibility, comment.EntityType, comment.EntityID, middleware.GetShowViewerFromContext(ctx)) {
		if mapped := shared.MapCommentError(apperrors.ErrCommentNotFound()); mapped != nil {
			return nil, mapped
		}
		return nil, huma.Error404NotFound("Comment not found")
	}

	h.populateUserVotes(ctx, middleware.GetUserFromContext(ctx), []*contracts.CommentResponse{comment})

	return &GetCommentResponse{Body: comment}, nil
}

// ============================================================================
// Get Thread (public)
// ============================================================================

// GetThreadRequest represents the request for getting a full comment thread.
type GetThreadRequest struct {
	CommentID string `path:"comment_id" doc:"Root comment ID" example:"1"`
}

// GetThreadResponse represents the response for a comment thread.
type GetThreadResponse struct {
	Body struct {
		Comments []*contracts.CommentResponse `json:"comments" doc:"All comments in the thread, ordered by created_at"`
	}
}

// refuseAsMissingComment is the answer the comment-id writes give for a comment
// whose parent the caller may not see: the service's own not-found error, so a
// gated parent and a comment id nobody has used are one response.
func refuseAsMissingComment() error {
	if mapped := shared.MapCommentError(apperrors.ErrCommentNotFound()); mapped != nil {
		return mapped
	}
	return huma.Error404NotFound("Comment not found")
}

// refuseWriteOnHiddenParent decides a comment-id write against the caller.
// It returns nil when the write may proceed, the missing-comment answer when
// the caller may not see the entity the comment hangs off, and a 500 when the
// lookup itself failed.
//
// The comment-id WRITES need this for the same reason the reads and the votes
// do, and needing it is not obvious: each of them refuses a non-author with a
// forbidden, and a forbidden beside the reads' not-found is itself the answer
// "this id exists and its parent is hidden". Comment ids are dense and
// sequential, so that pair is walkable. Gated after the load, because the
// comment is what names its entity.
//
// A FAILED LOOKUP IS NOT A HIDDEN PARENT. The visibility answer itself fails
// closed, but a database error rendered as "Comment not found" tells the caller
// their comment is gone and tells the operator nothing. A genuine error answers
// 500 and is logged, on the terms CreateReplyHandler answers a failed parent
// load; only the not-found and the invisible parent share the one response.
func (h *CommentHandler) refuseWriteOnHiddenParent(ctx context.Context, commentID uint) error {
	if h.reader == nil {
		return refuseAsMissingComment()
	}
	comment, err := h.reader.GetComment(commentID)
	if err != nil {
		if mapped := shared.MapCommentError(err); mapped != nil {
			return mapped
		}
		requestID := logger.GetRequestID(ctx)
		logger.FromContext(ctx).Error("comment_write_parent_lookup_failed",
			"comment_id", commentID,
			"error", err.Error(),
			"request_id", requestID,
		)
		return huma.Error500InternalServerError(
			fmt.Sprintf("Failed to fetch comment (request_id: %s)", requestID),
		)
	}
	if comment == nil {
		return refuseAsMissingComment()
	}
	if !shared.EntitySubResourceVisible(
		h.showVisibility, comment.EntityType, comment.EntityID, middleware.GetShowViewerFromContext(ctx)) {
		return refuseAsMissingComment()
	}
	return nil
}

// GetThreadHandler handles GET /comments/{comment_id}/thread
func (h *CommentHandler) GetThreadHandler(ctx context.Context, req *GetThreadRequest) (*GetThreadResponse, error) {
	commentID, err := strconv.ParseUint(req.CommentID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid comment ID")
	}

	comments, err := h.reader.GetThread(uint(commentID))
	if err != nil {
		if mapped := shared.MapCommentError(err); mapped != nil {
			return nil, mapped
		}
		return nil, huma.Error500InternalServerError("Failed to fetch thread")
	}

	// Every comment in a thread shares the root's entity, so the root decides
	// for all of them. An empty thread has no entity to read and nothing to
	// disclose, so it passes.
	//
	// The answer is the service's own root-not-found error: a thread on a gated
	// entity is indistinguishable from a root id that never existed.
	if len(comments) > 0 && comments[0] != nil &&
		!shared.EntitySubResourceVisible(h.showVisibility, comments[0].EntityType, comments[0].EntityID, middleware.GetShowViewerFromContext(ctx)) {
		if mapped := shared.MapCommentError(apperrors.ErrCommentThreadRootNotFound()); mapped != nil {
			return nil, mapped
		}
		return nil, huma.Error404NotFound("Thread root not found")
	}

	h.populateUserVotes(ctx, middleware.GetUserFromContext(ctx), comments)

	resp := &GetThreadResponse{}
	resp.Body.Comments = comments
	return resp, nil
}

// ============================================================================
// Create Comment (protected)
// ============================================================================

// CreateCommentRequest represents the request for creating a top-level comment.
type CreateCommentRequest struct {
	EntityType string `path:"entity_type" doc:"Entity type (artist, venue, show, release, label, festival, collection)" example:"show"`
	EntityID   string `path:"entity_id" doc:"Entity ID" example:"1"`
	Body       struct {
		Body            string `json:"body" doc:"Comment body (Markdown)" example:"Great show last night!"`
		ReplyPermission string `json:"reply_permission,omitempty" required:"false" doc:"Who can reply: anyone, author_only (default: anyone)" example:"anyone"`
	}
}

// CreateCommentResponse represents the response for creating a comment.
type CreateCommentResponse struct {
	Body *contracts.CommentResponse
}

// CreateCommentHandler handles POST /entities/{entity_type}/{entity_id}/comments
func (h *CommentHandler) CreateCommentHandler(ctx context.Context, req *CreateCommentRequest) (*CreateCommentResponse, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	entityID, err := strconv.ParseUint(req.EntityID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid entity ID")
	}

	if strings.TrimSpace(req.Body.Body) == "" {
		return nil, huma.Error400BadRequest("Comment body is required")
	}

	// The read gate's twin (PSY-1939). The service validates that the entity
	// EXISTS, so without this a caller refused the listing still learns a gated
	// show id is real from the difference between "entity not found" and a
	// successful post, and can attach content to it. The answer is the service's
	// own entity-not-found error, so the two cases are one response.
	if !shared.EntitySubResourceVisible(h.showVisibility, req.EntityType, uint(entityID), middleware.GetShowViewerFromContext(ctx)) {
		if mapped := shared.MapCommentError(
			apperrors.ErrCommentEntityNotFound(req.EntityType, uint(entityID)),
		); mapped != nil {
			return nil, mapped
		}
		return nil, huma.Error404NotFound("Entity not found")
	}

	serviceReq := &contracts.CreateCommentRequest{
		EntityType:      req.EntityType,
		EntityID:        uint(entityID),
		Body:            req.Body.Body,
		ReplyPermission: req.Body.ReplyPermission,
	}

	comment, err := h.writer.CreateComment(user.ID, serviceReq)
	if err != nil {
		if mapped := shared.MapCommentError(err); mapped != nil {
			return nil, mapped
		}
		requestID := logger.GetRequestID(ctx)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to create comment (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget).
	//
	// entity_id is the ENTITY the comment is about, which is what entity_type
	// names. It used to be the comment's own id, so a show-typed row carried a
	// comment id, and the contributions timeline both mislabels such a row and
	// gates it on the wrong id (PSY-1939). comment_id moves to metadata, which is
	// where a secondary identifier belongs.
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "create_comment", req.EntityType, uint(entityID), map[string]interface{}{
				"entity_id":  uint(entityID),
				"comment_id": comment.ID,
			})
		})
	}

	return &CreateCommentResponse{Body: comment}, nil
}

// ============================================================================
// Create Reply (protected)
// ============================================================================

// CreateReplyRequest represents the request for replying to a comment.
type CreateReplyRequest struct {
	CommentID string `path:"comment_id" doc:"Parent comment ID" example:"1"`
	Body      struct {
		Body            string `json:"body" doc:"Reply body (Markdown)" example:"I agree, the opener was amazing!"`
		ReplyPermission string `json:"reply_permission,omitempty" required:"false" doc:"Who can reply: anyone, author_only (default: anyone)" example:"anyone"`
	}
}

// CreateReplyResponse represents the response for creating a reply.
type CreateReplyResponse struct {
	Body *contracts.CommentResponse
}

// CreateReplyHandler handles POST /comments/{comment_id}/replies
func (h *CommentHandler) CreateReplyHandler(ctx context.Context, req *CreateReplyRequest) (*CreateReplyResponse, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	parentID, err := strconv.ParseUint(req.CommentID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid comment ID")
	}

	if strings.TrimSpace(req.Body.Body) == "" {
		return nil, huma.Error400BadRequest("Reply body is required")
	}

	// Look up parent comment to get entity_type and entity_id
	parent, err := h.reader.GetComment(uint(parentID))
	if err != nil {
		if mapped := shared.MapCommentError(err); mapped != nil {
			return nil, mapped
		}
		return nil, huma.Error500InternalServerError("Failed to fetch parent comment")
	}

	// A reply is addressed by the PARENT's id, so it reaches the same show the
	// single-comment route gates, and without this it walks straight past that
	// gate (PSY-1939). The response carries entity_type and entity_id, so a 201
	// here hands back the gated show's id; and a nonexistent comment id already
	// 404s, which makes the pair a clean two-valued oracle over a dense id space.
	//
	// Same answer as the single-comment route: the service's own not-found error,
	// so a reply target on a gated show is indistinguishable from one that never
	// existed.
	if parent == nil || !shared.EntitySubResourceVisible(
		h.showVisibility, parent.EntityType, parent.EntityID,
		middleware.GetShowViewerFromContext(ctx),
	) {
		if mapped := shared.MapCommentError(apperrors.ErrCommentNotFound()); mapped != nil {
			return nil, mapped
		}
		return nil, huma.Error404NotFound("Comment not found")
	}

	parentIDUint := uint(parentID)
	serviceReq := &contracts.CreateCommentRequest{
		EntityType:      parent.EntityType,
		EntityID:        parent.EntityID,
		Body:            req.Body.Body,
		ParentID:        &parentIDUint,
		ReplyPermission: req.Body.ReplyPermission,
	}

	comment, err := h.writer.CreateComment(user.ID, serviceReq)
	if err != nil {
		if mapped := shared.MapCommentError(err); mapped != nil {
			return nil, mapped
		}
		requestID := logger.GetRequestID(ctx)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to create reply (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "create_comment", parent.EntityType, parent.EntityID, map[string]interface{}{
				"entity_id":  parent.EntityID,
				"comment_id": comment.ID,
				"parent_id":  parentIDUint,
			})
		})
	}

	return &CreateReplyResponse{Body: comment}, nil
}

// ============================================================================
// Update Comment (protected)
// ============================================================================

// UpdateCommentRequest represents the request for updating a comment.
//
// `StructuredData` is field-note-only (PSY-567): when supplied AND the target
// is a field note, ratings + spoiler flag are atomically replaced as a unit
// alongside the body. Regular comments ignore it. Omit the field for a
// body-only edit.
type UpdateCommentRequest struct {
	CommentID string `path:"comment_id" doc:"Comment ID" example:"1"`
	Body      struct {
		Body           string                             `json:"body" doc:"Updated comment body (Markdown)" example:"Updated: Great show last night!"`
		StructuredData *contracts.FieldNoteStructuredData `json:"structured_data,omitempty" required:"false" doc:"Field-note-only: replaces ratings / spoiler as a unit"`
	}
}

// UpdateCommentResponse represents the response for updating a comment.
type UpdateCommentResponse struct {
	Body *contracts.CommentResponse
}

// UpdateCommentHandler handles PUT /comments/{comment_id}
func (h *CommentHandler) UpdateCommentHandler(ctx context.Context, req *UpdateCommentRequest) (*UpdateCommentResponse, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	commentID, err := strconv.ParseUint(req.CommentID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid comment ID")
	}

	if strings.TrimSpace(req.Body.Body) == "" {
		return nil, huma.Error400BadRequest("Comment body is required")
	}

	if err := h.refuseWriteOnHiddenParent(ctx, uint(commentID)); err != nil {
		return nil, err
	}

	serviceReq := &contracts.UpdateCommentRequest{
		Body:           req.Body.Body,
		StructuredData: req.Body.StructuredData,
	}

	comment, err := h.writer.UpdateComment(user.ID, uint(commentID), serviceReq)
	if err != nil {
		// Field-note 30-min edit window surfaces as CodeCommentForbidden
		// (403) — the same status the frontend already handles for
		// not-author edits, so the inline "no longer editable" copy needs
		// no separate state flag.
		if mapped := shared.MapCommentError(err); mapped != nil {
			return nil, mapped
		}
		requestID := logger.GetRequestID(ctx)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to update comment (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget)
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "edit_comment", "comment", uint(commentID), nil)
		})
	}

	return &UpdateCommentResponse{Body: comment}, nil
}

// ============================================================================
// Update Reply Permission (protected, owner-only) — PSY-296
// ============================================================================

// UpdateReplyPermissionRequest represents the request to change a comment's reply permission.
type UpdateReplyPermissionRequest struct {
	CommentID string `path:"comment_id" doc:"Comment ID" example:"1"`
	Body      struct {
		Permission string `json:"permission" doc:"Reply permission: anyone, followers, or author_only" example:"followers"`
	}
}

// UpdateReplyPermissionResponse wraps the updated comment.
type UpdateReplyPermissionResponse struct {
	Body *contracts.CommentResponse
}

// UpdateReplyPermissionHandler handles PUT /comments/{comment_id}/reply-permission
func (h *CommentHandler) UpdateReplyPermissionHandler(ctx context.Context, req *UpdateReplyPermissionRequest) (*UpdateReplyPermissionResponse, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	commentID, err := strconv.ParseUint(req.CommentID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid comment ID")
	}

	// Two-step validation distinguishes "field absent" from "field
	// present with bad value" so the 400 detail isn't misleading.
	// The service-layer check below stays as defence-in-depth.
	perm := strings.TrimSpace(req.Body.Permission)
	if perm == "" {
		return nil, huma.Error400BadRequest("permission is required")
	}
	if !engagementm.IsValidReplyPermission(perm) {
		return nil, huma.Error400BadRequest(shared.InvalidReplyPermissionMessage)
	}

	if err := h.refuseWriteOnHiddenParent(ctx, uint(commentID)); err != nil {
		return nil, err
	}

	comment, err := h.writer.UpdateReplyPermission(user.ID, uint(commentID), perm)
	if err != nil {
		if mapped := shared.MapCommentError(err); mapped != nil {
			return nil, mapped
		}
		requestID := logger.GetRequestID(ctx)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to update reply permission (request_id: %s)", requestID),
		)
	}

	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, "update_reply_permission", "comment", uint(commentID), map[string]interface{}{
				"permission": perm,
			})
		})
	}

	return &UpdateReplyPermissionResponse{Body: comment}, nil
}

// ============================================================================
// Delete Comment (protected)
// ============================================================================

// DeleteCommentRequest represents the request for deleting a comment.
type DeleteCommentRequest struct {
	CommentID string `path:"comment_id" doc:"Comment ID" example:"1"`
}

// DeleteCommentHandler handles DELETE /comments/{comment_id}
func (h *CommentHandler) DeleteCommentHandler(ctx context.Context, req *DeleteCommentRequest) (*struct{}, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	commentID, err := strconv.ParseUint(req.CommentID, 10, 32)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid comment ID")
	}

	// AN ADMIN IS REFUSED HERE TOO, so all six comment-id writes answer alike.
	// The moderation queue's remedies are its own routes, /admin/comments/{id}
	// approve, reject, hide and restore, and this route's only product caller is
	// the author's own delete button, so an admin arm here would buy the queue
	// nothing and would leave a destructive existence walk over the comments of
	// collections the detail route refuses that admin.
	if err := h.refuseWriteOnHiddenParent(ctx, uint(commentID)); err != nil {
		return nil, err
	}

	moderated, err := h.writer.DeleteComment(user.ID, uint(commentID), user.IsAdmin)
	if err != nil {
		// Out-of-window field-note self-delete surfaces as
		// CodeCommentForbidden (403). After expiry the row is immutable
		// to the author; admin moderation and the Report flow are the
		// out-of-window retraction paths.
		if mapped := shared.MapCommentError(err); mapped != nil {
			return nil, mapped
		}
		requestID := logger.GetRequestID(ctx)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to delete comment (request_id: %s)", requestID),
		)
	}

	// Audit log (fire and forget). A removal by somebody other than the author is
	// a moderation decision, which profiles leave out, so it has an action of its
	// own.
	action := "delete_comment"
	if moderated {
		action = "moderate_comment_removal"
	}
	if h.auditLogService != nil {
		servicesshared.SubmitAuditWrite("audit_log", func() {
			h.auditLogService.LogAction(user.ID, action, "comment", uint(commentID), nil)
		})
	}

	return nil, nil
}
