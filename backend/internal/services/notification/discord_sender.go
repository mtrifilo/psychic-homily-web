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
	// included. Ten lines at this length plus the "and N more" tail stay inside
	// Discord's 4096-character description limit even if every rune counts as
	// two UTF-16 units.
	showSummaryLineMaxRunes = 200

	// sendQueueCap is how many notices may wait for the sender. A notice
	// offered to a full queue is dropped: the caller never waits on Discord.
	sendQueueCap = 100

	// maxSendAttempts is how many posts one notice gets, the first included.
	// Only a 429 earns another attempt.
	maxSendAttempts = 3

	// maxRateLimitWait is the longest wait a 429 may name and still earn its
	// notice another attempt. A longer one ends the notice, so the notices
	// queued behind it are not held for its sake; the next post still waits
	// the whole named time, since Discord refuses it until then.
	maxRateLimitWait = 30 * time.Second

	// rateLimitFallbackWait is the pause after a 429 that names no wait.
	rateLimitFallbackWait = 5 * time.Second

	// maxNamedWait clamps a wait read from a response, so that no value
	// overflows a Duration. It is past maxRateLimitWait, so a clamped wait
	// still ends its notice.
	maxNamedWait = 24 * time.Hour

	// shutdownAbandonGrace is how long Shutdown waits, once its deadline has
	// passed and the sender is cancelled, for the sender to write the outcome
	// lines of the notices it abandons. A cancelled sender sends nothing more,
	// so this is only the time to log them.
	shutdownAbandonGrace = 100 * time.Millisecond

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

// locked runs f with s.mu held, releasing it even if f panics, then records
// the drop f returns. Every critical section goes through it, so a panic can
// never leave s.mu held, and nothing slow (logging, Sentry) runs under it.
func (s *DiscordService) locked(f func() *noticeDrop) {
	var drop *noticeDrop
	func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		drop = f()
	}()
	drop.record(s)
}

// hold adds a new show to the held burst, arming the burst's timer when the
// show starts a burst. Each held burst has one timer chain, and a chain ends
// once its burst is taken. It never blocks on Discord.
func (s *DiscordService) hold(embed DiscordEmbed, line string) {
	s.locked(func() *noticeDrop {
		if s.closed {
			return s.refuseLocked(discordNotice{kind: kindNewShow, embed: embed, shows: 1}, dropReasonShutDown)
		}
		s.held.add(embed, line, s.clockOrWall().Now())
		if s.held.count == 1 {
			s.armFlushLocked(showBurstQuietWindow)
		}
		return nil
	})
}

// armFlushLocked arms the held burst's timer to fire after d. Caller holds
// s.mu.
func (s *DiscordService) armFlushLocked(d time.Duration) {
	burst := s.burst
	s.clockOrWall().AfterFunc(d, func() {
		_ = runContained("discord_show_flush", func() { s.flushHeldIfDue(burst) })
	})
}

// flushHeldIfDue posts burst when it is still the held burst and is due, and
// otherwise re-arms its timer for the time it is due.
func (s *DiscordService) flushHeldIfDue(burst uint64) {
	s.locked(func() *noticeDrop {
		if s.closed || s.held.count == 0 || burst != s.burst {
			return nil
		}
		now := s.clockOrWall().Now()
		if due := s.held.dueAt(); now.Before(due) {
			s.armFlushLocked(due.Sub(now))
			return nil
		}
		return s.offerLocked(s.takeHeldLocked(now))
	})
}

// FlushHeld offers the held burst to the sender at once, without waiting for
// its window or for it to be sent. Shows held after it form a new burst.
func (s *DiscordService) FlushHeld() {
	s.locked(func() *noticeDrop {
		if s.closed || s.held.count == 0 {
			return nil
		}
		return s.offerLocked(s.takeHeldLocked(s.clockOrWall().Now()))
	})
}

// clockOrWall is the service clock, the wall clock when none is set.
func (s *DiscordService) clockOrWall() discordClock {
	if s.clock != nil {
		return s.clock
	}
	return wallClock{}
}

// takeHeldLocked empties the held burst into one notice: the show's own embed
// when the burst is one show, the summary otherwise. The next show held starts
// a new burst. Caller holds s.mu.
func (s *DiscordService) takeHeldLocked(now time.Time) discordNotice {
	held := s.held
	s.held = heldShows{}
	s.burst++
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
	s.locked(func() *noticeDrop { return s.offerLocked(notice) })
}

// senderHandle is the running sender: its queue, a channel closed when it
// has returned, and the cancel that ends its request in flight.
type senderHandle struct {
	queue chan discordNotice
	done  chan struct{}
	stop  context.CancelFunc
}

// offerLocked puts a notice on the queue without waiting, starting the sender
// on the first one, and returns the drop to record when the queue refuses it.
// Caller holds s.mu.
func (s *DiscordService) offerLocked(notice discordNotice) *noticeDrop {
	if s.closed {
		return s.refuseLocked(notice, dropReasonShutDown)
	}
	if s.sender == nil {
		ctx, cancel := context.WithCancel(context.Background())
		s.sender = &senderHandle{
			queue: make(chan discordNotice, sendQueueCap),
			done:  make(chan struct{}),
			stop:  cancel,
		}
		go s.runSender(ctx, s.sender.queue, s.sender.done)
	}
	select {
	case s.sender.queue <- notice:
		return nil
	default:
		return s.refuseLocked(notice, dropReasonQueueFull)
	}
}

// noticeDrop is a refused notice, recorded once s.mu is released.
type noticeDrop struct {
	notice discordNotice
	reason string
	total  int64
	// reportEpisode is set on the queue-full drop that opens a drop episode.
	// An episode lasts until the sender next finds the queue empty.
	reportEpisode bool
}

// refuseLocked counts a refused notice. Caller holds s.mu.
func (s *DiscordService) refuseLocked(notice discordNotice, reason string) *noticeDrop {
	s.dropped++
	drop := &noticeDrop{notice: notice, reason: reason, total: s.dropped}
	if reason == dropReasonQueueFull && !s.dropEpisode {
		s.dropEpisode = true
		drop.reportEpisode = true
	}
	return drop
}

// record logs a refused notice and, for the drop that opens an episode,
// reports the episode to Sentry once. A nil drop records nothing. Never
// called with s.mu held.
func (d *noticeDrop) record(s *DiscordService) {
	if d == nil {
		return
	}
	s.finish(d.notice, outcomeDropped, 0, 0, nil, "reason", d.reason, "dropped_total", d.total)
	if !d.reportEpisode {
		return
	}
	hub := s.sentryHub()
	hub.WithScope(func(scope *sentry.Scope) {
		scope.SetLevel(sentry.LevelWarning)
		scope.SetTag("service", "discord")
		scope.SetTag("notice_kind", string(d.notice.kind))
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
		var progress deliveryProgress
		if !runContained("discord_webhook", func() { nextSendAt = s.deliver(ctx, notice, nextSendAt, &progress) }) {
			// GoSafe logs and reports the panic itself; this is the notice's
			// outcome line, with what was sent before it.
			s.finish(notice, outcomeFailed, progress.status, progress.attempts, errors.New("panic while sending"))
		}
		s.locked(func() *noticeDrop {
			if len(queue) == 0 {
				s.dropEpisode = false
			}
			return nil
		})
	}
}

// deliveryProgress is what deliver has sent of one notice so far.
type deliveryProgress struct {
	attempts int
	status   int
}

// runContained runs work under shared.GoSafe's recover and waits for work to
// end, so a panic is logged and reported the way GoSafe reports one and the
// calling goroutine carries on. It reports whether work returned without
// panicking. It returns as soon as work ends, so GoSafe's report of a panic
// may be written after it returns.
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
func (s *DiscordService) deliver(ctx context.Context, notice discordNotice, nextSendAt time.Time, p *deliveryProgress) time.Time {
	body, err := json.Marshal(DiscordWebhookPayload{Embeds: []DiscordEmbed{notice.embed}})
	if err != nil {
		s.fail(notice, 0, 0, fmt.Errorf("marshal: %w", err))
		return nextSendAt
	}
	for {
		if !s.waitUntil(ctx, nextSendAt) {
			s.abandon(notice, p.status, p.attempts, nil)
			return nextSendAt
		}
		p.attempts++
		res := s.post(ctx, body)
		p.status = res.status
		nextSendAt = s.clockOrWall().Now().Add(res.pause)
		switch {
		case res.err == nil && p.status >= 200 && p.status < 300:
			s.finish(notice, outcomeDelivered, p.status, p.attempts, nil)
			return nextSendAt
		case ctx.Err() != nil:
			s.abandon(notice, p.status, p.attempts, res.err)
			return nextSendAt
		case p.status == http.StatusTooManyRequests && p.attempts < maxSendAttempts && res.pause <= maxRateLimitWait:
			continue
		default:
			s.fail(notice, p.status, p.attempts, res.err)
			return nextSendAt
		}
	}
}

// abandon ends a notice the shutdown deadline cut off, and counts it and the
// shows it stands for so Shutdown can report the loss.
func (s *DiscordService) abandon(notice discordNotice, status, attempts int, err error) {
	s.abandonedNotices.Add(1)
	s.abandonedShows.Add(int64(notice.shows))
	s.finish(notice, outcomeAbandoned, status, attempts, err)
}

// waitUntil waits for t on the service clock and reports false if ctx ends
// first.
func (s *DiscordService) waitUntil(ctx context.Context, t time.Time) bool {
	if ctx.Err() != nil {
		return false
	}
	d := t.Sub(s.clockOrWall().Now())
	if d <= 0 {
		return true
	}
	select {
	case <-s.clockOrWall().After(d):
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

// rateLimitWait reads the wait a 429 names, in seconds: the Retry-After
// header, then X-RateLimit-Reset-After, then the body's retry_after. The
// headers come first because their unit does not depend on the API version a
// webhook URL without one is routed to.
func rateLimitWait(header http.Header, body []byte) time.Duration {
	for _, name := range []string{"Retry-After", "X-RateLimit-Reset-After"} {
		if d, ok := parseSeconds(header.Get(name)); ok {
			return d
		}
	}
	var payload struct {
		RetryAfter *float64 `json:"retry_after"`
	}
	if json.Unmarshal(body, &payload) == nil && payload.RetryAfter != nil {
		if d, ok := secondsDuration(*payload.RetryAfter); ok {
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

// secondsDuration converts a wait in seconds, clamped to maxNamedWait.
func secondsDuration(f float64) (time.Duration, bool) {
	if math.IsNaN(f) || f < 0 {
		return 0, false
	}
	if f > maxNamedWait.Seconds() {
		return maxNamedWait, true
	}
	return time.Duration(f * float64(time.Second)), true
}

// fail reports a notice that was not delivered to Sentry once, then ends it.
func (s *DiscordService) fail(notice discordNotice, status, attempts int, err error) {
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
	s.finish(notice, outcomeFailed, status, attempts, err)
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
// is queued. It returns by ctx's deadline: shutdownAbandonGrace before it, the
// sender is cancelled, and the notices it had not sent are abandoned, each
// with its outcome line, and counted in the error. A ctx with no deadline is
// waited on until it ends, then given the same grace. Notices offered after
// Shutdown are dropped. A service that never sent anything returns at once.
func (s *DiscordService) Shutdown(ctx context.Context) error {
	var sender *senderHandle
	alreadyClosed := false
	s.locked(func() *noticeDrop {
		if s.closed {
			alreadyClosed = true
			return nil
		}
		var drop *noticeDrop
		// Offered before closing: once closed, offerLocked refuses it.
		if s.held.count > 0 {
			drop = s.offerLocked(s.takeHeldLocked(s.clockOrWall().Now()))
		}
		s.closed = true
		sender = s.sender
		if sender != nil {
			close(sender.queue)
		}
		return drop
	})
	if alreadyClosed || sender == nil {
		return nil
	}
	defer sender.stop()

	drainCtx := ctx
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		drainCtx, cancel = context.WithDeadline(ctx, deadline.Add(-shutdownAbandonGrace))
		defer cancel()
	}
	select {
	case <-sender.done:
		return nil
	case <-drainCtx.Done():
	}
	sender.stop()
	finished := true
	select {
	case <-sender.done:
	case <-s.clockOrWall().After(shutdownAbandonGrace):
		finished = false
	}
	notices, shows := s.abandonedNotices.Load(), s.abandonedShows.Load()
	if finished && notices == 0 {
		return nil
	}
	return fmt.Errorf("discord sender stopped at the shutdown deadline: %d notices (%d new shows) abandoned, finished=%t",
		notices, shows, finished)
}
