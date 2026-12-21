import * as maplibregl from 'maplibre-gl'
import { type Box, boxRelativeTo } from '../basemap/globePlaces'
import { type VenueNameCandidate, labelledVenuePinIds } from '../cityView'
import type { VenuePin } from './globeTypes'
import { venuePinRadiusPx } from './venuePinLayer'

/** How far below its pin's centre a venue name's top edge sits, in CSS px. */
export function venueNameOffsetPx(upcomingShowCount: number): number {
  return Math.ceil(venuePinRadiusPx(upcomingShowCount)) + 3
}

/**
 * The anchor every stack marker is built with. The name layout places each
 * stack marker's boxes from it (MapLibre has no anchor getter), so a stack
 * marker must use this constant rather than its own literal.
 */
export const STACK_MARKER_ANCHOR = 'top'

export interface VenueNameLabelOptions {
  /** The venues to name: every pin that no stack marker names. */
  venues: readonly VenuePin[]
  /** Builds a name label element in the map's label style. */
  labelElement: (name: string) => HTMLElement
  /**
   * The stack markers on the map. Each is anchored by STACK_MARKER_ANCHOR,
   * and each child of its element (the badge and the label) is a box a venue
   * name must stay clear of.
   */
  stackMarkers: readonly maplibregl.Marker[]
}

interface Size {
  width: number
  height: number
}

/**
 * The box of an element MapLibre draws as a marker anchored by its top edge,
 * relative to the map container. At rest MapLibre rounds a marker's position
 * (the projected point plus its offset) to whole pixels, then centres the
 * element on it horizontally.
 */
function topAnchoredBox(
  point: { x: number; y: number },
  offset: { x: number; y: number },
  size: Size,
): Box {
  const x = Math.round(point.x + offset.x)
  const y = Math.round(point.y + offset.y)
  return { left: x - size.width / 2, top: y, right: x + size.width / 2, bottom: y + size.height }
}

/**
 * Draws the venue name labels on a live map as DOM markers and keeps them
 * current: laid out when mounted and on each `moveend`, which MapLibre fires
 * once at the end of every camera change (pan, zoom, a resize of the map, and
 * rotation or pitch, which this map locks). Never per animation frame: during
 * a gesture the kept names ride their pins until the settle lays them out
 * again. A layout adds and removes markers only for the names whose answer
 * changed, at once and with no transition.
 *
 * A name's box is its pin's screen point plus the label's rendered size,
 * measured from a hidden copy of the label in the map container when mounted.
 * Sizes do not depend on the camera, so a settle reuses them. The labels
 * inherit the map container's font (maplibre-gl.css sets a system stack,
 * Helvetica Neue then Arial, on `.maplibregl-map`), so no web font download
 * changes their size; should a font still be loading when they mount, they
 * are measured again and laid out again once it has loaded. Returns the
 * teardown.
 *
 * Stack marker boxes are computed from the projection too, not read from the
 * markers' live positions: MapLibre moves a marker into its rounded resting
 * place in its own `moveend` listener, which may run after this one.
 */
export function mountVenueNameLabels(
  map: maplibregl.Map,
  { venues, labelElement, stackMarkers }: VenueNameLabelOptions,
): () => void {
  const container = map.getContainer()
  const markers = new Map<number, maplibregl.Marker>()
  let stopped = false

  // Every probe is attached before any is read, so the pass costs one layout.
  const measure = (): Size[] => {
    const probes = venues.map((pin) => {
      const el = labelElement(pin.name)
      el.style.position = 'absolute'
      el.style.left = '0'
      el.style.top = '0'
      el.style.visibility = 'hidden'
      container.appendChild(el)
      return el
    })
    const sizes = probes.map((el) => {
      const r = el.getBoundingClientRect()
      return { width: r.width, height: r.height }
    })
    for (const el of probes) el.remove()
    return sizes
  }

  const stackBoxes = (): Box[] => {
    const boxes: Box[] = []
    for (const marker of stackMarkers) {
      const el = marker.getElement()
      const whole = el.getBoundingClientRect()
      const lngLat = marker.getLngLat()
      const origin = topAnchoredBox(map.project([lngLat.lng, lngLat.lat]), marker.getOffset(), {
        width: whole.width,
        height: whole.height,
      })
      // A child's place inside the element, moved to where the element rests.
      const shift = { left: whole.left - origin.left, top: whole.top - origin.top }
      for (const part of el.children) boxes.push(boxRelativeTo(part.getBoundingClientRect(), shift))
    }
    return boxes
  }

  let sizes = measure()
  const layout = () => {
    // A label measured while the container had no layout (hidden, or not
    // yet sized) has no size; measure again until every label with text has
    // one. A blank name never has a size, so it never asks for a measure.
    const unsized = sizes.some(
      (size, i) => venues[i].name.trim() !== '' && (size.width === 0 || size.height === 0),
    )
    if (unsized) sizes = measure()
    const candidates: VenueNameCandidate[] = venues.map((pin, i) => ({
      pin,
      box: topAnchoredBox(
        map.project([pin.lng, pin.lat]),
        { x: 0, y: venueNameOffsetPx(pin.upcomingShowCount) },
        sizes[i],
      ),
    }))
    const kept = labelledVenuePinIds(candidates, stackBoxes())

    for (const [id, marker] of markers) {
      if (kept.has(id)) continue
      marker.remove()
      markers.delete(id)
    }
    for (const pin of venues) {
      if (!kept.has(pin.id) || markers.has(pin.id)) continue
      const el = labelElement(pin.name)
      el.dataset.testid = 'atlas-venue-label'
      markers.set(
        pin.id,
        new maplibregl.Marker({
          element: el,
          anchor: 'top',
          offset: [0, venueNameOffsetPx(pin.upcomingShowCount)],
        })
          .setLngLat([pin.lng, pin.lat])
          .addTo(map),
      )
    }
  }

  layout()
  map.on('moveend', layout)
  const fonts = container.ownerDocument.fonts as FontFaceSet | undefined
  if (fonts && fonts.status !== 'loaded') {
    // Mid-gesture, the sizes wait for the settle's layout.
    void fonts.ready.then(() => {
      if (stopped) return
      sizes = measure()
      if (!map.isMoving()) layout()
    })
  }
  return () => {
    stopped = true
    map.off('moveend', layout)
    for (const marker of markers.values()) marker.remove()
    markers.clear()
  }
}
