/**
 * The venue alert's day, as a link from the alert carries it to the venue page.
 *
 * The backend appends `#added-YYYY-MM-DD` to every venue-alert link (the inbox
 * row and the email's "View venue" button); `venueAlertDayURL` in
 * backend/internal/services/notification/venue_follow_notify.go spells the
 * same prefix, so the two change together. A fragment never reaches the
 * server, so the page's request, its cache entry and its canonical URL stay
 * the bare venue URL's.
 *
 * The day is the VENUE's calendar day the shows were announced. It is a date,
 * not an instant, so it is formatted as written and never converted between
 * zones.
 */

export const VENUE_ALERT_DAY_FRAGMENT_PREFIX = '#added-'

const DAY_PATTERN = /^(\d{4})-(\d{2})-(\d{2})$/

/**
 * The alert day a fragment names, as `YYYY-MM-DD`, or null for any fragment
 * that is not exactly `#added-` and a real calendar date.
 */
export function parseVenueAlertDay(hash: string): string | null {
  if (!hash.startsWith(VENUE_ALERT_DAY_FRAGMENT_PREFIX)) return null
  const day = hash.slice(VENUE_ALERT_DAY_FRAGMENT_PREFIX.length)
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

const MONTH_DAY = new Intl.DateTimeFormat('en-US', {
  month: 'short',
  day: 'numeric',
  timeZone: 'UTC',
})

/**
 * The caption above the Upcoming table naming how many of its rows are marked
 * New. `day` is a value `parseVenueAlertDay` returned; `count` is at least 1.
 */
export function venueAlertCaption(count: number, day: string): string {
  const [year, month, date] = day.split('-').map(Number)
  const monthDay = MONTH_DAY.format(new Date(Date.UTC(year, month - 1, date)))
  return count === 1
    ? `1 show added ${monthDay} is marked New.`
    : `${count} shows added ${monthDay} are marked New.`
}
