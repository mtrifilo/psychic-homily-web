package routes

import (
	"net/http"
	"strconv"

	"github.com/danielgtaylor/huma/v2"

	"psychic-homily-backend/internal/config"
	apperrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/logger"
	engagementm "psychic-homily-backend/internal/models/engagement"
)

// commentThreadKinds names the feature a comment belongs to: the kind of its
// thread's root. *engagement.CommentService implements it.
type commentThreadKinds interface {
	ThreadKind(commentID uint) (kind engagementm.CommentKind, found bool, err error)
}

// featureGates refuses the public routes of a hidden feature (config
// Features) with 404 while its switch is off. The routes stay registered, so
// the OpenAPI document does not change with the switches, and each gate is an
// operation middleware, so it runs after the group's own middleware: a write
// route still asks for a session first (401) and a rate-limited group still
// counts the request.
//
// The switches are read once, at route setup; changing one takes a restart.
// Every gated operation carries its feature under hiddenFeatureMetadataKey,
// on or off, so the route inventory test can tell a gated route from one that
// was forgotten. Operation metadata is not published in the OpenAPI document.
type featureGates struct {
	api      huma.API
	features config.FeaturesConfig
	threads  commentThreadKinds
}

func newFeatureGates(rc RouteContext) featureGates {
	g := featureGates{api: rc.API, features: rc.Cfg.Features}
	// A nil container field must stay a nil interface, not a typed nil.
	if rc.SC.Comment != nil {
		g.threads = rc.SC.Comment
	}
	return g
}

const (
	hiddenFeatureMetadataKey = "hiddenFeature"

	hiddenFeatureDiscussions   = "discussions"
	hiddenFeatureFieldNotes    = "field_notes"
	hiddenFeatureCommentThread = "comment_thread"
)

// discussions gates an operation that belongs to the discussion feature only.
func (g featureGates) discussions() func(*huma.Operation) {
	return g.gateWholeFeature(hiddenFeatureDiscussions, g.features.Discussions)
}

// fieldNotes gates an operation that belongs to the field-note feature only.
func (g featureGates) fieldNotes() func(*huma.Operation) {
	return g.gateWholeFeature(hiddenFeatureFieldNotes, g.features.FieldNotes)
}

// gateWholeFeature refuses every request to the operation while enabled is
// false.
func (g featureGates) gateWholeFeature(feature string, enabled bool) func(*huma.Operation) {
	return func(op *huma.Operation) {
		markHiddenFeature(op, feature)
		if !enabled {
			op.Middlewares = append(op.Middlewares, g.refuseAll)
		}
	}
}

func (g featureGates) refuseAll(ctx huma.Context, _ func(huma.Context)) {
	g.refuse(ctx, featureOffMessage)
}

func markHiddenFeature(op *huma.Operation, feature string) {
	if op.Metadata == nil {
		op.Metadata = map[string]any{}
	}
	op.Metadata[hiddenFeatureMetadataKey] = feature
}

// featureOffMessage is the 404 detail of a route whose whole feature is off.
const featureOffMessage = "Not found"

// commentThread gates an operation addressed by a comment id, which can name a
// discussion comment or a field note (or a reply under either). With both
// switches off it is refused outright. With exactly one on, the comment's
// thread decides: a comment of the hidden feature gets notFoundDetail(id),
// which must be the detail the route's handler gives a comment id nobody has
// used. An id the gate cannot parse or cannot find goes on to the handler,
// which answers it as it always has.
//
// Known limit of the one-switch state: the gate answers before Huma validates
// the body and before the handler's own checks, so a malformed write to a
// hidden comment gets 404 where a missing comment gets 400 or 422. That tells
// an id of the hidden feature apart from an unused one (never its content).
// Closing it means refusing inside the handlers' comment loads instead.
func (g featureGates) commentThread(idParam string, notFoundDetail func(commentID uint64) string) func(*huma.Operation) {
	discussions, fieldNotes := g.features.Discussions, g.features.FieldNotes
	return func(op *huma.Operation) {
		markHiddenFeature(op, hiddenFeatureCommentThread)
		switch {
		case discussions && fieldNotes:
			return
		case !discussions && !fieldNotes:
			op.Middlewares = append(op.Middlewares, g.refuseAll)
			return
		}
		op.Middlewares = append(op.Middlewares, func(ctx huma.Context, next func(huma.Context)) {
			commentID, err := strconv.ParseUint(ctx.Param(idParam), 10, 32)
			if err != nil || g.threads == nil {
				next(ctx)
				return
			}
			kind, found, err := g.threads.ThreadKind(uint(commentID))
			if err != nil {
				logger.FromContext(ctx.Context()).Error("feature_gate_thread_kind_failed",
					"comment_id", commentID, "error", err.Error())
				_ = huma.WriteErr(g.api, ctx, http.StatusInternalServerError, "Failed to fetch comment")
				return
			}
			threadEnabled := discussions
			if kind == engagementm.CommentKindFieldNote {
				threadEnabled = fieldNotes
			}
			if found && !threadEnabled {
				g.refuse(ctx, notFoundDetail(commentID))
				return
			}
			next(ctx)
		})
	}
}

func (g featureGates) refuse(ctx huma.Context, detail string) {
	_ = huma.WriteErr(g.api, ctx, http.StatusNotFound, detail)
}

// commentNotFoundDetail is what the comment handlers answer for a missing id
// (shared.MapCommentError of ErrCommentNotFound).
func commentNotFoundDetail(uint64) string {
	return apperrors.ErrCommentNotFound().Message
}

// commentThreadNotFoundDetail is what the thread route answers for a missing
// root (shared.MapCommentError of ErrCommentThreadRootNotFound).
func commentThreadNotFoundDetail(uint64) string {
	return apperrors.ErrCommentThreadRootNotFound().Message
}

// commentReportNotFoundDetail is what the comment report route answers for a
// missing id (shared.MapEntityReportError of ErrEntityReportEntityNotFound).
func commentReportNotFoundDetail(commentID uint64) string {
	return apperrors.ErrEntityReportEntityNotFound("comment", uint(commentID)).Message
}
