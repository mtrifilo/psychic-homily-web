import { resolveShowTimezone } from './formatters'

/**
 * Where a show sits relative to now, answered once.
 *
 * Two questions, because the surfaces asking are not asking the same thing and
 * collapsing them is how this went wrong before:
 *
 * - "Can a reader still BUY this?" is a question about the start instant.
 *   Doors open once, at one moment, everywhere in the world.
 * - "Is this still a live LISTING?" is a question about the venue's calendar
 *   day. A show is over when it is over WHERE IT HAPPENED, not when the
 *   reader's clock rolls over. `getShowLifecycleState` answers it in three
 *   parts and `isShowPast` collapses that to a boolean; they are one boundary
 *   with two shapes, not two boundaries.
 *
 * Pick by the claim being made, not by which reads better. An `Offer` is the
 * first kind; a cache lifetime is the second.
 *
 * Where they are used TODAY, so nobody has to grep for it: `hasShowStarted`
 * backs both JSON-LD offer gates and the field-notes form. `isShowPast` has two
 * consumers: the share card's cache window, and `withoutEndedShows` in
 * `lib/seo/entitySnippets.ts`, which keeps shows whose day has ended out of the
 * artist and venue meta descriptions. No listing surface uses it: the
 * past/upcoming splits on artist, venue and library pages are
 * partitioned by the API, and the scene pages read backend-computed
 * `is_past_day` / `is_past_week`. It is here because the show-page lifecycle
 * design needs one venue-local answer, and that work will consume it.
 *
 * There is deliberately NO post-midnight grace window ("a Friday show is still
 * Friday at 1 AM Saturday"). The lifecycle design calls for one, its duration
 * is an open product decision, and inventing a constant here would quietly bind
 * every consumer to a number nobody chose. It belongs in `isShowPast` when it
 * is decided, and nowhere else.
 */

/**
 * The venue-facing slice of a show payload. All three fields are optional or
 * nullable because every payload that carries them is delivered over the wire:
 * a TYPE is not a runtime guarantee when the frontend and backend deploy
 * separately and Next's data cache can serve a body fetched before a schema
 * change.
 */
export interface ShowTimingInput {
  /** The UTC start instant, as the API delivers it. */
  eventDate: string | null | undefined
  /** `venues.timezone` (GeoNames-backed), when the venue has one resolved. */
  timezone?: string | null
  /**
   * US state code, the fallback zone for venues predating the backfill. US
   * ONLY: an unrecognized value (including any non-US region) resolves to
   * America/Phoenix, so a non-US venue needs `timezone` populated to be judged
   * on its own calendar. See `isShowPast`.
   */
  state?: string | null
}

/**
 * The venue-local calendar date of an instant, as a comparable integer
 * (`20260314` for March 14 2026).
 *
 * Packed into one number rather than compared as `Date`s so the comparison is
 * over calendar days and nothing else: a `Date` reconstructed from local parts
 * would reintroduce a zone, and subtracting instants would reintroduce DST.
 * Ordering holds because each field occupies a fixed decimal width.
 *
 * The formatter is memoized by zone. Constructing one is the expensive half of
 * `Intl`; formatting with it is cheap. `/shows` groups a page of rows under day
 * headings, which asks this question once per row over a handful of distinct
 * zones, so a per-call formatter would be built fifty times to answer fifty
 * questions about three zones. `resolveShowTimezone` memoizes its own zone
 * lookup the same way (`timeZoneValidity` in `./formatters`).
 *
 * The cache is bounded because its keys are IANA zone names, of which there are
 * a few hundred and no caller can mint a new one: `resolveShowTimezone` only
 * ever returns a validated zone or the fallback.
 */
const dayOrdinalFormatters = new Map<string, Intl.DateTimeFormat>()

function venueLocalDayOrdinal(instant: number, timeZone: string): number {
  let formatter = dayOrdinalFormatters.get(timeZone)
  if (!formatter) {
    formatter = new Intl.DateTimeFormat('en-US', {
      timeZone,
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
    })
    dayOrdinalFormatters.set(timeZone, formatter)
  }
  const parts = formatter.formatToParts(new Date(instant))
  const part = (type: string) => Number(parts.find(p => p.type === type)?.value)
  return part('year') * 10000 + part('month') * 100 + part('day')
}

/** The start instant in epoch milliseconds, or `null` when it cannot be read. */
function startInstantMs(eventDate: string | null | undefined): number | null {
  const at = Date.parse(eventDate ?? '')
  return Number.isFinite(at) ? at : null
}

/**
 * Whether the show's start instant can be read at all.
 *
 * `getShowLifecycleState` returns `past` for an unreadable date, so a surface
 * that renders past-tense WORDS must ask this first or it will make an
 * archive claim about a show whose date nobody can read.
 *
 * Takes the instant field alone: readability is a property of the string, and
 * no timezone can rescue an unparseable one. Deliberately NOT the same
 * question as "is the venue's timezone known" — a show on a guessed zone
 * still has a real date.
 */
export function hasReadableStartDate(
  eventDate: string | null | undefined
): boolean {
  return startInstantMs(eventDate) !== null
}

/**
 * How far an announced door or music time may sit from the show's start and
 * still be read as that night's.
 */
const ANNOUNCED_TIME_WINDOW_MS = 12 * 60 * 60 * 1000

/**
 * Whether an announced door or music time belongs to the show's current
 * start: both readable, within {@link ANNOUNCED_TIME_WINDOW_MS} of each
 * other, and, for doors, not after the start.
 *
 * `doors_at` and `music_at` are columns of their own, written apart from
 * `event_date`, so a stored time is not guaranteed to name the start's
 * night. Structured data publishes the whole instant, date included, and asks
 * this before stating one.
 */
export function isAnnouncedTimeOfStart(
  announced: string | null | undefined,
  eventDate: string | null | undefined,
  kind: 'doors' | 'music'
): boolean {
  const at = startInstantMs(announced)
  const start = startInstantMs(eventDate)
  if (at === null || start === null) return false
  if (kind === 'doors' && at > start) return false
  return Math.abs(at - start) <= ANNOUNCED_TIME_WINDOW_MS
}

export type ShowLifecycleState = 'past' | 'today' | 'upcoming'

/**
 * Whether a surface may speak about this show IN THE PAST TENSE.
 *
 * The predicate a past-tense CLAIM branches on. `lifecycle === 'past'` alone
 * is not that predicate: it is true in two cases where the past tense is a
 * lie.
 *
 * - A CANCELLED show is `past` once its date goes by, because the lifecycle
 *   answers only about the calendar. The show did not happen, so nothing may
 *   describe what it was like.
 * - An UNDATEABLE show is `past` because that is `getShowLifecycleState`'s
 *   default for a date it cannot parse. An unparseable date is not evidence
 *   the show happened.
 *
 * Governs CLAIMS, not REFUSALS. A surface that withholds something may branch
 * on the raw lifecycle instead, and one that also guards a date-parsing crash
 * MUST: withholding is the safe direction, and this predicate reports an
 * undateable show as NOT archived, so a refusal written against it would stop
 * firing exactly where it is needed.
 *
 * Governs only the surfaces that call it. It is a predicate, not an
 * enforcement mechanism, and other copy on the same page may still be
 * phrased in a tense it would reject.
 *
 * Structural input type rather than `ShowResponse`, so a caller outside the
 * shows feature can ask with the two facts it has.
 *
 * NOT the boundary for whether the show has BEGUN — that is `hasShowStarted`,
 * the start instant. This one turns over at venue-local midnight, so between
 * doors and midnight a show is started and not yet archived.
 */
export function showIsArchived(
  show: { eventDate: string | null | undefined; isCancelled: boolean },
  lifecycle: ShowLifecycleState
): boolean {
  if (show.isCancelled || lifecycle !== 'past') return false
  return hasReadableStartDate(show.eventDate)
}

/**
 * Where a show sits on the venue's own calendar: yesterday or earlier, today,
 * or a later day.
 *
 * The three-way answer `isShowPast` cannot give. A status line that only knows
 * past-or-not has to ask a second question to tell "tonight" from "in three
 * weeks", and every caller that asks it separately picks its own boundary. This
 * is the one boundary: the venue's calendar day.
 *
 * `today` deliberately spans the WHOLE venue-local day, so a show whose doors
 * opened two hours ago is still `today` until venue-local midnight. That is the
 * same edge `isShowPast` draws, and it is NOT the edge `hasShowStarted` draws:
 * between the start instant and local midnight a listing still reads as
 * tonight's while its ticket offer is already withdrawn. Both are correct for
 * what they claim, and a surface that mixes them is what this comment exists to
 * prevent. If a reader must not be told "tonight" once the band is on stage,
 * that is a copy decision to be made against `hasShowStarted`, not a change to
 * this boundary.
 *
 * Carries the same guards, and the same known timezone limit, as `isShowPast`;
 * see its comment before using this for anything a reader sees. One of those
 * guards needs restating here because this answer now drives COPY: an
 * undateable show comes back `past`, a default inherited from a cache-window
 * caller where "past" only meant "cache it longer". A surface that renders
 * words must check the date itself rather than let that default put PAST SHOW
 * over a show whose date nobody could read.
 *
 * `today` means the venue's calendar day, not the evening: a 2 PM matinee is
 * `today` from midnight, and a surface whose word for this state is TONIGHT
 * will say TONIGHT about it. That is a copy question for the surface, which
 * has the show's own doors time to answer it with.
 *
 * ACCEPTED CONSEQUENCE, stated here rather than in `isShowPast`'s general note
 * because this is the one that reaches a reader as an OFFER. There is no
 * `isShowTimezoneResolved` gate on the zone above. A venue with no resolved
 * `timezone` and a state outside the US map is judged on
 * `FALLBACK_SHOW_TIMEZONE` (UTC-7, no DST), so for a room east of it the
 * boundary lands late by that room's own offset plus seven hours: eight hours
 * for Berlin in winter, nine in summer. `showTicketLine` gates ON SALE and the
 * ticket bracket on `lifecycle !== 'past'`, so those keep standing for that
 * window after the show's own day ended.
 *
 * It is NOT gated because withholding is not the obviously safe direction here.
 * This function answers `past` for an undateable show, so a gate that refused a
 * zone-less row would have to pick between granting `past` (retiring a listing
 * whose day may not be over) and granting `upcoming` (the current defect, one
 * branch further from the data). Which way an ungated row should fail is a
 * product decision. The one repair that needs no such decision is populating
 * `venues.timezone`, which removes the row from this population entirely.
 */
export function getShowLifecycleState(
  show: ShowTimingInput,
  now: Date = new Date()
): ShowLifecycleState {
  const startedAt = startInstantMs(show.eventDate)
  if (startedAt === null) return 'past'
  const readAt = now.getTime()
  if (!Number.isFinite(readAt)) return 'upcoming'
  const timeZone = resolveShowTimezone(show.state, show.timezone)
  const showDay = venueLocalDayOrdinal(startedAt, timeZone)
  const today = venueLocalDayOrdinal(readAt, timeZone)
  if (today > showDay) return 'past'
  if (today === showDay) return 'today'
  return 'upcoming'
}

/**
 * Whether the show's calendar day has ended in the venue's own timezone.
 *
 * The boundary is venue-local midnight, not the start instant: a show that
 * started two hours ago is still tonight's listing, and an 8 PM Phoenix show is
 * past at 00:00 Phoenix time whatever the reader's clock says.
 *
 * Use this for LISTING LIVENESS: how long a share card may be cached, whether
 * a row is still "tonight". Do NOT use it to decide whether tickets are still
 * on sale: doors close at an instant, and stretching that to the end of the
 * local day would publish a purchasable ticket for a show already in progress,
 * or for nearly a full day after an after-midnight one. `hasShowStarted` is the
 * predicate for that question.
 *
 * KNOWN LIMIT, read this before using it for anything a reader sees: the zone
 * comes from `resolveShowTimezone`, which ends at a US state map defaulting to
 * America/Phoenix. A venue outside the US whose `venues.timezone` has not been
 * backfilled is therefore judged on Arizona's calendar, which can be most of a
 * day out. That decides a cache lifetime and what a meta description reads:
 * for such a venue a show's day ends on the fallback clock, so the show can
 * stay in an artist or venue description for some hours after the venue's own
 * day ended (a Berlin venue with no stored zone is judged about eight hours
 * late), with its date carrying the `~` guessed-day mark.
 *
 * Both inputs are guarded: an undateable show counts as past, and an unreadable
 * `now` counts as not-past, because the alternative is `Intl` throwing
 * `RangeError` out of a server component. "Counts as past" is not automatically
 * the safe direction here the way withholding an offer would be: for the share
 * card it selects the LONG cache window, which is why `isShowCardSettled`
 * depends on its route rejecting unparseable dates upstream.
 *
 * `now` is injectable so callers on the server can stay pure functions of their
 * input and so tests do not depend on the wall clock.
 */
export function isShowPast(show: ShowTimingInput, now: Date = new Date()): boolean {
  // Expressed through the three-way answer rather than alongside it: two
  // functions deciding the same midnight independently is exactly how they
  // drift apart, and the guards above are the subtle half.
  return getShowLifecycleState(show, now) === 'past'
}

/**
 * Whether the show's advertised start instant has passed.
 *
 * Use this whenever the answer is a claim about the SHOW ITSELF rather than
 * about the listing: whether an `Offer` may still say `InStock`, whether the
 * field-notes form may open. Doors open at one moment, and no reader's calendar
 * moves it.
 *
 * Takes the instant alone, not a `ShowTimingInput`: an instant is the same
 * instant in every zone, and accepting zone fields it cannot use would invite
 * callers to pass one and expect it to matter. That zone-independence is the
 * point for the field-notes gate, which exists to mirror the backend's own
 * `show.EventDate.After(time.Now())` rejection; a frontend that picked a
 * different boundary would either hide a form the API would have accepted or
 * offer one it is about to reject with a 400.
 *
 * An undateable show counts as started, which opens a form the API may then
 * reject with a 400. Deliberate: it is what this gate already did before the
 * derivation moved here, and the API is the authority on that rejection either
 * way. `isShowPast` applies the same rule to an unreadable date, but do not
 * assume the two are equally harmless there: see its own note.
 */
export function hasShowStarted(
  eventDate: string | null | undefined,
  now: Date = new Date()
): boolean {
  const startedAt = startInstantMs(eventDate)
  return startedAt === null || startedAt <= now.getTime()
}

/**
 * The venue-local calendar date of a show as `2026-09-12`, or `null` when the
 * start instant cannot be read.
 *
 * The boundary is the one {@link getShowLifecycleState} judges on, in the
 * spelling a DOM id and a URL segment can carry. One definition, so a day
 * heading, the anchor that addresses it, and the test for whether that day is
 * today cannot disagree about which day a row falls on.
 *
 * Carries the same timezone limit as its neighbours: a venue with no resolved
 * `timezone` and a state outside the US map is dated on
 * `FALLBACK_SHOW_TIMEZONE`.
 */
export function venueLocalDateKey(show: ShowTimingInput): string | null {
  const startedAt = startInstantMs(show.eventDate)
  if (startedAt === null) return null
  const timeZone = resolveShowTimezone(show.state, show.timezone)
  const ordinal = venueLocalDayOrdinal(startedAt, timeZone)
  if (!Number.isFinite(ordinal)) return null
  const pad = (value: number) => String(value).padStart(2, '0')
  return `${Math.floor(ordinal / 10000)}-${pad(Math.floor((ordinal % 10000) / 100))}-${pad(ordinal % 100)}`
}

/** A venue-local day ordinal (`20260314`) as whole days since the epoch. */
function epochDayOfOrdinal(ordinal: number): number {
  const year = Math.floor(ordinal / 10000)
  const month = Math.floor((ordinal % 10000) / 100)
  const day = ordinal % 100
  return Date.UTC(year, month - 1, day) / 86_400_000
}

/**
 * Calendar days from the venue-local date of `now` to the venue-local date of
 * the show: 0 on the show's own day, 1 the day before, negative once it has
 * passed. `null` when either instant cannot be read.
 *
 * Both dates are read on the VENUE's calendar, so the answer is the same for
 * every reader whatever their own clock says. It counts calendar days, not
 * 24-hour spans, so a DST day of 23 or 25 hours is still one day, and an
 * after-midnight set (1 AM) belongs to the date it starts on.
 *
 * Carries the same timezone limit as its neighbours: a venue with no resolved
 * `timezone` and a state outside the US map is dated on
 * `FALLBACK_SHOW_TIMEZONE`. A surface that turns this into a same-day WORD
 * must gate on `isShowTimezoneResolved` first.
 */
export function venueLocalDaysUntil(
  show: ShowTimingInput,
  now: Date = new Date()
): number | null {
  const startedAt = startInstantMs(show.eventDate)
  const readAt = now.getTime()
  if (startedAt === null || !Number.isFinite(readAt)) return null
  const timeZone = resolveShowTimezone(show.state, show.timezone)
  const days =
    epochDayOfOrdinal(venueLocalDayOrdinal(startedAt, timeZone)) -
    epochDayOfOrdinal(venueLocalDayOrdinal(readAt, timeZone))
  return Number.isFinite(days) ? days : null
}
