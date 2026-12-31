/**
 * The label page's rules, kept apart from its components so each can be read
 * and tested without rendering a page.
 */

import type { CityState } from '@/components/filters/CityFilters'
// The one calendar-date rule; a second copy could date the same show apart.
import { isCalendarDate, parseCalendarDate } from '@/features/scenes/sceneWeek'
import type { LabelBasedInCity, LabelCatalogRelease, LabelDetail } from './types'

/** Rows the Upcoming and Catalog summaries show before their "Show all" control. */
export const LABEL_SUMMARY_ROWS = 10

/** Names the short roster shows before "Show all". */
export const LABEL_ROSTER_NAMES = 12

/** Labels that share artists shown before "Show all". */
export const LABEL_MATES_SUMMARY_ROWS = 5

/**
 * Upcoming rows a phone shows before "Show all". Desktop shows
 * `LABEL_SUMMARY_ROWS`; both read the one summary response.
 */
export const LABEL_UPCOMING_PHONE_ROWS = 5

/**
 * The most Near artists the Upcoming summary takes, at every width.
 *
 * Never more than `LABEL_UPCOMING_PHONE_ROWS`: one request serves both widths,
 * and Everywhere never repeats a returned Near artist, so one past the phone's
 * rows would be on neither list there.
 */
export const LABEL_UPCOMING_NEAR_LIMIT = 5

/**
 * The Upcoming key and request for a visitor with no near city: what the server
 * renders and the browser's first render asks for, so the seed hydrates.
 */
export const NO_NEAR_CITIES = ''

/**
 * The words of the alert control wherever this page offers it: unset, set, and
 * the noun a refusal names it by.
 */
export const LABEL_ALERT_LABEL = 'Alert me to shows'
export const LABEL_ALERT_ACTIVE_LABEL = 'Alerts on'
export const LABEL_ALERT_NOUN = 'alerts'

/**
 * How "Artists based in" prints a city: its name, with the state only when
 * another city in the list has the same name. The server says which do, since
 * it reads "St. Louis" and "Saint Louis" as one name.
 */
export function basedInName(place: LabelBasedInCity): string {
  return place.shares_name && place.state ? `${place.city}, ${place.state}` : place.city
}

/**
 * The year a catalog row shows: the release date's year when there is a date,
 * else the stored year.
 *
 * The catalog is ordered by date, so a stored year that disagrees with the date
 * would print a list that looks out of order.
 */
export function catalogYear(release: Pick<LabelCatalogRelease, 'release_date' | 'release_year'>): number | null {
  if (release.release_date) {
    const year = Number.parseInt(release.release_date.slice(0, 4), 10)
    if (Number.isFinite(year)) return year
  }
  return release.release_year ?? null
}

/** The facts a signed-in visitor is invited to fill in under the header. */
export type LabelMissingFact = 'city' | 'founded_year'

const MISSING_FACT_WORDS: Record<LabelMissingFact, string> = {
  city: 'city',
  founded_year: 'founded year',
}

export function missingLabelFacts(
  label: Pick<LabelDetail, 'city' | 'founded_year'>
): LabelMissingFact[] {
  const missing: LabelMissingFact[] = []
  if (!label.city?.trim()) missing.push('city')
  if (label.founded_year == null) missing.push('founded_year')
  return missing
}

export function missingFactsSentence(facts: LabelMissingFact[]): string {
  return `Not filled in yet: ${facts.map(f => MISSING_FACT_WORDS[f]).join(', ')}.`
}

/** "with Swervedriver": the label's other artists on a row's show, or null for none. */
export function labelMatesLine(names: readonly string[], count: number): string | null {
  return names.length > 0 ? `with ${sharedArtistsLine(names, count)}` : null
}

/** The heading of the Near group, naming the city when there is one. */
export function nearGroupTitle(cities: CityState[]): string {
  return cities.length === 1 ? `Near ${cities[0].city}` : 'Near your cities'
}

/**
 * "Bassholes, Jay Reatard and 6 more", or "Cold Cave and Iceage" when the names
 * are the whole set: some names, and how many more the count holds.
 */
export function sharedArtistsLine(names: readonly string[], count: number): string {
  if (names.length === 0) return ''
  const more = count - names.length
  if (more > 0) return `${names.join(', ')} and ${more.toLocaleString('en-US')} more`
  if (names.length === 1) return names[0]
  return `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`
}

/**
 * A venue-local calendar date ("2027-01-09") as "Sat, Jan 9", or null when the
 * value is not one.
 *
 * The date is already the VENUE's day, so it is read as a local calendar day:
 * parsing it as an instant would put it at UTC midnight and print the previous
 * day anywhere west of Greenwich.
 */
export function formatVenueDay(isoDate: string): string | null {
  const trimmed = isoDate.trim()
  if (!isCalendarDate(trimmed)) return null
  return parseCalendarDate(trimmed).toLocaleDateString('en-US', {
    weekday: 'short',
    month: 'short',
    day: 'numeric',
  })
}
