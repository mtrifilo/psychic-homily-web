import { expect, vi } from 'vitest'
import { act } from '@testing-library/react'
import { queryRenderedCircles, type RenderedCircle } from './renderedCircles'

/**
 * maplibre-gl stubbed down to the seams a rooms map (RoomsMapCanvas) drives: the
 * listeners it binds (per layer or map-wide, several per event), the GeoJSON
 * source it feeds, the feature-state it sets for a hover, the camera fit, the
 * pins a click hit-tests (`rendered`), and the constructor's throw on a refused
 * WebGL2 context. WebGL is out of scope: the E2E spec is what proves the canvas
 * paints.
 *
 * Use from a test file as
 * `vi.mock('maplibre-gl', async () => (await import('@/test/miniAtlasMapStub')).maplibreStubModule())`.
 */
export interface StubMap {
  on: ReturnType<typeof vi.fn>
  /** Calls every listener bound to `key` (`event` or `event:layer`). */
  fire: (key: string, event?: unknown) => void
  setData: ReturnType<typeof vi.fn>
  /** Answers only for a source the constructed style declares, as MapLibre does. */
  getSource: ReturnType<typeof vi.fn>
  setFeatureState: ReturnType<typeof vi.fn>
  removeFeatureState: ReturnType<typeof vi.fn>
  fitBounds: ReturnType<typeof vi.fn>
  panBy: ReturnType<typeof vi.fn>
  remove: ReturnType<typeof vi.fn>
  canvas: HTMLCanvasElement
  options: Record<string, unknown>
  controls: { control: unknown; position: string }[]
  /** The marks each layer draws, top of draw first. */
  rendered: Record<string, RenderedCircle[]>
}

/**
 * Every map construction since the last {@link resetStubMaps}, in order,
 * including one that threw on a refused context.
 */
export const stubMaps: StubMap[] = []

/**
 * While `grantContext` is false, every map construction throws the error
 * maplibre-gl's constructor throws on a refused context, until
 * {@link resetStubMaps}. While `styleLoadAfterConstruction` is true,
 * every map constructed fires `style.load` in a microtask queued by its
 * constructor: sooner than maplibre-gl, which loads a style a frame after
 * construction at the earliest, and after the task that built the map.
 */
export const stubMapOptions = { grantContext: true, styleLoadAfterConstruction: false }

export function resetStubMaps(): void {
  stubMaps.length = 0
  stubMapOptions.grantContext = true
  stubMapOptions.styleLoadAfterConstruction = false
}

/** The one map constructed since the last {@link resetStubMaps}. */
export function onlyStubMap(): StubMap {
  expect(stubMaps).toHaveLength(1)
  return stubMaps[0]
}

/** Fires the style's load, then the first full render, as MapLibre does. */
export function loadStubMap(map: StubMap): void {
  act(() => {
    map.fire('style.load')
    map.fire('load')
  })
}

export function maplibreStubModule() {
  class StubAttributionControl {
    constructor(public options: unknown) {}
  }
  class StubNavigationControl {
    constructor(public options: unknown) {}
  }
  class StubMapImpl {
    listeners = new Map<string, ((event: unknown) => void)[]>()
    setData = vi.fn()
    setFeatureState = vi.fn()
    removeFeatureState = vi.fn()
    fitBounds = vi.fn()
    panBy = vi.fn()
    remove = vi.fn()
    canvas = document.createElement('canvas')
    controls: { control: unknown; position: string }[] = []
    touchZoomRotate = { disableRotation: vi.fn() }
    keyboard = { disable: vi.fn() }

    on = vi.fn(
      (
        event: string,
        layerOrHandler: string | ((e: unknown) => void),
        maybeHandler?: (e: unknown) => void,
      ) => {
        const key =
          typeof layerOrHandler === 'string'
            ? `${event}:${layerOrHandler}`
            : event
        const handler =
          typeof layerOrHandler === 'string' ? maybeHandler : layerOrHandler
        if (!handler) return
        this.listeners.set(key, [...(this.listeners.get(key) ?? []), handler])
      },
    )

    fire = (key: string, event?: unknown) => {
      for (const handler of this.listeners.get(key) ?? []) handler(event)
    }

    constructor(public options: Record<string, unknown>) {
      stubMaps.push(this as unknown as StubMap)
      if (!stubMapOptions.grantContext) {
        throw Object.assign(new Error('WebGL2 is required to display this map.'), {
          name: 'GPUInitializationError',
        })
      }
      if (stubMapOptions.styleLoadAfterConstruction) {
        queueMicrotask(() => this.fire('style.load'))
      }
    }

    // The marks each layer draws, top of draw first (see renderedCircles).
    rendered: Record<string, RenderedCircle[]> = {}
    getLayer(id: string) {
      const style = this.options.style as { layers?: { id: string }[] } | undefined
      return style?.layers?.find((layer) => layer.id === id)
    }
    queryRenderedFeatures(
      region: [number, number] | [[number, number], [number, number]],
      options: { layers: string[] },
    ) {
      return queryRenderedCircles(this.rendered, region, options)
    }
    project([x, y]: [number, number]) {
      return { x, y }
    }

    getSource = vi.fn((id: string) => {
      const style = this.options.style as { sources?: Record<string, unknown> } | undefined
      return style?.sources && id in style.sources ? { setData: this.setData } : undefined
    })
    getCanvas() {
      return this.canvas
    }
    getContainer() {
      return this.options.container as HTMLElement
    }
    addControl(control: unknown, position: string) {
      this.controls.push({ control, position })
    }
  }
  return {
    Map: StubMapImpl,
    AttributionControl: StubAttributionControl,
    NavigationControl: StubNavigationControl,
    setWorkerUrl: vi.fn(),
    getVersion: () => 'stub',
  }
}
