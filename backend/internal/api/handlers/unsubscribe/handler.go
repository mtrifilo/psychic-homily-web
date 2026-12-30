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
	// confirm is what the page says before it asks. Set, a GET changes nothing
	// and shows a button that POSTs. Empty, a GET unsubscribes.
	//
	// A GET is also what mail scanners and link previews send, with nobody
	// there, so a category whose setter does more than flip one email flag, and
	// every new category, asks first. The categories that leave it empty have
	// always unsubscribed on the click.
	confirm string
	// managePath is the site page where the choice can be changed back.
	managePath string
}

// TierNotifications serves /unsubscribe/tier-notifications.
func (h *Handler) TierNotifications(w http.ResponseWriter, r *http.Request) {
	h.serveUserScope(w, r, engagement.UnsubscribeScopeTierNotifications,
		category{logEvent: "unsubscribe_tier_notifications", noun: "tier-change emails"},
		func(uid uint) error { return h.users.SetNotifyOnTierNotifications(uid, false) })
}

// EditNotifications serves /unsubscribe/edit-notifications.
func (h *Handler) EditNotifications(w http.ResponseWriter, r *http.Request) {
	h.serveUserScope(w, r, engagement.UnsubscribeScopeEditNotifications,
		category{logEvent: "unsubscribe_edit_notifications", noun: "edit-review emails"},
		func(uid uint) error { return h.users.SetNotifyOnEditNotifications(uid, false) })
}

// CollectionDigest serves /unsubscribe/collection-digest.
func (h *Handler) CollectionDigest(w http.ResponseWriter, r *http.Request) {
	h.serveUserScope(w, r, engagement.UnsubscribeScopeCollectionDigest,
		category{logEvent: "unsubscribe_collection_digest", noun: "collection digest emails"},
		func(uid uint) error { return h.users.SetNotifyOnCollectionDigest(uid, false) })
}

// SceneDigest serves /unsubscribe/scene-digest.
func (h *Handler) SceneDigest(w http.ResponseWriter, r *http.Request) {
	h.serveUserScope(w, r, engagement.UnsubscribeScopeSceneDigest,
		category{logEvent: "unsubscribe_scene_digest", noun: "weekly scene digests"},
		func(uid uint) error { return h.users.SetNotifyOnSceneDigest(uid, false) })
}

// ArtistShowAlerts serves /unsubscribe/artist-show-alerts, the address of the
// artist and the venue show-alert emails.
//
// The noun is "show-alert emails", not "artist show-alert emails", because the
// setter is that wide: one account key covers artist and venue alerts, and it
// clears the per-follow overrides of both.
func (h *Handler) ArtistShowAlerts(w http.ResponseWriter, r *http.Request) {
	h.serveUserScope(w, r, engagement.UnsubscribeScopeArtistShowAlerts,
		category{
			logEvent: "unsubscribe_artist_show_alerts",
			noun:     "show-alert emails",
			confirm:  followAlertsConfirm("show-alert emails"),
		},
		h.users.UnsubscribeArtistShowAlertEmails)
}

// ArtistReleaseAlerts serves /unsubscribe/artist-release-alerts. Releases have
// their own account key, so show alerts keep arriving.
func (h *Handler) ArtistReleaseAlerts(w http.ResponseWriter, r *http.Request) {
	h.serveUserScope(w, r, engagement.UnsubscribeScopeArtistReleaseAlerts,
		category{
			logEvent: "unsubscribe_artist_release_alerts",
			noun:     "release-alert emails",
			confirm:  followAlertsConfirm("release-alert emails"),
		},
		h.users.UnsubscribeArtistReleaseAlertEmails)
}

func followAlertsConfirm(noun string) string {
	return "This turns off " + noun + ", including any you switched on for individual artists. " +
		"Your in-app alerts are not affected."
}

// Mention serves /unsubscribe/mention. The preference it clears governs the
// in-app notification as well as the email, which the page says.
func (h *Handler) Mention(w http.ResponseWriter, r *http.Request) {
	h.serveUserScope(w, r, engagement.UnsubscribeScopeMention,
		category{
			logEvent: "unsubscribe_mention",
			noun:     "mention notifications",
			confirm:  "This turns off mention notifications, by email and in your inbox on Psychic Homily.",
		},
		func(uid uint) error { return h.users.SetNotifyOnMention(uid, false) })
}

// CommentSubscription serves /unsubscribe/comment-subscription.
//
// The signature binds the entity the email was about, but the preference it
// clears is account-wide and covers the in-app notification too, so the page
// says both.
func (h *Handler) CommentSubscription(w http.ResponseWriter, r *http.Request) {
	params := linkParams(w, r)
	uid, uidOK := parseID(params.Get("uid"))
	entityID, entityOK := parseID(params.Get("entity_id"))
	entityType, sig := params.Get("entity_type"), params.Get("sig")
	if !uidOK || !entityOK || entityType == "" || sig == "" {
		writeBadLink(w, r, h.manageURL(settingsPath))
		return
	}
	if !engagement.VerifyCommentSubscriptionUnsubscribeSignature(uid, entityType, entityID, sig, h.jwtSecret) {
		writeRefusedLink(w, r, h.manageURL(settingsPath))
		return
	}
	h.serve(w, r, category{
		logEvent: "unsubscribe_comment_subscription",
		noun:     "comment notifications",
		confirm: "This turns off comment notifications for everything you subscribed to, " +
			"by email and in your inbox on Psychic Homily.",
	}, "user_id", uid, func() error { return h.users.SetNotifyOnCommentSubscription(uid, false) })
}

// CustomAlert serves /unsubscribe/filter/{id}, the address of one custom
// alert's emails. It pauses the alert, which stops its in-app matches too.
//
// An alert its owner has deleted answers success: it sends nothing any more,
// which is what the reader asked for.
func (h *Handler) CustomAlert(w http.ResponseWriter, r *http.Request) {
	sig := linkParams(w, r).Get("sig")
	filterID, ok := parseID(chi.URLParam(r, "id"))
	if !ok || sig == "" {
		writeBadLink(w, r, h.manageURL(customAlertsPath))
		return
	}
	if !notification.VerifyFilterUnsubscribeSignature(filterID, sig, h.jwtSecret) {
		writeRefusedLink(w, r, h.manageURL(customAlertsPath))
		return
	}
	h.serve(w, r, category{
		logEvent: "unsubscribe_filter",
		noun:     "this custom alert",
		confirm: "This pauses the whole custom alert: it stops emailing you, " +
			"and its matches stop reaching your inbox on Psychic Homily.",
		managePath: customAlertsPath,
	}, "filter_id", filterID, func() error {
		err := h.filters.PauseFilter(filterID)
		var filterErr *apperrors.NotificationFilterError
		if errors.As(err, &filterErr) && filterErr.Code == apperrors.CodeFilterNotFound {
			return nil
		}
		return err
	})
}

// ShowReminders serves /unsubscribe/show-reminders. A person is sent on to the
// site's page for it, which finishes the job; a POST unsubscribes here, because
// the site's page needs a browser and a mail app's request has none.
func (h *Handler) ShowReminders(w http.ResponseWriter, r *http.Request) {
	uid, ok := h.verifiedUser(w, r, engagement.UnsubscribeScopeShowReminders)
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
	h.serve(w, r, category{logEvent: "unsubscribe_show_reminders", noun: "show reminders"},
		"user_id", uid, func() error { return h.users.SetShowReminders(uid, false) })
}

// serveUserScope serves a category whose signature binds a scope and a user.
func (h *Handler) serveUserScope(w http.ResponseWriter, r *http.Request, scope string, c category, unsubscribe func(uid uint) error) {
	uid, ok := h.verifiedUser(w, r, scope)
	if !ok {
		return
	}
	h.serve(w, r, c, "user_id", uid, func() error { return unsubscribe(uid) })
}

// verifiedUser returns the user a scope's link was signed for. When the link is
// incomplete or its signature does not match, it answers the request and
// returns false.
func (h *Handler) verifiedUser(w http.ResponseWriter, r *http.Request, scope string) (uint, bool) {
	params := linkParams(w, r)
	uid, ok := parseID(params.Get("uid"))
	sig := params.Get("sig")
	if !ok || sig == "" {
		writeBadLink(w, r, h.manageURL(settingsPath))
		return 0, false
	}
	if !engagement.VerifyScopedUnsubscribeSignature(uid, scope, sig, h.jwtSecret) {
		writeRefusedLink(w, r, h.manageURL(settingsPath))
		return 0, false
	}
	return uid, true
}

// serve answers a request whose signature the caller has verified: the confirm
// page for a GET of a category that asks first, otherwise unsubscribe and its
// result. idKey and id name the user or the alert in the log.
func (h *Handler) serve(w http.ResponseWriter, r *http.Request, c category, idKey string, id uint, unsubscribe func() error) {
	manageURL := h.manageURL(settingsPath)
	if c.managePath != "" {
		manageURL = h.manageURL(c.managePath)
	}

	if c.confirm != "" && r.Method != http.MethodPost {
		writeConfirmPage(w, r, c.confirm)
		return
	}

	log := logger.FromContext(r.Context())
	if err := unsubscribe(); err != nil {
		log.Error(c.logEvent+"_failed", "error", err.Error(), idKey, id, "method", r.Method)
		writeFailure(w, r, http.StatusInternalServerError, manageURL,
			"We couldn't process your unsubscribe right now. Please try again, or open your notification settings to disable these emails directly.")
		return
	}
	log.Info(c.logEvent+"_success", idKey, id, "method", r.Method)
	writeSuccess(w, r, c.noun, manageURL)
}

func (h *Handler) manageURL(path string) string { return h.frontendURL + path }

// linkParams returns the signed parameters: from the address, or from the body
// of a JSON POST whose address carries no signature.
func linkParams(w http.ResponseWriter, r *http.Request) url.Values {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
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
