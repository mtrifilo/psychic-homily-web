/**
 * Hero Lab: the captions the lab prints under a wordmark: its preset's values
 * and a `motion="rig"` mark's live stats. Types only from the wordmark and the
 * renderer, so this loads no rig code.
 */

import type { RigRendererKind } from '@/features/home/components/scrying-grid/rigRenderer'
import type { WordmarkRigHandle } from '@/features/home/components/scrying-grid/ScryingGridWordmark'
import { WORDMARK_PRESETS } from '@/features/home/components/scrying-grid/wordmarkPresets'

/** A Record, so a new drawing layer does not compile until it has a label. */
export const RIG_RENDERER_LABELS: Record<RigRendererKind, string> = {
  webgl2: 'WebGL2',
  canvas2d: 'Canvas 2D',
}

export const RIG_RENDERER_KINDS = Object.keys(RIG_RENDERER_LABELS) as RigRendererKind[]

export function presetCaption(name: keyof typeof WORDMARK_PRESETS): string {
  const preset = WORDMARK_PRESETS[name]
  return `gapFactor ${preset.gapFactor} · bloom ${preset.bloom ? 'on (dark)' : 'off'}`
}

/** "N cells · draw X ms · drawn by R", or null before the field is built. */
export function rigStatsCaption(
  stats: ReturnType<WordmarkRigHandle['readStats']> | null | undefined,
): string | null {
  if (!stats || stats.cells === 0 || !stats.renderer) return null
  return `${stats.cells.toLocaleString()} cells · draw ${stats.drawMs.toFixed(2)} ms · drawn by ${RIG_RENDERER_LABELS[stats.renderer]}`
}
