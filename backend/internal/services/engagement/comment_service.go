package engagement

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"log"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	apperrors "psychic-homily-backend/internal/errors"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	engagementm "psychic-homily-backend/internal/models/engagement"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/utils"
)

// FollowChecker is the minimal FollowService surface that CommentService
// needs to enforce follower-only reply permissions. Kept as a local
// interface so tests can swap in a fake.
type FollowChecker interface {
	IsFollowing(userID uint, entityType string, entityID uint) (bool, error)
}

// commentNotifier is the subset of CommentNotificationService that CommentService
// needs to fan out fire-and-forget notifications. Declared here (not imported)
// to avoid an import cycle — the notification service lives in the same
// package but conceptually wraps CommentService.
type commentNotifier interface {
	NotifySubscribers(commentID uint) error
	NotifyMentioned(commentID uint) error
}

// CommentService implements CommentServiceInterface for comment CRUD and threading.
type CommentService struct {
	db *gorm.DB
	// markdownRenderer is the shared utils.MarkdownRenderer (goldmark +
	// bluemonday, comment-system allowlist) used to render comment and field-note
	// bodies on write. Routing through the canonical renderer keeps the
	// sanitization policy single-sourced — future policy hardening lands once.
	markdownRenderer *utils.MarkdownRenderer
	followChecker    FollowChecker
	// notifier is optional — tests often leave it nil. Production wires it
	// via SetNotifier() after both services are constructed.
	notifier commentNotifier
}

// SetNotifier wires the comment notification service (PSY-289). Optional —
// when nil, CreateComment skips the fire-and-forget notification fan-out.
// This exists as a setter (rather than a constructor arg) to avoid a
// circular dependency: CommentNotificationService and CommentService both
// live in this package but the notifier needs comment data loaded by the
// service itself.
func (s *CommentService) SetNotifier(n commentNotifier) {
	s.notifier = n
}

// NewCommentService creates a new CommentService.
//
// renderer is the canonical utils.MarkdownRenderer (goldmark + bluemonday,
// comment-system allowlist) used to render comment and field-note bodies. It
// is injected so the sanitization policy stays single-sourced; when nil
// (older bare-construction test paths) renderMarkdown lazily falls back to a
// fresh canonical renderer.
func NewCommentService(db *gorm.DB, renderer *utils.MarkdownRenderer) *CommentService {
	svc := &CommentService{
		db:               db,
		markdownRenderer: renderer,
	}
	// Default FollowChecker is a FollowService bound to the same DB. Tests
	// that construct CommentService without a DB get a nil checker; the
	// check is re-guarded at call sites.
	if db != nil {
		svc.followChecker = NewFollowService(db)
	}
	return svc
}

// SetFollowChecker overrides the follow checker. Used in tests.
func (s *CommentService) SetFollowChecker(fc FollowChecker) {
	s.followChecker = fc
}

// renderMarkdown delegates to the canonical utils.MarkdownRenderer. Falls back
// to a freshly-constructed renderer when the service was built without one
// (older bare-construction test paths).
func (s *CommentService) renderMarkdown(body string) string {
	if s.markdownRenderer == nil {
		s.markdownRenderer = utils.NewMarkdownRenderer()
	}
	return s.markdownRenderer.Render(body)
}

// wilsonScore computes the Wilson score lower bound for ranking.
// Uses 90% confidence interval (z = 1.281728756502709).
func wilsonScore(ups, downs int) float64 {
	n := float64(ups + downs)
	if n == 0 {
		return 0
	}
	z := 1.281728756502709
	phat := float64(ups) / n
	return (phat + z*z/(2*n) - z*math.Sqrt((phat*(1-phat)+z*z/(4*n))/n)) / (1 + z*z/n)
}

// FieldNoteEditWindow is the time-bounded window during which a field note's
// author can Edit or Delete their own note (PSY-567). After the window
// elapses, the row becomes immutable to the author — only admin moderation
// and the user-facing Report flow remain. The constant lives here (rather
// than `models/engagement`) because it's a service-layer policy, not a
// schema invariant; if a future ticket wants to make this per-user or
// configurable, this is the right seam.
const FieldNoteEditWindow = 30 * time.Minute

// withinFieldNoteEditWindow reports whether the given creation timestamp is
// still within the field-note author-edit grace window. Centralized so the
// edit + delete paths can't drift apart.
func withinFieldNoteEditWindow(createdAt time.Time) bool {
	return time.Since(createdAt) < FieldNoteEditWindow
}

// validateCommentEntityType checks if the entity type is supported.
func validateCommentEntityType(entityType string) (engagementm.CommentEntityType, error) {
	ct := engagementm.CommentEntityType(entityType)
	if _, ok := engagementm.ValidCommentEntityTypes[ct]; !ok {
		return "", apperrors.ErrCommentInvalidEntityType(entityType)
	}
	return ct, nil
}

// validateEntityExists checks that the referenced entity actually exists in the database.
func (s *CommentService) validateEntityExists(entityType engagementm.CommentEntityType, entityID uint) error {
	tableName, ok := engagementm.ValidCommentEntityTypes[entityType]
	if !ok {
		return apperrors.ErrCommentInvalidEntityType(string(entityType))
	}

	var count int64
	result := s.db.Table(tableName).Where("id = ?", entityID).Count(&count)
	if result.Error != nil {
		return fmt.Errorf("failed to validate entity existence: %w", result.Error)
	}
	if count == 0 {
		return apperrors.ErrCommentEntityNotFound(string(entityType), entityID)
	}
	return nil
}

// commentToResponse maps a Comment model to a CommentResponse.
//
// The author resolves through the PUBLIC chain (PSY-1940): comments are served
// to anonymous callers, and the canonical chain's last-resort tier would
// publish the local part of the author's email address. An author with no
// display name, username or first name is credited "Anonymous" rather than
// omitted — unlike a contribution byline, a comment's author slot has to say
// something, and "Anonymous" is the terminal this surface already renders. An
// author whose account is closed or purged is "[deleted]", with no id and no
// username.
//
// Every query whose comments reach here must Preload("User"): an author that
// was not loaded reads the same as one that was purged.
//
// privacy_settings.contributions is deliberately NOT read here. That setting
// governs CONTRIBUTIONS — submissions and edits to the catalog — not authored
// discussion, which is published under a byline by the act of posting it.
func commentToResponse(c *engagementm.Comment) *contracts.CommentResponse {
	resp := &contracts.CommentResponse{
		ID:              c.ID,
		EntityType:      string(c.EntityType),
		EntityID:        c.EntityID,
		Kind:            string(c.Kind),
		UserID:          publicAuthorID(&c.User),
		AuthorName:      shared.ResolvePublicUserName(&c.User),
		AuthorUsername:  shared.ResolveUserUsername(&c.User),
		ParentID:        c.ParentID,
		RootID:          c.RootID,
		Depth:           c.Depth,
		Body:            c.Body,
		BodyHTML:        c.BodyHTML,
		StructuredData:  c.StructuredData,
		Visibility:      string(c.Visibility),
		ReplyPermission: string(c.ReplyPermission),
		Ups:             c.Ups,
		Downs:           c.Downs,
		Score:           c.Score,
		IsEdited:        c.EditCount > 0,
		EditCount:       c.EditCount,
		CreatedAt:       c.CreatedAt,
		UpdatedAt:       c.UpdatedAt,
	}
	return resp
}

// publicAuthorID is the id a response may publish for an author: nil when the
// account is closed or purged, so no name can be looked up through it.
func publicAuthorID(author *authm.User) *uint {
	if !author.CanSignIn() {
		return nil
	}
	id := author.ID
	return &id
}

// userTierHourlyLimit returns the hourly comment limit for a given user tier.
// Returns -1 for unlimited.
func userTierHourlyLimit(tier string) int {
	switch tier {
	case "new_user", "":
		return 5
	case "contributor":
		return 30
	case "trusted_contributor":
		return 100
	case "local_ambassador", "admin":
		return -1 // unlimited
	default:
		return 5
	}
}

// computeInitialVisibility determines the initial visibility based on user trust tier.
func computeInitialVisibility(user *authm.User) engagementm.CommentVisibility {
	if user.IsAdmin {
		return engagementm.CommentVisibilityVisible
	}
	switch user.UserTier {
	case "contributor", "trusted_contributor", "local_ambassador":
		return engagementm.CommentVisibilityVisible
	default: // "new_user" or empty
		return engagementm.CommentVisibilityPendingReview
	}
}

// CreateComment creates a new comment or reply.
func (s *CommentService) CreateComment(userID uint, req *contracts.CreateCommentRequest) (*contracts.CommentResponse, error) {
	if s.db == nil {
		return nil, errors.New("database not initialized")
	}

	// PSY-296: Reply-permission gate. When creating a reply (parent_id set),
	// enforce the parent comment's reply_permission before doing any other
	// work. This is deliberately at the top of the function to minimize
	// merge conflict with sibling PRs touching the tail of CreateComment.
	if req.ParentID != nil && *req.ParentID > 0 {
		var parentPerm engagementm.Comment
		if err := s.db.Select("id, user_id, reply_permission").
			First(&parentPerm, *req.ParentID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, apperrors.ErrCommentParentNotFound()
			}
			return nil, fmt.Errorf("failed to load parent comment: %w", err)
		}
		switch parentPerm.ReplyPermission {
		case engagementm.ReplyPermissionAuthorOnly:
			if !shared.IsSameUser(parentPerm.UserID, userID) {
				return nil, apperrors.ErrCommentForbidden("replies to this comment are disabled")
			}
		case engagementm.ReplyPermissionFollowers:
			// Author can always reply to their own comment; otherwise the
			// replier must follow the parent author.
			if !shared.IsSameUser(parentPerm.UserID, userID) {
				// An emptied author column names an account nobody can follow.
				if parentPerm.UserID == nil {
					return nil, apperrors.ErrCommentForbidden("only followers of the author can reply to this comment")
				}
				if s.followChecker == nil {
					return nil, apperrors.ErrCommentForbidden("follow state unavailable; cannot verify followers-only reply permission")
				}
				isFollowing, err := s.followChecker.IsFollowing(userID, FollowEntityUser, *parentPerm.UserID)
				if err != nil {
					return nil, fmt.Errorf("failed to check follower status: %w", err)
				}
				if !isFollowing {
					return nil, apperrors.ErrCommentForbidden("only followers of the author can reply to this comment")
				}
			}
		case engagementm.ReplyPermissionAnyone, "":
			// allow
		default:
			// Unrecognized value stored on the parent — fail closed to be safe.
			return nil, apperrors.ErrCommentUnsupportedReplyPermission(string(parentPerm.ReplyPermission))
		}
	}

	// Validate body length
	body := strings.TrimSpace(req.Body)
	if len(body) < engagementm.MinCommentBodyLength {
		return nil, apperrors.ErrCommentBodyRequired("comment body is required")
	}
	if len(body) > engagementm.MaxCommentBodyLength {
		return nil, apperrors.ErrCommentBodyTooLong(
			fmt.Sprintf("comment body exceeds maximum length of %d characters", engagementm.MaxCommentBodyLength),
		)
	}

	// Validate entity type
	entityType, err := validateCommentEntityType(req.EntityType)
	if err != nil {
		return nil, err
	}

	// Validate entity exists
	if err := s.validateEntityExists(entityType, req.EntityID); err != nil {
		return nil, err
	}

	// Look up user for trust tier and rate limiting
	var user authm.User
	if err := s.db.First(&user, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrCommentUserNotFound()
		}
		return nil, fmt.Errorf("failed to look up user: %w", err)
	}

	// Rate limiting: per-entity cooldown (60s between comments on same entity)
	var recentEntityCount int64
	if err := s.db.Model(&engagementm.Comment{}).
		Where("user_id = ? AND entity_type = ? AND entity_id = ? AND created_at > ?",
			userID, entityType, req.EntityID, time.Now().Add(-60*time.Second)).
		Count(&recentEntityCount).Error; err != nil {
		return nil, fmt.Errorf("failed to check rate limit: %w", err)
	}
	if recentEntityCount > 0 {
		return nil, apperrors.ErrCommentRateLimitedEntity()
	}

	// Rate limiting: global hourly limit based on trust tier
	hourlyLimit := userTierHourlyLimit(user.UserTier)
	if hourlyLimit >= 0 { // -1 means unlimited
		var hourlyCount int64
		if err := s.db.Model(&engagementm.Comment{}).
			Where("user_id = ? AND created_at > ?", userID, time.Now().Add(-1*time.Hour)).
			Count(&hourlyCount).Error; err != nil {
			return nil, fmt.Errorf("failed to check hourly rate limit: %w", err)
		}
		if int(hourlyCount) >= hourlyLimit {
			tier := "new"
			if user.UserTier != "" {
				tier = strings.ReplaceAll(user.UserTier, "_", " ")
			}
			return nil, apperrors.ErrCommentRateLimitedHourly(hourlyLimit, tier)
		}
	}

	// Determine kind
	kind := engagementm.CommentKindComment
	if req.Kind == string(engagementm.CommentKindFieldNote) {
		kind = engagementm.CommentKindFieldNote
	}

	// Determine reply permission.
	// Precedence:
	//  1. Explicit value on the request (validated).
	//  2. Per-user default preference (top-level comments only).
	//  3. Fallback: 'anyone'.
	replyPerm := engagementm.ReplyPermissionAnyone
	if req.ReplyPermission != "" {
		if !engagementm.IsValidReplyPermission(req.ReplyPermission) {
			return nil, apperrors.ErrCommentInvalidReplyPermission(req.ReplyPermission)
		}
		replyPerm = engagementm.ReplyPermission(req.ReplyPermission)
	} else if req.ParentID == nil || *req.ParentID == 0 {
		// Top-level comment: apply the user's default preference if set.
		var prefs authm.UserPreferences
		if err := s.db.Where("user_id = ?", userID).First(&prefs).Error; err == nil {
			if prefs.DefaultReplyPermission != "" && engagementm.IsValidReplyPermission(prefs.DefaultReplyPermission) {
				replyPerm = engagementm.ReplyPermission(prefs.DefaultReplyPermission)
			}
		}
		// gorm.ErrRecordNotFound is fine — user has no prefs row yet.
	}

	// Threading: handle parent_id
	var parentID *uint
	var rootID *uint
	depth := 0

	if req.ParentID != nil && *req.ParentID > 0 {
		// Validate parent exists and belongs to the same entity
		var parent engagementm.Comment
		if err := s.db.First(&parent, *req.ParentID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, apperrors.ErrCommentParentNotFound()
			}
			return nil, fmt.Errorf("failed to fetch parent comment: %w", err)
		}

		// Parent must be on the same entity
		if parent.EntityType != entityType || parent.EntityID != req.EntityID {
			return nil, apperrors.ErrCommentParentMismatch()
		}

		// Enforce max depth
		depth = parent.Depth + 1
		if depth > engagementm.MaxCommentDepth {
			return nil, apperrors.ErrCommentMaxDepthExceeded(engagementm.MaxCommentDepth)
		}

		parentID = req.ParentID

		// Set root_id: if parent is top-level, root is parent; otherwise root is parent's root
		if parent.RootID != nil {
			rootID = parent.RootID
		} else {
			rootID = &parent.ID
		}
	}

	// Render markdown to HTML
	bodyHTML := s.renderMarkdown(body)

	// Determine initial visibility based on trust tier
	visibility := computeInitialVisibility(&user)

	comment := &engagementm.Comment{
		EntityType:      entityType,
		EntityID:        req.EntityID,
		Kind:            kind,
		UserID:          &userID,
		ParentID:        parentID,
		RootID:          rootID,
		Depth:           depth,
		Body:            body,
		BodyHTML:        bodyHTML,
		Visibility:      visibility,
		ReplyPermission: replyPerm,
	}

	if err := s.db.Create(comment).Error; err != nil {
		return nil, fmt.Errorf("failed to create comment: %w", err)
	}

	// Auto-subscribe the commenter to this entity's comments (fire-and-forget)
	sub := engagementm.CommentSubscription{
		UserID:       userID,
		EntityType:   string(entityType),
		EntityID:     req.EntityID,
		SubscribedAt: time.Now().UTC(),
	}
	// ON CONFLICT DO NOTHING — idempotent, ignore if already subscribed
	if err := s.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&sub).Error; err != nil {
		// Log but don't fail the comment creation
		log.Printf("warning: failed to auto-subscribe user %d to %s/%d comments: %v", userID, entityType, req.EntityID, err)
	}

	// Reload with user info
	if err := s.db.Preload("User").First(comment, comment.ID).Error; err != nil {
		return nil, fmt.Errorf("failed to reload comment: %w", err)
	}

	// PSY-289: fire-and-forget notification fan-out. Only for visible
	// comments — pending_review comments should not trigger emails until
	// approved. Added at the END of the function so parallel agents working
	// on the top of this method (e.g. reply-permission gate) don't conflict.
	if s.notifier != nil && comment.Visibility == engagementm.CommentVisibilityVisible {
		commentID := comment.ID
		shared.GoSafe(context.Background(), "comment_notify_subscribers", func() {
			if nErr := s.notifier.NotifySubscribers(commentID); nErr != nil {
				log.Printf("warning: comment notification (subscribers) failed for comment %d: %v", commentID, nErr)
			}
		})
		shared.GoSafe(context.Background(), "comment_notify_mentioned", func() {
			if nErr := s.notifier.NotifyMentioned(commentID); nErr != nil {
				log.Printf("warning: comment notification (mentions) failed for comment %d: %v", commentID, nErr)
			}
		})
	}

	return commentToResponse(comment), nil
}

// GetComment returns a single comment by ID.
func (s *CommentService) GetComment(commentID uint) (*contracts.CommentResponse, error) {
	if s.db == nil {
		return nil, errors.New("database not initialized")
	}

	var comment engagementm.Comment
	if err := s.db.Preload("User").First(&comment, commentID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrCommentNotFound()
		}
		return nil, fmt.Errorf("failed to fetch comment: %w", err)
	}

	return commentToResponse(&comment), nil
}

// ThreadKind reports the kind of the thread a comment belongs to: its root's
// kind. A reply under a field note is stored as kind 'comment', so the row's
// own kind does not say which feature it is part of; the root's does. found is
// false when no comment has that id.
func (s *CommentService) ThreadKind(commentID uint) (kind engagementm.CommentKind, found bool, err error) {
	if s.db == nil {
		return "", false, errors.New("database not initialized")
	}

	var kinds []engagementm.CommentKind
	err = s.db.Raw(
		`SELECT root.kind FROM comments c
		   JOIN comments root ON root.id = COALESCE(c.root_id, c.id)
		  WHERE c.id = ?`, commentID).
		Scan(&kinds).Error
	if err != nil {
		return "", false, fmt.Errorf("failed to read comment thread kind: %w", err)
	}
	if len(kinds) == 0 {
		return "", false, nil
	}
	return kinds[0], true, nil
}

// ListCommentsForEntity returns paginated top-level comments for an entity with sort options.
func (s *CommentService) ListCommentsForEntity(entityType string, entityID uint, filters contracts.CommentListFilters) (*contracts.CommentListResponse, error) {
	if s.db == nil {
		return nil, errors.New("database not initialized")
	}

	// Validate entity type
	et, err := validateCommentEntityType(entityType)
	if err != nil {
		return nil, err
	}

	// Default pagination
	limit := filters.Limit
	if limit <= 0 {
		limit = 20
	}
	offset := filters.Offset
	if offset < 0 {
		offset = 0
	}

	// Build base query for top-level comments only
	query := s.db.Model(&engagementm.Comment{}).
		Where("entity_type = ? AND entity_id = ? AND parent_id IS NULL", et, entityID)

	// Filter by visibility (default: visible only)
	if filters.Visibility != "" {
		query = query.Where("visibility = ?", filters.Visibility)
	} else {
		query = query.Where("visibility = ?", engagementm.CommentVisibilityVisible)
	}

	// Filter by kind (default: regular comments only — field notes have a
	// dedicated /shows/{id}/field-notes endpoint and must not leak into
	// the discussion list, PSY-588).
	kind := engagementm.CommentKind(filters.Kind)
	if kind == "" {
		kind = engagementm.CommentKindComment
	}
	query = query.Where("kind = ?", kind)

	// Count total matching comments
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, fmt.Errorf("failed to count comments: %w", err)
	}

	// Apply sort order
	switch filters.Sort {
	case "new":
		query = query.Order("created_at DESC")
	case "top":
		query = query.Order("(ups - downs) DESC, created_at DESC")
	case "controversial":
		query = query.Order("(ups + downs) DESC, ABS(ups - downs) ASC, created_at DESC")
	default: // "best" or empty
		query = query.Order("score DESC, created_at DESC")
	}

	// Fetch comments with user preload
	var comments []engagementm.Comment
	if err := query.Preload("User").Limit(limit).Offset(offset).Find(&comments).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch comments: %w", err)
	}

	// PSY-514: count visible replies per top-level comment so the frontend can
	// suppress the "Show replies" button on zero-reply comments. We only count
	// visible direct children — hidden/removed replies don't render anything
	// expandable. One round-trip via GROUP BY keeps this off the per-row N+1.
	replyCounts := make(map[uint]int, len(comments))
	if len(comments) > 0 {
		parentIDs := make([]uint, 0, len(comments))
		for i := range comments {
			parentIDs = append(parentIDs, comments[i].ID)
		}
		type replyCountRow struct {
			ParentID uint
			Count    int
		}
		var rows []replyCountRow
		if err := s.db.Model(&engagementm.Comment{}).
			Select("parent_id, COUNT(*) AS count").
			Where("parent_id IN ? AND visibility = ?", parentIDs, engagementm.CommentVisibilityVisible).
			Group("parent_id").
			Scan(&rows).Error; err != nil {
			return nil, fmt.Errorf("failed to count replies: %w", err)
		}
		for _, r := range rows {
			replyCounts[r.ParentID] = r.Count
		}
	}

	// Map to response
	responses := make([]*contracts.CommentResponse, len(comments))
	for i := range comments {
		responses[i] = commentToResponse(&comments[i])
		responses[i].ReplyCount = replyCounts[comments[i].ID]
	}

	return &contracts.CommentListResponse{
		Comments: responses,
		Total:    total,
		HasMore:  int64(offset+limit) < total,
	}, nil
}

// GetThread loads a root comment and all its descendants as a flat list ordered by created_at.
func (s *CommentService) GetThread(rootID uint) ([]*contracts.CommentResponse, error) {
	if s.db == nil {
		return nil, errors.New("database not initialized")
	}

	// Verify the root comment exists
	var root engagementm.Comment
	if err := s.db.First(&root, rootID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrCommentThreadRootNotFound()
		}
		return nil, fmt.Errorf("failed to fetch thread root: %w", err)
	}

	// The root comment must be a top-level comment (no parent)
	if root.ParentID != nil {
		return nil, apperrors.ErrCommentNotThreadRoot()
	}

	// Load root + all descendants
	var comments []engagementm.Comment
	if err := s.db.Preload("User").
		Where("id = ? OR root_id = ?", rootID, rootID).
		Order("created_at ASC").
		Find(&comments).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch thread: %w", err)
	}

	responses := make([]*contracts.CommentResponse, len(comments))
	for i := range comments {
		responses[i] = commentToResponse(&comments[i])
	}

	return responses, nil
}

// UpdateComment updates a comment's body. Only the author can update their own comment.
// Writes the prior body to comment_edits (with the editor's user ID) and bumps the
// edit counter — all in a single transaction so the edit log and body update are atomic.
//
// Field notes (PSY-567) carry an additional time-bounded gate: the author can
// edit only within FieldNoteEditWindow of created_at, and may supply a
// `structured_data` payload to atomically replace ratings / spoiler flag
// alongside the body change. Out-of-window edits return an "edit window
// expired" error mapped to 403 at the handler.
func (s *CommentService) UpdateComment(userID uint, commentID uint, req *contracts.UpdateCommentRequest) (*contracts.CommentResponse, error) {
	if s.db == nil {
		return nil, errors.New("database not initialized")
	}

	// Validate body
	body := strings.TrimSpace(req.Body)
	if len(body) < engagementm.MinCommentBodyLength {
		return nil, apperrors.ErrCommentBodyRequired("comment body is required")
	}
	if len(body) > engagementm.MaxCommentBodyLength {
		return nil, apperrors.ErrCommentBodyTooLong(
			fmt.Sprintf("comment body exceeds maximum length of %d characters", engagementm.MaxCommentBodyLength),
		)
	}

	var comment engagementm.Comment
	if err := s.db.First(&comment, commentID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrCommentNotFound()
		}
		return nil, fmt.Errorf("failed to fetch comment: %w", err)
	}

	// Only the author can edit
	if !shared.IsSameUser(comment.UserID, userID) {
		return nil, apperrors.ErrCommentForbidden("only the comment author can edit this comment")
	}

	// PSY-567: field notes have a 30-minute author-edit window. Regular
	// comments retain their unbounded author-edit behaviour (unchanged).
	// The window protects historical-record integrity once the note has
	// had a chance to be read / referenced; admin moderation remains the
	// out-of-window retraction path.
	isFieldNote := comment.Kind == engagementm.CommentKindFieldNote
	if isFieldNote && !withinFieldNoteEditWindow(comment.CreatedAt) {
		return nil, apperrors.ErrCommentForbidden("field note edit window has expired")
	}

	// Validate + serialise structured-data update (field notes only). On
	// regular comments any supplied structured_data is silently ignored —
	// the field is field-note-specific and giving a 400 here would
	// complicate callers that share the UpdateComment hook for both kinds.
	var newStructuredData *json.RawMessage
	if isFieldNote && req.StructuredData != nil {
		sd := req.StructuredData
		if sd.SoundQuality != nil && (*sd.SoundQuality < 1 || *sd.SoundQuality > 5) {
			return nil, apperrors.ErrCommentFieldValidation("sound_quality must be between 1 and 5")
		}
		if sd.CrowdEnergy != nil && (*sd.CrowdEnergy < 1 || *sd.CrowdEnergy > 5) {
			return nil, apperrors.ErrCommentFieldValidation("crowd_energy must be between 1 and 5")
		}
		sdJSON, err := json.Marshal(sd)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal structured data: %w", err)
		}
		raw := json.RawMessage(sdJSON)
		newStructuredData = &raw
	}

	bodyHTML := s.renderMarkdown(body)
	now := time.Now()

	// Wrap the edit log write + body update in a single transaction so a partial
	// failure can't leave an orphaned comment_edits row (or vice versa).
	editorID := userID
	txErr := s.db.Transaction(func(tx *gorm.DB) error {
		// Append old body to comment_edits before we overwrite it.
		edit := &engagementm.CommentEdit{
			CommentID:    comment.ID,
			OldBody:      comment.Body,
			EditedAt:     now,
			EditorUserID: &editorID,
		}
		if err := tx.Create(edit).Error; err != nil {
			return fmt.Errorf("failed to save edit history: %w", err)
		}

		// Update the comment body and bump edit_count/updated_at. Structured
		// data ride-alongs (field notes, PSY-567) replace the JSONB column
		// in-place as a unit — never merged, matching the "as a unit" AC.
		updates := map[string]interface{}{
			"body":       body,
			"body_html":  bodyHTML,
			"edit_count": gorm.Expr("edit_count + 1"),
			"updated_at": now,
		}
		if newStructuredData != nil {
			updates["structured_data"] = newStructuredData
		}
		if err := tx.Model(&comment).Updates(updates).Error; err != nil {
			return fmt.Errorf("failed to update comment: %w", err)
		}
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}

	// Reload with user info (outside the transaction; read-only)
	if err := s.db.Preload("User").First(&comment, commentID).Error; err != nil {
		return nil, fmt.Errorf("failed to reload comment: %w", err)
	}

	return commentToResponse(&comment), nil
}

// UpdateReplyPermission changes who can reply to a comment. Only the
// author of the comment may change this setting.
//
// PSY-296. `permission` must be one of {anyone, followers, author_only}.
func (s *CommentService) UpdateReplyPermission(userID uint, commentID uint, permission string) (*contracts.CommentResponse, error) {
	if s.db == nil {
		return nil, errors.New("database not initialized")
	}
	if !engagementm.IsValidReplyPermission(permission) {
		return nil, apperrors.ErrCommentInvalidReplyPermission(permission)
	}

	var comment engagementm.Comment
	if err := s.db.First(&comment, commentID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrCommentNotFound()
		}
		return nil, fmt.Errorf("failed to fetch comment: %w", err)
	}
	if !shared.IsSameUser(comment.UserID, userID) {
		return nil, apperrors.ErrCommentForbidden("only the comment author can change reply permission")
	}

	if err := s.db.Model(&comment).Updates(map[string]interface{}{
		"reply_permission": permission,
		"updated_at":       time.Now(),
	}).Error; err != nil {
		return nil, fmt.Errorf("failed to update reply permission: %w", err)
	}

	if err := s.db.Preload("User").First(&comment, commentID).Error; err != nil {
		return nil, fmt.Errorf("failed to reload comment: %w", err)
	}
	return commentToResponse(&comment), nil
}

// GetCommentEditHistory returns the chronological edit history for a comment.
// Admin-only: returns "admin access required" for non-admin requesters. Entries
// are ordered by edited_at ASC (oldest first) so a viewer can walk forward from
// the original body to the current one. The current body is included separately.
func (s *CommentService) GetCommentEditHistory(requesterID uint, commentID uint) (*contracts.CommentEditHistoryResponse, error) {
	if s.db == nil {
		return nil, errors.New("database not initialized")
	}

	// Gate on admin. We do this in the service so the handler doesn't need to
	// double-check, and so any future internal callers inherit the same gate.
	var requester authm.User
	if err := s.db.First(&requester, requesterID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrCommentAdminAccessRequired()
		}
		return nil, fmt.Errorf("failed to look up requester: %w", err)
	}
	if !requester.IsAdmin {
		return nil, apperrors.ErrCommentAdminAccessRequired()
	}

	// Fetch the comment (we need the current body + to verify it exists).
	var comment engagementm.Comment
	if err := s.db.First(&comment, commentID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrCommentNotFound()
		}
		return nil, fmt.Errorf("failed to fetch comment: %w", err)
	}

	// Fetch edits oldest-first, preloading the editor so we can include display info.
	var edits []engagementm.CommentEdit
	if err := s.db.Preload("Editor").
		Where("comment_id = ?", commentID).
		Order("edited_at ASC, id ASC").
		Find(&edits).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch edit history: %w", err)
	}

	entries := make([]contracts.CommentEditHistoryEntry, len(edits))
	for i := range edits {
		e := &edits[i]
		entry := contracts.CommentEditHistoryEntry{
			ID:           e.ID,
			CommentID:    e.CommentID,
			OldBody:      e.OldBody,
			EditedAt:     e.EditedAt,
			EditorUserID: publicAuthorID(e.Editor),
			// Public chain, for the reason stated on commentToResponse.
			EditorName: shared.ResolvePublicUserName(e.Editor),
		}
		if username := shared.ResolveUserUsername(e.Editor); username != nil {
			entry.EditorUsername = *username
		}
		entries[i] = entry
	}

	return &contracts.CommentEditHistoryResponse{
		CommentID:   comment.ID,
		CurrentBody: comment.Body,
		Edits:       entries,
	}, nil
}

// DeleteComment performs a soft delete by setting visibility.
// Authors set hidden_by_user; admins set hidden_by_mod.
//
// For field notes (PSY-567), the author-delete path additionally enforces the
// FieldNoteEditWindow grace period — out-of-window author deletes return an
// "edit window expired" error mapped to 403 at the handler. Admin
// moderation (`isAdmin=true`) bypasses the window so moderation queues
// remain functional regardless of note age. An admin deleting their OWN
// field note is treated as a user action and is also bounded by the window
// (admins authoring field notes don't get a special-case bypass — the
// window guarantee is per-author, not per-role).
func (s *CommentService) DeleteComment(userID uint, commentID uint, isAdmin bool) error {
	if s.db == nil {
		return errors.New("database not initialized")
	}

	var comment engagementm.Comment
	if err := s.db.First(&comment, commentID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrCommentNotFound()
		}
		return fmt.Errorf("failed to fetch comment: %w", err)
	}

	// Non-admin users can only delete their own comments
	if !isAdmin && !shared.IsSameUser(comment.UserID, userID) {
		return apperrors.ErrCommentForbidden("only the comment author or an admin can delete this comment")
	}

	// PSY-567: field-note window applies to author self-deletes (incl.
	// admins acting on their own note — the window is per-author, not
	// per-role). Admin moderation of someone else's note bypasses it,
	// which is the out-of-window retraction path the AC mentions.
	if comment.Kind == engagementm.CommentKindFieldNote &&
		shared.IsSameUser(comment.UserID, userID) &&
		!withinFieldNoteEditWindow(comment.CreatedAt) {
		return apperrors.ErrCommentForbidden("field note edit window has expired")
	}

	visibility := engagementm.CommentVisibilityHiddenByUser
	if isAdmin && !shared.IsSameUser(comment.UserID, userID) {
		visibility = engagementm.CommentVisibilityHiddenByMod
	}

	if err := s.db.Model(&comment).Updates(map[string]interface{}{
		"visibility": visibility,
		"updated_at": time.Now(),
	}).Error; err != nil {
		return fmt.Errorf("failed to delete comment: %w", err)
	}

	return nil
}

// ============================================================================
// Field Note methods
// ============================================================================

// CreateFieldNote creates a field note (specialized comment) on a show.
// Field notes must target past shows and store structured data (sound quality, crowd energy, etc.).
func (s *CommentService) CreateFieldNote(userID uint, req *contracts.CreateFieldNoteRequest) (*contracts.CommentResponse, error) {
	if s.db == nil {
		return nil, errors.New("database not initialized")
	}

	// Validate body
	body := strings.TrimSpace(req.Body)
	if len(body) < engagementm.MinCommentBodyLength {
		return nil, apperrors.ErrCommentBodyRequired("field note body is required")
	}
	if len(body) > engagementm.MaxCommentBodyLength {
		return nil, apperrors.ErrCommentBodyTooLong(
			fmt.Sprintf("field note body exceeds maximum length of %d characters", engagementm.MaxCommentBodyLength),
		)
	}

	// Validate sound_quality range (1-5)
	if req.SoundQuality != nil && (*req.SoundQuality < 1 || *req.SoundQuality > 5) {
		return nil, apperrors.ErrCommentFieldValidation("sound_quality must be between 1 and 5")
	}

	// Validate crowd_energy range (1-5)
	if req.CrowdEnergy != nil && (*req.CrowdEnergy < 1 || *req.CrowdEnergy > 5) {
		return nil, apperrors.ErrCommentFieldValidation("crowd_energy must be between 1 and 5")
	}

	// Look up the show and verify it's in the past
	var show catalogm.Show
	if err := s.db.First(&show, req.ShowID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrFieldNoteShowNotFound()
		}
		return nil, fmt.Errorf("failed to look up show: %w", err)
	}

	if show.EventDate.After(time.Now()) {
		return nil, apperrors.ErrFieldNoteShowFuture()
	}

	// Validate show_artist_id belongs to this show (if provided)
	if req.ShowArtistID != nil {
		var count int64
		if err := s.db.Model(&catalogm.ShowArtist{}).
			Where("show_id = ? AND artist_id = ?", req.ShowID, *req.ShowArtistID).
			Count(&count).Error; err != nil {
			return nil, fmt.Errorf("failed to validate show artist: %w", err)
		}
		if count == 0 {
			return nil, apperrors.ErrFieldNoteArtistNotOnBill()
		}
	}

	// Look up user for trust tier and rate limiting
	var user authm.User
	if err := s.db.First(&user, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrCommentUserNotFound()
		}
		return nil, fmt.Errorf("failed to look up user: %w", err)
	}

	// Rate limiting: per-entity cooldown (60s between comments on same entity)
	var recentEntityCount int64
	if err := s.db.Model(&engagementm.Comment{}).
		Where("user_id = ? AND entity_type = ? AND entity_id = ? AND created_at > ?",
			userID, engagementm.CommentEntityShow, req.ShowID, time.Now().Add(-60*time.Second)).
		Count(&recentEntityCount).Error; err != nil {
		return nil, fmt.Errorf("failed to check rate limit: %w", err)
	}
	if recentEntityCount > 0 {
		return nil, apperrors.ErrCommentRateLimitedEntity()
	}

	// Rate limiting: global hourly limit based on trust tier
	hourlyLimit := userTierHourlyLimit(user.UserTier)
	if hourlyLimit >= 0 {
		var hourlyCount int64
		if err := s.db.Model(&engagementm.Comment{}).
			Where("user_id = ? AND created_at > ?", userID, time.Now().Add(-1*time.Hour)).
			Count(&hourlyCount).Error; err != nil {
			return nil, fmt.Errorf("failed to check hourly rate limit: %w", err)
		}
		if int(hourlyCount) >= hourlyLimit {
			tier := "new"
			if user.UserTier != "" {
				tier = strings.ReplaceAll(user.UserTier, "_", " ")
			}
			return nil, apperrors.ErrCommentRateLimitedHourly(hourlyLimit, tier)
		}
	}

	// Build structured data
	structuredData := contracts.FieldNoteStructuredData{
		ShowArtistID:   req.ShowArtistID,
		SongPosition:   req.SongPosition,
		SoundQuality:   req.SoundQuality,
		CrowdEnergy:    req.CrowdEnergy,
		NotableMoments: req.NotableMoments,
		SetlistSpoiler: req.SetlistSpoiler,
	}
	sdJSON, err := json.Marshal(structuredData)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal structured data: %w", err)
	}
	rawJSON := json.RawMessage(sdJSON)

	// Render markdown to HTML
	bodyHTML := s.renderMarkdown(body)

	// Determine initial visibility based on trust tier
	visibility := computeInitialVisibility(&user)

	comment := &engagementm.Comment{
		EntityType:      engagementm.CommentEntityShow,
		EntityID:        req.ShowID,
		Kind:            engagementm.CommentKindFieldNote,
		UserID:          &userID,
		Body:            body,
		BodyHTML:        bodyHTML,
		StructuredData:  &rawJSON,
		Visibility:      visibility,
		ReplyPermission: engagementm.ReplyPermissionAnyone,
	}

	if err := s.db.Create(comment).Error; err != nil {
		return nil, fmt.Errorf("failed to create field note: %w", err)
	}

	// Auto-subscribe the user to this show's comments (fire-and-forget)
	sub := engagementm.CommentSubscription{
		UserID:       userID,
		EntityType:   string(engagementm.CommentEntityShow),
		EntityID:     req.ShowID,
		SubscribedAt: time.Now().UTC(),
	}
	if err := s.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&sub).Error; err != nil {
		log.Printf("warning: failed to auto-subscribe user %d to show/%d comments: %v", userID, req.ShowID, err)
	}

	// Reload with user info
	if err := s.db.Preload("User").First(comment, comment.ID).Error; err != nil {
		return nil, fmt.Errorf("failed to reload field note: %w", err)
	}

	return commentToResponse(comment), nil
}

// ListFieldNotesForShow returns field notes for a show, sorted by song_position ASC (NULLs first),
// then by score DESC within the same position.
func (s *CommentService) ListFieldNotesForShow(showID uint, limit, offset int) (*contracts.CommentListResponse, error) {
	if s.db == nil {
		return nil, errors.New("database not initialized")
	}

	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}

	// Base query: field notes on this show that are visible
	query := s.db.Model(&engagementm.Comment{}).
		Where("entity_type = ? AND entity_id = ? AND kind = ? AND visibility = ?",
			engagementm.CommentEntityShow, showID, engagementm.CommentKindFieldNote, engagementm.CommentVisibilityVisible)

	// Count total
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, fmt.Errorf("failed to count field notes: %w", err)
	}

	// Sort by song_position ASC (NULLs first), then score DESC
	// We extract song_position from the JSONB structured_data column.
	var comments []engagementm.Comment
	if err := query.Preload("User").
		Order("(structured_data->>'song_position')::int ASC NULLS FIRST, score DESC").
		Limit(limit).
		Offset(offset).
		Find(&comments).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch field notes: %w", err)
	}

	responses := make([]*contracts.CommentResponse, len(comments))
	for i := range comments {
		responses[i] = commentToResponse(&comments[i])
	}

	return &contracts.CommentListResponse{
		Comments: responses,
		Total:    total,
		HasMore:  int64(offset+limit) < total,
	}, nil
}

// ListFieldNotesByAuthor returns the visible field notes a user has written,
// newest first, with show title/slug enriched for profile display (PSY-1046).
// Only visibility=visible notes are listed — hidden/pending notes never leak
// onto a public profile.
func (s *CommentService) ListFieldNotesByAuthor(userID uint, limit, offset int) ([]*contracts.AuthoredFieldNote, int64, error) {
	if s.db == nil {
		return nil, 0, errors.New("database not initialized")
	}

	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}

	// Notes on shows the public cannot see are omitted, from the page AND from
	// the total (PSY-1939). Every note here is on a show by construction, and a
	// note carries the show's address and running order: the payload
	// GET /shows/{id}'s 404 withholds. This is a per-author listing, not the
	// show's own sub-resource, so it reads the PUBLIC tier for every caller
	// including the author. See services/shared/show_visibility.go for that
	// split; the show's own page is where a submitter reads their own notes.
	//
	// Filtered in the query rather than after the load so the total counts the
	// rows the page contains. A short page beside a larger total announces how
	// many were withheld, which is the same disclosure as a number.
	showVisible, showVisibleArgs := shared.VisibleShowExistsSQL("comments.entity_id", contracts.ShowViewer{})
	query := s.db.Model(&engagementm.Comment{}).
		Where("user_id = ? AND entity_type = ? AND kind = ? AND visibility = ?",
			userID, engagementm.CommentEntityShow, engagementm.CommentKindFieldNote, engagementm.CommentVisibilityVisible).
		Where(showVisible, showVisibleArgs...)

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count authored field notes: %w", err)
	}
	if total == 0 {
		return []*contracts.AuthoredFieldNote{}, 0, nil
	}

	var comments []engagementm.Comment
	if err := query.Preload("User").
		Order("created_at DESC, id DESC").
		Limit(limit).
		Offset(offset).
		Find(&comments).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to fetch authored field notes: %w", err)
	}

	// Batch-enrich show titles/slugs for this page of notes.
	showIDs := make([]uint, 0, len(comments))
	seenShows := make(map[uint]bool)
	for i := range comments {
		id := comments[i].EntityID
		if !seenShows[id] {
			seenShows[id] = true
			showIDs = append(showIDs, id)
		}
	}
	type showRow struct {
		ID    uint
		Title string
		Slug  *string
	}
	showsByID := make(map[uint]showRow, len(showIDs))
	if len(showIDs) > 0 {
		var rows []showRow
		s.db.Table("shows").Select("id, title, slug").Where("id IN ?", showIDs).Scan(&rows)
		for _, r := range rows {
			showsByID[r.ID] = r
		}
	}

	notes := make([]*contracts.AuthoredFieldNote, len(comments))
	for i := range comments {
		note := &contracts.AuthoredFieldNote{CommentResponse: *commentToResponse(&comments[i])}
		if row, ok := showsByID[comments[i].EntityID]; ok {
			note.ShowTitle = row.Title
			if row.Slug != nil {
				note.ShowSlug = *row.Slug
			}
		}
		notes[i] = note
	}

	return notes, total, nil
}

// ListFieldNotesForVenue rolls up the field notes written about shows held at a
// venue, best-first (PSY-1590).
//
// This is a ROLLUP, not a venue-owned list. Field notes are show-scoped by
// construction (CreateFieldNote writes entity_type='show'), so a venue-scoped
// field note cannot exist; what a venue surface can honestly show is the notes
// written about nights in that room. The join is therefore
// comments → shows → show_venues, and each row carries its show's title, slug
// and event date so the caller can attribute the note to the specific night
// rather than presenting it as a venue-level impression.
//
// Ordering is score DESC — the same Wilson score `ListCommentsForEntity`'s
// "best" sort reads — then newest, so the leading note is the most-upvoted one
// regardless of age. There is deliberately NO staleness cutoff: the show date
// travels with the note, so a reader judges its age for themselves.
//
// Three gates, all load-bearing. Only visible notes are listed (hidden /
// pending-review notes must not leak onto a public surface); only notes on
// APPROVED shows, since a pending, private or rejected show would otherwise
// leak its title through a public venue read; and never setlist spoilers,
// which no venue-level surface can render behind the reveal gate their
// authors asked for. See the query for why the spoiler gate belongs here
// rather than in the caller.
func (s *CommentService) ListFieldNotesForVenue(venueID uint, limit, offset int) (*contracts.VenueFieldNoteListResponse, error) {
	if s.db == nil {
		return nil, errors.New("database not initialized")
	}

	// 25 to match the handler's own default, so a non-HTTP caller passing 0
	// gets the documented page size rather than a quietly different one.
	if limit <= 0 {
		limit = 25
	}
	if offset < 0 {
		offset = 0
	}

	// `shows` is joined for the status gate, `show_venues` for the venue
	// filter. show_venues' primary key is (show_id, venue_id), so filtering to
	// ONE venue can never fan a note out into duplicate rows even though a show
	// may be held at several venues.
	baseQuery := func() *gorm.DB {
		return s.db.Model(&engagementm.Comment{}).
			Joins("JOIN shows ON shows.id = comments.entity_id").
			Joins("JOIN show_venues ON show_venues.show_id = shows.id").
			Where("show_venues.venue_id = ?", venueID).
			Where("comments.entity_type = ? AND comments.kind = ? AND comments.visibility = ?",
				engagementm.CommentEntityShow,
				engagementm.CommentKindFieldNote,
				engagementm.CommentVisibilityVisible).
			Where("shows.status = ?", catalogm.ShowStatusApproved).
			// Setlist spoilers never leave the server on THIS route, and that
			// is a different call from the show-scoped endpoint's.
			//
			// There, the body is needed: FieldNoteCard renders it behind a
			// click-to-reveal gate, so the data has a legitimate consumer.
			// Here it has none — every caller of a venue rollup is a passive
			// summary with nowhere to put a reveal affordance — so shipping
			// the body would transmit content its author asked to be gated,
			// to anonymous callers, in a venue-wide bulk feed, for nothing.
			//
			// Filtering in the SHARED base query is deliberate: it keeps the
			// exclusion out of `total` as well as the page, so the count
			// describes what a caller can actually show, and it means the
			// ranking never spends its page on rows the caller must discard.
			// A client-side skip alone left a venue whose top rows were all
			// spoilers rendering no section at all while quotable notes sat
			// just below the page.
			//
			// COALESCE because `structured_data` is nullable; the key itself
			// is written on every field note (contracts.FieldNoteStructuredData
			// marshals `setlist_spoiler` with no omitempty).
			Where("COALESCE(comments.structured_data->>'setlist_spoiler', 'false') <> 'true'")
	}

	var total int64
	if err := baseQuery().Count(&total).Error; err != nil {
		return nil, fmt.Errorf("failed to count venue field notes: %w", err)
	}
	if total == 0 {
		// An empty rollup and an unknown venue must not look alike: every
		// sibling /venues/{id} read 404s on a venue that does not exist (or
		// was hard-deleted by a merge), and a stale pin resolving to a silent
		// section-less panel is indistinguishable from "no notes yet". The
		// existence probe lives only on this branch — a venue with notes
		// exists by construction of the join.
		var venueCount int64
		if err := s.db.Table("venues").Where("id = ?", venueID).Count(&venueCount).Error; err != nil {
			return nil, fmt.Errorf("failed to check venue existence: %w", err)
		}
		if venueCount == 0 {
			return nil, apperrors.ErrVenueNotFound(venueID)
		}
		// An empty rollup is the common case, not an error: most venues have
		// no notes yet. Return the empty slice (never nil) so the caller
		// renders "no section" rather than having to distinguish the two.
		return &contracts.VenueFieldNoteListResponse{
			Notes: []*contracts.VenueFieldNote{},
		}, nil
	}

	// `comments.*` is explicit because of the joins: an unqualified `*` would
	// pull the joined shows/show_venues columns into the same result row, where
	// `shows.id` and `shows.created_at` would overwrite the comment's own.
	var comments []engagementm.Comment
	if err := baseQuery().
		Select("comments.*").
		Preload("User").
		Order("comments.score DESC, comments.created_at DESC, comments.id DESC").
		Limit(limit).
		Offset(offset).
		Find(&comments).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch venue field notes: %w", err)
	}

	// Batch-enrich the shows for this page — one round-trip, not an N+1. Same
	// move as ListFieldNotesByAuthor, plus the event date the attribution line
	// needs.
	showIDs := make([]uint, 0, len(comments))
	seenShows := make(map[uint]bool, len(comments))
	for i := range comments {
		id := comments[i].EntityID
		if !seenShows[id] {
			seenShows[id] = true
			showIDs = append(showIDs, id)
		}
	}
	type showRow struct {
		ID        uint
		Title     string
		Slug      *string
		EventDate time.Time
	}
	showsByID := make(map[uint]showRow, len(showIDs))
	if len(showIDs) > 0 {
		var rows []showRow
		if err := s.db.Table("shows").
			Select("id, title, slug, event_date").
			Where("id IN ?", showIDs).
			Scan(&rows).Error; err != nil {
			return nil, fmt.Errorf("failed to enrich venue field note shows: %w", err)
		}
		for _, r := range rows {
			showsByID[r.ID] = r
		}
	}

	// The bill, in running order. Not optional decoration: most shows carry no
	// title of their own, so for the majority of notes the bill is the ONLY
	// thing that can name the night the note is about.
	//
	// Uses the shared resolver rather than a local join. That is not just
	// de-duplication — `show_artists.position` is NOT NULL DEFAULT 0 and ingest
	// paths routinely leave a whole bill at 0, so a query without a tie-break
	// returns tied rows in planner order. Since the display name is capped at
	// three names plus "+N more", that would let the SAME note name different
	// bands between two loads. The shared helper carries the `artists.id`
	// tie-break added for exactly this hazard (PSY-1325).
	billByShowID := make(map[uint][]string, len(showIDs))
	if len(showIDs) > 0 {
		resolved, err := shared.BatchResolveShowArtistNames(s.db, showIDs)
		if err != nil {
			return nil, fmt.Errorf("failed to enrich venue field note bills: %w", err)
		}
		billByShowID = resolved
	}

	notes := make([]*contracts.VenueFieldNote, 0, len(comments))
	for i := range comments {
		row, ok := showsByID[comments[i].EntityID]
		if !ok {
			// The show vanished between the page query and this enrichment —
			// reachable when a concurrent venue merge hard-deletes the loser's
			// shows. A note that can no longer name its night has nothing
			// honest to render (the zero EventDate would format as a real
			// month in year 1), so drop the row. Total may momentarily
			// overcount by the dropped rows; the next read self-corrects.
			continue
		}
		note := &contracts.VenueFieldNote{CommentResponse: *commentToResponse(&comments[i])}
		note.ShowTitle = row.Title
		note.ShowDate = row.EventDate
		if row.Slug != nil {
			note.ShowSlug = *row.Slug
		}
		// Never nil: the field is non-omitempty, and a null array on the wire
		// would make every consumer write its own `?? []` before it could
		// compose a display name.
		bill := billByShowID[comments[i].EntityID]
		if bill == nil {
			bill = []string{}
		}
		note.ShowArtists = bill
		notes = append(notes, note)
	}

	return &contracts.VenueFieldNoteListResponse{
		Notes:   notes,
		Total:   total,
		HasMore: int64(offset+limit) < total,
	}, nil
}

// ============================================================================
// Admin moderation methods
// ============================================================================

// HideComment hides a comment with a reason (admin action).
func (s *CommentService) HideComment(adminUserID uint, commentID uint, reason string) error {
	if s.db == nil {
		return errors.New("database not initialized")
	}

	var comment engagementm.Comment
	if err := s.db.First(&comment, commentID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrCommentNotFound()
		}
		return fmt.Errorf("failed to fetch comment: %w", err)
	}

	now := time.Now()
	if err := s.db.Model(&comment).Updates(map[string]interface{}{
		"visibility":        engagementm.CommentVisibilityHiddenByMod,
		"hidden_reason":     reason,
		"hidden_by_user_id": adminUserID,
		"hidden_at":         now,
		"updated_at":        now,
	}).Error; err != nil {
		return fmt.Errorf("failed to hide comment: %w", err)
	}

	return nil
}

// RestoreComment restores a hidden comment to visible (admin action).
func (s *CommentService) RestoreComment(adminUserID uint, commentID uint) error {
	if s.db == nil {
		return errors.New("database not initialized")
	}

	var comment engagementm.Comment
	if err := s.db.First(&comment, commentID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrCommentNotFound()
		}
		return fmt.Errorf("failed to fetch comment: %w", err)
	}

	if comment.Visibility == engagementm.CommentVisibilityVisible {
		return apperrors.ErrCommentAdminAlreadyVisible()
	}

	if err := s.db.Model(&comment).Updates(map[string]interface{}{
		"visibility":        engagementm.CommentVisibilityVisible,
		"hidden_reason":     nil,
		"hidden_by_user_id": nil,
		"hidden_at":         nil,
		"updated_at":        time.Now(),
	}).Error; err != nil {
		return fmt.Errorf("failed to restore comment: %w", err)
	}

	return nil
}

// ListPendingComments returns comments with pending_review visibility.
func (s *CommentService) ListPendingComments(limit, offset int) ([]*contracts.CommentResponse, int64, error) {
	if s.db == nil {
		return nil, 0, errors.New("database not initialized")
	}

	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}

	var total int64
	if err := s.db.Model(&engagementm.Comment{}).
		Where("visibility = ?", engagementm.CommentVisibilityPendingReview).
		Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count pending comments: %w", err)
	}

	var comments []engagementm.Comment
	if err := s.db.Preload("User").
		Where("visibility = ?", engagementm.CommentVisibilityPendingReview).
		Order("created_at ASC").
		Limit(limit).
		Offset(offset).
		Find(&comments).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to fetch pending comments: %w", err)
	}

	responses := make([]*contracts.CommentResponse, len(comments))
	for i := range comments {
		responses[i] = commentToResponse(&comments[i])
	}

	return responses, total, nil
}

// ApproveComment approves a pending comment (sets visibility to visible).
func (s *CommentService) ApproveComment(adminUserID uint, commentID uint) error {
	if s.db == nil {
		return errors.New("database not initialized")
	}

	var comment engagementm.Comment
	if err := s.db.First(&comment, commentID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrCommentNotFound()
		}
		return fmt.Errorf("failed to fetch comment: %w", err)
	}

	if comment.Visibility != engagementm.CommentVisibilityPendingReview {
		return apperrors.ErrCommentAdminNotPending()
	}

	if err := s.db.Model(&comment).Updates(map[string]interface{}{
		"visibility": engagementm.CommentVisibilityVisible,
		"updated_at": time.Now(),
	}).Error; err != nil {
		return fmt.Errorf("failed to approve comment: %w", err)
	}

	return nil
}

// RejectComment rejects a pending comment (sets visibility to hidden_by_mod).
func (s *CommentService) RejectComment(adminUserID uint, commentID uint, reason string) error {
	if s.db == nil {
		return errors.New("database not initialized")
	}

	var comment engagementm.Comment
	if err := s.db.First(&comment, commentID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrCommentNotFound()
		}
		return fmt.Errorf("failed to fetch comment: %w", err)
	}

	if comment.Visibility != engagementm.CommentVisibilityPendingReview {
		return apperrors.ErrCommentAdminNotPending()
	}

	now := time.Now()
	if err := s.db.Model(&comment).Updates(map[string]interface{}{
		"visibility":        engagementm.CommentVisibilityHiddenByMod,
		"hidden_reason":     reason,
		"hidden_by_user_id": adminUserID,
		"hidden_at":         now,
		"updated_at":        now,
	}).Error; err != nil {
		return fmt.Errorf("failed to reject comment: %w", err)
	}

	return nil
}
