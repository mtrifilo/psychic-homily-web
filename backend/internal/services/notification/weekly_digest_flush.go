package notification

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"psychic-homily-backend/internal/services/shared"
)

const (
	// defaultWeeklyDigestFlushInterval is how often a poller looks for weeks that
	// have closed.
	defaultWeeklyDigestFlushInterval = 15 * time.Minute

	// defaultWeeklyDigestWeekHold is how old a week bucket must be before it is
	// delivered, measured from the bucket's own Monday. 168 hours means "the week
	// is over": this IS the schedule, not a quiet window. Shortening it makes the
	// first delivery cover less of the week, because the claim is per
	// (user, week). Overridable only so tests and manual repro can run in
	// minutes.
	defaultWeeklyDigestWeekHold = 168 * time.Hour

	// defaultWeeklyDigestFlushBatch caps how many weeks one tick resolves. A week
	// costs one delivery per recipient, and nothing bounds the number of
	// recipients, so a tick's wall-clock grows with this number. The steady state
	// is at most one ready week.
	defaultWeeklyDigestFlushBatch = 2

	// defaultWeeklyDigestMaxAge is the poison-pill bound: how long a week may
	// keep FAILING before it is abandoned unsent. It measures failure duration,
	// not bucket age, since every eligible week is already at least seven days
	// old (see noteWeeklyBatchFailure).
	defaultWeeklyDigestMaxAge = 12 * time.Hour
)

// WeeklyDigestFlushPoller delivers one weekly roundup: one message per user per
// week across everything of a kind they follow. Accrual (services/catalog)
// records each observation; this poller waits for the week to close and has the
// whole week resolved and delivered at once.
//
// Re-runs happen: a member that reaches a delivered week (a commit straddling
// Monday 00:00 UTC, an artist merge) re-selects it, and every such pass reaches
// the delivery claim. The roundup's partial UNIQUE index on notification_log with
// ON CONFLICT DO NOTHING makes that silent and makes concurrent ticks safe (the
// loser claims nothing and sends nothing).
type WeeklyDigestFlushPoller struct {
	name string
	// enabled is re-read every tick, not just at boot, so setting the kill switch
	// during an incident stops delivery without a restart. Accrual also reads it
	// per call.
	enabled func() bool
	flush   weeklyDigestFlush

	interval time.Duration
	weekHold time.Duration
	maxAge   time.Duration
	batch    int

	stopCh chan struct{}
	wg     sync.WaitGroup
	logger *slog.Logger
}

// weeklyDigestFlush delivers the closed weeks and returns how many it retired:
// the poller owns scheduling and no delivery logic.
type weeklyDigestFlush func(ctx context.Context, limit int, weekHold, maxAge time.Duration) int

// NewReleaseDigestFlushPoller constructs the poller of the followed artists'
// roundup, tuned by RELEASE_DIGEST_* variables.
func NewReleaseDigestFlushPoller(service *NotificationFilterService) *WeeklyDigestFlushPoller {
	return newWeeklyDigestFlushPoller("release_digest_flush", "RELEASE_DIGEST",
		ArtistReleaseAlertsEnabled, service.FlushArtistReleaseDigests)
}

// NewLabelDigestFlushPoller constructs the poller of the followed labels'
// roundup, tuned by LABEL_DIGEST_* variables.
func NewLabelDigestFlushPoller(service *NotificationFilterService) *WeeklyDigestFlushPoller {
	return newWeeklyDigestFlushPoller("label_digest_flush", "LABEL_DIGEST",
		LabelReleaseAlertsEnabled, service.FlushLabelDigests)
}

func newWeeklyDigestFlushPoller(
	name, envPrefix string,
	enabled func() bool,
	flush weeklyDigestFlush,
) *WeeklyDigestFlushPoller {
	return &WeeklyDigestFlushPoller{
		name:     name,
		enabled:  enabled,
		flush:    flush,
		interval: shared.EnvPositiveDuration(envPrefix+"_FLUSH_INTERVAL_SECONDS", time.Second, defaultWeeklyDigestFlushInterval),
		weekHold: shared.EnvPositiveDuration(envPrefix+"_WEEK_HOLD_HOURS", time.Hour, defaultWeeklyDigestWeekHold),
		maxAge:   shared.EnvPositiveDuration(envPrefix+"_MAX_AGE_HOURS", time.Hour, defaultWeeklyDigestMaxAge),
		batch:    shared.EnvPositiveInt(envPrefix+"_FLUSH_BATCH", defaultWeeklyDigestFlushBatch),
		stopCh:   make(chan struct{}),
		logger:   slog.Default(),
	}
}

// Start begins the background poller. No boot cycle: the first tick is one
// interval in, so a deploy cadence shorter than the interval starves it. That
// is survivable (weeks are selected oldest-first and a missed tick loses
// nothing), but it is the first thing to check when a roundup never went out.
func (p *WeeklyDigestFlushPoller) Start(ctx context.Context) {
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		shared.RunScheduledLoop(ctx, shared.LoopConfig{
			Name:     p.name,
			Interval: p.interval,
			StopCh:   p.stopCh,
		}, p.processTick)
	}()
	p.logger.Info(p.name+" poller started",
		"interval", p.interval, "week_hold", p.weekHold,
		"max_age", p.maxAge, "batch", p.batch)
}

// Stop gracefully stops the poller.
func (p *WeeklyDigestFlushPoller) Stop() {
	close(p.stopCh)
	p.wg.Wait()
	p.logger.Info(p.name + " poller stopped")
}

// RunNow runs one cycle immediately (tests / manual trigger).
func (p *WeeklyDigestFlushPoller) RunNow(ctx context.Context) { p.processTick(ctx) }

// processTick resolves one round of closed weeks.
func (p *WeeklyDigestFlushPoller) processTick(ctx context.Context) {
	if !p.enabled() {
		return
	}
	if dispatched := p.flush(ctx, p.batch, p.weekHold, p.maxAge); dispatched > 0 {
		p.logger.Info(p.name+" tick", "dispatched", dispatched)
	}
}
