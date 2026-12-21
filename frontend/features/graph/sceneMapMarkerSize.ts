/**
 * How big the whole map's markers are on screen, at any zoom.
 *
 * Markers are sized in SCREEN pixels from the opening view, not in map units:
 * a dot drawn in map units grows as fast as the zoom does, so zooming in never
 * separates a crowd. Here a marker grows slowly, along a power curve through
 * two fixed points: its size at the opening view (`k0`, the zoom the first fit
 * lands on) and its size at three times that zoom. The same curve continues
 * below `k0` and above three times it, with no floor and no ceiling.
 *
 * Pure, so the canvas, its pointer areas and its label placement all read one
 * answer for one zoom.
 */

/** A marker's on-screen size at the opening view, and how fast it grows. */
export interface MarkerSizeRule {
  readonly atOpeningPx: number
  /** The exponent of the curve through the opening and three-times points. */
  readonly exponent: number
}

function markerSizeRule(atOpeningPx: number, atThreeTimesPx: number): MarkerSizeRule {
  return { atOpeningPx, exponent: Math.log(atThreeTimesPx / atOpeningPx) / Math.log(3) }
}

/** Artist dot DIAMETER: 6 px at the opening view, 9 px at three times its zoom. */
export const ARTIST_DOT_DIAMETER = markerSizeRule(6, 9)

/** Label square WIDTH: 12 px at the opening view, 16 px at three times its zoom. */
export const LABEL_SQUARE_WIDTH = markerSizeRule(12, 16)

/**
 * A marker's on-screen size at `zoom`, given the opening view's zoom.
 *
 * Until the opening zoom is known (the canvas has not fitted yet) every zoom
 * counts as the opening view.
 */
export function markerScreenSize(
  rule: MarkerSizeRule,
  zoom: number,
  openingZoom: number | null,
): number {
  if (openingZoom === null || !(openingZoom > 0) || !(zoom > 0)) return rule.atOpeningPx
  return rule.atOpeningPx * (zoom / openingZoom) ** rule.exponent
}

/** An artist dot's radius and a label square's half-width, in one unit. */
export interface SceneMapMarkerRadii {
  artist: number
  label: number
}

/** Both marker radii in SCREEN px at one zoom. */
export function sceneMapMarkerRadii(
  zoom: number,
  openingZoom: number | null,
): SceneMapMarkerRadii {
  return {
    artist: markerScreenSize(ARTIST_DOT_DIAMETER, zoom, openingZoom) / 2,
    label: markerScreenSize(LABEL_SQUARE_WIDTH, zoom, openingZoom) / 2,
  }
}

/**
 * Both marker radii in MAP units at one zoom, for a canvas already in map
 * space. Every node in a frame is painted at the same zoom, so the returned
 * function recomputes only when the zoom or the opening zoom changes and
 * otherwise hands back the same object.
 */
export function createMapRadiiCache(): (
  zoom: number,
  openingZoom: number | null,
) => SceneMapMarkerRadii {
  let cachedZoom = Number.NaN
  let cachedOpeningZoom: number | null = null
  let radii: SceneMapMarkerRadii = { artist: 0, label: 0 }
  return (zoom, openingZoom) => {
    if (zoom !== cachedZoom || openingZoom !== cachedOpeningZoom) {
      const screen = sceneMapMarkerRadii(zoom, openingZoom)
      radii = { artist: screen.artist / zoom, label: screen.label / zoom }
      cachedZoom = zoom
      cachedOpeningZoom = openingZoom
    }
    return radii
  }
}
