package shared

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"
)

// Failing detection for background loops: a loop that keeps running and keeps
// failing. The overdue check cannot see one, because a failed cycle still writes
// last_completed_at and so never reads as overdue. This check reads the failure
// streak instead (consecutive_failures and failing_since) and reports it through
// its own type, handler and throttle column.

const (
	// failingAlertRuns and failingAlertAge are the owner's rule: a loop is
	// reported as failing once it has failed this many cycles in a row, or has
	// been failing for this long, whichever comes first. They are fixed, not
	// env-tunable.
	//
	// For a daily job the age rule decides: it reports three days after the
	// first failed run, by which time three or four runs have failed, where ten
	// in a row would take ten days. The count decides first only for a loop that
	// runs more often than every eight hours, since its tenth failure lands nine
	// intervals after its first.
	failingAlertRuns = 10
	failingAlertAge  = 72 * time.Hour
)

// FailureModeFailing classifies a loop that keeps completing failed cycles. Like
// the overdue modes it tags the Sentry event, so changing it re-groups issues.
const FailureModeFailing = "failing"

// FailingLoop is one loop that keeps completing failed cycles, as reported to
// the failing handler.
//
// A projection of background_service_runs carrying the fields an operator needs
// to triage a failing loop. It agrees with BackgroundServiceRun about the
// nullability of every column the two share.
type FailingLoop struct {
	Name                string `gorm:"column:name"`
	IntervalSeconds     int64  `gorm:"column:interval_seconds"`
	ConsecutiveFailures int    `gorm:"column:consecutive_failures"`

	// FailingSince is nil for a streak that began before the column existed and
	// has not failed since; such a row is reported by the count rule only.
	FailingSince *time.Time `gorm:"column:failing_since"`

	LastSuccessAt     *time.Time `gorm:"column:last_success_at"`
	LastCompletedAt   *time.Time `gorm:"column:last_completed_at"`
	LastRowsProcessed *int64     `gorm:"column:last_rows_processed"`
	LastError         *string    `gorm:"column:last_error"`
	RunCount          int64      `gorm:"column:run_count"`
}

// Interval is the loop's configured cadence.
func (f FailingLoop) Interval() time.Duration {
	return time.Duration(f.IntervalSeconds) * time.Second
}

// FailureMode classifies the failure for tagging. It lives here rather than in
// the Sentry handler so a test can reach it.
func (f FailingLoop) FailureMode() string { return FailureModeFailing }

// failingSinceLayout renders failing_since in the alert title: minute
// precision, always UTC.
const failingSinceLayout = "2006-01-02 15:04 UTC"

// Summary renders the one-line description used as the alert title: which
// loop, how many failed runs in a row, since when, and its interval.
func (f FailingLoop) Summary() string {
	runs := fmt.Sprintf("%d failed runs in a row", f.ConsecutiveFailures)
	if f.ConsecutiveFailures == 1 {
		runs = "1 failed run"
	}
	if f.FailingSince == nil {
		return fmt.Sprintf("background sweep %q is failing: %s, start not recorded (interval %s)",
			f.Name, runs, f.Interval())
	}
	return fmt.Sprintf("background sweep %q is failing: %s since %s (interval %s)",
		f.Name, runs, f.FailingSince.UTC().Format(failingSinceLayout), f.Interval())
}

// FailingHandler receives one report per failing loop per alert occurrence.
// A hook for the same reason OverdueHandler is one: this package does not
// depend on the observability stack. cmd/server/main.go installs the
// Sentry-capturing handler.
type FailingHandler func(loop FailingLoop)

var (
	failingHandlerMu sync.RWMutex
	failingHandler   FailingHandler
)

// SetFailingHandler installs the process-wide handler. Pass nil to clear (tests
// via t.Cleanup).
func SetFailingHandler(h FailingHandler) {
	failingHandlerMu.Lock()
	failingHandler = h
	failingHandlerMu.Unlock()
}

// invokeFailingHandler runs the handler, recovering any panic, and reports
// whether the report counts as delivered. With no handler installed the log
// line is the delivery and the claim stands.
func invokeFailingHandler(loop FailingLoop) bool {
	failingHandlerMu.RLock()
	h := failingHandler
	failingHandlerMu.RUnlock()
	return runAlertHandler(h, loop, loop.Name, "failing handler itself panicked")
}

// FailingClaimer reports loops that keep completing failed cycles, claiming
// each report so it is made once.
type FailingClaimer interface {
	// ClaimFailingAlerts atomically finds every failing loop that is not
	// currently throttled, marks each as reported, and returns them.
	ClaimFailingAlerts(ctx context.Context, reAlertAfter time.Duration) ([]FailingLoop, error)

	// ReleaseFailingAlert undoes a claim whose report was never delivered, so
	// the next pass reports it again.
	ReleaseFailingAlert(ctx context.Context, name string) error
}

var _ FailingClaimer = (*GormRunStore)(nil)

// ClaimFailingAlerts implements FailingClaimer.
//
// One UPDATE ... RETURNING, for the reason ClaimOverdueAlerts is one: of two
// replicas checking at the same moment, exactly one gets each row back.
//
// A loop the overdue alert would report is excluded through the same
// overdueLoopCondition that claim uses. A loop that failed and then stopped is
// one dead loop, and it is reported once, as overdue.
//
// The throttle is per loop and outlives a streak: Complete never clears
// last_failure_alert_at, only a release does, so a loop reports as failing at
// most once per re-alert window. The overdue throttle is per episode instead,
// which is safe there because an overdue episode cannot restart in under two of
// the loop's intervals. A failing streak can: a 30-second loop can end one
// streak and begin the next inside a minute, and a per-streak stamp would let it
// report on every health-check pass. The cost is that a second, separate
// breakage of the same loop inside the window is reported only once the window
// has passed, or not at all if it recovers first.
func (s *GormRunStore) ClaimFailingAlerts(ctx context.Context, reAlertAfter time.Duration) ([]FailingLoop, error) {
	var rows []FailingLoop
	args := registeredLoopArgs()
	args = append(args, failingAlertRuns, failingAlertAge.Seconds())
	args = append(args, overdueLoopArgs()...)
	args = append(args, reAlertAfter.Seconds())
	err := s.db.WithContext(ctx).Raw(`
		UPDATE background_service_runs SET
			last_failure_alert_at = NOW(),
			updated_at            = NOW()
		WHERE interval_seconds > 0
		  AND `+registeredLoopCondition+`
		  AND consecutive_failures > 0
		  AND (
		        consecutive_failures >= ?
		        OR failing_since <= NOW() - make_interval(secs => ?)
		      )
		  AND NOT `+overdueLoopCondition+`
		  AND (
		        last_failure_alert_at IS NULL
		        OR last_failure_alert_at <= NOW() - make_interval(secs => ?)
		      )
		RETURNING
			name,
			interval_seconds,
			consecutive_failures,
			failing_since,
			last_success_at,
			last_completed_at,
			last_rows_processed,
			last_error,
			run_count
	`, args...).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("claim failing alerts: %w", err)
	}
	return rows, nil
}

// ReleaseFailingAlert implements FailingClaimer. Unguarded for the reason
// ReleaseOverdueAlert is: clearing a stamp another replica has since written
// costs at most one duplicate alert, where keeping a stale stamp costs a missed
// one.
func (s *GormRunStore) ReleaseFailingAlert(ctx context.Context, name string) error {
	err := s.db.WithContext(ctx).Exec(`
		UPDATE background_service_runs
		SET last_failure_alert_at = NULL, updated_at = NOW()
		WHERE name = ?
	`, name).Error
	if err != nil {
		return fmt.Errorf("release failing alert for %q: %w", name, err)
	}
	return nil
}

// reportFailing claims and reports one batch of failing loops, with the same
// delivery rules as reportOverdue: stop reporting once shutdown starts and hand
// the remaining claims back, and hand back a claim whose handler panicked.
func (c *SweepHealthCheck) reportFailing(ctx context.Context) {
	// A pass that shutdown cut short claims nothing more: the query would fail
	// on the cancelled context and log a false error.
	if c.failing == nil || ctx.Err() != nil {
		return
	}
	loops, err := c.failing.ClaimFailingAlerts(ctx, c.reAlertAfter)
	if err != nil {
		c.logger.Error("sweep health check: failing query failed", "error", err)
		return
	}
	if len(loops) == 0 {
		c.logger.Debug("sweep health check: no background loop is failing")
		return
	}
	for _, loop := range loops {
		if ctx.Err() != nil {
			c.logger.Warn("sweep health check: shutting down mid-report, releasing the remaining failing claims",
				"unreported", loop.Name,
			)
			c.releaseClaim(ctx, loop.Name, "unreported", c.failing.ReleaseFailingAlert)
			continue
		}
		c.logger.Error("background sweep failing",
			"service", loop.Name,
			"interval", loop.Interval(),
			"consecutive_failures", loop.ConsecutiveFailures,
			"failing_since", failingSinceAttr(loop.FailingSince),
			"run_count", loop.RunCount,
		)
		if delivered := invokeFailingHandler(loop); !delivered {
			c.releaseClaim(ctx, loop.Name, "undelivered", c.failing.ReleaseFailingAlert)
		}
	}
}

// failingSinceAttr renders failing_since for the log line, naming the
// unrecorded case rather than logging a nil pointer.
func failingSinceAttr(t *time.Time) slog.Value {
	if t == nil {
		return slog.StringValue("not recorded")
	}
	return slog.TimeValue(t.UTC())
}

// runAlertHandler runs an alert handler, recovering any panic it raises, and
// reports whether the report counts as delivered. A nil handler is no sink
// installed (local dev, tests): the caller's log line is the delivery, so the
// claim stands rather than retrying every pass forever.
//
// The recover keeps a monitoring hook from taking down the health check. A
// panic is the one signal that the handler failed, so it is what releases the
// claim.
func runAlertHandler[T any](h func(T), loop T, name, panicMsg string) (delivered bool) {
	if h == nil {
		return true
	}
	defer func() {
		if r := recover(); r != nil {
			delivered = false
			slog.Default().Error(panicMsg,
				"service", name,
				"panic", r,
			)
		}
	}()
	h(loop)
	return true
}
