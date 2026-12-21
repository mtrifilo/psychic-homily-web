package pipeline

import (
	"context"
	"errors"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mbRelsOK is an artist-rels answer with no relations.
const mbRelsOK = `{"relations":[]}`

// declineServer is a fake MusicBrainz whose answer to the n-th request (from
// 1) is chosen by decline: true answers 503 with the given headers and body,
// false answers mbRelsOK. It records when each request arrived.
type declineServer struct {
	server  *httptest.Server
	decline func(n int) bool
	headers map[string]string
	body    string

	mu       sync.Mutex
	arrivals []time.Time
}

func newDeclineServer(t *testing.T, decline func(n int) bool) *declineServer {
	t.Helper()
	d := &declineServer{decline: decline, body: "The MusicBrainz web server is currently busy.\nPlease try again later."}
	d.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		d.mu.Lock()
		d.arrivals = append(d.arrivals, time.Now())
		n := len(d.arrivals)
		declined := d.decline(n)
		headers := d.headers
		d.mu.Unlock()

		if declined {
			for k, v := range headers {
				w.Header().Set(k, v)
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(d.body))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(mbRelsOK))
	}))
	t.Cleanup(d.server.Close)
	return d
}

func (d *declineServer) requests() []time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]time.Time(nil), d.arrivals...)
}

func (d *declineServer) setHeaders(h map[string]string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.headers = h
}

// declineTestClient is a client on d with a 1 ms pace and the given back-off.
func declineTestClient(d *declineServer, base, maxPause time.Duration) *MusicBrainzClient {
	c := newMusicBrainzTestClient(d.server.URL)
	c.backoffBase = base
	c.backoffMax = maxPause
	c.retryAfterMax = 5 * time.Second
	return c
}

func lookup(ctx context.Context, c *MusicBrainzClient) error {
	_, err := c.LookupArtistArtistRelations(ctx, "mbid-1")
	return err
}

func TestMusicBrainzClient_DeclineIsTypedError(t *testing.T) {
	d := newDeclineServer(t, func(int) bool { return true })
	d.setHeaders(map[string]string{
		"Retry-After":           "7",
		"X-RateLimit-Limit":     "1",
		"x-ratelimit-remaining": "0",
		"X-Other":               "not logged",
	})
	c := declineTestClient(d, time.Millisecond, time.Millisecond)

	err := lookup(context.Background(), c)

	var declined *DeclinedError
	require.ErrorAs(t, err, &declined)
	assert.Equal(t, http.StatusServiceUnavailable, declined.StatusCode)
	assert.Equal(t, "7", declined.RetryAfter)
	assert.Equal(t, "X-Ratelimit-Limit=1; X-Ratelimit-Remaining=0", declined.RateLimitHeaders)
	assert.Equal(t, "The MusicBrainz web server is currently busy. Please try again later.", declined.Body)
	assert.False(t, declined.RetriesSuspended)
	assert.Contains(t, err.Error(), `rate limited (HTTP 503, Retry-After "7")`)
	assert.Len(t, d.requests(), 1, "a view without WithDeclineRetry sends once")
}

func TestMusicBrainzClient_DeclineSampleIsTrimmedForLogs(t *testing.T) {
	d := newDeclineServer(t, func(int) bool { return true })
	d.body = strings.Repeat("é", 150) // 300 bytes
	d.setHeaders(map[string]string{"X-RateLimit-Reset": "1\r\n2"})
	c := declineTestClient(d, time.Millisecond, time.Millisecond)

	var declined *DeclinedError
	require.ErrorAs(t, lookup(context.Background(), c), &declined)
	assert.LessOrEqual(t, len(declined.Body), mbDeclineSampleMaxLen)
	assert.Equal(t, strings.Repeat("é", 100), declined.Body, "truncated on a character boundary")
	assert.NotContains(t, declined.RateLimitHeaders, "\n")
}

func TestLogSafe(t *testing.T) {
	assert.Equal(t, "a b c", logSafe(" a\r\nb\tc ", 10))
	assert.Equal(t, "abc", logSafe("abcdef", 3))
	assert.Equal(t, "é", logSafe("éé", 3), "never splits a character")
	assert.Equal(t, "a?b", logSafe("a\xffb", 10))
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		in   string
		want time.Duration
	}{
		{"", 0},
		{"soon", 0},
		{"-5", 0},
		{"0", 0},
		{" 5 ", 5 * time.Second},
		{"99999999999999999", retryAfterParseCap},
		{now.Add(90 * time.Second).Format(http.TimeFormat), 90 * time.Second},
		{now.Add(-time.Minute).Format(http.TimeFormat), 0},
	} {
		assert.Equal(t, tc.want, parseRetryAfter(tc.in, now), "Retry-After %q", tc.in)
	}
}

// pauseAfter records one decline on g and returns the pause it set.
func pauseAfter(g *mbGate, retryAfter time.Duration) time.Duration {
	before := time.Now()
	return g.recordDecline(retryAfter).Sub(before)
}

// The upper bounds allow slack for a stall between taking the time and
// recordDecline taking it; each step doubles, so a stall shorter than one step
// cannot hide a wrong pause.
func TestMBGate_PauseGrowsToCapAndSuccessResets(t *testing.T) {
	g := NewMusicBrainzClient().mbGate
	g.backoffBase = 200 * time.Millisecond
	g.backoffMax = 800 * time.Millisecond
	slack := 150 * time.Millisecond

	for i, want := range []time.Duration{200, 400, 800, 800, 800} {
		want *= time.Millisecond
		got := pauseAfter(g, 0)
		assert.GreaterOrEqual(t, got, want, "decline %d", i+1)
		assert.Less(t, got, want+slack, "decline %d", i+1)
	}

	g.recordSuccess()
	g.notBefore = time.Time{}
	got := pauseAfter(g, 0)
	assert.GreaterOrEqual(t, got, g.backoffBase, "a success resets the growth")
	assert.Less(t, got, g.backoffBase+slack, "a success resets the growth")
}

func TestMBGate_RetryAfterIsHonouredAndCapped(t *testing.T) {
	slack := 150 * time.Millisecond

	g := NewMusicBrainzClient().mbGate
	g.backoffBase = 10 * time.Millisecond
	g.retryAfterMax = time.Second
	got := pauseAfter(g, 400*time.Millisecond)
	assert.GreaterOrEqual(t, got, 400*time.Millisecond, "a longer Retry-After replaces the pause")
	assert.Less(t, got, 400*time.Millisecond+slack)
	until, paused := g.pauseFor(false)
	assert.True(t, paused, "a Retry-After pause binds views that do not wait")
	assert.False(t, until.After(g.notBefore))

	g = NewMusicBrainzClient().mbGate
	g.backoffBase = 10 * time.Millisecond
	g.retryAfterMax = 600 * time.Millisecond
	got = pauseAfter(g, time.Hour)
	assert.GreaterOrEqual(t, got, 600*time.Millisecond, "Retry-After is capped at retryAfterMax")
	assert.Less(t, got, 600*time.Millisecond+slack)

	g = NewMusicBrainzClient().mbGate
	g.backoffBase = 10 * time.Millisecond
	_ = pauseAfter(g, 0)
	_, paused = g.pauseFor(false)
	assert.False(t, paused, "a pause of our own does not bind views that do not wait")
}

func TestMusicBrainzClient_RetryingViewWaitsThePauseAndRecovers(t *testing.T) {
	const declines = 3
	d := newDeclineServer(t, func(n int) bool { return n <= declines })
	base := 40 * time.Millisecond
	c := declineTestClient(d, base, time.Second)

	var stats DeclineStats
	err := lookup(context.Background(), c.WithDeclineRetry().WithDeclineStats(&stats))
	require.NoError(t, err)

	arrivals := d.requests()
	require.Len(t, arrivals, declines+1)
	for i := 1; i < len(arrivals); i++ {
		want := base << (i - 1)
		assert.GreaterOrEqual(t, arrivals[i].Sub(arrivals[i-1]), want,
			"request %d left before the pause after decline %d ended", i+1, i)
	}
	assert.Equal(t, declines, stats.Declines)
	assert.Equal(t, declines, stats.Retries)
	// Each wait starts just after its pause began, so allow a little less.
	assert.GreaterOrEqual(t, stats.BackoffWait, base+2*base+4*base-10*time.Millisecond)
	require.NotNil(t, stats.Sample)
	assert.Equal(t, http.StatusServiceUnavailable, stats.Sample.StatusCode)
	assert.Equal(t, 0, c.consecutiveDeclines, "the success reset the growth")
}

func TestMusicBrainzClient_RetryingViewHonoursRetryAfter(t *testing.T) {
	d := newDeclineServer(t, func(n int) bool { return n == 1 })
	d.setHeaders(map[string]string{"Retry-After": "1"})
	c := declineTestClient(d, time.Millisecond, time.Millisecond)

	var stats DeclineStats
	require.NoError(t, lookup(context.Background(), c.WithDeclineRetry().WithDeclineStats(&stats)))

	arrivals := d.requests()
	require.Len(t, arrivals, 2)
	assert.GreaterOrEqual(t, arrivals[1].Sub(arrivals[0]), time.Second)
	assert.Equal(t, "1", stats.RetryAfter)
}

func TestMusicBrainzClient_RetryingViewGivesUpAfterTheBound(t *testing.T) {
	d := newDeclineServer(t, func(int) bool { return true })
	c := declineTestClient(d, time.Millisecond, 2*time.Millisecond)
	c.declineRetries = 3

	retrying := c.WithDeclineRetry()
	var stats DeclineStats
	err := lookup(context.Background(), retrying.WithDeclineStats(&stats))

	var declined *DeclinedError
	require.ErrorAs(t, err, &declined)
	assert.False(t, declined.RetriesSuspended)
	assert.Len(t, d.requests(), 4, "one attempt plus declineRetries retries")
	assert.Equal(t, 4, stats.Declines)
	assert.Equal(t, 3, stats.Retries)
	assert.Equal(t, int64(1), retrying.giveUps.Load(), "a stats view counts on its parent's give-ups")
}

// A view that does not wait keeps the shared pace during our own back-off:
// it sends at once, and only MusicBrainz's answer decides the outcome.
func TestMusicBrainzClient_NonWaitingViewSendsDuringBackoff(t *testing.T) {
	d := newDeclineServer(t, func(n int) bool { return n == 1 })
	c := declineTestClient(d, time.Hour, time.Hour)

	var declined *DeclinedError
	require.ErrorAs(t, lookup(context.Background(), c), &declined)

	start := time.Now()
	require.NoError(t, lookup(context.Background(), c), "sent during the hour-long pause and answered")
	assert.Less(t, time.Since(start), time.Second)
	assert.Len(t, d.requests(), 2)

	_, backingOff := c.pauseFor(true)
	assert.True(t, backingOff, "a success keeps the running pause")
	assert.Equal(t, 0, c.consecutiveDeclines, "a success from any view resets the growth")
}

// A pause MusicBrainz asked for binds every view: a view that does not wait is
// refused at once without sending.
func TestMusicBrainzClient_NonWaitingViewRefusedDuringRetryAfter(t *testing.T) {
	d := newDeclineServer(t, func(int) bool { return true })
	d.setHeaders(map[string]string{"Retry-After": "3600"})
	c := declineTestClient(d, time.Millisecond, time.Millisecond)
	c.retryAfterMax = time.Hour

	require.Error(t, lookup(context.Background(), c))

	start := time.Now()
	err := lookup(context.Background(), c)
	var declined *DeclinedError
	require.ErrorAs(t, err, &declined)
	assert.Zero(t, declined.StatusCode, "not sent")
	assert.Contains(t, err.Error(), "request not sent")
	assert.Less(t, time.Since(start), time.Second)
	assert.Len(t, d.requests(), 1)
}

// A retrying view asleep on the back-off holds no lock, so a view that does
// not wait gets its answer without waiting behind it.
func TestMusicBrainzClient_NonWaitingViewNotBlockedByBackoffSleeper(t *testing.T) {
	d := newDeclineServer(t, func(n int) bool { return n == 1 })
	c := declineTestClient(d, time.Hour, time.Hour)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sleeper := make(chan error, 1)
	go func() { sleeper <- lookup(ctx, c.WithDeclineRetry()) }()

	require.Eventually(t, func() bool {
		_, backingOff := c.pauseFor(true)
		return backingOff
	}, 5*time.Second, time.Millisecond, "the retrying view's first request was declined")

	start := time.Now()
	require.NoError(t, lookup(context.Background(), c))
	assert.Less(t, time.Since(start), time.Second)

	cancel()
	select {
	case err := <-sleeper:
		assert.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("cancelling ctx did not end the back-off wait")
	}
}

func TestMusicBrainzClient_CancelEndsBackoffWaitPromptly(t *testing.T) {
	d := newDeclineServer(t, func(int) bool { return true })
	c := declineTestClient(d, time.Hour, time.Hour)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := lookup(ctx, c.WithDeclineRetry())
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), time.Second)
	assert.Len(t, d.requests(), 1)
}

func TestMusicBrainzClient_GiveUpStreakSuspendsRetriesUntilASuccess(t *testing.T) {
	var accept sync.Mutex
	accepting := false
	d := newDeclineServer(t, func(int) bool {
		accept.Lock()
		defer accept.Unlock()
		return !accepting
	})
	c := declineTestClient(d, time.Millisecond, 2*time.Millisecond)
	c.declineRetries = 1
	c.giveUpLimit = 2
	retrying := c.WithDeclineRetry()

	for i := 0; i < 2; i++ {
		var declined *DeclinedError
		require.ErrorAs(t, lookup(context.Background(), retrying), &declined)
		assert.False(t, declined.RetriesSuspended, "lookup %d still retries", i+1)
	}
	assert.Len(t, d.requests(), 4)

	var declined *DeclinedError
	require.ErrorAs(t, lookup(context.Background(), retrying), &declined)
	assert.True(t, declined.RetriesSuspended)
	assert.Len(t, d.requests(), 5, "a suspended view sends once")

	other := c.WithDeclineRetry()
	assert.True(t, other.waitsOnDecline(), "another view keeps its own give-up count")

	accept.Lock()
	accepting = true
	accept.Unlock()
	require.NoError(t, lookup(context.Background(), retrying))
	assert.Equal(t, int64(0), retrying.giveUps.Load(), "a success ends the suspension")
	assert.True(t, retrying.waitsOnDecline())
}

// Independent declines at 40% never give up a lookup, and so never suspend
// retries, with the production retry count.
func TestMusicBrainzClient_RandomDeclinesAtFortyPercentRecover(t *testing.T) {
	rnd := rand.New(rand.NewSource(2868))
	d := newDeclineServer(t, func(int) bool { return rnd.Float64() < 0.4 })
	c := declineTestClient(d, time.Microsecond, 2*time.Microsecond)
	c.rateLimit = 0
	retrying := c.WithDeclineRetry()

	var stats DeclineStats
	for i := 0; i < 500; i++ {
		require.NoError(t, lookup(context.Background(), retrying.WithDeclineStats(&stats)), "lookup %d", i+1)
	}
	assert.Greater(t, stats.Declines, 100, "the fake declined a real share")
	assert.Equal(t, int64(0), retrying.giveUps.Load())
}

func TestMusicBrainzClient_NonDeclineErrorIsNotRetried(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	c := newMusicBrainzTestClient(srv.URL).WithDeclineRetry()

	err := lookup(context.Background(), c)
	require.Error(t, err)
	var declined *DeclinedError
	assert.False(t, errors.As(err, &declined))
	assert.Equal(t, int32(1), calls.Load())
}

// Declines from views that keep sending push the back-off forward; a waiting
// view still sends after at most one back-off, so its lookup ends.
func TestMusicBrainzClient_WaitingViewNotStalledByOtherViewsDeclines(t *testing.T) {
	d := newDeclineServer(t, func(n int) bool { return n == 1 })
	c := declineTestClient(d, 10*time.Millisecond, 50*time.Millisecond)

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
				c.recordDecline(0)
			}
		}
	}()
	defer func() { close(stop); <-done }()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	require.NoError(t, lookup(ctx, c.WithDeclineRetry()))
	assert.Len(t, d.requests(), 2)
}

// A Retry-After pause that begins while a waiting view waits refuses the
// attempt without sending, so the attempt counts toward the view's bounds
// instead of waiting again.
func TestMusicBrainzClient_WaitingViewRefusedByANewRetryAfterPause(t *testing.T) {
	c := newMusicBrainzTestClient("http://127.0.0.1:0")
	c.retryAfterMax = 10 * time.Second
	start := time.Now()
	c.recordDecline(500 * time.Millisecond)
	go func() {
		time.Sleep(20 * time.Millisecond)
		c.recordDecline(5 * time.Second)
	}()

	err := c.throttle(context.Background(), true)

	var declined *DeclinedError
	require.ErrorAs(t, err, &declined)
	assert.Equal(t, 0, declined.StatusCode, "refused without sending")
	took := time.Since(start)
	assert.GreaterOrEqual(t, took, 500*time.Millisecond, "the first pause was waited out")
	assert.Less(t, took, 5*time.Second, "the new pause was not waited out")
}

// A 429 is a decline like a 503: typed, it starts the back-off, and a
// retrying view sends the request again.
func TestMusicBrainzClient_TooManyRequestsIsADecline(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(mbRelsOK))
	}))
	defer srv.Close()
	c := newMusicBrainzTestClient(srv.URL)

	var declined *DeclinedError
	require.ErrorAs(t, lookup(context.Background(), c), &declined)
	assert.Equal(t, http.StatusTooManyRequests, declined.StatusCode)
	assert.Equal(t, "0", declined.RetryAfter)
	assert.Equal(t, 1, c.consecutiveDeclines)

	calls.Store(0)
	var stats DeclineStats
	require.NoError(t, lookup(context.Background(), c.WithDeclineRetry().WithDeclineStats(&stats)))
	assert.Equal(t, 1, stats.Retries)
	assert.Equal(t, int32(2), calls.Load())
}

// A tripwire: every other test overrides these settings, so a change to one
// must also change this test, on purpose.
func TestNewMusicBrainzClient_ProductionDeclineSettings(t *testing.T) {
	c := NewMusicBrainzClient()
	assert.Equal(t, 1100*time.Millisecond, c.rateLimit)
	assert.Equal(t, 2*time.Second, c.backoffBase)
	assert.Equal(t, 30*time.Second, c.backoffMax)
	assert.Equal(t, 2*time.Minute, c.retryAfterMax)
	assert.Equal(t, 11, c.declineRetries)
	assert.Equal(t, 3, c.giveUpLimit)
	assert.False(t, c.waitsOnDecline())
	assert.True(t, c.WithDeclineRetry().waitsOnDecline())
}

func TestNewDeclineSample_KeepsAtMostTheRateLimitHeaderCap(t *testing.T) {
	resp := &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{}, Body: http.NoBody}
	for i := 0; i < 3*mbRateLimitHeadersMax; i++ {
		resp.Header.Set("X-RateLimit-H"+strings.Repeat("x", i), "1")
	}
	sample := newDeclineSample(resp)
	assert.Len(t, strings.Split(sample.RateLimitHeaders, "; "), mbRateLimitHeadersMax)
}
