// Package unsubscribe serves the signed addresses emails carry so that the
// reader can stop them, from the link in the body or from the mail app's own
// Unsubscribe button. The two share one address:
//
//   - GET is a person who followed the link. It answers an HTML page.
//   - POST is the mail app (RFC 8058 one-click, a form body), the confirm
//     page's own form, or a JSON client. Every POST with a valid signature
//     unsubscribes.
//
// There is no sign-in: the HMAC signature in the address is the authorization.
// It binds one scope and one user (or one alert), so a link cannot be edited to
// reach another category or another account. The handlers are chi-level, not
// Huma, because Huma answers JSON and refuses a form body.
package unsubscribe

import (
	"cmp"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	apperrors "psychic-homily-backend/internal/errors"
	"psychic-homily-backend/internal/logger"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/engagement"
	"psychic-homily-backend/internal/services/notification"
	"psychic-homily-backend/internal/services/shared"
)

const (
	settingsPath     = "/settings"
	customAlertsPath = "/settings/notification-filters"

	// maxBodyBytes bounds what an unauthenticated POST can make the server
	// read. The one-click body, the confirm form and the JSON body are each
	// under a few hundred bytes.
	maxBodyBytes = 16 << 10
)

// Handler serves the unsubscribe pages.
type Handler struct {
	users       contracts.UserServiceInterface
	filters     contracts.NotificationFilterServiceInterface
	jwtSecret   string
	frontendURL string
}

// NewHandler creates the unsubscribe handler. frontendURL is the site's origin:
// these pages are served from the API host, which has no settings page.
func NewHandler(
	users contracts.UserServiceInterface,
	filters contracts.NotificationFilterServiceInterface,
	jwtSecret, frontendURL string,
) *Handler {
	return &Handler{users: users, filters: filters, jwtSecret: jwtSecret, frontendURL: frontendURL}
}

// category is what one address unsubscribes from and what its pages say.
type category struct {
	// logEvent is the structured-log event; "_success" or "_failed" follows it.
	logEvent string
	// noun completes "You've been unsubscribed from ...".
	noun string
	// confirm is what the page a GET opens says above its button.
	confirm string
	// unsubscribesOnOpen makes a GET unsubscribe without asking. A GET is also
	// what mail scanners and link previews send, with nobody there, so this is
	// only for the categories that have always done it: a new one asks.
	unsubscribesOnOpen bool
	// managePath is the site page where the choice can be changed back; empty
	// means settingsPath.
	managePath string
	// noSetting means the site has no control for this choice, so the pages must
	// not send the reader to look for one.
	noSetting bool
}

// userScope is a category whose signature binds a scope and a user. The scope
// is also the last segment of its address.
type userScope struct {
	category
	scope string
	off   func(uid uint) error
}

func (h *Handler) userScopes() []userScope {
	return []userScope{
		{
			scope:    engagement.UnsubscribeScopeTierNotifications,
			category: category{logEvent: "unsubscribe_tier_notifications", noun: "tier-change emails", unsubscribesOnOpen: true},
			off:      func(uid uint) error { return h.users.SetNotifyOnTierNotifications(uid, false) },
		},
		{
			scope:    engagement.UnsubscribeScopeEditNotifications,
			category: category{logEvent: "unsubscribe_edit_notifications", noun: "edit-review emails", unsubscribesOnOpen: true},
			off:      func(uid uint) error { return h.users.SetNotifyOnEditNotifications(uid, false) },
		},
		{
			scope:    engagement.UnsubscribeScopeCollectionDigest,
			category: category{logEvent: "unsubscribe_collection_digest", noun: "collection digest emails", unsubscribesOnOpen: true},
			off:      func(uid uint) error { return h.users.SetNotifyOnCollectionDigest(uid, false) },
		},
		{
			scope:    engagement.UnsubscribeScopeSceneDigest,
			category: category{logEvent: "unsubscribe_scene_digest", noun: "weekly scene digests", unsubscribesOnOpen: true},
			off:      func(uid uint) error { return h.users.SetNotifyOnSceneDigest(uid, false) },
		},
		{
			// The address of the artist and the venue show-alert emails. The
			// noun names no kind of alert because the setter is that wide: one
			// account key covers both, and it clears the per-follow overrides
			// of both.
			scope: engagement.UnsubscribeScopeArtistShowAlerts,
			category: category{
				logEvent: "unsubscribe_artist_show_alerts",
				noun:     "show-alert emails",
				confirm:  followAlertsConfirm("show-alert emails", "artists and venues"),
			},
			off: h.users.UnsubscribeArtistShowAlertEmails,
		},
		{
			// Releases have their own account key, so show alerts keep arriving.
			scope: engagement.UnsubscribeScopeArtistReleaseAlerts,
			category: category{
				logEvent: "unsubscribe_artist_release_alerts",
				noun:     "release-alert emails",
				confirm:  followAlertsConfirm("release-alert emails", "artists"),
			},
			off: h.users.UnsubscribeArtistReleaseAlertEmails,
		},
		{
			// The preference governs the in-app notification as well as the
			// email, so the page says both.
			scope: engagement.UnsubscribeScopeMention,
			category: category{
				logEvent: "unsubscribe_mention",
				noun:     "mention notifications",
				confirm:  "This turns off mention notifications, by email and in your inbox on Psychic Homily.",

				noSetting: true,
			},
			off: func(uid uint) error { return h.users.SetNotifyOnMention(uid, false) },
		},
	}
}

// followAlertsConfirm says that the choices made for single follows go too.
// followed names the kinds of follow the category's setter clears.
func followAlertsConfirm(noun, followed string) string {
	return "This turns off " + noun + ", including any you switched on for individual " + followed + ". " +
		"Your in-app alerts are not affected."
}

// Register adds every unsubscribe address an email can carry. Each answers GET
// and POST.
func (h *Handler) Register(router chi.Router) {
	add := func(path string, serve http.HandlerFunc) {
		capped := func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
			serve(w, r)
		}
		router.Get(path, capped)
		router.Post(path, capped)
	}
	for _, s := range h.userScopes() {
		add("/unsubscribe/"+s.scope, func(w http.ResponseWriter, r *http.Request) {
			if uid, ok := h.verifiedUser(w, r, s.category, s.scope); ok {
				h.serve(w, r, s.category, "user_id", uid, s.off)
			}
		})
	}
	add("/unsubscribe/"+engagement.UnsubscribeScopeShowReminders, h.showReminders)
	add("/unsubscribe/comment-subscription", h.commentSubscription)
	add("/unsubscribe/filter/{id}", h.customAlert)
}

// manageURL is the site page the category's pages link to, or "" when the site
// has no control for it.
func (h *Handler) manageURL(c category) string {
	if c.noSetting {
		return ""
	}
	return h.frontendURL + cmp.Or(c.managePath, settingsPath)
}

// commentSubscription serves an address whose signature binds the entity the
// email was about. The preference it clears is account-wide and covers the
// in-app notification too, so the page says both.
func (h *Handler) commentSubscription(w http.ResponseWriter, r *http.Request) {
	c := category{
		logEvent: "unsubscribe_comment_subscription",
		noun:     "comment notifications",
		confirm: "This turns off comment notifications for everything you subscribed to, " +
			"by email and in your inbox on Psychic Homily.",
		noSetting: true,
	}
	params := linkParams(r)
	uid, uidOK := parseID(params.Get("uid"))
	entityID, entityOK := parseID(params.Get("entity_id"))
	entityType, sig := params.Get("entity_type"), params.Get("sig")
	if !uidOK || !entityOK || entityType == "" || sig == "" {
		writeBadLink(w, r, h.manageURL(c))
		return
	}
	if !engagement.VerifyCommentSubscriptionUnsubscribeSignature(uid, entityType, entityID, sig, h.jwtSecret) {
		writeRefusedLink(w, r, h.manageURL(c))
		return
	}
	h.serve(w, r, c, "user_id", uid, func(uid uint) error { return h.users.SetNotifyOnCommentSubscription(uid, false) })
}

// customAlert serves the address of one custom alert's emails. It pauses the
// alert, which stops its in-app matches too.
//
// An alert its owner has deleted answers success: it sends nothing any more,
// which is what the reader asked for.
func (h *Handler) customAlert(w http.ResponseWriter, r *http.Request) {
	c := category{
		logEvent: "unsubscribe_filter",
		noun:     "this custom alert",
		confirm: "This pauses the whole custom alert: it stops emailing you, " +
			"and its matches stop reaching your inbox on Psychic Homily.",
		managePath: customAlertsPath,
	}
	sig := linkParams(r).Get("sig")
	filterID, ok := parseID(chi.URLParam(r, "id"))
	if !ok || sig == "" {
		writeBadLink(w, r, h.manageURL(c))
		return
	}
	if !notification.VerifyFilterUnsubscribeSignature(filterID, sig, h.jwtSecret) {
		writeRefusedLink(w, r, h.manageURL(c))
		return
	}
	h.serve(w, r, c, "filter_id", filterID, func(filterID uint) error {
		err := h.filters.PauseFilter(filterID)
		var filterErr *apperrors.NotificationFilterError
		if errors.As(err, &filterErr) && filterErr.Code == apperrors.CodeFilterNotFound {
			return nil
		}
		return err
	})
}

// showReminders sends a person on to the site's page for it, which finishes the
// job. A POST unsubscribes here, because the site's page needs a browser and a
// mail app's request has none.
func (h *Handler) showReminders(w http.ResponseWriter, r *http.Request) {
	c := category{logEvent: "unsubscribe_show_reminders", noun: "show reminders"}
	uid, ok := h.verifiedUser(w, r, c, engagement.UnsubscribeScopeShowReminders)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Cache-Control", "no-store")
		// Rebuilt from the verified user ID and the configured origin, so no
		// part of the request decides where the reader goes.
		http.Redirect(w, r, engagement.GenerateScopedUnsubscribeURL(
			h.frontendURL, uid, engagement.UnsubscribeScopeShowReminders, h.jwtSecret), http.StatusFound)
		return
	}
	h.serve(w, r, c, "user_id", uid, func(uid uint) error { return h.users.SetShowReminders(uid, false) })
}

// verifiedUser returns the user a scope's link was signed for. When the link is
// incomplete or its signature does not match, it answers the request and
// returns false.
func (h *Handler) verifiedUser(w http.ResponseWriter, r *http.Request, c category, scope string) (uint, bool) {
	params := linkParams(r)
	uid, ok := parseID(params.Get("uid"))
	sig := params.Get("sig")
	if !ok || sig == "" {
		writeBadLink(w, r, h.manageURL(c))
		return 0, false
	}
	if !engagement.VerifyScopedUnsubscribeSignature(uid, scope, sig, h.jwtSecret) {
		writeRefusedLink(w, r, h.manageURL(c))
		return 0, false
	}
	return uid, true
}

// serve answers a request whose signature the caller has verified: the confirm
// page for a GET of a category that asks first, otherwise off(id) and its
// result. idKey names the ID in the log.
func (h *Handler) serve(w http.ResponseWriter, r *http.Request, c category, idKey string, id uint, off func(id uint) error) {
	if r.Method != http.MethodPost && !c.unsubscribesOnOpen {
		writeConfirmPage(w, r, c.confirm)
		return
	}

	log := logger.FromContext(r.Context())
	// A foreign key violation means the account has been deleted for good: it
	// has no preferences left to change and gets no more email.
	if err := off(id); err != nil && !shared.IsForeignKeyViolation(err) {
		log.Error(c.logEvent+"_failed", "error", err.Error(), idKey, id, "method", r.Method)
		message := "We couldn't process your unsubscribe right now. Please try again."
		if !c.noSetting {
			message = "We couldn't process your unsubscribe right now. Please try again, or open your notification settings to disable these emails directly."
		}
		writeFailure(w, r, http.StatusInternalServerError, h.manageURL(c), message)
		return
	}
	log.Info(c.logEvent+"_success", idKey, id, "method", r.Method)
	writeSuccess(w, r, c.noun, h.manageURL(c))
}

// linkParams returns the signed parameters: from the address, or from the body
// of a JSON POST whose address carries no signature.
func linkParams(r *http.Request) url.Values {
	query := r.URL.Query()
	if r.Method != http.MethodPost || query.Has("sig") || !hasJSONBody(r) {
		return query
	}
	var body struct {
		UID        uint64 `json:"uid"`
		EntityType string `json:"entity_type"`
		EntityID   uint64 `json:"entity_id"`
		Sig        string `json:"sig"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return query
	}
	return url.Values{
		"uid":         {strconv.FormatUint(body.UID, 10)},
		"entity_type": {body.EntityType},
		"entity_id":   {strconv.FormatUint(body.EntityID, 10)},
		"sig":         {body.Sig},
	}
}

func hasJSONBody(r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && strings.EqualFold(mediaType, "application/json")
}

// parseID parses a row ID; zero is not one.
func parseID(s string) (uint, bool) {
	id, err := strconv.ParseUint(s, 10, 32)
	return uint(id), err == nil && id != 0
}
