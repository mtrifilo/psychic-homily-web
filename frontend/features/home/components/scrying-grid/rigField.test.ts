import { describe, it, expect } from 'vitest'
import {
  breathBrightness,
  carryRigClock,
  CHASE_MS,
  createRigCellLook,
  createRigField,
  launchRigBolt,
  lookRigCell,
  requestRigStrike,
  restRigField,
  rigFieldIsQuiet,
  startChase,
  stepRigField,
  type RigCell,
  type RigField,
} from './rigField'
import { resolveRigTuning, RIG_TUNING } from './rigTuning'
import { REST_BRIGHTNESS } from './wordmarkLook'
import { seededRandom } from '@/test/seededRandom'

const REACH = RIG_TUNING.couplingReach
/** No timed strike during a test unless it asks for one. */
const NO_TIMER = { ...RIG_TUNING, strikeIntervalMs: [1e9, 1e9] as const }

/** A field in the 1084x100 box at 1 px per CSS px (unit 1): a row of cells on
 *  y = 50, plus cells off the row at the given distances. */
function rowField(offRow: number[] = []): RigField {
  const points = []
  for (let x = 0; x <= 400; x += 4) points.push({ x, y: 50 })
  for (const d of offRow) points.push({ x: 200, y: 50 + d })
  return createRigField({
    points,
    width: 1084,
    height: 100,
    pxPerCss: 1,
    tuning: NO_TIMER,
    random: seededRandom(1),
  })
}

function cellAt(field: RigField, x: number, y: number): RigCell {
  const cell = field.cells.find(c => c.hx === x && c.hy === y)
  if (!cell) throw new Error(`no cell at ${x},${y}`)
  return cell
}

/** A straight bolt along the row, from x = 0 to 400. */
function straightBolt(field: RigField) {
  const bolt = launchRigBolt(field, { x: 0, y: 50 }, { x: 400, y: 50 }, { amp: 0, forkChance: 0 }, REACH)
  if (!bolt) throw new Error('strike gap closed')
  return bolt
}

/** Bolts that started beyond the box's left or right edge: along strikes. */
function alongBolts(field: RigField) {
  return field.bolts.filter(b => b.originX < 0 || b.originX > field.width)
}

function run(field: RigField, ms: number, stepMs = 1000 / 60) {
  for (let t = 0; t < ms; t += stepMs) stepRigField(field, stepMs, NO_TIMER, null)
}

describe('rig field coupling', () => {
  it('lights a cell on the bolt path to full heat when the bolt growth reaches it, not before', () => {
    const field = rowField()
    const bolt = straightBolt(field)
    const cell = cellAt(field, 200, 50)
    // Halfway along the path: halfway through the growth.
    const reachedAt = bolt.born + 0.5 * bolt.growth

    while (field.time + 2 < reachedAt) {
      stepRigField(field, 2, NO_TIMER, null)
      expect(cell.flash).toBe(0)
    }
    while (field.time < reachedAt) stepRigField(field, 2, NO_TIMER, null)
    // Delivered at full strength, less one 2ms step of decay.
    expect(cell.flash).toBeGreaterThan(0.99)
    // The drawn heat follows within a few frames.
    run(field, 120)
    expect(cell.heat).toBeGreaterThan(0.6)
  })

  it('lights the far end of the path later than the near end', () => {
    const field = rowField()
    straightBolt(field)
    const near = cellAt(field, 40, 50)
    const far = cellAt(field, 360, 50)
    expect(near.pendingAt).toBeLessThan(far.pendingAt)
  })

  it('gives no heat to a cell beyond the coupling reach', () => {
    const field = rowField([REACH + 4])
    straightBolt(field)
    const beyond = cellAt(field, 200, 50 + REACH + 4)
    expect(beyond.pending).toBe(0)
    run(field, 1000)
    expect(beyond.flash).toBe(0)
    expect(beyond.heat).toBe(0)
    expect(beyond.x).toBe(beyond.hx)
    expect(beyond.y).toBe(beyond.hy)
  })

  it('knocks a nearby cell away from the path and returns it to within 0.05px of home', () => {
    const field = rowField([10])
    straightBolt(field)
    const cell = cellAt(field, 200, 60)
    let farthest = 0
    for (let t = 0; t < 400; t += 1000 / 60) {
      stepRigField(field, 1000 / 60, NO_TIMER, null)
      farthest = Math.max(farthest, cell.y - cell.hy)
    }
    // Away from the path: the path is above it, so it is pushed down.
    expect(farthest).toBeGreaterThan(1)
    run(field, 4000)
    expect(Math.abs(cell.x - cell.hx)).toBeLessThan(0.05)
    expect(Math.abs(cell.y - cell.hy)).toBeLessThan(0.05)
  })

  it('knocks a cell as far at 30, 60 and 120 frames a second', () => {
    const peak = (stepMs: number) => {
      const field = rowField([10])
      straightBolt(field)
      const cell = cellAt(field, 200, 60)
      let farthest = 0
      for (let t = 0; t < 600; t += stepMs) {
        stepRigField(field, stepMs, NO_TIMER, null)
        farthest = Math.max(farthest, cell.y - cell.hy)
      }
      return farthest
    }
    const at60 = peak(1000 / 60)
    expect(peak(1000 / 30)).toBeCloseTo(at60, 0)
    expect(peak(1000 / 120)).toBeCloseTo(at60, 0)
  })

  it('scales its reach with the box: a cell 40px off lights in a 100px box but not a 56px one', () => {
    for (const [height, lit] of [
      [100, true],
      [56, false],
    ] as const) {
      const field = createRigField({
        points: [{ x: 200, y: 10 + 40 }],
        width: 600,
        height,
        pxPerCss: 1,
        tuning: NO_TIMER,
        random: seededRandom(2),
      })
      launchRigBolt(field, { x: 0, y: 10 }, { x: 400, y: 10 }, { amp: 0, forkChance: 0 }, REACH * field.unit)
      expect(field.cells[0].pending > 0).toBe(lit)
    }
  })
})

describe('rig field at rest', () => {
  it('leaves every cell at rest brightness and home while still (paused or reduced motion)', () => {
    const field = rowField([10])
    straightBolt(field)
    startChase(field)
    run(field, 120)
    // Mid-strike: some cells are hot and moving.
    expect(field.cells.some(c => c.heat > 0.1)).toBe(true)

    const look = createRigCellLook()
    // Drawn still, the field's state is not shown at all.
    for (const cell of field.cells) {
      lookRigCell(field, cell, NO_TIMER, true, look)
      expect(look).toEqual({
        x: cell.hx,
        y: cell.hy,
        brightness: REST_BRIGHTNESS,
        size: REST_BRIGHTNESS,
        heat: 0,
        opacity: 1,
      })
    }
    // And going still clears it, so nothing resumes mid-strike.
    restRigField(field)
    expect(field.bolts).toEqual([])
    expect(field.chaseStart).toBeNull()
    for (const cell of field.cells) {
      expect([cell.x, cell.y, cell.vx, cell.vy]).toEqual([cell.hx, cell.hy, 0, 0])
      expect([cell.heat, cell.flash, cell.pending]).toEqual([0, 0, 0])
    }
    expect(rigFieldIsQuiet(field)).toBe(true)
  })

  it('breathes in place around the rest brightness, within the amplitude, and not at all at 0', () => {
    const field = rowField()
    const cell = cellAt(field, 120, 50)
    const seen = new Set<number>()
    for (let t = 0; t < 20_000; t += 500) {
      field.time = t
      const b = breathBrightness(cell, field, RIG_TUNING.breathAmplitude)
      expect(Math.abs(b - REST_BRIGHTNESS)).toBeLessThanOrEqual(RIG_TUNING.breathAmplitude)
      seen.add(Math.round(b * 1000))
      expect(breathBrightness(cell, field, 0)).toBe(REST_BRIGHTNESS)
    }
    expect(seen.size).toBeGreaterThan(5)
  })

  it('is quiet when new, busy while a bolt is out, and quiet again once it has decayed', () => {
    const field = rowField([10])
    expect(rigFieldIsQuiet(field)).toBe(true)
    straightBolt(field)
    expect(rigFieldIsQuiet(field)).toBe(false)
    run(field, 6000)
    expect(rigFieldIsQuiet(field)).toBe(true)
  })
})

describe('rig field arrival and timer', () => {
  it('runs the chase from faint cells, then fires one along strike as it ends', () => {
    const field = rowField()
    startChase(field)
    const look = createRigCellLook()
    lookRigCell(field, field.cells[0], NO_TIMER, false, look)
    expect(look.opacity).toBeCloseTo(0.1)
    run(field, CHASE_MS - 20)
    expect(field.bolts).toHaveLength(0)
    run(field, 40)
    expect(field.chaseStart).toBeNull()
    expect(field.bolts).toHaveLength(1)
    // An along strike starts beyond the box's left or right edge.
    const { originX } = field.bolts[0]
    expect(originX < 0 || originX > field.width).toBe(true)
  })

  it('runs a chase over lit cells without dimming them, its heat left to right, then strikes', () => {
    const field = rowField()
    startChase(field, 'lit')
    const look = createRigCellLook()
    const left = field.cells[10]
    const right = field.cells[90]
    let leftHotAt: number | null = null
    let rightHotAt: number | null = null
    while (field.time < CHASE_MS - 20) {
      for (const cell of field.cells) {
        lookRigCell(field, cell, NO_TIMER, false, look)
        expect(look.opacity).toBe(1)
      }
      lookRigCell(field, left, NO_TIMER, false, look)
      if (leftHotAt === null && look.heat > 0.3) leftHotAt = field.time
      lookRigCell(field, right, NO_TIMER, false, look)
      if (rightHotAt === null && look.heat > 0.3) rightHotAt = field.time
      run(field, 10)
    }
    expect(leftHotAt).not.toBeNull()
    expect(rightHotAt).not.toBeNull()
    expect(leftHotAt!).toBeLessThan(rightHotAt!)
    run(field, 40)
    expect(field.bolts).toHaveLength(1)
  })

  it('strikes on its timer, within the tuned interval', () => {
    const tuning = resolveRigTuning({ strikeIntervalMs: [5000, 10000] })
    const field = createRigField({
      points: [{ x: 10, y: 10 }],
      width: 1084,
      height: 100,
      pxPerCss: 1,
      tuning,
      random: seededRandom(9),
    })
    expect(field.nextStrikeAt).toBeGreaterThanOrEqual(5000)
    expect(field.nextStrikeAt).toBeLessThanOrEqual(10000)
    const due = field.nextStrikeAt
    while (field.time < due - 20) stepRigField(field, 16, tuning, null)
    expect(field.bolts).toHaveLength(0)
    stepRigField(field, 16, tuning, null)
    stepRigField(field, 16, tuning, null)
    expect(field.bolts).toHaveLength(1)
    expect(field.nextStrikeAt - field.time).toBeGreaterThanOrEqual(5000 - 32)
  })

  it('fires no timed strike with timed strikes off, while a requested one still runs', () => {
    const tuning = resolveRigTuning({ strikeIntervalMs: [5000, 5000] })
    const field = createRigField({
      points: [{ x: 10, y: 10 }],
      width: 1084,
      height: 100,
      pxPerCss: 1,
      tuning,
      random: seededRandom(9),
    })
    const due = field.nextStrikeAt
    while (field.time < due + 2000) {
      stepRigField(field, 16, tuning, null, { timedStrikes: false })
    }
    expect(field.bolts).toHaveLength(0)
    expect(field.nextStrikeAt).toBe(due)

    expect(requestRigStrike(field, tuning, 10)).not.toBeNull()
    stepRigField(field, 16, tuning, null, { timedStrikes: false })
    expect(field.bolts).toHaveLength(1)
  })

  it('schedules no strike in a tuning without timed strikes, while the closing strike and a requested one still run', () => {
    const tuning = resolveRigTuning({ timedStrikes: false, strikeIntervalMs: [1000, 1000] })
    const field = createRigField({
      points: [{ x: 10, y: 10 }],
      width: 1084,
      height: 100,
      pxPerCss: 1,
      tuning,
      random: seededRandom(9),
    })
    expect(field.nextStrikeAt).toBe(Infinity)
    startChase(field)
    while (field.time < CHASE_MS + 40) stepRigField(field, 16, tuning, null)
    expect(field.bolts).toHaveLength(1)
    const closingStrikeAt = field.lastStrikeAt
    while (field.time < 120_000) stepRigField(field, 16, tuning, null)
    expect(field.lastStrikeAt).toBe(closingStrikeAt)
    expect(field.nextStrikeAt).toBe(Infinity)

    expect(requestRigStrike(field, tuning, 10)).not.toBeNull()
    stepRigField(field, 16, tuning, null)
    expect(field.bolts).toHaveLength(1)
  })

  it('never strikes more than once a second, whatever the tuning asks', () => {
    const tuning = resolveRigTuning({ strikeIntervalMs: [0, 10] })
    const field = createRigField({
      points: [{ x: 10, y: 10 }],
      width: 1084,
      height: 100,
      pxPerCss: 1,
      tuning,
      random: seededRandom(4),
    })
    expect(field.nextStrikeAt).toBeGreaterThanOrEqual(1000)
  })

  it('lets no more than three strikes start in any second, however fast they are asked for', () => {
    const field = rowField()
    const started: number[] = []
    for (let i = 0; i < 60; i++) {
      if (requestRigStrike(field, NO_TIMER, 200)) started.push(field.time)
      stepRigField(field, 50, NO_TIMER, null)
    }
    expect(started.length).toBeGreaterThan(3)
    for (const t of started) {
      expect(started.filter(u => u >= t && u < t + 1000).length).toBeLessThanOrEqual(3)
    }
  })

  it('launches nothing inside the gap, whatever starts the strike', () => {
    const field = rowField()
    straightBolt(field)
    expect(
      launchRigBolt(field, { x: 0, y: 50 }, { x: 400, y: 50 }, { amp: 0, forkChance: 0 }, REACH),
    ).toBeNull()
    expect(field.bolts).toHaveLength(1)
  })

  it('delays the closing strike past a strike asked for as the chase ends, not drops it', () => {
    const field = rowField()
    startChase(field)
    run(field, 1000)
    expect(requestRigStrike(field, NO_TIMER, 200)).not.toBeNull()
    run(field, 200)
    expect(field.chaseStart).toBeNull()
    expect(alongBolts(field)).toHaveLength(0)
    run(field, 200)
    expect(alongBolts(field)).toHaveLength(1)
    // Once the gap after the requested strike (at 1000) has opened.
    expect(alongBolts(field)[0].born).toBeGreaterThanOrEqual(1000 + 334)
  })

  it('keeps the timer from taking the closing strike, at the shortest interval', () => {
    const tuning = resolveRigTuning({ strikeIntervalMs: [1000, 1000] })
    const field = createRigField({
      points: [{ x: 10, y: 50 }],
      width: 1084,
      height: 100,
      pxPerCss: 1,
      tuning,
      random: seededRandom(5),
    })
    startChase(field)
    while (field.time < CHASE_MS + 20) stepRigField(field, 16, tuning, null)
    // One strike only: the closing one, as the chase ends, not the timer's.
    expect(field.bolts).toHaveLength(1)
    expect(alongBolts(field)).toHaveLength(1)
    expect(field.bolts[0].born).toBeGreaterThanOrEqual(CHASE_MS)
  })

  it('holds a timed strike that falls inside the gap after a requested one', () => {
    const tuning = resolveRigTuning({ strikeIntervalMs: [5000, 5000] })
    const field = rowField()
    field.nextStrikeAt = 100
    requestRigStrike(field, tuning)
    for (let i = 0; i < 3; i++) stepRigField(field, 50, tuning, null)
    // The timer came due at 100, inside the gap: no second strike, and the
    // next one is rescheduled from now.
    expect(field.lastStrikeAt).toBe(0)
    expect(field.nextStrikeAt).toBeGreaterThan(1000)
  })

  it('drops a requested down strike from the strike origin above the box to the asked x', () => {
    const field = createRigField({
      points: [{ x: 10, y: 10 }],
      width: 1084,
      height: 100,
      pxPerCss: 2,
      tuning: NO_TIMER,
      random: seededRandom(3),
    })
    const bolt = requestRigStrike(field, NO_TIMER, 300)!
    expect(bolt.originY).toBe(-NO_TIMER.strikeOriginAbove * 2)
    expect(bolt.segments.some(s => s.gen === 0 && s.bx === 300)).toBe(true)
  })

  it('carries a chase across a rebuild instead of restarting or dropping it', () => {
    const before = rowField()
    startChase(before)
    run(before, 500)
    const after = rowField()
    carryRigClock(before, after)
    expect(after.time).toBe(before.time)
    expect(after.chaseStart).toBe(before.chaseStart)
    expect(after.chaseFloor).toBe(before.chaseFloor)
    const a = createRigCellLook()
    const b = createRigCellLook()
    lookRigCell(before, before.cells[50], NO_TIMER, false, a)
    lookRigCell(after, after.cells[50], NO_TIMER, false, b)
    expect(b.opacity).toBeCloseTo(a.opacity)
  })

  it('keeps the approved value for an override left undefined', () => {
    expect(resolveRigTuning({ breathAmplitude: undefined, knockStrength: 2 })).toEqual({
      ...RIG_TUNING,
      knockStrength: 2,
    })
  })
})
