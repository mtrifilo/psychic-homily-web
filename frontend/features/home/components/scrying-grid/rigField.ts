/**
 * The wordmark rig's simulation: the cells as a lighting rig that breathes in
 * place at rest, runs a left-to-right chase on arrival, and is lit and knocked
 * by the lightning strikes that pass it, then decays back to still.
 *
 * No canvas or DOM here, so the state is unit-testable and any renderer can
 * draw it (rigRender.ts draws it in Canvas 2D).
 *
 * Units: positions are in the field's own pixels (the canvas's device pixels,
 * origin at the box's top-left). Tuned distances are for a 100px-tall box and
 * are multiplied by `unit` (field px per tuned px), so the motion keeps its
 * proportions at every responsive size. Time is the field's own clock in ms,
 * advanced only by `stepRigField`, so a paused loop bills nothing to a strike
 * or the chase.
 */

import { buildBoltPath, type BoltPathOptions, type BoltSegment } from './boltGeometry'
import { REST_BRIGHTNESS, smoothstep } from './wordmarkLook'

/** The box height the tuned distances are for. */
export const RIG_TUNED_BOX_HEIGHT = 100

export interface RigTuning {
  /** Peak swing of the resting breath around REST_BRIGHTNESS. 0 is still. */
  breathAmplitude: number
  /** A strike fires after a uniformly random wait in [min, max] ms. */
  strikeIntervalMs: readonly [number, number]
  /** How far from an along strike's main path a cell is lit and knocked, in
   *  tuned px. A down strike reaches DOWN_REACH_RATIO times as far. */
  couplingReach: number
  /** A knocked cell's impulse per unit of heat, in tuned px per frame. */
  knockStrength: number
  /** How far above the box's top edge a down strike starts, in CSS px: the
   *  distance to the bottom edge of the bar above it. A real layout
   *  distance, so it is not scaled with the box. */
  strikeOriginAbove: number
}

/** The approved defaults (breath on, strikes every 5 to 10 s). Hero Lab's
 *  "Approved values" resets to these. `strikeOriginAbove` is a placeholder
 *  for a mount that measures the distance to the bar above it. */
export const RIG_TUNING: RigTuning = {
  breathAmplitude: 0.085,
  strikeIntervalMs: [5000, 10000],
  couplingReach: 46,
  knockStrength: 1.1,
  strikeOriginAbove: 40,
}

/** RIG_TUNING with the given overrides; an override left undefined keeps the
 *  approved value. */
export function resolveRigTuning(overrides?: Partial<RigTuning>): RigTuning {
  return {
    breathAmplitude: overrides?.breathAmplitude ?? RIG_TUNING.breathAmplitude,
    strikeIntervalMs: overrides?.strikeIntervalMs ?? RIG_TUNING.strikeIntervalMs,
    couplingReach: overrides?.couplingReach ?? RIG_TUNING.couplingReach,
    knockStrength: overrides?.knockStrength ?? RIG_TUNING.knockStrength,
    strikeOriginAbove: overrides?.strikeOriginAbove ?? RIG_TUNING.strikeOriginAbove,
  }
}

/** Length of the arrival chase; one along strike fires as it ends. */
export const CHASE_MS = 1150
/** When a cell's fade-in starts: its share of the box width times this. */
const CHASE_STAGGER_MS = 620
const CHASE_FADE_MS = 430
const CHASE_FLOOR = 0.1
const CHASE_PEAK_HEAT = 0.55

const HEAT_RISE_MS = 70
const HEAT_DECAY_MS = 780
/** The shipped engine's spring, damping and pointer pull, per 60 Hz frame;
 *  stepping scales them by elapsed time so motion is the same at any rate. */
const SPRING = 0.02
const DAMPING = 0.86
const POINTER_PULL = 0.0012
const FRAME_MS = 1000 / 60
/** A longer gap (a dropped frame, a resumed loop) advances the field by this
 *  much at most, so nothing jumps. */
const MAX_STEP_MS = 50
/** The timer's floor between strikes, whatever the tuning asks for. */
const MIN_STRIKE_INTERVAL_MS = 1000
/** No strike of any source (timer, chase, click, handle) starts within this
 *  of the last one, so there are never more than three in any second
 *  (WCAG 2.3.1 general flash). */
const MIN_STRIKE_GAP_MS = 334
/** An along strike starts up to this far outside the box's side, tuned px.
 *  The rig's canvas room past each side must cover it. */
export const ALONG_START_MAX_OUT = 220

const DOWN_REACH_RATIO = 54 / 46
/** A first-generation fork lights cells as if they were this much farther. */
const FORK_DISTANCE_WEIGHT = 1.7
const COUPLING_FALLOFF = 1.4
const ALONG_SHARE = 0.6

/** Below these a cell counts as cold and home. */
const COLD_HEAT = 0.004
const STILL_SPEED = 0.02
const HOME_DISTANCE = 0.05

export interface RigCell {
  /** Home position. */
  hx: number
  hy: number
  x: number
  y: number
  vx: number
  vy: number
  /** Per-cell phase of the breath's fastest term. */
  phase: number
  /** Heat as drawn: follows `flash` with a 70ms rise. */
  heat: number
  /** Heat a strike or the chase set, decaying with a 780ms time constant. */
  flash: number
  /** Heat a strike has queued for this cell, delivered at `pendingAt`, the
   *  moment the bolt's growth reaches it. 0 when nothing is queued. */
  pending: number
  pendingAt: number
  /** Unit vector away from the bolt's path: the knock's direction. */
  pushX: number
  pushY: number
  /** Pointer ignite in the last step (0..1). */
  ignite: number
}

export interface RigBolt {
  segments: BoltSegment[]
  originX: number
  originY: number
  maxDist: number
  /** Field time the bolt starts growing. */
  born: number
  life: number
  growth: number
}

export interface RigField {
  cells: RigCell[]
  bolts: RigBolt[]
  /** The field's clock, ms. */
  time: number
  /** The box, in field px. */
  width: number
  height: number
  /** Field px per tuned px. */
  unit: number
  /** Field px per CSS px. */
  pxPerCss: number
  /** Field time the arrival chase started, or null when none is running. */
  chaseStart: number | null
  /** The chase has ended and its closing along strike waits for the strike
   *  gap to open. */
  closingStrikeDue: boolean
  /** Field time of the next scheduled strike. */
  nextStrikeAt: number
  /** Field time the last strike started (-Infinity before the first). */
  lastStrikeAt: number
  random: () => number
}

export interface RigPointer {
  x: number
  y: number
  active: boolean
  /** Ignite reach, field px. */
  reach: number
}

export function createRigField({
  points,
  width,
  height,
  pxPerCss,
  tuning,
  random = Math.random,
}: {
  points: readonly { x: number; y: number }[]
  width: number
  height: number
  pxPerCss: number
  tuning: RigTuning
  random?: () => number
}): RigField {
  const field: RigField = {
    cells: points.map(p => ({
      hx: p.x,
      hy: p.y,
      x: p.x,
      y: p.y,
      vx: 0,
      vy: 0,
      phase: random() * Math.PI * 2,
      heat: 0,
      flash: 0,
      pending: 0,
      pendingAt: 0,
      pushX: 0,
      pushY: 0,
      ignite: 0,
    })),
    bolts: [],
    time: 0,
    width,
    height,
    unit: height / RIG_TUNED_BOX_HEIGHT,
    pxPerCss,
    chaseStart: null,
    closingStrikeDue: false,
    nextStrikeAt: Infinity,
    lastStrikeAt: -Infinity,
    random,
  }
  scheduleNextStrike(field, tuning)
  return field
}

function between(random: () => number, min: number, max: number): number {
  return min + random() * (max - min)
}

function clamp01(value: number): number {
  return value < 0 ? 0 : value > 1 ? 1 : value
}

/** Sets the next strike a fresh random interval from now. */
export function scheduleNextStrike(field: RigField, tuning: RigTuning): void {
  const [a, b] = tuning.strikeIntervalMs
  const min = Math.max(MIN_STRIKE_INTERVAL_MS, Math.min(a, b))
  const max = Math.max(min, a, b)
  field.nextStrikeAt = field.time + between(field.random, min, max)
}

/** Starts the arrival chase now. */
export function startChase(field: RigField): void {
  field.chaseStart = field.time
}

/** Every cell home, still and cold; no bolt, no chase. The resting frame. */
export function restRigField(field: RigField): void {
  for (const c of field.cells) {
    c.x = c.hx
    c.y = c.hy
    c.vx = 0
    c.vy = 0
    c.heat = 0
    c.flash = 0
    c.pending = 0
    c.ignite = 0
  }
  field.bolts = []
  field.chaseStart = null
  field.closingStrikeDue = false
}

/**
 * Puts a bolt in the field, growing from `start` now, and queues its heat and
 * knock on the cells within `reach` (field px) of its main path and first
 * forks. Every strike starts here, so the strike gap holds for all of them:
 * null, and nothing launched, within MIN_STRIKE_GAP_MS of the last strike.
 */
export function launchRigBolt(
  field: RigField,
  start: { x: number; y: number },
  end: { x: number; y: number },
  shape: BoltPathOptions,
  reach: number,
): RigBolt | null {
  if (!strikeGapOpen(field)) return null
  const { segments, maxDist } = buildBoltPath(start.x, start.y, end.x, end.y, shape, field.random)
  const bolt: RigBolt = {
    segments,
    originX: start.x,
    originY: start.y,
    maxDist,
    born: field.time,
    life: between(field.random, 520, 780),
    growth: between(field.random, 90, 160),
  }
  field.lastStrikeAt = field.time
  field.bolts.push(bolt)
  coupleBolt(field, bolt, reach)
  return bolt
}

/**
 * A strike lights the cells it passes: brightest on the path, falling off
 * with distance, delivered when the bolt's growth reaches the nearest point
 * so the light travels with the bolt. A cell already queued keeps the
 * stronger of the two.
 */
function coupleBolt(field: RigField, bolt: RigBolt, reach: number): void {
  if (reach <= 0) return
  const lit = bolt.segments.filter(s => s.gen <= 1)
  // Cells outside the lit segments' box grown by the reach cannot be lit.
  let minX = Infinity
  let minY = Infinity
  let maxX = -Infinity
  let maxY = -Infinity
  for (const s of lit) {
    minX = Math.min(minX, s.ax, s.bx)
    minY = Math.min(minY, s.ay, s.by)
    maxX = Math.max(maxX, s.ax, s.bx)
    maxY = Math.max(maxY, s.ay, s.by)
  }
  minX -= reach
  minY -= reach
  maxX += reach
  maxY += reach
  for (const c of field.cells) {
    if (c.hx < minX || c.hx > maxX || c.hy < minY || c.hy > maxY) continue
    let best = Infinity
    let along = 0
    let nx = 0
    let ny = 0
    for (const s of lit) {
      const vx = s.bx - s.ax
      const vy = s.by - s.ay
      const l2 = vx * vx + vy * vy || 1
      const t = clamp01(((c.hx - s.ax) * vx + (c.hy - s.ay) * vy) / l2)
      const px = s.ax + vx * t
      const py = s.ay + vy * t
      const d = Math.hypot(c.hx - px, c.hy - py)
      const weighted = d * (s.gen === 0 ? 1 : FORK_DISTANCE_WEIGHT)
      if (weighted < best) {
        best = weighted
        along = Math.hypot(px - bolt.originX, py - bolt.originY)
        nx = (c.hx - px) / (d || 1)
        ny = (c.hy - py) / (d || 1)
      }
    }
    if (best >= reach) continue
    const amount = Math.pow(1 - best / reach, COUPLING_FALLOFF)
    if (amount > c.pending) {
      c.pending = amount
      c.pendingAt = bolt.born + Math.min(1, along / bolt.maxDist) * bolt.growth
      c.pushX = nx
      c.pushY = ny
    }
  }
}

/** Enters from beyond the left or right edge and runs along the letters. */
function strikeAlong(field: RigField, tuning: RigTuning): RigBolt | null {
  const { random, width: w, height: h, unit } = field
  const fromLeft = random() < 0.5
  const out = between(random, 50, ALONG_START_MAX_OUT) * unit
  const xs = fromLeft ? -out : w + out
  const xe = fromLeft ? between(random, 0.14, 0.52) * w : between(random, 0.48, 0.86) * w
  const ys = h * between(random, 0.15, 0.85)
  const ye = h * between(random, 0.3, 0.7)
  const len = Math.abs(xe - xs)
  return launchRigBolt(
    field,
    { x: xs, y: ys },
    { x: xe, y: ye },
    { amp: Math.min(len * 0.13, h * 0.6), forkChance: 0.9, forkLength: 0.45 },
    tuning.couplingReach * unit,
  )
}

/** Drops from the bar above into one letter, ending at `x` (field px; a
 *  random letter when omitted). */
function strikeDown(field: RigField, tuning: RigTuning, x?: number): RigBolt | null {
  const { random, width: w, height: h, unit } = field
  const endX = x ?? between(random, 0.08, 0.92) * w
  const startX = endX + between(random, -70, 70) * unit
  return launchRigBolt(
    field,
    { x: startX, y: -tuning.strikeOriginAbove * field.pxPerCss },
    { x: endX, y: h * between(random, 0.45, 0.8) },
    { forkChance: 0.9, forkLength: 0.6 },
    tuning.couplingReach * DOWN_REACH_RATIO * unit,
  )
}

/** One strike of either kind, at the approved odds. */
function strikeEither(field: RigField, tuning: RigTuning): RigBolt | null {
  return field.random() < ALONG_SHARE ? strikeAlong(field, tuning) : strikeDown(field, tuning)
}

function strikeGapOpen(field: RigField): boolean {
  return field.time - field.lastStrikeAt >= MIN_STRIKE_GAP_MS
}

/**
 * A strike someone asked for: down at `x` (field px) when given, else one of
 * either kind. Null, and nothing fires, within MIN_STRIKE_GAP_MS of the last
 * strike.
 */
export function requestRigStrike(field: RigField, tuning: RigTuning, x?: number): RigBolt | null {
  // Checked before the shape is drawn, so a refused request uses no randoms.
  if (!strikeGapOpen(field)) return null
  return x === undefined ? strikeEither(field, tuning) : strikeDown(field, tuning, x)
}

/**
 * Moves a rebuilt field onto an old one's clock (time, chase, schedule, last
 * strike), so a resize mid-chase carries on instead of restarting the
 * field's timeline. Bolts and heat are not carried: they are in the old
 * field's pixels.
 */
export function carryRigClock(from: RigField, to: RigField): void {
  to.time = from.time
  to.chaseStart = from.chaseStart
  to.closingStrikeDue = from.closingStrikeDue
  to.nextStrikeAt = from.nextStrikeAt
  to.lastStrikeAt = from.lastStrikeAt
}

/**
 * Advances the field by `elapsedMs`: the chase and its closing strike, the
 * strike schedule, each cell's queued heat and knock, its heat, the pointer's
 * pull and the spring home. Not called while the field is still (paused or
 * reduced motion).
 */
export function stepRigField(
  field: RigField,
  elapsedMs: number,
  tuning: RigTuning,
  pointer: RigPointer | null,
): void {
  const dt = Math.min(MAX_STEP_MS, Math.max(0, elapsedMs))
  field.time += dt
  const now = field.time
  if (field.chaseStart !== null && now - field.chaseStart >= CHASE_MS) {
    field.chaseStart = null
    field.closingStrikeDue = true
  }
  // The closing strike is delayed by the gap, never dropped.
  if (field.closingStrikeDue && strikeGapOpen(field)) {
    field.closingStrikeDue = false
    strikeAlong(field, tuning)
  }
  if (now >= field.nextStrikeAt) {
    // The arrival owns its strikes: the timer does not take the gap from
    // the closing strike.
    if (field.chaseStart === null && !field.closingStrikeDue) strikeEither(field, tuning)
    scheduleNextStrike(field, tuning)
  }
  if (field.bolts.length > 0) field.bolts = field.bolts.filter(b => now - b.born < b.life)

  const k = dt / FRAME_MS
  const damping = Math.pow(DAMPING, k)
  const heatDecay = Math.exp(-dt / HEAT_DECAY_MS)
  const heatRise = 1 - Math.exp(-dt / HEAT_RISE_MS)
  const knock = tuning.knockStrength * field.unit
  const pointerOn = pointer !== null && pointer.active && pointer.reach > 0
  for (const c of field.cells) {
    if (c.pending > 0 && now >= c.pendingAt) {
      c.flash = Math.max(c.flash, c.pending)
      c.vx += c.pushX * c.pending * knock
      c.vy += c.pushY * c.pending * knock
      c.pending = 0
    }
    c.flash *= heatDecay
    c.heat += (c.flash - c.heat) * heatRise
    c.ignite = 0
    if (pointerOn) {
      const dx = pointer.x - c.hx
      const dy = pointer.y - c.hy
      const d = Math.hypot(dx, dy)
      if (d < pointer.reach) {
        c.ignite = 1 - d / pointer.reach
        c.vx += dx * c.ignite * POINTER_PULL * k
        c.vy += dy * c.ignite * POINTER_PULL * k
      }
    }
    c.vx += (c.hx - c.x) * SPRING * k
    c.vy += (c.hy - c.y) * SPRING * k
    c.vx *= damping
    c.vy *= damping
    c.x += c.vx * k
    c.y += c.vy * k
  }
}

/** Nothing would change on the next step but the breath: no chase, no bolt,
 *  every cell cold, home and still. */
export function rigFieldIsQuiet(field: RigField): boolean {
  if (field.chaseStart !== null || field.closingStrikeDue || field.bolts.length > 0) return false
  for (const c of field.cells) {
    if (c.flash > COLD_HEAT || c.heat > COLD_HEAT || c.pending > 0 || c.ignite > 0) return false
    if (Math.abs(c.vx) + Math.abs(c.vy) > STILL_SPEED) return false
    if (Math.abs(c.x - c.hx) + Math.abs(c.y - c.hy) > HOME_DISTANCE) return false
  }
  return true
}

/** The resting breath: standing waves that change in place and never travel
 *  (periods of about 15s, 20s and 7s). Positions in tuned px. */
export function breathBrightness(cell: RigCell, field: RigField, amplitude: number): number {
  if (amplitude === 0) return REST_BRIGHTNESS
  const x = cell.hx / field.unit
  const y = cell.hy / field.unit
  const t = field.time
  const s1 = Math.sin(x * 0.011 + y * 0.02) * Math.sin(t * 0.00042)
  const s2 = Math.sin(x * 0.023 - y * 0.031 + 1.7) * Math.sin(t * 0.00031 + 2.1)
  const s3 = Math.sin(t * 0.0009 + cell.phase)
  return REST_BRIGHTNESS + amplitude * (0.55 * s1 + 0.33 * s2 + 0.12 * s3)
}

/** How a cell is drawn in one frame. */
export interface RigCellLook {
  /** Position, field px. */
  x: number
  y: number
  /** Drives opacity (0..1). */
  brightness: number
  /** Drives radius (0..1). */
  size: number
  /** Drives colour and radius (0..1.2). */
  heat: number
  /** The chase's opacity multiplier (0..1). */
  opacity: number
}

export function createRigCellLook(): RigCellLook {
  return { x: 0, y: 0, brightness: REST_BRIGHTNESS, size: REST_BRIGHTNESS, heat: 0, opacity: 1 }
}

/**
 * Writes into `out` how `cell` is drawn now. `still` (paused, reduced
 * motion) gives the resting frame: home, REST_BRIGHTNESS, cold, full opacity.
 */
export function lookRigCell(
  field: RigField,
  cell: RigCell,
  tuning: RigTuning,
  still: boolean,
  out: RigCellLook,
): RigCellLook {
  if (still) {
    out.x = cell.hx
    out.y = cell.hy
    out.brightness = REST_BRIGHTNESS
    out.size = REST_BRIGHTNESS
    out.heat = 0
    out.opacity = 1
    return out
  }
  const b = breathBrightness(cell, field, tuning.breathAmplitude)
  let heat = Math.min(1.2, cell.heat + cell.ignite * 0.8)
  let opacity = 1
  if (field.chaseStart !== null) {
    const local =
      (field.time - field.chaseStart - (cell.hx / field.width) * CHASE_STAGGER_MS) / CHASE_FADE_MS
    opacity = CHASE_FLOOR + (1 - CHASE_FLOOR) * smoothstep(0, 1, local)
    if (local > 0 && local < 1) heat = Math.max(heat, Math.sin(Math.PI * local) * CHASE_PEAK_HEAT)
  }
  out.x = cell.x
  out.y = cell.y
  out.brightness = clamp01(b + heat * 0.8)
  out.size = clamp01(b + heat * 0.6)
  out.heat = heat
  out.opacity = opacity
  return out
}

/** The resting halo's strength (0..1): it rises with the chase. */
export function rigHaloLevel(field: RigField, still: boolean): number {
  if (still || field.chaseStart === null) return 1
  return smoothstep(0.3, 1, (field.time - field.chaseStart) / CHASE_MS)
}
