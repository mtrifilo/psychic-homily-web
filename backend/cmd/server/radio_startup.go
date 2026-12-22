package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/getsentry/sentry-go"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// interruptedRadioRunCloser closes the radio sync runs still at 'running'
// past their run type's age, returning how many it closed per run type.
type interruptedRadioRunCloser interface {
	CloseInterruptedSyncRuns(ctx context.Context, now time.Time) (map[string]int, error)
}

// startRadioFetch starts the radio fetch service unless DISABLE_RADIO_FETCH is
// "1", and returns the cancel for the context it started it with (nil when it
// did not start it). Before starting it, it closes the radio runs still at
// 'running' past their run type's age. A failure to close them is logged and
// passed to reportCloseFailure, and the service starts anyway.
func startRadioFetch(
	getenv func(string) string,
	runs interruptedRadioRunCloser,
	start func(context.Context),
	logger *slog.Logger,
	reportCloseFailure func(error),
) context.CancelFunc {
	if getenv("DISABLE_RADIO_FETCH") == "1" {
		logger.Info("DISABLE_RADIO_FETCH=1: skipping radio fetch service startup")
		return nil
	}

	closeInterruptedRadioRuns(runs, logger, reportCloseFailure)

	ctx, cancel := context.WithCancel(context.Background())
	start(ctx)
	return cancel
}

// interruptedRadioRunCloseTimeout bounds the start-up close of interrupted
// radio runs. The HTTP listener starts after it, so a close that does not
// answer within the bound is abandoned and reported, and start-up goes on.
// The same bound as the boot schema reads: a healthy close answers in
// milliseconds.
const interruptedRadioRunCloseTimeout = 10 * time.Second

// closeInterruptedRadioRuns closes the interrupted radio runs within
// interruptedRadioRunCloseTimeout and logs one line with the number closed per
// run type and in total, zeros included. The line carries counts only, never a
// run's contents. An error or a panic in the close is logged and passed to
// reportFailure, and the function returns normally.
func closeInterruptedRadioRuns(runs interruptedRadioRunCloser, logger *slog.Logger, reportFailure func(error)) {
	defer func() {
		if r := recover(); r != nil {
			err := fmt.Errorf("panic: %v", r)
			logger.Error("radio: closing interrupted sync runs panicked; "+
				"they stay running until a later start closes them", "error", err)
			reportFailure(err)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), interruptedRadioRunCloseTimeout)
	defer cancel()
	closed, err := runs.CloseInterruptedSyncRuns(ctx, time.Now())
	if err != nil {
		logger.Error("radio: could not close interrupted sync runs; "+
			"they stay running until a later start closes them", "error", err)
		reportFailure(err)
		return
	}

	attrs := make([]any, 0, 2*len(closed)+2)
	total := 0
	for _, runType := range catalogm.RadioSyncRunTypes() {
		attrs = append(attrs, runType, closed[runType])
	}
	for _, n := range closed {
		total += n
	}
	attrs = append(attrs, "total", total)
	logger.Info("radio: closed sync runs left running past their run type's age", attrs...)
}

// reportInterruptedRadioRunCloseFailure sends a failed start-up close of
// interrupted radio runs to Sentry.
func reportInterruptedRadioRunCloseFailure(err error) {
	sentry.WithScope(func(scope *sentry.Scope) {
		scope.SetTag("source", "radio.interrupted_runs")
		scope.SetFingerprint([]string{"radio-interrupted-runs", "close-failed"})
		sentry.CaptureException(fmt.Errorf("close interrupted radio sync runs at start-up: %w", err))
	})
}
