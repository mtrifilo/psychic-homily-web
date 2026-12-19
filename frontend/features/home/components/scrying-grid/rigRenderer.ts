/**
 * The interface both of the rig's drawing layers satisfy: WebGL2
 * (rigWebGL2Renderer.ts, tried first) and Canvas 2D (rigRender.ts, the
 * fallback). Types only, so the wordmark can name them without loading the
 * rig; rigEngine.ts chooses and builds a renderer.
 *
 * The component owns the canvas's size and place in the page; a renderer
 * draws a field into whatever size the canvas has.
 */

import type { RGB } from './sampleWordmark'
import type { RigField } from './rigField'
import type { RigTuning } from './rigTuning'

export type RigRendererKind = 'webgl2' | 'canvas2d'

export interface RigPalette {
  foreground: RGB
  primary: RGB
  isDark: boolean
}

/** What a renderer prepares from: a change to any of it (a rebuilt field, a
 *  theme flip) is followed by prepare(). */
export interface RigScene {
  field: RigField
  /** Canvas px per CSS px. */
  dpr: number
  /** A resting cell's base radius before brightness and heat scaling. */
  baseDot: number
  palette: RigPalette
}

/** What changes from frame to frame. */
export interface RigFrame {
  /** The box's top-left in the canvas. */
  offsetX: number
  offsetY: number
  tuning: RigTuning
  /** The resting frame, no bolts: reduced motion, or a field with nothing
   *  moving (a paused one between interactions). */
  still: boolean
  /** Scales the resting glow (0..1): below 1 only while the rig takes over
   *  from a frame drawn without it. */
  glowLevel: number
}

export interface RigRenderer {
  readonly kind: RigRendererKind
  /** The canvas it draws on. The WebGL2 renderer creates its own; the
   *  Canvas 2D one draws on the canvas it was given. */
  readonly canvas: HTMLCanvasElement
  /** Rebuilds what is derived from the scene (the resting halo, the glow). */
  prepare(scene: RigScene): void
  /** Draws one frame of the prepared scene's field over the whole canvas. */
  draw(frame: RigFrame): void
  /** Frees what the renderer holds. The WebGL2 renderer also releases its
   *  context and takes its canvas out of the page. */
  dispose(): void
}
