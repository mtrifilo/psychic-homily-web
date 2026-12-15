import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import * as Sentry from '@sentry/nextjs'
import { resetStubMaps, stubMapOptions, stubMaps } from '@/test/miniAtlasMapStub'
import { ErrorProbe } from '@/test/ErrorProbe'
import { resetAtlasMapLatchesForTest } from '@/features/scenes/components/atlasMapHealth'
import type { VenueWithShowCount } from '@/features/venues/types'
import { placeRooms, venueMarks } from '../../nearbyVenues'
import { NearbyVenuesMapPane } from './NearbyVenuesMapPane'

// The real map module, through `next/dynamic`, on a MapLibre stub.
vi.mock('maplibre-gl', async () =>
  (await import('@/test/miniAtlasMapStub')).maplibreStubModule(),
)
vi.mock('@/components/graph/graphPalette', () => ({
  useGraphPalette: () => ({ isDark: false, primary: '#d2541b', labelText: '#1a1714', labelHalo: '#f4f1ea' }),
}))

const PHOENIX = { city: 'Phoenix', state: 'AZ' }
const ROOM: VenueWithShowCount = {
  id: 1,
  slug: 'crescent-ballroom',
  name: 'Crescent Ballroom',
  city: 'Phoenix',
  state: 'AZ',
  address: '1 Main St',
  verified: true,
  upcoming_show_count: 64,
  street_latitude: 33.45,
  street_longitude: -112.07,
  created_at: '',
  updated_at: '',
}
const MARKS = venueMarks(placeRooms([ROOM]))

/** Reports every observed node as on screen at once. */
class OnScreenObserver {
  constructor(private callback: IntersectionObserverCallback) {}
  observe() {
    this.callback(
      [{ isIntersecting: true } as IntersectionObserverEntry],
      this as unknown as IntersectionObserver,
    )
  }
  unobserve() {}
  disconnect() {}
  takeRecords(): IntersectionObserverEntry[] {
    return []
  }
}

function mountPane(reachedRoute: unknown[] = []) {
  const view = render(
    <ErrorProbe onCaught={(error) => reachedRoute.push(error)}>
      <NearbyVenuesMapPane
        city={PHOENIX}
        marks={MARKS}
        openingBounds={null}
        hoveredMarkId={null}
        onHoverMark={vi.fn()}
      />
    </ErrorProbe>,
  )
  return { ...view, reachedRoute }
}

describe('NearbyVenuesMapPane', () => {
  const realObserver = window.IntersectionObserver
  let quiet: ReturnType<typeof vi.spyOn>

  beforeEach(() => {
    resetStubMaps()
    resetAtlasMapLatchesForTest()
    vi.mocked(Sentry.captureException).mockClear()
    quiet = vi.spyOn(console, 'error').mockImplementation(() => {})
  })
  afterEach(() => {
    window.IntersectionObserver = realObserver
    quiet.mockRestore()
  })

  it('holds its final size and builds no map until it nears the viewport', () => {
    // The test setup's observer never reports an intersection.
    mountPane()
    expect(screen.getByTestId('nearby-venues-map')).toHaveClass('h-[280px]', 'lg:h-[360px]')
    expect(stubMaps).toHaveLength(0)
  })

  it('builds the map once the box is near the viewport', async () => {
    window.IntersectionObserver = OnScreenObserver as unknown as typeof IntersectionObserver
    mountPane()
    await screen.findByTestId('nearby-venues-canvas')
    expect(stubMaps).toHaveLength(1)
  })

  it('says the map is unavailable in its box, links every room, and reports once', async () => {
    window.IntersectionObserver = OnScreenObserver as unknown as typeof IntersectionObserver
    stubMapOptions.grantContext = false
    const first = mountPane()

    await screen.findByTestId('nearby-venues-map-unavailable')
    expect(screen.getByText('The map is unavailable on this device.')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'All venues in Phoenix →' })).toHaveAttribute(
      'href',
      '/venues?cities=Phoenix%2CAZ',
    )
    expect(first.reachedRoute).toEqual([])
    expect(Sentry.captureException).toHaveBeenCalledTimes(1)
    expect(Sentry.captureException).toHaveBeenCalledWith(expect.any(Error), {
      tags: { atlas_map_failure: 'context-refused', section: 'home-nearby-venues' },
    })

    // Another mount in the same page load (another city, the section shown
    // again) builds no map and reports nothing more.
    stubMapOptions.grantContext = true
    first.unmount()
    mountPane(first.reachedRoute)
    expect(screen.getByTestId('nearby-venues-map-unavailable')).toBeInTheDocument()
    expect(stubMaps).toHaveLength(1)
    expect(Sentry.captureException).toHaveBeenCalledTimes(1)
  })
})
