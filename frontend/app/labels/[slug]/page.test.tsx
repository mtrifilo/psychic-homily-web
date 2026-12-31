import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import type { ReactElement } from 'react'
import { renderToString } from 'react-dom/server'
import { render, waitFor } from '@testing-library/react'
import {
  HydrationBoundary,
  QueryClient,
  QueryClientProvider,
  hashKey,
  type DehydratedState,
} from '@tanstack/react-query'
import { errorResponse, jsonBodyResponse } from '@/lib/seo/test-helpers'
import { findElement, findElements } from '@/test/elementTree'

// `notFound()` in Next.js throws to halt rendering; mirrored so a test can tell
// that execution stopped.
const NOT_FOUND_SENTINEL = 'NEXT_NOT_FOUND'
vi.mock('next/navigation', () => ({
  notFound: vi.fn(() => {
    throw new Error(NOT_FOUND_SENTINEL)
  }),
  useRouter: () => ({ push: vi.fn(), replace: vi.fn(), back: vi.fn() }),
  usePathname: () => '/labels/4ad',
  useSearchParams: () => new URLSearchParams(),
}))

// `seedFirstScreen` awaits `connection()`, which marks a request-time render and
// has nothing to do outside Next.
vi.mock('next/server', () => ({
  connection: async () => {},
}))

// On the server `getQueryClient()` mints a fresh client per call. Under jsdom
// it would hand back the browser singleton instead.
vi.mock('@/lib/queryClient', async importOriginal => {
  const actual = await importOriginal<typeof import('@/lib/queryClient')>()
  const { QueryClient } = await import('@tanstack/react-query')
  return { ...actual, getQueryClient: () => new QueryClient() }
})

// The shared server-fetch reporter, observed rather than replaced: the seeds
// must reach it through fetchListPayload and have no reporting path of their own.
const mockReportServerFetchFailure = vi.fn()
vi.mock('@/lib/ssr/reportServerFetchFailure', async importOriginal => {
  const actual = await importOriginal<typeof import('@/lib/ssr/reportServerFetchFailure')>()
  return {
    ...actual,
    reportServerFetchFailure: (...args: Parameters<typeof actual.reportServerFetchFailure>) =>
      mockReportServerFetchFailure(...args),
  }
})

// The page renders the REAL `LabelDetail` and its real Upcoming, roster and
// catalog hooks, so a seed under the wrong key shows up as a loader in the
// HTML. What is stubbed is everything around those sections that owns its own
// reads or needs a signed-in context: none of it renders show, roster or
// catalog rows. The visitor has no near city, so the browser's Upcoming key is
// the one the server seeded.
vi.mock('@/features/auth', () => ({
  useIsAuthenticated: () => ({ user: null, isAuthenticated: false }),
}))
vi.mock('@/features/collections', () => ({ EntityCollections: (): null => null }))
vi.mock('@/features/comments', () => ({ CommentThread: (): null => null }))
vi.mock('@/features/tags', () => ({
  useEntityTags: () => ({ data: undefined }),
  isGenreTagCategory: () => true,
  AddTagDialog: (): null => null,
}))
const citySelection = vi.hoisted(() => ({ isSettled: true, effectiveCities: [] as unknown[] }))
vi.mock('@/features/shows/hooks/useHomeShowCitySelection', () => ({
  useHomeShowCitySelection: () => citySelection,
}))
vi.mock('@/features/notifications', () => ({ NotifyMeButton: (): null => null }))
vi.mock('@/features/contributions', () => ({
  AttributionLine: (): null => null,
  EntityEditDrawer: (): null => null,
  EntitySaveSuccessBanner: (): null => null,
  ReportEntityDialog: (): null => null,
  useEntitySaveSuccessBanner: () => ({ isVisible: false, handleSaveSuccess: vi.fn() }),
}))
vi.mock('@/components/shared', async importOriginal => ({
  ...(await importOriginal<typeof import('@/components/shared')>()),
  FollowButton: (): null => null,
  AddToCollectionButton: (): null => null,
  RevisionHistory: (): null => null,
}))

import LabelPage, { generateMetadata } from './page'
import { LabelDetail } from '@/features/labels/components'
import { labelEndpoints } from '@/features/labels/api'
import { queryKeys } from '@/lib/queryClient'

const SLUG = '4ad'

function buildLabel(overrides: Record<string, unknown> = {}) {
  return {
    id: 12,
    name: '4AD',
    slug: SLUG,
    city: 'London',
    state: null,
    country: 'UK',
    founded_year: 1980,
    status: 'active',
    description: null,
    image_url: null,
    social: {},
    artist_count: 2,
    release_count: 3,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...overrides,
  }
}

const ROSTER = {
  artists: [
    { id: 119, slug: 'alvvays', name: 'Alvvays', city: 'Toronto', state: 'ON', upcoming_show_count: 0 },
    { id: 19, slug: 'pixies', name: 'Pixies', city: 'Boston', state: 'MA', upcoming_show_count: 0 },
  ],
  count: 2,
  total: 2,
}

const CATALOG = {
  releases: [
    {
      id: 11,
      title: 'Blue Rev',
      slug: 'blue-rev',
      release_type: 'lp',
      release_year: 2022,
      cover_art_url: null,
      catalog_number: 'CAD 3X01',
      release_date: '2022-10-21',
      artists: [{ id: 119, slug: 'alvvays', name: 'Alvvays' }],
    },
    {
      id: 9,
      title: 'Doolittle',
      slug: 'doolittle',
      release_type: 'lp',
      release_year: 1989,
      cover_art_url: null,
      catalog_number: null,
      release_date: null,
      artists: [{ id: 19, slug: 'pixies', name: 'Pixies' }],
    },
    {
      id: 30,
      title: 'Gigantic',
      slug: 'gigantic',
      release_type: 'single',
      release_year: 1988,
      cover_art_url: null,
      catalog_number: null,
      release_date: null,
      artists: [{ id: 19, slug: 'pixies', name: 'Pixies' }],
    },
  ],
  count: 3,
  total: 3,
}

const TOURING_ARTIST = {
  id: 119,
  slug: 'alvvays',
  name: 'Alvvays',
  show: {
    id: 77,
    slug: 'alvvays-2027-01-09',
    event_date: '2099-01-09',
    venue_name: 'Crescent Ballroom',
    venue_slug: 'crescent-ballroom',
    venue_city: 'Phoenix',
    venue_state: 'AZ',
  },
  other_show_count: 0,
  billed_with_names: [],
  billed_with_count: 0,
}

const TOURING = {
  near: { artists: [], total_artists: 0, total_shows: 0 },
  everywhere: [TOURING_ARTIST],
  total_artists: 1,
  total_shows: 1,
  total_cities: 1,
}

const PROFILE = {
  sound: [{ tag_id: 5, name: 'dream pop', slug: 'dream-pop', artist_count: 2 }],
  based_in: [{ slug: 'boston-ma', city: 'Boston', state: 'MA', shares_name: false, artist_count: 2 }],
  heard_on: [{ station_id: 3, station_name: 'KEXP', station_slug: 'kexp', play_count: 9 }],
  label_mates: [
    { id: 8, slug: 'dais-records', name: 'Dais Records', shared_artist_count: 2, shared_artist_names: ['Alvvays', 'Pixies'] },
  ],
  label_mate_total: 1,
}

const labelFetch = vi.fn()
const rosterFetch = vi.fn()
const catalogFetch = vi.fn()
const touringFetch = vi.fn()
const profileFetch = vi.fn()

beforeEach(() => {
  vi.clearAllMocks()
  labelFetch.mockImplementation(async () => jsonBodyResponse(buildLabel()))
  rosterFetch.mockImplementation(async () => jsonBodyResponse(ROSTER))
  catalogFetch.mockImplementation(async () => jsonBodyResponse(CATALOG))
  touringFetch.mockImplementation(async () => jsonBodyResponse(TOURING))
  profileFetch.mockImplementation(async () => jsonBodyResponse(PROFILE))
  vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
    const path = new URL(String(url), 'http://test.local').pathname
    if (path.endsWith('/artists')) return rosterFetch(url, init)
    if (path.endsWith('/releases')) return catalogFetch(url, init)
    if (path.endsWith('/touring-artists')) return touringFetch(url, init)
    if (path.endsWith('/profile')) return profileFetch(url, init)
    if (/\/labels\/[^/]+$/.test(path)) return labelFetch(url, init)
    throw new Error(`unexpected fetch in this suite: ${String(url)}`)
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.unstubAllEnvs()
})

async function renderPage(slug = SLUG): Promise<ReactElement> {
  return (await LabelPage({ params: Promise.resolve({ slug }) })) as ReactElement
}

function boundaryStatesOf(tree: ReactElement): DehydratedState[] {
  return findElements(tree, node => node.type === HydrationBoundary)
    .map(node => (node.props as { state?: DehydratedState }).state)
    .filter((state): state is DehydratedState => state !== undefined)
}

function seededQueryHashes(tree: ReactElement): string[] {
  return boundaryStatesOf(tree).flatMap(state => state.queries.map(q => q.queryHash))
}

const testClient = () =>
  new QueryClient({ defaultOptions: { queries: { retry: false } } })

/** The page's own `LabelDetail` element under its boundaries, nested as the page nests them. */
function detailUnder(tree: ReactElement, client: QueryClient): ReactElement {
  const detail = findElement(tree, node => node.type === LabelDetail)
  return (
    <QueryClientProvider client={client}>
      {boundaryStatesOf(tree).reduceRight<ReactElement>(
        (children, state) => <HydrationBoundary state={state}>{children}</HydrationBoundary>,
        detail,
      )}
    </QueryClientProvider>
  )
}

/**
 * Server-render the detail the way the route's HTML is produced: no client
 * fetch runs inside `renderToString`, so every row it prints came from a seed.
 */
function serverRender(tree: ReactElement, client = testClient()): string {
  return renderToString(detailUnder(tree, client))
}

const LOADER = 'animate-spin'
const ROSTER_KEY_HASH = hashKey(queryKeys.labels.rosterSummary(SLUG))
const CATALOG_KEY_HASH = hashKey(queryKeys.labels.catalogSummary(SLUG))
const SHOWS_KEY_HASH = hashKey(queryKeys.labels.upcomingSummary(SLUG, ''))
const PROFILE_KEY_HASH = hashKey(queryKeys.labels.profile(SLUG))
const DETAIL_KEY_HASH = hashKey(queryKeys.labels.detail(SLUG))

describe('labels/[slug] generateMetadata', () => {
  async function metadataFor(slug = SLUG) {
    return generateMetadata({ params: Promise.resolve({ slug }) })
  }

  it('builds the description from the label and puts it on the share card too', async () => {
    const meta = await metadataFor()
    expect(meta.description).toBe(
      '4AD is a label from London, founded in 1980. 2 artists and 3 releases on record.'
    )
    expect(meta.openGraph?.description).toBe(meta.description)
  })

  it('titles the page `{name} - {city}, {state}`', async () => {
    labelFetch.mockImplementation(async () => jsonBodyResponse(buildLabel({ state: 'England' })))
    const meta = await metadataFor()
    expect(meta.title).toBe('4AD - London, England')
    expect(meta.openGraph?.title).toBe('4AD - London, England')
  })

  it('says nothing about the status and drops a zero count', async () => {
    labelFetch.mockImplementation(async () =>
      jsonBodyResponse(buildLabel({ status: 'defunct', release_count: 0 })),
    )
    expect((await metadataFor()).description).toBe(
      '4AD is a label from London, founded in 1980. 2 artists on record.'
    )
  })

  it('reads nothing but the label', async () => {
    await metadataFor()
    expect(labelFetch).toHaveBeenCalledTimes(1)
    expect(rosterFetch).not.toHaveBeenCalled()
    expect(catalogFetch).not.toHaveBeenCalled()
    expect(touringFetch).not.toHaveBeenCalled()
    expect(profileFetch).not.toHaveBeenCalled()
  })
})

describe('labels/[slug] page body', () => {
  it('renders the same Upcoming rows while the visitor city is still unknown, and does not re-ask', async () => {
    citySelection.isSettled = false
    try {
      const tree = await renderPage()
      expect(serverRender(tree)).toContain('href="/shows/alvvays-2027-01-09"')
      touringFetch.mockClear()
      rosterFetch.mockClear()

      render(detailUnder(tree, testClient()))
      expect(document.body.innerHTML).toContain('href="/shows/alvvays-2027-01-09"')
      expect(document.body.innerHTML).not.toContain(LOADER)
      await waitFor(() => expect(rosterFetch).toHaveBeenCalled())
      expect(touringFetch).not.toHaveBeenCalled()
    } finally {
      citySelection.isSettled = true
    }
  })

  it('server-renders the upcoming, roster and catalog links with no loader', async () => {
    const html = serverRender(await renderPage())

    expect(html).toContain('href="/shows/alvvays-2027-01-09"')
    expect(html).toContain('href="/venues/crescent-ballroom"')
    expect(html).toContain('href="/artists/alvvays"')
    expect(html).toContain('href="/artists/pixies"')
    expect(html).toContain('href="/releases/blue-rev"')
    expect(html).toContain('href="/releases/doolittle"')
    expect(html).toContain('href="/releases/gigantic"')
    expect(html).not.toContain(LOADER)
  })

  it('drops shows that have passed since a cached read, in Upcoming and on the roster', async () => {
    const passed = {
      ...TOURING_ARTIST,
      id: 19,
      show: { ...TOURING_ARTIST.show, id: 70, slug: 'pixies-long-past', event_date: '2020-01-09' },
    }
    touringFetch.mockImplementation(async () =>
      jsonBodyResponse({ ...TOURING, everywhere: [passed, TOURING_ARTIST], total_shows: 2, total_artists: 2 }),
    )
    rosterFetch.mockImplementation(async () =>
      jsonBodyResponse({
        ...ROSTER,
        artists: [
          { ...ROSTER.artists[0], next_show: passed.show },
          ROSTER.artists[1],
        ],
      }),
    )
    const html = serverRender(await renderPage())

    expect(html).toContain('href="/shows/alvvays-2027-01-09"')
    expect(html).not.toContain('pixies-long-past')
    expect(html).toContain('href="/artists/alvvays"')
  })

  it('keeps the payload order, newest release first, with no type grouping', async () => {
    const html = serverRender(await renderPage())

    expect(html.indexOf('Upcoming from 4AD')).toBeLessThan(html.indexOf('aria-label="Roster"'))
    expect(html.indexOf('aria-label="Roster"')).toBeLessThan(html.indexOf('aria-label="Catalog"'))
    const roster = html.slice(html.indexOf('aria-label="Roster"'))
    expect(roster.indexOf('/artists/alvvays')).toBeLessThan(roster.indexOf('/artists/pixies'))
    expect(html.indexOf('/releases/blue-rev')).toBeLessThan(html.indexOf('/releases/doolittle'))
    expect(html.indexOf('/releases/doolittle')).toBeLessThan(html.indexOf('/releases/gigantic'))
    expect(html).not.toContain('Albums')
    expect(html).not.toContain('Singles')
  })

  it('fills every key the real hooks read, the lists under their own stale-stamped state', async () => {
    const tree = await renderPage()
    const client = testClient()

    serverRender(tree, client)

    // Only the seeded reads hold data; the opened-in-place lists register
    // disabled and empty until a visitor asks for them.
    const labelQueries = client
      .getQueryCache()
      .findAll({ queryKey: ['labels'] })
      .filter(q => q.state.data !== undefined)
    expect(labelQueries.map(q => q.queryHash).sort()).toEqual(
      [DETAIL_KEY_HASH, SHOWS_KEY_HASH, ROSTER_KEY_HASH, CATALOG_KEY_HASH, PROFILE_KEY_HASH].sort(),
    )
    for (const query of labelQueries) {
      expect(query.state.data).toBeDefined()
    }
    // The detail keeps its own boundary; the lists are stamped stale, so the
    // browser re-asks for them on mount.
    const [detailState, listsState] = boundaryStatesOf(tree)
    expect(detailState.queries.map(q => q.queryHash)).toEqual([DETAIL_KEY_HASH])
    expect(listsState.queries.map(q => q.queryHash)).toEqual([
      '["labels","upcoming-summary","4ad",""]',
      '["labels","roster-summary","4ad"]',
      '["labels","catalog-summary","4ad"]',
      '["labels","profile","4ad"]',
    ])
    for (const query of listsState.queries) {
      expect(query.state.dataUpdatedAt).toBe(0)
    }
  })

  it('keeps the server rows on screen while the browser re-asks for every list on mount', async () => {
    const tree = await renderPage()
    rosterFetch.mockClear()
    catalogFetch.mockClear()
    touringFetch.mockClear()

    render(detailUnder(tree, testClient()))

    expect(document.body.innerHTML).toContain('href="/shows/alvvays-2027-01-09"')
    expect(document.body.innerHTML).toContain('href="/artists/alvvays"')
    expect(document.body.innerHTML).toContain('href="/releases/blue-rev"')
    expect(document.body.innerHTML).not.toContain(LOADER)
    await waitFor(() => {
      expect(rosterFetch).toHaveBeenCalledTimes(1)
      expect(catalogFetch).toHaveBeenCalledTimes(1)
      expect(touringFetch).toHaveBeenCalledTimes(1)
    })
  })

  it('asks for the URLs the real hooks ask for', async () => {
    await renderPage()
    const serverUrls = [
      rosterFetch.mock.calls[0][0],
      catalogFetch.mock.calls[0][0],
      touringFetch.mock.calls[0][0],
    ].map(String)
    rosterFetch.mockClear()
    catalogFetch.mockClear()
    touringFetch.mockClear()

    // The hooks mounted with only the label seeded, so they fetch for themselves.
    const client = testClient()
    client.setQueryData(queryKeys.labels.detail(SLUG), buildLabel())
    render(
      <QueryClientProvider client={client}>
        <LabelDetail idOrSlug={SLUG} />
      </QueryClientProvider>,
    )
    await waitFor(() => {
      expect(rosterFetch).toHaveBeenCalledTimes(1)
      expect(catalogFetch).toHaveBeenCalledTimes(1)
      expect(touringFetch).toHaveBeenCalledTimes(1)
    })

    expect(serverUrls).toEqual([
      String(rosterFetch.mock.calls[0][0]),
      String(catalogFetch.mock.calls[0][0]),
      String(touringFetch.mock.calls[0][0]),
    ])
    expect(serverUrls[0]).toMatch(/\/labels\/4ad\/artists\?sort=name&limit=12$/)
    expect(serverUrls[1]).toMatch(/\/labels\/4ad\/releases\?limit=10$/)
    expect(serverUrls[2]).toMatch(/\/labels\/4ad\/touring-artists\?near_limit=5&limit=10$/)
  })

  it('encodes the slug in the server-side read', async () => {
    labelFetch.mockImplementation(async () => jsonBodyResponse(buildLabel({ slug: 'a/b' })))

    await renderPage('a/b')

    expect(String(rosterFetch.mock.calls[0][0])).toBe(labelEndpoints.ROSTER_PAGE('a%2Fb', 12))
    expect(String(catalogFetch.mock.calls[0][0])).toBe(labelEndpoints.CATALOG_PAGE('a%2Fb', 10))
    expect(String(touringFetch.mock.calls[0][0])).toContain('/labels/a%2Fb/touring-artists?')
  })

  it('unpads a padded numeric id in the list reads and keys the seeds on the route slug', async () => {
    const tree = await renderPage('0012')

    expect(String(rosterFetch.mock.calls[0][0])).toBe(labelEndpoints.ROSTER_PAGE('12', 12))
    expect(String(catalogFetch.mock.calls[0][0])).toBe(labelEndpoints.CATALOG_PAGE('12', 10))
    expect(String(touringFetch.mock.calls[0][0])).toContain('/labels/12/touring-artists?')
    expect(seededQueryHashes(tree)).toEqual(
      expect.arrayContaining([
        hashKey(queryKeys.labels.rosterSummary('0012')),
        hashKey(queryKeys.labels.catalogSummary('0012')),
        hashKey(queryKeys.labels.upcomingSummary('0012', '')),
      ]),
    )
  })

  it('sends every seed read with the server-read header', async () => {
    vi.stubEnv('SERVER_READ_SECRET', 'a'.repeat(40))

    await renderPage()

    for (const call of [rosterFetch.mock.calls[0], catalogFetch.mock.calls[0], touringFetch.mock.calls[0]]) {
      const headers = new Headers((call[1] as RequestInit | undefined)?.headers)
      expect(headers.get('X-Server-Read-Secret')).toBe('a'.repeat(40))
    }
  })

  it('renders an empty label server-side as one shows line, no other section and no loader', async () => {
    rosterFetch.mockImplementation(async () => jsonBodyResponse({ artists: [], count: 0, total: 0 }))
    catalogFetch.mockImplementation(async () => jsonBodyResponse({ releases: [], count: 0, total: 0 }))
    touringFetch.mockImplementation(async () =>
      jsonBodyResponse({ ...TOURING, everywhere: [], total_shows: 0, total_artists: 0, total_cities: 0 }),
    )

    const tree = await renderPage()
    const html = serverRender(tree)

    expect(seededQueryHashes(tree)).toEqual(
      expect.arrayContaining([ROSTER_KEY_HASH, CATALOG_KEY_HASH, SHOWS_KEY_HASH]),
    )
    expect(html).not.toContain(LOADER)
    expect(html.replaceAll('<!-- -->', '')).toContain('No 4AD artists have shows booked.')
    expect(html).not.toContain('href="/artists/')
    expect(html).not.toContain('href="/releases/')
    expect(html).not.toContain('aria-label="Roster"')
    expect(html).not.toContain('aria-label="Catalog"')
    expect(html).not.toContain('aria-label="Upcoming shows"')
  })

  it.each([
    ['a rate-limited roster read', 'roster', 429],
    ['a failing catalog read', 'catalog', 503],
    ['a not-found roster read', 'roster', 404],
  ] as const)(
    'reports %s through the shared reporter, skips that seed and keeps the other',
    async (_name, which, status) => {
      const failing = which === 'roster' ? rosterFetch : catalogFetch
      failing.mockImplementation(async () => errorResponse(status))

      const tree = await renderPage()
      const html = serverRender(tree)

      expect(mockReportServerFetchFailure).toHaveBeenCalledTimes(1)
      const report = mockReportServerFetchFailure.mock.calls[0][0]
      expect(report).toMatchObject({
        service: which === 'roster' ? 'label-page-roster' : 'label-page-catalog',
        pathFamily:
          which === 'roster' ? '/labels/{slug}/artists' : '/labels/{slug}/releases',
        notFoundIsAnswer: true,
      })
      expect(report.response.status).toBe(status)
      expect(seededQueryHashes(tree).sort()).toEqual(
        [
          DETAIL_KEY_HASH,
          SHOWS_KEY_HASH,
          PROFILE_KEY_HASH,
          which === 'roster' ? CATALOG_KEY_HASH : ROSTER_KEY_HASH,
        ].sort(),
      )
      // The failed section keeps its loader; the other one is in the HTML.
      expect(html).toContain(LOADER)
      if (which === 'roster') {
        expect(html).not.toContain('aria-label="Roster"')
        expect(html).toContain('href="/releases/blue-rev"')
      } else {
        expect(html).toContain('href="/artists/alvvays"')
        expect(html).not.toContain('href="/releases/')
      }
    },
  )

  it('still renders the label with every list loader when every seed read throws', async () => {
    for (const read of [rosterFetch, catalogFetch, touringFetch, profileFetch]) {
      read.mockImplementation(async () => {
        throw new TypeError('fetch failed')
      })
    }

    const tree = await renderPage()
    const html = serverRender(tree)

    expect(seededQueryHashes(tree)).toEqual([DETAIL_KEY_HASH])
    expect(html).toContain('4AD')
    expect(html.match(/animate-spin/g)).toHaveLength(3)
  })

  it.each([
    ['a failing read', async () => errorResponse(503)],
    ['a body without its groups', async () => jsonBodyResponse({ shows: [] })],
  ])('skips the Upcoming seed on %s and keeps the others', async (_name, answer) => {
    touringFetch.mockImplementation(answer)

    const tree = await renderPage()

    expect(seededQueryHashes(tree).sort()).toEqual(
      [DETAIL_KEY_HASH, ROSTER_KEY_HASH, CATALOG_KEY_HASH, PROFILE_KEY_HASH].sort(),
    )
    expect(serverRender(tree)).toContain('href="/artists/alvvays"')
  })

  it('server-renders the profile lines and the label mates', async () => {
    const html = serverRender(await renderPage())

    for (const href of ['/tags/dream-pop', '/scenes/boston-ma', '/radio/kexp', '/labels/dais-records']) {
      expect(html).toContain(`href="${href}"`)
    }
  })

  it.each([
    ['a failing read', async () => errorResponse(503)],
    ['a read that throws', async () => { throw new TypeError('fetch failed') }],
    ['a body with no label mates', async () => jsonBodyResponse({ sound: [] })],
  ])('renders everything else on %s of the profile', async (_name, answer) => {
    profileFetch.mockImplementation(answer)

    const tree = await renderPage()
    const html = serverRender(tree)

    expect(seededQueryHashes(tree).sort()).toEqual(
      [DETAIL_KEY_HASH, SHOWS_KEY_HASH, ROSTER_KEY_HASH, CATALOG_KEY_HASH].sort(),
    )
    expect(html).toContain('href="/shows/alvvays-2027-01-09"')
    expect(html).toContain('href="/artists/alvvays"')
    expect(html).toContain('href="/releases/blue-rev"')
    expect(html).not.toContain('Labels that share artists')
    expect(html).not.toContain(LOADER)
  })

  it('gives up on a profile read that never answers and renders the rest', async () => {
    profileFetch.mockImplementation(
      (_url: string, init?: RequestInit) =>
        new Promise((_resolve, reject) => {
          init?.signal?.addEventListener('abort', () => reject(init.signal?.reason))
        }),
    )

    const started = performance.now()
    const html = serverRender(await renderPage())

    // Sooner than the other lists' own 2.5 s limit.
    expect(performance.now() - started).toBeLessThan(2_300)
    expect(html).toContain('href="/shows/alvvays-2027-01-09"')
    expect(html).not.toContain('Labels that share artists')
  })

  it('asks the server and the browser for the same profile URL', async () => {
    const tree = await renderPage()
    const serverUrl = String(profileFetch.mock.calls[0][0])
    expect(serverUrl).toMatch(/\/labels\/4ad\/profile$/)
    profileFetch.mockClear()

    render(detailUnder(tree, testClient()))
    await waitFor(() => expect(profileFetch).toHaveBeenCalledTimes(1))
    expect(String(profileFetch.mock.calls[0][0])).toBe(serverUrl)
  })

  it('starts both list reads without waiting for the label read', async () => {
    let releaseLabel: () => void = () => {}
    labelFetch.mockImplementation(
      () =>
        new Promise<Response>(resolve => {
          releaseLabel = () => resolve(jsonBodyResponse(buildLabel()))
        }),
    )

    const page = renderPage()
    await waitFor(() => {
      expect(rosterFetch).toHaveBeenCalledTimes(1)
      expect(catalogFetch).toHaveBeenCalledTimes(1)
      expect(touringFetch).toHaveBeenCalledTimes(1)
      expect(profileFetch).toHaveBeenCalledTimes(1)
    })
    releaseLabel()

    expect(seededQueryHashes(await page)).toEqual(
      expect.arrayContaining([DETAIL_KEY_HASH, SHOWS_KEY_HASH, ROSTER_KEY_HASH, CATALOG_KEY_HASH]),
    )
  })

  it('renders not-found for a label that does not exist, whatever the lists answered', async () => {
    labelFetch.mockImplementation(async () => errorResponse(404))

    await expect(renderPage('no-such-label')).rejects.toThrow(NOT_FOUND_SENTINEL)
  })
})
