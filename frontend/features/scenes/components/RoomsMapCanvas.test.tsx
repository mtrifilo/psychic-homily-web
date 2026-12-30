import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, act, screen } from '@testing-library/react'
import {
  loadStubMap as loadMap,
  onlyStubMap as theMap,
  resetStubMaps,
  stubMapOptions,
  stubMaps,
} from '@/test/miniAtlasMapStub'
import { ErrorProbe } from '@/test/ErrorProbe'
import { renderedCircle } from '@/test/renderedCircles'
import {
  RoomsMapCanvas,
  type RoomsMapCamera,
  type RoomsMapSetup,
} from './RoomsMapCanvas'
import type { RoomsMapLayer } from './roomsMapStyle'

// The lifecycle as the /venues pane drives it is covered end to end by
// VenueMiniAtlas.test.tsx; this file holds what a caller can vary, through
// ids and settings that pane never uses.

vi.mock('maplibre-gl', async () =>
  (await import('@/test/miniAtlasMapStub')).maplibreStubModule(),
)

const SOURCE_ID = 'spots'
const HIT_LAYER_ID = 'spot-dots'

const HIT_LAYER: RoomsMapLayer = { id: HIT_LAYER_ID, type: 'circle' }

const SETUP: RoomsMapSetup = {
  variant: 'light',
  sourceId: SOURCE_ID,
  layers: [HIT_LAYER],
  hitLayerId: HIT_LAYER_ID,
  zoomControlPosition: 'top-right',
}

const FEATURES: GeoJSON.FeatureCollection = {
  type: 'FeatureCollection',
  features: [
    {
      type: 'Feature',
      properties: { id: 5 },
      geometry: { type: 'Point', coordinates: [-87.6, 41.9] },
    },
  ],
}

const CAMERA: RoomsMapCamera = {
  key: 'a',
  bounds: [
    [-87.7, 41.8],
    [-87.6, 41.9],
  ],
  padding: { top: 10, right: 10, bottom: 40, left: 10 },
  maxZoom: 13,
}

type Props = React.ComponentProps<typeof RoomsMapCanvas>

function props(overrides: Partial<Props> = {}): Props {
  return {
    setup: SETUP,
    features: FEATURES,
    camera: CAMERA,
    hoveredId: null,
    onHover: vi.fn(),
    onSelect: vi.fn(),
    placeholder: <div data-testid="placeholder" />,
    testId: 'rooms-map',
    ...overrides,
  }
}

describe('RoomsMapCanvas', () => {
  beforeEach(() => {
    resetStubMaps()
  })

  it('puts the zoom buttons where the caller asks and the credit bottom-left', () => {
    render(<RoomsMapCanvas {...props()} />)
    const positions = theMap().controls.map((c) => c.position)
    expect(positions).toEqual(['bottom-left', 'top-right'])
  })

  it('draws the street variant it is given, and scopes a dark one onto its own chrome', () => {
    render(<RoomsMapCanvas {...props({ setup: { ...SETUP, variant: 'dark' } })} />)
    const style = theMap().options.style as {
      sources: Record<string, unknown>
      layers: { id: string; paint?: Record<string, unknown> }[]
    }
    expect(style.layers.find((l) => l.id === 'ph-background')?.paint?.['background-color']).toBe(
      '#0d0805',
    )
    expect(style.layers.at(-1)?.id).toBe(HIT_LAYER_ID)
    expect(style.sources[SOURCE_ID]).toMatchObject({ type: 'geojson', promoteId: 'id' })
    expect(screen.getByTestId('rooms-map')).toHaveClass('ph-mini-atlas', 'dark')
  })

  it('leaves a light street map on the page theme', () => {
    render(<RoomsMapCanvas {...props()} />)
    expect(screen.getByTestId('rooms-map').className).toBe('ph-mini-atlas')
  })

  it('hands every map it builds a style of its own', () => {
    const { unmount } = render(<RoomsMapCanvas {...props()} />)
    unmount()
    render(<RoomsMapCanvas {...props()} />)
    expect(stubMaps).toHaveLength(2)
    expect(stubMaps[0].options.style).not.toBe(stubMaps[1].options.style)
  })

  it('holds the placeholder over the box until the first full render', () => {
    render(<RoomsMapCanvas {...props()} />)
    expect(screen.getByTestId('placeholder')).toBeInTheDocument()

    loadMap(theMap())
    expect(screen.queryByTestId('placeholder')).not.toBeInTheDocument()
  })

  it('writes the rooms to the caller source and fits the caller camera', () => {
    render(<RoomsMapCanvas {...props()} />)
    const map = theMap()
    loadMap(map)

    expect(map.getSource).toHaveBeenLastCalledWith(SOURCE_ID)
    expect(map.setData).toHaveBeenLastCalledWith(FEATURES)
    expect(map.fitBounds).toHaveBeenCalledWith(CAMERA.bounds, {
      padding: CAMERA.padding,
      maxZoom: 13,
      animate: false,
    })
  })

  it('leaves the camera alone when there is nothing to fit', () => {
    render(<RoomsMapCanvas {...props({ camera: { ...CAMERA, bounds: null } })} />)
    loadMap(theMap())
    expect(theMap().fitBounds).not.toHaveBeenCalled()
  })

  it('refits on a new camera key, and only then', () => {
    const { rerender } = render(<RoomsMapCanvas {...props()} />)
    const map = theMap()
    loadMap(map)
    expect(map.fitBounds).toHaveBeenCalledTimes(1)

    rerender(<RoomsMapCanvas {...props({ camera: { ...CAMERA, maxZoom: 12 } })} />)
    expect(map.fitBounds).toHaveBeenCalledTimes(1)

    rerender(<RoomsMapCanvas {...props({ camera: { ...CAMERA, key: 'b', maxZoom: 12 } })} />)
    expect(map.fitBounds).toHaveBeenCalledTimes(2)
    expect(map.fitBounds).toHaveBeenLastCalledWith(
      CAMERA.bounds,
      expect.objectContaining({ maxZoom: 12 }),
    )
  })

  it('hit-tests and hovers the caller layer, and lights the hover on the caller source', () => {
    const onHover = vi.fn()
    const onSelect = vi.fn()
    const { rerender } = render(<RoomsMapCanvas {...props({ onHover, onSelect })} />)
    const map = theMap()
    loadMap(map)

    act(() => {
      map.fire(`mousemove:${HIT_LAYER_ID}`, { features: [{ id: 5 }] })
    })
    expect(onHover).toHaveBeenCalledWith(5, null)

    map.rendered[HIT_LAYER_ID] = [renderedCircle({ x: 50, y: 50, id: 5 })]
    act(() => {
      map.fire('click', { point: { x: 50, y: 50 } })
    })
    expect(onSelect).toHaveBeenCalledWith(5)

    rerender(<RoomsMapCanvas {...props({ onHover, onSelect, hoveredId: 5 })} />)
    expect(map.setFeatureState).toHaveBeenCalledWith(
      { source: SOURCE_ID, id: 5 },
      { hover: true },
    )
  })

  it('keeps one map across new callbacks', () => {
    const { rerender } = render(<RoomsMapCanvas {...props()} />)
    const map = theMap()
    loadMap(map)

    rerender(<RoomsMapCanvas {...props({ onHover: vi.fn(), onSelect: vi.fn() })} />)
    expect(stubMaps).toHaveLength(1)
    expect(map.remove).not.toHaveBeenCalled()
  })

  it('calls the latest callbacks from the map it built with the first ones', () => {
    const firstHover = vi.fn()
    const firstSelect = vi.fn()
    const { rerender } = render(
      <RoomsMapCanvas {...props({ onHover: firstHover, onSelect: firstSelect })} />,
    )
    const map = theMap()
    loadMap(map)

    const nextHover = vi.fn()
    const nextSelect = vi.fn()
    rerender(<RoomsMapCanvas {...props({ onHover: nextHover, onSelect: nextSelect })} />)

    act(() => {
      map.fire(`mousemove:${HIT_LAYER_ID}`, { features: [{ id: 5 }] })
    })
    map.rendered[HIT_LAYER_ID] = [renderedCircle({ x: 50, y: 50, id: 5 })]
    act(() => {
      map.fire('click', { point: { x: 50, y: 50 } })
    })

    expect(nextHover).toHaveBeenCalledWith(5, null)
    expect(nextSelect).toHaveBeenCalledWith(5)
    expect(firstHover).not.toHaveBeenCalled()
    expect(firstSelect).not.toHaveBeenCalled()
  })

  it('keeps the setup it mounted with, so its chrome and its rooms stay with the map it built', () => {
    const quiet = vi.spyOn(console, 'error').mockImplementation(() => {})
    const { rerender } = render(<RoomsMapCanvas {...props()} />)
    const map = theMap()
    loadMap(map)
    map.setData.mockClear()
    map.getSource.mockClear()

    rerender(
      <RoomsMapCanvas
        {...props({
          setup: { ...SETUP, variant: 'dark', sourceId: 'elsewhere' },
          features: { ...FEATURES },
          hoveredId: 5,
        })}
      />,
    )
    expect(stubMaps).toHaveLength(1)
    expect(screen.getByTestId('rooms-map').className).toBe('ph-mini-atlas')
    expect(map.getSource).toHaveBeenCalledWith(SOURCE_ID)
    expect(map.getSource).not.toHaveBeenCalledWith('elsewhere')
    expect(map.setData).toHaveBeenCalledTimes(1)
    expect(map.setFeatureState).toHaveBeenLastCalledWith(
      { source: SOURCE_ID, id: 5 },
      { hover: true },
    )
    // A setup that changed after mount is reported, not applied.
    expect(quiet).toHaveBeenCalledWith(expect.stringContaining('remount the canvas'))
    quiet.mockRestore()
  })

  it('says nothing about a setup that stays the same object', () => {
    const quiet = vi.spyOn(console, 'error').mockImplementation(() => {})
    const { rerender } = render(<RoomsMapCanvas {...props()} />)
    rerender(<RoomsMapCanvas {...props({ hoveredId: 5 })} />)
    expect(quiet).not.toHaveBeenCalled()
    quiet.mockRestore()
  })

  it('says so in development when the hit layer is not one of its circle layers', () => {
    const quiet = vi.spyOn(console, 'error').mockImplementation(() => {})
    render(<RoomsMapCanvas {...props({ setup: { ...SETUP, hitLayerId: 'missing' } })} />)
    expect(quiet).toHaveBeenCalledWith(expect.stringContaining('"missing"'))
    quiet.mockRestore()
  })

  it('reports where a hovered mark is drawn, for a tooltip, and nothing on leaving', () => {
    const onHover = vi.fn()
    render(<RoomsMapCanvas {...props({ onHover })} />)
    const map = theMap()
    loadMap(map)

    act(() => {
      map.fire(`mousemove:${HIT_LAYER_ID}`, {
        features: [{ id: 5, geometry: { type: 'Point', coordinates: [40, 60] } }],
      })
    })
    // The stub projects [lng, lat] to the same pixels.
    expect(onHover).toHaveBeenLastCalledWith(5, { x: 40, y: 60 })

    act(() => {
      map.fire(`mouseleave:${HIT_LAYER_ID}`)
    })
    expect(onHover).toHaveBeenLastCalledWith(null, null)
  })

  it('ends a hover it reported when the camera starts to move, and reports again after', () => {
    const onHover = vi.fn()
    render(<RoomsMapCanvas {...props({ onHover })} />)
    const map = theMap()
    loadMap(map)
    const over = { features: [{ id: 5, geometry: { type: 'Point', coordinates: [40, 60] } }] }

    act(() => map.fire(`mousemove:${HIT_LAYER_ID}`, over))
    act(() => map.fire('movestart'))
    expect(onHover).toHaveBeenLastCalledWith(null, null)

    act(() => map.fire(`mousemove:${HIT_LAYER_ID}`, over))
    expect(onHover).toHaveBeenLastCalledWith(5, { x: 40, y: 60 })
    expect(onHover).toHaveBeenCalledTimes(3)
    // Reporting the room again gives back the pointer cursor, which a
    // camera move does not touch but a drag hands to MapLibre.
    expect(map.canvas.style.cursor).toBe('pointer')
    act(() => map.fire('dragstart'))
    expect(map.canvas.style.cursor).toBe('')
  })

  it('ends a hover it reported when its map goes away', () => {
    const onHover = vi.fn()
    const { unmount } = render(<RoomsMapCanvas {...props({ onHover })} />)
    const map = theMap()
    loadMap(map)
    act(() => map.fire(`mousemove:${HIT_LAYER_ID}`, { features: [{ id: 5 }] }))

    unmount()
    expect(onHover).toHaveBeenLastCalledWith(null, null)
  })

  it('lights the hovered room and writes the rooms again when workers restart before React commits, with the camera left alone', () => {
    const reveal = { key: 'a', lng: 100, lat: 200, insets: { top: 0, right: 0, bottom: 0, left: 0 } }
    render(<RoomsMapCanvas {...props({ hoveredId: 5, reveal })} />)
    const map = theMap()
    loadMap(map)
    const cameraMoves = () => map.fitBounds.mock.calls.length + map.panBy.mock.calls.length
    const movesBefore = cameraMoves()
    map.setFeatureState.mockClear()
    map.removeFeatureState.mockClear()
    map.setData.mockClear()

    // One act, so nothing commits between the events.
    act(() => {
      map.fire('webglcontextlost')
      map.fire('webglcontextrestored')
      map.fire('style.load')
    })

    expect(map.setFeatureState).toHaveBeenCalledExactlyOnceWith(
      { source: SOURCE_ID, id: 5 },
      { hover: true },
    )
    // The new style never had the state.
    expect(map.removeFeatureState).not.toHaveBeenCalled()
    expect(map.setData).toHaveBeenCalledExactlyOnceWith(FEATURES)
    expect(cameraMoves()).toBe(movesBefore)
  })

  describe('a reveal request', () => {
    const SIZE = { clientWidth: 358, clientHeight: 280 }
    const UNDER_CARD = { top: 0, right: 0, bottom: 120, left: 0 }

    function mapWithSize() {
      const map = theMap()
      Object.defineProperties(map.options.container as HTMLElement, {
        clientWidth: { value: SIZE.clientWidth },
        clientHeight: { value: SIZE.clientHeight },
      })
      return map
    }

    it('pans the smallest distance that clears what covers the map', () => {
      const { rerender } = render(<RoomsMapCanvas {...props()} />)
      const map = mapWithSize()
      loadMap(map)

      rerender(
        <RoomsMapCanvas
          {...props({ reveal: { key: 'a', lng: 100, lat: 200, insets: UNDER_CARD } })}
        />,
      )
      // 280 - 120 - 16 = 144, so a point at y 200 rises by 56.
      expect(map.panBy).toHaveBeenCalledTimes(1)
      expect(map.panBy.mock.calls[0][0]).toEqual([0, 56])
    })

    it('leaves a point already in view, and pans once per request', () => {
      const { rerender } = render(<RoomsMapCanvas {...props()} />)
      const map = mapWithSize()
      loadMap(map)

      const inView = { key: 'b', lng: 100, lat: 100, insets: UNDER_CARD }
      rerender(<RoomsMapCanvas {...props({ reveal: inView })} />)
      expect(map.panBy).not.toHaveBeenCalled()

      const under = { key: 'c', lng: 100, lat: 200, insets: UNDER_CARD }
      rerender(<RoomsMapCanvas {...props({ reveal: under })} />)
      rerender(<RoomsMapCanvas {...props({ reveal: { ...under } })} />)
      expect(map.panBy).toHaveBeenCalledTimes(1)
    })
  })

  it('hands a refused WebGL context to the caller boundary', () => {
    stubMapOptions.grantContext = false
    const caught: unknown[] = []
    const quiet = vi.spyOn(console, 'error').mockImplementation(() => {})
    render(
      <ErrorProbe onCaught={(error) => caught.push(error)}>
        <RoomsMapCanvas {...props()} />
      </ErrorProbe>,
    )
    quiet.mockRestore()
    expect(caught).toHaveLength(1)
    expect(caught[0]).toMatchObject({
      name: 'AtlasMapUnrecoverableError',
      failureClass: 'context-refused',
    })
  })
})
