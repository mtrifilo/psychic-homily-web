package routes

import (
	unsubscribeh "psychic-homily-backend/internal/api/handlers/unsubscribe"
)

// setupUnsubscribeRoutes registers every unsubscribe address an email can
// carry. They are public: the HMAC signature in the address is the
// authorization. They are chi routes because Huma refuses the form body a mail
// app's one-click button sends.
//
// Emails already delivered carry these paths, so one may be added but none
// renamed or removed.
func setupUnsubscribeRoutes(rc RouteContext) {
	unsubscribeh.NewHandler(rc.SC.User, rc.SC.NotificationFilter, rc.Cfg.JWT.SecretKey, rc.Cfg.Email.FrontendURL).
		Register(rc.Router)
}
