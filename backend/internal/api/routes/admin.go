package routes

import (
	"github.com/danielgtaylor/huma/v2"

	adminh "psychic-homily-backend/internal/api/handlers/admin"
	catalogh "psychic-homily-backend/internal/api/handlers/catalog"
	pipelineh "psychic-homily-backend/internal/api/handlers/pipeline"
)

// setupAdminRoutes configures admin-only endpoints.
// PSY-423: every route here goes through rc.Admin, which chains
// HumaJWTMiddleware + HumaAdminMiddleware. Handlers no longer need to call
// shared.RequireAdmin(ctx) — the middleware short-circuits non-admin
// requests before the handler runs.
func setupAdminRoutes(rc RouteContext) {
	// Domain-specific admin handlers
	statsHandler := adminh.NewAdminStatsHandler(rc.SC.AdminStats)
	showHandler := adminh.NewAdminShowHandler(
		rc.SC.Show, rc.SC.Show, rc.SC.Show, rc.SC.Discord, rc.SC.AuditLog, rc.SC.NotificationFilter,
	)
	venueHandler := adminh.NewAdminVenueHandler(rc.SC.Venue, rc.SC.Venue, rc.SC.Venue, rc.SC.AuditLog)
	sceneHandler := adminh.NewAdminSceneHandler(rc.SC.Scene, rc.SC.AuditLog)
	userHandler := adminh.NewAdminUserHandler(rc.SC.User)
	tokenHandler := adminh.NewAdminTokenHandler(rc.SC.APIToken)
	dataHandler := adminh.NewAdminDataHandler(rc.SC.DataSync)
	discoveryHandler := pipelineh.NewAdminDiscoveryHandler(rc.SC.Discovery)
	streamingWorklistHandler := pipelineh.NewStreamingWorklistHandler(rc.SC.StreamingWorklist, rc.SC.AuditLog)
	discoverMusicHandler := pipelineh.NewDiscoverMusicHandler(rc.SC.DiscoverMusic, rc.SC.Artist)
	linkSuggestionHandler := pipelineh.NewLinkSuggestionHandler(rc.SC.LinkSuggestion, rc.SC.AuditLog)

	artistHandler := catalogh.NewArtistHandler(rc.SC.Artist, rc.SC.AuditLog, rc.SC.Revision, rc.Cfg)
	auditLogHandler := adminh.NewAuditLogHandler(rc.SC.AuditLog)

	// Admin dashboard stats endpoint
	huma.Get(rc.Admin, "/admin/stats", statsHandler.GetAdminStatsHandler)
	huma.Get(rc.Admin, "/admin/activity", statsHandler.GetActivityFeedHandler)

	// Admin show listing endpoint (for CLI export)
	huma.Get(rc.Admin, "/admin/shows", showHandler.GetAdminShowsHandler)

	// Admin show management endpoints
	huma.Get(rc.Admin, "/admin/shows/pending", showHandler.GetPendingShowsHandler)
	huma.Get(rc.Admin, "/admin/shows/pending/filters", showHandler.GetPendingShowFilterOptionsHandler)
	huma.Get(rc.Admin, "/admin/shows/rejected", showHandler.GetRejectedShowsHandler)
	huma.Post(rc.Admin, "/admin/shows/{show_id}/approve", showHandler.ApproveShowHandler)
	huma.Post(rc.Admin, "/admin/shows/{show_id}/reject", showHandler.RejectShowHandler)
	huma.Post(rc.Admin, "/admin/shows/batch-approve", showHandler.BatchApproveShowsHandler)
	huma.Post(rc.Admin, "/admin/shows/batch-reject", showHandler.BatchRejectShowsHandler)

	// Admin show import endpoints (single)
	huma.Post(rc.Admin, "/admin/shows/import/preview", showHandler.ImportShowPreviewHandler)
	huma.Post(rc.Admin, "/admin/shows/import/confirm", showHandler.ImportShowConfirmHandler)

	// Admin show export/import endpoints (bulk - for CLI)
	huma.Post(rc.Admin, "/admin/shows/export/bulk", showHandler.BulkExportShowsHandler)
	huma.Post(rc.Admin, "/admin/shows/import/bulk/preview", showHandler.BulkImportPreviewHandler)
	huma.Post(rc.Admin, "/admin/shows/import/bulk/confirm", showHandler.BulkImportConfirmHandler)

	// Admin venue management endpoints.
	//
	// The merge paths use a STATIC "merge" segment rather than a
	// /admin/venues/{loser_id}/merge shape on purpose: chi keys its routing
	// tree on path shape, not parameter name, so a {loser_id} variant would
	// occupy the same shape as {venue_id}/verify's sibling registrations and
	// any future collision would be silently last-wins. See
	// TestAdminVenueMergeRoutesAreRegisteredOnce.
	huma.Get(rc.Admin, "/admin/venues/unverified", venueHandler.GetUnverifiedVenuesHandler)
	huma.Get(rc.Admin, "/admin/venues/possible-twins", venueHandler.PossibleVenueTwinsHandler)
	huma.Post(rc.Admin, "/admin/venues/merge/preview", venueHandler.PreviewMergeVenuesHandler)
	huma.Post(rc.Admin, "/admin/venues/merge", venueHandler.MergeVenuesHandler)
	huma.Post(rc.Admin, "/admin/venues/{venue_id}/verify", venueHandler.VerifyVenueHandler)

	// Admin scene curation (PSY-1848). Slug-addressed like every other scene
	// route: scenes are computed aggregations whose registry row materializes
	// lazily, so the frontend never holds a scene id to key this on.
	huma.Patch(rc.Admin, "/admin/scenes/{slug}/tagline", sceneHandler.UpdateSceneTaglineHandler)

	// Admin artist management endpoints — UpdateArtistBandcamp/Spotify accept
	// either an admin caller OR an internal-secret bypass for backfill bots,
	// so they stay on rc.Protected with handler-side logic.
	// conditional admin — see PSY-423 audit
	huma.Patch(rc.Protected, "/admin/artists/{artist_id}/bandcamp", artistHandler.UpdateArtistBandcampHandler)
	// conditional admin — see PSY-423 audit
	huma.Patch(rc.Protected, "/admin/artists/{artist_id}/spotify", artistHandler.UpdateArtistSpotifyHandler)

	// Admin discover-music endpoint (PSY-1191): returns candidate Bandcamp/
	// Spotify links discovered via MusicBrainz for the admin to review. Pure
	// admin (rc.Admin) + discovery-only — it persists nothing; the admin picks a
	// candidate and saves it via the bandcamp/spotify PATCH endpoints above.
	huma.Post(rc.Admin, "/admin/artists/{artist_id}/discover-music", discoverMusicHandler.DiscoverMusicHandler)

	// Admin discovery endpoints (for local discovery app)
	huma.Post(rc.Admin, "/admin/discovery/import", discoveryHandler.DiscoveryImportHandler)
	huma.Post(rc.Admin, "/admin/discovery/check", discoveryHandler.DiscoveryCheckHandler)

	// Admin music-link suggestion review queue (PSY-1199). Pre-computed
	// MusicBrainz-sourced Bandcamp/Spotify candidates the admin reviews in bulk.
	// Accept writes the link via the existing artist update path (Spotify →
	// social.spotify; Bandcamp → social.bandcamp + the PSY-1190 resolver). Pure
	// admin (rc.Admin) — no internal-secret bypass.
	huma.Get(rc.Admin, "/admin/link-suggestions", linkSuggestionHandler.ListLinkSuggestionsHandler)
	huma.Post(rc.Admin, "/admin/link-suggestions/{id}/accept", linkSuggestionHandler.AcceptLinkSuggestionHandler)
	huma.Post(rc.Admin, "/admin/link-suggestions/{id}/reject", linkSuggestionHandler.RejectLinkSuggestionHandler)

	// Admin streaming-discovery worklist + status mutation (PSY-827).
	// Surfaces the prioritized triage queue and records admin decisions.
	huma.Get(rc.Admin, "/admin/streaming-worklist", streamingWorklistHandler.GetStreamingWorklistHandler)
	huma.Post(rc.Admin, "/admin/artists/{artist_id}/streaming-discovery-status", streamingWorklistHandler.UpdateStreamingDiscoveryStatusHandler)

	// Admin API token management endpoints
	huma.Post(rc.Admin, "/admin/tokens", tokenHandler.CreateAPITokenHandler)
	huma.Get(rc.Admin, "/admin/tokens", tokenHandler.ListAPITokensHandler)
	huma.Delete(rc.Admin, "/admin/tokens/{token_id}", tokenHandler.RevokeAPITokenHandler)

	// Admin data export endpoints (for syncing local data to Stage/Production)
	huma.Get(rc.Admin, "/admin/export/shows", dataHandler.ExportShowsHandler)
	huma.Get(rc.Admin, "/admin/export/artists", dataHandler.ExportArtistsHandler)
	huma.Get(rc.Admin, "/admin/export/venues", dataHandler.ExportVenuesHandler)

	// Admin data import endpoint (for syncing local data to Stage/Production)
	huma.Post(rc.Admin, "/admin/data/import", dataHandler.DataImportHandler)

	// Admin audit log endpoint
	huma.Get(rc.Admin, "/admin/audit-logs", auditLogHandler.GetAuditLogsHandler)

	// Admin user list endpoint
	huma.Get(rc.Admin, "/admin/users", userHandler.GetAdminUsersHandler)

	// Admin data quality endpoints
	dataQualityHandler := adminh.NewDataQualityHandler(rc.SC.DataQuality)
	huma.Get(rc.Admin, "/admin/data-quality", dataQualityHandler.GetDataQualitySummaryHandler)
	huma.Get(rc.Admin, "/admin/data-quality/{category}", dataQualityHandler.GetDataQualityCategoryHandler)

	// Admin auto-promotion endpoints (manual trigger for tier evaluation)
	autoPromotionHandler := adminh.NewAutoPromotionHandler(rc.SC.AutoPromotion)
	huma.Post(rc.Admin, "/admin/auto-promotion/evaluate", autoPromotionHandler.EvaluateAllUsersHandler)
	huma.Get(rc.Admin, "/admin/auto-promotion/evaluate/{user_id}", autoPromotionHandler.EvaluateUserHandler)

	// Admin analytics endpoints
	analyticsHandler := adminh.NewAnalyticsHandler(rc.SC.Analytics)
	huma.Get(rc.Admin, "/admin/analytics/growth", analyticsHandler.GetGrowthMetricsHandler)
	huma.Get(rc.Admin, "/admin/analytics/engagement", analyticsHandler.GetEngagementMetricsHandler)
	huma.Get(rc.Admin, "/admin/analytics/community", analyticsHandler.GetCommunityHealthHandler)
	huma.Get(rc.Admin, "/admin/analytics/data-quality", analyticsHandler.GetDataQualityTrendsHandler)
}
