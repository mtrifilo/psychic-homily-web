package system

import (
	"context"

	"psychic-homily-backend/internal/api/middleware"
	"psychic-homily-backend/internal/services/visitoractions"
)

// VisitorActionsRoute is the path CountVisitorActionHandler is registered on.
const VisitorActionsRoute = "/visitor-actions"

// VisitorActionHandler counts what visitors do on the site.
type VisitorActionHandler struct {
	recorder *visitoractions.Recorder
}

// NewVisitorActionHandler creates the handler over recorder.
func NewVisitorActionHandler(recorder *visitoractions.Recorder) *VisitorActionHandler {
	return &VisitorActionHandler{recorder: recorder}
}

// CountVisitorActionRequest names one action. Both enums are the lists
// visitor_action_counts accepts, and a value outside them is refused before
// the handler runs. There is no body, so none is ever read: a browser sends
// the bare POST with navigator.sendBeacon and needs no CORS preflight for it.
type CountVisitorActionRequest struct {
	Action string `query:"action" required:"true" enum:"ticket_click,music_play,share,calendar_add,listen_link_click" doc:"What the visitor did"`
	Page   string `query:"page" required:"true" enum:"show,artist,venue,release,scene,home,other,unknown" doc:"The kind of page they did it on"`
}

// CountVisitorActionHandler answers POST /visitor-actions with no content,
// whether or not the action was counted. Signed in or not is the session this
// request was resolved to, never something the caller says, and an admin's
// actions are not counted.
func (h *VisitorActionHandler) CountVisitorActionHandler(ctx context.Context, req *CountVisitorActionRequest) (*struct{}, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil || !user.IsAdmin {
		h.recorder.Count(visitoractions.Action(req.Action), visitoractions.Page(req.Page), user != nil)
	}
	return nil, nil
}
