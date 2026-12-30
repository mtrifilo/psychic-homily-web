package routes

import (
	"net/http"

	unsubscribeh "psychic-homily-backend/internal/api/handlers/unsubscribe"
)

// setupUnsubscribeRoutes registers every unsubscribe address an email can
// carry. They are public: the HMAC signature in the address is the
// authorization.
//
// Each address answers GET, for the person who follows the link in the body,
// and POST, for the mail app's one-click button. They are chi routes because
// Huma refuses the form body that button sends.
//
// The path segment is the signed scope. Emails already delivered carry these
// paths, so one may be added but none renamed or removed.
func setupUnsubscribeRoutes(rc RouteContext) {
	h := unsubscribeh.NewHandler(rc.SC.User, rc.SC.NotificationFilter, rc.Cfg.JWT.SecretKey, rc.Cfg.Email.FrontendURL)
	for path, serve := range map[string]http.HandlerFunc{
		"/unsubscribe/artist-release-alerts": h.ArtistReleaseAlerts,
		"/unsubscribe/artist-show-alerts":    h.ArtistShowAlerts,
		"/unsubscribe/collection-digest":     h.CollectionDigest,
		"/unsubscribe/comment-subscription":  h.CommentSubscription,
		"/unsubscribe/edit-notifications":    h.EditNotifications,
		"/unsubscribe/filter/{id}":           h.CustomAlert,
		"/unsubscribe/mention":               h.Mention,
		"/unsubscribe/scene-digest":          h.SceneDigest,
		"/unsubscribe/show-reminders":        h.ShowReminders,
		"/unsubscribe/tier-notifications":    h.TierNotifications,
	} {
		rc.Router.Get(path, serve)
		rc.Router.Post(path, serve)
	}
}
