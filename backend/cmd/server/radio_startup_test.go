package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeRunCloser records the order of calls into the shared log and answers
// with closed and err.
type fakeRunCloser struct {
	calls  *[]string
	closed map[string]int
	err    error
}

func (f fakeRunCloser) CloseInterruptedSyncRuns(_ context.Context, _ time.Time) (map[string]int, error) {
	*f.calls = append(*f.calls, "close")
	return f.closed, f.err
}

func envWith(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

// logLines decodes the JSON log lines written to buf.
func logLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var lines []map[string]any
	for _, raw := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if raw == "" {
			continue
		}
		var line map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &line))
		lines = append(lines, line)
	}
	return lines
}

func TestStartRadioFetch_ClosesInterruptedRunsBeforeStarting(t *testing.T) {
	var calls []string
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	var reported []error

	cancel := startRadioFetch(envWith(nil),
		fakeRunCloser{calls: &calls, closed: map[string]int{"fetch": 2}},
		func(ctx context.Context) {
			calls = append(calls, "start")
			assert.NoError(t, ctx.Err())
		},
		logger, func(err error) { reported = append(reported, err) })

	require.NotNil(t, cancel)
	cancel()
	assert.Equal(t, []string{"close", "start"}, calls)
	assert.Empty(t, reported)
}

func TestStartRadioFetch_DisabledSkipsTheCloseAndTheService(t *testing.T) {
	var calls []string
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	cancel := startRadioFetch(envWith(map[string]string{"DISABLE_RADIO_FETCH": "1"}),
		fakeRunCloser{calls: &calls, closed: map[string]int{"fetch": 2}},
		func(context.Context) { calls = append(calls, "start") },
		logger, func(error) { t.Fatal("nothing to report") })

	assert.Nil(t, cancel)
	assert.Empty(t, calls, "neither the close nor the service runs")
	lines := logLines(t, &buf)
	require.Len(t, lines, 1)
	assert.Equal(t, "DISABLE_RADIO_FETCH=1: skipping radio fetch service startup", lines[0]["msg"])
}

// Only the exact value "1" disables the service, as for every DISABLE_* flag.
func TestStartRadioFetch_OtherDisableValuesStillClose(t *testing.T) {
	for _, value := range []string{"", "0", "true"} {
		var calls []string
		cancel := startRadioFetch(envWith(map[string]string{"DISABLE_RADIO_FETCH": value}),
			fakeRunCloser{calls: &calls, closed: map[string]int{}},
			func(context.Context) { calls = append(calls, "start") },
			slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), func(error) {})
		require.NotNil(t, cancel, "DISABLE_RADIO_FETCH=%q", value)
		cancel()
		assert.Equal(t, []string{"close", "start"}, calls, "DISABLE_RADIO_FETCH=%q", value)
	}
}

func TestStartRadioFetch_CloseFailureIsReportedAndTheServiceStillStarts(t *testing.T) {
	var calls []string
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	closeErr := errors.New("database unavailable")
	var reported []error

	cancel := startRadioFetch(envWith(nil),
		fakeRunCloser{calls: &calls, err: closeErr},
		func(context.Context) { calls = append(calls, "start") },
		logger, func(err error) { reported = append(reported, err) })

	require.NotNil(t, cancel)
	cancel()
	assert.Equal(t, []string{"close", "start"}, calls)
	require.Len(t, reported, 1)
	assert.ErrorIs(t, reported[0], closeErr)

	lines := logLines(t, &buf)
	require.Len(t, lines, 1)
	assert.Equal(t, "ERROR", lines[0]["level"])
	assert.Equal(t, "database unavailable", lines[0]["error"])
}

// The start-up line carries the count closed per run type, zeros included, and
// the total: no run id, station or any other field of a run.
func TestCloseInterruptedRadioRuns_LogsCountsPerRunTypeOnly(t *testing.T) {
	var calls []string
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	closeInterruptedRadioRuns(
		fakeRunCloser{calls: &calls, closed: map[string]int{"fetch": 3, "rematch": 1}},
		logger, func(error) { t.Fatal("nothing to report") })

	lines := logLines(t, &buf)
	require.Len(t, lines, 1)
	line := lines[0]
	assert.Equal(t, "INFO", line["level"])
	assert.Equal(t, "radio: closed sync runs left running past their run type's age", line["msg"])
	delete(line, "time")
	delete(line, "level")
	delete(line, "msg")
	assert.Equal(t, map[string]any{
		"discover": float64(0),
		"fetch":    float64(3),
		"backfill": float64(0),
		"rematch":  float64(1),
		"total":    float64(4),
	}, line)
}

func TestCloseInterruptedRadioRuns_LogsZerosWhenNothingClosed(t *testing.T) {
	var calls []string
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	closeInterruptedRadioRuns(fakeRunCloser{calls: &calls, closed: map[string]int{}},
		logger, func(error) { t.Fatal("nothing to report") })

	lines := logLines(t, &buf)
	require.Len(t, lines, 1)
	for _, key := range []string{"discover", "fetch", "backfill", "rematch", "total"} {
		assert.Equal(t, float64(0), lines[0][key], key)
	}
}

// timedOutRunCloser records its context's deadline and returns
// context.DeadlineExceeded, as a close on a connection that does not answer
// returns once that deadline passes.
type timedOutRunCloser struct{ deadline *time.Time }

func (b timedOutRunCloser) CloseInterruptedSyncRuns(ctx context.Context, _ time.Time) (map[string]int, error) {
	if d, ok := ctx.Deadline(); ok {
		*b.deadline = d
	}
	return nil, context.DeadlineExceeded
}

// The close gets a deadline interruptedRadioRunCloseTimeout away, and a close
// that times out is reported while the service still starts.
func TestStartRadioFetch_CloseIsBoundedByTheTimeout(t *testing.T) {
	var deadline time.Time
	var reported []error
	started := false
	before := time.Now()

	cancel := startRadioFetch(envWith(nil), timedOutRunCloser{deadline: &deadline},
		func(context.Context) { started = true },
		slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), func(err error) { reported = append(reported, err) })

	require.NotNil(t, cancel)
	cancel()
	assert.True(t, started)
	require.False(t, deadline.IsZero(), "the close gets a context with a deadline")
	assert.WithinDuration(t, before.Add(interruptedRadioRunCloseTimeout), deadline, time.Second)
	require.Len(t, reported, 1)
	assert.ErrorIs(t, reported[0], context.DeadlineExceeded)
}

// panickingRunCloser panics, as a bug in the close would.
type panickingRunCloser struct{}

func (panickingRunCloser) CloseInterruptedSyncRuns(context.Context, time.Time) (map[string]int, error) {
	panic("close blew up")
}

// A panic in the close is reported like an error, and the service still starts.
func TestStartRadioFetch_ClosePanicIsReportedAndTheServiceStillStarts(t *testing.T) {
	var buf bytes.Buffer
	var reported []error
	started := false

	cancel := startRadioFetch(envWith(nil), panickingRunCloser{},
		func(context.Context) { started = true },
		slog.New(slog.NewJSONHandler(&buf, nil)), func(err error) { reported = append(reported, err) })

	require.NotNil(t, cancel)
	cancel()
	assert.True(t, started)
	require.Len(t, reported, 1)
	assert.Contains(t, reported[0].Error(), "close blew up")
	lines := logLines(t, &buf)
	require.Len(t, lines, 1)
	assert.Equal(t, "ERROR", lines[0]["level"])
}
