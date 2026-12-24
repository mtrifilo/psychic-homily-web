import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { errorResponse, jsonBodyResponse } from '@/lib/seo/test-helpers'

// Stub the festival detail module so invoking generateMetadata does not pull
// in the client render path.
vi.mock('@/features/festivals/components', () => ({
  FestivalDetail: (): null => null,
}))

import type { ReactElement } from 'react'
import { hashKey, type DehydratedState } from '@tanstack/react-query'
import { getQueryClient, queryKeys } from '@/lib/queryClient'
import FestivalPage, { generateMetadata } from './page'

function buildFestival(overrides: Record<string, unknown> = {}) {
  return {
    id: 1,
    name: 'Riot Fest 2026',
    slug: 'riot-fest-2026',
    series_slug: 'riot-fest',
    edition_year: 2026,
    description: null,
    location_name: 'Douglas Park',
    city: 'Chicago',
    state: 'IL',
    country: 'US',
    start_date: '2026-09-18',
    end_date: '2026-09-20',
    website: null,
    ticket_url: null,
    flyer_url: null,
    status: 'announced',
    social: null,
    artist_count: 102,
    venue_count: 1,
    created_at: '2026-06-01T00:00:00Z',
    updated_at: '2026-06-01T00:00:00Z',
    ...overrides,
  }
}

const fetchMock = vi.fn()

beforeEach(() => {
  vi.clearAllMocks()
  vi.stubGlobal('fetch', fetchMock)
})

afterEach(() => {
  vi.unstubAllGlobals()
})

async function metadataFor(slug = 'riot-fest-2026') {
  return generateMetadata({ params: Promise.resolve({ slug }) })
}

describe('festivals/[slug] generateMetadata', () => {
  it('builds the description from the festival and puts it on the share card too', async () => {
    fetchMock.mockResolvedValueOnce(jsonBodyResponse(buildFestival()))
    const meta = await metadataFor()
    expect(meta.description).toBe(
      'Riot Fest 2026: Sep 18 to 20, 2026, Douglas Park, Chicago, IL. Lineup: 102 artists.'
    )
    expect(meta.openGraph?.description).toBe(meta.description)
  })

  it('titles the page `{name} - {city}, {state}`', async () => {
    fetchMock.mockResolvedValueOnce(jsonBodyResponse(buildFestival()))
    const meta = await metadataFor()
    expect(meta.title).toBe('Riot Fest 2026 - Chicago, IL')
    expect(meta.openGraph?.title).toBe('Riot Fest 2026 - Chicago, IL')
  })

  it('marks a cancelled festival and states more than one venue', async () => {
    fetchMock.mockResolvedValueOnce(
      jsonBodyResponse(buildFestival({ status: 'cancelled', venue_count: 4 })),
    )
    expect((await metadataFor()).description).toBe(
      'Riot Fest 2026 (cancelled): Sep 18 to 20, 2026, Douglas Park, Chicago, IL. Lineup: 102 artists. Venues: 4.'
    )
  })

  it('reads nothing but the festival', async () => {
    fetchMock.mockResolvedValueOnce(jsonBodyResponse(buildFestival()))
    await metadataFor()
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('falls back to the "Festival" title when the festival is missing', async () => {
    fetchMock.mockResolvedValueOnce(errorResponse(404))
    const meta = await metadataFor('missing')
    expect(meta.title).toBe('Festival')
    expect(meta.description).toBe('View festival details')
  })
})

describe('festivals/[slug] page', () => {
  async function seededState(slug: string) {
    // jsdom has a window, so the page gets the browser's shared client.
    getQueryClient().clear()
    const page = (await FestivalPage({
      params: Promise.resolve({ slug }),
    })) as ReactElement<{ state: DehydratedState }>
    return page.props.state.queries
  }
  // The key `useFestivals({ seriesSlug })` reads: the unset filters it carries
  // do not take part in the hash.
  const seriesKey = hashKey(
    queryKeys.festivals.list({ status: undefined, seriesSlug: 'riot-fest' })
  )

  it('seeds the years of the series, so the year strip is in the first paint', async () => {
    const series = { festivals: [buildFestival()], count: 1 }
    fetchMock
      .mockResolvedValueOnce(jsonBodyResponse(buildFestival()))
      .mockResolvedValueOnce(jsonBodyResponse(series))
    const queries = await seededState('riot-fest-seeded')
    expect(String(fetchMock.mock.calls[1][0])).toMatch(
      /\/festivals\?series_slug=riot-fest$/
    )
    expect(queries.find((q) => q.queryHash === seriesKey)?.state.data).toEqual(series)
  })

  it('still renders, and leaves the years to the client, when that read fails', async () => {
    fetchMock
      .mockResolvedValueOnce(jsonBodyResponse(buildFestival()))
      .mockResolvedValueOnce(errorResponse(500))
    const queries = await seededState('riot-fest-series-down')
    expect(queries).toHaveLength(1)
    expect(queries[0].queryHash).toBe(
      hashKey(queryKeys.festivals.detail('riot-fest-series-down'))
    )
  })
})
