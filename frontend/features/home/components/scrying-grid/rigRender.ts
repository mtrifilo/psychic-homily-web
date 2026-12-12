/**
 * Canvas 2D drawing of the wordmark rig (rigField.ts holds its state,
 * rigLook.ts its look): the fallback where WebGL2 cannot run.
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
 * bolt is not cut off at the box edge; the frame's offsets place the box in it.
 */

import { rgba, type RGB } from './sampleWordmark'
import { HOT, REST_BRIGHTNESS } from './wordmarkLook'
import {
  createRigCellLook,
  lookRigCell,
  rigHaloLevel,
  type RigCell,
  type RigField,
} from './rigField'
import {
  BOLT_CORE,
  BOLT_CRACK,
  BOLT_GLOW,
  boltFade,
  boltReveal,
  cellRadius,
  crackAlpha,
  crackColour,
  GLOW_GRADIENT,
  GLOW_MIN_HEAT,
  glowSpriteAlpha,
  glowSpriteSize,
  HALO_ALPHA,
  HALO_BLUR_CSS,
  HALO_PAD_CSS,
  restAlpha,
  rigCellColour,
  segmentWeight,
} from './rigLook'
import type { RigFrame, RigPalette, RigRenderer, RigScene } from './rigRenderer'

/** The no-filter stand-in's downscale factor. */
const HALO_FALLBACK_SCALE = 6
const GLOW_SPRITE_PX = 64

/** Pre-rendered images the frame reuses; rebuilt on resize and theme flip. */
interface RigSprites {
  /** Dark only. The resting cells blurred, `pad` px larger than the box on
   *  every side. */
  halo: { canvas: HTMLCanvasElement; pad: number } | null
  /** Dark only. */
  glow: HTMLCanvasElement | null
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
  for (const [stop, colour, alpha] of GLOW_GRADIENT) {
    gradient.addColorStop(stop, rgba(colour === 'hot' ? HOT : primary, alpha))
  }
  ctx.fillStyle = gradient
  ctx.fillRect(0, 0, GLOW_SPRITE_PX, GLOW_SPRITE_PX)
  return sprite
}

function buildRigSprites(scene: RigScene): RigSprites {
  const { field, dpr, baseDot, palette } = scene
  if (!palette.isDark) return { halo: null, glow: null }
  return {
    halo: buildHalo(field.cells, field, dpr, baseDot, palette),
    glow: buildGlow(palette.primary),
  }
}

/** The Canvas 2D drawing layer on `canvas`, drawing through `ctx`, its 2D
 *  context. */
export function createCanvas2DRigRenderer(
  canvas: HTMLCanvasElement,
  ctx: CanvasRenderingContext2D,
): RigRenderer {
  let scene: RigScene | null = null
  let sprites: RigSprites = { halo: null, glow: null }
  return {
    kind: 'canvas2d',
    canvas,
    prepare(next) {
      scene = next
      sprites = buildRigSprites(next)
    },
    draw(frame) {
      if (scene) drawRig(ctx, scene, sprites, frame)
    },
    dispose() {
      scene = null
      sprites = { halo: null, glow: null }
    },
  }
}

/** One look, reused for every cell of every frame. */
const scratchLook = createRigCellLook()
const scratchColour: RGB = [0, 0, 0]
/** Hot cells, flattened (x, y, strength); refilled every frame. */
const scratchHot: number[] = []

/** Draws one frame of the field onto the whole canvas. */
function drawRig(
  ctx: CanvasRenderingContext2D,
  scene: RigScene,
  sprites: RigSprites,
  frame: RigFrame,
): void {
  const { field, dpr, baseDot, palette } = scene
  const { offsetX, offsetY, tuning, still, glowLevel } = frame
  ctx.setTransform(1, 0, 0, 1, 0, 0)
  ctx.clearRect(0, 0, ctx.canvas.width, ctx.canvas.height)
  ctx.setTransform(1, 0, 0, 1, offsetX, offsetY)

  const haloAlpha = HALO_ALPHA * rigHaloLevel(field, still) * glowLevel
  if (sprites.halo && haloAlpha > 0) {
    const { canvas: halo, pad } = sprites.halo
    ctx.globalCompositeOperation = 'lighter'
    ctx.globalAlpha = haloAlpha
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
    const colour = rigCellColour(palette, heat, scratchColour)
    ctx.fillStyle = rgba(colour, restAlpha(palette.isDark, look.brightness) * look.opacity)
    ctx.beginPath()
    ctx.arc(look.x, look.y, cellRadius(baseDot, look.size, heat), 0, Math.PI * 2)
    ctx.fill()
    if (sprites.glow && heat > GLOW_MIN_HEAT) hot.push(look.x, look.y, heat * look.opacity)
  }

  if (sprites.glow && hot.length > 0) {
    ctx.globalCompositeOperation = 'lighter'
    for (let i = 0; i < hot.length; i += 3) {
      const strength = hot[i + 2]
      const size = glowSpriteSize(strength, dpr)
      ctx.globalAlpha = glowSpriteAlpha(strength)
      ctx.drawImage(sprites.glow, hot[i] - size / 2, hot[i + 1] - size / 2, size, size)
    }
    ctx.globalAlpha = 1
    ctx.globalCompositeOperation = 'source-over'
  }

  if (!still && field.bolts.length > 0) drawBolts(ctx, field, dpr, palette)
  ctx.setTransform(1, 0, 0, 1, 0, 0)
}

function drawBolts(
  ctx: CanvasRenderingContext2D,
  field: RigField,
  dpr: number,
  palette: RigPalette,
): void {
  const { primary, isDark } = palette
  const crack = crackColour(palette)
  const crackRgb = `${crack[0]}, ${crack[1]}, ${crack[2]}`
  const glowRgb = `${primary[0]}, ${primary[1]}, ${primary[2]}`
  const coreRgb = BOLT_CORE.colour.join(', ')
  ctx.lineJoin = 'round'
  ctx.lineCap = 'round'
  ctx.globalCompositeOperation = isDark ? 'lighter' : 'source-over'
  for (const bolt of field.bolts) {
    const fade = boltFade(bolt, field.time)
    if (fade <= 0) continue
    const reveal = boltReveal(bolt, field.time)
    for (const s of bolt.segments) {
      if (Math.hypot(s.ax - bolt.originX, s.ay - bolt.originY) > reveal) continue
      const weight = segmentWeight(s.gen)
      const alpha = fade * weight
      if (alpha <= 0.01) continue
      const main = s.gen === 0 ? 0 : 1
      if (isDark) {
        ctx.strokeStyle = `rgba(${glowRgb}, ${BOLT_GLOW.alpha * alpha})`
        ctx.lineWidth = dpr * BOLT_GLOW.width[main]
        strokeSegment(ctx, s)
        ctx.strokeStyle = `rgba(${coreRgb}, ${BOLT_CORE.alpha * alpha})`
        ctx.lineWidth = dpr * BOLT_CORE.width[main]
        strokeSegment(ctx, s)
      } else {
        ctx.strokeStyle = `rgba(${crackRgb}, ${crackAlpha(weight) * alpha})`
        ctx.lineWidth = dpr * BOLT_CRACK.width[main]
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
