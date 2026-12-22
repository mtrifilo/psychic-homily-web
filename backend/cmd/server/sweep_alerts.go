package main

import (
	"errors"
	"log"
	"time"

	"github.com/getsentry/sentry-go"

	servicesshared "psychic-homily-backend/internal/services/shared"
)

// Sentry grouping for the sweep health check's alerts. The fingerprint and the
// failure_mode tag decide which issue an event joins, so changing either
// re-groups every existing issue and can bury an ongoing outage under a new one.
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
		scope.SetExtra("interval", loop.Interval().String())
		scope.SetExtra("overdue_by", loop.Overdue().Round(time.Minute).String())
		scope.SetExtra("last_outcome", loop.OutcomeLabel())
		scope.SetExtra("consecutive_failures", loop.ConsecutiveFailures)
		scope.SetExtra("run_count", loop.RunCount)
		if loop.LastCompletedAt != nil {
			scope.SetExtra("last_completed_at", loop.LastCompletedAt.UTC().Format(time.RFC3339))
		}
		if loop.LastSuccessAt != nil {
			scope.SetExtra("last_success_at", loop.LastSuccessAt.UTC().Format(time.RFC3339))
		}
		if loop.LastRowsProcessed != nil {
			scope.SetExtra("last_rows_processed", *loop.LastRowsProcessed)
		}
		if loop.LastError != nil {
			scope.SetExtra("last_error", *loop.LastError)
		}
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
		scope.SetExtra("interval", loop.Interval().String())
		scope.SetExtra("consecutive_failures", loop.ConsecutiveFailures)
		scope.SetExtra("run_count", loop.RunCount)
		if loop.FailingSince != nil {
			scope.SetExtra("failing_since", loop.FailingSince.UTC().Format(time.RFC3339))
		}
		if loop.LastCompletedAt != nil {
			scope.SetExtra("last_completed_at", loop.LastCompletedAt.UTC().Format(time.RFC3339))
		}
		if loop.LastSuccessAt != nil {
			scope.SetExtra("last_success_at", loop.LastSuccessAt.UTC().Format(time.RFC3339))
		}
		if loop.LastRowsProcessed != nil {
			scope.SetExtra("last_rows_processed", *loop.LastRowsProcessed)
		}
		if loop.LastError != nil {
			scope.SetExtra("last_error", *loop.LastError)
		}
		hub.CaptureException(errors.New(loop.Summary()))
	})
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
