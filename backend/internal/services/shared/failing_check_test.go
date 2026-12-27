package shared

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeFailingClaimer stands in for the store's failing claim, recording which
// claims were handed back and whether on an already-cancelled context.
type fakeFailingClaimer struct {
	mu                     sync.Mutex
	loops                  []FailingLoop
	err                    error
	window                 time.Duration
	claims                 int
	released               []string
	releasedOnCancelledCtx []string
	// onClaim runs inside ClaimFailingAlerts, after the claim is granted: a
	// shutdown landing between the claim and the reports.
	onClaim func()
}

func (f *fakeFailingClaimer) ClaimFailingAlerts(_ context.Context, reAlertAfter time.Duration) ([]FailingLoop, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.claims++
	f.window = reAlertAfter
	if f.err != nil {
		return nil, f.err
	}
	if f.onClaim != nil {
		f.onClaim()
	}
	return f.loops, nil
}

func (f *fakeFailingClaimer) ReleaseFailingAlert(ctx context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.released = append(f.released, name)
	if ctx.Err() != nil {
		f.releasedOnCancelledCtx = append(f.releasedOnCancelledCtx, name)
	}
	return nil
}

func newTestHealthCheckWithFailing(overdue *fakeClaimer, failing *fakeFailingClaimer) *SweepHealthCheck {
	c := newTestHealthCheck(overdue)
	c.failing = failing
	return c
}

func failingFixture(name string) FailingLoop {
	return FailingLoop{Name: name, IntervalSeconds: 3600, ConsecutiveFailures: 10}
}

// A failed overdue query must not skip the failing check.
func TestOverdueQueryFailureStillRunsFailingCheck(t *testing.T) {
	logs := withCapturedSlog(t)
	var reported []string
	SetFailingHandler(func(loop FailingLoop) { reported = append(reported, loop.Name) })
	t.Cleanup(func() { SetFailingHandler(nil) })

	failing := &fakeFailingClaimer{loops: []FailingLoop{failingFixture("still-reported")}}
	newTestHealthCheckWithFailing(&fakeClaimer{err: errors.New("connection refused")}, failing).
		RunCheckNow(context.Background())

	assert.Equal(t, []string{"still-reported"}, reported)
	assert.Contains(t, logs.String(), "sweep health check: overdue query failed")
	assert.Equal(t, defaultReAlertWindow, failing.window, "the failing claim gets the same re-alert window")
}

// A failed failing query must not cost the overdue report, and is logged.
func TestFailingQueryFailureDoesNotSkipOverdueCheck(t *testing.T) {
	logs := withCapturedSlog(t)
	var overdue []string
	SetOverdueHandler(func(loop OverdueLoop) { overdue = append(overdue, loop.Name) })
	t.Cleanup(func() { SetOverdueHandler(nil) })

	claimer := &fakeClaimer{loops: []OverdueLoop{{Name: "stopped", IntervalSeconds: 3600, OverdueSeconds: 99999}}}
	newTestHealthCheckWithFailing(claimer, &fakeFailingClaimer{err: errors.New("connection refused")}).
		RunCheckNow(context.Background())

	assert.Equal(t, []string{"stopped"}, overdue)
	assert.Contains(t, logs.String(), "sweep health check: failing query failed")
}

// A failing handler that panics hands its claim back so the next pass retries,
// and does not stop the next loop being reported.
func TestPanickingFailingHandlerReleasesItsClaim(t *testing.T) {
	logs := withCapturedSlog(t)
	var reached []string
	SetFailingHandler(func(loop FailingLoop) {
		reached = append(reached, loop.Name)
		panic("sentry exploded")
	})
	t.Cleanup(func() { SetFailingHandler(nil) })

	failing := &fakeFailingClaimer{loops: []FailingLoop{failingFixture("first"), failingFixture("second")}}
	newTestHealthCheckWithFailing(&fakeClaimer{}, failing).RunCheckNow(context.Background())

	assert.Equal(t, []string{"first", "second"}, reached)
	assert.ElementsMatch(t, []string{"first", "second"}, failing.released)
	assert.Empty(t, failing.releasedOnCancelledCtx)
	assert.Contains(t, logs.String(), "failing handler itself panicked")
}

// A delivered report keeps its claim.
func TestDeliveredFailingAlertIsNotReleased(t *testing.T) {
	SetFailingHandler(func(FailingLoop) {})
	t.Cleanup(func() { SetFailingHandler(nil) })

	failing := &fakeFailingClaimer{loops: []FailingLoop{failingFixture("delivered")}}
	newTestHealthCheckWithFailing(&fakeClaimer{}, failing).RunCheckNow(context.Background())

	assert.Empty(t, failing.released)
}

// Shutdown mid-report hands every remaining failing claim back on a detached
// context, and reports none of them.
func TestShutdownReleasesFailingClaimsOnADetachedContext(t *testing.T) {
	withCapturedSlog(t)
	SetFailingHandler(func(FailingLoop) { t.Error("no alert should be reported after shutdown starts") })
	t.Cleanup(func() { SetFailingHandler(nil) })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	failing := &fakeFailingClaimer{
		loops:   []FailingLoop{failingFixture("caught-a"), failingFixture("caught-b")},
		onClaim: cancel,
	}
	newTestHealthCheckWithFailing(&fakeClaimer{}, failing).RunCheckNow(ctx)

	assert.Equal(t, []string{"caught-a", "caught-b"}, failing.released)
	assert.Empty(t, failing.releasedOnCancelledCtx, "the release must use a detached context")
}

// A pass that shutdown has already cancelled makes no failing claim, so it
// logs no false query failure and strands no claim.
func TestCancelledPassMakesNoFailingClaim(t *testing.T) {
	logs := withCapturedSlog(t)
	failing := &fakeFailingClaimer{loops: []FailingLoop{failingFixture("never-claimed")}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	newTestHealthCheckWithFailing(&fakeClaimer{}, failing).RunCheckNow(ctx)

	assert.Zero(t, failing.claims)
	assert.NotContains(t, logs.String(), "failing query failed")
}

// With no handler installed the log line is the delivery and the claim stands.
func TestNilFailingHandlerLogsAndKeepsTheClaim(t *testing.T) {
	SetFailingHandler(nil)
	logs := withCapturedSlog(t)

	failing := &fakeFailingClaimer{loops: []FailingLoop{failingFixture("unwatched")}}
	newTestHealthCheckWithFailing(&fakeClaimer{}, failing).RunCheckNow(context.Background())

	assert.Contains(t, logs.String(), "background sweep failing")
	assert.Contains(t, logs.String(), "unwatched")
	assert.Empty(t, failing.released)
}

// A healthy pass reports nothing through the failing handler, and the failing
// check still runs.
func TestHealthyPassInvokesNoFailingHandler(t *testing.T) {
	var called int
	SetFailingHandler(func(FailingLoop) { called++ })
	t.Cleanup(func() { SetFailingHandler(nil) })

	failing := &fakeFailingClaimer{}
	newTestHealthCheckWithFailing(&fakeClaimer{}, failing).RunCheckNow(context.Background())

	assert.Zero(t, called)
	assert.Equal(t, 1, failing.claims, "the failing check runs on every pass")
}

// The failing alert's mode and title.
func TestFailingAlertStrings(t *testing.T) {
	assert.Equal(t, "failing", FailureModeFailing)

	since := time.Date(2026, 12, 22, 4, 38, 59, 999, time.FixedZone("MST", -7*3600))
	ten := FailingLoop{Name: "page_refresh", IntervalSeconds: 30, ConsecutiveFailures: 10, FailingSince: &since}
	assert.Equal(t, FailureModeFailing, ten.FailureMode())
	assert.Equal(t, `background sweep "page_refresh" is failing: 10 failed runs in a row since 2026-12-22 11:38 UTC (interval 30s)`,
		ten.Summary())

	one := FailingLoop{Name: "radio_schedule", IntervalSeconds: 7 * 86400, ConsecutiveFailures: 1, FailingSince: &since}
	assert.Equal(t, `background sweep "radio_schedule" is failing: 1 failed run since 2026-12-22 11:38 UTC (interval 168h0m0s)`,
		one.Summary())

	unrecorded := FailingLoop{Name: "street_geocode_sweep", IntervalSeconds: 86400, ConsecutiveFailures: 10}
	assert.Equal(t, `background sweep "street_geocode_sweep" is failing: 10 failed runs in a row, start of the streak not recorded (interval 24h0m0s)`,
		unrecorded.Summary())
}

// The owner's rule is fixed in code.
func TestFailingThresholdsAreTheOwnersRule(t *testing.T) {
	require.Equal(t, 10, failingAlertRuns)
	require.Equal(t, 72*time.Hour, failingAlertAge)
	require.Equal(t, time.Hour, failingFastLoopInterval)
	require.Equal(t, time.Hour, failingFastLoopMinAge)
}

// The start line names every limit of the failing rule, the fast-loop ones
// included, so an operator reading the log sees the whole rule.
func TestHealthCheckStartLineLogsTheFailingRule(t *testing.T) {
	logs := withCapturedSlog(t)
	check := newTestHealthCheckWithFailing(&fakeClaimer{}, &fakeFailingClaimer{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	check.Start(ctx)
	check.Stop()

	var start map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry))
		if entry["msg"] == "sweep health check started" {
			start = entry
		}
	}
	require.NotNil(t, start, "the start line must be logged")
	assert.Equal(t, float64(failingAlertRuns), start["failing_after_runs"])
	for key, want := range map[string]time.Duration{
		"failing_after":               failingAlertAge,
		"failing_fast_interval_below": failingFastLoopInterval,
		"failing_fast_after":          failingFastLoopMinAge,
	} {
		assert.Equal(t, float64(want), start[key], key)
	}
}

// The SQL fragments both claims paste into a named-parameter query must stay
// parseable in GORM's named mode: a "?" anywhere (a SQL comment included)
// binds the whole argument map as one positional value, and an @name not
// followed by a space, comma, parenthesis, quote, semicolon or line break is
// left unbound. Either breaks the claim on every pass.
func TestClaimFragmentsSurviveNamedParameterMode(t *testing.T) {
	unboundName := regexp.MustCompile(`@\w+[^\w ,)\r\n;'"]`)
	for name, fragment := range map[string]string{
		"registeredLoopCondition": registeredLoopCondition,
		"overdueLoopCondition":    overdueLoopCondition,
		"recordedFailingSince":    recordedFailingSince,
		"failingRuleCondition":    failingRuleCondition,
	} {
		assert.NotContains(t, fragment, "?", name)
		assert.Empty(t, unboundName.FindAllString(fragment, -1), name)
	}
}
