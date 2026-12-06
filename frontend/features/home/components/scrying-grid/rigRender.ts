/**
 * Canvas 2D drawing of the wordmark rig (rigField.ts holds its state).
 *
 * Dark: heat runs foreground to primary to warm white, each hot cell adds an
 * additive glow sprite, a resting halo (blurred once, reused every frame)
 * sits under the cells, and bolts are an amber glow with a bright core.
 * Light: heat runs foreground to primary with no glow, and bolts are
 * terracotta "ink cracks".
 *
 * Bolt strokes follow HeroLightning's recipe (gen weights, a glow and a core
 * in dark, one crack stroke in light) but with the rig's own tuned weights
 * and a fade-in capped at 140ms, so the two are tuned separately.
 *
 * All sizes are in canvas (device) px. The canvas is larger than the box so a
 * bolt is not cut off at the box edge; `offsetX`/`offsetY` place the box in it.
 */

import { mix, rgba, type RGB } from './sampleWordmark'
import { HOT, REST_BRIGHTNESS } from './wordmarkLook'
import {
  createRigCellLook,
  lookRigCell,
  rigHaloLevel,
  type RigCell,
  type RigField,
} from './rigField'
import type { RigTuning } from './rigTuning'

const BOLT_CORE = '255, 238, 214'
/** The halo canvas's margin around the box, CSS px: room for the blur. */
const HALO_PAD_CSS = 28
const HALO_BLUR_CSS = 5
/** The no-filter stand-in's downscale factor. */
const HALO_FALLBACK_SCALE = 6
const HALO_ALPHA = 0.5
const GLOW_SPRITE_PX = 64
/** Cells hotter than this get a glow sprite. */
const GLOW_MIN_HEAT = 0.08

export interface RigPalette {
  foreground: RGB
  primary: RGB
  isDark: boolean
}

/** Pre-rendered images the frame reuses; rebuilt on resize and theme flip. */
export interface RigSprites {
  /** Dark only. The resting cells blurred, `pad` px larger than the box on
   *  every side. */
  halo: { canvas: HTMLCanvasElement; pad: number } | null
  /** Dark only. */
  glow: HTMLCanvasElement | null
}

export interface RigView {
  /** The box's top-left in the canvas. */
  offsetX: number
  offsetY: number
  /** Canvas px per CSS px. */
  dpr: number
  /** A resting cell's base radius before brightness and heat scaling. */
  baseDot: number
  palette: RigPalette
  sprites: RigSprites
  tuning: RigTuning
  /** Paused or reduced motion: the resting frame, no bolts. */
  still: boolean
}

function restAlpha(isDark: boolean, brightness: number): number {
  return isDark ? 0.32 + 0.68 * brightness : 0.5 + 0.5 * brightness
}

function cellRadius(baseDot: number, size: number, heat: number): number {
  return baseDot * (0.7 + 0.7 * size) * (1 + heat * 0.6)
}

function newCanvas(width: number, height: number): HTMLCanvasElement {
  const canvas = document.createElement('canvas')
  canvas.width = Math.max(1, Math.round(width))
  canvas.height = Math.max(1, Math.round(height))
  return canvas
}

/** False in Safari, which does not ship canvas `filter`. */
function supportsCanvasFilter(ctx: CanvasRenderingContext2D): boolean {
  return 'filter' in ctx
}

/**
 * The resting frame's glow: the resting cells drawn once and blurred once.
 * Where canvas `filter` is missing (Safari), a downscale and smoothed upscale
 * stands in for the blur.
 */
function buildHalo(
  cells: readonly RigCell[],
  box: { width: number; height: number },
  dpr: number,
  baseDot: number,
  palette: RigPalette,
): RigSprites['halo'] {
  if (cells.length === 0) return null
  const pad = Math.round(HALO_PAD_CSS * dpr)
  const sharp = newCanvas(box.width + pad * 2, box.height + pad * 2)
  const sharpCtx = sharp.getContext('2d')
  const out = newCanvas(sharp.width, sharp.height)
  const outCtx = out.getContext('2d')
  if (!sharpCtx || !outCtx) return null
  sharpCtx.fillStyle = rgba(palette.foreground, restAlpha(true, REST_BRIGHTNESS))
  const radius = cellRadius(baseDot, REST_BRIGHTNESS, 0)
  for (const c of cells) {
    sharpCtx.beginPath()
    sharpCtx.arc(c.hx + pad, c.hy + pad, radius, 0, Math.PI * 2)
    sharpCtx.fill()
  }
  if (supportsCanvasFilter(outCtx)) {
    outCtx.filter = `blur(${Math.round(HALO_BLUR_CSS * dpr)}px)`
    outCtx.drawImage(sharp, 0, 0)
  } else {
    const small = newCanvas(
      Math.ceil(sharp.width / HALO_FALLBACK_SCALE),
      Math.ceil(sharp.height / HALO_FALLBACK_SCALE),
    )
    const smallCtx = small.getContext('2d')
    if (!smallCtx) return null
    smallCtx.imageSmoothingQuality = 'high'
    smallCtx.drawImage(sharp, 0, 0, small.width, small.height)
    outCtx.imageSmoothingQuality = 'high'
    outCtx.drawImage(small, 0, 0, out.width, out.height)
  }
  return { canvas: out, pad }
}

function buildGlow(primary: RGB): HTMLCanvasElement | null {
  const sprite = newCanvas(GLOW_SPRITE_PX, GLOW_SPRITE_PX)
  const ctx = sprite.getContext('2d')
  if (!ctx) return null
  const half = GLOW_SPRITE_PX / 2
  const gradient = ctx.createRadialGradient(half, half, 0, half, half, half)
  gradient.addColorStop(0, rgba(HOT, 0.9))
  gradient.addColorStop(0.25, rgba(primary, 0.45))
  gradient.addColorStop(1, rgba(primary, 0))
  ctx.fillStyle = gradient
  ctx.fillRect(0, 0, GLOW_SPRITE_PX, GLOW_SPRITE_PX)
  return sprite
}

export function buildRigSprites(
  field: RigField,
  dpr: number,
  baseDot: number,
  palette: RigPalette,
): RigSprites {
  if (!palette.isDark) return { halo: null, glow: null }
  return {
    halo: buildHalo(field.cells, field, dpr, baseDot, palette),
    glow: buildGlow(palette.primary),
  }
}

/** One look, reused for every cell of every frame. */
const scratchLook = createRigCellLook()
/** Hot cells, flattened (x, y, strength); refilled every frame. */
const scratchHot: number[] = []

/** Draws one frame of the field onto the whole canvas. */
export function drawRig(ctx: CanvasRenderingContext2D, field: RigField, view: RigView): void {
  const { offsetX, offsetY, dpr, baseDot, palette, sprites, tuning, still } = view
  const { foreground: fg, primary, isDark } = palette
  ctx.setTransform(1, 0, 0, 1, 0, 0)
  ctx.clearRect(0, 0, ctx.canvas.width, ctx.canvas.height)
  ctx.setTransform(1, 0, 0, 1, offsetX, offsetY)

  if (sprites.halo) {
    const { canvas: halo, pad } = sprites.halo
    ctx.globalCompositeOperation = 'lighter'
    ctx.globalAlpha = HALO_ALPHA * rigHaloLevel(field, still)
    ctx.drawImage(halo, -pad, -pad)
    ctx.globalAlpha = 1
    ctx.globalCompositeOperation = 'source-over'
  }

  const hot = scratchHot
  hot.length = 0
  const look = scratchLook
  for (const cell of field.cells) {
    lookRigCell(field, cell, tuning, still, look)
    if (look.opacity < 0.01) continue
    const heat = look.heat
    let color: RGB = fg
    if (heat > 0) {
      if (isDark) {
        color = heat < 0.5 ? mix(fg, primary, heat / 0.5) : mix(primary, HOT, Math.min(1, (heat - 0.5) / 0.5))
      } else {
        color = mix(fg, primary, Math.min(1, heat * 1.3))
      }
    }
    const alpha = restAlpha(isDark, look.brightness) * look.opacity
    ctx.fillStyle = rgba(color, alpha)
    ctx.beginPath()
    ctx.arc(look.x, look.y, cellRadius(baseDot, look.size, heat), 0, Math.PI * 2)
    ctx.fill()
    if (sprites.glow && heat > GLOW_MIN_HEAT) hot.push(look.x, look.y, heat * look.opacity)
  }

  if (sprites.glow && hot.length > 0) {
    ctx.globalCompositeOperation = 'lighter'
    for (let i = 0; i < hot.length; i += 3) {
      const strength = hot[i + 2]
      const size = (10 + 30 * strength) * dpr
      ctx.globalAlpha = Math.min(0.5, strength * 0.42)
      ctx.drawImage(sprites.glow, hot[i] - size / 2, hot[i + 1] - size / 2, size, size)
    }
    ctx.globalAlpha = 1
    ctx.globalCompositeOperation = 'source-over'
  }

  if (!still && field.bolts.length > 0) drawBolts(ctx, field, view)
  ctx.setTransform(1, 0, 0, 1, 0, 0)
}

function drawBolts(ctx: CanvasRenderingContext2D, field: RigField, view: RigView): void {
  const { dpr, palette } = view
  const { foreground: fg, primary, isDark } = palette
  const crack = mix(primary, fg, 0.4)
  const crackRgb = `${Math.round(crack[0])}, ${Math.round(crack[1])}, ${Math.round(crack[2])}`
  const glowRgb = `${primary[0]}, ${primary[1]}, ${primary[2]}`
  ctx.lineJoin = 'round'
  ctx.lineCap = 'round'
  ctx.globalCompositeOperation = isDark ? 'lighter' : 'source-over'
  for (const bolt of field.bolts) {
    const age = field.time - bolt.born
    if (age < 0) continue
    // Fades in over at most 140ms while growing, then out over the rest of
    // its life.
    const fade =
      age < bolt.growth
        ? Math.min(1, age / Math.min(bolt.growth, 140))
        : 1 - (age - bolt.growth) / (bolt.life - bolt.growth)
    if (fade <= 0) continue
    const reveal = Math.min(1, age / bolt.growth) * bolt.maxDist
    for (const s of bolt.segments) {
      if (Math.hypot(s.ax - bolt.originX, s.ay - bolt.originY) > reveal) continue
      const gen = s.gen === 0 ? 1 : s.gen === 1 ? 0.55 : 0.32
      const alpha = fade * gen
      if (alpha <= 0.01) continue
      if (isDark) {
        ctx.strokeStyle = `rgba(${glowRgb}, ${0.13 * alpha})`
        ctx.lineWidth = dpr * (s.gen === 0 ? 5 : 3)
        strokeSegment(ctx, s)
        ctx.strokeStyle = `rgba(${BOLT_CORE}, ${0.66 * alpha})`
        ctx.lineWidth = dpr * (s.gen === 0 ? 1.15 : 0.8)
        strokeSegment(ctx, s)
      } else {
        ctx.strokeStyle = `rgba(${crackRgb}, ${(0.38 + 0.24 * gen) * alpha})`
        ctx.lineWidth = dpr * (s.gen === 0 ? 1.5 : 1)
        strokeSegment(ctx, s)
      }
    }
  }
  ctx.globalCompositeOperation = 'source-over'
}

function strokeSegment(
  ctx: CanvasRenderingContext2D,
  s: { ax: number; ay: number; bx: number; by: number },
): void {
  ctx.beginPath()
  ctx.moveTo(s.ax, s.ay)
  ctx.lineTo(s.bx, s.by)
  ctx.stroke()
}
