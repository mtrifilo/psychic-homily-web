package routes

import (
	"github.com/danielgtaylor/huma/v2"

	notificationh "psychic-homily-backend/internal/api/handlers/notification"
)

// setupNotificationFilterRoutes configures notification filter and notification log endpoints.
// All of them require authentication; the public unsubscribe address of a filter's
// emails is in unsubscribe.go.
func setupNotificationFilterRoutes(rc RouteContext) {
	filterHandler := notificationh.NewNotificationFilterHandler(rc.SC.NotificationFilter)

	// Protected: filter CRUD
	huma.Get(rc.Protected, "/me/notification-filters", filterHandler.ListFiltersHandler)
	huma.Post(rc.Protected, "/me/notification-filters", filterHandler.CreateFilterHandler)
	huma.Patch(rc.Protected, "/me/notification-filters/{id}", filterHandler.UpdateFilterHandler)
	huma.Delete(rc.Protected, "/me/notification-filters/{id}", filterHandler.DeleteFilterHandler)
	huma.Post(rc.Protected, "/me/notification-filters/quick", filterHandler.QuickCreateFilterHandler)

	// Protected: notification log
	huma.Get(rc.Protected, "/me/notifications", filterHandler.GetNotificationsHandler)
	huma.Post(rc.Protected, "/me/notifications/mark-read", filterHandler.MarkNotificationsReadHandler)
}
