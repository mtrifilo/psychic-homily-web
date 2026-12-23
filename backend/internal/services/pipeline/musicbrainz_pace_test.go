package pipeline

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeClock is an mbClock whose time moves only when a caller sleeps, by
// exactly the time asked, so a test of pacing and back-off at their real
// lengths takes no real time. onSleep, when set, runs after the n-th sleep
// (from 1) has moved the time. It is meant for one goroutine at a time.
type fakeClock struct {
	mu      sync.Mutex
	t       time.Time
	sleeps  int
	onSleep func(n int)
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)}
}

func (f *fakeClock) now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.t
}

func (f *fakeClock) sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	if d > 0 {
		f.t = f.t.Add(d)
	}
	f.sleeps++
	n, hook := f.sleeps, f.onSleep
	f.mu.Unlock()
	if hook != nil {
		hook(n)
	}
	return nil
}

// stampingTransport records, on clock, when each request was handed to the
// transport, then sends it.
type stampingTransport struct {
	clock *fakeClock
	mu    sync.Mutex
	sent  []time.Time
}

func (s *stampingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	s.sent = append(s.sent, s.clock.now())
	s.mu.Unlock()
	return http.DefaultTransport.RoundTrip(r)
}

// offsets returns each request's start as time since the first one.
func (s *stampingTransport) offsets() []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]time.Duration, len(s.sent))
	for i, t := range s.sent {
		out[i] = t.Sub(s.sent[0])
	}
	return out
}

// pacedFakeClient is a client from NewMusicBrainzClientWithPace on d, with
// production back-off, timed by a fake clock.
func pacedFakeClient(t *testing.T, d *declineServer, pace time.Duration) (*MusicBrainzClient, *fakeClock, *stampingTransport) {
	t.Helper()
	clock := newFakeClock()
	rt := &stampingTransport{clock: clock}
	c, err := NewMusicBrainzClientWithPace(rt, d.server.URL, pace)
	require.NoError(t, err)
	c.clock = clock
	return c, clock, rt
}

func secs(s ...float64) []time.Duration {
	out := make([]time.Duration, len(s))
	for i, v := range s {
		out[i] = time.Duration(v * float64(time.Second))
	}
	return out
}

// At a 5 s pace every request starts 5 s after the one before, first tries
// and retries alike; a decline's back-off delays a retry further only when
// it ends later (the third decline in a row backs off 8 s).
func TestNewMusicBrainzClientWithPace_SpacesEveryStartRetriesIncluded(t *testing.T) {
	declined := map[int]bool{2: true, 4: true, 5: true, 6: true}
	d := newDeclineServer(t, func(n int) bool { return declined[n] })
	c, _, rt := pacedFakeClient(t, d, 5*time.Second)
	var stats DeclineStats
	view := c.WithDeclineRetry().WithDeclineStats(&stats)

	for i := 0; i < 3; i++ {
		require.NoError(t, lookup(context.Background(), view))
	}

	assert.Equal(t, secs(0, 5, 10, 15, 20, 25, 33), rt.offsets())
	assert.Equal(t, 3, stats.FirstTriesSent)
	assert.Equal(t, 2, stats.FirstTriesDeclined)
	assert.Equal(t, 4, stats.RetriesSent)
	assert.Equal(t, 2, stats.RetriesDeclined)
	assert.Equal(t, 16*time.Second, stats.BackoffWait, "back-offs of 2, 2, 4 and 8 s")
	assert.Len(t, d.requests(), 7)
}

// The pace belongs to the client, so every view of it keeps it: two views
// sending in turn start 5 s apart.
func TestNewMusicBrainzClientWithPace_EveryViewSharesThePace(t *testing.T) {
	d := newDeclineServer(t, func(int) bool { return false })
	c, _, rt := pacedFakeClient(t, d, 5*time.Second)
	retrying, plain := c.WithDeclineRetry(), c.WithDeclineStats(&DeclineStats{})
	assert.Same(t, c.mbGate, retrying.mbGate)
	assert.Equal(t, 5*time.Second, retrying.Pace())
	assert.Equal(t, 5*time.Second, plain.Pace())

	for i := 0; i < 2; i++ {
		require.NoError(t, lookup(context.Background(), retrying))
		require.NoError(t, lookup(context.Background(), plain))
	}
	assert.Equal(t, secs(0, 5, 10, 15), rt.offsets())
}

// A pace faster than the client's own is refused; the client's own pace and
// any slower one are accepted.
func TestNewMusicBrainzClientWithPace_RefusesAFasterPace(t *testing.T) {
	for _, fast := range []time.Duration{-time.Second, 0, time.Millisecond, time.Second, mbRateLimit - time.Nanosecond} {
		c, err := NewMusicBrainzClientWithPace(nil, "", fast)
		assert.Error(t, err, fast)
		assert.Nil(t, c, fast)
	}
	for _, ok := range []time.Duration{mbRateLimit, 5 * time.Second, time.Hour} {
		c, err := NewMusicBrainzClientWithPace(nil, "", ok)
		require.NoError(t, err, ok)
		assert.Equal(t, ok, c.Pace())
		assert.Equal(t, mbBaseURL, c.baseURL)
	}
}

// A client built without a pace keeps 1.1 s between request starts, and a
// decline's 2 s back-off still sets when its retry starts.
func TestNewMusicBrainzClient_DefaultPaceIsUnchanged(t *testing.T) {
	assert.Equal(t, 1100*time.Millisecond, MusicBrainzDefaultPace)
	assert.Equal(t, 1100*time.Millisecond, NewMusicBrainzClient().Pace())
	assert.Equal(t, 1100*time.Millisecond, NewMusicBrainzClientWithTransport(nil, "").Pace())

	d := newDeclineServer(t, func(n int) bool { return n == 3 })
	clock := newFakeClock()
	rt := &stampingTransport{clock: clock}
	c := NewMusicBrainzClientWithTransport(rt, d.server.URL)
	c.clock = clock
	view := c.WithDeclineRetry()
	for i := 0; i < 3; i++ {
		require.NoError(t, lookup(context.Background(), view))
	}
	assert.Equal(t, secs(0, 1.1, 2.2, 4.2), rt.offsets())
}

// A mixed run counts first tries and retries apart, and declines of each:
// one request answered at once, one declined once then answered, one that
// gives up after every retry is declined, and one answered at once after
// it. The totals keep their meaning.
func TestDeclineStats_CountsFirstTriesAndRetriesApart(t *testing.T) {
	declined := map[int]bool{2: true}
	for n := 4; n <= 4+mbDeclineRetries; n++ {
		declined[n] = true
	}
	d := newDeclineServer(t, func(n int) bool { return declined[n] })
	c, _, _ := pacedFakeClient(t, d, 5*time.Second)
	var stats DeclineStats
	view := c.WithDeclineRetry().WithDeclineStats(&stats)

	require.NoError(t, lookup(context.Background(), view))
	require.NoError(t, lookup(context.Background(), view))
	err := lookup(context.Background(), view)
	var gaveUp *DeclinedError
	require.ErrorAs(t, err, &gaveUp)
	assert.False(t, gaveUp.RetriesSuspended)
	require.NoError(t, lookup(context.Background(), view))

	assert.Len(t, d.requests(), 16)
	assert.Equal(t, 16, stats.Requests)
	assert.Equal(t, 13, stats.Declines)
	assert.Equal(t, 12, stats.Retries)
	assert.Equal(t, 4, stats.FirstTriesSent)
	assert.Equal(t, 2, stats.FirstTriesDeclined)
	assert.Equal(t, 12, stats.RetriesSent)
	assert.Equal(t, 11, stats.RetriesDeclined)
}

// A retry refused unsent, because a Retry-After pause began during its
// pacing wait, is counted in Retries but not in RetriesSent; the attempt
// after it is sent and answered.
func TestDeclineStats_RetryRefusedUnsentIsNotSent(t *testing.T) {
	d := newDeclineServer(t, func(n int) bool { return n == 1 })
	c, clock, _ := pacedFakeClient(t, d, 5*time.Second)
	// The retry's first sleep is the 2 s back-off, its second the pacing
	// wait, during which another view is told to pause for a minute.
	clock.onSleep = func(n int) {
		if n == 2 {
			c.recordDecline(time.Minute)
		}
	}
	var stats DeclineStats
	require.NoError(t, lookup(context.Background(), c.WithDeclineRetry().WithDeclineStats(&stats)))

	assert.Len(t, d.requests(), 2)
	assert.Equal(t, 2, stats.Requests)
	assert.Equal(t, 2, stats.Retries)
	assert.Equal(t, 1, stats.RetriesSent)
	assert.Equal(t, 0, stats.RetriesDeclined)
	assert.Equal(t, 1, stats.FirstTriesSent)
	assert.Equal(t, 1, stats.FirstTriesDeclined)
	assert.Equal(t, 1, stats.Declines)
}

// A retry whose context ends during its back-off wait is counted in Retries
// but not in RetriesSent.
func TestDeclineStats_RetryCancelledWhileWaitingIsNotSent(t *testing.T) {
	d := newDeclineServer(t, func(int) bool { return true })
	c, clock, _ := pacedFakeClient(t, d, 5*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clock.onSleep = func(int) { cancel() }
	var stats DeclineStats
	require.ErrorIs(t, lookup(ctx, c.WithDeclineRetry().WithDeclineStats(&stats)), context.Canceled)

	assert.Len(t, d.requests(), 1)
	assert.Equal(t, 1, stats.FirstTriesDeclined)
	assert.Equal(t, 1, stats.Retries)
	assert.Equal(t, 0, stats.RetriesSent)
}
