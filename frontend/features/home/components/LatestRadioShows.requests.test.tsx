import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { act, screen } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/mocks/server'
import { TEST_API_BASE } from '@/test/mocks/handlers'
import type { QueryClient } from '@tanstack/react-query'
import { renderWithProviders } from '@/test/utils'
import { LatestRadioShows, type LatestRadioShowsVariant } from './LatestRadioShows'

// Network-level: the real previews hook runs against MSW, so a request counted
// here is a request the browser would make.

let ioCallback: IntersectionObserverCallback | null = null
let ioRootMargin: string | undefined
let ioTarget: Element | null = null

class ControllableIO {
  constructor(cb: IntersectionObserverCallback, options?: IntersectionObserverInit) {
    ioCallback = cb
    ioRootMargin = options?.rootMargin
  }
  observe(target: Element) {
    ioTarget = target
  }
  disconnect() {}
  unobserve() {}
  takeRecords(): IntersectionObserverEntry[] {
    return []
  }
}

function intersect(isIntersecting: boolean) {
  act(() => {
    ioCallback?.(
      [{ isIntersecting } as IntersectionObserverEntry],
      {} as IntersectionObserver
    )
  })
}

// test/setup.ts installs a non-configurable IntersectionObserver, so it is
// replaced by plain assignment and restored after each test.
const OriginalIO = window.IntersectionObserver

/** Every radio request the section made, path and query. Any radio path is
 *  recorded, so a stray per-station request would show up here too. */
let requests: string[] = []

type Entry = Record<string, unknown>

// Only the fields the section reads.
function okEntry(slug: string, overrides: Entry = {}): Entry {
  return {
    slug,
    status: 'ok',
    latest_episode: null,
    latest_episode_status: 'ok',
    now_playing: { on_air: false },
    now_playing_status: 'ok',
    ...overrides,
  }
}

function failedEntry(slug: string, status: string): Entry {
  return {
    slug,
    status,
    latest_episode: null,
    latest_episode_status: status,
    now_playing: null,
    now_playing_status: status,
  }
}

const episode = (show_name: string, artists: string[] = []) => ({
  show_name,
  artist_preview: artists.map(artist_name => ({
    artist_name,
    artist_id: null,
    artist_slug: null,
  })),
})

/** KEXP on air with no episode, WFMU with an episode, NTS off air. */
const DEFAULT_ENTRIES: Entry[] = [
  okEntry('kexp', { now_playing: { on_air: true } }),
  okEntry('wfmu', { latest_episode: episode('Strength Through Failure') }),
  okEntry('nts-radio'),
]

function recordRadioRequests(entries: Entry[] = DEFAULT_ENTRIES) {
  server.use(
    http.get(`${TEST_API_BASE}/radio/station-previews`, ({ request }) => {
      const url = new URL(request.url)
      requests.push(url.pathname + url.search)
      return HttpResponse.json({ stations: entries })
    }),
    http.get(`${TEST_API_BASE}/radio-stations/*`, ({ request }) => {
      requests.push(new URL(request.url).pathname)
      return HttpResponse.json({}, { status: 500 })
    })
  )
}

/** Gives a request that was going to fire time to reach MSW. Each "no
 *  request" check pairs it with expectRadioQueryIdle, which does not wait. */
async function settle() {
  await act(async () => {
    await new Promise(resolve => setTimeout(resolve, 50))
  })
}

/** Asserts the section registered its one radio query and it has not fetched
 *  and is not fetching. Read from the cache, so unlike the MSW request log it
 *  does not depend on how long a request takes to arrive. */
function expectRadioQueryIdle(queryClient: QueryClient) {
  const queries = queryClient
    .getQueryCache()
    .getAll()
    .filter(query => query.queryKey[0] === 'radio' || query.queryKey[0] === 'radio-stations')
  expect(queries).toHaveLength(1)
  expect(queries[0].queryKey).toEqual([
    'radio',
    'station-previews',
    ['kexp', 'wfmu', 'nts-radio'],
  ])
  expect(queries[0].state.fetchStatus).toBe('idle')
  expect(queries[0].state.dataUpdatedAt).toBe(0)
}

const EXPECTED_REQUEST = '/radio/station-previews?slugs=kexp,wfmu,nts-radio'

/** The card's or row's link for a station, by the call sign its accessible
 *  name opens with. */
function stationLink(station: string) {
  return screen.getByRole('link', { name: new RegExp(`^${station}\\b`) })
}

describe.each<LatestRadioShowsVariant>(['cards', 'rows'])(
  'LatestRadioShows (%s) station requests',
  variant => {
    beforeEach(() => {
      ioCallback = null
      ioRootMargin = undefined
      ioTarget = null
      requests = []
      window.IntersectionObserver =
        ControllableIO as unknown as typeof IntersectionObserver
    })

    afterEach(() => {
      window.IntersectionObserver = OriginalIO
      vi.restoreAllMocks()
    })

    it('makes no station request before the section nears the viewport, but renders the shell', async () => {
      recordRadioRequests()
      const { queryClient } = renderWithProviders(
        <LatestRadioShows variant={variant} />
      )

      expectRadioQueryIdle(queryClient)
      await settle()
      expectRadioQueryIdle(queryClient)
      expect(requests).toEqual([])

      // The whole section, heading included, is what nears the viewport.
      const heading = screen.getByRole('heading', { name: /latest radio shows/i })
      expect(ioTarget).toBe(heading.closest('section'))
      expect(ioRootMargin).toBe('200px')
      for (const [station, slug] of [
        ['KEXP', 'kexp'],
        ['WFMU', 'wfmu'],
        ['NTS', 'nts-radio'],
      ]) {
        expect(
          screen.getByRole('link', { name: new RegExp(`^${station}`) })
        ).toHaveAttribute('href', `/radio/${slug}`)
      }
    })

    it('makes no station request for a non-intersecting observer entry', async () => {
      recordRadioRequests()
      const { queryClient } = renderWithProviders(
        <LatestRadioShows variant={variant} />
      )
      intersect(false)
      expectRadioQueryIdle(queryClient)
      await settle()
      expectRadioQueryIdle(queryClient)
      expect(requests).toEqual([])
    })

    it('makes one request for every station once it nears the viewport and fills the shell in', async () => {
      recordRadioRequests()
      // Counts every fetch, radio or not, so nothing the section starts is
      // missed by the MSW log's path filters.
      const fetchSpy = vi.spyOn(globalThis, 'fetch')
      const { queryClient } = renderWithProviders(
        <LatestRadioShows variant={variant} />
      )
      await settle()
      expectRadioQueryIdle(queryClient)
      expect(requests).toEqual([])

      intersect(true)

      expect(
        await screen.findByRole('link', { name: /Strength Through Failure/ })
      ).toHaveAttribute('href', '/radio/wfmu')
      // Long enough for any other request the render started to arrive.
      await settle()
      expect(requests).toEqual([EXPECTED_REQUEST])
      expect(fetchSpy).toHaveBeenCalledTimes(1)
      // KEXP's now-playing says on air.
      expect(stationLink('KEXP')).toHaveAccessibleName(/live now/)
      expect(stationLink('NTS')).not.toHaveAccessibleName(/live now/)
    })

    it('renders a not_found station as its editorial shell, and the others normally', async () => {
      recordRadioRequests([
        failedEntry('kexp', 'not_found'),
        DEFAULT_ENTRIES[1],
        DEFAULT_ENTRIES[2],
      ])
      renderWithProviders(<LatestRadioShows variant={variant} />)
      intersect(true)

      await screen.findByRole('link', { name: /Strength Through Failure/ })
      const kexp = stationLink('KEXP')
      expect(kexp).not.toHaveAccessibleName(/live now|latest/i)
      expect(kexp).toHaveTextContent('Seattle')
      expect(kexp).not.toHaveTextContent(/not.?found|error/i)
      expect(screen.queryByText(/not.?found|error|timeout/i)).toBeNull()
    })

    it('still shows the episode when only now-playing timed out, with no live mark', async () => {
      recordRadioRequests([
        okEntry('kexp', {
          latest_episode: episode('Early', ['Stereolab']),
          now_playing: null,
          now_playing_status: 'timeout',
        }),
        DEFAULT_ENTRIES[1],
        DEFAULT_ENTRIES[2],
      ])
      renderWithProviders(<LatestRadioShows variant={variant} />)
      intersect(true)

      const kexp = await screen.findByRole('link', { name: /^KEXP\b.*Early/ })
      expect(kexp).toHaveTextContent('Early')
      expect(kexp).toHaveAccessibleName(/with Stereolab/)
      expect(kexp).not.toHaveAccessibleName(/live now/)
      expect(screen.queryByText(/timeout|error/i)).toBeNull()
    })

    it('renders a station with no aired episode (null with status ok) as its shell', async () => {
      recordRadioRequests([
        okEntry('kexp', { latest_episode: null, now_playing: { on_air: true } }),
        DEFAULT_ENTRIES[1],
        DEFAULT_ENTRIES[2],
      ])
      renderWithProviders(<LatestRadioShows variant={variant} />)
      intersect(true)

      const kexp = await screen.findByRole('link', { name: /^KEXP\b.*live now/ })
      expect(kexp).not.toHaveAccessibleName(/latest/i)
      expect(kexp).toHaveTextContent('Seattle')
    })
  }
)
