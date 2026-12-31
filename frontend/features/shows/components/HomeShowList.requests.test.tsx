import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, render, screen, waitFor } from '@testing-library/react'
import { QueryClientProvider, type QueryClient } from '@tanstack/react-query'
import type { ShowResponse } from '../types'
import { clientWithAppDefaults, deferred } from '@/test/inflightOrdering'
import { queryKeys } from '@/lib/queryClient'
import { shouldRetryQuery } from '@/lib/query-retry-policy'

vi.mock('@/lib/context/AuthContext', async () => {
  const { deriveMockAuthSignals } = await import('@/test/authFixture')
  return {
    useAuthContext: () =>
      deriveMockAuthSignals({
        user: null,
        authStatus: 'anonymous',
        logout: vi.fn(),
      }),
  }
})

vi.mock('@/features/auth', () => ({
  useProfile: () => ({ data: undefined, isError: false }),
  useSetFavoriteCities: () => ({ mutate: vi.fn() }),
}))

// The idle pre-load of other pages is its own concern with its own tests;
// these count only what the list asks for.
vi.mock('@/lib/hooks/common/usePrefetchRoutes', () => ({
  usePrefetchRoutes: vi.fn(),
}))

vi.mock('./ShowCard', () => ({
  ShowCard: ({
    show,
    saveData,
  }: {
    show: ShowResponse
    saveData: unknown
  }) => (
    <article
      data-testid={`show-card-${show.id}`}
      data-save={saveData === 'pending' ? 'pending' : 'ready'}
    >
      {show.title}
    </article>
  ),
}))

vi.mock('@/components/filters', () => ({
  CityFilters: ({
    selectedCities,
  }: {
    selectedCities?: Array<{ city: string; state: string }>
  }) => (
    <div data-testid="selected-labels">
      {(selectedCities ?? []).map(c => `${c.city},${c.state}`).join('|')}
    </div>
  ),
}))

import {
  HOME_SHOW_CITIES_FIRST_SCREEN_KEY,
  HOME_UPCOMING_FIRST_SCREEN_KEY,
} from '../api'
import { HomeShowList } from './HomeShowList'

function makeShow(id: number, city: string): ShowResponse {
  return {
    id,
    slug: `show-${id}`,
    title: `Show ${id}`,
    event_date: '2099-04-15T20:00:00Z',
    status: 'approved',
    city,
    state: city === 'Omaha' ? 'NE' : 'AZ',
    venues: [],
    artists: [],
    created_at: '2024-01-01T00:00:00Z',
    updated_at: '2024-01-01T00:00:00Z',
    is_sold_out: false,
    is_cancelled: false,
  }
}

const seededRows = [1, 2, 3, 4, 5].map(id => makeShow(id, 'Phoenix'))
const omahaRows = [11, 12, 13].map(id => makeShow(id, 'Omaha'))
const listPage = (shows: ShowResponse[]) => ({
  shows,
  pagination: { has_more: false, next_cursor: null, limit: 5 },
})
const citiesPayload = {
  cities: [
    { city: 'Phoenix', state: 'AZ', show_count: 5 },
    { city: 'Omaha', state: 'NE', show_count: 3 },
  ],
}

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })

type GeoBehaviour =
  | { kind: 'answers'; geo: { city: string; state: string } | null }
  | { kind: 'fails' }
  | { kind: 'deferred' }

const OMAHA = { city: 'Omaha', state: 'NE' }
const UNFILTERED_LIST = 'GET /shows/upcoming?limit=5&exclude_party_nights=true'
const OMAHA_LIST = 'GET /shows/upcoming?limit=5&exclude_party_nights=true&cities=Omaha%2CNE'
const SEEDED_BATCH = 'POST /shows/saves/batch {"show_ids":[1,2,3,4,5]}'
const OMAHA_BATCH = 'POST /shows/saves/batch {"show_ids":[11,12,13]}'

/**
 * Records every browser request as `METHOD path?query body`, with the API
 * answering from fixtures and `/api/geo` behaving as the test says. A deferred
 * geo read hangs until the test calls `answerGeo` or `timeOutGeo`.
 */
function spyOnRequests(
  geo: GeoBehaviour,
  { listFails = false }: { listFails?: boolean } = {}
) {
  const requests: string[] = []
  const heldGeo = deferred<Response>()
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const url = new URL(String(input), 'http://localhost')
    const method = init?.method ?? 'GET'
    const body = init?.body ? ` ${String(init.body)}` : ''
    requests.push(`${method} ${url.pathname}${url.search}${body}`)
    if (url.pathname === '/api/geo') {
      if (geo.kind === 'answers') return json({ geo: geo.geo })
      if (geo.kind === 'fails') throw new TypeError('Failed to fetch')
      return heldGeo.promise
    }
    if (url.pathname.endsWith('/shows/upcoming')) {
      if (listFails) return json({ message: 'unavailable' }, 503)
      return json(
        listPage(url.searchParams.get('cities') ? omahaRows : seededRows)
      )
    }
    if (url.pathname.endsWith('/shows/cities')) return json(citiesPayload)
    if (url.pathname.endsWith('/shows/saves/batch')) {
      const { show_ids } = JSON.parse(String(init?.body)) as {
        show_ids: number[]
      }
      return json({
        saves: Object.fromEntries(
          show_ids.map(id => [String(id), { count: 0, is_saved: false }])
        ),
      })
    }
    throw new Error(`unexpected request ${method} ${url.pathname}`)
  })
  const matching = (prefix: string) =>
    requests.filter(request => request.startsWith(prefix))
  return {
    requests,
    lists: () => matching('GET /shows/upcoming'),
    batches: () => matching('POST /shows/saves/batch'),
    answerGeo: (answer: unknown) =>
      act(async () => heldGeo.resolve(json(answer))),
    timeOutGeo: () =>
      act(async () =>
        heldGeo.reject(
          new DOMException('The operation timed out.', 'TimeoutError')
        )
      ),
  }
}

type RequestSpy = ReturnType<typeof spyOnRequests>

function renderHomeList({
  seeded,
  appRetries = false,
}: {
  seeded: boolean
  /** The app's real retry policy, with a delay long enough that the retry is
   *  still pending when the test asserts. */
  appRetries?: boolean
}) {
  const queryClient = clientWithAppDefaults()
  if (appRetries) {
    queryClient.setDefaultOptions({
      ...queryClient.getDefaultOptions(),
      queries: {
        ...queryClient.getDefaultOptions().queries,
        retry: shouldRetryQuery,
        retryDelay: 60_000,
      },
    })
  }
  if (seeded) {
    // What `seedFirstScreen` writes for the anonymous home, `updatedAt: 0`
    // included, so this is what a hydrating browser starts from.
    queryClient.setQueryData(
      HOME_UPCOMING_FIRST_SCREEN_KEY,
      listPage(seededRows),
      { updatedAt: 0 }
    )
    queryClient.setQueryData(HOME_SHOW_CITIES_FIRST_SCREEN_KEY, citiesPayload, {
      updatedAt: 0,
    })
  }
  render(
    <QueryClientProvider client={queryClient}>
      <HomeShowList />
    </QueryClientProvider>
  )
  return queryClient
}

/** Waits until no query but the geo read, which a test may be holding open, is
 *  in flight, then lets the renders that follow land. */
async function settle(queryClient: QueryClient) {
  await waitFor(() =>
    expect(
      queryClient.isFetching({
        predicate: query => query.queryKey[0] !== queryKeys.geo.visitor[0],
      })
    ).toBe(0)
  )
  await act(async () => {})
}

/** Waits for the one batch a load should make, then for everything to settle. */
async function afterTheBatch(api: RequestSpy, queryClient: QueryClient) {
  await waitFor(() => expect(api.batches()).toHaveLength(1))
  await settle(queryClient)
}

function expectSeededRowsPainted() {
  for (const show of seededRows) {
    expect(screen.getByTestId(`show-card-${show.id}`)).toBeInTheDocument()
  }
}

describe('HomeShowList requests on a signed-out load', () => {
  beforeEach(() => {
    window.sessionStorage.clear()
  })

  afterEach(() => {
    vi.restoreAllMocks()
    window.sessionStorage.clear()
  })

  it.each([
    [
      'geo slow, then a city',
      (api: RequestSpy) => api.answerGeo({ geo: OMAHA }),
      OMAHA_LIST,
      OMAHA_BATCH,
      11,
    ],
    [
      'geo slow until its deadline',
      (api: RequestSpy) => api.timeOutGeo(),
      UNFILTERED_LIST,
      SEEDED_BATCH,
      1,
    ],
  ] as const)(
    '%s: the seed paints and nothing is asked until the city settles, then one list call and one batch call',
    async (_case, settleGeo, list, batch, firstRowId) => {
      const api = spyOnRequests({ kind: 'deferred' })
      const queryClient = renderHomeList({ seeded: true })

      expectSeededRowsPainted()
      expect(document.querySelector('.animate-spin')).toBeNull()
      await settle(queryClient)
      expect(api.requests).toContain('GET /api/geo')
      expect(api.lists()).toEqual([])
      expect(api.batches()).toEqual([])
      expect(screen.getByTestId('show-card-1')).toHaveAttribute(
        'data-save',
        'pending'
      )

      await settleGeo(api)
      await afterTheBatch(api, queryClient)

      expect(api.lists()).toEqual([list])
      expect(api.batches()).toEqual([batch])
      expect(screen.getByTestId(`show-card-${firstRowId}`)).toHaveAttribute(
        'data-save',
        'ready'
      )
    }
  )

  it.each([
    ['city found', { kind: 'answers', geo: OMAHA }, OMAHA_LIST, OMAHA_BATCH],
    ['no city', { kind: 'answers', geo: null }, UNFILTERED_LIST, SEEDED_BATCH],
    ['geo fails', { kind: 'fails' }, UNFILTERED_LIST, SEEDED_BATCH],
  ] as const)(
    '%s: one list call and one batch call',
    async (_case, geo, list, batch) => {
      const api = spyOnRequests(geo)
      const queryClient = renderHomeList({ seeded: true })

      expectSeededRowsPainted()
      await afterTheBatch(api, queryClient)

      expect(api.lists()).toEqual([list])
      expect(api.batches()).toEqual([batch])
    }
  )

  it('a failed refresh keeps the seeded rows and still fetches their hearts', async () => {
    const api = spyOnRequests(
      { kind: 'answers', geo: null },
      { listFails: true }
    )
    const queryClient = renderHomeList({ seeded: true })
    await afterTheBatch(api, queryClient)

    expect(api.lists()).toEqual([UNFILTERED_LIST])
    expect(api.batches()).toEqual([SEEDED_BATCH])
    expectSeededRowsPainted()
    expect(screen.queryByText('Unable to load shows.')).toBeNull()
  })

  it.each([
    ['on the seeded key', { kind: 'answers', geo: null }, UNFILTERED_LIST],
    ['after the city moved the key', { kind: 'answers', geo: OMAHA }, OMAHA_LIST],
  ] as const)(
    'a refresh that fails %s does not hold the hearts through its retries',
    async (_case, geo, list) => {
      const api = spyOnRequests(geo, { listFails: true })
      const queryClient = renderHomeList({ seeded: true, appRetries: true })

      // The first attempt has failed and its retry is pending.
      await waitFor(() => expect(api.batches()).toEqual([SEEDED_BATCH]))
      expect(api.lists()).toEqual([list])
      expect(queryClient.isFetching()).toBeGreaterThan(0)
      expectSeededRowsPainted()

      await queryClient.cancelQueries()
    }
  )

  // The path the signed-in nearby list takes too: no seed, so nothing waits.
  // An unseeded signed-out load therefore still asks twice when geo names a
  // city, as it did before.
  it('with no seed, the rows and their hearts are fetched at once, and again for a city', async () => {
    const api = spyOnRequests({ kind: 'deferred' })
    const queryClient = renderHomeList({ seeded: false })
    await afterTheBatch(api, queryClient)

    expect(api.lists()).toEqual([UNFILTERED_LIST])
    expect(api.batches()).toEqual([SEEDED_BATCH])
    expect(screen.getByTestId('show-card-1')).toHaveAttribute(
      'data-save',
      'ready'
    )

    await api.answerGeo({ geo: OMAHA })
    await waitFor(() => expect(api.batches()).toHaveLength(2))
    await settle(queryClient)
    expect(api.lists()).toEqual([UNFILTERED_LIST, OMAHA_LIST])
    expect(api.batches()).toEqual([SEEDED_BATCH, OMAHA_BATCH])
  })
})
