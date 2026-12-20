/**
 * Label selection for the Map of the Scene.
 *
 * The map's labels differ from every other graph surface in three ways, so the
 * rules live here rather than in the shared `graphLabels` module:
 *
 *  1. THE SCORE IS THE SNAPSHOT'S RANK, NOT DEGREE. The nightly build ships a
 *     betweenness ordering (`rank`, 0 = most central), which is what "the hubs
 *     of the whole scene" actually means: degree would promote whoever played
 *     the most shared bills inside one clique.
 *  2. THE MAP HAS ITS OWN NAME SIZES. Labels first at one size, then artists
 *     stepped down by centrality, nothing under 12 px. The shared tool ladder
 *     splits a graph into thirds and ends at 10 px, which suits a 150-node graph
 *     and not a catalog.
 *  3. THE CANDIDATE SET IS CULLED BEFORE it reaches `renderGraphLabels`. That
 *     function culls by exact box overlap against everything already placed,
 *     which is the right rule for the ~150-node surfaces it was written for and
 *     quadratic at map scale. A grid pass first drops the candidates that
 *     cannot win anyway, so the per-frame cost is bounded by the number of
 *     screen cells instead of by the size of the catalog.
 *
 * Every function here is pure and deterministic, so the same snapshot labels
 * the same artists on every mount and in every browser.
 */

import type {
  GraphLabelSpec,
  GraphLabelTierStyle,
} from '@/components/graph/graphLabels'

import type { SceneMapMarkerRadii } from './sceneMapMarkerSize'

/** The node fields name styling needs: structural, so tests need no fixtures. */
export interface SceneMapLabelNode {
  id: number
  kind: 'artist' | 'label'
  rank: number
}

/** Every label's name. Labels are placed before any artist. */
export const SCENE_MAP_LABEL_NAME_STYLE: GraphLabelTierStyle = { fontSize: 13, fontWeight: 600 }

/**
 * Artist name styles by centrality: an artist whose position among the drawn
 * artists, most central first, is below `before` takes `style`. The last step
 * takes everyone left. No step is under the site's 12 px floor.
 */
export const SCENE_MAP_ARTIST_NAME_TIERS: ReadonlyArray<{
  before: number
  style: GraphLabelTierStyle
}> = [
  { before: 12, style: { fontSize: 15, fontWeight: 600 } },
  { before: 200, style: { fontSize: 12, fontWeight: 500 } },
  { before: Number.POSITIVE_INFINITY, style: { fontSize: 12, fontWeight: 400 } },
]

/**
 * Name style per node id. Labels all take `SCENE_MAP_LABEL_NAME_STYLE`; artists
 * are ordered by the snapshot's `rank` (0 = most central, ties by id, so the
 * result does not depend on input order) and step down
 * `SCENE_MAP_ARTIST_NAME_TIERS` by their position in that order.
 *
 * `nodes` is the set the canvas draws, so the cut points count drawn artists.
 */
export function sceneMapNameStyles(
  nodes: readonly SceneMapLabelNode[],
): Map<number, GraphLabelTierStyle> {
  const styles = new Map<number, GraphLabelTierStyle>()
  const artists: SceneMapLabelNode[] = []
  for (const node of nodes) {
    if (node.kind === 'label') styles.set(node.id, SCENE_MAP_LABEL_NAME_STYLE)
    else artists.push(node)
  }
  artists.sort((a, b) => a.rank - b.rank || a.id - b.id)
  let tier = 0
  artists.forEach((artist, position) => {
    while (position >= SCENE_MAP_ARTIST_NAME_TIERS[tier].before) tier += 1
    styles.set(artist.id, SCENE_MAP_ARTIST_NAME_TIERS[tier].style)
  })
  return styles
}

/** A label candidate, in world coordinates, with everything zoom cannot change. */
export interface SceneMapLabelCandidate {
  id: number
  x: number
  y: number
  /**
   * The marker the name hangs below. Its size depends on the zoom, so the
   * offset is resolved per frame from `SceneMapMarkerRadii`.
   */
  marker: keyof SceneMapMarkerRadii
  /** Already truncated. */
  text: string
  /** SCREEN px at the tier: counter-scaled by zoom at draw time. */
  fontSize: number
  fontWeight: 400 | 500 | 600
  /** Higher wins a collision. */
  priority: number
  /**
   * Part of the map's ORIENTATION layer rather than its content: a label hub's
   * name, as against an artist's name. Only `alphaFor` consumers read it; the
   * selection rules themselves are indifferent.
   */
  isDecoration?: boolean
  /**
   * Where this label's node arrives along a growth replay, 0..1. Carried on the
   * candidate rather than looked up per frame: this module's inner loop runs
   * once per node per frame, and a hash lookup there measured ~200us a frame at
   * catalog scale.
   */
  revealAt?: number
}

/** Screen-px grid cell for the cull. Roughly a name plus its breathing room. */
export const LABEL_GRID_CELL_WIDTH = 120
export const LABEL_GRID_CELL_HEIGHT = 34

/**
 * Ceiling on labels drawn in one frame.
 *
 * The grid already bounds labels by SCREEN AREA, so this only bites when a
 * visitor zooms in far enough that most of the catalog has its own cell. It
 * exists because the per-frame cost has to be bounded by the viewport, never
 * by how big the catalog grew, and because the exact-overlap pass in
 * `renderGraphLabels` is quadratic in what it is handed.
 */
export const MAX_SCENE_MAP_LABELS = 400

/** Grid cell key. Numeric, so the hot path allocates no strings. */
function cellKey(x: number, y: number, cellWidth: number, cellHeight: number): number {
  // Bias into non-negative territory, then pack. The bias is far wider than any
  // real coordinate range, so two distinct cells cannot collide onto one key.
  const column = Math.floor(x / cellWidth) + 32768
  const row = Math.floor(y / cellHeight) + 32768
  return column * 65536 + row
}

/** The graph-space rectangle currently on screen. */
export interface WorldBounds {
  minX: number
  minY: number
  maxX: number
  maxY: number
}

function isVisible(
  candidate: SceneMapLabelCandidate,
  bounds: WorldBounds | null,
): boolean {
  if (!Number.isFinite(candidate.x) || !Number.isFinite(candidate.y)) return false
  if (!bounds) return true
  return (
    candidate.x >= bounds.minX &&
    candidate.x <= bounds.maxX &&
    candidate.y >= bounds.minY &&
    candidate.y <= bounds.maxY
  )
}

/**
 * The labels to draw this frame, at this zoom, under this hover.
 *
 * Runs on the per-frame path, so it allocates only for the labels it KEEPS:
 * the pre-sorted candidate list is read, never copied, sorted, or filtered.
 *
 * `candidates` MUST already be in priority order (most important first): the
 * first candidate in a cell wins, so the caller's sort IS the tie-break, and an
 * unsorted input would label arbitrary artists differently on every frame.
 *
 * Three bounds stack, and each catches what the previous one cannot:
 *
 *  - THE VIEWPORT decides what is even eligible. Without it the label budget is
 *    spent by rank across the WHOLE map, so a visitor zoomed into one
 *    neighbourhood would watch the budget go to central artists parked
 *    off-screen while the region under the cursor went unlabelled.
 *  - THE GRID spreads what survives evenly, so a dense community cannot take
 *    every label on screen.
 *  - THE CAP bounds the per-frame cost outright. The exact-overlap pass in
 *    `renderGraphLabels` is quadratic in what it is handed, and at high zoom
 *    the grid's cells get small enough in world terms that most of the catalog
 *    would earn its own.
 *
 * Cells are anchored at the world origin rather than at the viewport, so
 * panning cannot make a label flicker as it crosses a cell boundary.
 */
export function selectSceneMapLabels(
  candidates: readonly SceneMapLabelCandidate[],
  globalScale: number,
  /** This frame's marker sizes in SCREEN px; a name hangs below its marker. */
  markerRadii: SceneMapMarkerRadii,
  focusedIds: ReadonlySet<number> | null,
  bounds: WorldBounds | null,
  /**
   * Opacity for ONE label, 0..1: the single seam a caller uses to fade labels
   * in and out for its own reasons (the growth replay clears the orientation
   * layer while it runs, and fades each artist's name in with its own dot).
   *
   * A callback rather than a pair of parameters and a taxonomy flag, so this
   * module owns only the MECHANISM that is genuinely its own (an alpha at or
   * below the floor means skip the candidate entirely and release its collision
   * cell to a label that is actually visible) and the policy for which labels
   * are furniture stays with the caller that knows. Omitted at rest, where every
   * label is drawn at full strength and the loop calls nothing.
   */
  alphaFor?: (candidate: SceneMapLabelCandidate) => number,
): GraphLabelSpec[] {
  const cellWidth = LABEL_GRID_CELL_WIDTH / globalScale
  const cellHeight = LABEL_GRID_CELL_HEIGHT / globalScale
  const gridEnabled = cellWidth > 0 && cellHeight > 0
  const taken = new Set<number>()
  const specs: GraphLabelSpec[] = []

  let kept = 0
  for (const candidate of candidates) {
    if (kept >= MAX_SCENE_MAP_LABELS) break
    if (focusedIds && !focusedIds.has(candidate.id)) continue
    if (!isVisible(candidate, bounds)) continue
    // Cheapest tests first: this one runs a caller-supplied function, so it is
    // deliberately behind the viewport and focus filters rather than in front of
    // them, and in front of the grid claim, so a label the caller has faded out
    // does not hold a cell against one that is on screen.
    const scale = alphaFor?.(candidate) ?? 1
    if (scale <= LABEL_ALPHA_FLOOR) continue
    if (gridEnabled) {
      const key = cellKey(candidate.x, candidate.y, cellWidth, cellHeight)
      if (taken.has(key)) continue
      taken.add(key)
    }
    kept += 1
    specs.push({
      x: candidate.x,
      // The font, the marker and the gap below it are all screen px, so all
      // three are counter-scaled; the collision boxes stay in graph space.
      y: candidate.y + (markerRadii[candidate.marker] + LABEL_GAP_PX) / globalScale,
      text: candidate.text,
      fontSize: candidate.fontSize / globalScale,
      fontWeight: candidate.fontWeight,
      priority: candidate.priority,
      alpha: scale < 1 ? scale : undefined,
    })
  }
  return specs
}

/**
 * Below this a label is skipped rather than drawn transparent. A sub-percent
 * label still costs a `measureText` and still reserves a collision box against
 * names that ARE visible.
 */
const LABEL_ALPHA_FLOOR = 0.01

/** Gap in screen px between a node's edge and the top of its label. */
const LABEL_GAP_PX = 3
