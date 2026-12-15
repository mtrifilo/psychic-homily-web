import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import {
  loadStubMap,
  onlyStubMap,
  resetStubMaps,
  stubMaps,
} from '@/test/miniAtlasMapStub'
import { renderedCircle } from '@/test/renderedCircles'
import type { VenueWithShowCount } from '@/features/venues/types'
import { placeRooms, venueMarks } from '../../nearbyVenues'
import NearbyVenuesMap from './NearbyVenuesMap'
import { MARKS_LAYER_ID } from './nearbyVenuesMapLayers'

vi.mock('maplibre-gl', async () =>
  (await import('@/test/miniAtlasMapStub')).maplibreStubModule(),
)

let isDark = false
vi.mock('@/components/graph/graphPalette', () => ({
  useGraphPalette: () => ({
    isDark,
    primary: isDark ? '#e89960' : '#d2541b',
    labelText: isDark ? '#eee7d9' : '#1a1714',
    labelHalo: isDark ? '#0d0805' : '#f4f1ea',
  }),
}))

function venue(id: number, overrides: Partial<VenueWithShowCount>): VenueWithShowCount {
  return {
    id,
    slug: `v-${id}`,
    name: `Venue ${id}`,
    city: 'Phoenix',
    state: 'AZ',
    address: '1 Main St',
    verified: true,
    upcoming_show_count: 0,
    latitude: 33.4484,
    longitude: -112.074,
    created_at: '',
    updated_at: '',
    ...overrides,
  }
}

const MARKS = venueMarks(
  placeRooms([
    venue(1, { name: 'Crescent Ballroom', street_latitude: 33.45, street_longitude: -112.07, upcoming_show_count: 64 }),
    venue(2, { name: 'Last Exit Live', upcoming_show_count: 12 }),
  ]),
)
const BOUNDS: [[number, number], [number, number]] = [
  [-112.08, 33.44],
  [-112.06, 33.46],
]

function renderMap(onHoverMark = vi.fn(), hoveredMarkId: number | null = null) {
  return render(
    <NearbyVenuesMap
      marks={MARKS}
      openingBounds={BOUNDS}
      hoveredMarkId={hoveredMarkId}
      onHoverMark={onHoverMark}
    />,
  )
}

beforeEach(() => {
  resetStubMaps()
  isDark = false
})

describe('NearbyVenuesMap', () => {
  it('draws the street style of the app theme, zoom buttons top right', () => {
    renderMap()
    const map = onlyStubMap()
    const style = map.options.style as { layers: { id: string; paint?: Record<string, unknown> }[] }
    expect(JSON.stringify(style.layers.find((l) => l.id === 'ph-background')?.paint)).toContain('#f4f1ea')
    expect(map.controls.map((c) => c.position)).toEqual(['bottom-left', 'top-right'])
    expect(screen.getByTestId('nearby-venues-canvas')).not.toHaveClass('dark')
  })

  it('builds a fresh dark map when the app turns dark', () => {
    const { rerender } = renderMap()
    isDark = true
    rerender(
      <NearbyVenuesMap marks={MARKS} openingBounds={BOUNDS} hoveredMarkId={null} onHoverMark={vi.fn()} />,
    )
    expect(stubMaps).toHaveLength(2)
    expect(stubMaps[0].remove).toHaveBeenCalled()
    expect(screen.getByTestId('nearby-venues-canvas')).toHaveClass('dark')
  })

  it('opens on the bounds it is handed, no closer than a block or two', () => {
    renderMap()
    const map = onlyStubMap()
    loadStubMap(map)
    expect(map.fitBounds).toHaveBeenCalledWith(BOUNDS, expect.objectContaining({ maxZoom: 14 }))
  })

  it('opens a room’s card on a click, flags it selected, and closes it', () => {
    renderMap()
    const map = onlyStubMap()
    loadStubMap(map)

    map.rendered[MARKS_LAYER_ID] = [renderedCircle({ x: 50, y: 50, id: 1 })]
    act(() => map.fire('click', { point: { x: 50, y: 50 } }))

    expect(screen.getByRole('group', { name: 'Crescent Ballroom' })).toBeInTheDocument()
    const lastData = map.setData.mock.calls.at(-1)![0] as GeoJSON.FeatureCollection
    expect(lastData.features.find((f) => f.properties?.isSelected)?.properties?.id).toBe(1)

    act(() => screen.getByRole('button', { name: 'Close Crescent Ballroom' }).click())
    expect(screen.queryByTestId('nearby-venues-card')).not.toBeInTheDocument()
  })

  it('opens a counted mark’s card listing its rooms', () => {
    renderMap()
    const map = onlyStubMap()
    loadStubMap(map)

    map.rendered[MARKS_LAYER_ID] = [renderedCircle({ x: 80, y: 80, id: -2 })]
    act(() => map.fire('click', { point: { x: 80, y: 80 } }))

    expect(screen.getByText('1 room at the Phoenix city centre')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Last Exit Live' })).toHaveAttribute('href', '/venues/v-2')
  })

  it('names a mark the pointer is on in a tooltip, and not one hovered from the list', () => {
    const onHoverMark = vi.fn()
    const { rerender } = renderMap(onHoverMark)
    const map = onlyStubMap()
    loadStubMap(map)

    act(() =>
      map.fire(`mousemove:${MARKS_LAYER_ID}`, {
        features: [{ id: 1, geometry: { type: 'Point', coordinates: [120, 90] } }],
      }),
    )
    expect(onHoverMark).toHaveBeenLastCalledWith(1)
    rerender(
      <NearbyVenuesMap marks={MARKS} openingBounds={BOUNDS} hoveredMarkId={1} onHoverMark={onHoverMark} />,
    )
    expect(screen.getByTestId('nearby-venues-tooltip')).toHaveTextContent('Crescent Ballroom')

    act(() => map.fire(`mouseleave:${MARKS_LAYER_ID}`))
    rerender(
      <NearbyVenuesMap marks={MARKS} openingBounds={BOUNDS} hoveredMarkId={-2} onHoverMark={onHoverMark} />,
    )
    expect(screen.queryByTestId('nearby-venues-tooltip')).not.toBeInTheDocument()
    expect(map.setFeatureState).toHaveBeenLastCalledWith({ source: 'rooms', id: -2 }, { hover: true })
  })
})
