import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type * as maplibregl from 'maplibre-gl'
import type { VenuePin } from './globeTypes'

/**
 * MapLibre stubbed down to what the venue name layout reads: camera events,
 * the projection, the container, and DOM markers that join the container.
 */
const stub = vi.hoisted(() => {
  const state = { markers: [] as InstanceType<typeof Marker>[] }

  class Marker {
    element: HTMLElement
    lngLat: [number, number] | null = null
    removed = false
    constructor(public options: { element: HTMLElement; anchor?: string; offset?: [number, number] }) {
      this.element = options.element
      state.markers.push(this)
    }
    setLngLat(lngLat: [number, number]) {
      this.lngLat = lngLat
      return this
    }
    addTo(map: { getContainer(): HTMLElement }) {
      map.getContainer().appendChild(this.element)
      return this
    }
    getElement() {
      return this.element
    }
    getLngLat() {
      const [lng, lat] = this.lngLat ?? [0, 0]
      return { lng, lat }
    }
    getOffset() {
      const [x, y] = this.options.offset ?? [0, 0]
      return { x, y }
    }
    remove() {
      this.removed = true
      this.element.remove()
    }
  }

  return { state, Marker }
})

vi.mock('maplibre-gl', () => ({ Marker: stub.Marker }))

import { mountVenueNameLabels, venueNameOffsetPx } from './venueNameLabels'

/** A DOMRect-shaped box with its top-left corner at (x, y). */
function rect(x: number, y: number, width: number, height: number): DOMRect {
  return {
    x,
    y,
    left: x,
    top: y,
    width,
    height,
    right: x + width,
    bottom: y + height,
    toJSON: () => ({}),
  }
}

/** Every label is 7 px a character wide and 18 px tall. */
const CHAR_PX = 7
const LINE_PX = 18

function labelElement(name: string): HTMLElement {
  const el = document.createElement('div')
  el.textContent = name
  el.getBoundingClientRect = () => rect(0, 0, name.length * CHAR_PX, LINE_PX)
  return el
}

class FakeMap {
  container = document.createElement('div')
  handlers = new Map<string, Set<() => void>>()
  /** Where each location is on screen, keyed `lng,lat`. */
  screen = new Map<string, { x: number; y: number }>()
  project = vi.fn(([lng, lat]: [number, number]) => {
    const point = this.screen.get(`${lng},${lat}`)
    if (!point) throw new Error(`no screen point for ${lng},${lat}`)
    return point
  })
  moving = false
  isMoving() {
    return this.moving
  }
  getContainer() {
    return this.container
  }
  on(event: string, handler: () => void) {
    if (!this.handlers.has(event)) this.handlers.set(event, new Set())
    this.handlers.get(event)!.add(handler)
    return this
  }
  off(event: string, handler: () => void) {
    this.handlers.get(event)?.delete(handler)
    return this
  }
  fire(event: string) {
    for (const h of [...(this.handlers.get(event) ?? [])]) h()
  }
  place(pin: { lng: number; lat: number }, x: number, y: number) {
    this.screen.set(`${pin.lng},${pin.lat}`, { x, y })
  }
}

function venue(overrides: Partial<VenuePin> & Pick<VenuePin, 'id' | 'name'>): VenuePin {
  return { lng: -112.07, lat: 33.45, upcomingShowCount: 1, nextShowLabel: '', ...overrides }
}

/** The names drawn on the map now. */
function drawnNames(map: FakeMap): string[] {
  return [...map.container.querySelectorAll('[data-testid="atlas-venue-label"]')]
    .map((el) => el.textContent ?? '')
    .sort()
}

/**
 * A stack marker as GlobeCanvas draws one: a top-anchored element lifted half
 * its 24 px badge, holding the badge and, 2 px below it, a label `labelPx`
 * wide. Child boxes are given in page coordinates far from the map, as only
 * their place inside the element counts.
 */
function stackMarker(lng: number, lat: number, labelPx: number) {
  const el = document.createElement('button')
  const badge = document.createElement('span')
  const label = document.createElement('span')
  el.append(badge, label)
  const width = Math.max(24, labelPx)
  const pageLeft = 900
  const pageTop = 700
  el.getBoundingClientRect = () => rect(pageLeft, pageTop, width, 24 + 2 + LINE_PX)
  badge.getBoundingClientRect = () => rect(pageLeft + (width - 24) / 2, pageTop, 24, 24)
  label.getBoundingClientRect = () =>
    rect(pageLeft + (width - labelPx) / 2, pageTop + 26, labelPx, LINE_PX)
  const marker = new stub.Marker({ element: el, anchor: 'top', offset: [0, -12] }).setLngLat([lng, lat])
  return marker as unknown as maplibregl.Marker
}

describe('mountVenueNameLabels', () => {
  let map: FakeMap
  beforeEach(() => {
    stub.state.markers = []
    map = new FakeMap()
  })

  const mount = (venues: VenuePin[], stacks: maplibregl.Marker[] = []) =>
    mountVenueNameLabels(map as unknown as maplibregl.Map, {
      venues,
      labelElement,
      stackMarkers: stacks,
    })

  it('hangs each name below its pin, by the pin radius plus 3 px', () => {
    const a = venue({ id: 1, name: 'Crescent Ballroom', upcomingShowCount: 9 })
    map.place(a, 100, 100)
    mount([a])
    const marker = stub.state.markers.find((m) => m.element.textContent === a.name)!
    expect(marker.options.anchor).toBe('top')
    expect(marker.options.offset).toEqual([0, venueNameOffsetPx(9)])
  })

  it('keeps the busier of two names that overlap, and lays out again only when the camera settles', () => {
    const busy = venue({ id: 1, name: 'Crescent Ballroom', upcomingShowCount: 20, lat: 33.45 })
    const quiet = venue({ id: 2, name: 'Linger Longer', upcomingShowCount: 2, lat: 33.451 })
    map.place(busy, 100, 110)
    map.place(quiet, 100, 100)
    mount([quiet, busy])
    const projectedAtMount = map.project.mock.calls.length
    expect(projectedAtMount).toBe(2)

    // A whole zoom gesture's frames: nothing is projected or redrawn.
    map.place(quiet, 100, 30)
    for (let frame = 0; frame < 60; frame++) {
      map.fire('movestart')
      map.fire('move')
      map.fire('zoom')
      map.fire('zoomend')
    }
    expect(map.project.mock.calls.length).toBe(projectedAtMount)
    expect(drawnNames(map)).toEqual(['Crescent Ballroom'])

    // The settle lays out once.
    map.fire('moveend')
    expect(map.project.mock.calls.length).toBe(projectedAtMount + 2)
    expect(drawnNames(map)).toEqual(['Crescent Ballroom', 'Linger Longer'])
  })

  it('listens for moveend alone among the camera events', () => {
    const a = venue({ id: 1, name: 'Valley Bar' })
    map.place(a, 100, 100)
    mount([a])
    expect([...map.handlers].filter(([, hs]) => hs.size > 0).map(([e]) => e)).toEqual(['moveend'])
  })

  it('hides a name that would sit on a stack marker, and shows it once clear (Valley Bar)', () => {
    const valleyBar = venue({
      id: 3,
      name: 'Valley Bar',
      upcomingShowCount: 57,
      lng: -112.074166,
      lat: 33.449975,
    })
    const stack = stackMarker(-112.07404, 33.44838, 130)
    // About z15.6: the stack's point is 60 px below the pin.
    map.place(valleyBar, 200, 340)
    map.place({ lng: -112.07404, lat: 33.44838 }, 200, 400)
    const stop = mount([valleyBar], [stack])
    expect(drawnNames(map)).toEqual(['Valley Bar'])

    // Zoomed out: the pin nearly touches the badge, and the name would sit on it.
    map.place(valleyBar, 202, 391)
    map.fire('moveend')
    expect(drawnNames(map)).toEqual([])

    // Back in: the name returns.
    map.place(valleyBar, 200, 340)
    map.fire('moveend')
    expect(drawnNames(map)).toEqual(['Valley Bar'])
    stop()
  })

  it('treats the stack badge and the stack label as separate boxes', () => {
    // A short name beside the badge, in the empty corner above the wide
    // label, overlaps neither.
    const corner = venue({ id: 4, name: 'Ash', upcomingShowCount: 1, lat: 33.46 })
    const stack = stackMarker(-112.07404, 33.44838, 130)
    map.place({ lng: -112.07404, lat: 33.44838 }, 200, 400)
    // Stack element: x 135..265, badge x 188..212 y 388..412, label y 414..432.
    // Ash's name: 21 px wide, top at its pin's y + 10, so pin (230, 379) puts
    // it at x 219.5..240.5, y 389..407: right of the badge, above the label.
    map.place(corner, 230, 379)
    mount([corner], [stack])
    expect(drawnNames(map)).toEqual(['Ash'])
  })

  it('names one venue of several at the same point', () => {
    const a = venue({ id: 1, name: 'Rebel Lounge', upcomingShowCount: 5 })
    const b = venue({ id: 2, name: 'The Van Buren', upcomingShowCount: 12 })
    map.place(a, 50, 50)
    mount([a, b])
    expect(drawnNames(map)).toEqual(['The Van Buren'])
  })

  it('keeps the marker of a name whose answer did not change', () => {
    const a = venue({ id: 1, name: 'Crescent Ballroom' })
    map.place(a, 100, 100)
    mount([a])
    const before = map.container.querySelector('[data-testid="atlas-venue-label"]')
    map.fire('moveend')
    expect(map.container.querySelector('[data-testid="atlas-venue-label"]')).toBe(before)
    expect(stub.state.markers.filter((m) => m.element.dataset.testid === 'atlas-venue-label')).toHaveLength(1)
  })

  it('measures again at the next settle a label that had no size, as in a container not yet laid out', () => {
    let laidOut = false
    const sizedLater = (name: string) => {
      const el = document.createElement('div')
      el.textContent = name
      el.getBoundingClientRect = () => rect(0, 0, laidOut ? name.length * CHAR_PX : 0, laidOut ? LINE_PX : 0)
      return el
    }
    const busy = venue({ id: 1, name: 'Crescent Ballroom', upcomingShowCount: 20, lat: 33.45 })
    const quiet = venue({ id: 2, name: 'Linger Longer', upcomingShowCount: 2, lat: 33.451 })
    map.place(busy, 100, 110)
    map.place(quiet, 100, 100)
    mountVenueNameLabels(map as unknown as maplibregl.Map, {
      venues: [quiet, busy],
      labelElement: sizedLater,
      stackMarkers: [],
    })
    // Empty boxes overlap nothing.
    expect(drawnNames(map)).toEqual(['Crescent Ballroom', 'Linger Longer'])
    laidOut = true
    map.fire('moveend')
    expect(drawnNames(map)).toEqual(['Crescent Ballroom'])
  })

  it('does not measure again on every settle for a blank name', () => {
    const blank = venue({ id: 1, name: ' ' })
    const named = venue({ id: 2, name: 'Crescent Ballroom', lat: 33.46 })
    map.place(blank, 100, 100)
    map.place(named, 100, 300)
    // A blank name draws nothing, so it measures 0 by 0.
    const build = vi.fn((name: string) => {
      const el = labelElement(name)
      const text = name.trim()
      el.getBoundingClientRect = () => rect(0, 0, text.length * CHAR_PX, text ? LINE_PX : 0)
      return el
    })
    mountVenueNameLabels(map as unknown as maplibregl.Map, {
      venues: [blank, named],
      labelElement: build,
      stackMarkers: [],
    })
    const builtAtMount = build.mock.calls.length
    map.fire('moveend')
    map.fire('moveend')
    expect(build.mock.calls.length).toBe(builtAtMount)
  })

  it("keeps a name that crosses another venue's dot: only names and stacks are checked", () => {
    const upper = venue({ id: 1, name: 'Crescent Ballroom', upcomingShowCount: 2, lat: 33.46 })
    const lower = venue({ id: 2, name: 'Valley Bar', upcomingShowCount: 20, lat: 33.45 })
    // Upper's name spans y 110..128 and covers lower's dot at y 120; lower's
    // name starts at y 134.
    map.place(upper, 100, 100)
    map.place(lower, 100, 120)
    mount([upper, lower])
    expect(drawnNames(map)).toEqual(['Crescent Ballroom', 'Valley Bar'])
  })

  it('leaves no probe behind after measuring', () => {
    const a = venue({ id: 1, name: 'Crescent Ballroom' })
    map.place(a, 100, 100)
    mount([a])
    expect(map.container.children).toHaveLength(1)
  })

  it('removes its markers and stops listening on teardown', () => {
    const a = venue({ id: 1, name: 'Crescent Ballroom' })
    map.place(a, 100, 100)
    const stop = mount([a])
    stop()
    expect(drawnNames(map)).toEqual([])
    const projected = map.project.mock.calls.length
    map.fire('moveend')
    expect(map.project.mock.calls.length).toBe(projected)
  })

  describe('web font loading', () => {
    let resolveReady: () => void = () => {}
    beforeEach(() => {
      const ready = new Promise<void>((resolve) => {
        resolveReady = resolve
      })
      Object.defineProperty(document, 'fonts', {
        configurable: true,
        value: { status: 'loading', ready },
      })
    })
    afterEach(() => {
      delete (document as { fonts?: unknown }).fonts
    })

    it('lays out again once the web font has loaded', async () => {
      const a = venue({ id: 1, name: 'Crescent Ballroom' })
      map.place(a, 100, 100)
      mount([a])
      const projected = map.project.mock.calls.length
      resolveReady()
      await Promise.resolve()
      await Promise.resolve()
      expect(map.project.mock.calls.length).toBe(projected + 1)
    })

    it('lays out with the sizes measured once the font has loaded', async () => {
      let loaded = false
      const fontSized = (name: string) => {
        const el = document.createElement('div')
        el.textContent = name
        el.getBoundingClientRect = () => rect(0, 0, loaded ? 120 : 40, LINE_PX)
        return el
      }
      const busy = venue({ id: 1, name: 'Crescent Ballroom', upcomingShowCount: 20, lat: 33.45 })
      const quiet = venue({ id: 2, name: 'Linger Longer', upcomingShowCount: 2, lat: 33.451 })
      // Side by side, 80 px apart at the same height.
      map.place(busy, 100, 100)
      map.place(quiet, 180, 100)
      mountVenueNameLabels(map as unknown as maplibregl.Map, {
        venues: [quiet, busy],
        labelElement: fontSized,
        stackMarkers: [],
      })
      expect(drawnNames(map)).toEqual(['Crescent Ballroom', 'Linger Longer'])
      loaded = true
      resolveReady()
      await Promise.resolve()
      await Promise.resolve()
      // 120 px wide, the two names now overlap and the busier keeps its own.
      expect(drawnNames(map)).toEqual(['Crescent Ballroom'])
    })

    it('leaves a font that loads mid-gesture to the settle', async () => {
      const a = venue({ id: 1, name: 'Crescent Ballroom' })
      map.place(a, 100, 100)
      mount([a])
      const projected = map.project.mock.calls.length
      map.moving = true
      resolveReady()
      await Promise.resolve()
      await Promise.resolve()
      expect(map.project.mock.calls.length).toBe(projected)
      map.moving = false
      map.fire('moveend')
      expect(map.project.mock.calls.length).toBe(projected + 1)
    })

    it('does not lay out after teardown when the font loads late', async () => {
      const a = venue({ id: 1, name: 'Crescent Ballroom' })
      map.place(a, 100, 100)
      const stop = mount([a])
      stop()
      const projected = map.project.mock.calls.length
      resolveReady()
      await Promise.resolve()
      await Promise.resolve()
      expect(map.project.mock.calls.length).toBe(projected)
      expect(drawnNames(map)).toEqual([])
    })
  })
})
