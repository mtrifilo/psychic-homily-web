import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { act, screen } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/mocks/server'
import { TEST_API_BASE } from '@/test/mocks/handlers'
import type { QueryClient } from '@tanstack/react-query'
import { renderWithProviders } from '@/test/utils'
import type {
  RadioNowPlaying,
  RadioStationEpisodeRow,
  RadioStationPreview,
} from '@/features/radio/types'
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

/** Every previews request the section made, path and query. The fetch spy in
 *  the one-request test catches any other request. */
let requests: string[] = []

// Fixtures carry only the fields the section reads.
const nowPlaying = (on_air: boolean) => ({ on_air }) as RadioNowPlaying

const episode = (show_name: string, artists: string[] = []) =>
  ({
    show_name,
    artist_preview: artists.map(artist_name => ({
      artist_name,
      artist_id: null,
      artist_slug: null,
    })),
  }) as RadioStationEpisodeRow

function okEntry(
  slug: string,
  overrides: Partial<RadioStationPreview> = {}
): RadioStationPreview {
  return {
    slug,
    status: 'ok',
    latest_episode: null,
    latest_episode_status: 'ok',
    now_playing: nowPlaying(false),
    now_playing_status: 'ok',
    ...overrides,
  }
}

/** A station the server could not look up: both halves repeat its status. */
function failedEntry(
  slug: string,
  status: RadioStationPreview['status']
): RadioStationPreview {
  return okEntry(slug, {
    status,
    latest_episode_status: status,
    now_playing: null,
    now_playing_status: status,
  })
}

/** KEXP on air with no episode, WFMU with an episode, NTS off air. */
const DEFAULT_ENTRIES: RadioStationPreview[] = [
  okEntry('kexp', { now_playing: nowPlaying(true) }),
  okEntry('wfmu', { latest_episode: episode('Strength Through Failure') }),
  okEntry('nts-radio'),
]

/** Answers the previews read with `entries`; the last call wins. */
function answerPreviews(entries: RadioStationPreview[]) {
  server.use(
    http.get(`${TEST_API_BASE}/radio/station-previews`, ({ request }) => {
      const url = new URL(request.url)
      requests.push(url.pathname + url.search)
      return HttpResponse.json({ stations: entries })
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
      answerPreviews(DEFAULT_ENTRIES)
    })

    afterEach(() => {
      window.IntersectionObserver = OriginalIO
      vi.restoreAllMocks()
    })

    /** Renders the section near the viewport with KEXP answering `kexp` and
     *  the other stations their defaults. */
    function renderWithKexp(kexp: RadioStationPreview) {
      answerPreviews([kexp, DEFAULT_ENTRIES[1], DEFAULT_ENTRIES[2]])
      renderWithProviders(<LatestRadioShows variant={variant} />)
      intersect(true)
    }

    it('makes no station request before the section nears the viewport, but renders the shell', async () => {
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
      // Counts every fetch, radio or not, not just previews requests.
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
      renderWithKexp(failedEntry('kexp', 'not_found'))

      await screen.findByRole('link', { name: /Strength Through Failure/ })
      const kexp = stationLink('KEXP')
      expect(kexp).not.toHaveAccessibleName(/live now|latest/i)
      expect(kexp).toHaveTextContent('Seattle')
      expect(kexp).not.toHaveTextContent(/not.?found|error/i)
      expect(screen.queryByText(/not.?found|error|timeout/i)).toBeNull()
    })

    it('still shows the episode when only now-playing timed out, with no live mark', async () => {
      renderWithKexp(
        okEntry('kexp', {
          latest_episode: episode('Early', ['Stereolab']),
          now_playing: null,
          now_playing_status: 'timeout',
        })
      )

      const kexp = await screen.findByRole('link', { name: /^KEXP\b.*Early/ })
      expect(kexp).toHaveTextContent('Early')
      expect(kexp).toHaveAccessibleName(/with Stereolab/)
      expect(kexp).not.toHaveAccessibleName(/live now/)
      expect(screen.queryByText(/timeout|error/i)).toBeNull()
    })

    it('ignores data a station or half carries with a status other than ok', async () => {
      answerPreviews([
        okEntry('kexp', {
          latest_episode: episode('Stale Episode'),
          latest_episode_status: 'error',
          now_playing: nowPlaying(true),
          now_playing_status: 'timeout',
        }),
        okEntry('wfmu', {
          status: 'timeout',
          latest_episode: episode('Strength Through Failure'),
          now_playing: nowPlaying(true),
        }),
        okEntry('nts-radio', { latest_episode: episode('Late Junction') }),
      ])
      renderWithProviders(<LatestRadioShows variant={variant} />)
      intersect(true)

      await screen.findByRole('link', { name: /Late Junction/ })
      for (const station of ['KEXP', 'WFMU']) {
        expect(stationLink(station)).not.toHaveAccessibleName(/live now|latest/i)
      }
      expect(screen.queryByText(/Stale Episode|Strength Through Failure/)).toBeNull()
    })

    it('renders a station with no aired episode (null with status ok) as its shell', async () => {
      renderWithKexp(
        okEntry('kexp', { latest_episode: null, now_playing: nowPlaying(true) })
      )

      const kexp = await screen.findByRole('link', { name: /^KEXP\b.*live now/ })
      expect(kexp).not.toHaveAccessibleName(/latest/i)
      expect(kexp).toHaveTextContent('Seattle')
    })
  }
)
