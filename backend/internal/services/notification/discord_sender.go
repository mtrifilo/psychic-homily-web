package notification

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"

	"psychic-homily-backend/internal/services/shared"
	"psychic-homily-backend/internal/utils"
)

// Delivery of Discord notices. Every notice goes through one sender that posts
// one at a time, in the order the notices were accepted. A new-show notice for
// a show that is not pending is held instead, and every show held in one burst
// is posted as a single notice.
//
// Discord's rate-limit documentation asks clients not to hard-code limits and
// to read them from the response instead; the sender waits for the time a 429
// names, and for the bucket reset a response with no requests remaining names.
const (
	// showBurstQuietWindow is how long a held burst waits for another show: it
	// is posted once no new show has arrived for this long.
	showBurstQuietWindow = 60 * time.Second

	// showBurstMaxHold is the longest any show is held: a burst is posted no
	// later than this after its first show, however long it keeps arriving.
	showBurstMaxHold = 10 * time.Minute

	// showSummaryListed is how many shows a summary names, and so how many a
	// held burst stores. Shows past it are counted, not stored.
	showSummaryListed = 10

	// showSummaryLineMaxRunes bounds one listed show's line, its ellipsis
	// included. Ten lines at this
	// length plus the "and N more" tail stay inside Discord's 4096-character
	// description limit even if every rune counts as two UTF-16 units.
	showSummaryLineMaxRunes = 200

	// sendQueueCap is how many notices may wait for the sender. A notice
	// offered to a full queue is dropped: the caller never waits on Discord.
	sendQueueCap = 100

	// maxSendAttempts is how many posts one notice gets, the first included.
	// Only a 429 earns another attempt.
	maxSendAttempts = 3

	// maxRateLimitWait is the longest the sender pauses for one rate limit. A
	// 429 that names a longer wait ends its notice without another attempt
	// rather than retrying early, since every notice behind it waits too.
	maxRateLimitWait = 30 * time.Second

	// rateLimitFallbackWait is the pause after a 429 that names no wait.
	rateLimitFallbackWait = 5 * time.Second

	// rateLimitBodyLimit is how much of a response body is read.
	rateLimitBodyLimit = 4 << 10
)

// noticeKind names a notice in log lines and Sentry tags.
type noticeKind string

const (
	kindNewUser          noticeKind = "new_user"
	kindNewShow          noticeKind = "new_show"
	kindNewShows         noticeKind = "new_shows"
	kindShowStatusChange noticeKind = "show_status_change"
	kindShowApproved     noticeKind = "show_approved"
	kindShowRejected     noticeKind = "show_rejected"
	kindShowReport       noticeKind = "show_report"
	kindNewVenue         noticeKind = "new_venue"
	kindNewRadioShows    noticeKind = "new_radio_shows"
)

// The four ways a notice ends. Every accepted or refused notice ends in
// exactly one of them, with one log line.
const (
	outcomeDelivered = "delivered"
	outcomeFailed    = "failed"
	outcomeDropped   = "dropped"
	outcomeAbandoned = "abandoned"
)

// Why a notice was dropped.
const (
	dropReasonQueueFull = "send queue full"
	dropReasonShutDown  = "service shut down"
)

// discordNotice is one webhook post waiting to be sent.
type discordNotice struct {
	kind  noticeKind
	embed DiscordEmbed
	// shows is how many new shows the notice stands for; zero for other kinds.
	shows int
}

// noticeOutcome is how one notice ended.
type noticeOutcome struct {
	kind     noticeKind
	outcome  string
	status   int
	attempts int
	shows    int
}

// discordClock is the time source of the sender and the burst timer.
type discordClock interface {
	Now() time.Time
	// AfterFunc calls f on its own goroutine once d has passed.
	AfterFunc(d time.Duration, f func())
	// After delivers on the returned channel once d has passed.
	After(d time.Duration) <-chan time.Time
}

type wallClock struct{}

func (wallClock) Now() time.Time                         { return time.Now() }
func (wallClock) AfterFunc(d time.Duration, f func())    { time.AfterFunc(d, f) }
func (wallClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// heldShows is the burst of new shows waiting to be posted. It stores at most
// showSummaryListed lines whatever count reaches.
type heldShows struct {
	count int
	// single is the first show's own embed, posted as it is when the burst
	// ends with that one show.
	single  DiscordEmbed
	lines   []string
	firstAt time.Time
	lastAt  time.Time
}

func (h *heldShows) add(embed DiscordEmbed, line string, now time.Time) {
	if h.count == 0 {
		h.single = embed
		h.firstAt = now
	}
	h.count++
	h.lastAt = now
	if len(h.lines) < showSummaryListed {
		h.lines = append(h.lines, line)
	}
}

// dueAt is when the burst is posted: a quiet window after its last show, and
// never later than showBurstMaxHold after its first.
func (h *heldShows) dueAt() time.Time {
	quiet := h.lastAt.Add(showBurstQuietWindow)
	if latest := h.firstAt.Add(showBurstMaxHold); latest.Before(quiet) {
		return latest
	}
	return quiet
}

// hold adds a new show to the held burst and arms the burst timer if it is
// not armed. It never blocks on Discord.
func (s *DiscordService) hold(embed DiscordEmbed, line string) {
	s.mu.Lock()
	if s.closed {
		total := s.countDropLocked()
		s.mu.Unlock()
		s.recordDrop(discordNotice{kind: kindNewShow, embed: embed, shows: 1}, dropReasonShutDown, total, false)
		return
	}
	s.held.add(embed, line, s.clock.Now())
	if !s.flushArmed {
		s.flushArmed = true
		s.clock.AfterFunc(showBurstQuietWindow, s.onFlushTimer)
	}
	s.mu.Unlock()
}

// onFlushTimer is the burst timer's callback.
func (s *DiscordService) onFlushTimer() {
	_ = runContained("discord_show_flush", s.flushHeldIfDue)
}

// flushHeldIfDue posts the held burst when it is due, and otherwise re-arms
// the timer for the time it is due. Only one timer is armed at a time, so a
// show that arrives while one is armed needs no timer of its own.
func (s *DiscordService) flushHeldIfDue() {
	notice, accepted, dropTotal, report, ok := s.takeDueBurst()
	if ok && !accepted {
		s.recordDrop(notice, dropReasonQueueFull, dropTotal, report)
	}
}

// takeDueBurst is flushHeldIfDue's critical section. ok reports that a burst
// was taken and offered to the queue.
func (s *DiscordService) takeDueBurst() (notice discordNotice, accepted bool, dropTotal int64, report bool, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushArmed = false
	if s.closed || s.held.count == 0 {
		return discordNotice{}, false, 0, false, false
	}
	now := s.clock.Now()
	if due := s.held.dueAt(); now.Before(due) {
		s.flushArmed = true
		s.clock.AfterFunc(due.Sub(now), s.onFlushTimer)
		return discordNotice{}, false, 0, false, false
	}
	notice = s.takeHeldLocked(now)
	accepted, reason := s.offerLocked(notice)
	if !accepted {
		dropTotal = s.countDropLocked()
		report = reason == dropReasonQueueFull && s.openDropEpisodeLocked()
	}
	return notice, accepted, dropTotal, report, true
}

// takeHeldLocked empties the held burst into one notice: the show's own embed
// when the burst is one show, the summary otherwise. Caller holds s.mu.
func (s *DiscordService) takeHeldLocked(now time.Time) discordNotice {
	held := s.held
	s.held = heldShows{}
	if held.count == 1 {
		return discordNotice{kind: kindNewShow, embed: held.single, shows: 1}
	}
	return discordNotice{kind: kindNewShows, embed: showSummaryEmbed(held.count, held.lines, now), shows: held.count}
}

// showSummaryEmbed is the one embed for a burst of count shows, listing the
// shows of lines.
func showSummaryEmbed(count int, lines []string, now time.Time) DiscordEmbed {
	description := strings.Join(lines, "\n")
	if more := count - len(lines); more > 0 {
		description += fmt.Sprintf("\n…and %d more", more)
	}
	return DiscordEmbed{
		Title:       fmt.Sprintf("%d new shows", count),
		Description: description,
		Color:       ColorBlue,
		Timestamp:   now.UTC().Format(time.RFC3339),
	}
}

// enqueue offers a notice to the sender. It never blocks: a notice the queue
// cannot take is dropped, logged and counted.
func (s *DiscordService) enqueue(notice discordNotice) {
	s.mu.Lock()
	accepted, reason := s.offerLocked(notice)
	var total int64
	var report bool
	if !accepted {
		total = s.countDropLocked()
		report = reason == dropReasonQueueFull && s.openDropEpisodeLocked()
	}
	s.mu.Unlock()
	if !accepted {
		s.recordDrop(notice, reason, total, report)
	}
}

// offerLocked puts a notice on the queue without waiting, starting the sender
// on the first one. Caller holds s.mu.
func (s *DiscordService) offerLocked(notice discordNotice) (bool, string) {
	if s.closed {
		return false, dropReasonShutDown
	}
	if s.queue == nil {
		s.startSenderLocked()
	}
	select {
	case s.queue <- notice:
		return true, ""
	default:
		return false, dropReasonQueueFull
	}
}

// startSenderLocked builds the queue and starts the one sender goroutine.
// Caller holds s.mu.
func (s *DiscordService) startSenderLocked() {
	ctx, cancel := context.WithCancel(context.Background())
	s.queue = make(chan discordNotice, sendQueueCap)
	s.senderDone = make(chan struct{})
	s.stopSending = cancel
	go s.runSender(ctx, s.queue, s.senderDone)
}

// countDropLocked counts a refused notice and returns the running total.
// Caller holds s.mu.
func (s *DiscordService) countDropLocked() int64 {
	s.dropped++
	return s.dropped
}

// openDropEpisodeLocked starts a drop episode and reports whether this drop
// started it. An episode lasts until the sender next finds the queue empty.
// Caller holds s.mu.
func (s *DiscordService) openDropEpisodeLocked() bool {
	if s.dropEpisode {
		return false
	}
	s.dropEpisode = true
	return true
}

// recordDrop logs a refused notice and, for the first drop of an episode,
// reports the episode to Sentry once. Never called with s.mu held.
func (s *DiscordService) recordDrop(notice discordNotice, reason string, total int64, reportEpisode bool) {
	s.finish(notice, outcomeDropped, 0, 0, nil, "reason", reason, "dropped_total", total)
	if !reportEpisode {
		return
	}
	hub := s.sentryHub()
	hub.WithScope(func(scope *sentry.Scope) {
		scope.SetLevel(sentry.LevelWarning)
		scope.SetTag("service", "discord")
		scope.SetTag("notice_kind", string(notice.kind))
		scope.SetExtra("queue_cap", sendQueueCap)
		hub.CaptureMessage("Discord notices dropped: send queue full")
	})
}

// runSender posts the queued notices one at a time until the queue is closed
// and empty.
func (s *DiscordService) runSender(ctx context.Context, queue <-chan discordNotice, done chan<- struct{}) {
	defer close(done)
	var nextSendAt time.Time
	for notice := range queue {
		if !runContained("discord_webhook", func() { nextSendAt = s.deliver(ctx, notice, nextSendAt) }) {
			// GoSafe has logged and reported the panic; this is the notice's
			// outcome line.
			s.finish(notice, outcomeFailed, 0, 0, errors.New("panic while sending"))
		}
		s.mu.Lock()
		if len(queue) == 0 {
			s.dropEpisode = false
		}
		s.mu.Unlock()
	}
}

// runContained runs work under shared.GoSafe's recover and waits for it, so a
// panic is logged and reported the way GoSafe reports one and the calling
// goroutine carries on. It reports whether work returned without panicking.
func runContained(name string, work func()) (returned bool) {
	done := make(chan struct{})
	shared.GoSafe(context.Background(), name, func() {
		defer close(done)
		work()
		returned = true
	})
	<-done
	return returned
}

// deliver posts one notice, retrying a 429 after the wait it names, and
// returns the earliest time the next post may go out.
func (s *DiscordService) deliver(ctx context.Context, notice discordNotice, nextSendAt time.Time) time.Time {
	body, err := json.Marshal(DiscordWebhookPayload{Embeds: []DiscordEmbed{notice.embed}})
	if err != nil {
		s.fail(notice, 0, 0, fmt.Errorf("marshal: %w", err))
		return nextSendAt
	}
	attempts, status := 0, 0
	for {
		if !s.waitUntil(ctx, nextSendAt) {
			s.finish(notice, outcomeAbandoned, status, attempts, nil)
			return nextSendAt
		}
		attempts++
		res := s.post(ctx, body)
		status = res.status
		nextSendAt = s.clock.Now().Add(min(res.pause, maxRateLimitWait))
		switch {
		case res.err == nil && status >= 200 && status < 300:
			s.finish(notice, outcomeDelivered, status, attempts, nil)
			return nextSendAt
		case ctx.Err() != nil:
			s.finish(notice, outcomeAbandoned, status, attempts, res.err)
			return nextSendAt
		case status == http.StatusTooManyRequests && attempts < maxSendAttempts && res.pause <= maxRateLimitWait:
			continue
		default:
			s.fail(notice, status, attempts, res.err)
			return nextSendAt
		}
	}
}

// waitUntil waits for t on the service clock and reports false if ctx ends
// first.
func (s *DiscordService) waitUntil(ctx context.Context, t time.Time) bool {
	if ctx.Err() != nil {
		return false
	}
	d := t.Sub(s.clock.Now())
	if d <= 0 {
		return true
	}
	select {
	case <-s.clock.After(d):
		return true
	case <-ctx.Done():
		return false
	}
}

// postResult is one post's answer. pause is how long Discord asks the next
// request to wait: the named wait of a 429, the bucket reset when no requests
// remain, zero otherwise.
type postResult struct {
	status int
	pause  time.Duration
	err    error
}

// post sends one webhook request. Every error it returns has the webhook URL,
// which carries the webhook's secret token in its path, redacted.
func (s *DiscordService) post(ctx context.Context, body []byte) postResult {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.webhookURL, bytes.NewReader(body))
	if err != nil {
		return postResult{err: utils.RedactErrorURL(err)}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return postResult{err: utils.RedactErrorURL(err)}
	}
	defer resp.Body.Close() //nolint:errcheck // deferred Close; nothing actionable on failure
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, rateLimitBodyLimit))

	res := postResult{status: resp.StatusCode}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		res.pause = rateLimitWait(resp.Header, respBody)
		res.err = errors.New("rate limited")
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		res.err = fmt.Errorf("status %d", resp.StatusCode)
	case resp.Header.Get("X-RateLimit-Remaining") == "0":
		if reset, ok := parseSeconds(resp.Header.Get("X-RateLimit-Reset-After")); ok {
			res.pause = reset
		}
	}
	return res
}

// rateLimitWait reads the wait a 429 names: the body's retry_after, then the
// Retry-After header, then X-RateLimit-Reset-After, all in seconds.
func rateLimitWait(header http.Header, body []byte) time.Duration {
	var payload struct {
		RetryAfter *float64 `json:"retry_after"`
	}
	if json.Unmarshal(body, &payload) == nil && payload.RetryAfter != nil {
		if d, ok := secondsDuration(*payload.RetryAfter); ok {
			return d
		}
	}
	for _, name := range []string{"Retry-After", "X-RateLimit-Reset-After"} {
		if d, ok := parseSeconds(header.Get(name)); ok {
			return d
		}
	}
	return rateLimitFallbackWait
}

func parseSeconds(v string) (time.Duration, bool) {
	if v == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, false
	}
	return secondsDuration(f)
}

// secondsDuration converts a wait in seconds. A wait too long to represent is
// clamped to a day, which is past maxRateLimitWait either way.
func secondsDuration(f float64) (time.Duration, bool) {
	if math.IsNaN(f) || f < 0 {
		return 0, false
	}
	if f > (24 * time.Hour).Seconds() {
		return 24 * time.Hour, true
	}
	return time.Duration(f * float64(time.Second)), true
}

// fail reports a notice that was not delivered to Sentry once, then ends it.
func (s *DiscordService) fail(notice discordNotice, status, attempts int, err error) {
	defer s.finish(notice, outcomeFailed, status, attempts, err)
	hub := s.sentryHub()
	hub.WithScope(func(scope *sentry.Scope) {
		scope.SetLevel(sentry.LevelWarning)
		scope.SetTag("service", "discord")
		scope.SetTag("notice_kind", string(notice.kind))
		scope.SetTag("status", statusTag(status))
		scope.SetExtra("attempts", attempts)
		if err != nil {
			scope.SetExtra("error", err.Error())
		}
		hub.CaptureMessage("Discord notice not delivered")
	})
}

func statusTag(status int) string {
	if status == 0 {
		return "no_response"
	}
	return strconv.Itoa(status)
}

// finish writes the notice's one outcome line. It carries no email, no name
// and no webhook URL; err is already redacted.
func (s *DiscordService) finish(notice discordNotice, outcome string, status, attempts int, err error, extra ...any) {
	attrs := []any{"kind", string(notice.kind), "outcome", outcome, "status", status, "attempts", attempts}
	if notice.shows > 0 {
		attrs = append(attrs, "shows", notice.shows)
	}
	if err != nil {
		attrs = append(attrs, "error", err.Error())
	}
	attrs = append(attrs, extra...)
	level := slog.LevelWarn
	if outcome == outcomeDelivered {
		level = slog.LevelInfo
	}
	s.log().Log(context.Background(), level, "discord notice", attrs...)
	if s.observe != nil {
		s.observe(noticeOutcome{kind: notice.kind, outcome: outcome, status: status, attempts: attempts, shows: notice.shows})
	}
}

func (s *DiscordService) log() *slog.Logger {
	if s.logger != nil {
		return s.logger
	}
	return slog.Default()
}

// sentryHub is a hub on the current client with a scope of its own, so tags
// set by other goroutines never reach a Discord event.
func (s *DiscordService) sentryHub() *sentry.Hub {
	if s.newHub != nil {
		return s.newHub()
	}
	return sentry.NewHub(sentry.CurrentHub().Client(), sentry.NewScope())
}

// Shutdown posts the held burst at once and waits for the sender to send what
// is queued, until ctx ends. When ctx ends first, the request in flight is
// cancelled, the rest is abandoned, and the error says how many were waiting.
// Notices offered after Shutdown are dropped. A service that never sent
// anything returns at once.
func (s *DiscordService) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	var flushed discordNotice
	var accepted bool
	var reason string
	var dropTotal int64
	hadBurst := s.held.count > 0
	if hadBurst {
		flushed = s.takeHeldLocked(s.clock.Now())
		accepted, reason = s.offerLocked(flushed)
		if !accepted {
			dropTotal = s.countDropLocked()
		}
	}
	s.closed = true
	queue, done, stop := s.queue, s.senderDone, s.stopSending
	if queue != nil {
		close(s.queue)
	}
	s.mu.Unlock()

	if hadBurst && !accepted {
		s.recordDrop(flushed, reason, dropTotal, false)
	}
	if done == nil {
		return nil
	}
	defer stop()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("discord sender stopped at the shutdown deadline with %d queued notices unsent", len(queue))
	}
}
