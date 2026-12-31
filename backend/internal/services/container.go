package services

import (
	"context"
	"log"
	"os"

	"gorm.io/gorm"

	"psychic-homily-backend/internal/config"
	adminsvc "psychic-homily-backend/internal/services/admin"
	"psychic-homily-backend/internal/services/auth"
	"psychic-homily-backend/internal/services/catalog"
	"psychic-homily-backend/internal/services/community"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/discography"
	"psychic-homily-backend/internal/services/engagement"
	"psychic-homily-backend/internal/services/enrich"
	exploresvc "psychic-homily-backend/internal/services/explore"
	"psychic-homily-backend/internal/services/geo"
	"psychic-homily-backend/internal/services/imageenrich"
	"psychic-homily-backend/internal/services/indexnow"
	"psychic-homily-backend/internal/services/mbadapter"
	"psychic-homily-backend/internal/services/notification"
	"psychic-homily-backend/internal/services/pagerefresh"
	"psychic-homily-backend/internal/services/pipeline"
	"psychic-homily-backend/internal/services/ratelimit"
	"psychic-homily-backend/internal/services/sentrywatch"
	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/services/signupsteps"
	"psychic-homily-backend/internal/services/sourceregistry"
	usersvc "psychic-homily-backend/internal/services/user"
	"psychic-homily-backend/internal/services/visitoractions"
	"psychic-homily-backend/internal/utils"
)

// ServiceContainer eagerly creates all services once at startup.
// Exported fields — no getters needed for a simple data-holding struct.
type ServiceContainer struct {
	// DB-only leaf services
	AdminStats  *adminsvc.AdminStatsService
	Analytics   *adminsvc.AnalyticsService
	APIToken    *adminsvc.APITokenService
	DataQuality *adminsvc.DataQualityService
	Revision    *adminsvc.RevisionService
	// ShowVisibility answers "may this caller see this show at all" for every
	// route that serves a show's content by id. One instance, so the rule the
	// detail route enforces and the rule its sub-resources enforce cannot drift
	// (PSY-1939).
	ShowVisibility         *shared.ShowVisibilityService
	PendingEdit            *adminsvc.PendingEditService
	Charts                 *catalog.ChartsService
	Artist                 *catalog.ArtistService
	ContributorProfile     *usersvc.ContributorProfileService
	AuditLog               *adminsvc.AuditLogService
	Explore                *exploresvc.ExploreService
	GraphOverview          *catalog.GraphOverviewService
	EntityExistence        *catalog.EntityExistenceService
	Sitemap                *catalog.SitemapService
	Bookmark               *engagement.BookmarkService
	Calendar               *engagement.CalendarService
	VenueCalendar          *engagement.VenueCalendarService
	SceneCalendar          *engagement.SceneCalendarService
	ShowCalendar           *engagement.ShowCalendarService
	Collection             *community.CollectionService
	Request                *community.RequestService
	EntityRequest          *community.EntityRequestService
	EntityRequestFulfiller *community.EntityRequestFulfiller
	Tag                    *catalog.TagService
	ArtistRelationship     *catalog.ArtistRelationshipService
	Scene                  *catalog.SceneService
	Comment                *engagement.CommentService
	CommentVote            *engagement.CommentVoteService
	CommentSubscription    *engagement.CommentSubscriptionService
	CommentNotification    *engagement.CommentNotificationService
	Follow                 *engagement.FollowService
	Festival               *catalog.FestivalService
	FestivalIntelligence   *catalog.FestivalIntelligenceService
	Label                  *catalog.LabelService
	Release                *catalog.ReleaseService
	SavedRelease           *engagement.SavedReleaseService
	SavedShow              *engagement.SavedShowService
	SignupSteps            *signupsteps.Recorder
	VisitorActions         *visitoractions.Recorder
	Show                   *catalog.ShowService
	ShowReport             *adminsvc.ShowReportService
	EntityReport           *adminsvc.EntityReportService
	User                   *usersvc.UserService
	ActiveDays             *usersvc.ActiveDayRecorder
	Leaderboard            *usersvc.LeaderboardService
	Radio                  *catalog.RadioService
	RadioFetch             *catalog.RadioFetchService
	RelationshipDerivation *catalog.RelationshipDerivationService
	Venue                  *catalog.VenueService
	SourceConfig           *sourceregistry.SourceConfigService
	AIExtractionThrottle   *ratelimit.AIExtractionThrottleService
	StreamingWorklist      *pipeline.StreamingWorklistService
	DiscoverMusic          *pipeline.DiscoverMusicService
	LinkSuggestion         *pipeline.LinkSuggestionService

	// Config-only services
	Discord            *notification.DiscordService
	Email              *notification.EmailService
	NotificationFilter *notification.NotificationFilterService

	// No-param services
	PasswordValidator *auth.PasswordValidator

	// DB + Config composite services
	Auth                   *auth.AuthService
	JWT                    *auth.JWTService
	AppleAuth              *auth.AppleAuthService
	Extraction             *pipeline.ExtractionService
	WebAuthn               *auth.WebAuthnService // nil if init fails (passkeys optional)
	ChallengeSweep         *auth.ChallengeSweep  // non-nil even when WebAuthn is nil
	SignupChallengeSweep   *auth.ChallengeSweep  // non-nil even when WebAuthn is nil
	AuthEmailOutbox        *auth.AuthEmailOutbox
	Cleanup                *adminsvc.CleanupService
	DataSync               *adminsvc.DataSyncService
	Discovery              *pipeline.DiscoveryService
	Reminder               *engagement.ReminderService
	Enrichment             *pipeline.EnrichmentService
	EnrichmentWorker       *pipeline.EnrichmentWorker
	ImageEnrichSweep       *imageenrich.ImageEnrichmentSweep
	ArtistLocationSweep    *enrich.ArtistLocationSweep
	ArtistDiscographySweep *discography.ArtistDiscographySweep
	ArtistLinksSweep       *enrich.ArtistLinksSweep
	ReleaseLinksSweep      *enrich.ReleaseLinksSweep
	StreetGeocodeSweep     *catalog.StreetGeocodeSweep
	VenueTimezoneSweep     *catalog.VenueTimezoneSweep
	RadioTracksRebuild     *catalog.RadioTracksRebuildLoop
	RadioTracks            *catalog.RadioTracksReader
	RadioCandidates        *catalog.RadioCandidatesReader
	ImageEnrichOutbox      *imageenrich.ImageEnrichOutboxPoller
	// PSY-1894: drains show_notify_queue so ingest-created shows fire follower
	// notifications, not just admin-approved ones.
	ShowNotifyOutbox *notification.ShowNotifyOutboxPoller
	// PSY-1895: delivers coalesced venue new-show alerts once a venue-day's batch
	// has gone quiet. Accrual happens inside MatchAndNotify; this is the half
	// that resolves followers and sends.
	VenueAlertFlush *notification.VenueAlertFlushPoller
	// Delivers the weekly per-user artist new-release roundup once a week bucket
	// has closed. Accrual happens inside the release create funnel in
	// services/catalog; this is the half that resolves followers and delivers.
	ReleaseDigestFlush *notification.WeeklyDigestFlushPoller
	// The same for the labels a user follows, for those who turned it on.
	// Accrual happens where a label is put on a release.
	LabelDigestFlush *notification.WeeklyDigestFlushPoller
	AutoPromotion      *adminsvc.AutoPromotionService
	// PSY-350: weekly collection-subscription digest emails (opt-IN).
	CollectionDigest *engagement.CollectionDigestService
	// PSY-1342: weekly followed-scenes digest emails (opt-IN).
	SceneDigest *engagement.SceneDigestService
	// PSY-1612: reports background loops that have stopped running. Watches every
	// service above that owns a scheduled loop.
	SweepHealthCheck *shared.SweepHealthCheck
	// IndexNow submits changed public URLs to IndexNow. Nil when it is off,
	// with the reason in IndexNowOffReason.
	IndexNow          *indexnow.Pinger
	IndexNowOffReason string
	// PageRefresh sends page_refresh_queue's facts to the frontend so cached
	// pages re-render. Always built; without usable settings it stands down
	// and only expires and prunes the queue.
	PageRefresh *pagerefresh.Sender
	// SentryWatch posts Discord notices for new, returning and spiking Sentry
	// problems. Nil when it is off, with the reason in SentryWatchOffReason.
	SentryWatch          *sentrywatch.Watcher
	SentryWatchOffReason string
}

// NewServiceContainer creates all services once. WebAuthn failure is non-fatal
// (passkeys are optional) — all other services are infallible constructors.
func NewServiceContainer(database *gorm.DB, cfg *config.Config) *ServiceContainer {
	// Durable run state for the periodic background loops, installed before any
	// service is constructed so no loop can start without it.
	//
	// It is a process-wide default rather than a constructor argument on each of
	// the twenty-odd background services on purpose: making persistence opt-in
	// per service would recreate the very failure it fixes, where correct
	// scheduling depended on every future caller remembering to ask for it.
	shared.SetDefaultRunStore(shared.NewGormRunStore(database))

	// WebAuthn may fail — log warning, store nil
	webauthnService, err := auth.NewWebAuthnService(database, cfg)
	if err != nil {
		log.Printf("Warning: WebAuthn service init failed (passkeys disabled): %v", err)
	}

	signupSteps := signupsteps.NewRecorder(database)
	savedShow := engagement.NewSavedShowService(database)
	savedShow.SetSignupSteps(signupSteps)
	follow := engagement.NewFollowService(database)
	follow.SetSignupSteps(signupSteps)
	email := notification.NewEmailService(cfg)
	userService := usersvc.NewUserService(database)

	// Shared catalog services. extraction backs the ShowHandler AI
	// show-from-text path; discovery powers the external discovery-app import.
	artist := catalog.NewArtistService(database)
	venue := catalog.NewVenueService(database)
	extraction := pipeline.NewExtractionService(database, cfg, artist, venue)
	discovery := pipeline.NewDiscoveryService(database, venue)
	sourceConfig := sourceregistry.NewSourceConfigService(database)

	// Auth services — created first so we can share the JWT service with AppleAuth.
	jwtService := auth.NewJWTService(database, cfg, userService)

	discord := notification.NewDiscordService(cfg)

	// PSY-1208: ONE shared MusicBrainz client across discovery + enrichment.
	// MusicBrainz blocks for exceeding ~1 req/s/IP; two independent clients (one
	// per service) each have their own throttle and could combine for ~2 req/s.
	// Injecting the same instance into both services routes ALL MB calls through
	// a single mutex-serialized throttle, enforcing a true ~1 req/s process-wide.
	//
	// Every MusicBrainz user gets mbClient or its own mbClient.WithDeclineRetry(),
	// views of the one client sharing one pace and one decline back-off. mbClient
	// never waits on the back-off or retries: it is for work inside an HTTP
	// request, for queue workers whose claims have a reclaim deadline, and for
	// fire-and-forget hooks on context.Background(), whose misses a sweep
	// retries, at the latest after its re-attempt window. A WithDeclineRetry
	// view waits out the back-off and retries declined requests: it is for
	// sweeps and scheduled passes. Each loop gets its own, and the relations
	// adapter takes one per pass, because a view stops retrying after its own
	// requests keep giving up.
	mbClient := pipeline.NewMusicBrainzClient()

	// Enrichment service. The SeatGeek client ID is optional. Its worker holds
	// enrichment_queue claims across MusicBrainz calls, so it takes mbClient.
	enrichmentSvc := pipeline.NewEnrichmentService(database, artist, cfg.SeatGeek.ClientID, mbClient)
	enrichmentWorker := pipeline.NewEnrichmentWorker(enrichmentSvc)

	// PSY-1246/1247/1266: the image-enrichment subsystem. Two Enrichers over views of
	// the one client drive the two triggers: the Phase-A sweep (backfill ticker) waits
	// out declines; the Phase-B outbox poller (prompt on-create) holds claims with a
	// reclaim deadline, so it never waits on a back-off and the sweep retries its misses.
	imageEnricher := imageenrich.NewEnricher(database, mbClient.WithDeclineRetry(), cfg.Discogs.Token)
	imageEnrichSweep := imageenrich.NewImageEnrichmentSweep(database, imageEnricher)
	imageOutboxEnricher := imageenrich.NewEnricher(database, mbClient, cfg.Discogs.Token)
	imageEnrichOutbox := imageenrich.NewImageEnrichOutboxPoller(database, imageOutboxEnricher)

	// PSY-1894: the show-notify outbox poller drains show_notify_queue and runs the
	// SAME MatchAndNotify the admin approve handlers run, so ingest-created shows
	// reach subscribers instead of only admin-approved ones. It is handed the very
	// instance the handlers hold — one implementation of "who wants this show", not
	// a second copy that could drift.
	notificationFilter := notification.NewNotificationFilterService(database, email, cfg.JWT.SecretKey, cfg.Email.FrontendURL, cfg.BackendOrigin())
	showNotifyOutbox := notification.NewShowNotifyOutboxPoller(database, notificationFilter)

	// PSY-1895: the venue-alert flush poller is handed the SAME
	// notificationFilter instance for the same reason the outbox is. Accrual runs
	// inside that service's MatchAndNotify and the flush reads what accrual
	// wrote, so a second instance would be two implementations of one batch.
	venueAlertFlush := notification.NewVenueAlertFlushPoller(notificationFilter)

	// The release-digest flush reads what the release create funnel accrues, and
	// delivers through the same notificationFilter instance the inbox reads.
	releaseDigestFlush := notification.NewReleaseDigestFlushPoller(notificationFilter)
	labelDigestFlush := notification.NewLabelDigestFlushPoller(notificationFilter)

	// PSY-1250: artist-location sweep (Phase A). Uses its own retrying view, so its MusicBrainz
	// traffic stays under the one ~1 req/s throttle; a fresh Bandcamp resolver
	// (stateless, no global rate limit) handles the fallback.
	locationBandcamp := catalog.NewBandcampProfileResolver()
	artistLocationSweep := enrich.NewArtistLocationSweep(database, locationBandcamp, mbClient.WithDeclineRetry())

	// PSY-1291: artist-discography sweep (Phase A). Uses its own retrying view, so MusicBrainz
	// browse stays under the one ~1 req/s throttle.
	coverArtClient := catalog.NewCoverArtArchiveClient()
	artistDiscographySweep := discography.NewArtistDiscographySweep(database, mbClient.WithDeclineRetry(), coverArtClient)

	// PSY-1292 (Phase B): eager discography import when musicbrainz_artist_id is first
	// written. NB the flag is shared with the Phase-A sweep on purpose — ENABLE_ARTIST_
	// DISCOGRAPHY_SWEEP is the discography-enrichment FEATURE switch, so =1 turns on BOTH
	// the nightly sweep AND these per-MBID-stamp imports (off the request goroutine).
	if os.Getenv("ENABLE_ARTIST_DISCOGRAPHY_SWEEP") == "1" {
		shared.OnArtistMBIDStamped = func(artistID uint) {
			shared.GoSafe(context.Background(), "artist_discography_on_mbid", func() {
				if _, err := discography.ImportArtistDiscographyByID(
					context.Background(), database, mbClient, coverArtClient, artistID,
				); err != nil {
					log.Printf("on-mbid discography import failed for artist %d: %v", artistID, err)
				}
			})
		}
	}

	// PSY-1279: artist-links sweep (Phase A). Uses its own retrying view; auto-applies
	// fill-when-empty via ArtistService.UpdateArtist.
	artistLinksSweep := enrich.NewArtistLinksSweep(database, mbClient.WithDeclineRetry(), artist)

	// PSY-1251 (Phase B): on-create location/MBID enrichment for interactively-created
	// artists. NB the flag is shared with the Phase-A sweep on purpose — ENABLE_ARTIST_
	// LOCATION_SWEEP is the location-enrichment FEATURE switch, so =1 turns on BOTH the
	// nightly sweep AND these per-create MusicBrainz calls (off the request goroutine).
	// Off by default → the hook stays nil and CreateArtist's call is a no-op; the sweep
	// is the durability backstop, so this only adds promptness.
	if os.Getenv("ENABLE_ARTIST_LOCATION_SWEEP") == "1" {
		artist.SetLocationEnricher(func(artistID uint) {
			// Fire-and-forget: log a genuine DB/load failure (the sweep retries the row);
			// the no-op cases (gone / located / miss) return nil.
			if err := enrich.EnrichArtistLocationByID(database, locationBandcamp, mbClient, artistID); err != nil {
				log.Printf("on-create location enrich failed for artist %d: %v", artistID, err)
			}
		})
	}

	// Wire enrichment queuing into discovery service (fire-and-forget after imports)
	discovery.SetEnrichmentService(enrichmentSvc)

	revisionSvc := adminsvc.NewRevisionService(database)
	radioSvc := catalog.NewRadioService(database)
	shared.OnRadioArtistNameRematch = radioSvc.ScheduleRematchForArtistName
	shared.OnRadioLabelNameRematch = radioSvc.ScheduleRematchForLabelName
	artistRelSvc := catalog.NewArtistRelationshipService(database)
	// The nightly pass and the admin-triggered pass run outside any request;
	// the adapter gives each pass its own retrying view. It takes the plain
	// client, not a WithDeclineRetry view: its send-once lookups use the
	// client as given.
	// The switch leaves the client unset, which makes both passes skip.
	if !shared.EnvServiceDisabled(contracts.MusicBrainzArtistLinksDisableFlag) {
		artistRelSvc.SetArtistRelsClient(mbadapter.NewArtistRelsAdapter(mbClient))
	} else {
		log.Printf("%s=1: relationship derivation starts without its MusicBrainz client", contracts.MusicBrainzArtistLinksDisableFlag)
	}

	// PSY-997: entity_requests creation queue + its fulfillment adapter. The
	// fulfiller composes the catalog create services so the admin decide-approve
	// handler can create the entity from an approved request's payload.
	labelSvc := catalog.NewLabelService(database)
	releaseSvc := catalog.NewReleaseService(database)
	savedRelease := engagement.NewSavedReleaseService(database, releaseSvc)
	savedRelease.SetSignupSteps(signupSteps)
	festivalSvc := catalog.NewFestivalService(database)
	showSvc := catalog.NewShowService(database)
	entityRequestSvc := community.NewEntityRequestService(database)
	entityRequestFulfiller := community.NewEntityRequestFulfiller(artist, venue, labelSvc, releaseSvc, festivalSvc, showSvc)

	// PSY-1544: scheduled street-geocode reconciler. MUST take the SAME
	// geo.DefaultNominatim() singleton the venue service's inline geocoding
	// uses (NewVenueService wires it) — the OSM 1 req/s budget lives on the
	// client, so a second instance would double the process's request rate.
	streetGeocodeSweep := catalog.NewStreetGeocodeSweep(database, geo.DefaultNominatim())
	venueTimezoneSweep := catalog.NewVenueTimezoneSweep(database)

	// PSY-1316: release-links sweep (Phase A). Uses its own retrying view; auto-applies
	// fill-when-empty via ReleaseService.AddExternalLinkWithSource
	// (source=mb_backfill).
	releaseLinksSweep := enrich.NewReleaseLinksSweep(database, mbClient.WithDeclineRetry(), releaseSvc)

	// PSY-289: wire the comment notifier into the comment service so new
	// comments fan out notification emails fire-and-forget.
	commentSvc := engagement.NewCommentService(database, utils.NewMarkdownRenderer())
	commentNotificationSvc := engagement.NewCommentNotificationService(database, email, cfg.JWT.SecretKey, cfg.Email.FrontendURL, cfg.BackendOrigin())
	commentSvc.SetNotifier(commentNotificationSvc)

	// PSY-354: collections get tag support via the polymorphic entity_tags
	// system. Wire the tag service into the collection service so curators
	// can apply/remove tags + the get/list responses can surface chips.
	collectionSvc := community.NewCollectionService(database)
	tagSvc := catalog.NewTagService(database)
	// Shared instance: also injected into the scene digest service (PSY-1342)
	// for its per-scene content queries.
	sceneSvc := catalog.NewSceneService(database)
	collectionSvc.SetTagService(tagSvc)

	exploreService := exploresvc.NewExploreService(database)

	sitemapSvc := catalog.NewSitemapService(database)
	indexNow, indexNowOffReason := indexnow.New(database, sitemapSvc, cfg.Email.FrontendURL)
	sentryWatch, sentryWatchOffReason := sentrywatch.New(database, discord)

	// PSY-1190: a trusted/community pending edit that sets an artist's
	// social.bandcamp applies via a direct UPDATE in ApprovePendingEdit, bypassing
	// ArtistService.UpdateArtist's profile→embed resolver. Inject the artist
	// service so the approval flow can resolve a newly-set profile root into the
	// bandcamp_embed_url (fill-when-empty).
	pendingEditSvc := adminsvc.NewPendingEditService(database, revisionSvc, email, cfg.Email.FrontendURL, cfg.BackendOrigin(), cfg.JWT.SecretKey)
	pendingEditSvc.SetBandcampFiller(artist)

	return &ServiceContainer{
		// DB-only leaf services
		AdminStats:             adminsvc.NewAdminStatsService(database),
		Analytics:              adminsvc.NewAnalyticsService(database),
		APIToken:               adminsvc.NewAPITokenService(database),
		DataQuality:            adminsvc.NewDataQualityService(database),
		Revision:               revisionSvc,
		ShowVisibility:         shared.NewShowVisibilityService(database),
		PendingEdit:            pendingEditSvc,
		Charts:                 catalog.NewChartsService(database),
		Artist:                 artist,
		ContributorProfile:     usersvc.NewContributorProfileService(database),
		AuditLog:               adminsvc.NewAuditLogService(database),
		Explore:                exploreService,
		GraphOverview:          catalog.NewGraphOverviewService(database),
		EntityExistence:        catalog.NewEntityExistenceService(database, sceneSvc),
		Sitemap:                sitemapSvc,
		Bookmark:               engagement.NewBookmarkService(database),
		Calendar:               engagement.NewCalendarService(database, savedShow),
		VenueCalendar:          engagement.NewVenueCalendarService(database, venue),
		SceneCalendar:          engagement.NewSceneCalendarService(database, sceneSvc),
		ShowCalendar:           engagement.NewShowCalendarService(showSvc),
		Collection:             collectionSvc,
		Request:                community.NewRequestService(database),
		EntityRequest:          entityRequestSvc,
		EntityRequestFulfiller: entityRequestFulfiller,
		Tag:                    tagSvc,
		ArtistRelationship:     artistRelSvc,
		Scene:                  sceneSvc,
		Comment:                commentSvc,
		CommentVote:            engagement.NewCommentVoteService(database),
		CommentSubscription:    engagement.NewCommentSubscriptionService(database),
		CommentNotification:    commentNotificationSvc,
		Follow:                 follow,
		Festival:               festivalSvc,
		FestivalIntelligence:   catalog.NewFestivalIntelligenceService(database),
		Label:                  labelSvc,
		Release:                releaseSvc,
		SavedRelease:           savedRelease,
		SavedShow:              savedShow,
		SignupSteps:            signupSteps,
		VisitorActions:         visitoractions.NewRecorder(database),
		Show:                   showSvc,
		ShowReport:             adminsvc.NewShowReportService(database),
		EntityReport:           adminsvc.NewEntityReportService(database),
		User:                   userService,
		ActiveDays:             usersvc.NewActiveDayRecorder(database),
		Leaderboard:            usersvc.NewLeaderboardService(database),
		Radio:                  radioSvc,
		RadioFetch:             catalog.NewRadioFetchService(radioSvc, discord),
		RelationshipDerivation: catalog.NewRelationshipDerivationService(artistRelSvc),
		Venue:                  venue,
		SourceConfig:           sourceConfig,
		AIExtractionThrottle:   ratelimit.NewAIExtractionThrottleService(database),
		StreamingWorklist:      pipeline.NewStreamingWorklistService(database),
		DiscoverMusic:          pipeline.NewDiscoverMusicService(database, mbClient),
		// PSY-1199: the link-suggestion accept path reuses the artist write path
		// (UpdateArtist → bandcamp/spotify setters + PSY-1190 resolver), so it
		// takes the already-constructed artist service.
		LinkSuggestion: pipeline.NewLinkSuggestionService(database, artist),

		// Config-only services
		Discord:            discord,
		Email:              email,
		NotificationFilter: notificationFilter,

		// No-param services
		PasswordValidator: auth.NewPasswordValidator(),

		// DB + Config composite services
		Auth:                   auth.NewAuthService(database, cfg, userService),
		JWT:                    jwtService,
		AppleAuth:              auth.NewAppleAuthService(database, cfg, jwtService),
		Extraction:             extraction,
		WebAuthn:               webauthnService,
		ChallengeSweep:         auth.NewChallengeSweep(database),
		SignupChallengeSweep:   auth.NewSignupChallengeSweep(database),
		AuthEmailOutbox:        auth.NewAuthEmailOutbox(database, userService, jwtService, email),
		Cleanup:                adminsvc.NewCleanupService(database, userService),
		DataSync:               adminsvc.NewDataSyncService(database),
		Discovery:              discovery,
		Reminder:               engagement.NewReminderService(database, email, cfg),
		Enrichment:             enrichmentSvc,
		EnrichmentWorker:       enrichmentWorker,
		ImageEnrichSweep:       imageEnrichSweep,
		ImageEnrichOutbox:      imageEnrichOutbox,
		ShowNotifyOutbox:       showNotifyOutbox,
		VenueAlertFlush:        venueAlertFlush,
		ReleaseDigestFlush:     releaseDigestFlush,
		LabelDigestFlush:       labelDigestFlush,
		ArtistLocationSweep:    artistLocationSweep,
		ArtistDiscographySweep: artistDiscographySweep,
		ArtistLinksSweep:       artistLinksSweep,
		ReleaseLinksSweep:      releaseLinksSweep,
		StreetGeocodeSweep:     streetGeocodeSweep,
		VenueTimezoneSweep:     venueTimezoneSweep,
		RadioTracksRebuild:     catalog.NewRadioTracksRebuildLoop(database),
		RadioTracks:            catalog.NewRadioTracksReader(database),
		RadioCandidates:        catalog.NewRadioCandidatesReader(database),
		AutoPromotion:          adminsvc.NewAutoPromotionService(database, email, cfg.BackendOrigin(), cfg.JWT.SecretKey),
		CollectionDigest:       engagement.NewCollectionDigestService(database, email, cfg),
		SceneDigest:            engagement.NewSceneDigestService(database, email, sceneSvc, cfg),
		SweepHealthCheck:       shared.NewSweepHealthCheck(database),
		IndexNow:               indexNow,
		IndexNowOffReason:      indexNowOffReason,
		PageRefresh:            pagerefresh.New(database),
		SentryWatch:            sentryWatch,
		SentryWatchOffReason:   sentryWatchOffReason,
	}
}
