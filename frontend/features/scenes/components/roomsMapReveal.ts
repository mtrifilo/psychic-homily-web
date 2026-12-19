/**
 * The smallest pan that brings a point on a map into the part of the map
 * nothing covers. Pure, so it table-tests without WebGL.
 */

/** Pixels covered along each edge of the map (a card, the zoom buttons). */
export interface RevealInsets {
  top: number
  right: number
  bottom: number
  left: number
}

/** Pixels from the point's edge to the uncovered area's edge, once inside. */
export const REVEAL_MARGIN_PX = 16

function axisOffset(at: number, start: number, end: number): number {
  // The uncovered span is too short to hold the point with its margin: aim
  // for its middle rather than oscillating between the two edges.
  if (start > end) return at - (start + end) / 2
  if (at < start) return at - start
  if (at > end) return at - end
  return 0
}

/**
 * The [dx, dy] to hand `map.panBy` (which moves the view by that many pixels,
 * so the point moves the opposite way) so that `point`, in map pixels, sits
 * inside the map less `insets`, REVEAL_MARGIN_PX in from each uncovered edge.
 * [0, 0] when it already does: a point in plain view is never moved.
 */
export function revealPanBy(
  point: { x: number; y: number },
  size: { width: number; height: number },
  insets: RevealInsets,
): [number, number] {
  const dx = axisOffset(
    point.x,
    insets.left + REVEAL_MARGIN_PX,
    size.width - insets.right - REVEAL_MARGIN_PX,
  )
  const dy = axisOffset(
    point.y,
    insets.top + REVEAL_MARGIN_PX,
    size.height - insets.bottom - REVEAL_MARGIN_PX,
  )
  return [dx, dy]
}
