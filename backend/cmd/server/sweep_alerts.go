package main

import (
	"errors"
	"log"
	"time"

	"github.com/getsentry/sentry-go"

	servicesshared "psychic-homily-backend/internal/services/shared"
)

// Sentry grouping for the sweep health check's alerts. The fingerprint alone
// decides which issue an event joins (the overdue fingerprint carries the
// failure mode), so changing a fingerprint string re-groups every existing issue
// and can bury an ongoing outage under a new one. The tags are what searches and
// alert rules filter on.
const (
	overdueSweepFingerprint = "background-sweep-overdue"
	failingSweepFingerprint = "background-sweep-failing"
	sweepHealthCheckSource  = "sweep_health_check"
)

// captureOverdueLoop reports a sweep that has stopped running to hub. One issue
// per sweep per failure mode, so a never-run sweep and a stalled one stay
// separable and neither buries the other.
func captureOverdueLoop(hub *sentry.Hub, loop servicesshared.OverdueLoop) {
	hub.WithScope(func(scope *sentry.Scope) {
		mode := loop.FailureMode()
		scope.SetLevel(sentry.LevelError)
		scope.SetTag("service", loop.Name)
		scope.SetTag("source", sweepHealthCheckSource)
		scope.SetTag("failure_mode", mode)
		scope.SetFingerprint([]string{overdueSweepFingerprint, loop.Name, mode})
		scope.SetExtra("overdue_by", loop.Overdue().Round(time.Minute).String())
		scope.SetExtra("last_outcome", loop.OutcomeLabel())
		setRunTraceExtras(scope, runTrace{
			interval:            loop.Interval(),
			consecutiveFailures: loop.ConsecutiveFailures,
			runCount:            loop.RunCount,
			lastCompletedAt:     loop.LastCompletedAt,
			lastSuccessAt:       loop.LastSuccessAt,
			lastRowsProcessed:   loop.LastRowsProcessed,
			lastError:           loop.LastError,
		})
		hub.CaptureException(errors.New(loop.Summary()))
	})
}

// captureFailingLoop reports a sweep that keeps completing failed cycles to
// hub. One issue per sweep, separate from that sweep's overdue issues.
func captureFailingLoop(hub *sentry.Hub, loop servicesshared.FailingLoop) {
	hub.WithScope(func(scope *sentry.Scope) {
		scope.SetLevel(sentry.LevelError)
		scope.SetTag("service", loop.Name)
		scope.SetTag("source", sweepHealthCheckSource)
		scope.SetTag("failure_mode", loop.FailureMode())
		scope.SetFingerprint([]string{failingSweepFingerprint, loop.Name})
		if loop.FailingSince != nil {
			scope.SetExtra("failing_since", loop.FailingSince.UTC().Format(time.RFC3339))
		}
		setRunTraceExtras(scope, runTrace{
			interval:            loop.Interval(),
			consecutiveFailures: loop.ConsecutiveFailures,
			runCount:            loop.RunCount,
			lastCompletedAt:     loop.LastCompletedAt,
			lastSuccessAt:       loop.LastSuccessAt,
			lastRowsProcessed:   loop.LastRowsProcessed,
			lastError:           loop.LastError,
		})
		hub.CaptureException(errors.New(loop.Summary()))
	})
}

// runTrace is the run-state context both sweep alerts attach to their event.
type runTrace struct {
	interval            time.Duration
	consecutiveFailures int
	runCount            int64
	lastCompletedAt     *time.Time
	lastSuccessAt       *time.Time
	lastRowsProcessed   *int64
	lastError           *string
}

// setRunTraceExtras attaches t to scope, leaving out each field the row does
// not have. Both alerts send these fields through this one function.
func setRunTraceExtras(scope *sentry.Scope, t runTrace) {
	scope.SetExtra("interval", t.interval.String())
	scope.SetExtra("consecutive_failures", t.consecutiveFailures)
	scope.SetExtra("run_count", t.runCount)
	if t.lastCompletedAt != nil {
		scope.SetExtra("last_completed_at", t.lastCompletedAt.UTC().Format(time.RFC3339))
	}
	if t.lastSuccessAt != nil {
		scope.SetExtra("last_success_at", t.lastSuccessAt.UTC().Format(time.RFC3339))
	}
	if t.lastRowsProcessed != nil {
		scope.SetExtra("last_rows_processed", *t.lastRowsProcessed)
	}
	if t.lastError != nil {
		scope.SetExtra("last_error", *t.lastError)
	}
}

// flushSweepAlert pushes a sweep alert out before the handler returns, so an
// alert raised moments before a kill (exactly when deploys break sweeps) is
// sent rather than waiting on the process-level Flush that only a graceful
// shutdown runs.
//
// Its result is INFORMATIONAL and is not this event's delivery status. Flush
// drains the whole current batch, which on a live server also holds sampled
// transaction events from concurrent HTTP traffic, and reports whether that
// batch cleared in time, not whether this alert got through. Treating it as
// delivery would release the claim on an ordinary Sentry latency blip and
// re-report every pass for an event that had in fact been delivered. A handler
// panic is the one signal that delivery failed.
func flushSweepAlert(what, name string) {
	if !sentry.Flush(2*time.Second) && sentry.CurrentHub().Client() != nil {
		log.Printf("sentry batch did not flush within 2s while reporting %s sweep %q "+
			"(the event is queued; delivery is not confirmed)", what, name)
	}
}
