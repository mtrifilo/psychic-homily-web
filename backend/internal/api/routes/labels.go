package routes

import (
	"github.com/danielgtaylor/huma/v2"

	catalogh "psychic-homily-backend/internal/api/handlers/catalog"
)

func setupLabelRoutes(rc RouteContext) {
	labelHandler := catalogh.NewLabelHandler(rc.SC.Label, rc.SC.AuditLog, rc.SC.Revision)

	// Public label endpoints
	// Note: Static routes must come before parameterized routes
	huma.Get(rc.API, "/labels", labelHandler.ListLabelsHandler)
	huma.Get(rc.API, "/labels/search", labelHandler.SearchLabelsHandler)
	labelNearShowCountsHandler := catalogh.NewLabelNearShowCountsHandler(rc.SC.Label)
	huma.Get(rc.API, "/labels/near-show-counts", labelNearShowCountsHandler.GetLabelNearShowCountsHandler)
	huma.Get(rc.API, "/labels/{label_id}", labelHandler.GetLabelHandler)
	huma.Get(rc.API, "/labels/{label_id}/artists", labelHandler.GetLabelRosterHandler)
	huma.Get(rc.API, "/labels/{label_id}/releases", labelHandler.GetLabelCatalogHandler)

	labelShowsHandler := catalogh.NewLabelShowsHandler(rc.SC.Label, rc.SC.Show)
	huma.Get(rc.API, "/labels/{label_id}/shows", labelShowsHandler.GetLabelShowsHandler)

	labelTouringArtistsHandler := catalogh.NewLabelTouringArtistsHandler(rc.SC.Label, rc.SC.Label)
	huma.Get(rc.API, "/labels/{label_id}/touring-artists", labelTouringArtistsHandler.GetLabelTouringArtistsHandler)

	labelProfileHandler := catalogh.NewLabelProfileHandler(rc.SC.Label, rc.SC.Label)
	huma.Get(rc.API, "/labels/{label_id}/profile", labelProfileHandler.GetLabelProfileHandler)

	// Admin label endpoints (PSY-423: rc.Admin enforces auth + IsAdmin)
	huma.Post(rc.Admin, "/labels", labelHandler.CreateLabelHandler)
	huma.Put(rc.Admin, "/labels/{label_id}", labelHandler.UpdateLabelHandler)
	huma.Delete(rc.Admin, "/labels/{label_id}", labelHandler.DeleteLabelHandler)
	huma.Post(rc.Admin, "/admin/labels/{label_id}/artists", labelHandler.AddArtistToLabelHandler)
	huma.Post(rc.Admin, "/admin/labels/{label_id}/releases", labelHandler.AddReleaseToLabelHandler)
}
