package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/getsentry/sentry-go"
	"gorm.io/gorm"

	"psychic-homily-backend/db"
	adminm "psychic-homily-backend/internal/models/admin"
	authm "psychic-homily-backend/internal/models/auth"
	catalogm "psychic-homily-backend/internal/models/catalog"
	engagementsvc "psychic-homily-backend/internal/services/engagement"
	"psychic-homily-backend/internal/services/shared"
)

// Default cleanup interval (24 hours)
const DefaultCleanupInterval = 24 * time.Hour

// Tag prune defaults (Gazelle-style downvote auto-prune for entity_tags).
const (
	DefaultTagPruneInterval = 1 * time.Hour
	// Strict inequality on downs > ups — ties stay. Gazelle precedent requires ≥2 downs.
	MinDownvotesToPrune = 2
)

// Audit log action name for tag prune cycles (system-initiated, ActorID nil).
const AuditActionPruneDownvotedTags = "prune_downvoted_tags"

// cleanupUserService is the minimal interface CleanupService needs from UserService.
type cleanupUserService interface {
	GetExpiredDeletedAccounts() ([]authm.User, error)
	// PermanentlyDeleteUser reports false, with no error, for an account that is
	// no longer due.
	PermanentlyDeleteUser(userID uint) (bool, error)
}

// CleanupService handles background cleanup tasks
type CleanupService struct {
	db               *gorm.DB
	userService      cleanupUserService
	interval         time.Duration
	tagPruneInterval time.Duration
	tagPruneEnabled  bool
	tagPruneDryRun   bool
	stopCh           chan struct{}
	wg               sync.WaitGroup
	logger           *slog.Logger
}

// NewCleanupService creates a new cleanup service.
// userSvc must implement GetExpiredDeletedAccounts and PermanentlyDeleteUser.
func NewCleanupService(database *gorm.DB, userSvc cleanupUserService) *CleanupService {
	if database == nil {
		database = db.GetDB()
	}

	interval := DefaultCleanupInterval
	if envInterval := os.Getenv("CLEANUP_INTERVAL_HOURS"); envInterval != "" {
		if hours, err := strconv.Atoi(envInterval); err == nil && hours > 0 {
			interval = time.Duration(hours) * time.Hour
		}
	}

	tagPruneInterval := DefaultTagPruneInterval
	if envInterval := os.Getenv("TAG_PRUNE_INTERVAL_HOURS"); envInterval != "" {
		if hours, err := strconv.Atoi(envInterval); err == nil && hours > 0 {
			tagPruneInterval = time.Duration(hours) * time.Hour
		}
	}

	tagPruneEnabled := true
	if v := os.Getenv("TAG_PRUNE_ENABLED"); v != "" {
		if parsed, err := strconv.ParseBool(v); err == nil {
			tagPruneEnabled = parsed
		}
	}

	tagPruneDryRun := false
	if v := os.Getenv("TAG_PRUNE_DRY_RUN"); v != "" {
		if parsed, err := strconv.ParseBool(v); err == nil {
			tagPruneDryRun = parsed
		}
	}

	return &CleanupService{
		db:               database,
		userService:      userSvc,
		interval:         interval,
		tagPruneInterval: tagPruneInterval,
		tagPruneEnabled:  tagPruneEnabled,
		tagPruneDryRun:   tagPruneDryRun,
		stopCh:           make(chan struct{}),
		logger:           slog.Default(),
	}
}

// Start begins the background cleanup job.
//
// Account cleanup and tag prune run on two independent goroutines (one
// per ticker) so a panic in one cycle can't take down the other.
func (s *CleanupService) Start(ctx context.Context) {
	s.wg.Add(1)
	go s.runCleanupLoop(ctx)
	s.wg.Add(1)
	go s.runTagPruneLoop(ctx)
	s.logger.Info("account cleanup service started",
		"interval_hours", s.interval.Hours(),
		"tag_prune_enabled", s.tagPruneEnabled,
		"tag_prune_dry_run", s.tagPruneDryRun,
		"tag_prune_interval_hours", s.tagPruneInterval.Hours(),
	)
}

// Stop gracefully stops the cleanup service.
// Both loops watch the same stopCh, so one close drains both.
func (s *CleanupService) Stop() {
	close(s.stopCh)
	s.wg.Wait()
	s.logger.Info("account cleanup service stopped")
}

// runCleanupLoop runs the account cleanup cycle on its own ticker.
func (s *CleanupService) runCleanupLoop(ctx context.Context) {
	defer s.wg.Done()
	shared.RunScheduledLoop(ctx, shared.LoopConfig{
		Name:      "cleanup_accounts",
		Interval:  s.interval,
		StopCh:    s.stopCh,
		RunAtBoot: true,
	}, func(c context.Context) {
		purged, purgeErr := s.runCleanupCycle()
		sweepErr := s.runRetiredCalendarLinkSweep(c)
		// One report for both halves: the last ReportCycle call wins, so two
		// calls would let one half's outcome hide the other's. The count is
		// the accounts.
		shared.ReportCycle(c, purged, errors.Join(purgeErr, sweepErr))
	})
}

// runRetiredCalendarLinkSweep deletes the retired calendar links no longer
// remembered (engagementsvc.ForgetExpiredRetiredLinks). It runs here, on the
// daily loop, so the deletion never runs inside the transactions that retire
// links, which include signing out everywhere and password resets.
func (s *CleanupService) runRetiredCalendarLinkSweep(ctx context.Context) error {
	if s.db == nil {
		return nil
	}
	deleted, err := engagementsvc.ForgetExpiredRetiredLinks(ctx, s.db, time.Now())
	if err != nil {
		shared.LogCycleFailure(s.logger, "retired calendar link sweep failed", err, "deleted", deleted)
		return fmt.Errorf("retired calendar link sweep: %w", err)
	}
	s.logger.Info("retired calendar link sweep completed", "deleted", deleted)
	return nil
}

// runTagPruneLoop runs the entity-tags prune cycle on its own ticker.
func (s *CleanupService) runTagPruneLoop(ctx context.Context) {
	defer s.wg.Done()
	shared.RunScheduledLoop(ctx, shared.LoopConfig{
		Name:      "cleanup_tag_prune",
		Interval:  s.tagPruneInterval,
		StopCh:    s.stopCh,
		RunAtBoot: true,
	}, func(c context.Context) {
		s.runTagPruneCycle(c)
	})
}

// runCleanupCycle purges every account past the recovery grace period and
// returns how many it purged. One account that fails does not stop the others.
//
// A failure means an account the privacy policy promises to delete is still
// here, so it goes to Sentry on the first cycle rather than waiting for the
// loop's failure streak.
func (s *CleanupService) runCleanupCycle() (int, error) {
	s.logger.Info("starting account cleanup cycle")

	expiredAccounts, err := s.userService.GetExpiredDeletedAccounts()
	if err != nil {
		s.logger.Error("failed to get expired deleted accounts",
			"error", err,
		)
		err = fmt.Errorf("list accounts to purge: %w", err)
		captureAccountPurgeFailure("list-failed", err, nil)
		return 0, err
	}

	if len(expiredAccounts) == 0 {
		s.logger.Info("no expired accounts to purge")
		return 0, nil
	}

	s.logger.Info("found expired accounts to purge",
		"count", len(expiredAccounts),
	)

	purgedCount, skippedCount := 0, 0
	var failedIDs []uint
	var failures []error
	for _, account := range expiredAccounts {
		deletedAt := ""
		if account.DeletedAt != nil {
			deletedAt = account.DeletedAt.Format(time.RFC3339)
		}

		s.logger.Info("purging expired account",
			"user_id", account.ID,
			"deleted_at", deletedAt,
		)

		purged, err := s.userService.PermanentlyDeleteUser(account.ID)
		if err != nil {
			s.logger.Error("failed to permanently delete user",
				"user_id", account.ID,
				"error", err,
			)
			failedIDs = append(failedIDs, account.ID)
			failures = append(failures, fmt.Errorf("purge account %d: %w", account.ID, err))
			continue
		}
		if !purged {
			skippedCount++
			s.logger.Info("account no longer due for purge",
				"user_id", account.ID,
			)
			continue
		}

		purgedCount++
		s.logger.Info("successfully purged account",
			"user_id", account.ID,
		)
	}

	s.logger.Info("account cleanup cycle completed",
		"total_expired", len(expiredAccounts),
		"purged", purgedCount,
		"skipped", skippedCount,
		"failed", len(failures),
	)

	err = errors.Join(failures...)
	if err != nil {
		captureAccountPurgeFailure("purge-failed", err, failedIDs)
	}
	return purgedCount, err
}

// captureAccountPurgeFailure sends one Sentry event for a cleanup cycle that
// left accounts behind. It names accounts by id only: an event must never carry
// the email address of a person who asked to be deleted.
func captureAccountPurgeFailure(kind string, err error, accountIDs []uint) {
	sentry.WithScope(func(scope *sentry.Scope) {
		scope.SetTag("service", "account_cleanup")
		scope.SetFingerprint([]string{"account-cleanup", kind})
		if len(accountIDs) > 0 {
			scope.SetExtra("account_ids", fmt.Sprint(accountIDs))
		}
		sentry.CaptureException(err)
	})
}

// RunCleanupNow triggers an immediate cleanup cycle (useful for testing)
func (s *CleanupService) RunCleanupNow() {
	_, _ = s.runCleanupCycle()
}

// RunTagPruneNow triggers an immediate tag prune cycle (useful for testing).
// Returns the number of entity_tags rows deleted (0 in dry-run).
func (s *CleanupService) RunTagPruneNow(ctx context.Context) (int64, error) {
	return s.pruneDownvotedEntityTags(ctx)
}

// runTagPruneCycle performs a single tag prune cycle, writing an audit log entry.
// Audit log errors are logged but never fail the cycle (fire-and-forget).
func (s *CleanupService) runTagPruneCycle(ctx context.Context) {
	if !s.tagPruneEnabled {
		s.logger.Info("tag prune skipped: disabled via TAG_PRUNE_ENABLED")
		return
	}

	s.logger.Info("starting tag prune cycle",
		"dry_run", s.tagPruneDryRun,
		"threshold_min_downs", MinDownvotesToPrune,
	)

	deleted, err := s.pruneDownvotedEntityTags(ctx)
	if err != nil {
		shared.LogCycleFailure(s.logger, "tag prune cycle failed", err)
		return
	}

	s.logger.Info("tag prune cycle completed",
		"deleted_count", deleted,
		"dry_run", s.tagPruneDryRun,
	)

	s.writeTagPruneAuditLog(deleted)
}

// pruneDownvotedEntityTags deletes entity_tags rows whose per-entity vote
// aggregate has downs > ups AND downs >= MinDownvotesToPrune.
// In dry-run mode, returns the count of rows that would be deleted without deleting.
// Only removes the entity-tag application — the tag row in `tags` is untouched.
func (s *CleanupService) pruneDownvotedEntityTags(ctx context.Context) (int64, error) {
	if s.db == nil {
		return 0, nil
	}

	// Strict `v.downs > v.ups` so ties stay; `v.downs >= ?` enforces the minimum.
	//
	// Tier-gated categories are exempt: a crew application is a claim about a
	// named party, and two downvotes is a lower bar than the trusted tier
	// TagService.RemoveTagFromEntity asks for. Every other category stays
	// prunable by votes, on top of that method's own rule. Folded, because
	// tags.category is unconstrained.
	selectSQL := `
		SELECT et.id
		FROM entity_tags et
		JOIN (
			SELECT tag_id, entity_type, entity_id,
			       SUM(CASE WHEN vote = 1 THEN 1 ELSE 0 END) AS ups,
			       SUM(CASE WHEN vote = -1 THEN 1 ELSE 0 END) AS downs
			FROM tag_votes
			GROUP BY tag_id, entity_type, entity_id
		) v ON v.tag_id = et.tag_id
		   AND v.entity_type = et.entity_type
		   AND v.entity_id = et.entity_id
		WHERE v.downs > v.ups AND v.downs >= ?
		  AND NOT EXISTS (
			SELECT 1 FROM tags t
			WHERE t.id = et.tag_id
			  AND LOWER(TRIM(t.category)) = ?
		  )
	`

	if s.tagPruneDryRun {
		var count int64
		if err := s.db.WithContext(ctx).
			Raw("SELECT COUNT(*) FROM ("+selectSQL+") sub", MinDownvotesToPrune, catalogm.TagCategoryCrew).
			Scan(&count).Error; err != nil {
			return 0, err
		}
		return count, nil
	}

	result := s.db.WithContext(ctx).Exec(
		"DELETE FROM entity_tags WHERE id IN ("+selectSQL+")",
		MinDownvotesToPrune, catalogm.TagCategoryCrew,
	)
	if result.Error != nil {
		return 0, result.Error
	}
	return result.RowsAffected, nil
}

// writeTagPruneAuditLog records a tag prune cycle summary in the audit log.
// Fire-and-forget — errors log but never fail the parent operation.
func (s *CleanupService) writeTagPruneAuditLog(deleted int64) {
	if s.db == nil {
		return
	}

	metadata := map[string]interface{}{
		"deleted_count":       deleted,
		"threshold_min_downs": MinDownvotesToPrune,
		"dry_run":             s.tagPruneDryRun,
	}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		s.logger.Error("failed to marshal tag prune audit log metadata", "error", err)
		return
	}

	raw := json.RawMessage(metadataJSON)
	auditLog := adminm.AuditLog{
		ActorID:    nil,
		Action:     AuditActionPruneDownvotedTags,
		EntityType: "entity_tags",
		EntityID:   0,
		Metadata:   &raw,
		CreatedAt:  time.Now().UTC(),
	}

	if err := s.db.Create(&auditLog).Error; err != nil {
		s.logger.Error("failed to write tag prune audit log", "error", err)
	}
}
