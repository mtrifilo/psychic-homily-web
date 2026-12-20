import { describe, it, expect, beforeEach, afterEach } from 'vitest'
import { act, screen, waitFor } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { server } from '@/test/mocks/server'
import { TEST_API_BASE } from '@/test/mocks/handlers'
import { renderWithProviders } from '@/test/utils'
import { LatestRadioShows, type LatestRadioShowsVariant } from './LatestRadioShows'

// Network-level: the real station hooks run against MSW, so a request counted
// here is a request the browser would make.

let ioCallback: IntersectionObserverCallback | null = null

class ControllableIO {
  constructor(cb: IntersectionObserverCallback) {
    ioCallback = cb
  }
  observe() {}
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
      requests.push(new URL(request.url).pathname + new URL(request.url).search)
      return HttpResponse.json({
        episodes:
          params.slug === 'wfmu'
            ? [
                {
                  id: 1,
                  title: null,
                  air_date: '2026-07-03',
                  starts_at: null,
                  ends_at: null,
                  play_count: 12,
                  archive_url: null,
                  show_id: 7,
                  show_name: 'Strength Through Failure',
                  show_slug: 'strength-through-failure',
                  station_id: 3,
                  station_name: 'WFMU',
                  station_slug: 'wfmu',
                  artist_preview: [],
                },
              ]
            : [],
        total: params.slug === 'wfmu' ? 1 : 0,
      })
    }),
    http.get(`${TEST_API_BASE}/radio-stations/:slug/now-playing`, ({ request, params }) => {
      requests.push(new URL(request.url).pathname)
      return HttpResponse.json({ on_air: params.slug === 'kexp' })
    })
  )
}

/** Lets mount effects, the observer fallback microtask and any queued query
 *  run, so a request that was going to fire has fired. */
async function settle() {
  await act(async () => {
    await new Promise(resolve => setTimeout(resolve, 50))
  })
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
      requests = []
      window.IntersectionObserver =
        ControllableIO as unknown as typeof IntersectionObserver
      recordRadioRequests()
    })

    afterEach(() => {
      window.IntersectionObserver = OriginalIO
    })

    it('makes no station request before the section nears the viewport, but renders the shell', async () => {
      renderWithProviders(<LatestRadioShows variant={variant} />)
      await settle()

      expect(requests).toEqual([])
      expect(
        screen.getByRole('heading', { name: /latest radio shows/i })
      ).toBeInTheDocument()
      expect(screen.getByRole('link', { name: /^KEXP/ })).toHaveAttribute(
        'href',
        '/radio/kexp'
      )
      expect(screen.getByRole('link', { name: /^WFMU/ })).toHaveAttribute(
        'href',
        '/radio/wfmu'
      )
      expect(screen.getByRole('link', { name: /^NTS/ })).toHaveAttribute(
        'href',
        '/radio/nts-radio'
      )
    })

    it('makes no station request for a non-intersecting observer entry', async () => {
      renderWithProviders(<LatestRadioShows variant={variant} />)
      await settle()
      intersect(false)
      await settle()

      expect(requests).toEqual([])
    })

    it('makes the six station requests once it nears the viewport and fills the shell in', async () => {
      const { container } = renderWithProviders(
        <LatestRadioShows variant={variant} />
      )
      await settle()
      expect(requests).toEqual([])
      // Cards hold each show line's place while the read is held back.
      expect(container.querySelectorAll('[data-placeholder]')).toHaveLength(
        variant === 'cards' ? 3 : 0
      )

      intersect(true)

      await waitFor(() => expect(requests).toHaveLength(6))
      expect([...requests].sort()).toEqual(EXPECTED_REQUESTS)
      expect(
        await screen.findByRole('link', { name: /Strength Through Failure/ })
      ).toHaveAttribute('href', '/radio/wfmu')
      // WFMU's show fills its line; the stations with no episode keep theirs.
      expect(container.querySelectorAll('[data-placeholder]')).toHaveLength(
        variant === 'cards' ? 2 : 0
      )

      // Mounting is one-way: a later non-intersecting entry fetches nothing
      // more and keeps the data.
      intersect(false)
      await settle()
      expect(requests).toHaveLength(6)
      expect(
        screen.getByRole('link', { name: /Strength Through Failure/ })
      ).toBeInTheDocument()
    })
  }
)
