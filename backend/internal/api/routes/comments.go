package routes

import (
	"github.com/danielgtaylor/huma/v2"

	engagementh "psychic-homily-backend/internal/api/handlers/engagement"
	"psychic-homily-backend/internal/api/middleware"
)

// setupCommentRoutes configures comment endpoints.
// Public routes use optional auth (could be used for user vote context in future).
// Protected routes require authentication.
// Admin routes require admin privileges.
func setupCommentRoutes(rc RouteContext) {
	commentHandler := engagementh.NewCommentHandler(rc.SC.Comment, rc.SC.Comment, rc.SC.CommentVote, rc.SC.AuditLog, rc.SC.ShowVisibility)
	commentAdminHandler := engagementh.NewCommentAdminHandler(rc.SC.Comment, rc.SC.AuditLog)
	gates := newFeatureGates(rc)
	discussionsGate := gates.discussions()
	threadGate := gates.commentThread("comment_id", commentNotFoundDetail)

	// Public: list comments, get comment, get thread
	optionalAuthGroup := huma.NewGroup(rc.API, "")
	optionalAuthGroup.UseMiddleware(middleware.OptionalHumaJWTMiddleware(rc.SC.JWT))
	huma.Get(optionalAuthGroup, "/entities/{entity_type}/{entity_id}/comments", commentHandler.ListCommentsHandler, discussionsGate)
	huma.Get(optionalAuthGroup, "/comments/{comment_id}", commentHandler.GetCommentHandler, threadGate)
	huma.Get(optionalAuthGroup, "/comments/{comment_id}/thread", commentHandler.GetThreadHandler,
		gates.commentThread("comment_id", commentThreadNotFoundDetail))

	// Protected: create, reply, update, delete
	huma.Post(rc.Protected, "/entities/{entity_type}/{entity_id}/comments", commentHandler.CreateCommentHandler, discussionsGate)
	huma.Post(rc.Protected, "/comments/{comment_id}/replies", commentHandler.CreateReplyHandler, threadGate)
	huma.Put(rc.Protected, "/comments/{comment_id}", commentHandler.UpdateCommentHandler, threadGate)
	huma.Delete(rc.Protected, "/comments/{comment_id}", commentHandler.DeleteCommentHandler, threadGate)
	// PSY-296: owner-only reply-permission toggle.
	huma.Put(rc.Protected, "/comments/{comment_id}/reply-permission", commentHandler.UpdateReplyPermissionHandler, threadGate)

	// Admin: comment moderation (PSY-423: rc.Admin enforces auth + IsAdmin).
	// Not feature-gated: moderation stays available while a feature is hidden.
	// NOTE: literal paths MUST be registered before parameterized paths to avoid
	// {comment_id} consuming "pending" as a value and returning 404.
	huma.Get(rc.Admin, "/admin/comments/pending", commentAdminHandler.AdminListPendingCommentsHandler)
	huma.Post(rc.Admin, "/admin/comments/{comment_id}/hide", commentAdminHandler.AdminHideCommentHandler)
	huma.Post(rc.Admin, "/admin/comments/{comment_id}/restore", commentAdminHandler.AdminRestoreCommentHandler)
	huma.Post(rc.Admin, "/admin/comments/{comment_id}/approve", commentAdminHandler.AdminApproveCommentHandler)
	huma.Post(rc.Admin, "/admin/comments/{comment_id}/reject", commentAdminHandler.AdminRejectCommentHandler)
	// Admin: edit history viewer (PSY-297)
	huma.Get(rc.Admin, "/admin/comments/{comment_id}/edits", commentAdminHandler.AdminGetCommentEditHistoryHandler)
}

// setupCommentVoteRoutes configures comment voting endpoints.
func setupCommentVoteRoutes(rc RouteContext) {
	commentVoteHandler := engagementh.NewCommentVoteHandler(rc.SC.CommentVote, rc.SC.Comment, rc.SC.ShowVisibility)
	threadGate := newFeatureGates(rc).commentThread("comment_id", commentNotFoundDetail)

	// Protected: vote and unvote on comments
	huma.Post(rc.Protected, "/comments/{comment_id}/vote", commentVoteHandler.VoteCommentHandler, threadGate)
	huma.Delete(rc.Protected, "/comments/{comment_id}/vote", commentVoteHandler.UnvoteCommentHandler, threadGate)
}

// setupCommentSubscriptionRoutes configures comment subscription and unread tracking endpoints.
func setupCommentSubscriptionRoutes(rc RouteContext) {
	subHandler := engagementh.NewCommentSubscriptionHandler(rc.SC.CommentSubscription, rc.SC.AuditLog, rc.SC.ShowVisibility)
	discussionsGate := newFeatureGates(rc).discussions()

	// Protected: subscribe, unsubscribe, check status, mark read
	huma.Post(rc.Protected, "/entities/{entity_type}/{entity_id}/subscribe", subHandler.SubscribeHandler, discussionsGate)
	huma.Delete(rc.Protected, "/entities/{entity_type}/{entity_id}/subscribe", subHandler.UnsubscribeHandler, discussionsGate)
	huma.Get(rc.Protected, "/entities/{entity_type}/{entity_id}/subscribe/status", subHandler.SubscriptionStatusHandler, discussionsGate)
	huma.Post(rc.Protected, "/entities/{entity_type}/{entity_id}/mark-read", subHandler.MarkReadHandler, discussionsGate)

	// Protected, self-scoped: the user's watching list (PSY Watching tab)
	huma.Get(rc.Protected, "/me/comment-subscriptions", subHandler.ListSubscriptionsHandler, discussionsGate)
}

// setupFieldNoteRoutes configures field note endpoints on shows.
func setupFieldNoteRoutes(rc RouteContext) {
	fieldNoteHandler := engagementh.NewFieldNoteHandler(rc.SC.Comment, rc.SC.Comment, rc.SC.AuditLog, rc.SC.ShowVisibility)
	fieldNotesGate := newFeatureGates(rc).fieldNotes()

	// Public: list field notes for a show
	optionalAuthGroup := huma.NewGroup(rc.API, "")
	optionalAuthGroup.UseMiddleware(middleware.OptionalHumaJWTMiddleware(rc.SC.JWT))
	huma.Get(optionalAuthGroup, "/shows/{show_id}/field-notes", fieldNoteHandler.ListFieldNotesHandler, fieldNotesGate)

	// Protected: create field note
	huma.Post(rc.Protected, "/shows/{show_id}/field-notes", fieldNoteHandler.CreateFieldNoteHandler, fieldNotesGate)

	// PSY-1590: the venue rollup — the notes written about shows held at a
	// venue. Registered on rc.API rather than the optional-auth group above
	// because it is a pure anonymous public read: nothing in the payload is
	// per-viewer, so it matches its `/venues/{venue_id}/…` siblings in
	// venues.go and shares the ordinary public-read rate-limit budget.
	//
	// The parameter MUST stay named `venue_id` — chi routes on path SHAPE, so a
	// differently-named parameter at this position would not create a second
	// route, it would silently rename the parameter for whichever registration
	// lost (see the calendar.ics note in venues.go).
	huma.Get(rc.API, "/venues/{venue_id}/field-notes", fieldNoteHandler.ListVenueFieldNotesHandler, fieldNotesGate)
}
