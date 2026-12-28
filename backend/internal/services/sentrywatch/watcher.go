package sentrywatch

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"slices"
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

	// runTimeout bounds one cycle's read and the writes that follow it. The
	// read alone ends sooner: it makes at most maxRequestsPerCycle requests of
	// at most requestTimeout each.
	runTimeout = 3 * time.Minute

	// maxInCycleRetryWait is the longest a cycle waits for a 429's retry time
	// before reading; a later retry time skips the cycle instead.
	maxInCycleRetryWait = interval

	// runLease is how long a cycle's claim on the loop stays valid, so no
	// other instance starts a cycle while this one may still run. It exceeds
	// maxInCycleRetryWait plus runTimeout plus bookkeepingTimeout, a cycle's
	// longest run.
	runLease = 10 * time.Minute

	// bookkeepingTimeout bounds the writes that record a failed read. They
	// run detached from the cycle's context, which a timed-out read has
	// spent.
	bookkeepingTimeout = 10 * time.Second

	// failuresBeforeNotice is how many cycles in a row must end without a read
	// before the "could not be read" notice. Sentry's API often misses one or
	// two reads and answers the next.
	failuresBeforeNotice = 3

	// spikeThreshold is the trailing-hour event count a spike must exceed.
	spikeThreshold = 25

	// maxProblemNoticesPerCycle caps the problem notices one cycle claims.
	// The rest stay unclaimed, so a later cycle claims each one that still
	// calls for a notice. Every notice kind shares the Discord sender's queue,
	// which drops what it cannot hold, and a claim is spent before its notice
	// is queued: without the cap one burst of problems would lose its own
	// notices and push out every other kind's.
	maxProblemNoticesPerCycle = 10
)

// Page caps: the most pages each read takes in one cycle. A cycle reads one
// page each of the counts, fresh and regressed lists when each fits on one
// page, and the active list only when an issue over spikeThreshold is in
// neither of the other two (an archived issue is counted but listed in
// neither, so a noisy archived issue adds the active read to every cycle).
const (
	countPages          = 2
	freshPages          = 3
	regressedPages      = 3
	activePages         = 2
	maxRequestsPerCycle = countPages + freshPages + regressedPages + activePages
)

// The Status field of the "could not be read" notice when the read got no
// HTTP status to show.
const (
	unreadableStatusNoAnswer   = "no answer"
	unreadableStatusUnreadable = "unreadable answer"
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

	// retryAt is the earliest time the next read may start after a 429. Only
	// the loop's goroutine reads or writes it: RunScheduledLoop runs one
	// cycle at a time.
	retryAt time.Time

	// unreadCycles counts the cycles since the last successful read, those
	// skipped for a 429's retry time included, and failingSince is when the
	// first of them failed. They have
	// retryAt's one reader and writer, and live in memory only: a restart in an
	// unannounced run delays its notice, and an announced run stays claimed in
	// the store.
	unreadCycles int
	failingSince time.Time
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
	// regressedQuiet counts the regressed issues with no production event in
	// the trailing hour, whether or not they were announced before.
	regressedQuiet int
	spikes         int
	// capReached is a cycle that stopped claiming at
	// maxProblemNoticesPerCycle; the candidates it did not check are checked
	// again next cycle.
	capReached            bool
	unreadableNoticeSent  bool
	recordedWithoutNotice int
	cleared               int64
	invalidRows           int
}

func (st cycleStats) problemNotices() int {
	return st.newNotices + st.backNotices + st.spikes
}

func (st cycleStats) notices() int {
	n := st.problemNotices()
	if st.unreadableNoticeSent {
		n++
	}
	return n
}

// budgetLeft reports whether this cycle may claim another problem notice,
// and records a refusal.
func (st *cycleStats) budgetLeft() bool {
	if st.problemNotices() < maxProblemNoticesPerCycle {
		return true
	}
	st.capReached = true
	return false
}

// runCycle runs one cycle and writes one log line and the run row. The row's
// count is the notices queued; a failed read reports an error. Delivery is the
// Discord sender's, which logs each notice's outcome.
func (w *Watcher) runCycle(ctx context.Context) {
	stats, err := w.run(ctx)
	attrs := []any{
		"requests", stats.requests,
		"new", stats.newNotices,
		"back", stats.backNotices,
		"regressed_quiet", stats.regressedQuiet,
		"spiking", stats.spikes,
		"notice_cap_reached", stats.capReached,
		"unreadable_notice", stats.unreadableNoticeSent,
		"recorded_without_notice", stats.recordedWithoutNotice,
		"regressed_cleared", stats.cleared,
		"invalid_rows", stats.invalidRows,
		"first_read", stats.firstRead,
		"skipped_for_retry_time", stats.skipped,
	}
	switch {
	case err != nil:
		shared.LogCycleFailure(w.logger, "sentry problem watch: cycle failed", err, attrs...)
	case stats.notices() > 0 || stats.capReached || stats.firstRead || stats.skipped || stats.invalidRows > 0:
		w.logger.Info("sentry problem watch: cycle complete", attrs...)
	default:
		w.logger.Debug("sentry problem watch: cycle complete", attrs...)
	}
	shared.ReportCycle(ctx, stats.notices(), err)
}

// run waits out a 429's retry time when it falls inside the next interval,
// reads, and announces what the read calls for. A read that fails sends the
// "could not be read" notice when its cycle is the failuresBeforeNotice-th in a
// row without a read, and so does a skipped cycle.
func (w *Watcher) run(ctx context.Context) (cycleStats, error) {
	var stats cycleStats
	if wait := w.retryAt.Sub(w.clock.Now()); wait > 0 {
		if wait > maxInCycleRetryWait {
			stats.skipped = true
			stats.unreadableNoticeSent = w.cycleWithoutRead(ctx, strconv.Itoa(http.StatusTooManyRequests))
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
	stats.invalidRows = snap.invalidRows
	if err != nil {
		if ctx.Err() != nil {
			// Shutdown, not a failed read.
			return stats, ctx.Err()
		}
		stats.unreadableNoticeSent = w.readFailed(ctx, err)
		return stats, err
	}
	w.unreadCycles = 0
	if reopened, err := w.store.clearFailure(runCtx); err != nil {
		return stats, err
	} else if reopened {
		w.logger.Info("sentry problem watch: Sentry is readable again")
	}
	err = w.announce(runCtx, snap, readStart, &stats)
	return stats, err
}

// readFailed records a failed read, keeping a 429's retry time. It reports
// whether it sent the "could not be read" notice.
func (w *Watcher) readFailed(ctx context.Context, err error) bool {
	var re *readError
	if errors.As(err, &re) && re.retryAfter > 0 {
		w.retryAt = w.clock.Now().Add(re.retryAfter)
	}
	return w.cycleWithoutRead(ctx, unreadableStatus(err))
}

// cycleWithoutRead counts a cycle that read nothing and, from the
// failuresBeforeNotice-th in a row, claims the run's one "could not be read"
// notice and sends it with status. It reports whether it sent the notice.
func (w *Watcher) cycleWithoutRead(ctx context.Context, status string) bool {
	if w.unreadCycles == 0 {
		w.failingSince = w.clock.Now()
	}
	w.unreadCycles++
	if w.unreadCycles < failuresBeforeNotice {
		return false
	}
	bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), bookkeepingTimeout)
	defer cancel()
	claimed, cerr := w.store.claimFailure(bctx, w.failingSince)
	if cerr != nil {
		shared.LogCycleFailure(w.logger, "sentry problem watch: recording the failed read failed", cerr)
		return false
	}
	if claimed {
		w.notices.NotifySentryUnreadable(status, dbTime(w.failingSince))
	}
	return claimed
}

// unreadableStatus is the Status field of the "could not be read" notice: the
// HTTP status as digits, or one of the two fixed values when there was none.
func unreadableStatus(err error) string {
	var re *readError
	switch {
	case !errors.As(err, &re):
		return unreadableStatusNoAnswer
	case re.status != 0:
		return strconv.Itoa(re.status)
	case re.answered:
		return unreadableStatusUnreadable
	default:
		return unreadableStatusNoAnswer
	}
}

// snapshot is one cycle's read of Sentry, its issue rows validated.
type snapshot struct {
	// counts is each issue's trailing-hour event count by short ID.
	counts    map[string]int
	fresh     []problem
	regressed []problem
	// regressedWhole is true when the whole regressed list came in one
	// answer; see read.
	regressedWhole bool
	active         []problem
	// invalidRows counts the rows in scope that failed validation.
	invalidRows int
}

// read makes the cycle's requests: the counts, the fresh and regressed
// issues, and the issues active in the last hour only when a spiking issue is
// in neither list. Any failed request fails the read.
func read(ctx context.Context, s *session) (snapshot, error) {
	snap := snapshot{}
	var err error
	if snap.counts, err = s.counts(ctx, countPages); err != nil {
		return snap, err
	}
	rows, _, err := s.issues(ctx, freshQuery, "24h", "new", freshPages, nil)
	if err != nil {
		return snap, err
	}
	snap.fresh = snap.validate(rows)
	// Marks are cleared only from a regressed list that came whole in one
	// answer. A list read over several pages can miss an issue whose sort
	// value changed between them, since Sentry's cursor carries the last
	// row's sort value, and clearing a mark that still applies would announce
	// its regression again. Sorting by first seen, which moves less than last
	// seen, makes a paged read hold more of the list but is not relied on.
	requestsBefore := s.requests
	rows, complete, err := s.issues(ctx, regressedQuery, "14d", "new", regressedPages, nil)
	if err != nil {
		return snap, err
	}
	snap.regressedWhole = complete && s.requests-requestsBefore == 1
	snap.regressed = snap.validate(rows)

	missing := map[string]bool{}
	for shortID, n := range snap.counts {
		if n > spikeThreshold {
			missing[shortID] = true
		}
	}
	for _, p := range slices.Concat(snap.fresh, snap.regressed) {
		delete(missing, p.shortID)
	}
	if len(missing) == 0 {
		return snap, nil
	}
	rows, _, err = s.issues(ctx, activeQuery, "1h", "date", activePages, allListed(missing))
	if err != nil {
		return snap, err
	}
	snap.active = snap.validate(rows)
	return snap, nil
}

// allListed returns an early stop for a paged read: true once the rows read so
// far list every short ID in wanted. A row listed twice counts once.
func allListed(wanted map[string]bool) func([]issue) bool {
	return func(rows []issue) bool {
		found := map[string]bool{}
		for _, row := range rows {
			if wanted[row.ShortID] {
				found[row.ShortID] = true
			}
		}
		return len(found) == len(wanted)
	}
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

// validate returns the rows that are unresolved issues at a level that
// counts with every identifier in its expected shape, and counts the rows in
// that scope it refused.
func (snap *snapshot) validate(rows []issue) []problem {
	out := make([]problem, 0, len(rows))
	for _, row := range rows {
		if row.Status != "unresolved" || !problemLevels[row.Level] {
			continue
		}
		id, idErr := strconv.ParseInt(row.ID, 10, 64)
		firstSeen, timeErr := time.Parse(time.RFC3339Nano, row.FirstSeen)
		if idErr != nil || id <= 0 || timeErr != nil ||
			!shortIDPattern.MatchString(row.ShortID) || !slugPattern.MatchString(row.Project.Slug) {
			snap.invalidRows++
			continue
		}
		out = append(out, problem{
			id:        id,
			shortID:   row.ShortID,
			project:   row.Project.Slug,
			level:     row.Level,
			substatus: row.Substatus,
			firstSeen: firstSeen,
			permalink: row.Permalink,
		})
	}
	return out
}

// announce claims and sends what one successful read calls for, in order:
// new problems, problems back, spikes, then the baseline when this was the
// first successful read. Problem notices stop at maxProblemNoticesPerCycle;
// what is left stays unclaimed for later cycles.
func (w *Watcher) announce(ctx context.Context, snap snapshot, readStart time.Time, stats *cycleStats) error {
	baseline, err := w.store.hasBaseline(ctx)
	if err != nil {
		return err
	}
	stats.firstRead = !baseline
	now := w.clock.Now()
	if err := w.announceNew(ctx, snap, now, stats); err != nil {
		return err
	}
	if err := w.announceBack(ctx, snap, baseline, now, readStart, stats); err != nil {
		return err
	}
	if err := w.announceSpikes(ctx, snap, now, stats); err != nil {
		return err
	}
	if !baseline {
		return w.store.recordBaseline(ctx, now)
	}
	return nil
}

// announceNew sends a "new" notice for each fresh issue first seen within
// newWindow that no reader has recorded, and records older ones without one.
func (w *Watcher) announceNew(ctx context.Context, snap snapshot, now time.Time, stats *cycleStats) error {
	for _, p := range snap.fresh {
		announce := now.Sub(p.firstSeen) <= newWindow
		if announce && !stats.budgetLeft() {
			continue
		}
		claimed, err := w.store.recordIssue(ctx, p.id, now, announce)
		if err != nil {
			return err
		}
		switch {
		case !announce:
			stats.recordedWithoutNotice++
		case claimed:
			w.send(notification.SentryProblemNew, p, snap)
			stats.newNotices++
		}
	}
	return nil
}

// announceBack sends a "back" notice for each regressed issue not already
// marked regressed that production saw in the trailing hour, or only marks it
// when there is no baseline yet, then clears the marks of issues a list read
// whole no longer holds.
func (w *Watcher) announceBack(ctx context.Context, snap snapshot, baseline bool, now, readStart time.Time, stats *cycleStats) error {
	stillRegressed := make([]int64, 0, len(snap.regressed))
	for _, p := range snap.regressed {
		if p.substatus != "regressed" {
			continue
		}
		stillRegressed = append(stillRegressed, p.id)
		if !baseline {
			if err := w.store.markRegressedWithoutNotice(ctx, p.id, now); err != nil {
				return err
			}
			stats.recordedWithoutNotice++
			continue
		}
		// Sentry reopens an issue for an event from any environment. One with
		// no production event in the trailing hour is not claimed, so a later
		// cycle can announce it. It is never announced if Sentry ends the
		// regressed state first, or if its only production events fall in a
		// gap of over an hour between reads. The count includes production
		// events from before the reopening, omits issues below the pages
		// read, and covers error events only, not uptime, cron or replay
		// issues.
		if snap.counts[p.shortID] == 0 {
			stats.regressedQuiet++
			continue
		}
		if !stats.budgetLeft() {
			continue
		}
		claimed, err := w.store.claimBack(ctx, p.id, now)
		if err != nil {
			return err
		}
		if claimed {
			w.send(notification.SentryProblemBack, p, snap)
			stats.backNotices++
		}
	}
	if !snap.regressedWhole {
		return nil
	}
	var err error
	stats.cleared, err = w.store.clearRegressed(ctx, stillRegressed, readStart)
	return err
}

// announceSpikes sends a "spiking" notice for each issue read this cycle with
// more than spikeThreshold events in the trailing hour, when the store allows
// one.
func (w *Watcher) announceSpikes(ctx context.Context, snap snapshot, now time.Time, stats *cycleStats) error {
	seen := map[int64]bool{}
	for _, p := range slices.Concat(snap.fresh, snap.regressed, snap.active) {
		if seen[p.id] || snap.counts[p.shortID] <= spikeThreshold {
			continue
		}
		seen[p.id] = true
		if !stats.budgetLeft() {
			continue
		}
		claimed, err := w.store.claimSpike(ctx, p.id, now)
		if err != nil {
			return err
		}
		if claimed {
			w.send(notification.SentryProblemSpiking, p, snap)
			stats.spikes++
		}
	}
	return nil
}

// send sends one problem notice, built from the problem's identifiers and its
// trailing-hour count.
func (w *Watcher) send(kind notification.SentryProblemKind, p problem, snap snapshot) {
	w.notices.NotifySentryProblem(notification.SentryProblem{
		Kind:           kind,
		ProjectSlug:    p.project,
		ShortID:        p.shortID,
		Level:          p.level,
		EventsLastHour: snap.counts[p.shortID],
		Permalink:      p.permalink,
	})
}
