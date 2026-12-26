import { describe, it, expect } from 'vitest'
import { seriesYearEntries } from './seriesYears'
import type { FestivalListItem } from './types'

const current = {
  id: 99,
  slug: 'riot-fest-2025',
  series_slug: 'riot-fest',
  edition_year: 2025,
  artist_count: 93,
  status: 'completed',
}

function edition(overrides: Partial<FestivalListItem>): FestivalListItem {
  return {
    id: 1,
    name: 'Riot Fest',
    slug: 'riot-fest-2024',
    series_slug: 'riot-fest',
    edition_year: 2024,
    city: null,
    state: null,
    start_date: '2024-09-20',
    end_date: '2024-09-22',
    status: 'completed',
    artist_count: 100,
    venue_count: 1,
    ...overrides,
  }
}

describe('seriesYearEntries', () => {
  it('holds only the page\'s own year while the series list is missing', () => {
    expect(seriesYearEntries(current, undefined)).toEqual([
      { year: 2025, count: 93, href: '/festivals/riot-fest-2025', cancelled: false },
    ])
  })

  it('marks a cancelled year, whether it is the page or another', () => {
    const entries = seriesYearEntries({ ...current, status: 'cancelled' }, [
      edition({ status: 'cancelled' }),
      edition({ id: 2, edition_year: 2023 }),
    ])
    expect(entries.map((e) => [e.year, e.cancelled])).toEqual([
      [2025, true],
      [2024, true],
      [2023, false],
    ])
  })

  it('uses the page\'s own count over a stale one in the list', () => {
    const entries = seriesYearEntries(current, [
      edition({}),
      edition({ slug: 'riot-fest-2025', edition_year: 2025, artist_count: 1 }),
      edition({ slug: 'riot-fest-2026', edition_year: 2026, artist_count: 0 }),
    ])
    expect(entries.map((e) => [e.year, e.count])).toEqual([
      [2026, 0],
      [2025, 93],
      [2024, 100],
    ])
  })

  it('lists the page once when the list still has its old year', () => {
    expect(
      seriesYearEntries(current, [edition({ id: 99, edition_year: 2023 })])
    ).toEqual([
      { year: 2025, count: 93, href: '/festivals/riot-fest-2025', cancelled: false },
    ])
  })

  it('leaves out other series', () => {
    expect(
      seriesYearEntries(current, [edition({ series_slug: 'bonnaroo' })])
    ).toHaveLength(1)
  })
})
