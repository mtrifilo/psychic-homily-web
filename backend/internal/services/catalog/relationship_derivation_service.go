package catalog

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

// DefaultDerivationInterval is the default interval for relationship derivation (24 hours).
const DefaultDerivationInterval = 24 * time.Hour

// relationshipDerivationLoopName names the loop in logs and keys its row in
// background_service_runs.
const relationshipDerivationLoopName = "relationship_derivation"

// RelationshipDerivationService is a background service that periodically derives
// artist relationships from show co-occurrences (shared_bills), label
// co-occurrences (shared_label), and MusicBrainz artist-rels (member_of /
// side_project — PSY-1382).
//
// It follows the same Start/Stop pattern as RadioFetchService and other background services.
type RelationshipDerivationService struct {
	relService *ArtistRelationshipService
	interval   time.Duration

	// runAtBoot and runStore feed the loop's LoopConfig and are set only by
	// tests. NewRelationshipDerivationService leaves both zero, which keeps the
	// default schedule: first cycle from persisted run state, through the
	// process-wide run store.
	runAtBoot bool
	runStore  shared.RunStore

	stopCh chan struct{}
	wg     sync.WaitGroup
	logger *slog.Logger
}

// NewRelationshipDerivationService creates a new relationship derivation background service.
// Env vars:
//   - RELATIONSHIP_DERIVATION_INTERVAL_HOURS (default 24)
func NewRelationshipDerivationService(relService *ArtistRelationshipService) *RelationshipDerivationService {
	// PSY-1270: shared env helper (see env.go).
	interval := envPositiveHours("RELATIONSHIP_DERIVATION_INTERVAL_HOURS", DefaultDerivationInterval)

	return &RelationshipDerivationService{
		relService: relService,
		interval:   interval,
		stopCh:     make(chan struct{}),
		logger:     slog.Default(),
	}
}

// Start begins the background derivation service. Cancelling ctx ends a cycle
// in flight.
func (s *RelationshipDerivationService) Start(ctx context.Context) {
	s.wg.Add(1)
	go s.runLoop(ctx)

	s.logger.Info("relationship derivation service started",
		"interval_hours", s.interval.Hours(),
	)
}

// Stop gracefully stops the derivation service and waits for its loop to
// return. Closing the stop channel only prevents the next cycle: a cycle in
// flight ends early only when the context given to Start is cancelled, so a
// caller that wants Stop to return promptly cancels that context first.
func (s *RelationshipDerivationService) Stop() {
	close(s.stopCh)
	s.wg.Wait()
	s.logger.Info("relationship derivation service stopped")
}

// runLoop runs the periodic derivation cycle.
// Unless runAtBoot is set, no cycle runs on the boot path; the admin endpoint
// is used for immediate triggering.
// The first cycle is scheduled from persisted run state; before that,
// shared_bills derivation reached exactly one cycle in the life of production.
func (s *RelationshipDerivationService) runLoop(ctx context.Context) {
	defer s.wg.Done()
	shared.RunScheduledLoop(ctx, shared.LoopConfig{
		Name:      relationshipDerivationLoopName,
		Interval:  s.interval,
		StopCh:    s.stopCh,
		RunAtBoot: s.runAtBoot,
		Store:     s.runStore,
	}, s.RunDerivationCycle)
}

// RunDerivationCycle runs shared_bills, shared_label, and MusicBrainz
// member_of / side_project derivation (PSY-1382), in that order.
//
// Each step starts only while ctx is live; the two shared steps take no
// context, so one that is already running finishes first. The cycle logs
// "relationship derivation cycle complete" only when ctx is live as it
// returns, and "relationship derivation cycle interrupted" otherwise.
func (s *RelationshipDerivationService) RunDerivationCycle(ctx context.Context) {
	start := time.Now()
	s.logger.Info("starting relationship derivation cycle")
	if s.endIfInterrupted(ctx, start) {
		return
	}

	// Derive shared bills (artists who share minShows+ approved shows)
	billsCount, err := s.relService.DeriveSharedBills(contracts.DefaultSharedBillsMinShows)
	if err != nil {
		s.logger.Error("shared bills derivation failed", "error", err)
	} else {
		s.logger.Info("shared bills derivation complete", "upserted", billsCount)
	}
	if s.endIfInterrupted(ctx, start) {
		return
	}

	// Derive shared labels (artists who share minLabels+ labels)
	labelsCount, err := s.relService.DeriveSharedLabels(contracts.DefaultSharedLabelsMinLabels)
	if err != nil {
		s.logger.Error("shared labels derivation failed", "error", err)
	} else {
		s.logger.Info("shared labels derivation complete", "upserted", labelsCount)
	}
	if s.endIfInterrupted(ctx, start) {
		return
	}

	// PSY-1382: member_of / side_project from MusicBrainz artist-rels
	mbResult, err := s.relService.DeriveMusicBrainzArtistRelsWithOptions(ctx,
		MusicBrainzArtistRelsOptions{
			Limit:        mbArtistRelsNightlyArtists,
			ExtraLookups: mbArtistRelsNightlyExtraLookups,
		})
	if err != nil {
		shared.LogCycleFailure(s.logger, "musicbrainz artist-rels derivation failed", err)
	} else {
		s.logger.Info("musicbrainz artist-rels derivation complete",
			"member_of_upserted", mbResult.MemberOfUpserted,
			"side_project_upserted", mbResult.SideProjectUpserted,
			"links_removed", mbResult.LinksRemoved,
			"links_kept_by_other_source", mbResult.LinksKeptByOtherSource,
			"link_removals_withheld", mbResult.LinkRemovalsWithheld,
			"link_removal_failed", mbResult.LinkRemovalFailed,
			"artists_eligible", mbResult.ArtistsEligible,
			"artists_scanned", mbResult.ArtistsScanned,
			"artists_asked", mbResult.ArtistsAsked,
			"extra_lookups", mbResult.ExtraLookups,
			"requests_sent", mbResult.RequestsSent,
			"lookups_failed", mbResult.LookupsFailed,
			"lookups_declined_recovered", mbResult.LookupsDeclinedRecovered,
			"lookup_retries", mbResult.LookupRetries,
			"lookups_gave_up", mbResult.LookupsGaveUp,
			"lookups_not_found", mbResult.LookupsNotFound,
			"lookups_not_attempted", mbResult.LookupsNotAttempted,
			"backoff_wait_ms", mbResult.BackoffWait.Milliseconds(),
			"backoff_wait_limit_reached", mbResult.BackoffWaitLimitReached,
			"lookups_after_wait_limit", mbResult.LookupsAfterWaitLimit,
			"peers_skipped", mbResult.PeersSkipped,
		)
	}
	if s.endIfInterrupted(ctx, start) {
		return
	}

	s.logger.Info("relationship derivation cycle complete",
		"shared_bills_upserted", billsCount,
		"shared_labels_upserted", labelsCount,
		"member_of_upserted", mbResult.MemberOfUpserted,
		"side_project_upserted", mbResult.SideProjectUpserted,
		"duration", time.Since(start),
	)
}

// endIfInterrupted logs the cycle as interrupted and reports true when ctx is
// done. The step lines logged before it say which steps finished.
func (s *RelationshipDerivationService) endIfInterrupted(ctx context.Context, start time.Time) bool {
	err := ctx.Err()
	if err == nil {
		return false
	}
	s.logger.Info("relationship derivation cycle interrupted",
		"error", err,
		"duration", time.Since(start),
	)
	return true
}
