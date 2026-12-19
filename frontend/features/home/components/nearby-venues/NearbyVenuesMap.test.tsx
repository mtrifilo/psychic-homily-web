import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { act, render, screen } from '@testing-library/react'
import {
  loadStubMap,
  onlyStubMap,
  resetStubMaps,
  stubMaps,
} from '@/test/miniAtlasMapStub'
import { renderedCircle } from '@/test/renderedCircles'
import { venueFixture } from '@/test/venueFixture'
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

const venue = venueFixture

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

  it('keeps the tooltip inside the map near its edges', () => {
    const onHoverMark = vi.fn()
    const { rerender } = renderMap(onHoverMark)
    const map = onlyStubMap()
    loadStubMap(map)
    const root = screen.getByTestId('nearby-venues-canvas').parentElement as HTMLElement
    Object.defineProperty(root, 'clientWidth', { value: 358, configurable: true })
    const hoverAt = (x: number, y: number) => {
      act(() => map.fire(`mouseleave:${MARKS_LAYER_ID}`))
      act(() =>
        map.fire(`mousemove:${MARKS_LAYER_ID}`, {
          features: [{ id: 1, geometry: { type: 'Point', coordinates: [x, y] } }],
        }),
      )
      rerender(
        <NearbyVenuesMap marks={MARKS} openingBounds={BOUNDS} hoveredMarkId={1} onHoverMark={onHoverMark} />,
      )
      return screen.getByTestId('nearby-venues-tooltip').dataset.placement
    }

    expect(hoverAt(180, 150)).toBe('center')
    expect(hoverAt(20, 150)).toBe('start')
    expect(hoverAt(340, 150)).toBe('end')
    expect(hoverAt(180, 20)).toBe('center-below')
  })

  describe('with sizes measured', () => {
    // The test setup's ResizeObserver never reports; this one reports when
    // told, for the nodes it was given.
    const observed: { node: Element; report: () => void }[] = []
    const realObserver = window.ResizeObserver
    class ReportingObserver {
      constructor(private callback: ResizeObserverCallback) {}
      observe(node: Element) {
        observed.push({ node, report: () => this.callback([], this as unknown as ResizeObserver) })
      }
      unobserve() {}
      disconnect() {}
    }
    beforeEach(() => {
      observed.length = 0
      window.ResizeObserver = ReportingObserver as unknown as typeof ResizeObserver
    })
    afterEach(() => {
      window.ResizeObserver = realObserver
    })

    // A room drawn at map pixel (100, 250): the stub projects [lng, lat] to
    // the same pixels.
    const LOW_MARKS = venueMarks(
      placeRooms([
        venue(7, { name: 'Low Room', street_latitude: 250, street_longitude: 100, upcoming_show_count: 3 }),
      ]),
    )

    it('pans a mark the opened card would cover, once, keyed on the mark', () => {
      const { rerender } = render(
        <NearbyVenuesMap marks={LOW_MARKS} openingBounds={null} hoveredMarkId={null} onHoverMark={vi.fn()} />,
      )
      const map = onlyStubMap()
      Object.defineProperties(map.options.container as HTMLElement, {
        clientWidth: { value: 358 },
        clientHeight: { value: 280 },
      })
      loadStubMap(map)

      map.rendered[MARKS_LAYER_ID] = [renderedCircle({ x: 100, y: 250, id: 7 })]
      act(() => map.fire('click', { point: { x: 100, y: 250 } }))
      const card = screen.getByTestId('nearby-venues-card')
      Object.defineProperty(card, 'offsetHeight', { value: 100, configurable: true })
      act(() => observed.filter((o) => o.node === card).forEach((o) => o.report()))

      // Credit unmeasured here (0), so the card covers 8 + 100px from the
      // bottom: the mark must rise to 280 - 108 - 16 = 156.
      expect(map.panBy).toHaveBeenCalledTimes(1)
      expect(map.panBy.mock.calls[0][0]).toEqual([0, 250 - 156])

      // A later change in the card's size does not pull the map back.
      Object.defineProperty(card, 'offsetHeight', { value: 120, configurable: true })
      act(() => observed.filter((o) => o.node === card).forEach((o) => o.report()))
      rerender(
        <NearbyVenuesMap marks={LOW_MARKS} openingBounds={null} hoveredMarkId={null} onHoverMark={vi.fn()} />,
      )
      expect(map.panBy).toHaveBeenCalledTimes(1)
    })

    it('closes the card on Escape wherever focus is', () => {
      render(
        <NearbyVenuesMap marks={LOW_MARKS} openingBounds={null} hoveredMarkId={null} onHoverMark={vi.fn()} />,
      )
      const map = onlyStubMap()
      loadStubMap(map)
      map.rendered[MARKS_LAYER_ID] = [renderedCircle({ x: 100, y: 250, id: 7 })]
      act(() => map.fire('click', { point: { x: 100, y: 250 } }))
      expect(screen.getByTestId('nearby-venues-card')).toBeInTheDocument()

      // An Escape another layer (a popover over the map) already handled
      // closes that layer only.
      act(() => {
        const handled = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true })
        handled.preventDefault()
        document.body.dispatchEvent(handled)
      })
      expect(screen.getByTestId('nearby-venues-card')).toBeInTheDocument()

      act(() => {
        document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
      })
      expect(screen.queryByTestId('nearby-venues-card')).not.toBeInTheDocument()
    })
  })
})
