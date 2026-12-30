package pagerefresh

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"sync"
	"time"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/shared"
)

const (
	// LoopName is the loop's name in logs and its background_service_runs
	// primary key.
	LoopName = "page_refresh"

	// interval and settleDelay bound the time from a committed write to its
	// request: a fact is claimable settleDelay after it was recorded, and a
	// run starts every interval, so the wait is at most their sum plus one
	// run's sending time.
	//
	// settleDelay is not needed for visibility (a fact commits with its write,
	// so no run sees it earlier). It exists so the facts of an edit made in
	// several requests a few seconds apart (a release, then its credits and
	// labels) land in one claim and collapse into one entry per slug instead
	// of reaching the frontend as separate requests. It is measured from
	// created_at, the recording transaction's start.
	interval    = 30 * time.Second
	settleDelay = 15 * time.Second

	// claimBatch is how many facts one run claims. Facts collapse per entity
	// and each entity sends one entry per slug, so a full claim is a handful
	// of requests; an account sends one entry per page that names it, up to
	// maxAccountPagesPerKind of each kind.
	claimBatch = 500

	// retryBackoff is the wait before a fact's second attempt; each later
	// attempt waits twice as long as the one before. With the table's
	// default of three attempts a fact is retried for about fifteen minutes
	// before it is marked failed.
	retryBackoff = 5 * time.Minute

	// maxFactAge is how long a pending fact may wait. An older one is finished
	// unsent: by then the page's own cache lifetime has refreshed it.
	maxFactAge = 7 * 24 * time.Hour

	// retention is how long a done or failed fact is kept before it is
	// deleted.
	retention = 7 * 24 * time.Hour

	// runTimeout bounds one run: a few queries, and requests of requestTimeout
	// each. The facts of requests it does not reach go back to pending.
	runTimeout = 5 * time.Minute

	// runLease is how long a run's claim on the loop stays valid; it exceeds
	// runTimeout.
	runLease = 10 * time.Minute

	// staleReclaim is how long a fact may sit in processing before it is
	// returned to pending. It exceeds runTimeout, so a fact still in a live
	// run is never reclaimed.
	staleReclaim = 15 * time.Minute

	// finalizeBudget bounds the writes that record a run's outcome. They run
	// detached from the run's context, so a shutdown mid-run still records
	// what was delivered.
	finalizeBudget = 30 * time.Second
)

// Sentinel last_error values for facts finished without a delivery.
const (
	reasonNoUsableSlug = "not sent: no usable slug"
	reasonStranded     = "stranded in processing after max attempts"
)

var reasonExpired = "not sent: pending longer than " + hours(maxFactAge)

// hours renders d as whole hours, "168h", for a log line or a reason.
func hours(d time.Duration) string {
	return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
}

// readyCondition selects the pending facts a run may claim: recorded at least
// settleDelay ago, and either never attempted or past their backoff. Both
// are measured on the database clock, the clock created_at was stamped by.
const readyCondition = "created_at <= NOW() - make_interval(secs => ?) AND " +
	"(attempts = 0 OR updated_at <= NOW() - make_interval(secs => ? * power(2, attempts - 1)))"

// slugTables names the table each entity type's id points at.
var slugTables = map[string]string{
	catalogm.PageRefreshEntityRelease: "releases",
	catalogm.PageRefreshEntityArtist:  "artists",
	catalogm.PageRefreshEntityLabel:   "labels",
}

// Sender drains page_refresh_queue into page refresh requests.
type Sender struct {
	db    *gorm.DB
	queue *shared.JobQueue[catalogm.PageRefreshQueueItem]
	// client is nil while the sender stands down; standDown says why.
	client    *client
	standDown string

	stopCh chan struct{}
	wg     sync.WaitGroup
	logger *slog.Logger
}

// New returns the sender over database, configured from the environment. It
// always returns a sender: one whose settings are missing or unusable stands
// down, sending nothing while still expiring and pruning facts.
func New(database *gorm.DB) *Sender {
	s, standDown := settingsFromEnv(os.Getenv)
	return newSender(database, s, standDown, slog.Default())
}

// Disabled reports whether DisableEnvVar switches the loop off.
func Disabled() bool {
	return shared.EnvServiceDisabled(DisableEnvVar)
}

func newSender(database *gorm.DB, s settings, standDown string, logger *slog.Logger) *Sender {
	sender := &Sender{
		db: database,
		queue: shared.NewJobQueue[catalogm.PageRefreshQueueItem](database, "page refresh queue",
			shared.QueueStatuses{
				Pending:    catalogm.PageRefreshStatusPending,
				Processing: catalogm.PageRefreshStatusProcessing,
				Failed:     catalogm.PageRefreshStatusFailed,
				Terminal:   []string{catalogm.PageRefreshStatusDone, catalogm.PageRefreshStatusFailed},
			}, logger),
		standDown: standDown,
		stopCh:    make(chan struct{}),
		logger:    logger,
	}
	if standDown == "" {
		sender.client = newClient(s)
	}
	return sender
}

// Start begins the loop and says once whether it will send.
func (s *Sender) Start(ctx context.Context) {
	if s.client == nil {
		s.logger.Warn("page refresh sender standing down: it sends nothing, "+
			"finishes pending facts unsent after "+hours(maxFactAge)+
			" and deletes finished facts after "+hours(retention),
			"reason", s.standDown)
	} else {
		s.logger.Info("page refresh sender started",
			"interval", interval,
			"settle_delay", settleDelay,
			"endpoint", s.client.settings.endpoint,
			"vercel_bypass", s.client.settings.bypass != "",
		)
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		shared.RunScheduledLoop(ctx, s.loopConfig(), s.runCycle)
	}()
}

// loopConfig sets Store explicitly: the interval is below the run-state
// persistence threshold, and without a store the loop keeps no run row and
// the overdue check cannot see it. RunAtBoot is set because with a store a
// loop that is overdue at boot (as this one is after almost every restart)
// otherwise waits for a catch-up stagger slot, which delays the first send by
// a minute or more and pushes every loop that starts after it back by one
// slot.
func (s *Sender) loopConfig() shared.LoopConfig {
	return shared.LoopConfig{
		Name:      LoopName,
		Interval:  interval,
		StopCh:    s.stopCh,
		RunAtBoot: true,
		Store:     shared.DefaultRunStore(),
		RunLease:  runLease,
	}
}

// Stop stops the loop and waits for an in-flight run to return.
func (s *Sender) Stop() {
	close(s.stopCh)
	s.wg.Wait()
	s.logger.Info("page refresh sender stopped")
}

// runStats is what one run did, for its log line and its run row.
type runStats struct {
	claimed  int
	entities int
	requests int
	// sent, skipped, failed and returned partition the claimed facts:
	// delivered; finished unsent for want of a usable slug; in a request that
	// failed (retried, or failed for good once out of attempts); and never
	// tried, returned to pending without spending an attempt.
	sent     int
	skipped  int
	failed   int
	gaveUp   int
	returned int
	// receiverSkipped sums the entries the receiver reported skipping.
	receiverSkipped int
	expired         int64
	pruned          int64
	oldestPending   time.Duration
}

// runCycle runs once, for at most runTimeout, and writes one log line and the
// run row. The row's count is the facts delivered; a run with a failed
// request reports an error, so the row records the failure.
func (s *Sender) runCycle(ctx context.Context) {
	runCtx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	stats, err := s.run(runCtx)

	// Read on its own bounded context: a run that timed out has spent runCtx,
	// and its line still needs the age.
	ageCtx, ageCancel := context.WithTimeout(context.WithoutCancel(ctx), finalizeBudget)
	stats.oldestPending = s.oldestPendingAge(ageCtx)
	ageCancel()
	// Only a run over an empty queue that changed nothing logs at debug: any
	// pending fact, including one waiting out a backoff or held by a sender
	// that stands down, puts the line at info so a stuck queue is visible.
	worthLogging := stats.claimed > 0 || stats.expired > 0 || stats.pruned > 0 || stats.oldestPending > 0

	attrs := []any{
		"claimed", stats.claimed,
		"entities", stats.entities,
		"requests", stats.requests,
		"sent", stats.sent,
		"skipped", stats.skipped,
		"failed", stats.failed,
		"gave_up", stats.gaveUp,
		"returned", stats.returned,
		"receiver_skipped", stats.receiverSkipped,
		"expired", stats.expired,
		"pruned", stats.pruned,
		"oldest_pending_age", stats.oldestPending.Round(time.Second),
		"standing_down", s.client == nil,
	}
	switch {
	case err != nil:
		shared.LogCycleFailure(s.logger, "page refresh: run failed", err, attrs...)
	case worthLogging:
		s.logger.Info("page refresh: run complete", attrs...)
	default:
		s.logger.Debug("page refresh: run complete", attrs...)
	}
	shared.ReportCycle(ctx, stats.sent, err)
}

// run reclaims, expires and prunes, then, unless the sender stands down,
// claims and delivers one batch.
func (s *Sender) run(ctx context.Context) (runStats, error) {
	var stats runStats
	s.queue.ReclaimStale(ctx, staleReclaim, reasonStranded)
	stats.expired = s.expire(ctx)
	stats.pruned = s.queue.PruneTerminal(ctx, retention)

	var err error
	if s.client != nil {
		err = s.deliver(ctx, &stats)
	}
	return stats, err
}

// expire finishes, unsent, every pending fact older than maxFactAge.
func (s *Sender) expire(ctx context.Context) int64 {
	res := s.db.WithContext(ctx).Model(&catalogm.PageRefreshQueueItem{}).
		Where("status = ? AND created_at < NOW() - make_interval(secs => ?)",
			catalogm.PageRefreshStatusPending, maxFactAge.Seconds()).
		Updates(map[string]any{
			"status":     catalogm.PageRefreshStatusFailed,
			"last_error": reasonExpired,
			"updated_at": gorm.Expr("NOW()"),
		})
	if res.Error != nil {
		shared.LogCycleFailure(s.logger, "page refresh: expiring old facts failed", res.Error)
		return 0
	}
	return res.RowsAffected
}

// oldestPendingAge is the age of the oldest pending fact, zero when there is
// none or the read fails.
func (s *Sender) oldestPendingAge(ctx context.Context) time.Duration {
	var seconds *float64
	if err := s.db.WithContext(ctx).Raw(
		"SELECT EXTRACT(EPOCH FROM NOW() - MIN(created_at))::float8 FROM page_refresh_queue WHERE status = ?",
		catalogm.PageRefreshStatusPending).Scan(&seconds).Error; err != nil || seconds == nil {
		return 0
	}
	return time.Duration(*seconds * float64(time.Second))
}

// deliver claims ready facts, sends their entries, and records each fact's
// outcome. It stops at the first failed request: the facts of the requests it
// did not try go back to pending without spending an attempt.
func (s *Sender) deliver(ctx context.Context, stats *runStats) error {
	items, err := s.queue.ClaimReady(ctx, claimBatch, readyCondition,
		settleDelay.Seconds(), retryBackoff.Seconds())
	if err != nil {
		return fmt.Errorf("claim: %w", err)
	}
	stats.claimed = len(items)
	if len(items) == 0 {
		return nil
	}

	changes := collapse(items)
	stats.entities = len(changes)
	slugs, err := s.currentSlugs(ctx, changes)
	if err != nil {
		stats.returned = len(items)
		s.returnUntried(ctx, items)
		return fmt.Errorf("read current slugs: %w", err)
	}
	accountPages, err := s.accountEntries(ctx, changes)
	if err != nil {
		stats.returned = len(items)
		s.returnUntried(ctx, items)
		return fmt.Errorf("find account pages: %w", err)
	}

	// Each change's entries sit in consecutive requests, first[i] through
	// last[i]. A change with no usable slug, or an account no cached page names,
	// is in none and is skipped.
	var requests [][]entry
	first := make([]int, len(changes))
	last := make([]int, len(changes))
	for i, change := range changes {
		entries := accountPages[change.key]
		if change.key.entityType != catalogm.PageRefreshEntityUser {
			entries = entriesFor(change, slugs[change.key])
		}
		if len(entries) == 0 {
			first[i] = -1
			continue
		}
		for j, e := range entries {
			if len(requests) == 0 || len(requests[len(requests)-1]) == maxEntriesPerRequest {
				requests = append(requests, nil)
			}
			n := len(requests) - 1
			requests[n] = append(requests[n], e)
			if j == 0 {
				first[i] = n
			}
			last[i] = n
		}
	}

	// Requests go out in order and stop at the first that does not succeed,
	// so the first `delivered` requests succeeded and request failedAt, when
	// it is not -1, failed.
	delivered, failedAt := 0, -1
	var deliveryErr error
	for n, entries := range requests {
		if ctx.Err() != nil {
			break
		}
		receiverSkipped, err := s.client.post(ctx, entries)
		stats.requests++
		if err != nil {
			var de *deliveryError
			if errors.As(err, &de) {
				failedAt = n
				deliveryErr = fmt.Errorf("request %d of %d failed: %w", n+1, len(requests), err)
			}
			break
		}
		delivered++
		stats.receiverSkipped += receiverSkipped
	}

	var sent, skipped, failed, untried []catalogm.PageRefreshQueueItem
	for i, change := range changes {
		switch {
		case first[i] < 0:
			skipped = append(skipped, change.facts...)
		case last[i] < delivered:
			sent = append(sent, change.facts...)
		case failedAt >= 0 && first[i] <= failedAt && failedAt <= last[i]:
			failed = append(failed, change.facts...)
		default:
			untried = append(untried, change.facts...)
		}
	}

	s.finalize(ctx, shared.QueueRowIDs(sent), map[string]any{
		"status": catalogm.PageRefreshStatusDone, "last_error": nil,
	})
	s.finalize(ctx, shared.QueueRowIDs(skipped), map[string]any{
		"status": catalogm.PageRefreshStatusDone, "last_error": reasonNoUsableSlug,
	})
	s.returnUntried(ctx, untried)
	stats.gaveUp = s.recordFailure(ctx, failed, deliveryErr)

	stats.sent, stats.skipped, stats.failed, stats.returned = len(sent), len(skipped), len(failed), len(untried)
	// A shutdown (the parent context canceled) is an interruption, not a
	// failure. The run's own deadline passing with requests unsent is a
	// failure of the run, even though its facts were returned untouched.
	if deliveryErr == nil && len(untried) > 0 && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("run timed out after %d of %d requests: %w", delivered, len(requests), ctx.Err())
	}
	return deliveryErr
}

// currentSlugs reads the slug each changed entity has now. An entity whose
// row is gone, or whose slug is NULL, has no entry in the map.
func (s *Sender) currentSlugs(ctx context.Context, changes []*entityChange) (map[entityKey]string, error) {
	ids := make(map[string][]uint)
	for _, change := range changes {
		ids[change.key.entityType] = append(ids[change.key.entityType], change.key.id)
	}
	slugs := make(map[entityKey]string, len(changes))
	for entityType, typeIDs := range ids {
		table, ok := slugTables[entityType]
		if !ok {
			continue
		}
		var rows []struct {
			ID   uint
			Slug *string
		}
		if err := s.db.WithContext(ctx).Table(table).Select("id, slug").
			Where("id IN ?", typeIDs).Scan(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			if row.Slug != nil {
				slugs[entityKey{entityType: entityType, id: row.ID}] = *row.Slug
			}
		}
	}
	return slugs, nil
}

// recordFailure finishes the facts of a failed request: back to pending with
// the error while attempts remain, failed once the attempt just spent was the
// last. It logs the entities that failed for good and returns their count.
func (s *Sender) recordFailure(ctx context.Context, facts []catalogm.PageRefreshQueueItem, cause error) int {
	if len(facts) == 0 {
		return 0
	}
	reason := cause.Error()
	var retry, final []catalogm.PageRefreshQueueItem
	for _, fact := range facts {
		// Claimed rows carry their attempts from before the claim's increment.
		if fact.Attempts+1 >= fact.MaxAttempts {
			final = append(final, fact)
		} else {
			retry = append(retry, fact)
		}
	}
	s.finalize(ctx, shared.QueueRowIDs(retry), map[string]any{
		"status": catalogm.PageRefreshStatusPending, "last_error": reason,
	})
	s.finalize(ctx, shared.QueueRowIDs(final), map[string]any{
		"status": catalogm.PageRefreshStatusFailed, "last_error": reason,
	})
	if len(final) > 0 {
		s.logger.Warn("page refresh: facts failed after their last attempt",
			"facts", len(final), "entities", entityList(final), "error", reason)
	}
	return len(final)
}

// returnUntried puts facts that no request carried to a receiver back to
// pending and refunds the attempt their claim spent.
func (s *Sender) returnUntried(ctx context.Context, facts []catalogm.PageRefreshQueueItem) {
	s.finalize(ctx, shared.QueueRowIDs(facts), map[string]any{
		"status":   catalogm.PageRefreshStatusPending,
		"attempts": gorm.Expr("GREATEST(attempts - 1, 0)"),
	})
}

// finalize records an outcome on a context detached from the run's, so a
// shutdown mid-run still records it, bounded so a hung database cannot hold
// Stop. It stamps updated_at on the database clock, the clock
// readyCondition's backoff measures it against.
func (s *Sender) finalize(ctx context.Context, ids []uint, updates map[string]any) {
	if len(ids) == 0 {
		return
	}
	updates["updated_at"] = gorm.Expr("NOW()")
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finalizeBudget)
	defer cancel()
	s.queue.Finalize(fctx, ids, updates)
}

// entityList renders facts' entities as distinct "type:id" strings, for a log
// line.
func entityList(facts []catalogm.PageRefreshQueueItem) []string {
	changes := collapse(facts)
	out := make([]string, len(changes))
	for i, change := range changes {
		out[i] = change.key.entityType + ":" + strconv.FormatUint(uint64(change.key.id), 10)
	}
	return out
}
