import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import {
  getGlobalDispatcher,
  GPUInitializationError,
  Map as MapLibreMap,
  setWorkerUrl,
} from 'maplibre-gl'
import maplibrePackage from 'maplibre-gl/package.json'
import {
  type AtlasMapHealth,
  ATLAS_CONTEXT_RESTORE_DEADLINE_MS,
  ATLAS_FIRST_RENDER_DEADLINE_MS,
  atlasMapBoundaryReporting,
  atlasMapSectionFailedThisPage,
  buildAtlasMap,
  latchAtlasMapFailure,
  resetAtlasMapLatchesForTest,
  watchAtlasMapHealth,
} from './atlasMapHealth'
import { AtlasMapUnrecoverableError } from '../atlasViewport'

/** The map's event surface, fired by hand in MapLibre's order. */
class FakeMap {
  private handlers = new Map<string, ((event: unknown) => void)[]>()
  on(type: string, handler: (event: unknown) => void) {
    this.handlers.set(type, [...(this.handlers.get(type) ?? []), handler])
    return this
  }
  off(type: string, handler: (event: unknown) => void) {
    this.handlers.set(type, (this.handlers.get(type) ?? []).filter((h) => h !== handler))
    return this
  }
  fire(type: string, event: unknown = {}) {
    for (const handler of this.handlers.get(type) ?? []) handler(event)
  }
  listenerCount(type: string) {
    return this.handlers.get(type)?.length ?? 0
  }
}

function gpuInitializationError(): Error {
  const error = new Error('WebGL2 is required to display this map.')
  error.name = 'GPUInitializationError'
  return error
}

function setVisibility(state: 'visible' | 'hidden') {
  Object.defineProperty(document, 'visibilityState', {
    configurable: true,
    get: () => state,
  })
  document.dispatchEvent(new Event('visibilitychange'))
}

describe('watchAtlasMapHealth', () => {
  let map: FakeMap
  let onUnrecoverable: ReturnType<typeof vi.fn<(error: AtlasMapUnrecoverableError) => void>>
  let health: AtlasMapHealth
  const stop = () => health.stop()

  function watch() {
    health = watchAtlasMapHealth(map as unknown as MapLibreMap, onUnrecoverable)
  }
  function failureClasses() {
    return onUnrecoverable.mock.calls.map(([error]) => {
      expect(error).toBeInstanceOf(AtlasMapUnrecoverableError)
      return error.failureClass
    })
  }

  beforeEach(() => {
    vi.useFakeTimers()
    map = new FakeMap()
    onUnrecoverable = vi.fn<(error: AtlasMapUnrecoverableError) => void>()
    setVisibility('visible')
    watch()
  })
  afterEach(() => {
    stop()
    vi.useRealTimers()
    // Back to jsdom's own getter.
    delete (document as { visibilityState?: unknown }).visibilityState
  })

  describe('a lost context', () => {
    beforeEach(() => map.fire('style.load'))

    it('fails as context-lost once the deadline passes without a restore', () => {
      map.fire('webglcontextlost')
      vi.advanceTimersByTime(ATLAS_CONTEXT_RESTORE_DEADLINE_MS - 1)
      expect(onUnrecoverable).not.toHaveBeenCalled()
      vi.advanceTimersByTime(1)
      expect(failureClasses()).toEqual(['context-lost'])
    })

    it('keeps the map when the context is restored before the deadline', () => {
      map.fire('webglcontextlost')
      vi.advanceTimersByTime(ATLAS_CONTEXT_RESTORE_DEADLINE_MS - 1)
      map.fire('webglcontextrestored')
      map.fire('style.load')
      vi.advanceTimersByTime(ATLAS_CONTEXT_RESTORE_DEADLINE_MS * 10)
      expect(onUnrecoverable).not.toHaveBeenCalled()
    })

    it('keeps the map when the restored style loads without a restored event', () => {
      map.fire('webglcontextlost')
      map.fire('style.load')
      vi.advanceTimersByTime(ATLAS_CONTEXT_RESTORE_DEADLINE_MS * 10)
      expect(onUnrecoverable).not.toHaveBeenCalled()
    })

    it('reports the style down from the loss until the restored style loads', () => {
      expect(health.styleLive()).toBe(true)
      map.fire('webglcontextlost')
      expect(health.styleLive()).toBe(false)
      map.fire('webglcontextrestored')
      expect(health.styleLive()).toBe(false)
      map.fire('style.load')
      expect(health.styleLive()).toBe(true)
    })

    it('gives a second loss after a restore its own deadline', () => {
      map.fire('webglcontextlost')
      map.fire('webglcontextrestored')
      map.fire('style.load')
      vi.advanceTimersByTime(ATLAS_CONTEXT_RESTORE_DEADLINE_MS - 1)
      map.fire('webglcontextlost')
      vi.advanceTimersByTime(ATLAS_CONTEXT_RESTORE_DEADLINE_MS - 1)
      expect(onUnrecoverable).not.toHaveBeenCalled()
      vi.advanceTimersByTime(1)
      expect(failureClasses()).toEqual(['context-lost'])
    })

    it('restarts the deadline in full each time the page is shown', () => {
      setVisibility('hidden')
      map.fire('webglcontextlost')
      vi.advanceTimersByTime(ATLAS_CONTEXT_RESTORE_DEADLINE_MS * 10)
      expect(onUnrecoverable).not.toHaveBeenCalled()

      setVisibility('visible')
      vi.advanceTimersByTime(ATLAS_CONTEXT_RESTORE_DEADLINE_MS - 1)
      // Hidden again before the deadline: the clock stops, then restarts in full.
      setVisibility('hidden')
      vi.advanceTimersByTime(ATLAS_CONTEXT_RESTORE_DEADLINE_MS * 10)
      setVisibility('visible')
      vi.advanceTimersByTime(ATLAS_CONTEXT_RESTORE_DEADLINE_MS - 1)
      expect(onUnrecoverable).not.toHaveBeenCalled()
      vi.advanceTimersByTime(1)
      expect(failureClasses()).toEqual(['context-lost'])
    })

    it('fails as context-restore-refused when the restore gets no WebGL2 context', () => {
      map.fire('webglcontextlost')
      map.fire('error', { error: gpuInitializationError() })
      expect(failureClasses()).toEqual(['context-restore-refused'])
      // Reported once: the deadline that was running does not report again.
      vi.advanceTimersByTime(ATLAS_CONTEXT_RESTORE_DEADLINE_MS)
      expect(onUnrecoverable).toHaveBeenCalledTimes(1)
    })

    it('ignores an error without a source while the context is lost', () => {
      map.fire('webglcontextlost')
      map.fire('error', { error: new Error('Cannot style non-existing layer') })
      map.fire('webglcontextrestored')
      map.fire('style.load')
      vi.advanceTimersByTime(ATLAS_CONTEXT_RESTORE_DEADLINE_MS * 10)
      expect(onUnrecoverable).not.toHaveBeenCalled()
    })

    it('stops counting once disposed', () => {
      map.fire('webglcontextlost')
      stop()
      vi.advanceTimersByTime(ATLAS_CONTEXT_RESTORE_DEADLINE_MS * 10)
      expect(onUnrecoverable).not.toHaveBeenCalled()
    })
  })

  it('fails as context-lost-before-style at once when the style had not loaded', async () => {
    map.fire('webglcontextlost')
    await Promise.resolve()
    expect(failureClasses()).toEqual(['context-lost-before-style'])
  })

  it('fails as context-lost-during-restore at once when a restored style is lost again before it loads', async () => {
    map.fire('style.load')
    map.fire('webglcontextlost')
    map.fire('webglcontextrestored')
    map.fire('webglcontextlost')
    await Promise.resolve()
    expect(failureClasses()).toEqual(['context-lost-during-restore'])
  })

  describe('workers restarted while a style loads (lost and restored in one call)', () => {
    async function restartWorkers() {
      map.fire('webglcontextlost')
      map.fire('webglcontextrestored')
      await Promise.resolve()
    }

    it('keeps the map before the first style.load', async () => {
      await restartWorkers()
      map.fire('style.load')
      expect(onUnrecoverable).not.toHaveBeenCalled()
      expect(health.styleLive()).toBe(true)
    })

    it('keeps the map while a restored style loads', async () => {
      map.fire('style.load')
      map.fire('webglcontextlost')
      map.fire('webglcontextrestored')
      await restartWorkers()
      map.fire('style.load')
      expect(onUnrecoverable).not.toHaveBeenCalled()
      expect(health.styleLive()).toBe(true)
    })

    it('still fails when the rebuilt style errors before it loads', async () => {
      await restartWorkers()
      map.fire('error', { error: new Error('style is not valid') })
      expect(failureClasses()).toEqual(['style-load-failed'])
    })
  })

  describe('an error event', () => {
    it('fails as style-load-failed during the first render, before the style loads', () => {
      map.fire('error', { error: new Error('layers[3]: missing required property "source"') })
      expect(failureClasses()).toEqual(['style-load-failed'])
    })

    it('fails as style-load-failed when a restored style errors before it loads', () => {
      map.fire('style.load')
      map.fire('webglcontextlost')
      map.fire('webglcontextrestored')
      map.fire('error', { error: new Error('style is not valid') })
      expect(failureClasses()).toEqual(['style-load-failed'])
    })

    // The error is MapLibre's own: its dispatcher reports a worker whose script
    // did not load, here a stand-in worker that fires the browser's event.
    it('fails as worker-load-failed for the error the installed MapLibre fires', async () => {
      const workers: EventTarget[] = []
      vi.stubGlobal(
        'Worker',
        class extends EventTarget {
          constructor() {
            super()
            workers.push(this)
          }
          postMessage() {}
          terminate() {}
        },
      )
      try {
        setWorkerUrl('/missing-worker.mjs')
        const reported = new Promise<unknown>((resolve) => {
          getGlobalDispatcher().once('error', resolve)
        })
        const created = new Promise((resolve) => {
          getGlobalDispatcher().once('workerscreate', resolve)
        })
        // Any message starts the workers; this one is never answered.
        getGlobalDispatcher().broadcast('PI', undefined).catch(() => {})
        await created
        workers[0].dispatchEvent(new Event('error'))

        map.fire('error', await reported)
        expect(failureClasses()).toEqual(['worker-load-failed'])
      } finally {
        vi.unstubAllGlobals()
      }
    })

    it('fails as worker-load-failed when restarted workers fail before the rebuilt style loads', async () => {
      map.fire('style.load')
      map.fire('webglcontextlost')
      map.fire('webglcontextrestored')
      await Promise.resolve()
      map.fire('error', { error: new Error('Worker failed to load.') })
      expect(failureClasses()).toEqual(['worker-load-failed'])
    })

    it('keeps the map for a source error during the first render', () => {
      map.fire('error', { error: new Error('AJAXError: 503'), sourceId: 'openmaptiles' })
      expect(onUnrecoverable).not.toHaveBeenCalled()
    })

    it('keeps the map for any error once the style has loaded', () => {
      map.fire('style.load')
      map.fire('error', { error: new Error('Cannot style non-existing layer') })
      map.fire('error', { error: new Error('AJAXError: 503'), sourceId: 'nightEarth' })
      map.fire('error', { error: { message: 'no name at all' } })
      map.fire('error', { error: new Error('Worker failed to load.') })
      vi.advanceTimersByTime(ATLAS_CONTEXT_RESTORE_DEADLINE_MS * 10)
      expect(onUnrecoverable).not.toHaveBeenCalled()
    })

    it('fails as context-restore-refused for a GPU error even on a loaded style', () => {
      map.fire('style.load')
      map.fire('error', { error: gpuInitializationError() })
      expect(failureClasses()).toEqual(['context-restore-refused'])
    })
  })

  it('reports only the first failure', () => {
    map.fire('error', { error: new Error('style is not valid') })
    map.fire('webglcontextlost')
    map.fire('error', { error: gpuInitializationError() })
    expect(failureClasses()).toEqual(['style-load-failed'])
  })

  it('reports no style before the first style.load', () => {
    expect(health.styleLive()).toBe(false)
  })

  it('listens for visibility only while a loss is being timed', () => {
    const add = vi.spyOn(document, 'addEventListener')
    const remove = vi.spyOn(document, 'removeEventListener')
    const visibilityCalls = (spy: typeof add) =>
      spy.mock.calls.filter(([type]) => type === 'visibilitychange').length
    map.fire('style.load')
    expect(visibilityCalls(add)).toBe(0)
    map.fire('webglcontextlost')
    expect(visibilityCalls(add)).toBe(1)
    map.fire('webglcontextrestored')
    expect(visibilityCalls(remove)).toBeGreaterThanOrEqual(1)
    add.mockRestore()
    remove.mockRestore()
  })

  it('stops listening for visibility once disposed during a loss', () => {
    map.fire('style.load')
    map.fire('webglcontextlost')
    const remove = vi.spyOn(document, 'removeEventListener')
    stop()
    expect(remove).toHaveBeenCalledWith('visibilitychange', expect.any(Function))
    remove.mockRestore()
  })
})

describe('watchAtlasMapHealth style-live callback', () => {
  let map: FakeMap
  let health: AtlasMapHealth | null
  let onUnrecoverable: ReturnType<typeof vi.fn<(error: AtlasMapUnrecoverableError) => void>>
  // Each call records the watcher's own answer beside the value passed, so a
  // callback that ran before the watcher classified its event would show up.
  let calls: { live: boolean; styleLive: boolean | undefined }[]

  function watch() {
    health = watchAtlasMapHealth(map as unknown as MapLibreMap, onUnrecoverable, (live) => {
      calls.push({ live, styleLive: health?.styleLive() })
    })
  }

  beforeEach(() => {
    vi.useFakeTimers()
    map = new FakeMap()
    health = null
    onUnrecoverable = vi.fn<(error: AtlasMapUnrecoverableError) => void>()
    calls = []
    setVisibility('visible')
  })
  afterEach(() => {
    health?.stop()
    vi.useRealTimers()
    delete (document as { visibilityState?: unknown }).visibilityState
  })

  it('follows the style through a loss and a restore when the watch began before the style loaded', () => {
    watch()
    expect(calls).toEqual([])
    map.fire('style.load')
    map.fire('webglcontextlost')
    map.fire('webglcontextrestored')
    map.fire('style.load')
    expect(calls).toEqual([
      { live: true, styleLive: true },
      { live: false, styleLive: false },
      { live: true, styleLive: true },
    ])
    expect(onUnrecoverable).not.toHaveBeenCalled()
  })

  it('stays quiet for an event that leaves the answer unchanged', async () => {
    watch()
    // Lost before any style loaded: a failure, with the style still down.
    map.fire('webglcontextlost')
    await Promise.resolve()
    expect(calls).toEqual([])
    expect(onUnrecoverable).toHaveBeenCalledTimes(1)
  })

  it('stops calling once it has reported a failure', () => {
    watch()
    map.fire('style.load')
    map.fire('webglcontextlost')
    map.fire('error', { error: gpuInitializationError() })
    // MapLibre re-sets the saved style before it asks for a context, so its
    // style.load can still follow the refusal.
    map.fire('webglcontextrestored')
    map.fire('style.load')
    expect(onUnrecoverable).toHaveBeenCalledTimes(1)
    expect(calls).toEqual([
      { live: true, styleLive: true },
      { live: false, styleLive: false },
    ])
  })

  it('stops calling once disposed', () => {
    watch()
    map.fire('style.load')
    health?.stop()
    map.fire('webglcontextlost')
    map.fire('style.load')
    expect(calls).toEqual([{ live: true, styleLive: true }])
  })
})

describe('buildAtlasMap', () => {
  it('returns the map it built', () => {
    const map = {}
    expect(buildAtlasMap(() => map)).toBe(map)
  })

  it('classes a refused WebGL2 context', () => {
    const build = () =>
      buildAtlasMap(() => {
        throw new GPUInitializationError({}, null)
      })
    expect(build).toThrow(AtlasMapUnrecoverableError)
    expect(build).toThrow(expect.objectContaining({ failureClass: 'context-refused' }))
  })

  it('passes any other error through unchanged', () => {
    const error = new TypeError('Invalid type: container')
    expect(() =>
      buildAtlasMap(() => {
        throw error
      }),
    ).toThrow(error)
  })
})

describe('atlasMapBoundaryReporting', () => {
  it('files failures under the section and tags an unrecoverable map with its failure class', () => {
    const { sentryTag, errorTags } = atlasMapBoundaryReporting('venue-mini-atlas')
    expect(sentryTag).toBe('venue-mini-atlas')
    expect(errorTags(new AtlasMapUnrecoverableError('context-lost'))).toEqual({
      atlas_map_failure: 'context-lost',
    })
  })

  it('adds no tag for any other error', () => {
    const { errorTags } = atlasMapBoundaryReporting('atlas-map')
    expect(errorTags(new Error('Loading chunk 123 failed'))).toBeUndefined()
    expect(errorTags('not an error')).toBeUndefined()
  })
})

describe('watchAtlasMapHealth first-render watchdog', () => {
  let map: FakeMap & { isSourceLoaded: ReturnType<typeof vi.fn<(id: string) => boolean>> }
  let onUnrecoverable: ReturnType<typeof vi.fn<(error: AtlasMapUnrecoverableError) => void>>
  let sourceLoaded: boolean
  let health: AtlasMapHealth | null

  function watch({ firstRenderSourceId }: { firstRenderSourceId?: string } = { firstRenderSourceId: 'scenes' }) {
    health = watchAtlasMapHealth(
      map as unknown as MapLibreMap,
      onUnrecoverable,
      undefined,
      firstRenderSourceId,
    )
  }
  function failureClasses() {
    return onUnrecoverable.mock.calls.map(([error]) => {
      expect(error).toBeInstanceOf(AtlasMapUnrecoverableError)
      return error.failureClass
    })
  }

  beforeEach(() => {
    vi.useFakeTimers()
    sourceLoaded = false
    map = Object.assign(new FakeMap(), {
      isSourceLoaded: vi.fn<(id: string) => boolean>(() => sourceLoaded),
    })
    onUnrecoverable = vi.fn<(error: AtlasMapUnrecoverableError) => void>()
    health = null
    setVisibility('visible')
  })
  afterEach(() => {
    health?.stop()
    vi.useRealTimers()
    delete (document as { visibilityState?: unknown }).visibilityState
  })

  it('fails as first-render-timeout once the deadline passes with no frame of the source', () => {
    watch()
    map.fire('style.load')
    // Frames that draw without the source loaded do not count.
    map.fire('render')
    vi.advanceTimersByTime(ATLAS_FIRST_RENDER_DEADLINE_MS - 1)
    expect(onUnrecoverable).not.toHaveBeenCalled()
    vi.advanceTimersByTime(1)
    expect(failureClasses()).toEqual(['first-render-timeout'])
    expect(map.isSourceLoaded).toHaveBeenCalledWith('scenes')
  })

  it('is cancelled by a frame rendered with the source loaded', () => {
    watch()
    map.fire('style.load')
    vi.advanceTimersByTime(ATLAS_FIRST_RENDER_DEADLINE_MS - 1)
    sourceLoaded = true
    map.fire('render')
    vi.advanceTimersByTime(ATLAS_FIRST_RENDER_DEADLINE_MS * 10)
    expect(onUnrecoverable).not.toHaveBeenCalled()
    expect(map.listenerCount('render')).toBe(0)
  })

  it('checks the source only on a render', () => {
    watch()
    map.fire('style.load')
    sourceLoaded = true
    vi.advanceTimersByTime(ATLAS_FIRST_RENDER_DEADLINE_MS)
    expect(failureClasses()).toEqual(['first-render-timeout'])
  })

  it('asks for no source on a frame before the style loads', () => {
    watch()
    sourceLoaded = true
    map.fire('render')
    expect(map.isSourceLoaded).not.toHaveBeenCalled()
    vi.advanceTimersByTime(ATLAS_FIRST_RENDER_DEADLINE_MS)
    expect(failureClasses()).toEqual(['first-render-timeout'])
  })

  it('stops the clock while the page is hidden and starts it over when shown', () => {
    watch()
    vi.advanceTimersByTime(ATLAS_FIRST_RENDER_DEADLINE_MS - 1000)
    setVisibility('hidden')
    vi.advanceTimersByTime(ATLAS_FIRST_RENDER_DEADLINE_MS * 10)
    expect(onUnrecoverable).not.toHaveBeenCalled()
    setVisibility('visible')
    vi.advanceTimersByTime(ATLAS_FIRST_RENDER_DEADLINE_MS - 1)
    expect(onUnrecoverable).not.toHaveBeenCalled()
    vi.advanceTimersByTime(1)
    expect(failureClasses()).toEqual(['first-render-timeout'])
  })

  it('arms nothing for a page hidden at the start until it is shown', () => {
    setVisibility('hidden')
    watch()
    vi.advanceTimersByTime(ATLAS_FIRST_RENDER_DEADLINE_MS * 10)
    expect(onUnrecoverable).not.toHaveBeenCalled()
    setVisibility('visible')
    vi.advanceTimersByTime(ATLAS_FIRST_RENDER_DEADLINE_MS)
    expect(failureClasses()).toEqual(['first-render-timeout'])
  })

  it('reports once and then stops listening', () => {
    const remove = vi.spyOn(document, 'removeEventListener')
    watch()
    vi.advanceTimersByTime(ATLAS_FIRST_RENDER_DEADLINE_MS)
    setVisibility('hidden')
    setVisibility('visible')
    vi.advanceTimersByTime(ATLAS_FIRST_RENDER_DEADLINE_MS * 10)
    expect(onUnrecoverable).toHaveBeenCalledTimes(1)
    expect(map.listenerCount('render')).toBe(0)
    expect(remove).toHaveBeenCalledWith('visibilitychange', expect.any(Function))
    remove.mockRestore()
  })

  it('is cancelled by another failure reported first', () => {
    watch()
    map.fire('error', { error: new Error('style is invalid') })
    vi.advanceTimersByTime(ATLAS_FIRST_RENDER_DEADLINE_MS * 10)
    expect(failureClasses()).toEqual(['style-load-failed'])
    expect(map.listenerCount('render')).toBe(0)
  })

  it('reports nothing once stopped', () => {
    watch()
    health?.stop()
    vi.advanceTimersByTime(ATLAS_FIRST_RENDER_DEADLINE_MS * 10)
    setVisibility('hidden')
    setVisibility('visible')
    vi.advanceTimersByTime(ATLAS_FIRST_RENDER_DEADLINE_MS * 10)
    expect(onUnrecoverable).not.toHaveBeenCalled()
    expect(map.listenerCount('render')).toBe(0)
  })

  it('does not run without a source to watch', () => {
    watch({})
    map.fire('style.load')
    vi.advanceTimersByTime(ATLAS_FIRST_RENDER_DEADLINE_MS * 10)
    expect(onUnrecoverable).not.toHaveBeenCalled()
    expect(map.listenerCount('render')).toBe(0)
  })
})

describe('latchAtlasMapFailure', () => {
  beforeEach(() => {
    resetAtlasMapLatchesForTest()
  })

  it('latches the section for an unrecoverable map', () => {
    expect(atlasMapSectionFailedThisPage('venue-mini-atlas')).toBe(false)
    latchAtlasMapFailure('venue-mini-atlas', new AtlasMapUnrecoverableError('context-refused'))
    expect(atlasMapSectionFailedThisPage('venue-mini-atlas')).toBe(true)
  })

  it('latches only the section that failed', () => {
    latchAtlasMapFailure('venue-mini-atlas', new AtlasMapUnrecoverableError('context-lost'))
    expect(atlasMapSectionFailedThisPage('another-map')).toBe(false)
  })

  it('does not latch any other error, such as a failed chunk', () => {
    latchAtlasMapFailure(
      'venue-mini-atlas',
      new TypeError('Failed to fetch dynamically imported module'),
    )
    expect(atlasMapSectionFailedThisPage('venue-mini-atlas')).toBe(false)
  })
})

/**
 * The MapLibre behaviour watchAtlasMapHealth relies on (see its doc): the
 * context events fire after MapLibre has acted on them, a restore re-sets the
 * saved style, a refused context is a GPUInitializationError by name that the
 * constructor throws and a restore fires as an error event, `render` fires at the
 * end of a frame, and asking for an unregistered source fires an error event.
 * On a version change, re-read `_contextLost`, `_contextRestored`,
 * `_handleWorkersRestarted`, `_setupPainter` and its call in the constructor,
 * `_render`, `triggerRepaint` and `isSourceLoaded` in src/ui/map.ts, `serialize` and
 * `loadJSON` (the style loads a frame after construction at the earliest) in
 * src/style/style.ts, `loaded` in src/tile/tile_manager.ts and
 * src/source/geojson_source.ts, and the e2e first-render stall in
 * e2e/pages/atlas.spec.ts (it replaces the private `_render`), then bump this.
 */
describe('maplibre context-loss contract', () => {
  it('is pinned to the verified maplibre-gl version', () => {
    expect(
      maplibrePackage.version,
      're-verify the context-loss behaviour atlasMapHealth.ts documents, then bump this',
    ).toBe('6.23.1')
  })

  it('names a refused context GPUInitializationError', () => {
    expect(new GPUInitializationError({}, null).name).toBe('GPUInitializationError')
  })

  it('throws a refused context from the Map constructor and leaves the container empty', () => {
    // jsdom's canvas hands out no WebGL2 context.
    const container = document.createElement('div')
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null)
    expect(() => new MapLibreMap({ container })).toThrow(GPUInitializationError)
    expect(container.childElementCount).toBe(0)
    vi.restoreAllMocks()
  })
})
