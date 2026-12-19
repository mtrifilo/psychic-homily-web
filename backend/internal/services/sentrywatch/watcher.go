package sentrywatch

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"regexp"
	"strconv"
	"sync"
	"time"

	"gorm.io/gorm"

	"psychic-homily-backend/internal/services/notification"
	"psychic-homily-backend/internal/services/shared"
)

const (
	// LoopName is the loop's name in logs and its background_service_runs
	// primary key.
	LoopName = "sentry_problem_watch"

	// interval is the time between reads.
	interval = 5 * time.Minute

	// runTimeout bounds one cycle's reads and writes: at most
	// maxRequestsPerCycle requests of requestTimeout each would exceed it, and
	// a cycle cut off by it is a failed read.
	runTimeout = 3 * time.Minute

	// runLease is how long a cycle's claim on the loop stays valid; it
	// exceeds runTimeout plus the longest wait for a 429's retry time.
	runLease = 10 * time.Minute

	// bookkeepingTimeout bounds the writes that record a failed read. They
	// run detached from the cycle's context, which a timed-out read has
	// spent.
	bookkeepingTimeout = 10 * time.Second

	// spikeThreshold is the trailing-hour event count a spike must exceed.
	spikeThreshold = 25
)

// Page caps: the most pages each read takes in one cycle. A cycle makes at
// most maxRequestsPerCycle requests and usually three.
const (
	countPages          = 2
	freshPages          = 3
	regressedPages      = 3
	activePages         = 2
	maxRequestsPerCycle = countPages + freshPages + regressedPages + activePages
)

// noticeSender sends the watch's notices. notification.DiscordService
// implements it.
type noticeSender interface {
	NotifySentryProblem(notification.SentryProblem)
	NotifySentryUnreadable(status string, since time.Time)
}

// clock is the watch's time source.
type clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

type wallClock struct{}

func (wallClock) Now() time.Time                         { return time.Now() }
func (wallClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// Watcher reads Sentry every interval and sends the notices its reads call
// for.
type Watcher struct {
	client  *client
	store   store
	notices noticeSender
	clock   clock
	logger  *slog.Logger

	stopCh chan struct{}
	wg     sync.WaitGroup

	// mu guards retryAt, the earliest time the next read may start after a
	// 429.
	mu      sync.Mutex
	retryAt time.Time
}

// New returns the watch, or nil and the reason it is off; see offReason.
// discord sends its notices.
func New(database *gorm.DB, discord *notification.DiscordService) (*Watcher, string) {
	if reason := offReason(os.Getenv, discord.IsConfigured()); reason != "" {
		return nil, reason
	}
	return newWatcher(database, discord, sentryAPIBase, os.Getenv(TokenEnvVar), wallClock{}, slog.Default()), ""
}

// newWatcher builds a watch reading base with token. Production passes
// sentryAPIBase; tests pass a local stand-in.
func newWatcher(database *gorm.DB, notices noticeSender, base, token string, clk clock, logger *slog.Logger) *Watcher {
	return &Watcher{
		client:  newClient(base, token, clk.Now),
		store:   store{db: database},
		notices: notices,
		clock:   clk,
		logger:  logger,
		stopCh:  make(chan struct{}),
	}
}

// LogOff writes the one boot line saying the watch is off and why.
func LogOff(logger *slog.Logger, reason string) {
	logger.Info("sentry problem watch off: it reads nothing from Sentry and sends no Sentry notices",
		"reason", reason)
}

// Start begins the loop and writes the one boot line saying it runs.
func (w *Watcher) Start(ctx context.Context) {
	w.logger.Info("sentry problem watch started",
		"interval", interval,
		"organization", organizationSlug,
		"environment", productionEnvironment,
	)
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		shared.RunScheduledLoop(ctx, w.loopConfig(), w.runCycle)
	}()
}

// loopConfig sets Store explicitly: the interval is below the run-state
// persistence threshold, and without a store the loop keeps no run row, the
// overdue check cannot see it, and nothing stops two instances' cycles from
// overlapping. RunAtBoot is set so a loop that is overdue at boot reads at
// once instead of waiting for a catch-up stagger slot.
func (w *Watcher) loopConfig() shared.LoopConfig {
	return shared.LoopConfig{
		Name:      LoopName,
		Interval:  interval,
		StopCh:    w.stopCh,
		RunAtBoot: true,
		Store:     shared.DefaultRunStore(),
		RunLease:  runLease,
	}
}

// Stop stops the loop and waits for a cycle in flight to return. The context
// Start was given ends a cycle's request in flight, so Stop returns promptly
// once that context is cancelled.
func (w *Watcher) Stop() {
	close(w.stopCh)
	w.wg.Wait()
	w.logger.Info("sentry problem watch stopped")
}

// cycleStats is what one cycle did, for its log line and its run row.
type cycleStats struct {
	requests int
	// skipped is a cycle that made no request because a 429's retry time
	// was more than an interval away.
	skipped     bool
	firstRead   bool
	newNotices  int
	backNotices int
	spikes      int
	failure     bool
	recorded    int
	cleared     int64
	invalidRows int
}

func (st cycleStats) notices() int {
	n := st.newNotices + st.backNotices + st.spikes
	if st.failure {
		n++
	}
	return n
}

// runCycle runs one cycle and writes one log line and the run row. The row's
// count is the notices sent; a failed read reports an error.
func (w *Watcher) runCycle(ctx context.Context) {
	stats, err := w.run(ctx)
	attrs := []any{
		"requests", stats.requests,
		"new", stats.newNotices,
		"back", stats.backNotices,
		"spiking", stats.spikes,
		"unreadable_notice", stats.failure,
		"recorded_without_notice", stats.recorded,
		"regressed_cleared", stats.cleared,
		"invalid_rows", stats.invalidRows,
		"first_read", stats.firstRead,
		"skipped_for_retry_time", stats.skipped,
	}
	switch {
	case err != nil:
		shared.LogCycleFailure(w.logger, "sentry problem watch: cycle failed", err, attrs...)
	case stats.notices() > 0 || stats.firstRead || stats.skipped || stats.invalidRows > 0:
		w.logger.Info("sentry problem watch: cycle complete", attrs...)
	default:
		w.logger.Debug("sentry problem watch: cycle complete", attrs...)
	}
	shared.ReportCycle(ctx, stats.notices(), err)
}

// run waits out a 429's retry time when it falls inside the next interval,
// reads, and announces what the read calls for. A read that fails sends the
// "could not be read" notice when it starts a run of failures.
func (w *Watcher) run(ctx context.Context) (cycleStats, error) {
	var stats cycleStats
	if wait := w.retryWaitLeft(); wait > 0 {
		if wait > interval {
			stats.skipped = true
			return stats, nil
		}
		select {
		case <-w.clock.After(wait):
		case <-ctx.Done():
			return stats, ctx.Err()
		}
	}

	runCtx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	readStart := w.clock.Now()
	s := &session{c: w.client}
	snap, err := read(runCtx, s)
	stats.requests = s.requests
	if err != nil {
		if ctx.Err() != nil {
			// Shutdown, not a failed read.
			return stats, ctx.Err()
		}
		if runCtx.Err() != nil {
			err = &readError{reason: "timed out after " + runTimeout.String()}
		}
		stats.failure = w.readFailed(ctx, err)
		return stats, err
	}
	if reopened, err := w.store.clearFailure(runCtx); err != nil {
		return stats, err
	} else if reopened {
		w.logger.Info("sentry problem watch: Sentry is readable again")
	}
	err = w.announce(runCtx, snap, readStart, &stats)
	return stats, err
}

// retryWaitLeft is how long until a 429's retry time, zero when it has
// passed.
func (w *Watcher) retryWaitLeft() time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.retryAt.Sub(w.clock.Now())
}

// readFailed records a failed read: it keeps a 429's retry time and claims
// the "could not be read" notice, sending it when this read starts a run of
// failures. It reports whether it sent the notice.
func (w *Watcher) readFailed(ctx context.Context, err error) bool {
	status := noticeStatusNoAnswer
	var re *readError
	if errors.As(err, &re) {
		status = re.noticeStatus()
		if re.retryAfter > 0 {
			w.mu.Lock()
			w.retryAt = w.clock.Now().Add(re.retryAfter)
			w.mu.Unlock()
		}
	}
	bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), bookkeepingTimeout)
	defer cancel()
	now := w.clock.Now()
	claimed, cerr := w.store.claimFailure(bctx, now)
	if cerr != nil {
		shared.LogCycleFailure(w.logger, "sentry problem watch: recording the failed read failed", cerr)
		return false
	}
	if claimed {
		w.notices.NotifySentryUnreadable(status, dbTime(now))
	}
	return claimed
}

// snapshot is one cycle's read of Sentry.
type snapshot struct {
	// counts is each issue's trailing-hour event count by short ID.
	counts    map[string]int
	fresh     []issue
	regressed []issue
	// regressedComplete is true when regressed is the whole list.
	regressedComplete bool
	active            []issue
}

// read makes the cycle's requests: the counts, the fresh and regressed
// issues, and the issues active in the last hour only when a spiking issue is
// in neither list. Any failed request fails the read.
func read(ctx context.Context, s *session) (snapshot, error) {
	var snap snapshot
	var err error
	if snap.counts, err = s.counts(ctx, countPages); err != nil {
		return snap, err
	}
	if snap.fresh, _, err = s.issues(ctx, freshQuery, "24h", "new", freshPages, nil); err != nil {
		return snap, err
	}
	if snap.regressed, snap.regressedComplete, err = s.issues(ctx, regressedQuery, "14d", "date", regressedPages, nil); err != nil {
		return snap, err
	}

	missing := map[string]bool{}
	for shortID, n := range snap.counts {
		if n > spikeThreshold {
			missing[shortID] = true
		}
	}
	for _, list := range [][]issue{snap.fresh, snap.regressed} {
		for _, row := range list {
			delete(missing, row.ShortID)
		}
	}
	if len(missing) == 0 {
		return snap, nil
	}
	foundAll := func(rows []issue) bool {
		left := len(missing)
		for _, row := range rows {
			if missing[row.ShortID] {
				left--
			}
		}
		return left <= 0
	}
	snap.active, _, err = s.issues(ctx, activeQuery, "1h", "date", activePages, foundAll)
	return snap, err
}

// The shapes an issue row's identifiers must have before any of them reaches
// a notice.
var (
	shortIDPattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,99}$`)
	slugPattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,99}$`)
)

// problemLevels are the levels that produce a notice.
var problemLevels = map[string]bool{"fatal": true, "error": true, "warning": true}

// problem is an issue row that passed validation.
type problem struct {
	id        int64
	shortID   string
	project   string
	level     string
	substatus string
	firstSeen time.Time
	permalink string
}

// validate returns row as a problem when it is an unresolved issue at a
// level that counts and every identifier has its expected shape.
func validate(row issue) (problem, bool) {
	id, err := strconv.ParseInt(row.ID, 10, 64)
	if err != nil || id <= 0 || row.Status != "unresolved" || !problemLevels[row.Level] ||
		!shortIDPattern.MatchString(row.ShortID) || !slugPattern.MatchString(row.Project.Slug) {
		return problem{}, false
	}
	firstSeen, err := time.Parse(time.RFC3339Nano, row.FirstSeen)
	if err != nil {
		return problem{}, false
	}
	return problem{
		id:        id,
		shortID:   row.ShortID,
		project:   row.Project.Slug,
		level:     row.Level,
		substatus: row.Substatus,
		firstSeen: firstSeen,
		permalink: row.Permalink,
	}, true
}

// announce claims and sends what one successful read calls for, in order:
// new problems, problems back, spikes, then the baseline when this was the
// first successful read.
func (w *Watcher) announce(ctx context.Context, snap snapshot, readStart time.Time, stats *cycleStats) error {
	baseline, err := w.store.hasBaseline(ctx)
	if err != nil {
		return err
	}
	stats.firstRead = !baseline
	now := w.clock.Now()
	valid := func(rows []issue) []problem {
		out := make([]problem, 0, len(rows))
		for _, row := range rows {
			if p, ok := validate(row); ok {
				out = append(out, p)
			} else if problemLevels[row.Level] && row.Status == "unresolved" {
				stats.invalidRows++
			}
		}
		return out
	}
	send := func(kind notification.SentryProblemKind, p problem) {
		w.notices.NotifySentryProblem(notification.SentryProblem{
			Kind:           kind,
			ProjectSlug:    p.project,
			ShortID:        p.shortID,
			Level:          p.level,
			EventsLastHour: snap.counts[p.shortID],
			Permalink:      p.permalink,
		})
	}

	fresh := valid(snap.fresh)
	for _, p := range fresh {
		if now.Sub(p.firstSeen) > newWindow {
			if err := w.store.recordWithoutNotice(ctx, p.id, now); err != nil {
				return err
			}
			stats.recorded++
			continue
		}
		claimed, err := w.store.claimNew(ctx, p.id, now)
		if err != nil {
			return err
		}
		if claimed {
			send(notification.SentryProblemNew, p)
			stats.newNotices++
		}
	}

	regressed := valid(snap.regressed)
	stillRegressed := make([]int64, 0, len(regressed))
	for _, p := range regressed {
		if p.substatus != "regressed" {
			continue
		}
		stillRegressed = append(stillRegressed, p.id)
		if !baseline {
			if err := w.store.markRegressedWithoutNotice(ctx, p.id, now); err != nil {
				return err
			}
			stats.recorded++
			continue
		}
		claimed, err := w.store.claimBack(ctx, p.id, now)
		if err != nil {
			return err
		}
		if claimed {
			send(notification.SentryProblemBack, p)
			stats.backNotices++
		}
	}
	if snap.regressedComplete {
		if stats.cleared, err = w.store.clearRegressed(ctx, stillRegressed, readStart); err != nil {
			return err
		}
	}

	seen := map[int64]bool{}
	for _, p := range append(append(fresh, regressed...), valid(snap.active)...) {
		if seen[p.id] || snap.counts[p.shortID] <= spikeThreshold {
			continue
		}
		seen[p.id] = true
		claimed, err := w.store.claimSpike(ctx, p.id, now)
		if err != nil {
			return err
		}
		if claimed {
			send(notification.SentryProblemSpiking, p)
			stats.spikes++
		}
	}

	if !baseline {
		return w.store.recordBaseline(ctx, now)
	}
	return nil
}
