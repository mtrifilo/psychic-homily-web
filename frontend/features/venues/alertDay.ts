import { formatMonthDayInTimezone } from '@/lib/utils/timeUtils'
import { VENUE_PAST_SHOWS_FRAGMENT } from './showArchive'

/**
 * The venue alert's day, as a link from the alert carries it to the venue page.
 *
 * The backend appends `#added-YYYY-MM-DD` to every venue-alert link (the inbox
 * row and the email's "View venue" button); `venueAlertDayFragmentPrefix` in
 * backend/internal/services/notification/venue_follow_notify.go spells the
 * same prefix, so the two change together. A fragment never reaches the
 * server, so the page's request, its cache entry and its canonical URL stay
 * the bare venue URL's.
 *
 * The day is the VENUE's calendar day the shows were announced. It is a date,
 * not an instant, so it is formatted as written and never converted between
 * zones.
 */

/**
 * Starts the fragment, after its `#`. Spelled identically as
 * `venueAlertDayFragmentPrefix` in the Go file named above.
 */
export const VENUE_ALERT_DAY_FRAGMENT_PREFIX = 'added-'

const DAY_PATTERN = /^(\d{4})-(\d{2})-(\d{2})$/

const PAST_SHOWS_HASH = `#${VENUE_PAST_SHOWS_FRAGMENT}`

/**
 * The alert day each venue page arrived with in this tab. The past archive's
 * pager and its year pages link back to the venue page at its own
 * `#venue-past-shows` anchor, which replaces the alert's fragment while the
 * reader is still on that visit; the day is kept for those addresses only.
 */
const keptAlertDays = new Map<number, string>()

/**
 * The alert day the venue page at `hash` marks: the one the fragment names,
 * or, at the past archive's own anchor, the one this venue's visit arrived
 * with. Null for every other address.
 */
export function visitAlertDay(venueId: number, hash: string): string | null {
  const named = parseVenueAlertDay(hash)
  if (named !== null) return named
  return hash === PAST_SHOWS_HASH ? (keptAlertDays.get(venueId) ?? null) : null
}

/**
 * Records what `visitAlertDay` reads, once the page has committed under
 * `hash`: an alert fragment starts the visit's day, the archive's anchor keeps
 * it, and any other address (the bare URL included) ends it.
 */
export function keepVisitAlertDay(venueId: number, hash: string): void {
  const named = parseVenueAlertDay(hash)
  if (named !== null) keptAlertDays.set(venueId, named)
  else if (hash !== PAST_SHOWS_HASH) keptAlertDays.delete(venueId)
}

/**
 * The alert day a fragment names, as `YYYY-MM-DD`, or null for any fragment
 * that is not exactly `#added-` and a real calendar date.
 */
export function parseVenueAlertDay(hash: string): string | null {
  const prefix = `#${VENUE_ALERT_DAY_FRAGMENT_PREFIX}`
  if (!hash.startsWith(prefix)) return null
  const day = hash.slice(prefix.length)
  const match = DAY_PATTERN.exec(day)
  if (!match) return null
  const [year, month, date] = match.slice(1).map(Number)
  // Date.UTC rolls an impossible date over (Feb 30 becomes Mar 2), so the
  // round trip is what rejects it.
  const utc = new Date(Date.UTC(year, month - 1, date))
  if (
    utc.getUTCFullYear() !== year ||
    utc.getUTCMonth() !== month - 1 ||
    utc.getUTCDate() !== date
  ) {
    return null
  }
  return day
}

/**
 * The caption above the Upcoming table naming how many of its rows are marked
 * New. `day` is a value `parseVenueAlertDay` returned; `count` is at least 1.
 */
export function venueAlertCaption(count: number, day: string): string {
  // A YYYY-MM-DD string parses as UTC midnight, so formatting it in UTC names
  // the day as written.
  const monthDay = formatMonthDayInTimezone(day, 'UTC')
  return count === 1
    ? `1 show added ${monthDay} is marked New.`
    : `${count} shows added ${monthDay} are marked New.`
}
