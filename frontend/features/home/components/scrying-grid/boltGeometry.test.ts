import { describe, it, expect } from 'vitest'
import { buildBoltPath, type BoltSegment } from './boltGeometry'

/** A small seeded generator, so a shape can be built twice. */
function seeded(seed: number): () => number {
  let a = seed >>> 0
  return () => {
    a = (a + 0x6d2b79f5) >>> 0
    let t = a
    t = Math.imul(t ^ (t >>> 15), t | 1)
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

/** The hero's bolt geometry as it was written inside HeroLightning before
 *  the shared module, kept verbatim as the reference the hero must match. */
function heroReference(
  ox: number,
  oy: number,
  angle: number,
  len: number,
  random: () => number,
): { segments: BoltSegment[]; maxDist: number } {
  let segments: BoltSegment[] = [
    { ax: ox, ay: oy, bx: ox + Math.cos(angle) * len, by: oy + Math.sin(angle) * len, gen: 0 },
  ]
  let amp = len * 0.16
  for (let pass = 0; pass < 6; pass++) {
    const next: BoltSegment[] = []
    for (const s of segments) {
      const dx = s.bx - s.ax
      const dy = s.by - s.ay
      const nlen = Math.hypot(dx, dy) || 1
      const mx = (s.ax + s.bx) / 2
      const my = (s.ay + s.by) / 2
      const off = (random() - 0.5) * amp * (s.gen === 0 ? 1 : 0.6)
      const jx = mx + (-dy / nlen) * off
      const jy = my + (dx / nlen) * off
      next.push({ ax: s.ax, ay: s.ay, bx: jx, by: jy, gen: s.gen })
      next.push({ ax: jx, ay: jy, bx: s.bx, by: s.by, gen: s.gen })
      const forkChance = s.gen === 0 ? 0.5 : s.gen === 1 ? 0.28 : 0
      if (pass >= 1 && pass <= 3 && random() < forkChance) {
        const branchAngle =
          Math.atan2(dy, dx) + (random() < 0.5 ? -1 : 1) * (0.3 + random() * 0.5)
        const flen = nlen * (0.6 + random() * 0.5)
        next.push({
          ax: jx,
          ay: jy,
          bx: jx + Math.cos(branchAngle) * flen,
          by: jy + Math.sin(branchAngle) * flen,
          gen: s.gen + 1,
        })
      }
    }
    segments = next
    amp *= 0.55
  }
  let maxDist = 1
  for (const s of segments) maxDist = Math.max(maxDist, Math.hypot(s.bx - ox, s.by - oy))
  return { segments, maxDist }
}

describe('buildBoltPath', () => {
  it('draws exactly the bolt the hero drew before it was shared, for the same randoms', () => {
    for (const seed of [1, 7, 42, 2026, 99_999]) {
      const ox = 640
      const oy = 300
      const angle = 2.2
      const len = 900
      const expected = heroReference(ox, oy, angle, len, seeded(seed))
      const actual = buildBoltPath(
        ox,
        oy,
        ox + Math.cos(angle) * len,
        oy + Math.sin(angle) * len,
        { amp: len * 0.16 },
        seeded(seed),
      )
      expect(actual).toEqual(expected)
    }
  })

  it('leaves the random sequence where the hero left it, so its life and growth draws are unchanged', () => {
    const reference = seeded(11)
    heroReference(0, 0, 1, 500, reference)
    const shared = seeded(11)
    buildBoltPath(0, 0, Math.cos(1) * 500, Math.sin(1) * 500, { amp: 80 }, shared)
    expect(shared()).toBe(reference())
  })

  it('is a straight, unforked path of 64 segments with no displacement and no forks', () => {
    const { segments, maxDist } = buildBoltPath(0, 50, 400, 50, { amp: 0, forkChance: 0 }, seeded(3))
    expect(segments).toHaveLength(64)
    expect(segments.every(s => s.gen === 0 && s.ay === 50 && s.by === 50)).toBe(true)
    expect(maxDist).toBe(400)
  })

  it('scales fork length by forkLength', () => {
    const full = buildBoltPath(0, 0, 300, 0, { forkChance: 2 }, seeded(5))
    const half = buildBoltPath(0, 0, 300, 0, { forkChance: 2, forkLength: 0.5 }, seeded(5))
    const forkLengths = (segments: BoltSegment[]) =>
      segments.filter(s => s.gen > 0).map(s => Math.hypot(s.bx - s.ax, s.by - s.ay))
    const fullTotal = forkLengths(full.segments).reduce((a, b) => a + b, 0)
    const halfTotal = forkLengths(half.segments).reduce((a, b) => a + b, 0)
    expect(fullTotal).toBeGreaterThan(0)
    expect(halfTotal).toBeLessThan(fullTotal)
  })
})
