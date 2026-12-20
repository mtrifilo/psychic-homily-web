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

/** A marker's on-screen size at the opening view and at three times its zoom. */
export interface MarkerSizeRule {
  readonly atOpeningPx: number
  readonly atThreeTimesPx: number
  /** The curve's exponent: the one that passes through both points. */
  readonly exponent: number
}

function markerSizeRule(atOpeningPx: number, atThreeTimesPx: number): MarkerSizeRule {
  return {
    atOpeningPx,
    atThreeTimesPx,
    exponent: Math.log(atThreeTimesPx / atOpeningPx) / Math.log(3),
  }
}

/** Artist dot DIAMETER. */
export const ARTIST_DOT_DIAMETER = markerSizeRule(6, 9)

/** Label square WIDTH. */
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

/**
 * Half a marker's on-screen size, in MAP units at `zoom`: the radius a dot is
 * drawn at, or the half-width of a square, on a canvas already in map space.
 */
export function markerMapRadius(
  rule: MarkerSizeRule,
  zoom: number,
  openingZoom: number | null,
): number {
  return markerScreenSize(rule, zoom, openingZoom) / 2 / zoom
}

/**
 * The two marker radii in SCREEN px at one zoom: an artist dot's radius and a
 * label square's half-width.
 */
export interface SceneMapMarkerRadii {
  artist: number
  label: number
}

export function sceneMapMarkerRadii(
  zoom: number,
  openingZoom: number | null,
): SceneMapMarkerRadii {
  return {
    artist: markerScreenSize(ARTIST_DOT_DIAMETER, zoom, openingZoom) / 2,
    label: markerScreenSize(LABEL_SQUARE_WIDTH, zoom, openingZoom) / 2,
  }
}
