import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, act, screen } from '@testing-library/react'
import type { LayerSpecification } from 'maplibre-gl'
import {
  resetStubMaps,
  stubMapOptions,
  stubMaps,
  type StubMap,
} from '@/test/miniAtlasMapStub'
import { ErrorProbe } from '@/test/ErrorProbe'
import { renderedCircle } from '@/test/renderedCircles'
import { RoomsMapCanvas, type RoomsMapCamera } from './RoomsMapCanvas'
import { roomsMapStyle } from './roomsMapStyle'

// The lifecycle as the /venues pane drives it is covered end to end by
// VenueMiniAtlas.test.tsx; this file holds what a caller can vary, through
// ids and settings that pane never uses.

vi.mock('maplibre-gl', async () =>
  (await import('@/test/miniAtlasMapStub')).maplibreStubModule(),
)

const SOURCE_ID = 'spots'
const HIT_LAYER_ID = 'spot-dots'

const HIT_LAYER: LayerSpecification = {
  id: HIT_LAYER_ID,
  type: 'circle',
  source: SOURCE_ID,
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
    style: roomsMapStyle({ variant: 'light', sourceId: SOURCE_ID, layers: [HIT_LAYER] }),
    sourceId: SOURCE_ID,
    hitLayerId: HIT_LAYER_ID,
    features: FEATURES,
    camera: CAMERA,
    hoveredId: null,
    onHover: vi.fn(),
    onSelect: vi.fn(),
    zoomControlPosition: 'top-right',
    placeholder: <div data-testid="placeholder" />,
    testId: 'rooms-map',
    ...overrides,
  }
}

function theMap(): StubMap {
  expect(stubMaps).toHaveLength(1)
  return stubMaps[0]
}

function loadMap(map: StubMap) {
  act(() => {
    map.fire('style.load')
    map.fire('load')
  })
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

  it('follows the app theme unless the caller scopes one onto the map chrome', () => {
    const { rerender } = render(<RoomsMapCanvas {...props()} />)
    expect(screen.getByTestId('rooms-map').className).toBe('ph-mini-atlas')

    rerender(<RoomsMapCanvas {...props({ chromeThemeClassName: 'dark' })} />)
    expect(screen.getByTestId('rooms-map')).toHaveClass('ph-mini-atlas', 'dark')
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
    expect(onHover).toHaveBeenCalledWith(5)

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

  it('keeps one map across new callbacks and a new style object', () => {
    const { rerender } = render(<RoomsMapCanvas {...props()} />)
    const map = theMap()
    loadMap(map)

    rerender(
      <RoomsMapCanvas
        {...props({
          onHover: vi.fn(),
          onSelect: vi.fn(),
          style: roomsMapStyle({ variant: 'light', sourceId: SOURCE_ID, layers: [HIT_LAYER] }),
        })}
      />,
    )
    expect(stubMaps).toHaveLength(1)
    expect(map.remove).not.toHaveBeenCalled()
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
