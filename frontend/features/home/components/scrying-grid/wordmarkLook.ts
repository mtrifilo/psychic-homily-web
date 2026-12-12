/**
 * Look constants and easing shared by every motion mode of the Scrying Grid
 * wordmark (the shimmer loop and the rig). No canvas or DOM.
 */

import type { RGB } from './sampleWordmark'

/** A cell's brightness in the resting frame (0..1), every motion mode. */
export const REST_BRIGHTNESS = 0.72

/** Dark mode's hottest colour: a warm white. */
export const HOT: RGB = [255, 244, 224]

export function smoothstep(edge0: number, edge1: number, x: number): number {
  const t = Math.max(0, Math.min(1, (x - edge0) / (edge1 - edge0)))
  return t * t * (3 - 2 * t)
}
