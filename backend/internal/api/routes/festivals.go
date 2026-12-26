package routes

import (
	"github.com/danielgtaylor/huma/v2"

	catalogh "psychic-homily-backend/internal/api/handlers/catalog"
)

func setupFestivalRoutes(rc RouteContext) {
	festivalHandler := catalogh.NewFestivalHandler(rc.SC.Festival, rc.SC.Artist, rc.SC.AuditLog, rc.SC.Revision)

	// Public festival endpoints
	// Note: Static routes must come before parameterized routes
	huma.Get(rc.API, "/festivals", festivalHandler.ListFestivalsHandler)
	huma.Get(rc.API, "/festivals/search", festivalHandler.SearchFestivalsHandler)
	huma.Get(rc.API, "/festivals/{festival_id}", festivalHandler.GetFestivalHandler)
	huma.Get(rc.API, "/festivals/{festival_id}/artists", festivalHandler.GetFestivalArtistsHandler)
	huma.Get(rc.API, "/festivals/{festival_id}/venues", festivalHandler.GetFestivalVenuesHandler)
	// PSY-1080: co-bill subgraph of the festival's lineup (Observatory festival scope).
	huma.Get(rc.API, "/festivals/{festival_id}/graph", festivalHandler.GetFestivalGraphHandler)
	huma.Get(rc.API, "/artists/{artist_id}/festivals", festivalHandler.GetArtistFestivalsHandler)

	// Festival intelligence endpoints (public, computed from existing data)
	intelHandler := catalogh.NewFestivalIntelligenceHandler(rc.SC.FestivalIntelligence, rc.SC.Festival, rc.SC.Artist)
	huma.Get(rc.API, "/festivals/{festival_id}/similar", intelHandler.GetSimilarFestivalsHandler)
	huma.Get(rc.API, "/festivals/{festival_a_id}/overlap/{festival_b_id}", intelHandler.GetFestivalOverlapHandler)
	huma.Get(rc.API, "/artists/{artist_id}/festival-trajectory", intelHandler.GetArtistFestivalTrajectoryHandler)
	huma.Get(rc.API, "/festivals/series/{series_slug}/compare", intelHandler.GetSeriesComparisonHandler)

	// Admin festival endpoints (PSY-423: rc.Admin enforces auth + IsAdmin)
	huma.Post(rc.Admin, "/festivals", festivalHandler.CreateFestivalHandler)
	huma.Put(rc.Admin, "/festivals/{festival_id}", festivalHandler.UpdateFestivalHandler)
	huma.Delete(rc.Admin, "/festivals/{festival_id}", festivalHandler.DeleteFestivalHandler)
	huma.Post(rc.Admin, "/festivals/{festival_id}/artists", festivalHandler.AddFestivalArtistHandler)
	// Addressed by lineup row, not artist: an artist has one row per day played.
	// The path differs from /artists/{artist_id} so a client that still sends an
	// artist id gets a 404 instead of changing whichever row has that number.
	huma.Put(rc.Admin, "/festivals/{festival_id}/lineup/{entry_id}", festivalHandler.UpdateLineupEntryHandler)
	huma.Delete(rc.Admin, "/festivals/{festival_id}/lineup/{entry_id}", festivalHandler.RemoveLineupEntryHandler)
	// PUT creates the mark or replaces its source, so a re-run is harmless.
	huma.Put(rc.Admin, "/festivals/{festival_id}/cancelled-days/{day_date}", festivalHandler.CancelFestivalDayHandler)
	huma.Delete(rc.Admin, "/festivals/{festival_id}/cancelled-days/{day_date}", festivalHandler.RestoreFestivalDayHandler)
	huma.Post(rc.Admin, "/festivals/{festival_id}/venues", festivalHandler.AddFestivalVenueHandler)
	huma.Delete(rc.Admin, "/festivals/{festival_id}/venues/{venue_id}", festivalHandler.RemoveFestivalVenueHandler)
}
