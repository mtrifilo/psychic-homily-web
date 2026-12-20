import { describe, it, expect, beforeEach, afterEach } from 'vitest'
import { act, screen, waitFor } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/mocks/server'
import { TEST_API_BASE } from '@/test/mocks/handlers'
import type { QueryClient } from '@tanstack/react-query'
import { renderWithProviders } from '@/test/utils'
import { LatestRadioShows, type LatestRadioShowsVariant } from './LatestRadioShows'

// Network-level: the real station hooks run against MSW, so a request counted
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

let requests: string[] = []

function recordRadioRequests() {
  server.use(
    http.get(`${TEST_API_BASE}/radio-stations/:slug/episodes`, ({ request, params }) => {
      const url = new URL(request.url)
      requests.push(url.pathname + url.search)
      // Only the fields the section reads.
      const episodes =
        params.slug === 'wfmu'
          ? [{ show_name: 'Strength Through Failure', artist_preview: [] }]
          : []
      return HttpResponse.json({ episodes, total: episodes.length })
    }),
    http.get(`${TEST_API_BASE}/radio-stations/:slug/now-playing`, ({ request, params }) => {
      requests.push(new URL(request.url).pathname)
      return HttpResponse.json({ on_air: params.slug === 'kexp' })
    })
  )
}

/** Gives a request that was going to fire time to reach MSW. The cache check
 *  in radioQueries is the timing-independent half of each "no request" test. */
async function settle() {
  await act(async () => {
    await new Promise(resolve => setTimeout(resolve, 50))
  })
}

/** Every radio query the section registered: each must sit idle, never
 *  having fetched, until the section nears the viewport. Read from the cache,
 *  so it does not depend on how long a request takes to reach MSW. */
function radioQueries(queryClient: QueryClient) {
  return queryClient
    .getQueryCache()
    .getAll()
    .filter(query => query.queryKey[0] === 'radio-stations')
}

const EXPECTED_REQUESTS = [
  '/radio-stations/kexp/episodes?limit=1',
  '/radio-stations/kexp/now-playing',
  '/radio-stations/nts-radio/episodes?limit=1',
  '/radio-stations/nts-radio/now-playing',
  '/radio-stations/wfmu/episodes?limit=1',
  '/radio-stations/wfmu/now-playing',
]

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
      recordRadioRequests()
    })

    afterEach(() => {
      window.IntersectionObserver = OriginalIO
    })

    it('makes no station request before the section nears the viewport, but renders the shell', async () => {
      const { queryClient } = renderWithProviders(
        <LatestRadioShows variant={variant} />
      )

      const queries = radioQueries(queryClient)
      expect(queries).toHaveLength(6)
      for (const query of queries) {
        expect(query.state.fetchStatus).toBe('idle')
        expect(query.state.dataUpdatedAt).toBe(0)
      }
      await settle()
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
      renderWithProviders(<LatestRadioShows variant={variant} />)
      intersect(false)
      await settle()

      expect(requests).toEqual([])
    })

    it('makes the six station requests once it nears the viewport and fills the shell in', async () => {
      renderWithProviders(<LatestRadioShows variant={variant} />)
      await settle()
      expect(requests).toEqual([])

      intersect(true)

      await waitFor(() => expect(requests).toHaveLength(6))
      expect([...requests].sort()).toEqual(EXPECTED_REQUESTS)
      expect(
        await screen.findByRole('link', { name: /Strength Through Failure/ })
      ).toHaveAttribute('href', '/radio/wfmu')
    })
  }
)
