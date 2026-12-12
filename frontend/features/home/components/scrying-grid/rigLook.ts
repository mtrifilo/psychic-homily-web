/**
 * The rig's look, shared by both drawing layers (rigRender.ts in Canvas 2D,
 * rigWebGL2Renderer.ts in WebGL2) so they draw the same frame: cell alpha,
 * radius and heat colour, the resting halo, the hot-cell glow and the bolt
 * strokes. Sizes are in canvas (device) px unless named CSS. No canvas or DOM.
 */

import type { RigBolt } from './rigField'
import type { RigPalette } from './rigRenderer'
import { mix, type RGB } from './sampleWordmark'
import { HOT } from './wordmarkLook'

/** The halo's margin around the box, CSS px: room for the blur. */
export const HALO_PAD_CSS = 28
/** The halo's Gaussian blur, CSS px (a standard deviation, as CSS `blur()`). */
export const HALO_BLUR_CSS = 5
export const HALO_ALPHA = 0.5
/** Cells hotter than this get a glow sprite (dark only). */
export const GLOW_MIN_HEAT = 0.08

type GlowStop = readonly [stop: number, colour: 'hot' | 'primary', alpha: number]

/** The glow sprite's radial gradient, centre to edge: [stop, colour, alpha].
 *  Exactly three stops, the first at 0 and the last at 1: the WebGL2 glow
 *  shader interpolates between three. */
export const GLOW_GRADIENT: readonly [GlowStop, GlowStop, GlowStop] = [
  [0, 'hot', 0.9],
  [0.25, 'primary', 0.45],
  [1, 'primary', 0],
]

/** Dark: a wide primary glow under a bright core. Light: one ink crack. Widths
 *  are CSS px (each renderer scales them by dpr), for the main path
 *  (generation 0) and for forks. */
export const BOLT_GLOW = { alpha: 0.13, width: [5, 3] } as const
export const BOLT_CORE = { colour: [255, 238, 214] as RGB, alpha: 0.66, width: [1.15, 0.8] } as const
export const BOLT_CRACK = { width: [1.5, 1] } as const

export function restAlpha(isDark: boolean, brightness: number): number {
  return isDark ? 0.32 + 0.68 * brightness : 0.5 + 0.5 * brightness
}

export function cellRadius(baseDot: number, size: number, heat: number): number {
  return baseDot * (0.7 + 0.7 * size) * (1 + heat * 0.6)
}

/** A cell's colour at `heat`, written into `out`. Dark runs foreground to
 *  primary to warm white; light runs foreground to primary. */
export function rigCellColour(palette: RigPalette, heat: number, out: RGB): RGB {
  const { foreground: fg, primary, isDark } = palette
  if (heat <= 0) return setRgb(out, fg, fg, 0)
  if (!isDark) return setRgb(out, fg, primary, Math.min(1, heat * 1.3))
  return heat < 0.5
    ? setRgb(out, fg, primary, heat / 0.5)
    : setRgb(out, primary, HOT, Math.min(1, (heat - 0.5) / 0.5))
}

function setRgb(out: RGB, a: RGB, b: RGB, t: number): RGB {
  out[0] = a[0] + (b[0] - a[0]) * t
  out[1] = a[1] + (b[1] - a[1]) * t
  out[2] = a[2] + (b[2] - a[2]) * t
  return out
}

/** A glow sprite's side, canvas px, for a hot cell of `strength`. */
export function glowSpriteSize(strength: number, dpr: number): number {
  return (10 + 30 * strength) * dpr
}

export function glowSpriteAlpha(strength: number): number {
  return Math.min(0.5, strength * 0.42)
}

/** The light theme's crack colour. */
export function crackColour(palette: RigPalette): RGB {
  const [r, g, b] = mix(palette.primary, palette.foreground, 0.4)
  return [Math.round(r), Math.round(g), Math.round(b)]
}

/** A bolt's opacity at field time `time`: in over at most 140 ms while it
 *  grows, then out over the rest of its life. 0 before it is born. */
export function boltFade(bolt: RigBolt, time: number): number {
  const age = time - bolt.born
  if (age < 0) return 0
  return age < bolt.growth
    ? Math.min(1, age / Math.min(bolt.growth, 140))
    : 1 - (age - bolt.growth) / (bolt.life - bolt.growth)
}

/** How far from its origin a bolt has grown at `time`, field px. */
export function boltReveal(bolt: RigBolt, time: number): number {
  return Math.min(1, (time - bolt.born) / bolt.growth) * bolt.maxDist
}

/** A segment's weight by generation: the main path, a fork, a fork's fork. */
export function segmentWeight(gen: number): number {
  return gen === 0 ? 1 : gen === 1 ? 0.55 : 0.32
}

export function crackAlpha(weight: number): number {
  return 0.38 + 0.24 * weight
}
