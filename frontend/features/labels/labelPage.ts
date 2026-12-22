/**
 * The label page's rules, kept apart from its components so each can be read
 * and tested without rendering a page.
 */

import type { CityState } from '@/components/filters/CityFilters'
import type { LabelCatalogRelease, LabelDetail } from './types'

/** Rows a summary shows before its "Show all" control. */
export const LABEL_SUMMARY_ROWS = 10

/** Rows per page once a list has been opened in place (the endpoints' cap). */
export const LABEL_EXPANDED_PAGE_SIZE = 100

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
