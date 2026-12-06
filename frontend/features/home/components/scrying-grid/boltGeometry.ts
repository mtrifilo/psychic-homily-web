/**
 * Jitter-and-fork lightning geometry, shared by the hero's bolt layer and the
 * wordmark rig: midpoint displacement of a straight path, with branches that
 * veer off in the early passes and are made jagged by the later ones (cf.
 * drilian.com lightning-bolts, tutsplus "shockingly good 2D lightning").
 *
 * No canvas or DOM: geometry only, in whatever units the caller passes.
 * `random` is injectable so a test can fix the shape. The order and number of
 * `random` calls is part of the contract: the hero draws each bolt's life and
 * growth from the same sequence after it, so a change here changes the hero.
 */

export interface BoltSegment {
  ax: number
  ay: number
  bx: number
  by: number
  /** 0 for the main path, 1 for a fork off it, 2 for a fork off a fork. */
  gen: number
}

export interface BoltPath {
  segments: BoltSegment[]
  /** The farthest segment end from the start, so growth can be revealed as a
   *  share of it. At least 1. */
  maxDist: number
}

export interface BoltPathOptions {
  /** First-pass displacement; scaled by 0.55 each pass. Default: 0.16 x the
   *  straight length. */
  amp?: number
  /** Multiplies the fork chance (0.5 off the main path, 0.28 off a fork).
   *  Default 1. */
  forkChance?: number
  /** Multiplies a fork's length (0.6 to 1.1 x its parent segment). Default 1. */
  forkLength?: number
}

const SUBDIVISIONS = 6

export function buildBoltPath(
  ax: number,
  ay: number,
  bx: number,
  by: number,
  options: BoltPathOptions = {},
  random: () => number = Math.random,
): BoltPath {
  const forkChance = options.forkChance ?? 1
  const forkLength = options.forkLength ?? 1
  let amp = options.amp ?? Math.hypot(bx - ax, by - ay) * 0.16
  let segments: BoltSegment[] = [{ ax, ay, bx, by, gen: 0 }]
  for (let pass = 0; pass < SUBDIVISIONS; pass++) {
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
      // Forks only in the early-mid passes, so a branch still gets jagged.
      const chance = (s.gen === 0 ? 0.5 : s.gen === 1 ? 0.28 : 0) * forkChance
      if (pass >= 1 && pass <= 3 && random() < chance) {
        const branchAngle =
          Math.atan2(dy, dx) + (random() < 0.5 ? -1 : 1) * (0.3 + random() * 0.5)
        const flen = nlen * (0.6 + random() * 0.5) * forkLength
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
  for (const s of segments) maxDist = Math.max(maxDist, Math.hypot(s.bx - ax, s.by - ay))
  return { segments, maxDist }
}
