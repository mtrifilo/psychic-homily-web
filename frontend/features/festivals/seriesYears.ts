import type { YearStripEntry } from '@/components/shared'
import type { FestivalDetail, FestivalListItem } from './types'

/**
 * The stored years of a festival's series, newest first, each linking to that
 * year's own page.
 *
 * The year being viewed always comes from `festival`: the series list is a
 * separate, separately cached read, and a page must not be missing from its own
 * strip, listed twice in it, or disagree with its own act count.
 */
export function seriesYearEntries(
  festival: Pick<
    FestivalDetail,
    'id' | 'slug' | 'series_slug' | 'edition_year' | 'artist_count' | 'status'
  >,
  editions: readonly FestivalListItem[] | undefined
): YearStripEntry[] {
  // The list can briefly hold another series while its own request is pending.
  const otherYears = (editions ?? []).filter(
    (edition) =>
      edition.series_slug === festival.series_slug &&
      edition.id !== festival.id &&
      edition.edition_year !== festival.edition_year
  )
  return [festival, ...otherYears]
    .map((edition) => ({
      year: edition.edition_year,
      count: edition.artist_count,
      href: `/festivals/${edition.slug}`,
      cancelled: edition.status === 'cancelled',
    }))
    .sort((a, b) => b.year - a.year)
}
