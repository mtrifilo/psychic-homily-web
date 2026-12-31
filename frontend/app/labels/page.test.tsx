import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderToString } from 'react-dom/server'
import { HydrationBoundary, hashKey } from '@tanstack/react-query'
import {
  LOADER,
  boundaryStateOf as stateOf,
  RecordingSearchParams,
  registeredQueryHashes,
  serverRenderFirstScreen as serverRender,
  cachedListFallbackOf,
} from '@/test/firstScreenRender'
import { describeCachedListFallback } from '@/test/cachedListFallbackSuite'

const { fetchListPayload } = vi.hoisted(() => ({ fetchListPayload: vi.fn() }))
vi.mock('@/lib/ssr/fetchListPayload', () => ({ fetchListPayload }))

// The browser request a mounted list issues on a cold cache. It never
// answers, so the list stays on its first request.
const { apiRequest } = vi.hoisted(() => ({ apiRequest: vi.fn() }))
vi.mock('@/lib/api', async importOriginal => ({
  ...(await importOriginal<typeof import('@/lib/api')>()),
  apiRequest,
}))

// `seedFirstScreen` awaits `connection()`, which marks a request-time render and
// has nothing to do outside Next.
vi.mock('next/server', () => ({ connection: async () => {} }))

// On the server `getQueryClient()` mints a fresh client per call. Under jsdom it
// would hand back the browser singleton, so the server behaviour is restored.
vi.mock('@/lib/queryClient', async importOriginal => {
  const actual = await importOriginal<typeof import('@/lib/queryClient')>()
  const { QueryClient } = await import('@tanstack/react-query')
  return { ...actual, getQueryClient: () => new QueryClient() }
})

// The URL a mounted list reads. Reset per test; a test may swap in params.
const nav = vi.hoisted(() => ({ params: new URLSearchParams() }))
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
  useSearchParams: () => nav.params,
  usePathname: () => '/labels',
}))

// A signed-out visitor: the list asks who is looking to place "near you".
vi.mock('@/lib/context/AuthContext', async () => {
  const { deriveMockAuthSignals } = await import('@/test/authFixture')
  return {
    useAuthContext: () =>
      deriveMockAuthSignals({ authStatus: 'anonymous', user: null }),
  }
})

import LabelsPage, { HydratedLabelList, metadata } from './page'
import { LabelList } from '@/features/labels/components/LabelList'
import {
  LABEL_LIST_FIRST_SCREEN_DEFEATING_PARAMS,
  LABEL_LIST_FIRST_SCREEN_KEY,
  LABEL_LIST_FIRST_SCREEN_URL,
} from '@/features/labels/listFirstScreen'
import { labelQueryKeys } from '@/features/labels/api'
import { LIST_PAGE_SIZE } from '@/components/shared/paginationChrome'


const labelsPayload = {
  labels: [
    {
      id: 1,
      name: 'Sub Pop',
      slug: 'sub-pop',
      city: 'Seattle',
      state: 'WA',
      founded_year: 1988,
      status: 'active',
      upcoming_show_count: 7,
      artists: [{ id: 5, slug: 'mudhoney', name: 'Mudhoney' }],
      artist_count: 12,
      release_count: 340,
    },
    {
      id: 2,
      name: 'Merge Records',
      slug: 'merge-records',
      city: 'Durham',
      state: 'NC',
      status: 'active',
      artist_count: 8,
      release_count: 120,
    },
  ],
  count: 2,
  total: 124,
}

const renderBoundary = (
  params: Record<string, string | string[] | undefined> = {}
) => HydratedLabelList({ searchParams: Promise.resolve(params) })

describe('/labels server-seeded first screen', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    fetchListPayload.mockResolvedValue(labelsPayload)
  })

  it('reads the paired first-screen URL', async () => {
    await renderBoundary()

    expect(fetchListPayload).toHaveBeenCalledTimes(1)
    expect(fetchListPayload).toHaveBeenCalledWith(
      expect.objectContaining({
        url: LABEL_LIST_FIRST_SCREEN_URL,
        collection: 'labels',
      })
    )
  })

  it('seeds exactly the first-screen key', async () => {
    const state = stateOf(await renderBoundary())

    expect(state.queries.map(q => q.queryKey)).toEqual([
      LABEL_LIST_FIRST_SCREEN_KEY,
    ])
  })

  it('seeds an old ?status= address, which shows every label', async () => {
    const state = stateOf(await renderBoundary({ status: 'defunct' }))

    expect(state.queries.map(q => q.queryKey)).toEqual([
      LABEL_LIST_FIRST_SCREEN_KEY,
    ])
  })

  // The real list over the seed: a key the hook does not register would leave
  // this on the loader.
  it('server-renders the labels as links, with no loader', async () => {
    const html = serverRender(await renderBoundary())

    expect(html).toContain('href="/labels/sub-pop"')
    expect(html).toContain('href="/labels/merge-records"')
    expect(html).not.toContain(LOADER)
  })

  it('server-renders the show count and the artists', async () => {
    const html = serverRender(await renderBoundary())

    expect(html).toMatch(/>7<\/span>/)
    expect(html).toContain('Mudhoney')
    expect(html).toContain('Seattle, WA · since 1988')
  })

  it('server-renders the total and the page links', async () => {
    const html = serverRender(await renderBoundary())

    expect(html).toContain('href="/labels?page=2"')
    expect(html).toContain('href="/labels?page=3"')
    expect(html).toContain('Showing 1–50 of 124')
  })

  it('declares the list root canonical', () => {
    expect(metadata.alternates.canonical).toBe('https://psychichomily.com/labels')
  })

  it('renders the list with its loader when the read fails, rather than throwing', async () => {
    fetchListPayload.mockResolvedValue(null)

    const boundary = await renderBoundary()

    expect(boundary.type).toBe(HydrationBoundary)
    expect(stateOf(boundary)).toEqual({ mutations: [], queries: [] })
    expect(serverRender(boundary)).toContain(LOADER)
  })

  it.each([
    ['page', '2'],
    ['sort', 'name'],
  ])('skips the read when ?%s= is present', async (key, value) => {
    const boundary = await renderBoundary({ [key]: value })

    expect(fetchListPayload).not.toHaveBeenCalled()
    expect(boundary.type).toBe(HydrationBoundary)
    expect(stateOf(boundary)).toEqual({ mutations: [], queries: [] })
  })

  it('renders the heading and the boundary fallback in the page body', () => {
    const html = renderToString(
      LabelsPage({ searchParams: Promise.resolve({}) })
    )

    expect(html).toContain('>Labels</h1>')
    expect(html).toContain(LOADER)
  })
})

/**
 * The client half of the pair: mounted on a cold cache, the real list requests
 * the URL the server reads and registers the key the server seeds. A drift in
 * either leaves the seed unread or seeds the wrong payload.
 */
describe('/labels first-screen request pairing', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    apiRequest.mockReturnValue(new Promise(() => {}))
    nav.params = new URLSearchParams()
  })

  it('LabelList requests the first-screen URL and keys on the first-screen key', () => {
    const hashes = registeredQueryHashes(<LabelList />)

    expect(hashes).toContain(hashKey(LABEL_LIST_FIRST_SCREEN_KEY))
    expect(apiRequest.mock.calls.map(([url]) => url)).toContain(
      LABEL_LIST_FIRST_SCREEN_URL
    )
  })

  // A URL param the list reads but the seed gate does not skip on would seed a
  // key the list never asks for on that URL.
  it('LabelList reads no URL param its seed gate does not skip on', () => {
    const params = new RecordingSearchParams()
    nav.params = params

    registeredQueryHashes(<LabelList />)

    expect(params.read.size).toBeGreaterThan(0)
    expect([...params.read].filter(
      name => !(LABEL_LIST_FIRST_SCREEN_DEFEATING_PARAMS as readonly string[]).includes(name)
    )).toEqual([])
  })
})

describeCachedListFallback({
  route: '/labels',
  fallback: () => cachedListFallbackOf(LabelsPage({ searchParams: Promise.resolve({}) })),
  seededBoundary: () => {
    fetchListPayload.mockResolvedValue(labelsPayload)
    return renderBoundary()
  },
  list: LabelList,
  seeded: [[LABEL_LIST_FIRST_SCREEN_KEY, labelsPayload]],
  defeatingParams: LABEL_LIST_FIRST_SCREEN_DEFEATING_PARAMS,
  seededRow: 'href="/labels/sub-pop"',
  loaders: [LOADER],
  otherQuery: {
    entry: [
      labelQueryKeys.list({
        city: undefined,
        state: undefined,
        sort: 'name',
        includeUpcoming: true,
        limit: LIST_PAGE_SIZE,
        offset: 0,
      }),
      {
        labels: [{ ...labelsPayload.labels[0], id: 9, name: 'Gone', slug: 'gone-records' }],
        count: 1,
        total: 1,
      },
    ],
    row: 'href="/labels/gone-records"',
    search: 'sort=name',
  },
  nav,
  apiRequest,
})
