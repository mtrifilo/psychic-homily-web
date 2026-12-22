package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/getsentry/sentry-go"

	catalogm "psychic-homily-backend/internal/models/catalog"
)

// interruptedRadioRunCloser closes the radio sync runs a stopped server
// process left at 'running', returning how many it closed per run type.
type interruptedRadioRunCloser interface {
	CloseInterruptedSyncRuns(ctx context.Context, now time.Time) (map[string]int, error)
}

// startRadioFetch starts the radio fetch service unless DISABLE_RADIO_FETCH is
// "1", and returns the cancel for the context it started it with (nil when it
// did not start it). Before starting it, it closes the radio runs a previous
// server process left at 'running'. A failure to close them is logged and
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

// closeInterruptedRadioRuns closes the interrupted radio runs and logs one line
// with the number closed per run type and in total, zeros included. The line
// carries counts only, never a run's contents.
func closeInterruptedRadioRuns(runs interruptedRadioRunCloser, logger *slog.Logger, reportFailure func(error)) {
	closed, err := runs.CloseInterruptedSyncRuns(context.Background(), time.Now())
	if err != nil {
		logger.Error("radio: could not close the sync runs a previous server left running; "+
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
	logger.Info("radio: closed sync runs a previous server left running", attrs...)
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
