package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"psychic-homily-backend/internal/api/handlers/shared"
	"psychic-homily-backend/internal/api/middleware"
	autherrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/logger"
	authm "psychic-homily-backend/internal/models/auth"
	engagementm "psychic-homily-backend/internal/models/engagement"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/engagement"
)

// UserPreferencesHandler handles user preferences endpoints
type UserPreferencesHandler struct {
	userService contracts.UserServiceInterface
	jwtSecret   string
}

// NewUserPreferencesHandler creates a new user preferences handler
func NewUserPreferencesHandler(userService contracts.UserServiceInterface, jwtSecret string) *UserPreferencesHandler {
	return &UserPreferencesHandler{
		userService: userService,
		jwtSecret:   jwtSecret,
	}
}

// SetFavoriteCitiesRequest represents the request to update favorite cities
type SetFavoriteCitiesRequest struct {
	Body struct {
		Cities []authm.FavoriteCity `json:"cities" doc:"List of favorite cities (max 20)"`
	}
}

// SetFavoriteCitiesResponse represents the response after updating favorite cities
type SetFavoriteCitiesResponse struct {
	Body struct {
		Success bool                 `json:"success"`
		Message string               `json:"message"`
		Cities  []authm.FavoriteCity `json:"cities"`
	}
}

// SetFavoriteCitiesHandler handles PUT /auth/preferences/favorite-cities
func (h *UserPreferencesHandler) SetFavoriteCitiesHandler(ctx context.Context, req *SetFavoriteCitiesRequest) (*SetFavoriteCitiesResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	cities := req.Body.Cities
	if cities == nil {
		cities = []authm.FavoriteCity{}
	}

	if err := h.userService.SetFavoriteCities(user.ID, cities); err != nil {
		logger.FromContext(ctx).Error("set_favorite_cities_failed",
			"error", err.Error(),
			"user_id", user.ID,
			"request_id", requestID,
		)
		return nil, huma.Error422UnprocessableEntity(
			fmt.Sprintf("Failed to save favorite cities: %s", err.Error()),
		)
	}

	logger.FromContext(ctx).Info("set_favorite_cities_success",
		"user_id", user.ID,
		"count", len(cities),
	)

	return &SetFavoriteCitiesResponse{
		Body: struct {
			Success bool                 `json:"success"`
			Message string               `json:"message"`
			Cities  []authm.FavoriteCity `json:"cities"`
		}{
			Success: true,
			Message: "Favorite cities updated",
			Cities:  cities,
		},
	}, nil
}

// ===========================================================================
// PSY-1423: chart window + scene defaults
// ===========================================================================

// SetChartDefaultsRequest updates the user's /charts landing defaults.
// Pass defaults:null (or omit window) to clear.
type SetChartDefaultsRequest struct {
	Body struct {
		Defaults *authm.ChartDefaults `json:"defaults" required:"false" doc:"Chart defaults to save; null clears saved defaults"`
	}
}

// SetChartDefaultsResponse reports the resulting preference state.
type SetChartDefaultsResponse struct {
	Body struct {
		Success  bool                 `json:"success"`
		Message  string               `json:"message"`
		Defaults *authm.ChartDefaults `json:"defaults"`
	}
}

// SetChartDefaultsHandler handles PUT /auth/preferences/chart-defaults.
func (h *UserPreferencesHandler) SetChartDefaultsHandler(ctx context.Context, req *SetChartDefaultsRequest) (*SetChartDefaultsResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	defaults := req.Body.Defaults
	if err := h.userService.SetChartDefaults(user.ID, defaults); err != nil {
		logger.FromContext(ctx).Error("set_chart_defaults_failed",
			"error", err.Error(),
			"user_id", user.ID,
			"request_id", requestID,
		)
		return nil, huma.Error422UnprocessableEntity(
			fmt.Sprintf("Failed to save chart defaults: %s", err.Error()),
		)
	}

	logger.FromContext(ctx).Info("set_chart_defaults_success",
		"user_id", user.ID,
		"cleared", defaults == nil,
	)

	return &SetChartDefaultsResponse{
		Body: struct {
			Success  bool                 `json:"success"`
			Message  string               `json:"message"`
			Defaults *authm.ChartDefaults `json:"defaults"`
		}{
			Success:  true,
			Message:  "Chart defaults updated",
			Defaults: defaults,
		},
	}, nil
}

// ===========================================================================
// Signed-in home layout
// ===========================================================================

// SetHomeLayoutRequest carries the WHOLE layout document; the write replaces
// whatever is stored. The body is the document itself rather than a wrapper so
// the request, the response field and the profile payload all describe the
// same shape.
type SetHomeLayoutRequest struct {
	Body authm.HomeLayout
}

// ClearHomeLayoutRequest takes nothing: the endpoint resets the session user's
// own layout, and the user comes from the session.
type ClearHomeLayoutRequest struct{}

// HomeLayoutResponse reports the resulting layout. An ABSENT home_layout is
// the shipped default, the state DELETE restores.
//
// omitempty, so the generated contract says `home_layout?: HomeLayout` and a
// client must check before dereferencing. Without it huma publishes a
// pointer-to-struct field as a required, non-nullable $ref, which would be a
// lie on every successful DELETE. `nullable:"true"` is NOT the fix here: huma
// panics at registration for a $ref field, so it would fail the server at boot
// rather than at codegen.
type HomeLayoutResponse struct {
	Body struct {
		Success bool              `json:"success"`
		Message string            `json:"message"`
		Layout  *authm.HomeLayout `json:"home_layout,omitempty"`
	}
}

// SetHomeLayoutHandler handles PUT /auth/preferences/home-layout.
func (h *UserPreferencesHandler) SetHomeLayoutHandler(ctx context.Context, req *SetHomeLayoutRequest) (*HomeLayoutResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	layout := req.Body
	stored, err := h.userService.SetHomeLayout(user.ID, &layout)
	// A nil document with a nil error is a broken implementation, not a state
	// this endpoint can report: an absent home_layout is the RESET signal, so
	// rendering it here would tell a user who just saved an arrangement that it
	// was discarded. Same guard, for the same reason, as alertPreferencesResponse.
	if err == nil && stored == nil {
		err = fmt.Errorf("home layout resolved to nothing")
	}
	if err != nil {
		// A rejected document is the client's mistake and its text names the
		// broken rule, so it is safe (and useful) to echo. Any other failure is
		// ours: it gets a 5xx and its detail stays in the log.
		if errors.Is(err, authm.ErrInvalidHomeLayout) {
			logger.FromContext(ctx).Warn("set_home_layout_rejected",
				"error", err.Error(),
				"user_id", user.ID,
				"request_id", requestID,
			)
			return nil, huma.Error422UnprocessableEntity(err.Error())
		}
		logger.FromContext(ctx).Error("set_home_layout_failed",
			"error", err.Error(),
			"user_id", user.ID,
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError("Failed to save home layout")
	}

	logger.FromContext(ctx).Info("set_home_layout_success",
		"user_id", user.ID,
		"sections", len(layout.Sections),
	)

	return newHomeLayoutResponse("Home layout updated", stored), nil
}

// ClearHomeLayoutHandler handles DELETE /auth/preferences/home-layout.
func (h *UserPreferencesHandler) ClearHomeLayoutHandler(ctx context.Context, _ *ClearHomeLayoutRequest) (*HomeLayoutResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	if err := h.userService.ClearHomeLayout(user.ID); err != nil {
		logger.FromContext(ctx).Error("clear_home_layout_failed",
			"error", err.Error(),
			"user_id", user.ID,
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError("Failed to reset home layout")
	}

	logger.FromContext(ctx).Info("clear_home_layout_success",
		"user_id", user.ID,
	)

	return newHomeLayoutResponse("Home layout reset", nil), nil
}

// newHomeLayoutResponse builds the shared body so PUT and DELETE cannot drift
// in what they report.
func newHomeLayoutResponse(message string, layout *authm.HomeLayout) *HomeLayoutResponse {
	resp := &HomeLayoutResponse{}
	resp.Body.Success = true
	resp.Body.Message = message
	resp.Body.Layout = layout
	return resp
}

// ===========================================================================
// Nav shortcuts
// ===========================================================================

// SetNavShortcutsRequest carries the WHOLE document; the write replaces
// whatever is stored. The body is the document itself rather than a wrapper so
// the request, the response field and the profile payload all describe the
// same shape.
type SetNavShortcutsRequest struct {
	Body authm.NavShortcuts
}

// ClearNavShortcutsRequest takes nothing: the endpoint resets the session
// user's own shortcuts, and the user comes from the session.
type ClearNavShortcutsRequest struct{}

// NavShortcutsResponse reports the resulting document. An ABSENT nav_shortcuts
// is both bars at their shipped defaults, the state DELETE restores.
//
// omitempty for the same reason as HomeLayoutResponse.
type NavShortcutsResponse struct {
	Body struct {
		Success   bool                `json:"success"`
		Message   string              `json:"message"`
		Shortcuts *authm.NavShortcuts `json:"nav_shortcuts,omitempty"`
	}
}

// SetNavShortcutsHandler handles PUT /auth/preferences/nav-shortcuts.
func (h *UserPreferencesHandler) SetNavShortcutsHandler(ctx context.Context, req *SetNavShortcutsRequest) (*NavShortcutsResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	shortcuts := req.Body
	stored, err := h.userService.SetNavShortcuts(user.ID, &shortcuts)
	// A nil document with a nil error is a broken implementation, not a state
	// this endpoint can report: an absent nav_shortcuts is the RESET signal, so
	// rendering it here would tell a person who just saved their bars that the
	// choice was discarded.
	if err == nil && stored == nil {
		err = fmt.Errorf("nav shortcuts resolved to nothing")
	}
	if err != nil {
		// A rejected document is the client's mistake and its text names the
		// broken rule, so it is safe (and useful) to echo. Any other failure is
		// ours: it gets a 5xx and its detail stays in the log.
		if errors.Is(err, authm.ErrInvalidNavShortcuts) {
			logger.FromContext(ctx).Warn("set_nav_shortcuts_rejected",
				"error", err.Error(),
				"user_id", user.ID,
				"request_id", requestID,
			)
			return nil, huma.Error422UnprocessableEntity(err.Error())
		}
		logger.FromContext(ctx).Error("set_nav_shortcuts_failed",
			"error", err.Error(),
			"user_id", user.ID,
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError("Failed to save nav shortcuts")
	}

	logger.FromContext(ctx).Info("set_nav_shortcuts_success",
		"user_id", user.ID,
		"bottom_bar_set", shortcuts.BottomBar != nil,
		"top_bar_set", shortcuts.TopBar != nil,
	)

	return newNavShortcutsResponse("Nav shortcuts updated", stored), nil
}

// ClearNavShortcutsHandler handles DELETE /auth/preferences/nav-shortcuts.
func (h *UserPreferencesHandler) ClearNavShortcutsHandler(ctx context.Context, _ *ClearNavShortcutsRequest) (*NavShortcutsResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	if err := h.userService.ClearNavShortcuts(user.ID); err != nil {
		logger.FromContext(ctx).Error("clear_nav_shortcuts_failed",
			"error", err.Error(),
			"user_id", user.ID,
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError("Failed to reset nav shortcuts")
	}

	logger.FromContext(ctx).Info("clear_nav_shortcuts_success",
		"user_id", user.ID,
	)

	return newNavShortcutsResponse("Nav shortcuts reset", nil), nil
}

// newNavShortcutsResponse builds the shared body so PUT and DELETE cannot
// drift in what they report.
func newNavShortcutsResponse(message string, shortcuts *authm.NavShortcuts) *NavShortcutsResponse {
	resp := &NavShortcutsResponse{}
	resp.Body.Success = true
	resp.Body.Message = message
	resp.Body.Shortcuts = shortcuts
	return resp
}

// ===========================================================================
// One-time first-save hint
// ===========================================================================

// DismissFirstSaveHintRequest takes nothing: the stamp is one-way, on
// the session user's own preferences.
type DismissFirstSaveHintRequest struct{}

// DismissFirstSaveHintResponse reports the STORED time, which on a repeat call
// is the first stamp rather than this request's clock.
type DismissFirstSaveHintResponse struct {
	Body struct {
		Success     bool      `json:"success"`
		DismissedAt time.Time `json:"first_save_hint_dismissed_at" doc:"When the first-save hint was first shown"`
	}
}

// DismissFirstSaveHintHandler handles PUT /auth/preferences/first-save-hint.
func (h *UserPreferencesHandler) DismissFirstSaveHintHandler(ctx context.Context, _ *DismissFirstSaveHintRequest) (*DismissFirstSaveHintResponse, error) {
	requestID := logger.GetRequestID(ctx)

	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	dismissedAt, err := h.userService.DismissFirstSaveHint(user.ID)
	if err != nil {
		logger.FromContext(ctx).Error("dismiss_first_save_hint_failed",
			"error", err.Error(),
			"user_id", user.ID,
			"request_id", requestID,
		)
		return nil, huma.Error500InternalServerError("Failed to record the first-save hint")
	}

	logger.FromContext(ctx).Info("dismiss_first_save_hint_success",
		"user_id", user.ID,
	)

	resp := &DismissFirstSaveHintResponse{}
	resp.Body.Success = true
	resp.Body.DismissedAt = dismissedAt
	return resp, nil
}

// ===========================================================================
// Signed-in home nameplate motion
// ===========================================================================

// SetNameplatePreferencesRequest is a partial write: each field is an optional
// pointer so one switch can change without the caller sending the other. The
// field names match the profile payload's preferences so the client reads and
// writes one vocabulary.
type SetNameplatePreferencesRequest struct {
	Body struct {
		NameplateMotion      *bool `json:"nameplate_motion,omitempty" required:"false" doc:"The signed-in home nameplate animates by itself"`
		NameplatePauseButton *bool `json:"nameplate_pause_button,omitempty" required:"false" doc:"The pause button shows beside the signed-in home nameplate"`
	}
}

// SetNameplatePreferencesResponse reports both preferences as STORED, so a
// write of one also tells the client the current value of the other.
type SetNameplatePreferencesResponse struct {
	Body struct {
		Success              bool `json:"success"`
		NameplateMotion      bool `json:"nameplate_motion" doc:"The signed-in home nameplate animates by itself"`
		NameplatePauseButton bool `json:"nameplate_pause_button" doc:"The pause button shows beside the signed-in home nameplate"`
	}
}

// SetNameplatePreferencesHandler handles PATCH /auth/preferences/nameplate.
func (h *UserPreferencesHandler) SetNameplatePreferencesHandler(ctx context.Context, req *SetNameplatePreferencesRequest) (*SetNameplatePreferencesResponse, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	update := authm.NameplatePreferencesUpdate{
		Motion:      req.Body.NameplateMotion,
		PauseButton: req.Body.NameplatePauseButton,
	}
	// A body that names neither preference is rejected rather than accepted as
	// a no-op, so a client that mis-serialised its body finds out. Same 422 as
	// the other partial preference writes.
	if update.SetsNothing() {
		return nil, huma.Error422UnprocessableEntity("No nameplate preferences provided")
	}

	stored, err := h.userService.SetNameplatePreferences(user.ID, update)
	if err != nil {
		logger.FromContext(ctx).Error("set_nameplate_preferences_failed",
			"error", err.Error(),
			"user_id", user.ID,
			"request_id", logger.GetRequestID(ctx),
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to update nameplate preferences (request_id: %s)", logger.GetRequestID(ctx)),
		)
	}

	logger.FromContext(ctx).Info("set_nameplate_preferences_success",
		"user_id", user.ID,
		"nameplate_motion", stored.Motion,
		"nameplate_pause_button", stored.PauseButton,
	)

	resp := &SetNameplatePreferencesResponse{}
	resp.Body.Success = true
	resp.Body.NameplateMotion = stored.Motion
	resp.Body.NameplatePauseButton = stored.PauseButton
	return resp, nil
}

// SetShowRemindersRequest represents the request to toggle show reminders
type SetShowRemindersRequest struct {
	Body struct {
		Enabled bool `json:"enabled" doc:"Enable or disable show reminders"`
	}
}

// SetShowRemindersResponse represents the response after toggling show reminders
type SetShowRemindersResponse struct {
	Body struct {
		Success       bool `json:"success"`
		ShowReminders bool `json:"show_reminders"`
	}
}

// SetShowRemindersHandler handles PATCH /auth/preferences/show-reminders
func (h *UserPreferencesHandler) SetShowRemindersHandler(ctx context.Context, req *SetShowRemindersRequest) (*SetShowRemindersResponse, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	if err := h.userService.SetShowReminders(user.ID, req.Body.Enabled); err != nil {
		logger.FromContext(ctx).Error("set_show_reminders_failed",
			"error", err.Error(),
			"user_id", user.ID,
		)
		return nil, huma.Error422UnprocessableEntity(
			fmt.Sprintf("Failed to update show reminders: %s", err.Error()),
		)
	}

	logger.FromContext(ctx).Info("set_show_reminders_success",
		"user_id", user.ID,
		"enabled", req.Body.Enabled,
	)

	return &SetShowRemindersResponse{
		Body: struct {
			Success       bool `json:"success"`
			ShowReminders bool `json:"show_reminders"`
		}{
			Success:       true,
			ShowReminders: req.Body.Enabled,
		},
	}, nil
}

// UnsubscribeShowRemindersRequest represents the unsubscribe request (public, no auth)
type UnsubscribeShowRemindersRequest struct {
	Body struct {
		UID uint   `json:"uid" doc:"User ID"`
		Sig string `json:"sig" doc:"HMAC signature"`
	}
}

// UnsubscribeShowRemindersResponse represents the unsubscribe response
type UnsubscribeShowRemindersResponse struct {
	Body struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
}

// UnsubscribeShowRemindersHandler handles POST /auth/unsubscribe/show-reminders (public, no auth)
func (h *UserPreferencesHandler) UnsubscribeShowRemindersHandler(ctx context.Context, req *UnsubscribeShowRemindersRequest) (*UnsubscribeShowRemindersResponse, error) {
	if !engagement.VerifyScopedUnsubscribeSignature(req.Body.UID, engagement.UnsubscribeScopeShowReminders, req.Body.Sig, h.jwtSecret) {
		return nil, huma.Error403Forbidden("Invalid unsubscribe link")
	}

	if err := h.userService.SetShowReminders(req.Body.UID, false); err != nil {
		logger.FromContext(ctx).Error("unsubscribe_show_reminders_failed",
			"error", err.Error(),
			"user_id", req.Body.UID,
		)
		return nil, huma.Error500InternalServerError("Failed to unsubscribe")
	}

	logger.FromContext(ctx).Info("unsubscribe_show_reminders_success",
		"user_id", req.Body.UID,
	)

	return &UnsubscribeShowRemindersResponse{
		Body: struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
		}{
			Success: true,
			Message: "Show reminders disabled",
		},
	}, nil
}

// ===========================================================================
// PSY-296: default reply permission
// ===========================================================================

// SetDefaultReplyPermissionRequest updates the user's default reply permission.
type SetDefaultReplyPermissionRequest struct {
	Body struct {
		Permission string `json:"permission" doc:"Default reply permission: anyone, followers, or author_only" example:"anyone"`
	}
}

// SetDefaultReplyPermissionResponse returns the new default value.
type SetDefaultReplyPermissionResponse struct {
	Body struct {
		Success                bool   `json:"success"`
		DefaultReplyPermission string `json:"default_reply_permission"`
	}
}

// SetDefaultReplyPermissionHandler handles PATCH /auth/preferences/default-reply-permission.
//
// Validation contract is unified with PUT /comments/{id}/reply-permission
// (PSY-621): missing/empty -> 400 "reply_permission is required";
// unrecognized -> 400 with `shared.InvalidReplyPermissionMessage`. The
// service-layer enum check stays as defence-in-depth and surfaces as 400
// for the same reason.
func (h *UserPreferencesHandler) SetDefaultReplyPermissionHandler(ctx context.Context, req *SetDefaultReplyPermissionRequest) (*SetDefaultReplyPermissionResponse, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	// Two-step validation distinguishes "field absent / blank" from
	// "field present with bad value" so the 400 detail isn't misleading.
	perm := strings.TrimSpace(req.Body.Permission)
	if perm == "" {
		return nil, huma.Error400BadRequest("reply_permission is required")
	}
	if !engagementm.IsValidReplyPermission(perm) {
		return nil, huma.Error400BadRequest(shared.InvalidReplyPermissionMessage)
	}

	if err := h.userService.SetDefaultReplyPermission(user.ID, perm); err != nil {
		logger.FromContext(ctx).Error("set_default_reply_permission_failed",
			"error", err.Error(),
			"user_id", user.ID,
		)
		// Defence-in-depth: the handler already rejects unrecognized values
		// above, but the service-layer enum check surfaces a typed
		// CodeInvalidReplyPermission for the same 400 if it is ever reached.
		var authErr *autherrors.AuthError
		if errors.As(err, &authErr) && authErr.Code == autherrors.CodeInvalidReplyPermission {
			return nil, huma.Error400BadRequest(shared.InvalidReplyPermissionMessage)
		}
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to update default reply permission (request_id: %s)", logger.GetRequestID(ctx)),
		)
	}

	logger.FromContext(ctx).Info("set_default_reply_permission_success",
		"user_id", user.ID,
		"permission", perm,
	)

	return &SetDefaultReplyPermissionResponse{
		Body: struct {
			Success                bool   `json:"success"`
			DefaultReplyPermission string `json:"default_reply_permission"`
		}{
			Success:                true,
			DefaultReplyPermission: perm,
		},
	}, nil
}

// ──────────────────────────────────────────────
// PSY-289: comment + mention notification preferences
// ──────────────────────────────────────────────

// SetCommentNotificationsRequest toggles the two PSY-289 email preferences.
// Both fields are pointers so a caller can update one without touching the
// other; Huma's default-required rule applies to non-nil fields only when
// explicitly marked optional — these use `required:"false"` to opt out.
type SetCommentNotificationsRequest struct {
	Body struct {
		NotifyOnCommentSubscription *bool `json:"notify_on_comment_subscription,omitempty" required:"false" doc:"Receive emails when new comments appear on entities you're subscribed to"`
		NotifyOnMention             *bool `json:"notify_on_mention,omitempty" required:"false" doc:"Receive emails when someone @mentions you in a comment"`
	}
}

// SetCommentNotificationsResponse reports the resulting preference state.
type SetCommentNotificationsResponse struct {
	Body struct {
		Success                     bool `json:"success"`
		NotifyOnCommentSubscription bool `json:"notify_on_comment_subscription"`
		NotifyOnMention             bool `json:"notify_on_mention"`
	}
}

// SetCommentNotificationsHandler handles PATCH /auth/preferences/comment-notifications.
// Sends one update per non-nil field, then reloads the current state.
func (h *UserPreferencesHandler) SetCommentNotificationsHandler(ctx context.Context, req *SetCommentNotificationsRequest) (*SetCommentNotificationsResponse, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	if req.Body.NotifyOnCommentSubscription == nil && req.Body.NotifyOnMention == nil {
		return nil, huma.Error422UnprocessableEntity("No preferences provided")
	}

	if req.Body.NotifyOnCommentSubscription != nil {
		if err := h.userService.SetNotifyOnCommentSubscription(user.ID, *req.Body.NotifyOnCommentSubscription); err != nil {
			logger.FromContext(ctx).Error("set_notify_on_comment_subscription_failed",
				"error", err.Error(),
				"user_id", user.ID,
			)
			return nil, huma.Error500InternalServerError(
				fmt.Sprintf("Failed to update preference: %s", err.Error()),
			)
		}
	}
	if req.Body.NotifyOnMention != nil {
		if err := h.userService.SetNotifyOnMention(user.ID, *req.Body.NotifyOnMention); err != nil {
			logger.FromContext(ctx).Error("set_notify_on_mention_failed",
				"error", err.Error(),
				"user_id", user.ID,
			)
			return nil, huma.Error500InternalServerError(
				fmt.Sprintf("Failed to update preference: %s", err.Error()),
			)
		}
	}

	// Reload current state from DB (authoritative).
	refreshed, err := h.userService.GetUserByID(user.ID)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to reload user")
	}
	resp := &SetCommentNotificationsResponse{}
	resp.Body.Success = true
	if refreshed.Preferences != nil {
		resp.Body.NotifyOnCommentSubscription = refreshed.Preferences.NotifyOnCommentSubscription
		resp.Body.NotifyOnMention = refreshed.Preferences.NotifyOnMention
	} else {
		// No prefs row — return the defaults we requested.
		resp.Body.NotifyOnCommentSubscription = shared.DerefOr(req.Body.NotifyOnCommentSubscription, true)
		resp.Body.NotifyOnMention = shared.DerefOr(req.Body.NotifyOnMention, true)
	}
	return resp, nil
}

// UnsubscribeCommentSubscriptionRequest is the public one-click unsubscribe
// payload sent from the email "Unsubscribe" link. All fields required.
type UnsubscribeCommentSubscriptionRequest struct {
	Body struct {
		UID        uint   `json:"uid" doc:"User ID"`
		EntityType string `json:"entity_type" doc:"Entity type the user was subscribed to"`
		EntityID   uint   `json:"entity_id" doc:"Entity ID the user was subscribed to"`
		Sig        string `json:"sig" doc:"HMAC signature"`
	}
}

// UnsubscribeCommentSubscriptionResponse is the confirmation shape.
type UnsubscribeCommentSubscriptionResponse struct {
	Body struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
}

// UnsubscribeCommentSubscriptionHandler handles POST /unsubscribe/comment-subscription.
// Verifies HMAC then flips the user's notify_on_comment_subscription preference
// to false. Public endpoint — no auth required.
//
// Note: the unsubscribe is account-wide (flips the preference flag), not
// per-entity. That matches the ticket ("flip the relevant preference off")
// and What.cd behavior. We still bind the signature to (user, entity_type,
// entity_id) so a link leaked from one email can't be mutated to target
// other users or resources.
func (h *UserPreferencesHandler) UnsubscribeCommentSubscriptionHandler(ctx context.Context, req *UnsubscribeCommentSubscriptionRequest) (*UnsubscribeCommentSubscriptionResponse, error) {
	if !engagement.VerifyCommentSubscriptionUnsubscribeSignature(
		req.Body.UID, req.Body.EntityType, req.Body.EntityID, req.Body.Sig, h.jwtSecret,
	) {
		return nil, huma.Error403Forbidden("Invalid unsubscribe link")
	}

	if err := h.userService.SetNotifyOnCommentSubscription(req.Body.UID, false); err != nil {
		logger.FromContext(ctx).Error("unsubscribe_comment_subscription_failed",
			"error", err.Error(),
			"user_id", req.Body.UID,
		)
		return nil, huma.Error500InternalServerError("Failed to unsubscribe")
	}

	logger.FromContext(ctx).Info("unsubscribe_comment_subscription_success",
		"user_id", req.Body.UID,
	)

	return &UnsubscribeCommentSubscriptionResponse{
		Body: struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
		}{
			Success: true,
			Message: "Comment notifications disabled",
		},
	}, nil
}

// UnsubscribeMentionRequest is the public one-click unsubscribe payload for
// mention emails.
type UnsubscribeMentionRequest struct {
	Body struct {
		UID uint   `json:"uid" doc:"User ID"`
		Sig string `json:"sig" doc:"HMAC signature"`
	}
}

// UnsubscribeMentionResponse is the confirmation shape.
type UnsubscribeMentionResponse struct {
	Body struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
}

// UnsubscribeMentionHandler handles POST /unsubscribe/mention. Flips the
// user's notify_on_mention preference to false. Public — HMAC-signed.
func (h *UserPreferencesHandler) UnsubscribeMentionHandler(ctx context.Context, req *UnsubscribeMentionRequest) (*UnsubscribeMentionResponse, error) {
	if !engagement.VerifyScopedUnsubscribeSignature(req.Body.UID, engagement.UnsubscribeScopeMention, req.Body.Sig, h.jwtSecret) {
		return nil, huma.Error403Forbidden("Invalid unsubscribe link")
	}

	if err := h.userService.SetNotifyOnMention(req.Body.UID, false); err != nil {
		logger.FromContext(ctx).Error("unsubscribe_mention_failed",
			"error", err.Error(),
			"user_id", req.Body.UID,
		)
		return nil, huma.Error500InternalServerError("Failed to unsubscribe")
	}

	logger.FromContext(ctx).Info("unsubscribe_mention_success",
		"user_id", req.Body.UID,
	)

	return &UnsubscribeMentionResponse{
		Body: struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
		}{
			Success: true,
			Message: "Mention notifications disabled",
		},
	}, nil
}

// ──────────────────────────────────────────────
// PSY-350: collection digest preference (weekly cadence; opt-IN by default)
// ──────────────────────────────────────────────

// SetCollectionDigestRequest toggles the collection digest preference.
type SetCollectionDigestRequest struct {
	Body struct {
		Enabled bool `json:"enabled" doc:"Enable or disable the weekly collection-subscription digest email"`
	}
}

// SetCollectionDigestResponse reports the resulting preference state.
type SetCollectionDigestResponse struct {
	Body struct {
		Success                  bool `json:"success"`
		NotifyOnCollectionDigest bool `json:"notify_on_collection_digest"`
	}
}

// SetCollectionDigestHandler handles PATCH /auth/preferences/collection-digest.
func (h *UserPreferencesHandler) SetCollectionDigestHandler(ctx context.Context, req *SetCollectionDigestRequest) (*SetCollectionDigestResponse, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	if err := h.userService.SetNotifyOnCollectionDigest(user.ID, req.Body.Enabled); err != nil {
		logger.FromContext(ctx).Error("set_notify_on_collection_digest_failed",
			"error", err.Error(),
			"user_id", user.ID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to update preference: %s", err.Error()),
		)
	}

	logger.FromContext(ctx).Info("set_notify_on_collection_digest_success",
		"user_id", user.ID,
		"enabled", req.Body.Enabled,
	)

	resp := &SetCollectionDigestResponse{}
	resp.Body.Success = true
	resp.Body.NotifyOnCollectionDigest = req.Body.Enabled
	return resp, nil
}

// ──────────────────────────────────────────────
// PSY-1342: weekly scene digest preference (weekly cadence; opt-IN by default)
// ──────────────────────────────────────────────

// SetSceneDigestRequest toggles the weekly scene digest preference.
type SetSceneDigestRequest struct {
	Body struct {
		Enabled bool `json:"enabled" doc:"Enable or disable the weekly followed-scenes digest email"`
	}
}

// SetSceneDigestResponse reports the resulting preference state.
type SetSceneDigestResponse struct {
	Body struct {
		Success             bool `json:"success"`
		NotifyOnSceneDigest bool `json:"notify_on_scene_digest"`
	}
}

// SetSceneDigestHandler handles PATCH /auth/preferences/scene-digest.
func (h *UserPreferencesHandler) SetSceneDigestHandler(ctx context.Context, req *SetSceneDigestRequest) (*SetSceneDigestResponse, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	if err := h.userService.SetNotifyOnSceneDigest(user.ID, req.Body.Enabled); err != nil {
		logger.FromContext(ctx).Error("set_notify_on_scene_digest_failed",
			"error", err.Error(),
			"user_id", user.ID,
		)
		return nil, huma.Error500InternalServerError(
			fmt.Sprintf("Failed to update preference: %s", err.Error()),
		)
	}

	logger.FromContext(ctx).Info("set_notify_on_scene_digest_success",
		"user_id", user.ID,
		"enabled", req.Body.Enabled,
	)

	resp := &SetSceneDigestResponse{}
	resp.Body.Success = true
	resp.Body.NotifyOnSceneDigest = req.Body.Enabled
	return resp, nil
}

// PSY-350: collection digest unsubscribe handler is registered as a chi
// route (not Huma) so the same path can serve:
//   - GET (manual link click from the email body): renders an HTML
//     confirmation page so the user has visible feedback that the
//     unsubscribe succeeded (and a path back to settings to re-enable).
//   - POST (RFC 8058 / RFC 2369 one-click from Gmail/Yahoo's bulk-sender
//     unsubscribe button): returns 200 with a small JSON body.
// See UnsubscribeCollectionDigestPageHandler in this package and the
// route registration in routes.go.

// ──────────────────────────────────────────────
// Tier-change + edit-review notification preferences (opt-OUT)
// ──────────────────────────────────────────────

// SetTierEditNotificationsRequest toggles the two notification preferences.
// Both fields are pointers so a caller can update one without touching the
// other (same shape as SetCommentNotificationsRequest).
type SetTierEditNotificationsRequest struct {
	Body struct {
		NotifyOnTierNotifications *bool `json:"notify_on_tier_notifications,omitempty" required:"false" doc:"Receive emails when your contributor tier changes"`
		NotifyOnEditNotifications *bool `json:"notify_on_edit_notifications,omitempty" required:"false" doc:"Receive emails when your submitted edits are approved or rejected"`
	}
}

// SetTierEditNotificationsResponse reports the resulting preference state.
type SetTierEditNotificationsResponse struct {
	Body struct {
		Success                   bool `json:"success"`
		NotifyOnTierNotifications bool `json:"notify_on_tier_notifications"`
		NotifyOnEditNotifications bool `json:"notify_on_edit_notifications"`
	}
}

// SetTierEditNotificationsHandler handles PATCH /auth/preferences/tier-edit-notifications.
// Sends one update per non-nil field, then reloads the current state.
func (h *UserPreferencesHandler) SetTierEditNotificationsHandler(ctx context.Context, req *SetTierEditNotificationsRequest) (*SetTierEditNotificationsResponse, error) {
	user := middleware.GetUserFromContext(ctx)
	if user == nil {
		return nil, huma.Error401Unauthorized("Authentication required")
	}

	if req.Body.NotifyOnTierNotifications == nil && req.Body.NotifyOnEditNotifications == nil {
		return nil, huma.Error422UnprocessableEntity("No preferences provided")
	}

	if req.Body.NotifyOnTierNotifications != nil {
		if err := h.userService.SetNotifyOnTierNotifications(user.ID, *req.Body.NotifyOnTierNotifications); err != nil {
			logger.FromContext(ctx).Error("set_notify_on_tier_notifications_failed",
				"error", err.Error(),
				"user_id", user.ID,
			)
			return nil, huma.Error500InternalServerError(
				fmt.Sprintf("Failed to update preference: %s", err.Error()),
			)
		}
	}
	if req.Body.NotifyOnEditNotifications != nil {
		if err := h.userService.SetNotifyOnEditNotifications(user.ID, *req.Body.NotifyOnEditNotifications); err != nil {
			logger.FromContext(ctx).Error("set_notify_on_edit_notifications_failed",
				"error", err.Error(),
				"user_id", user.ID,
			)
			return nil, huma.Error500InternalServerError(
				fmt.Sprintf("Failed to update preference: %s", err.Error()),
			)
		}
	}

	// Reload current state from DB (authoritative).
	refreshed, err := h.userService.GetUserByID(user.ID)
	if err != nil {
		return nil, huma.Error500InternalServerError("Failed to reload user")
	}
	resp := &SetTierEditNotificationsResponse{}
	resp.Body.Success = true
	if refreshed.Preferences != nil {
		resp.Body.NotifyOnTierNotifications = refreshed.Preferences.NotifyOnTierNotifications
		resp.Body.NotifyOnEditNotifications = refreshed.Preferences.NotifyOnEditNotifications
	} else {
		// No prefs row — return the defaults we requested (both default TRUE).
		resp.Body.NotifyOnTierNotifications = shared.DerefOr(req.Body.NotifyOnTierNotifications, true)
		resp.Body.NotifyOnEditNotifications = shared.DerefOr(req.Body.NotifyOnEditNotifications, true)
	}
	return resp, nil
}

// The tier-notifications + edit-notifications unsubscribe handlers are
// registered as chi routes (not Huma), same dual GET/POST shape as the
// collection-digest handler. See UnsubscribeTierNotificationsPageHandler and
// UnsubscribeEditNotificationsPageHandler in this package.
