package main

import (
	"sort"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	servicesshared "psychic-homily-backend/internal/services/shared"
)

func onlyEvent(t *testing.T, events []*sentry.Event) *sentry.Event {
	t.Helper()
	require.Len(t, events, 1)
	return events[0]
}

func extraKeys(event *sentry.Event) []string {
	keys := make([]string, 0, len(event.Extra))
	for k := range event.Extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func exceptionValue(t *testing.T, event *sentry.Event) string {
	t.Helper()
	require.NotEmpty(t, event.Exception)
	return event.Exception[len(event.Exception)-1].Value
}

// The overdue alert's grouping is pinned byte for byte: changing it re-groups
// every existing Sentry issue.
func TestCaptureOverdueLoop_GroupingIsPinned(t *testing.T) {
	completed := time.Date(2026, 12, 20, 1, 2, 3, 0, time.UTC)
	for _, tc := range []struct {
		loop   servicesshared.OverdueLoop
		mode   string
		extras []string
	}{
		{
			servicesshared.OverdueLoop{Name: "street_geocode_sweep", IntervalSeconds: 86400, OverdueSeconds: 259200, LastCompletedAt: &completed},
			"stalled",
			[]string{"consecutive_failures", "interval", "last_completed_at", "last_outcome", "overdue_by", "run_count"},
		},
		{
			servicesshared.OverdueLoop{Name: "radio_janitor", IntervalSeconds: 86400, OverdueSeconds: 259200},
			"never_ran",
			[]string{"consecutive_failures", "interval", "last_outcome", "overdue_by", "run_count"},
		},
	} {
		hub, events := recordingSentryHub(t)
		captureOverdueLoop(hub, tc.loop)
		event := onlyEvent(t, events())

		assert.Equal(t, []string{"background-sweep-overdue", tc.loop.Name, tc.mode}, event.Fingerprint)
		assert.Equal(t, map[string]string{
			"service":      tc.loop.Name,
			"source":       "sweep_health_check",
			"failure_mode": tc.mode,
		}, event.Tags)
		assert.Equal(t, sentry.LevelError, event.Level)
		assert.Equal(t, tc.loop.Summary(), exceptionValue(t, event))
		assert.Equal(t, tc.extras, extraKeys(event))
		assert.Equal(t, "24h0m0s", event.Extra["interval"])
		assert.Equal(t, "72h0m0s", event.Extra["overdue_by"])
	}
}

// Every run-state field the overdue row has reaches the event, under the keys
// and in the formats existing Sentry searches use.
func TestCaptureOverdueLoop_SendsEveryRecordedField(t *testing.T) {
	completed := time.Date(2026, 12, 20, 1, 2, 3, 0, time.UTC)
	succeeded := time.Date(2026, 12, 19, 4, 5, 6, 0, time.UTC)
	outcome, lastErr, rows := "error", "upstream 503", int64(42)
	loop := servicesshared.OverdueLoop{
		Name: "radio_fetch", IntervalSeconds: 21600, OverdueSeconds: 50400,
		LastCompletedAt: &completed, LastSuccessAt: &succeeded,
		LastOutcome: &outcome, LastError: &lastErr, LastRowsProcessed: &rows,
		ConsecutiveFailures: 3, RunCount: 17,
	}
	hub, events := recordingSentryHub(t)
	captureOverdueLoop(hub, loop)
	event := onlyEvent(t, events())

	assert.Equal(t, map[string]any{
		"interval":             "6h0m0s",
		"overdue_by":           "14h0m0s",
		"last_outcome":         loop.OutcomeLabel(),
		"consecutive_failures": 3,
		"run_count":            int64(17),
		"last_completed_at":    "2026-12-20T01:02:03Z",
		"last_success_at":      "2026-12-19T04:05:06Z",
		"last_rows_processed":  int64(42),
		"last_error":           "upstream 503",
	}, event.Extra)
}

// The failing alert is its own issue per job, with the fields an operator needs
// and nothing more.
func TestCaptureFailingLoop_GroupingTagsAndExtras(t *testing.T) {
	since := time.Date(2026, 12, 19, 4, 0, 0, 0, time.UTC)
	completed := time.Date(2026, 12, 22, 4, 0, 0, 0, time.UTC)
	success := time.Date(2026, 12, 18, 4, 0, 0, 0, time.UTC)
	rows := int64(0)
	lastErr := "every attempted artist failed (5 of 5)"
	loop := servicesshared.FailingLoop{
		Name:                "artist_location_sweep",
		IntervalSeconds:     86400,
		ConsecutiveFailures: 4,
		FailingSince:        &since,
		LastSuccessAt:       &success,
		LastCompletedAt:     &completed,
		LastRowsProcessed:   &rows,
		LastError:           &lastErr,
		RunCount:            40,
	}

	hub, events := recordingSentryHub(t)
	captureFailingLoop(hub, loop)
	event := onlyEvent(t, events())

	assert.Equal(t, []string{"background-sweep-failing", "artist_location_sweep"}, event.Fingerprint)
	assert.Equal(t, map[string]string{
		"service":      "artist_location_sweep",
		"source":       "sweep_health_check",
		"failure_mode": "failing",
	}, event.Tags)
	assert.Equal(t, sentry.LevelError, event.Level)
	assert.Equal(t,
		`background sweep "artist_location_sweep" is failing: 4 failed runs in a row since 2026-12-19 04:00 UTC (interval 24h0m0s)`,
		exceptionValue(t, event))
	assert.Equal(t, []string{
		"consecutive_failures", "failing_since", "interval", "last_completed_at",
		"last_error", "last_rows_processed", "last_success_at", "run_count",
	}, extraKeys(event))
	assert.Equal(t, "24h0m0s", event.Extra["interval"])
	assert.Equal(t, 4, event.Extra["consecutive_failures"])
	assert.Equal(t, "2026-12-19T04:00:00Z", event.Extra["failing_since"])
	assert.Equal(t, "2026-12-18T04:00:00Z", event.Extra["last_success_at"])
	assert.Equal(t, "2026-12-22T04:00:00Z", event.Extra["last_completed_at"])
	assert.Equal(t, int64(0), event.Extra["last_rows_processed"])
	assert.Equal(t, lastErr, event.Extra["last_error"])
	assert.Equal(t, int64(40), event.Extra["run_count"])
}

// A failing loop with no recorded streak start and no history still reports,
// leaving out the fields it does not have.
func TestCaptureFailingLoop_OmitsAbsentFields(t *testing.T) {
	hub, events := recordingSentryHub(t)
	captureFailingLoop(hub, servicesshared.FailingLoop{Name: "page_refresh", IntervalSeconds: 30, ConsecutiveFailures: 10})
	event := onlyEvent(t, events())

	assert.Equal(t, []string{"consecutive_failures", "interval", "run_count"}, extraKeys(event))
	assert.Equal(t, []string{"background-sweep-failing", "page_refresh"}, event.Fingerprint)
}
