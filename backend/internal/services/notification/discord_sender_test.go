package notification

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/getsentry/sentry-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"psychic-homily-backend/internal/config"
	authm "psychic-homily-backend/internal/models/auth"
	communitym "psychic-homily-backend/internal/models/community"
	"psychic-homily-backend/internal/services/contracts"
)

// testGuard bounds every wait on another goroutine so a broken test fails
// instead of hanging. No test depends on it passing.
const testGuard = 5 * time.Second

// =============================================================================
// Fake clock
// =============================================================================

// fakeClock moves only when a test advances it. Advance fires every timer that
// has come due, earliest first, on the advancing goroutine.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
	// sleeping receives one value each time something starts waiting on After.
	sleeping chan time.Duration
}

type fakeTimer struct {
	at time.Time
	f  func()
	ch chan time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{
		now:      time.Date(2026, 12, 12, 18, 0, 0, 0, time.UTC),
		sleeping: make(chan time.Duration, 64),
	}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) AfterFunc(d time.Duration, f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.timers = append(c.timers, &fakeTimer{at: c.now.Add(d), f: f})
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	c.mu.Lock()
	c.timers = append(c.timers, &fakeTimer{at: c.now.Add(d), ch: ch})
	c.mu.Unlock()
	c.sleeping <- d
	return ch
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
	for {
		timer := c.popDue()
		if timer == nil {
			return
		}
		if timer.f != nil {
			timer.f()
		} else {
			timer.ch <- c.Now()
		}
	}
}

func (c *fakeClock) popDue() *fakeTimer {
	c.mu.Lock()
	defer c.mu.Unlock()
	sort.SliceStable(c.timers, func(i, j int) bool { return c.timers[i].at.Before(c.timers[j].at) })
	if len(c.timers) == 0 || c.timers[0].at.After(c.now) {
		return nil
	}
	timer := c.timers[0]
	c.timers = c.timers[1:]
	return timer
}

// pendingCallbacks is how many AfterFunc timers have not fired yet.
func (c *fakeClock) pendingCallbacks() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, timer := range c.timers {
		if timer.f != nil {
			n++
		}
	}
	return n
}

// waitSleeping returns once the sender is waiting on the clock, and how long
// it is waiting.
func (c *fakeClock) waitSleeping(t *testing.T) time.Duration {
	t.Helper()
	return recvWithin(t, c.sleeping, "the sender waiting on the clock")
}

// recvWithin receives from ch, failing the test after testGuard.
func recvWithin[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(testGuard):
		t.Fatalf("timed out waiting for %s", what)
		var zero T
		return zero
	}
}

// =============================================================================
// Harness: a fake Discord, a recording Sentry hub and a captured log
// =============================================================================

// fakeReply is the fake Discord's answer to one request.
type fakeReply struct {
	status int
	header map[string]string
	body   string
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type eventLog struct {
	mu     sync.Mutex
	events []*sentry.Event
}

func (l *eventLog) add(event *sentry.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, event)
}

func (l *eventLog) all() []*sentry.Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]*sentry.Event(nil), l.events...)
}

type discordHarness struct {
	svc      *DiscordService
	clock    *fakeClock
	server   *httptest.Server
	payloads chan []byte
	outcomes chan noticeOutcome
	events   *eventLog
	logs     *lockedBuffer
	requests atomic.Int32
}

// newDiscordHarness builds a configured service posting to a fake Discord
// whose answer to the n-th request (from 1) is reply(n). The service is shut
// down when the test ends, before the fake Discord closes.
func newDiscordHarness(t *testing.T, reply func(n int) fakeReply) *discordHarness {
	t.Helper()
	h := &discordHarness{
		clock:    newFakeClock(),
		payloads: make(chan []byte, 5*sendQueueCap),
		outcomes: make(chan noticeOutcome, 5*sendQueueCap),
		events:   &eventLog{},
		logs:     &lockedBuffer{},
	}
	h.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		n := int(h.requests.Add(1))
		h.payloads <- body
		answer := reply(n)
		for k, v := range answer.header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(answer.status)
		_, _ = io.WriteString(w, answer.body)
	}))
	t.Cleanup(h.server.Close)

	client, err := sentry.NewClient(sentry.ClientOptions{
		BeforeSend: func(event *sentry.Event, _ *sentry.EventHint) *sentry.Event {
			h.events.add(event)
			return nil
		},
	})
	require.NoError(t, err)

	h.svc = &DiscordService{
		webhookURL:  h.server.URL + "/api/webhooks/123/SECRET-TOKEN",
		enabled:     true,
		frontendURL: "http://localhost:3000",
		httpClient:  h.server.Client(),
		clock:       h.clock,
		logger:      slog.New(slog.NewJSONHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		newHub:      func() *sentry.Hub { return sentry.NewHub(client, sentry.NewScope()) },
		observe:     func(o noticeOutcome) { h.outcomes <- o },
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), testGuard)
		defer cancel()
		_ = h.svc.Shutdown(ctx)
	})
	return h
}

func (h *discordHarness) nextOutcome(t *testing.T) noticeOutcome {
	t.Helper()
	return recvWithin(t, h.outcomes, "a notice outcome")
}

// assertQuiet asserts nothing more reached the fake Discord. Call it only
// after the outcome of every notice the test sent has been read: the sender
// posts before it reports an outcome, so nothing can still be on its way.
func (h *discordHarness) assertQuiet(t *testing.T) {
	t.Helper()
	select {
	case p := <-h.payloads:
		t.Fatalf("unexpected extra post: %s", p)
	default:
	}
}

func approvedShow(id uint, artist string) *contracts.ShowResponse {
	return &contracts.ShowResponse{
		ID:        id,
		Title:     fmt.Sprintf("Show %d", id),
		EventDate: time.Date(2026, 7, 15, 3, 0, 0, 0, time.UTC),
		Status:    "approved",
		Venues:    []contracts.VenueResponse{{Name: "Valley Bar", City: "Phoenix", State: "AZ"}},
		Artists:   []contracts.ArtistResponse{{Name: artist}},
	}
}

func pendingShow(id uint) *contracts.ShowResponse {
	show := approvedShow(id, "Pending Band")
	show.Status = "pending"
	return show
}

func noContent(int) fakeReply { return fakeReply{status: http.StatusNoContent} }

func rateLimited(retryAfter string) fakeReply {
	return fakeReply{
		status: http.StatusTooManyRequests,
		header: map[string]string{"Content-Type": "application/json"},
		body:   `{"message":"You are being rate limited.","retry_after":` + retryAfter + `,"global":false}`,
	}
}

// =============================================================================
// Acceptance: bursts
// =============================================================================

// 120 non-pending shows in a burst produce one post, after the quiet window,
// whose embed says 120 and lists 10.
func TestNewShowBurst_120ShowsPostOneSummaryListingTen(t *testing.T) {
	h := newDiscordHarness(t, noContent)

	for i := 1; i <= 120; i++ {
		h.svc.NotifyNewShow(approvedShow(uint(i), fmt.Sprintf("Band %d", i)), "")
	}
	h.clock.Advance(showBurstQuietWindow - time.Second)
	assertStillHeld(t, h, 120)

	h.clock.Advance(time.Second)
	o := h.nextOutcome(t)
	assert.Equal(t, noticeOutcome{kind: kindShowSummary, outcome: outcomeDelivered, status: 204, attempts: 1, shows: 120}, o)

	payload := parseWebhookPayload(t, waitForPayload(t, h.payloads))
	require.Len(t, payload.Embeds, 1)
	embed := payload.Embeds[0]
	assert.Equal(t, "120 new shows", embed.Title)
	lines := strings.Split(embed.Description, "\n")
	require.Len(t, lines, 11, "ten shows and the tail")
	assert.Equal(t, "Band 1 at Valley Bar, Jul 14, 2026 8:00 PM", lines[0])
	assert.True(t, strings.HasPrefix(lines[9], "Band 10 at "))
	assert.Equal(t, "…and 110 more", lines[10])
	h.assertQuiet(t)
}

// assertStillHeld asserts the burst of n shows is still held and nothing has
// been offered to the sender. A flush happens inside the clock's Advance,
// before it returns, while the post that follows is asynchronous; so held
// state, not the fake Discord, is what shows a flush came early.
func assertStillHeld(t *testing.T, h *discordHarness, n int) {
	t.Helper()
	h.svc.mu.Lock()
	defer h.svc.mu.Unlock()
	assert.Equal(t, n, h.svc.held.count, "the burst is still held")
	assert.Nil(t, h.svc.sender, "nothing was offered to the sender")
}

// A pending show during a burst posts by itself without waiting for the
// window, with its review link, and leaves the burst held.
func TestNewShowBurst_PendingShowPostsAtOnce(t *testing.T) {
	h := newDiscordHarness(t, noContent)
	for i := 1; i <= 5; i++ {
		h.svc.NotifyNewShow(approvedShow(uint(i), "Band"), "")
	}

	h.svc.NotifyNewShow(pendingShow(99), "submitter@test.com")

	assert.Equal(t, outcomeDelivered, h.nextOutcome(t).outcome)
	payload := parseWebhookPayload(t, waitForPayload(t, h.payloads))
	assert.Equal(t, "New Show: Show 99", payload.Embeds[0].Title)
	assert.Contains(t, fieldValue(payload.Embeds[0], "Actions"), "/admin")

	h.svc.mu.Lock()
	held := h.svc.held.count
	h.svc.mu.Unlock()
	assert.Equal(t, 5, held, "the burst is still held")
}

// A sign-up during a burst is delivered while the burst is held, including
// when the fake Discord answers 429 with a wait first: the sender waits the
// time Discord names and the second attempt succeeds.
func TestNewShowBurst_SignUpDeliveredThroughA429(t *testing.T) {
	h := newDiscordHarness(t, func(n int) fakeReply {
		if n == 1 {
			return rateLimited("1.5")
		}
		return noContent(n)
	})
	for i := 1; i <= 30; i++ {
		h.svc.NotifyNewShow(approvedShow(uint(i), "Band"), "")
	}
	email := "new@example.com"

	h.svc.NotifyNewUser(&authm.User{ID: 7, Email: &email})

	assert.Equal(t, 1500*time.Millisecond, h.clock.waitSleeping(t), "the wait the 429 named")
	h.clock.Advance(1500 * time.Millisecond)
	o := h.nextOutcome(t)
	assert.Equal(t, noticeOutcome{kind: kindNewUser, outcome: outcomeDelivered, status: 204, attempts: 2}, o)
	first := parseWebhookPayload(t, waitForPayload(t, h.payloads))
	second := parseWebhookPayload(t, waitForPayload(t, h.payloads))
	assert.Equal(t, "New User Registration", first.Embeds[0].Title)
	assert.Equal(t, "New User Registration", second.Embeds[0].Title)
	assert.Empty(t, h.events.all(), "a 429 that succeeds later is not reported")
}

// A lone new show posts the single-show embed, after the quiet window.
func TestNewShowBurst_LoneShowPostsTheSingleShowEmbed(t *testing.T) {
	h := newDiscordHarness(t, noContent)
	headliner := true
	show := approvedShow(42, "Lone Band")
	show.Title = "Lone Night"
	show.Artists[0].IsHeadliner = &headliner

	h.svc.NotifyNewShow(show, "submitter@test.com")
	h.clock.Advance(showBurstQuietWindow)

	assert.Equal(t, noticeOutcome{kind: kindNewShow, outcome: outcomeDelivered, status: 204, attempts: 1, shows: 1}, h.nextOutcome(t))
	payload := parseWebhookPayload(t, waitForPayload(t, h.payloads))
	require.Len(t, payload.Embeds, 1)
	assert.Equal(t, DiscordEmbed{
		Title:       "New Show: Lone Night",
		Description: "Event Date: Jul 14, 2026 8:00 PM",
		Color:       ColorBlue,
		Timestamp:   payload.Embeds[0].Timestamp,
		Fields: []DiscordEmbedField{
			{Name: "Show ID", Value: "42", Inline: true},
			{Name: "Status", Value: "approved", Inline: true},
			{Name: "Submitter", Value: "su***@test.com", Inline: true},
			{Name: "Venue(s)", Value: "Valley Bar"},
			{Name: "Artist(s)", Value: "Lone Band (headliner)"},
		},
	}, payload.Embeds[0])
	stamped, err := time.Parse(time.RFC3339, payload.Embeds[0].Timestamp)
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now(), stamped, time.Minute,
		"the single-show embed keeps the wall-clock time of the call")
}

// Each new show restarts the quiet window.
func TestNewShowBurst_QuietWindowRestartsOnEachShow(t *testing.T) {
	h := newDiscordHarness(t, noContent)

	h.svc.NotifyNewShow(approvedShow(1, "A"), "")
	h.clock.Advance(50 * time.Second)
	h.svc.NotifyNewShow(approvedShow(2, "B"), "")
	h.clock.Advance(showBurstQuietWindow - time.Second)
	assertStillHeld(t, h, 2)

	h.clock.Advance(time.Second)
	o := h.nextOutcome(t)
	assert.Equal(t, 2, o.shows)
	assert.Equal(t, "2 new shows", parseWebhookPayload(t, waitForPayload(t, h.payloads)).Embeds[0].Title)
}

// A burst that never goes quiet is posted showBurstMaxHold after its first
// show, and a show after that starts the next burst.
func TestNewShowBurst_PostedNoLaterThanMaxHold(t *testing.T) {
	h := newDiscordHarness(t, noContent)
	const every = 50 * time.Second
	var elapsed time.Duration
	shows := 0
	for elapsed < showBurstMaxHold {
		h.svc.NotifyNewShow(approvedShow(uint(shows+1), "Band"), "")
		shows++
		h.clock.Advance(every)
		elapsed += every
		if elapsed < showBurstMaxHold {
			assertStillHeld(t, h, shows)
		}
	}

	o := h.nextOutcome(t)
	assert.Equal(t, shows, o.shows)
	assert.Equal(t, fmt.Sprintf("%d new shows", shows), parseWebhookPayload(t, waitForPayload(t, h.payloads)).Embeds[0].Title)

	h.svc.NotifyNewShow(approvedShow(999, "Next"), "")
	h.clock.Advance(showBurstQuietWindow)
	assert.Equal(t, 1, h.nextOutcome(t).shows, "the next show is a burst of its own")
}

// A summary stays inside Discord's embed limits whatever the names hold,
// counting characters as UTF-16 units, the stricter reading.
func TestNewShowBurst_SummaryStaysInsideEmbedLimits(t *testing.T) {
	long := strings.Repeat("🎸", 400)
	lines := make([]string, 0, showSummaryListed)
	for i := 0; i < showSummaryListed; i++ {
		lines = append(lines, showSummaryLine(long, long, "Jul 14, 2026 8:00 PM"))
	}

	embed := showSummaryEmbed(1_000_000_000, lines, time.Now())

	units := func(s string) int { return len(utf16.Encode([]rune(s))) }
	assert.LessOrEqual(t, units(embed.Title), 256)
	assert.LessOrEqual(t, units(embed.Description), 4096)
	assert.LessOrEqual(t, units(embed.Title)+units(embed.Description), 6000)
	for _, line := range lines {
		assert.LessOrEqual(t, len([]rune(line)), showSummaryLineMaxRunes)
	}
}

// A name cannot break a summary line in two.
func TestShowSummaryLine_ControlCharactersBecomeSpaces(t *testing.T) {
	line := showSummaryLine("Band\n**Fake line**\r", "Valley\tBar Two ", "Jul 14, 2026 8:00 PM")
	assert.Equal(t, "Band **Fake line**  at Valley Bar Two , Jul 14, 2026 8:00 PM", line)
}

// =============================================================================
// Acceptance: rate limits and Sentry
// =============================================================================

// A 429 followed by a success creates no Sentry event.
func TestRateLimit_RetrySucceedsWithoutSentry(t *testing.T) {
	h := newDiscordHarness(t, func(n int) fakeReply {
		if n == 1 {
			return rateLimited("0.25")
		}
		return noContent(n)
	})

	h.svc.NotifyShowApproved(approvedShow(1, "Band"))
	h.clock.waitSleeping(t)
	h.clock.Advance(250 * time.Millisecond)

	assert.Equal(t, noticeOutcome{kind: kindShowApproved, outcome: outcomeDelivered, status: 204, attempts: 2}, h.nextOutcome(t))
	assert.Empty(t, h.events.all())
}

// Three 429s create exactly one Sentry event, at warning level, with the
// notice's kind and last status.
func TestRateLimit_ThreeFailuresReportOnce(t *testing.T) {
	h := newDiscordHarness(t, func(int) fakeReply { return rateLimited("0.5") })

	h.svc.NotifyShowApproved(approvedShow(1, "Band"))
	for i := 0; i < maxSendAttempts-1; i++ {
		h.clock.waitSleeping(t)
		h.clock.Advance(500 * time.Millisecond)
	}

	assert.Equal(t, noticeOutcome{kind: kindShowApproved, outcome: outcomeFailed, status: 429, attempts: 3}, h.nextOutcome(t))
	events := h.events.all()
	require.Len(t, events, 1)
	assert.Equal(t, sentry.LevelWarning, events[0].Level)
	assert.Equal(t, "Discord notice not delivered", events[0].Message)
	assert.Equal(t, "show_approved", events[0].Tags["notice_kind"])
	assert.Equal(t, "429", events[0].Tags["status"])
	assert.Equal(t, int32(3), h.requests.Load())
}

// A Retry-After header naming Discord's own documented example wait is
// honoured whole, and the retry is delivered without a Sentry event.
func TestRateLimit_HeaderWaitIsHonouredWhole(t *testing.T) {
	h := newDiscordHarness(t, func(n int) fakeReply {
		if n == 1 {
			return fakeReply{status: http.StatusTooManyRequests, header: map[string]string{"Retry-After": "65"},
				body: `{"retry_after": 64.57}`}
		}
		return noContent(n)
	})

	h.svc.NotifyShowApproved(approvedShow(1, "Band"))
	assert.Equal(t, 65*time.Second, h.clock.waitSleeping(t))
	h.clock.Advance(65 * time.Second)

	assert.Equal(t, noticeOutcome{kind: kindShowApproved, outcome: outcomeDelivered, status: 204, attempts: 2}, h.nextOutcome(t))
	assert.Empty(t, h.events.all())
}

// A named wait past maxRateLimitPause pauses the sender only that long, and
// the outcome line and Sentry event say what was named.
func TestRateLimit_LongWaitIsCappedAndLogged(t *testing.T) {
	h := newDiscordHarness(t, func(int) fakeReply { return rateLimited("1500") })

	h.svc.NotifyShowApproved(approvedShow(1, "Band"))
	for i := 0; i < maxSendAttempts-1; i++ {
		assert.Equal(t, maxRateLimitPause, h.clock.waitSleeping(t))
		h.clock.Advance(maxRateLimitPause)
	}

	assert.Equal(t, noticeOutcome{kind: kindShowApproved, outcome: outcomeFailed, status: 429, attempts: 3}, h.nextOutcome(t))
	assert.Contains(t, h.logs.String(), `"named_wait":"retry_after=1500s"`)
	events := h.events.all()
	require.Len(t, events, 1)
	assert.Equal(t, "retry_after=1500s", events[0].Extra["named_wait"])

	h.svc.NotifyShowApproved(approvedShow(2, "Band"))
	assert.Equal(t, maxRateLimitPause, h.clock.waitSleeping(t), "the next notice waits no longer either")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := h.svc.Shutdown(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "discord shutdown: 1 notices (0 new shows) not confirmed sent")
	assert.Equal(t, noticeOutcome{kind: kindShowApproved, outcome: outcomeAbandoned}, h.nextOutcome(t),
		"the waiting notice is abandoned before any post")
}

// A 429 whose wait the shutdown deadline cuts short is abandoned, not
// reported as a failure.
func TestRateLimit_CancelledWhileWaitingIsAbandoned(t *testing.T) {
	h := newDiscordHarness(t, func(int) fakeReply { return rateLimited("2") })

	h.svc.NotifyShowApproved(approvedShow(1, "Band"))
	h.clock.waitSleeping(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := h.svc.Shutdown(ctx)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "discord shutdown: 1 notices (0 new shows) not confirmed sent")
	assert.Equal(t, noticeOutcome{kind: kindShowApproved, outcome: outcomeAbandoned, status: 429, attempts: 1}, h.nextOutcome(t))
	assert.Empty(t, h.events.all())
}

// A response saying no requests remain makes the next notice wait for the
// bucket's reset, so the sender does not spend a request on a known 429.
func TestRateLimit_EmptyBucketPacesTheNextPost(t *testing.T) {
	h := newDiscordHarness(t, func(n int) fakeReply {
		return fakeReply{status: http.StatusNoContent, header: map[string]string{
			"X-RateLimit-Remaining":   "0",
			"X-RateLimit-Reset-After": "2",
		}}
	})

	h.svc.NotifyShowApproved(approvedShow(1, "Band"))
	assert.Equal(t, outcomeDelivered, h.nextOutcome(t).outcome)
	h.svc.NotifyShowApproved(approvedShow(2, "Band"))

	assert.Equal(t, 2*time.Second, h.clock.waitSleeping(t))
	h.clock.Advance(2 * time.Second)
	assert.Equal(t, outcomeDelivered, h.nextOutcome(t).outcome)
}

func TestRateLimitWait_ReadsTheNamedWait(t *testing.T) {
	tests := []struct {
		name      string
		header    http.Header
		body      string
		want      time.Duration
		wantNamed string
	}{
		{"Retry-After header wins", http.Header{"Retry-After": {"9"}}, `{"retry_after": 1.25}`, 9 * time.Second, "Retry-After=9s"},
		{"Retry-After header", http.Header{"Retry-After": {"3"}}, `not json`, 3 * time.Second, "Retry-After=3s"},
		{"reset-after header", http.Header{"X-Ratelimit-Reset-After": {"0.75"}}, ``, 750 * time.Millisecond, "X-RateLimit-Reset-After=0.75s"},
		{"body retry_after", http.Header{}, `{"retry_after": 1.25}`, 1250 * time.Millisecond, "retry_after=1.25s"},
		{"nothing named", http.Header{}, `{}`, rateLimitFallbackWait, "none"},
		{"negative ignored", http.Header{"Retry-After": {"-1"}}, `{"retry_after": 2}`, 2 * time.Second, "retry_after=2s"},
		{"NaN ignored", http.Header{"Retry-After": {"NaN"}}, `{}`, rateLimitFallbackWait, "none"},
		{"huge clamped", http.Header{}, `{"retry_after": 1e300}`, maxRateLimitPause, "retry_after=1e+300s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, named := rateLimitWait(tt.header, []byte(tt.body))
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantNamed, named)
		})
	}
}

// A failure other than a 429 is not retried and is reported once.
func TestSend_ServerErrorFailsOnceAndReports(t *testing.T) {
	h := newDiscordHarness(t, func(int) fakeReply { return fakeReply{status: http.StatusInternalServerError} })

	h.svc.NotifyNewVenue(1, "Club", "Phoenix", "AZ", nil, "x@y.com")

	assert.Equal(t, noticeOutcome{kind: kindNewVenue, outcome: outcomeFailed, status: 500, attempts: 1}, h.nextOutcome(t))
	require.Len(t, h.events.all(), 1)
	assert.Equal(t, "500", h.events.all()[0].Tags["status"])
}

// =============================================================================
// Bounds, shutdown, panics and secrecy
// =============================================================================

// A full queue drops the notice, logs and counts every drop, and reaches
// Sentry once per episode; the episode ends when the sender empties the queue.
func TestSendQueue_FullQueueDropsAndReportsOncePerEpisode(t *testing.T) {
	// The first post of each episode is held in flight until its gate opens,
	// so the queue behind it fills.
	gates := map[int]chan struct{}{1: make(chan struct{}), sendQueueCap + 2: make(chan struct{})}
	var opened sync.Map
	open := func(n int) {
		if _, done := opened.LoadOrStore(n, true); !done {
			close(gates[n])
		}
	}
	h := newDiscordHarness(t, func(n int) fakeReply {
		if gate, ok := gates[n]; ok {
			<-gate
		}
		return noContent(n)
	})
	t.Cleanup(func() { open(1); open(sendQueueCap + 2) })

	overflow := func(first uint, drops int) {
		h.svc.NotifyShowApproved(approvedShow(first, "Band"))
		waitForPayload(t, h.payloads) // the sender holds this one in flight
		for i := 0; i < sendQueueCap+drops; i++ {
			h.svc.NotifyShowApproved(approvedShow(first+1+uint(i), "Band"))
		}
		for i := 0; i < drops; i++ {
			assert.Equal(t, outcomeDropped, h.nextOutcome(t).outcome)
		}
	}

	overflow(1, 5)
	events := h.events.all()
	require.Len(t, events, 1, "one event for the episode, not one per drop")
	assert.Equal(t, "Discord notices dropped: send queue full", events[0].Message)
	assert.Equal(t, sentry.LevelWarning, events[0].Level)
	assert.Equal(t, 5, strings.Count(h.logs.String(), `"outcome":"dropped"`))
	assert.Contains(t, h.logs.String(), `"dropped_total":5`)

	open(1)
	for i := 0; i < sendQueueCap+1; i++ {
		assert.Equal(t, outcomeDelivered, h.nextOutcome(t).outcome)
	}
	for i := 0; i < sendQueueCap; i++ {
		waitForPayload(t, h.payloads) // the rest of the first episode's posts
	}

	// The sender took the last notice and left the queue empty before sending
	// it, so the next overflow is a new episode.
	overflow(1000, 2)
	assert.Len(t, h.events.all(), 2, "a second episode is reported once more")
	open(sendQueueCap + 2)
}

// A held burst is bounded: past showSummaryListed shows only the count grows.
func TestNewShowBurst_HeldBufferIsBounded(t *testing.T) {
	h := newDiscordHarness(t, noContent)
	for i := 1; i <= 5000; i++ {
		h.svc.NotifyNewShow(approvedShow(uint(i), "Band"), "")
	}
	h.svc.mu.Lock()
	defer h.svc.mu.Unlock()
	assert.Equal(t, 5000, h.svc.held.count)
	assert.Len(t, h.svc.held.lines, showSummaryListed)
}

// Shutdown posts what is held at once and waits for it to be sent.
func TestShutdown_FlushesTheHeldBurst(t *testing.T) {
	h := newDiscordHarness(t, noContent)
	for i := 1; i <= 3; i++ {
		h.svc.NotifyNewShow(approvedShow(uint(i), "Band"), "")
	}

	ctx, cancel := context.WithTimeout(context.Background(), testGuard)
	defer cancel()
	require.NoError(t, h.svc.Shutdown(ctx))

	assert.Equal(t, 3, h.nextOutcome(t).shows)
	assert.Equal(t, "3 new shows", parseWebhookPayload(t, waitForPayload(t, h.payloads)).Embeds[0].Title)

	h.svc.NotifyNewUser(&authm.User{ID: 1})
	assert.Equal(t, outcomeDropped, h.nextOutcome(t).outcome, "a notice after shutdown is dropped")
	h.svc.NotifyNewShow(approvedShow(9, "Late"), "")
	o := h.nextOutcome(t)
	assert.Equal(t, noticeOutcome{kind: kindNewShow, outcome: outcomeDropped, shows: 1}, o, "so is a show that would be held")
	assert.Equal(t, int32(1), h.requests.Load(), "only the burst was posted")
}

// A burst's timer that fires after its burst was taken ends its chain, so the
// next burst has one timer chain, not two.
func TestNewShowBurst_StaleTimerEndsItsChain(t *testing.T) {
	h := newDiscordHarness(t, noContent)
	for i := 1; i <= 3; i++ {
		h.svc.NotifyNewShow(approvedShow(uint(i), "Band"), "")
	}
	h.clock.Advance(30 * time.Second)
	h.svc.FlushHeld()
	assert.Equal(t, 3, h.nextOutcome(t).shows)

	h.clock.Advance(10 * time.Second)
	h.svc.NotifyNewShow(approvedShow(4, "Band"), "")
	h.clock.Advance(20 * time.Second) // the first burst's timer fires here

	assert.Equal(t, 1, h.clock.pendingCallbacks(), "only the new burst's timer is armed")
	h.clock.Advance(40 * time.Second)
	assert.Equal(t, 1, h.nextOutcome(t).shows, "the new burst is posted a quiet window after its show")
}

// FlushHeld sends the held burst without waiting for its window, and later
// shows start a new burst.
func TestFlushHeld_SendsTheBurstAtOnce(t *testing.T) {
	h := newDiscordHarness(t, noContent)
	for i := 1; i <= 4; i++ {
		h.svc.NotifyNewShow(approvedShow(uint(i), "Band"), "")
	}

	h.svc.FlushHeld()

	assert.Equal(t, 4, h.nextOutcome(t).shows)
	h.svc.NotifyNewShow(approvedShow(5, "Band"), "")
	h.clock.Advance(showBurstQuietWindow)
	assert.Equal(t, 1, h.nextOutcome(t).shows)
}

// Shutdown returns when its context ends even while a post is stuck: the
// stuck post is cancelled, the queued notices and the held burst are
// abandoned with their outcome lines, and the error counts them.
func TestShutdown_ReturnsAtItsDeadline(t *testing.T) {
	stuck := make(chan struct{})
	h := newDiscordHarness(t, func(int) fakeReply {
		<-stuck
		return noContent(0)
	})
	// Registered after the harness so it runs first: the fake Discord's Close
	// waits for the stuck handler.
	t.Cleanup(func() { close(stuck) })
	h.svc.NotifyShowApproved(approvedShow(1, "Band"))
	h.svc.NotifyShowApproved(approvedShow(2, "Band"))
	for i := 3; i <= 5; i++ {
		h.svc.NotifyNewShow(approvedShow(uint(i), "Band"), "")
	}
	waitForPayload(t, h.payloads)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := h.svc.Shutdown(ctx)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "discord shutdown: 3 notices (3 new shows) not confirmed sent")
	assert.Equal(t, outcomeAbandoned, h.nextOutcome(t).outcome, "the post in flight is cancelled")
	assert.Equal(t, outcomeAbandoned, h.nextOutcome(t).outcome, "the queued one is not sent")
	o := h.nextOutcome(t)
	assert.Equal(t, outcomeAbandoned, o.outcome, "the held burst is not sent")
	assert.Equal(t, 3, o.shows)
}

// A ctx whose deadline has already passed ends the drain at once: the stuck
// post is cancelled and Shutdown reports it.
func TestShutdown_PastDeadlineCancelsAtOnce(t *testing.T) {
	stuck := make(chan struct{})
	h := newDiscordHarness(t, func(int) fakeReply {
		<-stuck
		return noContent(0)
	})
	t.Cleanup(func() { close(stuck) })
	h.svc.NotifyShowApproved(approvedShow(1, "Band"))
	waitForPayload(t, h.payloads)

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	err := h.svc.Shutdown(ctx)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "1 notices (0 new shows) not confirmed sent")
	assert.Equal(t, outcomeAbandoned, h.nextOutcome(t).outcome)
}

// A held burst the full queue refuses at Shutdown is dropped, logged, and
// counted in Shutdown's error with its shows.
func TestShutdown_CountsABurstTheFullQueueRefused(t *testing.T) {
	stuck := make(chan struct{})
	h := newDiscordHarness(t, func(int) fakeReply {
		<-stuck
		return noContent(0)
	})
	t.Cleanup(func() { close(stuck) })
	h.svc.NotifyShowApproved(approvedShow(1, "Band"))
	waitForPayload(t, h.payloads) // the sender holds this one in flight
	for i := 0; i < sendQueueCap; i++ {
		h.svc.NotifyShowApproved(approvedShow(uint(i+2), "Band"))
	}
	h.svc.NotifyNewShow(approvedShow(500, "Band"), "")
	h.svc.NotifyNewShow(approvedShow(501, "Band"), "")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := h.svc.Shutdown(ctx)

	assert.Equal(t, noticeOutcome{kind: kindShowSummary, outcome: outcomeDropped, shows: 2}, h.nextOutcome(t))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "(2 new shows) not confirmed sent")
}

// A panic inside a critical section is contained and leaves the service's
// mutex free, so later notices are not blocked behind it.
func TestLocked_PanicReleasesTheMutex(t *testing.T) {
	h := newDiscordHarness(t, noContent)

	returned := runContained("test_panic", func() {
		h.svc.locked(func() *noticeDrop { panic("boom") })
	})

	assert.False(t, returned)
	if !h.svc.mu.TryLock() {
		// Released so the cleanup's Shutdown does not hang behind it.
		h.svc.mu.Unlock()
		t.Fatal("the mutex is still held after the panic")
	}
	h.svc.mu.Unlock()
	h.svc.NotifyNewUser(&authm.User{ID: 1})
	assert.Equal(t, outcomeDelivered, h.nextOutcome(t).outcome)
}

// The production client answers a redirect instead of following it, so the
// webhook URL never travels to another host in a Referer header.
func TestNewDiscordService_DoesNotFollowRedirects(t *testing.T) {
	var followed atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			followed.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(server.Close)
	cfg := &config.Config{}
	cfg.Discord.Enabled = true
	cfg.Discord.WebhookURL = server.URL + "/api/webhooks/123/SECRET-TOKEN"
	svc := NewDiscordService(cfg)
	outcomes := make(chan noticeOutcome, 1)
	svc.observe = func(o noticeOutcome) { outcomes <- o }
	svc.newHub = func() *sentry.Hub { return sentry.NewHub(nil, sentry.NewScope()) }
	svc.logger = slog.New(slog.NewJSONHandler(&lockedBuffer{}, nil))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), testGuard)
		defer cancel()
		_ = svc.Shutdown(ctx)
	})

	svc.NotifyNewUser(&authm.User{ID: 1})

	o := recvWithin(t, outcomes, "the outcome")
	assert.Equal(t, noticeOutcome{kind: kindNewUser, outcome: outcomeFailed, status: http.StatusTemporaryRedirect, attempts: 1}, o)
	assert.Zero(t, followed.Load(), "the redirect was not followed")
}

// A panic while sending is contained, its outcome line carries what was sent
// before it, and the sender goes on to the next notice.
func TestSender_SurvivesAPanic(t *testing.T) {
	h := newDiscordHarness(t, noContent)
	base := h.svc.httpClient.Transport
	var calls atomic.Int32
	h.svc.httpClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch calls.Add(1) {
		case 1:
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Retry-After": {"0"}},
				Body:       io.NopCloser(strings.NewReader("{}")),
				Request:    r,
			}, nil
		case 2:
			panic("transport exploded")
		}
		return base.RoundTrip(r)
	})}

	h.svc.NotifyShowApproved(approvedShow(1, "Band"))
	h.svc.NotifyShowApproved(approvedShow(2, "Band"))

	assert.Equal(t, noticeOutcome{kind: kindShowApproved, outcome: outcomeFailed, status: 429, attempts: 2}, h.nextOutcome(t),
		"the notice that panicked ends as failed, after the 429 it was sent through")
	assert.Equal(t, outcomeDelivered, h.nextOutcome(t).outcome, "the next notice is delivered")
	payload := parseWebhookPayload(t, waitForPayload(t, h.payloads))
	assert.Equal(t, "Show Approved: Show 2", payload.Embeds[0].Title)
}

// The webhook URL carries a secret token; no log line and no Sentry event
// carries it, whatever the failure.
func TestSend_NeverLeaksTheWebhookURL(t *testing.T) {
	t.Run("error status", func(t *testing.T) {
		h := newDiscordHarness(t, func(int) fakeReply { return fakeReply{status: http.StatusNotFound} })
		h.svc.NotifyNewUser(&authm.User{ID: 1})
		assert.Equal(t, outcomeFailed, h.nextOutcome(t).outcome)
		assertNoSecret(t, h)
	})
	t.Run("no response", func(t *testing.T) {
		h := newDiscordHarness(t, noContent)
		h.server.Close()
		h.svc.NotifyNewUser(&authm.User{ID: 1})
		assert.Equal(t, outcomeFailed, h.nextOutcome(t).outcome)
		assertNoSecret(t, h)
		assert.Equal(t, "no_response", h.events.all()[0].Tags["status"])
	})
	t.Run("unparseable URL", func(t *testing.T) {
		h := newDiscordHarness(t, noContent)
		h.svc.webhookURL = "://discord.com/api/webhooks/123/SECRET-TOKEN"
		h.svc.NotifyNewUser(&authm.User{ID: 1})
		assert.Equal(t, outcomeFailed, h.nextOutcome(t).outcome)
		assertNoSecret(t, h)
	})
}

func assertNoSecret(t *testing.T, h *discordHarness) {
	t.Helper()
	assert.NotContains(t, h.logs.String(), "SECRET-TOKEN")
	assert.NotContains(t, h.logs.String(), "webhooks")
	events := h.events.all()
	require.Len(t, events, 1)
	assert.NotContains(t, fmt.Sprintf("%+v", events[0]), "SECRET-TOKEN")
}

// A service built with Discord not configured starts nothing and holds
// nothing, whatever it is asked to send, and shuts down at once.
func TestNotConfigured_DoesNoBackgroundWork(t *testing.T) {
	svc := NewDiscordService(&config.Config{})
	email := "a@b.com"
	details := "x"

	svc.NotifyNewUser(&authm.User{ID: 1, Email: &email})
	svc.NotifyNewShow(approvedShow(1, "Band"), "a@b.com")
	svc.NotifyNewShow(pendingShow(2), "a@b.com")
	svc.NotifyShowStatusChange("t", 1, "a", "pending", "a@b.com")
	svc.NotifyShowApproved(approvedShow(3, "Band"))
	svc.NotifyShowRejected(approvedShow(4, "Band"), "r")
	svc.NotifyShowReport(&communitym.ShowReport{Details: &details}, "a@b.com")
	svc.NotifyNewVenue(1, "V", "C", "S", nil, "a@b.com")
	svc.NotifyNewRadioShows("WFMU", []string{"A"})

	assertNoPayload(t, svc)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	assert.NoError(t, svc.Shutdown(ctx))
}

// One structured line per notice outcome, with kind, outcome, status and
// attempts, and no email or name.
func TestSend_LogsOneLinePerOutcome(t *testing.T) {
	h := newDiscordHarness(t, noContent)
	email := "person@example.com"
	name := "Unmistakable"

	h.svc.NotifyNewUser(&authm.User{ID: 1, Email: &email, FirstName: &name})
	h.nextOutcome(t)

	logged := h.logs.String()
	assert.Equal(t, 1, strings.Count(logged, `"msg":"discord notice"`))
	assert.Contains(t, logged, `"kind":"new_user"`)
	assert.Contains(t, logged, `"outcome":"delivered"`)
	assert.Contains(t, logged, `"status":204`)
	assert.Contains(t, logged, `"attempts":1`)
	assert.NotContains(t, logged, "person")
	assert.NotContains(t, logged, name)
}

func fieldValue(embed DiscordEmbed, name string) string {
	for _, f := range embed.Fields {
		if f.Name == name {
			return f.Value
		}
	}
	return ""
}
