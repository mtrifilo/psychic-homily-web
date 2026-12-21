package catalog

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	catalogm "psychic-homily-backend/internal/models/catalog"
	"psychic-homily-backend/internal/services/contracts"
	"psychic-homily-backend/internal/services/shared"
)

// Default radio fetch interval (6 hours)
const DefaultRadioFetchInterval = 6 * time.Hour

// Default affinity computation interval (24 hours)
const DefaultAffinityInterval = 24 * time.Hour

// Default re-matching interval (7 days)
const DefaultReMatchInterval = 7 * 24 * time.Hour

// Default show-discovery interval (24 hours). Provider rosters change slowly
// (WFMU adds shows monthly at most; KEXP/NTS slower), so once a day is plenty
// and the per-station DJ-index fetch cost is negligible.
const DefaultDiscoverInterval = 24 * time.Hour

// Default create-on-first window (90 days). PSY-1153: the discover run materializes a
// newly-discovered roster show only if it aired within this window, importing that
// window as the show's initial history. So RADIO_AUTO_BACKFILL_DAYS is now "how far
// back to look for a new show's first episode" (= the history it arrives with), not a
// separate post-discovery backfill job. 0 narrows it to a today-only create window
// (minimal; new shows still get created the day they air) — it does NOT disable the
// scheduled discover/fetch loops.
const DefaultAutoBackfillDays = 90

// Default post-air backfill sweep interval (1 hour). The backfill loop re-fetches
// aired episodes whose playlist is still incomplete (PSY-1154); an hourly sweep
// catches a playlist soon after it's published without hammering providers (the
// candidate set is small — only recently-aired incomplete episodes — and each run
// is per-station-lock + breaker + rate-limit gated). Env: RADIO_BACKFILL_INTERVAL_HOURS.
const DefaultBackfillInterval = 1 * time.Hour

// Default post-air backfill lookback (7 days). Only episodes that aired within this
// window are swept — it bounds the candidate set (and the one-time re-fetch burst at
// rollout) and reflects that providers only keep recent episodes listable for
// re-fetch. The per-episode give-up deadline in PlanPlaylistFetch is the real
// give-up control and the retry cooldown is the real rate limit (PSY-1562); the
// lookback just bounds the scan.
//
// RADIO_BACKFILL_LOOKBACK_DAYS=0 disables the DEDICATED sweep (this loop's goroutine
// isn't started). It does NOT disable post-air healing entirely: the scheduled fetch
// loop still re-lists recently-aired episodes and importEpisode's re-fetch is
// state-driven, so an incomplete aired episode it re-lists is still healed/advanced.
// "Off" means "no proactive sweep," not "playlist_state is frozen."
const DefaultBackfillLookbackDays = 7

// Default janitor/reconcile interval (24 hours — nightly). The janitor reconciles
// show lifecycle (active↔dormant), corrects play_count drift, and sweeps backfill
// stragglers (PSY-1155). RADIO_JANITOR_INTERVAL_HOURS=0 disables the whole cycle.
const DefaultJanitorInterval = 24 * time.Hour

// Default dormancy window (30 days) for recency-semantics stations only: a show with
// no episode aired in this window is marked 'dormant' (inactive/historical, still
// browsable); a show that aired within it is 'active'. Schedule-authoritative
// (WFMU-family) stations ignore it — they reconcile by grid membership (PSY-1348).
// Owner decision (2026-06-21). Env: RADIO_JANITOR_DORMANT_DAYS.
const DefaultJanitorDormantDays = 30

// Default janitor backfill straggler lookback (30 days) — wider than the hourly
// post-air sweep (DefaultBackfillLookbackDays=7) so the nightly run catches aired
// incomplete episodes the hourly sweep missed (service downtime, late-created rows).
// Env: RADIO_JANITOR_BACKFILL_LOOKBACK_DAYS. NOTE: 0 is a today-only window (not a
// disable — the sweep still runs); to disable the whole janitor use
// RADIO_JANITOR_INTERVAL_HOURS=0.
//
// PSY-1562: the EFFECTIVE reach of this lookback is now capped by the per-episode
// give-up deadline (RadioPlaylistGiveUpAfter + RadioAirDateZoneSlack ≈ 6.5 days), not
// by the value here — past the deadline an episode is terminal and the sweep skips it
// however wide the window. Widening this env var beyond that buys nothing but scan
// cost. That narrowing is the point of the ticket: the straggler sweep used to re-list
// episodes whose playlist was never published upstream, forever.
const DefaultJanitorBackfillLookbackDays = 30

// Default WFMU schedule-scrape interval (7 days — weekly). The WFMU program grid
// (wfmu.org/table) only changes with the season, so a weekly scrape is ample and gentle
// on WFMU (PSY-1159). RADIO_SCHEDULE_INTERVAL_HOURS=0 (or negative) disables the cycle.
const DefaultScheduleInterval = 7 * 24 * time.Hour

// Default WFMU sub-stream schedule-scrape interval (daily). Unlike the seasonal
// /table grid, the sub-stream pass MUST run daily-or-faster: its source pages are
// rolling windows whose scrape-day group is partial, so each run trusts only the
// six full weekdays and preserves the scrape day — a weekly cadence would land on
// the SAME weekday every run and freeze that day's slots forever (PSY-1322
// adversarial finding). RADIO_SUBSTREAM_SCHEDULE_INTERVAL_HOURS=0 disables it.
const DefaultSubstreamScheduleInterval = 24 * time.Hour

// Default schedule-aware slot-fetch interval (PSY-1333). Bounds how long a
// schedule-bearing show's episode row can lag its scheduled start/end — the
// fix for whole broadcasts sitting invisible inside the (default 6h) station
// sweep gap. Each boundary triggers one scoped incremental fetch for that show
// (~2 per show per airing — see radio_slot_fetch.go for the honest cost
// breakdown); scoped-fetch work is driven by slot boundaries and live windows,
// not by ticks. The cycle ALSO polls the KEXP/NTS airing feeds every tick
// (PSY-1509, radio_airing_ingest.go: one small time-boxed GET per NTS station,
// two per KEXP station), so the interval is additionally a modest fixed load
// knob (~430 tiny requests/day across both providers at the 10-min default).
// RADIO_SLOT_FETCH_INTERVAL_MINUTES=0 disables it.
const DefaultSlotFetchInterval = 10 * time.Minute

// Transient-retry policy (PSY-1142). Two tiers per the Google SRE retry-budget
// model + AWS Full-Jitter backoff (docs/research/radio-ingestion-best-practices-2026.md
// §2). Tier 1 (per-request): retry a transient error up to radioRetryMaxAttempts
// total with Full-Jitter exponential backoff. Tier 2 (per-client): a process-wide
// retry budget sheds retries once they exceed radioRetryBudgetRatio of requests over
// a rolling window, so a degraded provider fails fast instead of amplifying load.
const (
	// radioRetryMaxAttempts is the total number of attempts per request (1 initial +
	// up to N-1 retries). Google SRE's per-request cap is ≤3.
	radioRetryMaxAttempts = 3

	// radioRetryBackoffBase / radioRetryBackoffCap bound the Full-Jitter window: the
	// nth retry sleeps a random duration in [0, min(cap, base·2^n)). Jitter (vs fixed
	// or plain-exponential backoff) de-synchronizes retries across stations so they
	// don't thunder.
	radioRetryBackoffBase = 500 * time.Millisecond
	radioRetryBackoffCap  = 30 * time.Second

	// radioRetryBudgetWindow / radioRetryBudgetRatio are the per-client tier: at most
	// ~10% of requests over a rolling 2-min window may be retries (Google SRE; keeps
	// load growth ~1.1×). radioRetryBudgetMinReqs is a low-volume guard — below this
	// many requests in the window the budget is inactive (a handful of retries can't
	// form a storm, and a strict ratio would otherwise shed the first retry of every
	// low-volume cycle).
	//
	// Honest scope: at the radio loop's steady-state cadence (6h fetch / 24h discover,
	// stations processed sequentially behind a 1-rps-per-provider rate limiter) the
	// per-request attempt cap (tier 1) is the dominant control, and ≥minReqs requests
	// rarely land within a single 2-min window — so tier 2 engages essentially only on
	// the boot co-fire (both loops run at boot) or if request volume grows. It is
	// a forward-looking safety net, not a per-cycle limiter. The events slice is bounded
	// by that same upstream provider rate limiter (≈1 noteRequest/sec/provider) — a
	// change that removes that throttle would need to revisit this.
	radioRetryBudgetWindow  = 2 * time.Minute
	radioRetryBudgetRatio   = 0.10
	radioRetryBudgetMinReqs = 10
)

// errorKind classifies a radio provider error for retry + breaker routing.
// kindTransient → retried (up to radioRetryMaxAttempts) by fetchStationWithRetry;
// never trips the breaker.
// kindPermanent → no retry; increments the persistent breaker counter and trips
// it at radioCircuitBreakerThreshold (see breakerTransition in radio_sync.go).
type errorKind int

const (
	kindPermanent errorKind = iota // default — string-only errors land here too
	kindTransient
)

// classifyError routes a radio provider error to transient vs permanent per
// PSY-887. Type-assertion-based, not string-matching:
//   - context.DeadlineExceeded                  → transient
//   - any error implementing net.Error.Timeout() → transient
//   - *net.OpError                              → transient (covers connection refused,
//     network unreachable, EOF on idle socket — all worth one retry)
//   - *RadioHTTPError                           → 429 transient, other non-OK permanent
//   - errors.Is(err, ErrTransient)              → transient (manual provider tag)
//   - errors.Is(err, ErrPermanent)              → permanent (manual provider tag)
//   - anything else (parse, schema, db, setup)  → permanent
//
// Operates on the WHOLE error chain via errors.As / errors.Is so wrapped
// errors (fmt.Errorf("...: %w", err)) classify correctly. A non-2xx HTTP
// response wrapped in five layers of fmt.Errorf still routes by status code.
func classifyError(err error) errorKind {
	if err == nil {
		return kindPermanent // caller shouldn't pass nil; default safely
	}

	// Context-level timeout — the surrounding ctx hit its deadline mid-request.
	if errors.Is(err, context.DeadlineExceeded) {
		return kindTransient
	}

	// HTTP-level classification via RadioHTTPError.Unwrap() chain. Has to come
	// before the net.Error check because http.Client errors can satisfy
	// net.Error too (via *url.Error.Timeout()) — but we want 429 routed
	// specifically, not lumped in with generic "network timeout".
	var httpErr *RadioHTTPError
	if errors.As(err, &httpErr) {
		// Unwrap() returns ErrTransient for 429, ErrPermanent otherwise.
		if errors.Is(httpErr, ErrTransient) {
			return kindTransient
		}
		return kindPermanent
	}

	// Generic net.Error.Timeout() catches both *url.Error (http.Client.Timeout)
	// and any other net-package error chain. The interface is the idiomatic
	// classifier; *url.Error implements it directly.
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return kindTransient
	}

	// *net.OpError catches connection refused, network unreachable, EOF on
	// an idle socket, etc. — anything dial-level worth one retry.
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return kindTransient
	}

	// Last resort: manual provider tags. If a provider wraps an error with
	// errors.Join(ErrTransient, ...) without RadioHTTPError, honor it.
	if errors.Is(err, ErrTransient) {
		return kindTransient
	}
	if errors.Is(err, ErrPermanent) {
		return kindPermanent
	}

	// Parse failures, schema mismatches, db setup errors — all permanent.
	return kindPermanent
}

// RadioFetchService is a background service that periodically:
//  1. Fetches new episodes from all active stations with playlist sources (every 6h)
//  2. Computes artist affinity from co-occurrence data (daily)
//  3. Re-matches unmatched plays against newly added artists (weekly)
//  4. Discovers newly-added shows on every active station (daily)
//
// It follows the same Start/Stop pattern as the other background ticker services.
type RadioFetchService struct {
	radioService   *RadioService
	discordService contracts.DiscordServiceInterface

	fetchInterval    time.Duration
	affinityInterval time.Duration
	rematchInterval  time.Duration
	discoverInterval time.Duration

	// autoBackfillDays: the create-on-first window (PSY-1153) — how far back the discover
	// run looks for a newly-discovered roster show's first episode, and the history it
	// imports when materializing the row. 0 → today-only create window (new shows still
	// created the day they air; not a disable). Admins can deepen an existing show's
	// history via POST /admin/radio-shows/{id}/backfill.
	autoBackfillDays int

	// backfillInterval / backfillLookbackDays drive the post-air backfill sweep
	// (PSY-1154): every backfillInterval, re-fetch playlists for aired episodes that
	// are still incomplete and aired within backfillLookbackDays. backfillLookbackDays
	// == 0 disables the loop (no goroutine started).
	backfillInterval     time.Duration
	backfillLookbackDays int

	// janitor* drive the nightly reconcile cycle (PSY-1155): lifecycle (active↔dormant
	// by grid membership on schedule-authoritative stations, by janitorDormantDays of
	// episode idle elsewhere — PSY-1348), play_count drift, and a wider-lookback
	// (janitorBackfillLookbackDays) backfill straggler sweep. janitorEnabled == false
	// (RADIO_JANITOR_INTERVAL_HOURS=0) disables the whole cycle (no goroutine started).
	janitorEnabled              bool
	janitorInterval             time.Duration
	janitorDormantDays          int
	janitorBackfillLookbackDays int

	// schedule* drive the WFMU program-schedule scrape (PSY-1159): every scheduleInterval,
	// scrape wfmu.org/table and write each 91.1 show's recurring slots to radio_shows.schedule
	// (the air-time source PSY-1152 stamps episode windows from). scheduleEnabled == false
	// (RADIO_SCHEDULE_INTERVAL_HOURS=0) disables the cycle (no goroutine started).
	scheduleEnabled  bool
	scheduleInterval time.Duration

	// substreamSchedule* drive the WFMU sub-stream schedule scrape (PSY-1322) —
	// a SEPARATE, faster ticker than the flagship grid scrape, because the
	// partial-today merge only converges when the excluded weekday rotates
	// (see DefaultSubstreamScheduleInterval).
	substreamScheduleEnabled  bool
	substreamScheduleInterval time.Duration

	// slotFetch* drive the schedule-aware slot fetch (PSY-1333): every
	// slotFetchInterval, single-show scoped fetches fire for shows whose stored
	// schedule had a slot start/end inside the window since the last tick — so
	// an episode row appears within minutes of its scheduled airing instead of
	// waiting out the (default 6h) station sweep. slotFetchEnabled == false
	// (RADIO_SLOT_FETCH_INTERVAL_MINUTES=0) disables the cycle (no goroutine
	// started). lastSlotFetchAt is the previous tick's window edge — touched
	// only by the single slot-fetch goroutine, so it needs no lock; a restart
	// zeroes it and the next tick falls back to a bounded cold-start lookback
	// (the station sweep remains the backstop for anything longer).
	slotFetchEnabled  bool
	slotFetchInterval time.Duration
	lastSlotFetchAt   time.Time

	stopCh chan struct{}
	wg     sync.WaitGroup
	logger *slog.Logger

	// The circuit breaker is no longer in-memory (PSY-1140): it lives in
	// radio_station_health.breaker_state and is owned end-to-end by RunStationSync
	// (read at the gate, written on the run's outcome via updateStationHealth), so
	// it survives restarts. The loops below just consult RunStationSyncResult.Skipped
	// for a breaker-open station.

	// retryBudget is the per-client (per-process) transient-retry budget (PSY-1142),
	// shared across the fetch + discover loops. Lazily initialized via budget() so
	// tests that build &RadioFetchService{...} directly still work.
	retryBudget *retryBudget
	budgetOnce  sync.Once

	// retryBackoffFn, when non-nil, overrides the Full-Jitter backoff delay — tests
	// set it to return 0 so the retry loop doesn't actually sleep. nil → fullJitterBackoff.
	retryBackoffFn func(retry int) time.Duration
}

// NewRadioFetchService creates a new radio fetch background service.
// Env vars:
//   - RADIO_FETCH_INTERVAL_HOURS (default 6)
//   - RADIO_AFFINITY_INTERVAL_HOURS (default 24)
//   - RADIO_REMATCH_INTERVAL_HOURS (default 168, i.e. 7 days)
//   - RADIO_DISCOVER_INTERVAL_HOURS (default 24)
//   - RADIO_AUTO_BACKFILL_DAYS (default 90; create-on-first window — how far back to
//     look for a new show's first episode + the history it arrives with; 0 = today-only)
//   - RADIO_BACKFILL_INTERVAL_HOURS (default 1; post-air playlist backfill sweep)
//   - RADIO_BACKFILL_LOOKBACK_DAYS (default 7; 0 disables the post-air backfill loop)
//   - RADIO_JANITOR_INTERVAL_HOURS (default 24; 0 disables the nightly janitor cycle)
//   - RADIO_JANITOR_DORMANT_DAYS (default 30; active↔dormant idle threshold)
//   - RADIO_JANITOR_BACKFILL_LOOKBACK_DAYS (default 30; janitor straggler sweep window)
//   - RADIO_SLOT_FETCH_INTERVAL_MINUTES (default 10; 0 disables the PSY-1333
//     schedule-aware slot fetch)
func NewRadioFetchService(
	radioService *RadioService,
	discordService contracts.DiscordServiceInterface,
) *RadioFetchService {
	// Loop intervals (hours; must be > 0, else the default). PSY-1270: see env.go.
	fetchInterval := envPositiveHours("RADIO_FETCH_INTERVAL_HOURS", DefaultRadioFetchInterval)
	affinityInterval := envPositiveHours("RADIO_AFFINITY_INTERVAL_HOURS", DefaultAffinityInterval)
	rematchInterval := envPositiveHours("RADIO_REMATCH_INTERVAL_HOURS", DefaultReMatchInterval)
	discoverInterval := envPositiveHours("RADIO_DISCOVER_INTERVAL_HOURS", DefaultDiscoverInterval)
	backfillInterval := envPositiveHours("RADIO_BACKFILL_INTERVAL_HOURS", DefaultBackfillInterval)

	// Backfill lookbacks (days; 0 explicitly disables, so >= 0; a negative/unparseable
	// value falls back to the default).
	autoBackfillDays := envNonNegativeInt("RADIO_AUTO_BACKFILL_DAYS", DefaultAutoBackfillDays)
	backfillLookbackDays := envNonNegativeInt("RADIO_BACKFILL_LOOKBACK_DAYS", DefaultBackfillLookbackDays)
	janitorBackfillLookbackDays := envNonNegativeInt("RADIO_JANITOR_BACKFILL_LOOKBACK_DAYS", DefaultJanitorBackfillLookbackDays)

	// Dormancy window (days; must be > 0, else the default).
	janitorDormantDays := envPositiveInt("RADIO_JANITOR_DORMANT_DAYS", DefaultJanitorDormantDays)

	// Janitor cycle (PSY-1155). RADIO_JANITOR_INTERVAL_HOURS=0 (or negative) disables
	// the whole nightly cycle; otherwise it sets the interval (default 24h). The
	// enable/disable-on-0 semantics don't fit the envPositiveHours helper, so this one
	// stays bespoke.
	janitorEnabled := true
	janitorInterval := DefaultJanitorInterval
	if envVal := os.Getenv("RADIO_JANITOR_INTERVAL_HOURS"); envVal != "" {
		if hours, err := strconv.Atoi(envVal); err == nil {
			if hours <= 0 {
				janitorEnabled = false
			} else {
				janitorInterval = time.Duration(hours) * time.Hour
			}
		}
	}

	// WFMU schedule scrape (PSY-1159). RADIO_SCHEDULE_INTERVAL_HOURS=0 (or negative)
	// disables the cycle; otherwise it sets the interval (default 7 days). Same
	// enable/disable-on-0 semantics as the janitor cycle, so it stays bespoke too.
	scheduleEnabled := true
	scheduleInterval := DefaultScheduleInterval
	if envVal := os.Getenv("RADIO_SCHEDULE_INTERVAL_HOURS"); envVal != "" {
		if hours, err := strconv.Atoi(envVal); err == nil {
			if hours <= 0 {
				scheduleEnabled = false
			} else {
				scheduleInterval = time.Duration(hours) * time.Hour
			}
		}
	}

	// WFMU sub-stream schedule scrape (PSY-1322). Same enable/disable-on-0
	// semantics; deliberately its own knob — see DefaultSubstreamScheduleInterval
	// for why this cadence must stay daily-or-faster.
	substreamScheduleEnabled := true
	substreamScheduleInterval := DefaultSubstreamScheduleInterval
	if envVal := os.Getenv("RADIO_SUBSTREAM_SCHEDULE_INTERVAL_HOURS"); envVal != "" {
		if hours, err := strconv.Atoi(envVal); err == nil {
			if hours <= 0 {
				substreamScheduleEnabled = false
			} else {
				substreamScheduleInterval = time.Duration(hours) * time.Hour
			}
		}
	}

	// Schedule-aware slot fetch (PSY-1333). Same enable/disable-on-0 semantics;
	// minutes, not hours — the whole point is a boundary-to-visible latency of
	// ~one interval, and an hour floor would defeat it.
	slotFetchEnabled := true
	slotFetchInterval := DefaultSlotFetchInterval
	if envVal := os.Getenv("RADIO_SLOT_FETCH_INTERVAL_MINUTES"); envVal != "" {
		if minutes, err := strconv.Atoi(envVal); err == nil {
			if minutes <= 0 {
				slotFetchEnabled = false
			} else {
				slotFetchInterval = time.Duration(minutes) * time.Minute
			}
		}
	}

	return &RadioFetchService{
		radioService:                radioService,
		discordService:              discordService,
		fetchInterval:               fetchInterval,
		affinityInterval:            affinityInterval,
		rematchInterval:             rematchInterval,
		discoverInterval:            discoverInterval,
		autoBackfillDays:            autoBackfillDays,
		backfillInterval:            backfillInterval,
		backfillLookbackDays:        backfillLookbackDays,
		janitorEnabled:              janitorEnabled,
		janitorInterval:             janitorInterval,
		janitorDormantDays:          janitorDormantDays,
		janitorBackfillLookbackDays: janitorBackfillLookbackDays,
		scheduleEnabled:             scheduleEnabled,
		scheduleInterval:            scheduleInterval,
		substreamScheduleEnabled:    substreamScheduleEnabled,
		substreamScheduleInterval:   substreamScheduleInterval,
		slotFetchEnabled:            slotFetchEnabled,
		slotFetchInterval:           slotFetchInterval,
		stopCh:                      make(chan struct{}),
		logger:                      slog.Default(),
	}
}

// Start begins the background radio fetch service.
func (s *RadioFetchService) Start(ctx context.Context) {
	s.wg.Add(1)
	go s.runFetchLoop(ctx)
	s.wg.Add(1)
	go s.runAffinityLoop(ctx)
	s.wg.Add(1)
	go s.runReMatchLoop(ctx)
	s.wg.Add(1)
	go s.runDiscoverLoop(ctx)

	// Post-air playlist backfill (PSY-1154). Skipped entirely when disabled
	// (RADIO_BACKFILL_LOOKBACK_DAYS=0) so no goroutine spins on an empty sweep.
	if s.backfillLookbackDays > 0 {
		s.wg.Add(1)
		go s.runBackfillLoop(ctx)
	}

	// Nightly janitor/reconcile (PSY-1155). Skipped when disabled
	// (RADIO_JANITOR_INTERVAL_HOURS=0).
	if s.janitorEnabled {
		s.wg.Add(1)
		go s.runJanitorLoop(ctx)
	}

	// WFMU schedule scrape (PSY-1159). Skipped when disabled
	// (RADIO_SCHEDULE_INTERVAL_HOURS=0).
	if s.scheduleEnabled {
		s.wg.Add(1)
		go s.runScheduleLoop(ctx)
	}

	// WFMU sub-stream schedule scrape (PSY-1322). Skipped when disabled
	// (RADIO_SUBSTREAM_SCHEDULE_INTERVAL_HOURS=0).
	if s.substreamScheduleEnabled {
		s.wg.Add(1)
		go s.runSubstreamScheduleLoop(ctx)
	}

	// Schedule-aware slot fetch (PSY-1333). Skipped when disabled
	// (RADIO_SLOT_FETCH_INTERVAL_MINUTES=0).
	if s.slotFetchEnabled {
		s.wg.Add(1)
		go s.runSlotFetchLoop(ctx)
	}

	s.logger.Info("radio fetch service started",
		"fetch_interval_hours", s.fetchInterval.Hours(),
		"fetch_lookback_floor_days", resolveFetchLookbackFloorDays(),
		"affinity_interval_hours", s.affinityInterval.Hours(),
		"rematch_interval_hours", s.rematchInterval.Hours(),
		"discover_interval_hours", s.discoverInterval.Hours(),
		"backfill_interval_hours", s.backfillInterval.Hours(),
		"backfill_lookback_days", s.backfillLookbackDays,
		"janitor_enabled", s.janitorEnabled,
		"janitor_interval_hours", s.janitorInterval.Hours(),
		"janitor_dormant_days", s.janitorDormantDays,
		"schedule_enabled", s.scheduleEnabled,
		"schedule_interval_hours", s.scheduleInterval.Hours(),
		"substream_schedule_enabled", s.substreamScheduleEnabled,
		"substream_schedule_interval_hours", s.substreamScheduleInterval.Hours(),
		"slot_fetch_enabled", s.slotFetchEnabled,
		"slot_fetch_interval_minutes", s.slotFetchInterval.Minutes(),
	)
}

// Stop gracefully stops the radio fetch service.
func (s *RadioFetchService) Stop() {
	close(s.stopCh)
	s.wg.Wait()
	s.logger.Info("radio fetch service stopped")
}

// radioCycleResult is what one radio cycle reports to its job's run state.
type radioCycleResult struct {
	// rows is the loop's row count; each cycle method names what it counts.
	rows int
	// err is non-nil only when the cycle's job as a whole failed, by the
	// failure rule its cycle method states.
	err error
}

// Each radio loop hands its cycle context only to reportRadioCycle; the cycle
// bodies run without it. Shutdown stops a cycle through stopCh, checked between
// stations, between shows and between the janitor's retention batches, and
// through runStationSyncWithShutdownCancel, which
// cancels an open station run. A kill mid-cycle can leave a sync run row
// 'running', a schedule scrape part-applied, or the janitor's reconciles
// part-applied.
//
// reportRadioCycle logs a failed result and records it on the running cycle's
// run state (a no-op outside a managed cycle). The error is dropped exactly
// when the scheduler records the cycle as interrupted, which is when the loop's
// context is done as the cycle returns: the interrupted record then keeps the
// scheduler's own text in place of whatever error the stop left behind. A
// cycle stopped by its stop signal alone, with its context live, reports its
// error. The log carries the cycle's error as the cycle built it; the run state
// gets its providerErrorSummary. A sweep's error already holds only counts and
// summaries, and each failed item's full error is in that item's own log line.
func (s *RadioFetchService) reportRadioCycle(ctx context.Context, loop string, out radioCycleResult) {
	var persisted error
	if out.err != nil {
		interrupted := ctx.Err() != nil
		shared.LogCycleFailure(s.logger, loop+": cycle failed", out.err,
			"rows", out.rows, "interrupted", interrupted)
		if !interrupted {
			persisted = errors.New(providerErrorSummary(out.err))
		}
	}
	shared.ReportCycle(ctx, out.rows, persisted)
}

// sweepFailure is the failure rule shared by the per-item sweeps: the sweep
// fails when at least one item was attempted and every attempted item failed.
// Items skipped without an attempt (breaker open, lock held, not seeded) are
// not counted. detail, when set, follows the counts in the error text; callers
// put counts or providerErrorSummary text there, never a provider's response.
func sweepFailure(items string, attempted, failed int, detail string) error {
	if attempted == 0 || failed < attempted {
		return nil
	}
	if detail == "" {
		return fmt.Errorf("every attempted %s failed (%d of %d)", items, failed, attempted)
	}
	return fmt.Errorf("every attempted %s failed (%d of %d): %s", items, failed, attempted, detail)
}

// noSuccessfulShowFetch reports whether an incremental fetch tried at least one
// show's episode listing and every try failed, whether the provider refused it
// or the provider rejected the show's external ID before any request. A fetch
// that listed shows and found no new episodes succeeded.
func noSuccessfulShowFetch(imp *contracts.RadioImportResult) bool {
	return imp != nil && imp.ShowFetchesAttempted > 0 && imp.ShowFetchesSucceeded == 0
}

// providerErrorSummary renders err for a cycle's persisted error text without a
// provider's response body or a request URL's query: in the error's text, every
// RadioHTTPError in its tree reads as its provider and status code, and every
// url.Error's URL, raw or quoted as url.Error prints it, as its scheme, host
// and path. The replacements run in one pass, longest match first, so one
// error's text cannot hide inside another's.
func providerErrorSummary(err error) string {
	var pairs [][2]string
	visitErrorTree(err, func(e error) {
		switch e := e.(type) { //nolint:errorlint // visitErrorTree hands over each wrapped error in turn
		case *RadioHTTPError:
			if e == nil {
				return
			}
			pairs = append(pairs, [2]string{e.Error(), fmt.Sprintf("%s returned status %d", e.Provider, e.StatusCode)})
		case *url.Error:
			if e == nil || e.URL == "" {
				return
			}
			target := "(unparsed URL)"
			if u, parseErr := url.Parse(e.URL); parseErr == nil {
				target = (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
			}
			pairs = append(pairs,
				[2]string{strconv.Quote(e.URL), strconv.Quote(target)},
				[2]string{e.URL, target})
		}
	})
	slices.SortStableFunc(pairs, func(a, b [2]string) int { return len(b[0]) - len(a[0]) })
	args := make([]string, 0, 2*len(pairs))
	for _, p := range pairs {
		args = append(args, p[0], p[1])
	}
	return strings.NewReplacer(args...).Replace(err.Error())
}

// visitErrorTree calls visit on err and on every error it wraps, through both
// single and joined wrapping.
func visitErrorTree(err error, visit func(error)) {
	if err == nil {
		return
	}
	visit(err)
	switch w := err.(type) { //nolint:errorlint // this is the unwrapping itself
	case interface{ Unwrap() error }:
		visitErrorTree(w.Unwrap(), visit)
	case interface{ Unwrap() []error }:
		for _, inner := range w.Unwrap() {
			visitErrorTree(inner, visit)
		}
	}
}

// lastErrorDetail is sweepFailure's detail for a sweep that keeps only its last
// failed item's error.
func lastErrorDetail(err error) string {
	if err == nil {
		return ""
	}
	return "last error: " + providerErrorSummary(err)
}

// stationRunTally counts a station sweep's runs for sweepFailure. A run that
// returned an error failed; so did a fetch run that tried at least one show's
// episode listing with every try failing (noSuccessfulShowFetch), and a
// discover run whose roster request failed. A cancelled run is attempted and
// not failed. Runs that were not attempted are not recorded: breaker open, lock
// held, and a fetch run that returned without error having tried no show's
// listing. A run that ended with its own error is attempted whatever it tried.
type stationRunTally struct {
	attempted, failed int
	// runErrors, noShowFetch and rosterFailed split failed by cause.
	runErrors, noShowFetch, rosterFailed int
	// showFetchesAttempted and showFetchesSucceeded sum the fetch runs' show
	// episode listings.
	showFetchesAttempted, showFetchesSucceeded int
	lastErr                                    error
}

// runFailed records a run that returned err.
func (t *stationRunTally) runFailed(err error) {
	t.attempted++
	t.failed++
	t.runErrors++
	t.lastErr = err
}

// runCancelled records a run that was cancelled part way.
func (t *stationRunTally) runCancelled() {
	t.attempted++
}

// fetchRunCompleted records a fetch run that returned without error and
// reports whether it failed for want of any successful show fetch. A run that
// tried no show's listing had nothing to ask and is not attempted.
func (t *stationRunTally) fetchRunCompleted(imp *contracts.RadioImportResult) bool {
	if imp == nil || imp.ShowFetchesAttempted == 0 {
		return false
	}
	t.attempted++
	t.showFetchesAttempted += imp.ShowFetchesAttempted
	t.showFetchesSucceeded += imp.ShowFetchesSucceeded
	if !noSuccessfulShowFetch(imp) {
		return false
	}
	t.failed++
	t.noShowFetch++
	return true
}

// discoverRunCompleted records a discover run that returned without error and
// reports whether its roster request failed.
func (t *stationRunTally) discoverRunCompleted(disc *contracts.RadioDiscoverResult) bool {
	t.attempted++
	if disc == nil || !disc.RosterFailed {
		return false
	}
	t.failed++
	t.rosterFailed++
	return true
}

// failure is the sweep's failure by sweepFailure's rule, its text carrying the
// counts by cause and the last run error's providerErrorSummary.
func (t *stationRunTally) failure(items string) error {
	var parts []string
	if t.runErrors > 0 {
		parts = append(parts, fmt.Sprintf("%d with a run error", t.runErrors))
	}
	if t.noShowFetch > 0 {
		parts = append(parts, fmt.Sprintf("%d with no successful show fetch", t.noShowFetch))
	}
	if t.rosterFailed > 0 {
		parts = append(parts, fmt.Sprintf("%d with a failed roster request", t.rosterFailed))
	}
	if t.showFetchesAttempted > 0 {
		parts = append(parts, fmt.Sprintf("show fetches %d of %d succeeded",
			t.showFetchesSucceeded, t.showFetchesAttempted))
	}
	if t.lastErr != nil {
		parts = append(parts, lastErrorDetail(t.lastErr))
	}
	return sweepFailure(items, t.attempted, t.failed, strings.Join(parts, "; "))
}

// runFetchLoop runs the periodic station fetch cycle. Runs once on startup.
func (s *RadioFetchService) runFetchLoop(ctx context.Context) {
	defer s.wg.Done()
	shared.RunScheduledLoop(ctx, shared.LoopConfig{
		Name:      "radio_fetch",
		Interval:  s.fetchInterval,
		StopCh:    s.stopCh,
		RunAtBoot: true,
	}, func(cycleCtx context.Context) {
		s.reportRadioCycle(cycleCtx, "radio fetch", s.runFetchCycle())
	})
}

// runBackfillLoop runs the periodic post-air playlist backfill sweep (PSY-1154).
// No boot cycle: unlike fetch/discover there is no "see output now" payoff in firing
// it at boot, and skipping it avoids piling a third sweep onto the fetch+discover
// co-fire (which both do run at boot).
func (s *RadioFetchService) runBackfillLoop(ctx context.Context) {
	defer s.wg.Done()
	shared.RunScheduledLoop(ctx, shared.LoopConfig{
		Name:     "radio_backfill",
		Interval: s.backfillInterval,
		StopCh:   s.stopCh,
	}, func(cycleCtx context.Context) {
		s.reportRadioCycle(cycleCtx, "radio backfill", s.runBackfillCycle())
	})
}

// runJanitorLoop runs the nightly janitor/reconcile cycle (PSY-1155).
// No boot cycle: it's a maintenance sweep with no urgency at boot, and the lifecycle
// + play_count reconciles + the straggler backfill are heavier than a normal cycle —
// skipping the boot fire avoids piling them onto the fetch+discover co-fire. Admins
// can force a run via RunJanitorCycleNow.
//
// This loop is the reason the durable run-state row exists at all. Every table
// the janitor writes is also written by the 6h fetch loop, so "has the janitor ever
// run?" was unanswerable even in retrospect. background_service_runs is
// now the janitor-exclusive artifact that answers it.
func (s *RadioFetchService) runJanitorLoop(ctx context.Context) {
	defer s.wg.Done()
	shared.RunScheduledLoop(ctx, shared.LoopConfig{
		Name:     "radio_janitor",
		Interval: s.janitorInterval,
		StopCh:   s.stopCh,
	}, func(cycleCtx context.Context) {
		s.reportRadioCycle(cycleCtx, "radio janitor", s.runJanitorCycle())
	})
}

// runScheduleLoop runs the periodic WFMU schedule scrape (PSY-1159).
// RunAtBoot: the schedule is the air-time source for episode windowing, so a fresh
// deploy should populate it without waiting a full (weekly) interval — and it's a
// single cheap GET of one page, not a per-station sweep.
func (s *RadioFetchService) runScheduleLoop(ctx context.Context) {
	defer s.wg.Done()
	shared.RunScheduledLoop(ctx, shared.LoopConfig{
		Name:      "radio_schedule",
		Interval:  s.scheduleInterval,
		StopCh:    s.stopCh,
		RunAtBoot: true,
	}, func(cycleCtx context.Context) {
		s.reportRadioCycle(cycleCtx, "radio schedule", s.runScheduleCycle())
	})
}

// runScheduleCycle scrapes wfmu.org/table and writes the parsed recurring slots onto the
// WFMU 91.1 shows (matched by external_id). WFMU-only: the /table grid is the 91.1
// schedule. Any failure ends the cycle and fails it: the scrape is one job with no
// per-item record. Rows: show schedules written.
func (s *RadioFetchService) runScheduleCycle() radioCycleResult {
	start := time.Now()
	provider, err := s.radioService.getProvider(catalogm.PlaylistSourceWFMU)
	if err != nil {
		return radioCycleResult{err: fmt.Errorf("get WFMU provider: %w", err)}
	}
	defer closeProvider(provider)

	sd, ok := provider.(scheduleDiscoverer)
	if !ok {
		return radioCycleResult{err: errors.New("WFMU provider does not support schedule discovery")}
	}
	entries, skipped, err := sd.DiscoverSchedule()
	if err != nil {
		return radioCycleResult{err: fmt.Errorf("scrape: %w", err)}
	}
	matched, unmatched, cleared, err := s.radioService.ApplyWFMUSchedule(entries)
	if err != nil {
		return radioCycleResult{err: fmt.Errorf("apply: %w", err)}
	}
	s.logger.Info("radio schedule cycle complete",
		"shows_parsed", len(entries),
		"cells_skipped", skipped,
		"schedules_written", matched,
		"unmatched_codes", unmatched,
		"schedules_cleared", cleared,
		"duration", time.Since(start),
	)
	return radioCycleResult{rows: matched}
}

// runSlotFetchLoop runs the schedule-aware slot fetch (PSY-1333).
// No boot cycle: the boot co-fire already runs a FULL station sweep,
// which supersedes anything a slot tick would fetch; the first tick one
// interval later starts the steady state (its cold-start lookback covers the
// boot window).
func (s *RadioFetchService) runSlotFetchLoop(ctx context.Context) {
	defer s.wg.Done()
	shared.RunScheduledLoop(ctx, shared.LoopConfig{
		Name:     "radio_slot_fetch",
		Interval: s.slotFetchInterval,
		StopCh:   s.stopCh,
	}, func(cycleCtx context.Context) {
		s.reportRadioCycle(cycleCtx, "radio slot fetch", s.runSlotFetchCycle())
	})
}

// runSlotFetchCycle fires a single-show scoped fetch for every show whose
// stored schedule had a slot start or end inside (lastTick, now] — the
// PSY-1333 freshness fix: the row for a show appears within ~one interval of
// its scheduled airing instead of waiting out the 6h station sweep. Each
// scoped run routes through RunStationSync (per-station lock, breaker,
// run row with show_id) with Trigger=Scheduled; a lock-contended or
// breaker-skipped show is simply logged — the interval sweep remains the
// backstop for anything a tick misses. The window edge advances to `now`
// unconditionally: a failed scoped fetch must not be re-fired every tick
// (its next boundary, the post-air backfill sweep, and the station sweep
// all still cover it). Known debt: the admin sync-run feed has no filter
// for the scoped rows this writes (PSY-1343).
//
// The cycle fails when either work-list query fails (a database error with no
// other record), or when at least one scoped fetch was attempted and every
// attempted one failed (stationRunTally): a scoped run fails when it returns an
// error or when its show fetch failed. Breaker-open and lock-held shows, and a
// scoped run that tried no show fetch, are not attempted; a cancelled scoped
// run is attempted and not failed. The airing
// ingest reports no error and stays log-only. Rows: shows fetched.
func (s *RadioFetchService) runSlotFetchCycle() radioCycleResult {
	now := time.Now()
	from := s.lastSlotFetchAt
	if from.IsZero() {
		// Cold start (fresh boot): look back two intervals so a quick restart
		// doesn't drop a boundary that crossed mid-deploy. Anything older is the
		// station sweep's job — an unbounded lookback would re-fetch every show
		// that aired since the last shutdown.
		from = now.Add(-2 * s.slotFetchInterval)
	}
	s.lastSlotFetchAt = now

	// PSY-1509: ingest the provider airing feeds FIRST, so a KEXP/NTS broadcast's
	// windowed episode row exists before the live-refresh work list below is built —
	// a row created here is scoped-fetched on this same tick. That bounds
	// row-creation latency to ~one slot-fetch interval (default 10 min) of the
	// broadcast's start. Neutral by construction (no sync-run rows; see
	// radio_airing_ingest.go) and never fatal to the tick.
	if airing := s.radioService.IngestCurrentAirings(now); airing.RowsCreated > 0 || airing.WindowsHealed > 0 {
		s.logger.Info("radio airing ingestion complete",
			"stations_polled", airing.StationsPolled,
			"rows_created", airing.RowsCreated,
			"windows_healed", airing.WindowsHealed)
	}
	// The airing ingest above makes its own provider requests; on shutdown the
	// cycle stops after it rather than building the work list.
	select {
	case <-s.stopCh:
		return radioCycleResult{}
	default:
	}

	// The two work lists are independent (boundary-due shows and live-incomplete shows),
	// so a failure in one must not starve the other: each failure is kept for the
	// cycle's outcome, and the cycle proceeds with whatever it did get. `due` starts
	// empty and both merge into it.
	var listErrs []error
	due := make(map[uint][]uint)
	if boundary, err := s.radioService.ShowsWithSlotBoundariesIn(from, now); err != nil {
		listErrs = append(listErrs, fmt.Errorf("listing boundary-due shows: %w", err))
	} else {
		mergeShowWorkLists(due, boundary)
	}
	// PSY-1370: also refresh shows airing RIGHT NOW with an incomplete playlist, so an
	// on-air show's tracks grow every tick — not only at the slot boundary. Deduped into
	// the same per-show scoped-fetch work list, so a show that is both at a boundary and
	// live this tick is fetched once.
	if live, err := s.radioService.ShowsWithLiveIncompleteEpisodes(now); err != nil {
		listErrs = append(listErrs, fmt.Errorf("listing live incomplete shows: %w", err))
	} else {
		mergeShowWorkLists(due, live)
	}
	if len(due) == 0 {
		return radioCycleResult{err: errors.Join(listErrs...)}
	}

	// On shutdown the cycle opens no further scoped run, and the in-flight run is
	// cancelled by its watcher (runStationSyncWithShutdownCancel), which stops the
	// fetch at its next episode.
	var fetched, skipped, failed, cancelled int
	var tally stationRunTally
	abandoned := false
slotLoop:
	for stationID, showIDs := range due {
		for _, showID := range showIDs {
			select {
			case <-s.stopCh:
				abandoned = true
				break slotLoop
			default:
			}

			id := showID
			res, err := s.runStationSyncWithShutdownCancel(stationID, RunStationSyncOpts{
				Mode:    catalogm.RadioSyncRunTypeFetch,
				Trigger: catalogm.RadioSyncRunTriggerScheduled,
				ShowID:  &id,
			})
			switch {
			case res != nil && res.Status == catalogm.RadioSyncRunStatusCancelled:
				cancelled++
				tally.runCancelled()
			case err != nil:
				failed++
				tally.runFailed(err)
				s.logger.Warn("radio slot fetch: scoped fetch failed",
					"station_id", stationID, "show_id", showID, "error", err)
			case res.LockContended || res.Skipped:
				skipped++
			case tally.fetchRunCompleted(res.Import):
				failed++
			default:
				fetched++
			}
		}
	}
	s.logger.Info("radio slot fetch cycle complete",
		"window_start", from.UTC().Format(time.RFC3339),
		"shows_fetched", fetched, "shows_skipped", skipped, "shows_failed", failed,
		"shows_cancelled", cancelled, "abandoned_on_shutdown", abandoned,
		"duration", time.Since(now))

	errs := listErrs
	if err := tally.failure("scoped show fetch"); err != nil {
		errs = append(errs, err)
	}
	return radioCycleResult{rows: fetched, err: errors.Join(errs...)}
}

// mergeShowWorkLists folds src into dst (both stationID → showIDs), appending only
// showIDs not already present for that station so a show reachable via two work lists
// (a slot boundary AND a live episode this tick) is fetched exactly once. Mutates dst.
func mergeShowWorkLists(dst, src map[uint][]uint) {
	for stationID, showIDs := range src {
		seen := make(map[uint]bool, len(dst[stationID]))
		for _, id := range dst[stationID] {
			seen[id] = true
		}
		for _, id := range showIDs {
			if !seen[id] {
				dst[stationID] = append(dst[stationID], id)
				seen[id] = true
			}
		}
	}
}

// runSubstreamScheduleLoop runs the periodic WFMU sub-stream schedule scrape
// (PSY-1322) on its OWN daily ticker — not the weekly flagship cycle, whose
// fixed weekday would freeze the partial-today exclusion on one day forever.
// RunAtBoot for the same reason the flagship loop uses it: a fresh
// deploy should populate windows without waiting a full interval.
func (s *RadioFetchService) runSubstreamScheduleLoop(ctx context.Context) {
	defer s.wg.Done()
	shared.RunScheduledLoop(ctx, shared.LoopConfig{
		Name:      "radio_substream_schedule",
		Interval:  s.substreamScheduleInterval,
		StopCh:    s.stopCh,
		RunAtBoot: true,
	}, func(cycleCtx context.Context) {
		s.reportRadioCycle(cycleCtx, "radio substream schedule", s.runSubstreamScheduleCycle())
	})
}

// runSubstreamScheduleCycle scrapes each WFMU sub-stream's rolling-week
// schedule page (PSY-1322). Per-station failures are logged and the loop
// continues — one broken page never blocks the siblings; an unseeded station
// (dev environments) logs quietly, not as an error. Iteration order is fixed
// for deterministic logs.
//
// The cycle fails when the WFMU provider cannot be built, or when at least one
// sub-stream was attempted and every attempted one failed. A page whose scrape
// succeeded for a station not seeded here is not attempted; a page whose scrape
// failed is attempted, seeded or not. Rows: show schedules written across
// sub-streams.
func (s *RadioFetchService) runSubstreamScheduleCycle() radioCycleResult {
	provider, err := s.radioService.getProvider(catalogm.PlaylistSourceWFMU)
	if err != nil {
		return radioCycleResult{err: fmt.Errorf("get WFMU provider: %w", err)}
	}
	defer closeProvider(provider)

	sd, ok := provider.(substreamScheduleDiscoverer)
	if !ok {
		return radioCycleResult{err: errors.New("WFMU provider does not support sub-stream schedule discovery")}
	}
	var written, attempted, failed int
	var lastErr error
	for _, stationSlug := range slices.Sorted(maps.Keys(wfmuSubstreamSchedulePages)) {
		pagePath := wfmuSubstreamSchedulePages[stationSlug]
		start := time.Now()
		matched, unmatched, cleared, skipped, err := s.radioService.applySubstreamScheduleForStation(sd, stationSlug, pagePath)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			s.logger.Info("radio substream schedule: station not seeded, skipped", "station", stationSlug)
			continue
		}
		attempted++
		if err != nil {
			// The scrape runs without a context, so shutdown cannot cancel it
			// and an error here is never a shutdown cancellation.
			failed++
			lastErr = fmt.Errorf("%s: %w", stationSlug, err)
			s.logger.Error("radio substream schedule: station failed", "station", stationSlug, "error", err)
			continue
		}
		written += matched
		s.logger.Info("radio substream schedule cycle complete",
			"station", stationSlug,
			"rows_skipped", skipped,
			"schedules_written", matched,
			"unmatched_codes", unmatched,
			"schedules_cleared", cleared,
			"duration", time.Since(start),
		)
	}
	return radioCycleResult{rows: written, err: sweepFailure("sub-stream schedule scrape", attempted, failed, lastErrorDetail(lastErr))}
}

// runAffinityLoop runs the periodic affinity computation.
// No boot cycle — the first fetch cycle is allowed to complete first. The schedule
// comes from persisted run state, so a redeploy no longer resets it.
func (s *RadioFetchService) runAffinityLoop(ctx context.Context) {
	defer s.wg.Done()
	shared.RunScheduledLoop(ctx, shared.LoopConfig{
		Name:     "radio_affinity",
		Interval: s.affinityInterval,
		StopCh:   s.stopCh,
	}, func(cycleCtx context.Context) {
		s.reportRadioCycle(cycleCtx, "radio affinity", s.runAffinityCycle(cycleCtx))
	})
}

// runReMatchLoop runs the periodic re-matching of unmatched plays.
// No boot cycle — the first fetch cycle is allowed to complete first. On a 7-day
// interval this loop had never run in production at all: no uptime window ever
// came close to 168h. Persisted run state is what makes the cadence reachable.
func (s *RadioFetchService) runReMatchLoop(ctx context.Context) {
	defer s.wg.Done()
	shared.RunScheduledLoop(ctx, shared.LoopConfig{
		Name:     "radio_rematch",
		Interval: s.rematchInterval,
		StopCh:   s.stopCh,
	}, func(cycleCtx context.Context) {
		s.reportRadioCycle(cycleCtx, "radio re-match", s.runReMatchCycle(cycleCtx))
	})
}

// runDiscoverLoop runs the periodic show-discovery cycle. Runs immediately on
// startup so operators see output without waiting a full interval.
func (s *RadioFetchService) runDiscoverLoop(ctx context.Context) {
	defer s.wg.Done()
	shared.RunScheduledLoop(ctx, shared.LoopConfig{
		Name:      "radio_discover",
		Interval:  s.discoverInterval,
		StopCh:    s.stopCh,
		RunAtBoot: true,
	}, func(cycleCtx context.Context) {
		s.reportRadioCycle(cycleCtx, "radio discover", s.runDiscoverCycle())
	})
}

// fetchStationWithRetry calls the run op and retries a TRANSIENT error per the
// two-tier policy (PSY-1142): up to radioRetryMaxAttempts total attempts with
// Full-Jitter backoff (tier 1), each retry gated by the per-client retry budget
// (tier 2). Permanent errors fail immediately; an error that turns permanent on a
// retry stops the loop. The breaker counter is the caller's responsibility (persisted
// by RunStationSync's updateStationHealth); this helper only owns the retry decision
// so the fetch + discover loops can share it. The stopCh-aware sleep unwinds a
// mid-backoff service shutdown promptly.
func (s *RadioFetchService) fetchStationWithRetry(
	stationID uint,
	stationName string,
	op string, // "fetch" or "discover" — for log clarity
	call func() (any, error),
) (any, error) {
	s.budget().noteRequest()

	result, err := call()
	if err == nil {
		return result, nil
	}
	if classifyError(err) != kindTransient {
		return nil, err
	}

	for retry := 1; retry < radioRetryMaxAttempts; retry++ {
		if !s.budget().allowRetry() {
			s.logger.Warn("transient station error; retry shed by per-client budget",
				"station_id", stationID, "station_name", stationName, "op", op, "error", err)
			return nil, err
		}

		delay := s.retryDelay(retry - 1) // retry 1 → exponent 0
		s.logger.Warn("transient station error, retrying after jittered backoff",
			"station_id", stationID, "station_name", stationName, "op", op,
			"retry", retry, "backoff", delay, "error", err)
		select {
		case <-time.After(delay):
		case <-s.stopCh:
			return nil, err // shutdown mid-backoff: surface the original transient error
		}

		result, err = call()
		if err == nil {
			s.logger.Info("station recovered after transient retry",
				"station_id", stationID, "station_name", stationName, "op", op, "retry", retry)
			return result, nil
		}
		if classifyError(err) != kindTransient {
			return nil, err // turned permanent — stop retrying
		}
	}
	// Exhausted attempts; surface the last (still-transient) error so the caller's
	// log reflects the post-retry state.
	return nil, err
}

// retryDelay returns the backoff for the given 0-based retry exponent, using the
// test seam when set, else Full-Jitter.
func (s *RadioFetchService) retryDelay(exp int) time.Duration {
	if s.retryBackoffFn != nil {
		return s.retryBackoffFn(exp)
	}
	return fullJitterBackoff(exp)
}

// fullJitterBackoff returns a random duration in [0, min(cap, base·2^exp)) — AWS
// "Full Jitter", the recommended de-synchronizing backoff. math/rand/v2's global
// source is fine for jitter (no determinism needed).
func fullJitterBackoff(exp int) time.Duration {
	ceiling := radioRetryBackoffCap
	// In practice exp is only 0..1 (radioRetryMaxAttempts=3). The guards keep this
	// safe if a caller ever passes a large exponent: base (5e8 ns) << exp overflows
	// int64 around exp 35 (wrapping to ≤0), and the < 62 rail avoids an out-of-range
	// shift; either way `scaled > 0` carries the real check and ceiling stays at the
	// 30s cap, so rand.Int64N never sees a non-positive bound.
	if exp >= 0 && exp < 62 {
		if scaled := radioRetryBackoffBase << exp; scaled > 0 && scaled < ceiling {
			ceiling = scaled
		}
	}
	return time.Duration(rand.Int64N(int64(ceiling)))
}

// budget returns the per-client retry budget, lazily initialized so direct-literal
// test constructions work without wiring it up.
func (s *RadioFetchService) budget() *retryBudget {
	s.budgetOnce.Do(func() {
		if s.retryBudget == nil {
			s.retryBudget = newRetryBudget()
		}
	})
	return s.retryBudget
}

// ───────────────────────────── per-client retry budget (PSY-1142) ─────────────────────────────

// retryBudget caps the transient-retry RATIO (retries / requests) over a rolling
// window — the per-client tier of the Google SRE retry budget. Below minRequests
// requests in the window it is inactive (too little volume to storm). now is
// injectable for deterministic window tests.
type retryBudget struct {
	mu          sync.Mutex
	window      time.Duration
	ratio       float64
	minRequests int
	now         func() time.Time
	events      []budgetEvent
}

// budgetEvent is one request or retry, timestamped for the rolling window.
type budgetEvent struct {
	at    time.Time
	retry bool // false = an original request, true = a retry
}

func newRetryBudget() *retryBudget {
	return &retryBudget{
		window:      radioRetryBudgetWindow,
		ratio:       radioRetryBudgetRatio,
		minRequests: radioRetryBudgetMinReqs,
		now:         time.Now,
	}
}

// noteRequest records one original (non-retry) request. It is called per
// fetchStationWithRetry invocation, before the op runs — so a no-op run (breaker-open
// Skipped / LockContended, no provider hit) is still counted. That inflates the ratio
// denominator slightly, which only makes the budget MORE lenient (errs toward allowing
// retries, never over-shedding); keeping the helper op-agnostic is worth that.
func (b *retryBudget) noteRequest() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prune()
	b.events = append(b.events, budgetEvent{at: b.now()})
}

// allowRetry reports whether a retry is within budget; when it returns true it also
// records the retry (so the ratio reflects retries granted). Below minRequests the
// budget is inactive — the per-request attempt cap is then the only limit.
func (b *retryBudget) allowRetry() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prune()
	var requests, retries int
	for _, e := range b.events {
		if e.retry {
			retries++
		} else {
			requests++
		}
	}
	if requests >= b.minRequests && float64(retries) >= b.ratio*float64(requests) {
		return false
	}
	b.events = append(b.events, budgetEvent{at: b.now(), retry: true})
	return true
}

// prune drops events older than the window, compacting in place so the backing array
// stays bounded to one window's events (the loops are low-rate).
func (b *retryBudget) prune() {
	cutoff := b.now().Add(-b.window)
	live := b.events[:0]
	for _, e := range b.events {
		if !e.at.Before(cutoff) {
			live = append(live, e)
		}
	}
	b.events = live
}

// runFetchCycle fetches new episodes from all active stations sequentially.
//
// The cycle fails when the station list cannot be read, or when at least one
// station was attempted and every attempted station failed (stationRunTally): a
// station run fails when it returns an error, or when it tried at least one
// show's episode listing and none succeeded. A show fetch that found no new
// episodes succeeded. Breaker-open and lock-held stations, and a run that
// returned without error having tried no show, are not attempted; a cancelled
// station run is attempted and not failed, and a sweep
// that stops on shutdown reports no error (reportRadioCycle). Rows: episodes
// imported by stations that completed.
func (s *RadioFetchService) runFetchCycle() radioCycleResult {
	cycleStart := time.Now()
	s.logger.Info("starting radio fetch cycle")

	stations, err := s.radioService.GetActiveStationsWithPlaylistSource()
	if err != nil {
		return radioCycleResult{err: fmt.Errorf("list active stations: %w", err)}
	}

	if len(stations) == 0 {
		s.logger.Info("no active stations with playlist source found")
		return radioCycleResult{}
	}

	var (
		totalProcessed int
		totalEpisodes  int
		totalPlays     int
		totalMatched   int
		totalFailed    int
		totalTransient int
		totalSkipped   int // breaker-open or lock-contended no-ops (no fetch happened)
		totalCancelled int // runs cancelled part way (shutdown or an operator's cancel)
		abandoned      bool
		tally          stationRunTally
	)

	// Process stations sequentially to respect per-provider rate limits. The
	// breaker is no longer pre-checked here (PSY-1140): RunStationSync consults the
	// persistent breaker itself and returns Skipped for an open station (writing a
	// skipped run row — better observability than the old silent in-memory skip).
	//
	// On shutdown the sweep opens no run for a further station, and the in-flight
	// station's run is cancelled by its watcher (runStationSyncWithShutdownCancel),
	// which stops the fetch at its next show or episode. The scheduler records the
	// cycle as interrupted, releasing the job's claim, only when the loop's context
	// is cancelled by the time the cycle returns; the server's shutdown cancels
	// every service's context before it calls any Stop.
fetchLoop:
	for _, station := range stations {
		select {
		case <-s.stopCh:
			abandoned = true
			break fetchLoop
		default:
		}

		totalProcessed++
		s.logger.Info("fetching station",
			"station_id", station.ID,
			"station_name", station.Name,
		)

		// Route through the unified orchestrator (PSY-1134): the run is recorded in
		// radio_sync_runs, and as of PSY-1140 RunStationSync OWNS the persistent
		// breaker end-to-end (reads the gate, writes the outcome via
		// updateStationHealth) — it is now the sole, authoritative breaker. The
		// returned hard error still feeds the two-tier transient retry below
		// (fetchStationWithRetry: Full-Jitter backoff + retry budget, PSY-1142).
		// A cancelled run is final: its error is recorded on the run row and is not
		// retried, so a cancel never leads to a fresh run for the same station.
		raw, err := s.fetchStationWithRetry(station.ID, station.Name, "fetch",
			func() (any, error) {
				res, err := s.runStationSyncWithShutdownCancel(station.ID, RunStationSyncOpts{
					Mode:    catalogm.RadioSyncRunTypeFetch,
					Trigger: catalogm.RadioSyncRunTriggerScheduled,
				})
				if res != nil && res.Status == catalogm.RadioSyncRunStatusCancelled {
					return res, nil
				}
				return res, err
			},
		)
		if err != nil {
			totalFailed++
			tally.runFailed(err)
			// The persistent breaker counter is owned by RunStationSync's
			// updateStationHealth; here we classify only to label the log + tally
			// post-retry transients (the count drives no breaker decision now).
			kind := classifyError(err)
			if kind == kindTransient {
				totalTransient++
			}
			s.logger.Error("station fetch failed",
				"station_id", station.ID,
				"station_name", station.Name,
				"error_kind", errorKindName(kind),
				"error", err,
			)
			continue
		}

		result := raw.(*RunStationSyncResult)
		// A no-op run — the per-station lock was held by another in-flight sync, or
		// the persistent breaker is open (a skipped run row was written) — produced
		// no Import payload, so skip the result handling below. The persistent
		// breaker counter is reset by RunStationSync's own success path, not here.
		if result.LockContended || result.Skipped {
			totalSkipped++
			reason := "breaker_open"
			if result.LockContended {
				reason = "sync_already_running"
			}
			s.logger.Info("station fetch skipped",
				"station_id", station.ID, "station_name", station.Name, "reason", reason)
			continue
		}
		// A cancelled run (shutdown, or an operator's cancel) stopped part way, so
		// its partial import is not counted as a completed station. Whether the
		// sweep goes on is decided by the stop check at the top of the loop.
		if result.Status == catalogm.RadioSyncRunStatusCancelled {
			totalCancelled++
			tally.runCancelled()
			s.logger.Info("station fetch cancelled",
				"station_id", station.ID, "station_name", station.Name, "run_id", result.RunID)
			continue
		}

		if tally.fetchRunCompleted(result.Import) {
			s.logger.Warn("station fetch had no successful show fetch",
				"station_id", station.ID, "station_name", station.Name, "run_id", result.RunID,
				"show_fetches_attempted", result.Import.ShowFetchesAttempted)
		}
		if imp := result.Import; imp != nil {
			totalEpisodes += imp.EpisodesImported
			totalPlays += imp.PlaysImported
			totalMatched += imp.PlaysMatched

			s.logger.Info("station fetch complete",
				"station_id", station.ID,
				"station_name", station.Name,
				"run_id", result.RunID,
				"episodes_imported", imp.EpisodesImported,
				"plays_imported", imp.PlaysImported,
				"plays_matched", imp.PlaysMatched,
			)

			if len(imp.Errors) > 0 {
				s.logger.Warn("station fetch had errors",
					"station_id", station.ID,
					"station_name", station.Name,
					"error_count", len(imp.Errors),
				)
			}
		}
	}

	cycleDuration := time.Since(cycleStart)
	s.logger.Info("radio fetch cycle complete",
		"stations_processed", totalProcessed,
		// PSY-1140: stations the breaker skipped (or that another run held the lock
		// for) — counted in stations_processed but did NOT fetch. Each also wrote a
		// skipped run row.
		"stations_skipped", totalSkipped,
		"episodes_imported", totalEpisodes,
		"plays_imported", totalPlays,
		"plays_matched", totalMatched,
		"failures", totalFailed,
		// PSY-887: counts stations whose error STILL classified as transient
		// after the in-cycle retry — NOT total retries fired. A station that
		// recovered on retry is not counted (success path resets the counter).
		"transient_failures_after_retry", totalTransient,
		"stations_cancelled", totalCancelled,
		"abandoned_on_shutdown", abandoned,
		"duration", cycleDuration,
	)

	return radioCycleResult{
		rows: totalEpisodes,
		err:  tally.failure("station fetch"),
	}
}

// errorKindName returns a stable log key for an errorKind classification.
func errorKindName(k errorKind) string {
	if k == kindTransient {
		return "transient"
	}
	return "permanent"
}

// runAffinityCycle computes the artist affinity table and syncs to artist relationships.
//
// ctx bounds the steps that can run long enough to outlive a deploy — today
// that is the overview snapshot's layout subprocess, which must be killed on
// shutdown rather than left holding the container open.
//
// Any step's error fails the cycle, and the error names each failed step. The
// affinity computation and the relationship sync end the cycle on failure; the
// cycle goes on past a failed backbone, community or overview step, and past a
// sync whose links were written but whose radio sources were not. Rows:
// artist relationship rows the sync created, updated or deleted.
func (s *RadioFetchService) runAffinityCycle(ctx context.Context) radioCycleResult {
	start := time.Now()
	s.logger.Info("starting affinity computation")

	if err := s.radioService.ComputeAffinity(); err != nil {
		return radioCycleResult{err: fmt.Errorf("affinity computation: %w", err)}
	}

	s.logger.Info("affinity computation complete", "duration", time.Since(start))

	var stepErrs []error

	// PSY-1261: compute the disparity-filter backbone significance over the freshly-recomputed
	// graph and store it on radio_artist_affinity. Non-fatal — the backbone is additive metadata
	// (no endpoint reads it yet), so a failure here must not block the relationship sync below.
	if err := s.radioService.ComputeBackboneSignificance(); err != nil {
		stepErrs = append(stepErrs, fmt.Errorf("backbone significance: %w", err))
	}

	// Sync affinity data to artist_relationships as radio_cooccurrence type
	syncStart := time.Now()
	s.logger.Info("starting affinity-to-relationship sync")

	syncResult, err := s.radioService.SyncAffinityToRelationships()
	if err != nil {
		stepErrs = append(stepErrs, fmt.Errorf("affinity-to-relationship sync: %w", err))
		return radioCycleResult{err: errors.Join(stepErrs...)}
	}

	s.logger.Info("affinity-to-relationship sync complete",
		"created", syncResult.Created,
		"updated", syncResult.Updated,
		"deleted", syncResult.Deleted,
		"failed", syncResult.Failed,
		"duration", time.Since(syncStart),
	)
	if syncResult.SourcesErr != nil {
		stepErrs = append(stepErrs, fmt.Errorf("affinity-to-relationship sync: %w", syncResult.SourcesErr))
	}

	// PSY-1262: rebuild the Leiden community partition over the freshly-synced
	// relationship graph. Non-fatal like the backbone step — on failure the
	// previous partition stays live (the swap is transactional).
	if _, err := s.radioService.ComputeArtistCommunities(); err != nil {
		stepErrs = append(stepErrs, fmt.Errorf("artist communities: %w", err))
	}

	if err := s.runGraphOverviewSnapshot(ctx); err != nil {
		stepErrs = append(stepErrs, fmt.Errorf("graph overview snapshot: %w", err))
	}

	return radioCycleResult{
		rows: syncResult.Created + syncResult.Updated + syncResult.Deleted,
		err:  errors.Join(stepErrs...),
	}
}

// runGraphOverviewSnapshot rebuilds the precomputed overview map.
//
// It runs LAST in the cycle and strictly AFTER the community partition, because
// the map's regions are that partition's communities — building the map first
// would colour tonight's geometry with last night's colouring.
//
// NON-FATAL to the cycle's control flow, like every other derived step in this
// cycle. The snapshot table is append-only, so a failure anywhere leaves the
// previous map live and served; there is no partial state to clean up and
// nothing downstream to abort for. The error is returned for the cycle's outcome.
func (s *RadioFetchService) runGraphOverviewSnapshot(ctx context.Context) error {
	// The layout runs in a child process, and a shutdown must take it down with
	// us rather than orphan it. RunScheduledLoop's context already carries the
	// service context, but the immediate-trigger entrypoint passes a background
	// one, so stopCh is wired in here for both paths — the same shape
	// runReMatchCycle uses.
	cycleCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if s.stopCh != nil {
		go func() {
			select {
			case <-s.stopCh:
				cancel()
			case <-cycleCtx.Done():
			}
		}()
	}

	// ComputeGraphOverviewSnapshot logs the full result on success, so only the
	// error is passed on.
	_, err := s.radioService.ComputeGraphOverviewSnapshot(cycleCtx)
	return err
}

// runReMatchCycle re-matches unmatched plays against current artists.
//
// The cycle fails when the re-match returns an error other than its context
// ending; a sweep abandoned on cancellation reports no error. Rows: plays
// matched, which reads 0 when the re-match fails with no result.
func (s *RadioFetchService) runReMatchCycle(ctx context.Context) radioCycleResult {
	start := time.Now()
	s.logger.Info("starting re-match of unmatched plays")

	cycleCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if s.stopCh != nil {
		go func() {
			select {
			case <-s.stopCh:
				cancel()
			case <-cycleCtx.Done():
			}
		}()
	}

	result, err := s.radioService.ReMatchUnmatchedChunked(cycleCtx, defaultReMatchNamePageSize, UnmatchedArtistNameFilter{}, 0)
	if err != nil {
		var matched int
		if result != nil {
			matched = result.Matched
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			var namesProcessed int
			if result != nil {
				namesProcessed = result.NamesProcessed
			}
			s.logger.Info("re-match abandoned on shutdown",
				"names_processed", namesProcessed,
				"matched", matched,
				"duration", time.Since(start),
			)
			return radioCycleResult{rows: matched}
		}
		return radioCycleResult{rows: matched, err: err}
	}

	s.logger.Info("re-match complete",
		"names_processed", result.NamesProcessed,
		"total", result.Total,
		"matched", result.Matched,
		"unmatched", result.Unmatched,
		"duration", time.Since(start),
	)
	return radioCycleResult{rows: result.Matched}
}

// runDiscoverCycle calls DiscoverStationShows for every active station with a
// playlist source. The cycle is idempotent — existing shows are no-ops; only
// brand-new rows fire the per-station Discord notification.
//
// The cycle fails when the station list cannot be read, or when at least one
// station was attempted and every attempted station failed (stationRunTally): a
// station run fails when it returns an error or when its roster request
// failed. Breaker-open and lock-held stations are not attempted; a cancelled
// station run is attempted and not failed, whether or not it also returned an
// error. Rows: roster shows discovered, a cancelled run's partial count
// included.
func (s *RadioFetchService) runDiscoverCycle() radioCycleResult {
	cycleStart := time.Now()
	s.logger.Info("starting radio discover cycle")

	stations, err := s.radioService.GetActiveStationsWithPlaylistSource()
	if err != nil {
		return radioCycleResult{err: fmt.Errorf("list active stations: %w", err)}
	}

	if len(stations) == 0 {
		s.logger.Info("no active stations with playlist source found for discover")
		return radioCycleResult{}
	}

	var (
		totalProcessed  int
		totalDiscovered int
		totalNew        int
		totalCreated    int // shows materialized via create-on-first (PSY-1153)
		totalFailed     int
		totalTransient  int
		totalSkipped    int // breaker-open or lock-contended no-ops (no discover happened)
		tally           stationRunTally
	)

discoverLoop:
	for _, station := range stations {
		// Bail between stations on shutdown. PSY-1153 made each discover heavy (inline
		// create-on-first import under the per-station lock), so — like runBackfillSweep —
		// the cycle must stop promptly rather than open a fresh per-station run for every
		// remaining station; the in-flight station's run is cancelled by its watcher.
		// (Labeled break: a bare `break` in a select exits only the select.)
		select {
		case <-s.stopCh:
			s.logger.Info("radio discover cycle: abandoned on shutdown", "processed", totalProcessed)
			break discoverLoop
		default:
		}

		// Breaker pre-check removed (PSY-1140) — RunStationSync handles the
		// persistent breaker and returns Skipped for an open station, same as
		// runFetchCycle.
		totalProcessed++
		s.logger.Info("discovering shows for station",
			"station_id", station.ID,
			"station_name", station.Name,
		)

		// Route through the unified orchestrator (PSY-1134). PSY-1153: the discover run
		// now ALSO create-on-first-imports newly-discovered aired shows (executeSyncMode),
		// so it carries the create window (autoBackfillDays = how far back to look for a
		// new show's first episode, i.e. the history it arrives with) and gets shutdown
		// cancellation so Stop() doesn't block on a long create-on-first import. Still
		// wrapped in the transient-retry helper like the other paths.
		until := time.Now()
		since := until.AddDate(0, 0, -s.autoBackfillDays)
		// lastRun is the last attempt's result, kept so the tally sees a
		// cancelled run that also returned an error.
		var lastRun *RunStationSyncResult
		raw, err := s.fetchStationWithRetry(station.ID, station.Name, "discover",
			func() (any, error) {
				res, err := s.runStationSyncWithShutdownCancel(station.ID, RunStationSyncOpts{
					Mode:        catalogm.RadioSyncRunTypeDiscover,
					Trigger:     catalogm.RadioSyncRunTriggerScheduled,
					WindowStart: &since,
					WindowEnd:   &until,
				})
				lastRun = res
				return res, err
			},
		)
		if err != nil {
			totalFailed++
			if lastRun != nil && lastRun.Status == catalogm.RadioSyncRunStatusCancelled {
				tally.runCancelled()
			} else {
				tally.runFailed(err)
			}
			kind := classifyError(err) // log label + transient tally only (see runFetchCycle)
			if kind == kindTransient {
				totalTransient++
			}
			s.logger.Error("station discover failed",
				"station_id", station.ID,
				"station_name", station.Name,
				"error_kind", errorKindName(kind),
				"error", err,
			)
			continue
		}

		result := raw.(*RunStationSyncResult)
		// See runFetchCycle: a no-op (lock contended or breaker open) carries no
		// Discover payload, so skip the result handling below.
		if result.LockContended || result.Skipped {
			totalSkipped++
			reason := "breaker_open"
			if result.LockContended {
				reason = "sync_already_running"
			}
			s.logger.Info("station discover skipped",
				"station_id", station.ID, "station_name", station.Name, "reason", reason)
			continue
		}
		disc := result.Discover
		switch {
		case result.Status == catalogm.RadioSyncRunStatusCancelled:
			tally.runCancelled()
		case tally.discoverRunCompleted(disc):
			s.logger.Warn("station discover roster request failed",
				"station_id", station.ID, "station_name", station.Name, "run_id", result.RunID)
		}
		if disc == nil {
			continue
		}

		totalDiscovered += disc.ShowsDiscovered
		totalNew += disc.ShowsNew
		totalCreated += len(disc.CreatedShowNames)

		s.logger.Info("station discover complete",
			"station_id", station.ID,
			"station_name", station.Name,
			"run_id", result.RunID,
			"shows_discovered", disc.ShowsDiscovered,
			"shows_new", disc.ShowsNew, // roster candidates (not yet persisted)
			"shows_created", len(disc.CreatedShowNames), // create-on-first materialized
			"error_count", len(disc.Errors),
		)

		// PSY-1153: create-on-first ran inside the discover run above, so a row exists
		// only for shows that actually aired in the window. Notify on those real
		// creations (replaces the old fire-before-a-row-exists discover ping).
		if len(disc.CreatedShowNames) > 0 && s.discordService != nil {
			s.discordService.NotifyNewRadioShows(station.Name, disc.CreatedShowNames)
		}
	}

	s.logger.Info("radio discover cycle complete",
		"stations_processed", totalProcessed,
		"stations_skipped", totalSkipped, // breaker/lock no-ops, counted in processed (PSY-1140)
		"shows_discovered", totalDiscovered,
		"shows_new", totalNew,
		"shows_created", totalCreated, // create-on-first materialized (PSY-1153)
		"failures", totalFailed,
		// PSY-887: same semantics as runFetchCycle — see fetch-cycle log note.
		"transient_failures_after_retry", totalTransient,
		"duration", time.Since(cycleStart),
	)

	return radioCycleResult{
		rows: totalDiscovered,
		err:  tally.failure("station discover"),
	}
}

// runStationSyncWithShutdownCancel runs RunStationSync with a watcher that cancels the
// run on service shutdown (s.stopCh) so Stop() never blocks on a long import. The
// watcher learns the run id via OnRunOpened and flips the run to cancelled on stopCh;
// the executor's cancel checks (isSyncRunCancelled) then unwind it within ~one episode/
// show. A caller-supplied OnRunOpened is chained. The watcher is fully joined before
// returning, so no DB-touching goroutine outlives the WaitGroup barrier in Stop().
// Every scheduled station sync goes through it: the fetch sweep, the slot fetch, the
// discover run and the auto-backfill.
func (s *RadioFetchService) runStationSyncWithShutdownCancel(stationID uint, opts RunStationSyncOpts) (*RunStationSyncResult, error) {
	runIDCh := make(chan uint, 1)
	done := make(chan struct{})
	watcherExited := make(chan struct{})
	shared.GoSafe(context.Background(), "radio_sync_shutdown_cancel", func() {
		defer close(watcherExited)
		select {
		case runID := <-runIDCh:
			select {
			case <-s.stopCh:
				_ = s.radioService.CancelSyncRun(runID)
			case <-done:
			}
		case <-done:
		}
	})

	callerOnOpen := opts.OnRunOpened
	opts.OnRunOpened = func(id uint) {
		runIDCh <- id
		if callerOnOpen != nil {
			callerOnOpen(id)
		}
	}

	res, err := s.radioService.RunStationSync(context.Background(), stationID, opts)
	close(done)
	<-watcherExited
	return res, err
}

// runAutoBackfillShow runs one show's auto-backfill (RunStationSync backfill) with
// shutdown cancellation. Returns the run result, or nil on a pre-open failure (logged),
// with RunStationSync's error.
func (s *RadioFetchService) runAutoBackfillShow(stationID, showID uint, since, until time.Time) (*RunStationSyncResult, error) {
	res, err := s.runStationSyncWithShutdownCancel(stationID, RunStationSyncOpts{
		Mode:        catalogm.RadioSyncRunTypeBackfill,
		Trigger:     catalogm.RadioSyncRunTriggerAutoBackfill,
		ShowID:      &showID,
		WindowStart: &since,
		WindowEnd:   &until,
	})
	if res == nil {
		s.logger.Warn("auto_backfill_open_failed", "show_id", showID, "error", err)
		return nil, err
	}
	if err != nil && res.Status == catalogm.RadioSyncRunStatusFailed {
		s.logger.Warn("auto_backfill_show_failed", "show_id", showID, "error", err)
	}
	return res, err
}

// runBackfillCycle is the post-air playlist backfill sweep (PSY-1154). It finds shows
// with aired episodes whose playlist is still incomplete (within the lookback window),
// then re-fetches each show's playlists through RunStationSync(backfill) — reusing
// runAutoBackfillShow, so each sweep is traced in radio_sync_runs and honors the
// per-station lock, persistent breaker, and shutdown cancellation. Shows are processed
// SEQUENTIALLY so a roster burst stays within the per-provider 1-req/sec rate limit, and
// the loop bails between shows on shutdown.
//
// The cycle fails by the sweep's rule (backfillSweepResult.failure). Rows: episodes
// imported.
func (s *RadioFetchService) runBackfillCycle() radioCycleResult {
	cycleStart := time.Now()
	lookback := time.Duration(s.backfillLookbackDays) * 24 * time.Hour
	r := s.runBackfillSweep(lookback)
	s.logger.Info("radio backfill cycle complete",
		"lookback_days", s.backfillLookbackDays,
		"shows_processed", r.processed,
		"shows_completed", r.completed,
		"shows_skipped", r.skipped,
		"shows_skipped_retired", r.retired,
		"shows_failed", r.failed,
		"episodes_imported", r.episodes,
		"plays_matched", r.plays,
		"duration", time.Since(cycleStart),
	)
	return radioCycleResult{rows: r.episodes, err: r.failure()}
}

// backfillSweepResult tallies one backfill sweep. skipped counts runs to retry next
// cycle (lock held or breaker open); retired counts shows retired after listing;
// failed counts shows whose run returned an error or could not be opened. listErr is the
// candidate listing's error and lastErr the last failed show's error.
type backfillSweepResult struct {
	processed, completed, skipped, retired, failed, episodes, plays int

	listErr error
	lastErr error
}

// failure is the backfill sweep's failure rule: the candidate list cannot be read,
// or at least one show was attempted and every attempted show failed. Retired and
// skipped shows are not attempted; a cancelled show run is attempted and not failed.
func (r backfillSweepResult) failure() error {
	if r.listErr != nil {
		return fmt.Errorf("list backfill candidates: %w", r.listErr)
	}
	return sweepFailure("show backfill", r.processed-r.retired-r.skipped, r.failed, lastErrorDetail(r.lastErr))
}

// runBackfillSweep re-fetches playlists for aired incomplete episodes within lookback,
// per show, through RunStationSync(backfill) (reusing runAutoBackfillShow — traced in
// radio_sync_runs, per-station-lock + breaker + shutdown-cancel honored). Shows are
// processed SEQUENTIALLY to respect the per-provider rate limit, bailing between shows
// on shutdown. Shared by the hourly post-air sweep (PSY-1154) and the nightly janitor's
// wider straggler sweep (PSY-1155), which differ only in `lookback`.
func (s *RadioFetchService) runBackfillSweep(lookback time.Duration) backfillSweepResult {
	var r backfillSweepResult

	candidates, err := s.radioService.ListBackfillCandidates(lookback, time.Now())
	if err != nil {
		r.listErr = err
		return r
	}
	if len(candidates) == 0 {
		return r
	}

	for _, c := range candidates {
		// Stop cleanly between shows on shutdown.
		select {
		case <-s.stopCh:
			s.logger.Info("radio backfill sweep abandoned on shutdown", "processed", r.processed)
			return r
		default:
		}

		r.processed++
		// Re-checked here, before any run opens: the candidates were listed before a
		// sequential, rate-limited sweep, and a show retired since must not be requested.
		// Skipping before RunStationSync keeps the skip off the run log and station health.
		if s.radioService.showIsRetired(c.ShowID) {
			r.retired++
			continue
		}
		res, err := s.runAutoBackfillShow(c.StationID, c.ShowID, c.Since, c.Until)
		if res == nil {
			r.failed++
			r.lastErr = err
			continue // pre-open failure, already logged
		}
		if res.LockContended || res.Skipped {
			r.skipped++
			continue // a scheduled run holds the lock, or the breaker is open — retry next cycle
		}
		if res.Status == catalogm.RadioSyncRunStatusCancelled {
			s.logger.Info("radio backfill sweep abandoned on shutdown", "processed", r.processed)
			return r
		}
		if err != nil {
			r.failed++
			r.lastErr = err
		}
		if imp := res.Import; imp != nil {
			r.completed++
			r.episodes += imp.EpisodesImported
			r.plays += imp.PlaysMatched
		}
	}

	return r
}

// runJanitorCycle is the nightly reconcile. Its steps, in order:
//  1. lifecycle reconcile: active and dormant by grid membership on
//     schedule-authoritative stations, by episode idle elsewhere;
//  2. play_count reconcile: correct denormalized counts against radio_plays;
//  3. sync run retention: delete the radio_sync_runs rows, and with them their
//     radio_sync_run_errors rows, that started more than radioSyncRunRetention
//     before the cycle began, in batches, stopping between batches on shutdown;
//  4. backfill straggler sweep: a wider-lookback pass for aired incomplete
//     episodes the hourly post-air sweep missed;
//  5. fetch-outage escalation: stations whose fetch watermark is stale;
//  6. show fetch-streak escalation: single shows in a consecutive fetch-failure
//     streak on an otherwise healthy station.
//
// The reconciles and retention (1 to 3) run before the slow provider-HTTP sweep
// (4), so a shutdown mid-sweep still leaves them done. The lifecycle reconcile,
// the retention cut-off and both escalations measure from the one time.Now()
// reading the cycle takes at its start.
//
// Any step's error fails the cycle, and the error names each failed step; every step
// still runs. Retention stopped by shutdown is not an error, and the runs it left
// are deleted by a later cycle. The straggler sweep counts as failed by the
// backfill sweep's rule (backfillSweepResult.failure). Rows: database rows the
// cycle changed, which is shows moved between active and dormant, plus episodes
// whose play count was corrected, plus sync runs deleted, plus episodes the
// straggler sweep imported.
func (s *RadioFetchService) runJanitorCycle() radioCycleResult {
	now := time.Now()
	var stepErrs []error

	promoted, demoted, err := s.radioService.ReconcileShowLifecycle(
		time.Duration(s.janitorDormantDays)*24*time.Hour, now)
	if err != nil {
		stepErrs = append(stepErrs, fmt.Errorf("lifecycle reconcile: %w", err))
	}

	pcCorrected, err := s.radioService.ReconcilePlayCounts()
	if err != nil {
		stepErrs = append(stepErrs, fmt.Errorf("play_count reconcile: %w", err))
	}

	runsDeleted, retentionStopped, err := s.radioService.deleteSyncRunsStartedBefore(
		now.Add(-radioSyncRunRetention), radioSyncRunDeleteBatchSize, s.stopCh)
	if err != nil {
		stepErrs = append(stepErrs, fmt.Errorf("sync run retention: %w", err))
	}

	sweep := s.runBackfillSweep(time.Duration(s.janitorBackfillLookbackDays) * 24 * time.Hour)
	if err := sweep.failure(); err != nil {
		stepErrs = append(stepErrs, fmt.Errorf("backfill straggler sweep: %w", err))
	}

	// Escalate stations stuck in a sustained total-fetch outage (PSY-1269). A healthy
	// run advances last_playlist_fetch_at, so a watermark stale beyond the threshold
	// means the station has imported nothing for that long. Scale the threshold to the
	// configured fetch cadence (3× the interval) so a widened RADIO_FETCH_INTERVAL_HOURS
	// doesn't false-escalate healthy stations; the const is the floor.
	outageThreshold := 3 * s.fetchInterval
	if outageThreshold < radioFetchOutageEscalationThreshold {
		outageThreshold = radioFetchOutageEscalationThreshold
	}
	outagesEscalated, err := s.radioService.EscalateStaleFetchOutages(outageThreshold, now)
	if err != nil {
		stepErrs = append(stepErrs, fmt.Errorf("fetch-outage escalation: %w", err))
	}

	// Escalate single shows stuck in a consecutive-fetch-failure streak on an
	// otherwise-healthy station (PSY-1274) — the per-show alerting gap the station
	// watermark can't see. The healthy-station guard MUST be on the same clock as the
	// streak (threshold × the fetch interval, unfloored): the 18h-floored station
	// threshold would let a short total-station outage on a fast interval trip every
	// sibling's streak before the station reads as unhealthy (see the function doc).
	streakWindow := time.Duration(radioShowFetchFailureEscalationThreshold) * s.fetchInterval
	if streakWindow <= 0 { // defensive: an unset interval must not turn the guard into "skip everything"
		streakWindow = radioFetchOutageEscalationThreshold
	}
	showOutagesEscalated, err := s.radioService.EscalateShowFetchFailureStreaks(
		radioShowFetchFailureEscalationThreshold, streakWindow, now)
	if err != nil {
		stepErrs = append(stepErrs, fmt.Errorf("show fetch-streak escalation: %w", err))
	}

	s.logger.Info("radio janitor cycle complete",
		"dormant_days", s.janitorDormantDays,
		"shows_promoted", promoted,
		"shows_demoted", demoted,
		"play_counts_corrected", pcCorrected,
		"sync_runs_deleted", runsDeleted,
		"sync_run_retention_stopped", retentionStopped,
		"backfill_shows_processed", sweep.processed,
		"backfill_shows_completed", sweep.completed,
		"fetch_outages_escalated", outagesEscalated,
		"show_fetch_outages_escalated", showOutagesEscalated,
		"duration", time.Since(now),
	)
	return radioCycleResult{
		rows: promoted + demoted + pcCorrected + runsDeleted + sweep.episodes,
		err:  errors.Join(stepErrs...),
	}
}

// The Run*CycleNow entrypoints run one cycle outside the scheduler, so the
// outcome is logged and its report is a no-op.

// RunFetchCycleNow triggers an immediate fetch cycle (useful for testing/admin).
func (s *RadioFetchService) RunFetchCycleNow() {
	s.reportRadioCycle(context.Background(), "radio fetch", s.runFetchCycle())
}

// RunBackfillCycleNow triggers an immediate post-air backfill sweep (useful for
// testing/admin).
func (s *RadioFetchService) RunBackfillCycleNow() {
	s.reportRadioCycle(context.Background(), "radio backfill", s.runBackfillCycle())
}

// RunJanitorCycleNow triggers an immediate janitor/reconcile cycle (useful for
// testing/admin).
func (s *RadioFetchService) RunJanitorCycleNow() {
	s.reportRadioCycle(context.Background(), "radio janitor", s.runJanitorCycle())
}

// RunAffinityCycleNow triggers an immediate affinity computation (useful for testing/admin).
func (s *RadioFetchService) RunAffinityCycleNow() {
	s.reportRadioCycle(context.Background(), "radio affinity", s.runAffinityCycle(context.Background()))
}

// RunReMatchCycleNow triggers an immediate re-match cycle (useful for testing/admin).
func (s *RadioFetchService) RunReMatchCycleNow() {
	s.reportRadioCycle(context.Background(), "radio re-match", s.runReMatchCycle(context.Background()))
}

// RunDiscoverCycleNow triggers an immediate discover cycle (useful for testing/admin).
func (s *RadioFetchService) RunDiscoverCycleNow() {
	s.reportRadioCycle(context.Background(), "radio discover", s.runDiscoverCycle())
}
