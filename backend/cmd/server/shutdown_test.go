package main

import (
	"bytes"
	"context"
	"errors"
	"log"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// shutdownTestGuard bounds every wait in these tests. It is a failure deadline
// only: a passing test never reaches it.
const shutdownTestGuard = 5 * time.Second

// stepRecorder records the shutdown steps in the order they happen.
type stepRecorder struct {
	mu    sync.Mutex
	steps []string
}

func (r *stepRecorder) add(step string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.steps = append(r.steps, step)
}

func (r *stepRecorder) list() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.steps)
}

// lockedBuffer is a bytes.Buffer safe for the concurrent writes of a logger.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	text := strings.TrimSpace(b.buf.String())
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// fakeServices builds one service per name. A service named in stuck has a
// Stop that does not return until the test ends. Each Stop sends its
// service's name on the settled channel once it has done all it will do
// before the test ends: a Stop that returns sends just before returning, and
// a stuck Stop sends once it has been called, just before it blocks.
func fakeServices(t *testing.T, rec *stepRecorder, names []string, stuck ...string) ([]backgroundService, <-chan string) {
	t.Helper()
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	settled := make(chan string, len(names))

	services := make([]backgroundService, 0, len(names))
	for _, name := range names {
		isStuck := slices.Contains(stuck, name)
		services = append(services, backgroundService{
			name:   name,
			cancel: func() { rec.add("cancel " + name) },
			stop: func() {
				rec.add("stop " + name)
				settled <- name
				if isStuck {
					<-release
				}
			},
		})
	}
	return services, settled
}

// stillStoppingPrefix begins the line run logs when the deadline passes.
const stillStoppingPrefix = "WARNING: background services did not stop by the shutdown deadline and are left running: "

// assertNamesStillStopping checks a list of services named as still stopping:
// every stuck service is in it, and it holds no other names than those of all,
// in the order of all. A service whose Stop returned can still be named,
// because its fake signals the test just before stopBackgroundServices hears
// of the return.
func assertNamesStillStopping(t *testing.T, got, all []string, stuck ...string) {
	t.Helper()
	for _, name := range stuck {
		assert.Contains(t, got, name, "a stuck service is named")
	}
	next := 0
	for _, name := range got {
		i := slices.Index(all[next:], name)
		if !assert.GreaterOrEqual(t, i, 0, "%q is a service, named once, in list order: %v", name, got) {
			return
		}
		next += i + 1
	}
}

// stillStoppingNames returns the names in the still-stopping line among lines,
// failing the test when there is no such line.
func stillStoppingNames(t *testing.T, lines []string) []string {
	t.Helper()
	for _, line := range lines {
		if names, ok := strings.CutPrefix(line, stillStoppingPrefix); ok {
			return strings.Split(names, ", ")
		}
	}
	t.Fatalf("no line names the services still stopping: %q", lines)
	return nil
}

// fakeSequence is a shutdown sequence whose every step is a fake that records
// itself, with the given services. Its stop deadline is an hour, so a test
// whose services all stop fails at shutdownTestGuard if run waits for it.
func fakeSequence(rec *stepRecorder, logs *lockedBuffer, services []backgroundService) shutdownSequence {
	step := func(name string) func(context.Context) error {
		return func(context.Context) error {
			rec.add(name)
			return nil
		}
	}
	return shutdownSequence{
		logger:                      log.New(logs, "", 0),
		flushHeldDiscord:            func() { rec.add("flush held discord") },
		services:                    services,
		stopTimeout:                 time.Hour,
		shutdownHTTP:                step("http shutdown"),
		drainAuditWrites:            step("audit drain"),
		drainCalendarFeedReadWrites: step("calendar read drain"),
		drainActiveDayWrites:        step("active day drain"),
		drainSignupStepWrites:       step("signup step drain"),
		drainVisitorActionWrites:    step("visitor action drain"),
		shutdownDiscord:             step("discord shutdown"),
	}
}

// runAsync runs the sequence on its own goroutine, with stopDeadline ending
// the services' stop deadline if it is done before seq.stopTimeout passes,
// and returns its result.
func runAsync(seq shutdownSequence, stopDeadline context.Context) <-chan error {
	done := make(chan error, 1)
	go func() { done <- seq.run(stopDeadline) }()
	return done
}

// receive returns the value sent on ch, failing the test if none arrives
// within shutdownTestGuard.
func receive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(shutdownTestGuard):
		t.Fatalf("%s did not return within %s", what, shutdownTestGuard)
		var zero T
		return zero
	}
}

func waitForRun(t *testing.T, done <-chan error) error {
	t.Helper()
	return receive(t, done, "the shutdown sequence")
}

// waitForSettled waits until each named service's Stop has settled (see
// fakeServices).
func waitForSettled(t *testing.T, settled <-chan string, names ...string) {
	t.Helper()
	want := map[string]bool{}
	for _, name := range names {
		want[name] = true
	}
	for len(want) > 0 {
		select {
		case name := <-settled:
			delete(want, name)
		case <-time.After(shutdownTestGuard):
			t.Fatalf("Stop never settled for %v", want)
		}
	}
}

// afterStops returns the steps after the last cancel, leaving out the Stops:
// each Stop runs on its own goroutine, so a Stop given up on can be recorded
// among the steps after it, or not at all.
func afterStops(steps []string) []string {
	last := -1
	for i, s := range steps {
		if strings.HasPrefix(s, "cancel ") {
			last = i
		}
	}
	var after []string
	for _, s := range steps[last+1:] {
		if !strings.HasPrefix(s, "stop ") {
			after = append(after, s)
		}
	}
	return after
}

var drainSteps = []string{"http shutdown", "audit drain", "calendar read drain", "active day drain", "signup step drain", "visitor action drain", "discord shutdown"}

// One background service whose Stop never returns must not keep the HTTP
// shutdown, the drains or the Discord wait from running.
func TestShutdown_StuckServiceDoesNotSkipTheDrains(t *testing.T) {
	rec := &stepRecorder{}
	logs := &lockedBuffer{}
	services, settled := fakeServices(t, rec, []string{"first", "second", "stuck"}, "stuck")
	deadline, passDeadline := context.WithCancel(context.Background())
	defer passDeadline()

	done := runAsync(fakeSequence(rec, logs, services), deadline)
	waitForSettled(t, settled, "first", "second", "stuck")
	passDeadline()
	require.NoError(t, waitForRun(t, done))

	steps := rec.list()
	assert.Equal(t, "flush held discord", steps[0])
	assert.Equal(t, drainSteps, afterStops(steps), "every step after the stops runs, in order")

	lines := logs.lines()
	require.Len(t, lines, 2)
	assertNamesStillStopping(t, stillStoppingNames(t, lines), []string{"first", "second", "stuck"}, "stuck")
	assert.Equal(t, uncleanStopLine, lines[1])
	assert.NotContains(t, strings.Join(lines, "\n"), cleanStopLine)
}

// The deadline main uses is s.stopTimeout itself: with a context that never
// ends, a stuck Stop is given up on when stopTimeout passes, and the steps
// after the stops still run.
func TestShutdown_StopTimeoutAloneEndsTheWait(t *testing.T) {
	rec := &stepRecorder{}
	logs := &lockedBuffer{}
	services, _ := fakeServices(t, rec, []string{"stuck"}, "stuck")
	seq := fakeSequence(rec, logs, services)
	seq.stopTimeout = 10 * time.Millisecond

	require.NoError(t, waitForRun(t, runAsync(seq, context.Background())))

	assert.Equal(t, drainSteps, afterStops(rec.list()))
	assert.Equal(t, []string{stillStoppingPrefix + "stuck", uncleanStopLine}, logs.lines())
}

// A stuck Stop keeps neither the cancel nor the Stop from any other service,
// including the services listed after it, and every cancel comes before any
// Stop.
func TestShutdown_EveryServiceIsCancelledAndStoppedPastAStuckOne(t *testing.T) {
	rec := &stepRecorder{}
	logs := &lockedBuffer{}
	names := []string{"stuck", "second", "third", "fourth"}
	services, settled := fakeServices(t, rec, names, "stuck")

	// The last cancel yields first, so a Stop already started by then has run
	// far enough to be recorded, and then looks for one.
	var stopBeforeLastCancel bool
	last := &services[len(services)-1]
	cancelLast := last.cancel
	last.cancel = func() {
		for range 100 {
			runtime.Gosched()
		}
		stopBeforeLastCancel = slices.ContainsFunc(rec.list(), func(s string) bool {
			return strings.HasPrefix(s, "stop ")
		})
		cancelLast()
	}

	deadline, passDeadline := context.WithCancel(context.Background())
	defer passDeadline()

	done := runAsync(fakeSequence(rec, logs, services), deadline)
	waitForSettled(t, settled, names...)
	passDeadline()
	require.NoError(t, waitForRun(t, done))

	steps := rec.list()
	assert.False(t, stopBeforeLastCancel, "a Stop started before the last cancel: %v", steps)
	var cancels []string
	for _, step := range steps[1 : 1+len(names)] {
		cancels = append(cancels, strings.TrimPrefix(step, "cancel "))
	}
	assert.ElementsMatch(t, names, cancels, "every service is cancelled before any Stop: %v", steps)
	for _, name := range names {
		assert.Contains(t, steps, "stop "+name)
	}
	assertNamesStillStopping(t, stillStoppingNames(t, logs.lines()), names, "stuck")
}

// When every Stop returns, the sequence goes on at once, without waiting for
// the deadline, and ends with the clean line.
func TestShutdown_PromptStopsDoNotWaitForTheDeadline(t *testing.T) {
	rec := &stepRecorder{}
	logs := &lockedBuffer{}
	names := []string{"one", "two", "three"}
	services, _ := fakeServices(t, rec, names)

	// fakeSequence's stop deadline is an hour and the context never ends, so
	// run returns within shutdownTestGuard only if it does not wait for either.
	done := runAsync(fakeSequence(rec, logs, services), context.Background())
	require.NoError(t, waitForRun(t, done))

	steps := rec.list()
	assert.Equal(t, "flush held discord", steps[0])
	for _, name := range names {
		assert.Contains(t, steps, "stop "+name)
	}
	assert.Equal(t, drainSteps, afterStops(steps))
	assert.Equal(t, []string{cleanStopLine}, logs.lines())
}

func TestShutdown_NoServicesStopsCleanly(t *testing.T) {
	rec := &stepRecorder{}
	logs := &lockedBuffer{}

	done := runAsync(fakeSequence(rec, logs, nil), context.Background())
	require.NoError(t, waitForRun(t, done))

	assert.Equal(t, append([]string{"flush held discord"}, drainSteps...), rec.list())
	assert.Equal(t, []string{cleanStopLine}, logs.lines())
}

// The services still stopping at the deadline are all named, in list order.
func TestStopBackgroundServices_NamesEveryServiceStillStopping(t *testing.T) {
	rec := &stepRecorder{}
	names := []string{"a", "b", "c", "d"}
	services, settled := fakeServices(t, rec, names, "d", "b")
	deadline, passDeadline := context.WithCancel(context.Background())

	result := make(chan []string, 1)
	go func() { result <- stopBackgroundServices(deadline, services) }()
	waitForSettled(t, settled, names...)
	passDeadline()

	assertNamesStillStopping(t, receive(t, result, "stopBackgroundServices"), names, "b", "d")
}

// An HTTP shutdown error is returned for main to report, after the drains and
// the Discord wait, and no final line is logged.
func TestShutdown_HTTPErrorIsReturnedAfterEveryStep(t *testing.T) {
	rec := &stepRecorder{}
	logs := &lockedBuffer{}
	seq := fakeSequence(rec, logs, nil)
	httpErr := errors.New("requests still in flight")
	seq.shutdownHTTP = func(context.Context) error {
		rec.add("http shutdown")
		return httpErr
	}

	err := waitForRun(t, runAsync(seq, context.Background()))

	assert.ErrorIs(t, err, httpErr)
	assert.Equal(t, append([]string{"flush held discord"}, drainSteps...), rec.list())
	assert.Empty(t, logs.lines(), "nothing is logged")
}

// Each step after the stops keeps its own deadline; the drains share one.
func TestShutdown_StepsKeepTheirOwnDeadlines(t *testing.T) {
	seq := fakeSequence(&stepRecorder{}, &lockedBuffer{}, nil)

	var mu sync.Mutex
	deadlines := map[string]time.Time{}
	record := func(step string) func(context.Context) error {
		return func(ctx context.Context) error {
			d, ok := ctx.Deadline()
			assert.True(t, ok, "%s has no deadline", step)
			mu.Lock()
			defer mu.Unlock()
			deadlines[step] = d
			return nil
		}
	}
	seq.shutdownHTTP = record("http")
	seq.drainAuditWrites = record("audit")
	seq.drainCalendarFeedReadWrites = record("calendar")
	seq.drainActiveDayWrites = record("active days")
	seq.drainSignupStepWrites = record("signup steps")
	seq.drainVisitorActionWrites = record("visitor actions")
	seq.shutdownDiscord = record("discord")

	start := time.Now()
	require.NoError(t, waitForRun(t, runAsync(seq, context.Background())))

	for step, budget := range map[string]time.Duration{
		"http":         httpShutdownTimeout,
		"audit":        auditDrainTimeout,
		"calendar":     auditDrainTimeout,
		"active days":  auditDrainTimeout,
		"signup steps": auditDrainTimeout,
		"discord":      discordFlushTimeout,
	} {
		got := deadlines[step].Sub(start)
		assert.GreaterOrEqual(t, got, budget, step)
		assert.Less(t, got, budget+time.Second, step)
	}
	assert.Equal(t, deadlines["audit"], deadlines["calendar"], "the drains share one deadline")
	assert.Equal(t, deadlines["audit"], deadlines["active days"], "the drains share one deadline")
	assert.Equal(t, deadlines["audit"], deadlines["signup steps"], "the drains share one deadline")
	assert.Equal(t, deadlines["audit"], deadlines["visitor actions"], "the drains share one deadline")
}

// A sequence built without a stop timeout gives the services the production
// deadline, not an already-expired one.
func TestShutdown_ZeroStopTimeoutMeansTheProductionDeadline(t *testing.T) {
	assert.Equal(t, backgroundStopTimeout, shutdownSequence{}.servicesStopTimeout())
	assert.Equal(t, 10*time.Millisecond, shutdownSequence{stopTimeout: 10 * time.Millisecond}.servicesStopTimeout())
}

func TestStartedServicesSkipsServicesThatNeverStarted(t *testing.T) {
	started := startedServices(
		backgroundService{name: "on", cancel: func() {}, stop: func() {}},
		backgroundService{name: "off"},
		backgroundService{name: "also_on", cancel: func() {}, stop: func() {}},
	)
	var names []string
	for _, svc := range started {
		names = append(names, svc.name)
	}
	assert.Equal(t, []string{"on", "also_on"}, names)
}
