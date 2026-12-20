import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import type { ShowResponse } from '../types'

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
  HOME_UPCOMING_FIRST_SCREEN_KEY,
  SHOW_CITIES_FIRST_SCREEN_KEY,
} from '../api'
import { useHomeShowCitySelection } from '../hooks/useHomeShowCitySelection'
import { HomeShowList } from './HomeShowList'
import { HomeShowListView } from './HomeShowListView'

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
const UNFILTERED_LIST = 'GET /shows/upcoming?limit=5'
const OMAHA_LIST = 'GET /shows/upcoming?limit=5&cities=Omaha%2CNE'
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
  let answerGeo: (body: unknown) => void = () => {}
  let failGeo: (error: unknown) => void = () => {}
  vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
    const url = new URL(String(input), 'http://localhost')
    const method = init?.method ?? 'GET'
    const body = init?.body ? ` ${String(init.body)}` : ''
    requests.push(`${method} ${url.pathname}${url.search}${body}`)
    if (url.pathname === '/api/geo') {
      if (geo.kind === 'answers') return json({ geo: geo.geo })
      if (geo.kind === 'fails') throw new TypeError('Failed to fetch')
      return new Promise<Response>((resolve, reject) => {
        answerGeo = answer => resolve(json(answer))
        failGeo = reject
      })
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
      act(async () => {
        answerGeo(answer)
      }),
    timeOutGeo: () =>
      act(async () => {
        failGeo(new DOMException('The operation timed out.', 'TimeoutError'))
      }),
  }
}

function renderWithClient(ui: ReactNode, { seeded }: { seeded: boolean }) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  if (seeded) {
    // What `seedFirstScreen` writes for the anonymous home, `updatedAt: 0`
    // included, so this is what a hydrating browser starts from.
    queryClient.setQueryData(
      HOME_UPCOMING_FIRST_SCREEN_KEY,
      listPage(seededRows),
      { updatedAt: 0 }
    )
    queryClient.setQueryData(SHOW_CITIES_FIRST_SCREEN_KEY, citiesPayload, {
      updatedAt: 0,
    })
  }
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return render(ui, { wrapper })
}

/** Lets every in-flight request and the renders it causes finish. */
async function settle() {
  await act(async () => {
    await new Promise(resolve => setTimeout(resolve, 50))
  })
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

  it('paints the seed and asks for neither rows nor hearts until the city settles', async () => {
    const api = spyOnRequests({ kind: 'deferred' })
    renderWithClient(<HomeShowList />, { seeded: true })

    expectSeededRowsPainted()
    expect(document.querySelector('.animate-spin')).toBeNull()
    await settle()

    expect(api.requests).toContain('GET /api/geo')
    expect(api.lists()).toEqual([])
    expect(api.batches()).toEqual([])
    expectSeededRowsPainted()
    expect(screen.getByTestId('show-card-1')).toHaveAttribute(
      'data-save',
      'pending'
    )

    await api.answerGeo({ geo: OMAHA })
    await waitFor(() => expect(api.batches()).toHaveLength(1))
    await settle()

    expect(api.lists()).toEqual([OMAHA_LIST])
    expect(api.batches()).toEqual([OMAHA_BATCH])
    expect(screen.getByTestId('show-card-11')).toHaveAttribute(
      'data-save',
      'ready'
    )
  })

  it.each([
    ['city found', { kind: 'answers', geo: OMAHA }, OMAHA_LIST, OMAHA_BATCH],
    ['no city', { kind: 'answers', geo: null }, UNFILTERED_LIST, SEEDED_BATCH],
    ['geo fails', { kind: 'fails' }, UNFILTERED_LIST, SEEDED_BATCH],
  ] as const)(
    '%s: one list call and one batch call',
    async (_case, geo, list, batch) => {
      const api = spyOnRequests(geo)
      renderWithClient(<HomeShowList />, { seeded: true })

      expectSeededRowsPainted()
      await waitFor(() => expect(api.batches()).toHaveLength(1))
      await settle()

      expect(api.lists()).toEqual([list])
      expect(api.batches()).toEqual([batch])
    }
  )

  it('geo slow until its deadline: the seed paints, then one list call and one batch call', async () => {
    const api = spyOnRequests({ kind: 'deferred' })
    renderWithClient(<HomeShowList />, { seeded: true })
    await settle()
    expect(api.lists()).toEqual([])
    expectSeededRowsPainted()

    await api.timeOutGeo()
    await waitFor(() => expect(api.batches()).toHaveLength(1))
    await settle()

    expect(api.lists()).toEqual([UNFILTERED_LIST])
    expect(api.batches()).toEqual([SEEDED_BATCH])
    expectSeededRowsPainted()
  })

  it('a failed refresh keeps the seeded rows and still fetches their hearts', async () => {
    const api = spyOnRequests(
      { kind: 'answers', geo: null },
      { listFails: true }
    )
    renderWithClient(<HomeShowList />, { seeded: true })
    await waitFor(() => expect(api.batches()).toHaveLength(1))
    await settle()

    expect(api.lists()).toEqual([UNFILTERED_LIST])
    expect(api.batches()).toEqual([SEEDED_BATCH])
    expectSeededRowsPainted()
    expect(screen.queryByText('Unable to load shows.')).toBeNull()
  })

  it('with no seed it fetches the rows at once rather than waiting on geo', async () => {
    const api = spyOnRequests({ kind: 'deferred' })
    renderWithClient(<HomeShowList />, { seeded: false })

    await waitFor(() =>
      expect(screen.getByTestId('show-card-1')).toBeInTheDocument()
    )
    expect(api.lists()).toEqual([UNFILTERED_LIST])
    // The hearts still wait for the rows the settled city will keep.
    expect(api.batches()).toEqual([])

    await api.timeOutGeo()
    await waitFor(() => expect(api.batches()).toHaveLength(1))
    await settle()
    expect(api.batches()).toEqual([SEEDED_BATCH])
  })

  it('a list that does not opt in revalidates and batches on mount, as before', async () => {
    function UnheldList() {
      return <HomeShowListView selection={useHomeShowCitySelection()} />
    }
    const api = spyOnRequests({ kind: 'deferred' })
    renderWithClient(<UnheldList />, { seeded: true })
    await waitFor(() => expect(api.batches()).toHaveLength(1))
    await settle()

    expect(api.lists()).toEqual([UNFILTERED_LIST])
    expect(api.batches()).toEqual([SEEDED_BATCH])
  })
})
