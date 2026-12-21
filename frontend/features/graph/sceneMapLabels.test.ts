import { describe, expect, it } from 'vitest'

import {
  MAX_SCENE_MAP_LABELS,
  SCENE_MAP_ARTIST_NAME_TIERS,
  SCENE_MAP_LABEL_NAME_STYLE,
  selectSceneMapLabels,
  sceneMapNameStyles,
  type SceneMapLabelCandidate,
  type SceneMapLabelNode,
} from './sceneMapLabels'
import type { SceneMapMarkerRadii } from './sceneMapMarkerSize'

const TOP = { fontSize: 15, fontWeight: 600 }
const MIDDLE = { fontSize: 12, fontWeight: 500 }
const REST = { fontSize: 12, fontWeight: 400 }

function artists(count: number, firstId = 1): SceneMapLabelNode[] {
  return Array.from({ length: count }, (_, i) => ({
    id: firstId + i,
    kind: 'artist' as const,
    rank: i,
  }))
}

describe('sceneMapNameStyles', () => {
  it('names every label at 13 px, weight 600, whatever its rank', () => {
    const styles = sceneMapNameStyles([
      { id: 1, kind: 'label', rank: 0 },
      { id: 2, kind: 'label', rank: 9000 },
      ...artists(3, 10),
    ])

    expect(SCENE_MAP_LABEL_NAME_STYLE).toEqual({ fontSize: 13, fontWeight: 600 })
    expect(styles.get(1)).toEqual(SCENE_MAP_LABEL_NAME_STYLE)
    expect(styles.get(2)).toEqual(SCENE_MAP_LABEL_NAME_STYLE)
  })

  it('steps artists down by centrality: the first 12 at 15/600, up to 200 at 12/500, the rest at 12/400', () => {
    const styles = sceneMapNameStyles(artists(250))

    // Positions 0..11, 12..199, 200..249; ids are position + 1.
    expect(styles.get(1)).toEqual(TOP)
    expect(styles.get(12)).toEqual(TOP)
    expect(styles.get(13)).toEqual(MIDDLE)
    expect(styles.get(200)).toEqual(MIDDLE)
    expect(styles.get(201)).toEqual(REST)
    expect(styles.get(250)).toEqual(REST)
  })

  it('counts artists only, so labels do not use up a tier', () => {
    const labels: SceneMapLabelNode[] = Array.from({ length: 13 }, (_, i) => ({
      id: 1000 + i,
      kind: 'label',
      rank: i,
    }))
    // The artists rank after every label, yet the most central twelve still
    // take the top tier.
    const styles = sceneMapNameStyles([
      ...labels,
      ...artists(13).map(a => ({ ...a, rank: a.rank + 13 })),
    ])

    expect(styles.get(12)).toEqual(TOP)
    expect(styles.get(13)).toEqual(MIDDLE)
  })

  it('ranks by rank (0 = most central), not by input order, breaking ties by id', () => {
    const nodes: SceneMapLabelNode[] = [
      ...artists(11, 100).map(a => ({ ...a, rank: a.rank + 10 })),
      // Two artists share rank 50, after the eleven above: the lower id takes
      // the twelfth top-tier place.
      { id: 7, kind: 'artist', rank: 50 },
      { id: 3, kind: 'artist', rank: 50 },
      // The most central artist, listed last.
      { id: 999, kind: 'artist', rank: 0 },
    ]
    const shuffled = [...nodes].reverse()

    const styles = sceneMapNameStyles(nodes)
    expect(styles.get(999)).toEqual(TOP)
    expect(styles.get(3)).toEqual(MIDDLE)
    expect(styles.get(7)).toEqual(MIDDLE)
    for (const node of nodes) expect(sceneMapNameStyles(shuffled).get(node.id)).toEqual(styles.get(node.id))

    // Without the most central artist, rank 50's lower id moves into the top tier.
    const without = sceneMapNameStyles(nodes.filter(n => n.id !== 999))
    expect(without.get(3)).toEqual(TOP)
    expect(without.get(7)).toEqual(MIDDLE)
  })

  it('never names anything under 12 px', () => {
    for (const tier of SCENE_MAP_ARTIST_NAME_TIERS) expect(tier.style.fontSize).toBeGreaterThanOrEqual(12)
    expect(SCENE_MAP_LABEL_NAME_STYLE.fontSize).toBeGreaterThanOrEqual(12)
    for (const style of sceneMapNameStyles(artists(400)).values()) {
      expect(style.fontSize).toBeGreaterThanOrEqual(12)
    }
  })

  it('returns no styles for an empty map', () => {
    expect(sceneMapNameStyles([]).size).toBe(0)
  })
})

// ── Per-frame label selection ─────────────────────────────────────────────

function candidate(
  overrides: Partial<SceneMapLabelCandidate> & Pick<SceneMapLabelCandidate, 'id'>,
): SceneMapLabelCandidate {
  return {
    x: 0,
    y: 0,
    marker: 'artist',
    text: `Node ${overrides.id}`,
    fontSize: 12,
    fontWeight: 400,
    priority: 0,
    ...overrides,
  }
}

/** A viewport big enough that nothing is culled by it. */
const WIDE_OPEN = { minX: -1e6, minY: -1e6, maxX: 1e6, maxY: 1e6 }

/** Marker sizes in screen px at the opening view. */
const RADII: SceneMapMarkerRadii = { artist: 3, label: 6 }

describe('selectSceneMapLabels', () => {
  it('keeps one label per grid cell, in the caller\'s priority order', () => {
    const specs = selectSceneMapLabels(
      [
        candidate({ id: 1, x: 0, y: 0 }),
        // Same cell as #1 at scale 1 (cells are 120x34 screen px).
        candidate({ id: 2, x: 5, y: 5 }),
        candidate({ id: 3, x: 400, y: 0 }),
      ],
      1,
      RADII,
      null,
      WIDE_OPEN,
    )

    expect(specs.map(spec => spec.text)).toEqual(['Node 1', 'Node 3'])
  })

  it('draws the name only: no second line, no forced label', () => {
    const specs = selectSceneMapLabels(
      [candidate({ id: 1 }), candidate({ id: 2, x: 400, marker: 'label' })],
      1,
      RADII,
      null,
      WIDE_OPEN,
    )

    for (const spec of specs) {
      expect(spec.caption).toBeUndefined()
      expect(spec.force).toBeUndefined()
    }
  })

  it('drops everything outside the viewport', () => {
    const specs = selectSceneMapLabels(
      [candidate({ id: 1, x: 5000, y: 0 })],
      1,
      RADII,
      null,
      { minX: -100, minY: -100, maxX: 100, maxY: 100 },
    )

    expect(specs).toEqual([])
  })

  it('spends the label budget on the viewport, not on the whole map', () => {
    // Off-screen candidates rank ABOVE the on-screen one. Without the viewport
    // bound they would take the budget and the visible artist would go
    // unlabelled: the failure mode the bound exists to prevent.
    const offscreen = Array.from({ length: MAX_SCENE_MAP_LABELS }, (_, i) =>
      candidate({ id: i + 1, x: 100_000 + i * 500, y: 0, priority: 1000 }),
    )
    const specs = selectSceneMapLabels(
      [...offscreen, candidate({ id: 9999, x: 0, y: 0, priority: -1 })],
      1,
      RADII,
      null,
      { minX: -100, minY: -100, maxX: 100, maxY: 100 },
    )

    expect(specs.map(spec => spec.text)).toEqual(['Node 9999'])
  })

  it('caps how many labels one frame can draw', () => {
    const many = Array.from({ length: MAX_SCENE_MAP_LABELS + 50 }, (_, i) =>
      candidate({ id: i + 1, x: i * 500, y: i * 500 }),
    )

    const specs = selectSceneMapLabels(many, 1, RADII, null, WIDE_OPEN)

    expect(specs).toHaveLength(MAX_SCENE_MAP_LABELS)
  })

  it('narrows labels to the focused neighbourhood while one is hovered', () => {
    const specs = selectSceneMapLabels(
      [candidate({ id: 1, x: 0, y: 0 }), candidate({ id: 2, x: 500, y: 500 })],
      1,
      RADII,
      new Set([1]),
      WIDE_OPEN,
    )

    expect(specs.map(spec => spec.text)).toEqual(['Node 1'])
  })

  it('counter-scales the font, the marker and the gap so a name holds its screen size and place', () => {
    const [spec] = selectSceneMapLabels(
      [candidate({ id: 1, y: 100, fontSize: 12 })],
      2,
      { artist: 4, label: 8 },
      null,
      WIDE_OPEN,
    )

    expect(spec.fontSize).toBe(6)
    // (4 px dot radius + 3 px gap) at zoom 2 = 3.5 map units below the centre.
    expect(spec.y).toBeCloseTo(100 + 3.5, 6)
  })

  it('hangs a label\'s name below its square and an artist\'s below its dot', () => {
    const specs = selectSceneMapLabels(
      [
        candidate({ id: 1, x: 0, y: 0, marker: 'artist' }),
        candidate({ id: 2, x: 1000, y: 0, marker: 'label' }),
      ],
      1,
      { artist: 3, label: 6 },
      null,
      WIDE_OPEN,
    )

    expect(specs.find(s => s.text === 'Node 1')!.y).toBeCloseTo(3 + 3, 6)
    expect(specs.find(s => s.text === 'Node 2')!.y).toBeCloseTo(6 + 3, 6)
  })

  it('drops candidates with non-finite coordinates', () => {
    const specs = selectSceneMapLabels(
      [candidate({ id: 1, x: Number.NaN, y: 0 })],
      1,
      RADII,
      null,
      WIDE_OPEN,
    )

    expect(specs).toEqual([])
  })

  it('still selects when the canvas cannot report a viewport', () => {
    const specs = selectSceneMapLabels([candidate({ id: 1 })], 1, RADII, null, null)

    expect(specs.map(spec => spec.text)).toEqual(['Node 1'])
  })
})

// ── The caller-supplied label alpha (the growth replay uses it) ───────────
//
// The module owns one MECHANISM here (an alpha at or below the floor means skip
// the candidate and release its cell) and knows nothing about why a caller
// faded a label. These tests exercise the mechanism, using the replay's own
// policy (furniture vs content) as the worked example.
describe('selectSceneMapLabels with a caller-supplied alpha', () => {
  const nodes = [
    candidate({ id: 1, x: 0, y: 0 }),
    candidate({ id: 2, x: 500, y: 0, marker: 'label', isDecoration: true, text: 'Doom Records' }),
  ]
  /** The replay's rule: furniture takes one alpha, a name takes its own. */
  const replayAlpha = (decoration: number, byId: Map<number, number> = new Map()) =>
    (c: SceneMapLabelCandidate) => (c.isDecoration ? decoration : (byId.get(c.id) ?? 1))

  it('leaves every label alone when no alpha is supplied', () => {
    const specs = selectSceneMapLabels(nodes, 1, RADII, null, WIDE_OPEN)

    expect(specs.map(spec => spec.text)).toEqual(['Node 1', 'Doom Records'])
    for (const spec of specs) expect(spec.alpha).toBeUndefined()
  })

  it('scales a label by what the caller returns', () => {
    const specs = selectSceneMapLabels(nodes, 1, RADII, null, WIDE_OPEN, replayAlpha(0.4))

    expect(specs.find(spec => spec.text === 'Doom Records')!.alpha).toBeCloseTo(0.4, 10)
    // An artist name is content, not furniture: this policy leaves it alone.
    expect(specs.find(spec => spec.text === 'Node 1')!.alpha).toBeUndefined()
  })

  it('drops a label entirely once its alpha reaches the floor', () => {
    const specs = selectSceneMapLabels(nodes, 1, RADII, null, WIDE_OPEN, replayAlpha(0))

    // Not merely transparent: a sub-percent label still costs a text measure
    // and still reserves a collision box against names that ARE on the map.
    expect(specs.map(spec => spec.text)).toEqual(['Node 1'])
  })

  it('fades one name independently of the rest', () => {
    const specs = selectSceneMapLabels(
      nodes,
      1,
      RADII,
      null,
      WIDE_OPEN,
      replayAlpha(0, new Map([[1, 0.3]])),
    )

    expect(specs.find(spec => spec.text === 'Node 1')!.alpha).toBeCloseTo(0.3, 10)
  })

  it('releases a faded label’s grid cell to one that is visible', () => {
    // Both candidates land in the SAME grid cell, so with no alpha the first
    // wins it and the second is culled. Faded to nothing, the cell must go to
    // the one a visitor can actually see.
    const contenders = [
      candidate({ id: 10, x: 0, y: 0, priority: 10, text: 'Not here yet' }),
      candidate({ id: 11, x: 1, y: 1, priority: 5, text: 'Already here' }),
    ]

    expect(selectSceneMapLabels(contenders, 1, RADII, null, WIDE_OPEN).map(s => s.text)).toEqual([
      'Not here yet',
    ])

    const specs = selectSceneMapLabels(contenders, 1, RADII, null, WIDE_OPEN, c =>
      c.id === 10 ? 0 : 1,
    )

    expect(specs.map(spec => spec.text)).toEqual(['Already here'])
  })

  it('reads the reveal position off the candidate, so the hot loop does no lookups', () => {
    const withReveal = [
      candidate({ id: 20, x: 0, y: 0, revealAt: 0.2, text: 'Arrived' }),
      candidate({ id: 21, x: 400, y: 0, revealAt: 0.9, text: 'Not yet' }),
    ]

    const specs = selectSceneMapLabels(withReveal, 1, RADII, null, WIDE_OPEN, c =>
      c.revealAt !== undefined && c.revealAt <= 0.5 ? 1 : 0,
    )

    expect(specs.map(spec => spec.text)).toEqual(['Arrived'])
  })
})
