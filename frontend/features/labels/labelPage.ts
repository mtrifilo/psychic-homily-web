/**
 * The label page's rules, kept apart from its components so each can be read
 * and tested without rendering a page.
 */

import type { CityState } from '@/components/filters/CityFilters'
// The one calendar-date rule; a second copy could date the same show apart.
import { isCalendarDate, parseCalendarDate } from '@/features/scenes/sceneWeek'
import type { LabelBasedInCity, LabelCatalogRelease, LabelDetail } from './types'

/** Rows a summary shows before its "Show all" control. */
export const LABEL_SUMMARY_ROWS = 10

/** Rows per page once a list has been opened in place (the endpoints' cap). */
export const LABEL_EXPANDED_PAGE_SIZE = 100

/** Labels that share artists shown before "Show all". */
export const LABEL_MATES_SUMMARY_ROWS = 5

/**
 * Upcoming rows a phone shows before "Show all". Desktop shows
 * `LABEL_SUMMARY_ROWS`; both read the one summary response.
 */
export const LABEL_UPCOMING_PHONE_ROWS = 5

/**
 * The most Near rows the Upcoming summary takes, at every width.
 *
 * One cap for phone and desktop because one request serves both: a cap
 * larger than the phone's would hide the extra Near rows on a phone, and
 * Everywhere never repeats a returned Near row, so those shows would be on
 * neither list there.
 */
export const LABEL_UPCOMING_NEAR_LIMIT = 2

/**
 * The Upcoming key and request for a visitor with no near city: what the server
 * renders and the browser's first render asks for, so the seed hydrates.
 */
export const NO_NEAR_CITIES = ''

/** The words of the alert control wherever this page offers it, unset and set. */
export const LABEL_ALERT_LABEL = 'Alert me to shows'
export const LABEL_ALERT_ACTIVE_LABEL = 'Alerts on'

/** Reads "Montreal" and "Montréal" as one name, as the profile read does. */
const sameName = new Intl.Collator('en', { sensitivity: 'base' })

/**
 * How "Artists based in" prints a city: its name, with the state only when
 * another city in the list has the same name.
 */
export function basedInName(place: LabelBasedInCity, places: readonly LabelBasedInCity[]): string {
  const shared = places.some(other => other !== place && sameName.compare(other.city, place.city) === 0)
  return shared && place.state ? `${place.city}, ${place.state}` : place.city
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

/**
 * Concatenates pages of rows, keeping the first copy of each id.
 *
 * The paged label reads order by "soonest show first", which moves as shows are
 * added and dates pass, so a row can come back on a later page.
 */
export function uniqueById<T extends { id: number }>(
  pages: ReadonlyArray<ReadonlyArray<T> | null | undefined>,
  alreadyShown: ReadonlySet<number> = new Set()
): T[] {
  const seen = new Set(alreadyShown)
  const rows: T[] = []
  for (const page of pages) {
    for (const row of page ?? []) {
      if (seen.has(row.id)) continue
      seen.add(row.id)
      rows.push(row)
    }
  }
  return rows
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

/** The heading of the Near group, naming the city when there is one. */
export function nearGroupTitle(cities: CityState[]): string {
  return cities.length === 1 ? `Near ${cities[0].city}` : 'Near your cities'
}

export function pluralize(count: number, one: string, many: string): string {
  return `${count.toLocaleString('en-US')} ${count === 1 ? one : many}`
}

/**
 * "Bassholes, Jay Reatard and 6 more", or "Cold Cave and Iceage" when the names
 * are the whole set: the shared artists behind a label mate's count.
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

/**
 * How many rows the next page of an opened list will bring: the latest total
 * less what the pages so far asked for, at most one page. Counted from the
 * server's paging, not from the rows on screen, which drop repeats.
 */
export function nextPageCount(loadedPages: number, latestTotal: number): number {
  return Math.min(LABEL_EXPANDED_PAGE_SIZE, Math.max(latestTotal - loadedPages * LABEL_EXPANDED_PAGE_SIZE, 0))
}
