'use client'

/**
 * ForceGraphView (PSY-365 — extracted from SceneGraphVisualization, PSY-367)
 *
 * Shared cluster-aware force-directed canvas. Renders any "scene-shaped"
 * graph payload — nodes, links, optional clusters — using the same d3-force
 * config, hull rendering, and click/hover behaviour that PSY-367 shipped for
 * the scene graph. The scene-graph and venue-bill-network surfaces both
 * compose this primitive instead of forking a 500-LOC canvas component.
 *
 * Why extract on the second instance, not the third (per Code Complete
 * "rule of three"): the venue surface does NOT compute clusters yet (the
 * scene-graph "primary venue per artist" signal collapses at venue scope),
 * but the layout, hull, isolate-shelf, callback-ref width measurement, and
 * a11y setup are 100% reusable. Forking those into a parallel
 * `VenueBillNetworkVisualization` would mean two copies of every PSY-516,
 * PSY-517, PSY-518, PSY-519 patch going forward — a maintenance trap. The
 * extraction shrinks SceneGraphVisualization to a thin shape adapter and
 * lets VenueBillNetwork ship with no canvas code of its own.
 *
 * Behaviour preserved from SceneGraphVisualization (do not regress):
 *   - cluster-aware d3-force: per-cluster centroid `forceX`/`forceY`,
 *     stronger intra-cluster `forceLink`, weaker between-cluster
 *   - convex hulls behind clusters at zoom ≤ 1.0×, fading to invisible at
 *     zoom ≥ 1.6× (`d3-polygon` polygonHull)
 *   - per-cluster fill from the Okabe-Ito 8-color palette; ungrouped /
 *     "other" nodes get a neutral grey
 *   - isolated nodes pinned to a perimeter shelf so they don't drift
 *   - prefers-reduced-motion pauses the simulation immediately on mount
 *   - canvas gets `role="img"` + a caller-provided `aria-label`
 *   - click handler delegates to caller (scene + venue both navigate to
 *     `/artists/{slug}` — that's the PSY-361 "exit to global graph"
 *     pattern, the caller controls it)
 *   - hover tooltip shows name, location, cluster (when present), and
 *     upcoming show count
 *
 * PSY-1083 — typed-edge grammar + interactive legend:
 *   - links that carry a `type` render with the shared edge grammar
 *     (per-type color, dash pattern, magnitude-scaled width, hover
 *     tooltip — see ./edgeGrammar.ts); untyped links keep the original
 *     monochrome styling, so payloads without types regress nothing
 *   - `showEdgeLegend` opts a surface into the interactive EdgeLegend
 *     overlay (per-type counts + show/hide toggles that filter the
 *     simulation)
 *   - cluster fills resolve from the `--chart-1..8` theme tokens instead
 *     of the hardcoded Okabe-Ito set (PSY-1079 spike: Okabe-Ito yellow is
 *     1.21:1 on the newsprint light bg)
 */

import {
  useCallback,
  useMemo,
  useRef,
  useEffect,
  useLayoutEffect,
  useState,
  type ComponentType,
  type MutableRefObject,
  type ReactNode,
} from 'react'
import dynamic from 'next/dynamic'
import { Loader2 } from 'lucide-react'
import { polygonHull } from 'd3-polygon'
import type { ForceGraphMethods, ForceGraphProps } from 'react-force-graph-2d'
import { useReducedMotion } from '@/lib/hooks/common/useReducedMotion'
import { buildLinkLabel, edgeLineDash, edgeWidth } from './edgeGrammar'
import { escapeHtml } from './escapeHtml'
import { alphaToHex, clusterColor, useGraphPalette, withHexAlpha } from './graphPalette'
import { graphCanvasHeight } from './GraphStateCard'
import {
  drawLabelHubMarker,
  drawPlayableRing,
  drawUpcomingShowDot,
} from './graphMarkers'
import { egoFamilyFill } from './egoPalette'
import {
  graphClusterIdForNode,
  isLabelHubNode,
  LABEL_HUB_HALF_EXTENT,
  LABEL_HUB_SPOKE_EDGE_TYPE,
  labelHubHomeCaption,
  spokeRestLength,
} from './labelHub'
import {
  LABEL_MIN_SCALE,
  degreeMap,
  labelFontSize,
  labelTierStyles,
  type GraphLabelTierStyle,
  paintGraphLabelPointerArea,
  renderGraphLabels,
  truncateLabel,
  type GraphLabelSpec,
} from './graphLabels'
import {
  buildAdjacency,
  endpointId,
  resolveFocusForeground,
  BACKGROUND_ALPHA,
  BACKGROUND_ALPHA_HEX,
} from './graphFocus'
import {
  nodeTooltipPlacement,
  tooltipPlacementStyle,
  type TooltipPlacement,
} from './nodeTooltip'
import { EdgeLegend } from './EdgeLegend'
import { ConnectionPanel } from './ConnectionPanel'
import {
  aggregatePairConnections,
  useConnectionInspect,
} from './useConnectionInspect'
import {
  mergeProvenanceEntities,
  useConnectionProvenance,
} from './useConnectionProvenance'
import {
  drawIsolateShelfBand,
  drawIsolateShelfCaption,
  isolateShelfGeometry,
} from './isolateShelf'

// ──────────────────────────────────────────────
// Public types — the generic graph payload shape
// ──────────────────────────────────────────────

/**
 * Cluster definition. Fills come from the `--chart-1..8` theme tokens
 * indexed by `colorIndex` (0..7); -1 = "other" / ungrouped (rendered in
 * neutral grey). Callers that don't compute clusters can omit the array
 * entirely.
 */
export interface GraphCluster {
  /** Stable cluster id; matches GraphNode.cluster_id. */
  id: string
  /** Human-readable label rendered in legends/tooltips. */
  label: string
  /** Number of nodes in this cluster — used for legend display. */
  size: number
  /** 0..7 = `--chart-{n+1}` token index; -1 = "other" (neutral grey). */
  color_index: number
}

/**
 * Generic graph node. Required fields are the minimum needed to render a
 * label, route to the entity, and apply cluster/isolate styling. Extra
 * fields (e.g. tooltip metadata) flow through `tooltipExtras` so callers
 * can surface their own signals without expanding the shared interface.
 */
export interface GraphNode {
  id: number
  name: string
  slug: string
  city?: string
  state?: string
  upcoming_show_count: number
  /** Matches GraphCluster.id. "other" or empty string when ungrouped. */
  cluster_id?: string
  /** True when the node has zero in-scope edges (post any filter). */
  is_isolate?: boolean
  /** True when selecting this node opens a playable embed — drives the canvas
   * playable-marker ring (PSY-1379). Mirrors the backend SceneGraphNode flag. */
  has_playable_audio?: boolean
  /**
   * Node kind for mixed-type payloads. Absent or "artist" renders the artist
   * circle; LABEL_HUB_ENTITY_TYPE renders the label hub marker (PSY-1530).
   * Mirrors the backend `entity_type` discriminator.
   */
  entity_type?: string
  /**
   * Country for a label hub's home caption, used when city/state are unknown
   * (some labels are only known at country granularity).
   */
  country?: string
}

/**
 * Generic graph link. `type` is the PSY-362 edge-type grammar (shared_bills,
 * shared_label, etc.). `is_cross_cluster` lets the simulation pick a weaker
 * link strength for ties that span cluster boundaries. Score and detail are
 * carried through unchanged for the future tooltip enhancement.
 */
export interface GraphLink {
  source_id: number
  target_id: number
  type: string
  score?: number
  /** Community vote counts (artist-endpoint payloads carry these; the
   * 'similar' tooltip surfaces them when present). */
  votes_up?: number
  votes_down?: number
  detail?: Record<string, unknown> | unknown
  is_cross_cluster?: boolean
}

// ──────────────────────────────────────────────
// Force-layout constants — tuned per PSY-368 spike §3
// ──────────────────────────────────────────────
const FORCE_X_STRENGTH = 0.15
const FORCE_Y_STRENGTH = 0.15
// PSY-1380: gentle pull-to-origin used ONLY when a graph has no cluster
// centroids and no isolates (InlineGraph), where nothing else anchors position.
const RECENTER_STRENGTH = 0.05
const LINK_STRENGTH_INTRA = 0.7
const LINK_STRENGTH_CROSS = 0.1
/** d3-force's own default link distance, kept explicit for non-spoke links. */
const DEFAULT_LINK_DISTANCE = 30
const CHARGE_STRENGTH = -120
const NODE_RADIUS = 8
const ISOLATE_RADIUS = 5

// The playable-audio ring + upcoming-show dot are the shared
// marker set — colors, geometry, and draw calls single-sourced in
// ./graphMarkers so this surface and the ego graph cannot drift.

// zoomToFit pads the NODE bbox — labels aren't measured, so shelf-END labels
// can clip at the canvas edge. Deliberately small: a pad wide enough for the
// labels (~64px) drops the fitted zoom below the label gate (PSY-1209) on
// typical overlay layouts, hiding EVERY label — clipped edge labels beat none
// (PSY-1321; both measured on the seeded Phoenix fixture against the original
// 1.0 gate; the shared LABEL_MIN_SCALE of 0.7 (PSY-1445) loosens that pressure
// but the padding stays as measured).
const ZOOM_FIT_PADDING_PX = 40

// A label roster's spokes take the whole map's faint backbone-line
// treatment: the muted foreground at these alphas, at this width. The values
// match SceneMapCanvas's EDGE_ALPHA_HEX, FOCUSED_EDGE_ALPHA_HEX,
// DIMMED_EDGE_ALPHA_HEX and LINK_WIDTH_PX; a change to one belongs in both.
const ROSTER_SPOKE_REST_ALPHA_HEX = '2e'
const ROSTER_SPOKE_FOCUSED_ALPHA_HEX = 'cc'
const ROSTER_SPOKE_DIMMED_ALPHA_HEX = alphaToHex(BACKGROUND_ALPHA / 2)
const ROSTER_SPOKE_WIDTH = 1
const NO_LINE_DASH: number[] = []

// A colour-only cluster set lays out with no centroids at all.
const NO_CENTROIDS = new Map<string, { x: number; y: number }>()

const HULL_FADE_START = 1.0
const HULL_FADE_END = 1.6
const HULL_FILL_ALPHA_MAX = 0.12

// Exported so callers that mirror the node cull (e.g. a wrapper deciding
// whether a selected node is still on canvas) can't drift from it.
export const OTHER_CLUSTER_ID = 'other'

// PSY-1442/PSY-1447: EVERY surface pre-settles the simulation SYNCHRONOUSLY
// via react-force-graph's warmupTicks so the first painted frame is already
// final — no visible settle animation, no camera motion afterward. 200 ticks
// is the budget the retired animated cooldown used, so layouts settle to the
// same quality the old animated path reached. The synchronous cost stays
// inside the locked decision's ~100ms main-thread budget because the graph
// queries are node-capped at the source: scene caps at 75, station at 75
// (max 150), festival at 150, venue_bill_network got its 150-node ceiling
// in PSY-1461 (venueBillMaxNodes in
// backend/internal/services/catalog/venue_bill_network.go), and the
// collection graph — the last uncapped surface — got its 150-node ceiling
// in PSY-1475 (collectionGraphMaxNodes in
// backend/internal/services/community/collection.go), so no graph payload
// on this warmup path exceeds 150 nodes anymore. Link counts
// are nowhere hard-capped (bounded only by each query's edge threshold
// and the node cap's pair space), but that's fine: the digest cost is
// dominated by NODE count, measured flat across a link-density sweep.
// Measured synchronous digest cost per mount/data-change (PSY-1461 manual
// repro, mocked payloads on the venue surface):
//   -  75 nodes /   85 links (scene scale):              ~37-44ms
//   - 150 nodes /  375 links (capped, assumed density):  ~48-98ms
//   - 150 nodes / 750 and 1125 links (density sweep):    ~47-90ms (flat)
//   - 300 nodes /  750 links (uncapped, for reference):  ~116-134ms
// If a surface ships a bigger payload, cap its query the way the existing
// graph endpoints do rather than lowering WARMUP_TICKS — partial warmup
// with cooldownTicks=0 would freeze layouts mid-settle (see the
// enableNodeDrag comment for why cooldown stays 0).
const WARMUP_TICKS = 200

// What the engine sees until the dynamic chunk has mounted — see the
// `engineData` doc-comment for the ordering contract.
// Module-level so its identity is stable across renders.
const EMPTY_ENGINE_DATA = {
  nodes: [] as RenderNode[],
  links: [] as RenderLink[],
}

// A stable empty-clusters reference for the `clusters` default param. An omitted
// (or inline `[]`) prop would otherwise hand a fresh array each render, giving the
// `centroids` useMemo — and the reheat + tooltip-dismiss effects keyed on it — a new
// identity every render, so a stray re-render mid-hover would needlessly reheat the
// sim and dismiss an open tooltip (PSY-1217 review).
const EMPTY_CLUSTERS: GraphCluster[] = []
const EMPTY_NODE_LABEL_STYLES = new Map<number, GraphNodeLabelStyle>()
const EMPTY_NODE_OVERLAYS = new Map<number, ReactNode>()

// ──────────────────────────────────────────────
// Skeleton + dynamic-import boilerplate
// ──────────────────────────────────────────────
function GraphSkeleton() {
  return (
    <div
      className="flex items-center justify-center bg-muted/20 rounded-lg border border-border/50"
      style={{ height: 500 }}
    >
      <div className="flex flex-col items-center gap-2 text-muted-foreground">
        <Loader2 className="h-6 w-6 animate-spin" />
        <span className="text-sm">Loading graph...</span>
      </div>
    </div>
  )
}

// `next/dynamic` strips the upstream component's generic parameters (see
// react-force-graph-2d's `FCwithRef = <NodeType, LinkType>(...)`), so under
// `strictFunctionTypes` the callback props default to the library's loose
// `NodeObject<{}>` / `LinkObject<{}>` and our richer RenderNode/RenderLink
// signatures fail variance checks. Pin the generics with an as-unknown-as
// cast — runtime behaviour is unchanged.
const ForceGraph2D = dynamic(() => import('react-force-graph-2d'), {
  ssr: false,
  loading: () => <GraphSkeleton />,
}) as unknown as ComponentType<
  ForceGraphProps<RenderNode, RenderLink> & {
    ref?: MutableRefObject<
      ForceGraphMethods<RenderNode, RenderLink> | undefined
    >
  }
>

// computeCentroids arranges visible cluster centroids on a circle around
// origin; radius scales with the smaller viewport dimension so clusters
// stay inside the visible area regardless of aspect ratio.
function computeCentroids(
  clusterIDs: string[],
  containerWidth: number,
  graphHeight: number
): Map<string, { x: number; y: number }> {
  const out = new Map<string, { x: number; y: number }>()
  if (clusterIDs.length === 0) return out
  const radius = Math.min(containerWidth, graphHeight) * 0.32
  const stepRad = (Math.PI * 2) / clusterIDs.length
  clusterIDs.forEach((id, i) => {
    const angle = i * stepRad - Math.PI / 2 // start at top
    out.set(id, {
      x: Math.cos(angle) * radius,
      y: Math.sin(angle) * radius,
    })
  })
  return out
}

// ──────────────────────────────────────────────
// Internal render shapes (post-filter, with d3-force runtime fields)
// ──────────────────────────────────────────────

interface RenderNode extends GraphNode {
  cluster_id: string // normalized — always populated
  is_isolate: boolean // normalized — always populated
  // d3-force runtime fields
  x?: number
  y?: number
  fx?: number | null
  fy?: number | null
}

interface RenderLink {
  source: number | RenderNode
  target: number | RenderNode
  type: string
  is_cross_cluster: boolean
  // Carried through for the typed-edge grammar: magnitude-scaled width
  // (edgeWidth) and the hover tooltip (buildLinkLabel).
  score?: number
  votes_up?: number
  votes_down?: number
  detail?: Record<string, unknown>
}

// The library's hover tip on every node is its name. The library writes this
// string into the page as HTML, so the name is escaped here.
const escapedNameTip = (node: RenderNode) => escapeHtml(node.name)

// ──────────────────────────────────────────────
// Public component
// ──────────────────────────────────────────────

export interface ForceGraphViewProps {
  /** Graph nodes. The component normalizes `cluster_id` to "other" when missing. */
  nodes: GraphNode[]
  /** Graph links. `is_cross_cluster` defaults to false when omitted. */
  links: GraphLink[]
  /** Optional cluster definitions; pass an empty array to disable hulls + cluster forces. */
  clusters?: GraphCluster[]
  /** Container width measured by the parent — drives canvas width + isolate-shelf bounds. */
  containerWidth: number
  /** Optional explicit canvas height; defaults to 400px (<768) / 560px otherwise. */
  height?: number
  /**
   * Cluster IDs the parent has hidden via the legend. Hidden clusters'
   * nodes + edges are filtered out before layout.
   */
  hiddenClusterIDs?: Set<string>
  /** aria-label for the canvas (PSY-369). */
  ariaLabel: string
  /** Click handler — receives the underlying GraphNode the user clicked. */
  onNodeClick: (node: GraphNode) => void
  /**
   * PSY-1083: render the interactive edge legend (per-type swatch, count,
   * and show/hide toggle) over the canvas. Off by default so existing
   * consumers opt in deliberately.
   */
  showEdgeLegend?: boolean
  /**
   * PSY-1334: click-to-inspect connection panel — clicking a typed edge
   * opens a card listing every connection between that artist pair (the
   * touch-capable, linkable counterpart to the hover tooltip). Off by
   * default, same opt-in convention as showEdgeLegend.
   */
  showConnectionPanel?: boolean
  /**
   * Notifies the consumer that an edge click just opened the connection
   * inspector. Callers that float their own node panel over the canvas
   * close it here — the mirror of the existing symmetry where a node click
   * closes the connection inspector — so two panels never stack.
   */
  onConnectionInspectOpen?: () => void
  /**
   * PSY-1344: embed mode for perf-budgeted landing surfaces (homepage
   * graph section). Disables wheel-zoom and drag-pan so the canvas never
   * captures page scroll or invites tool-level interaction; click/hover
   * select still work. It also bypasses the zoom gate on labels and
   * skips the cancel-fit gesture listeners (no gesture can own a locked
   * viewport). Off by default — full surfaces keep the tool feel.
   * (Node drag is retired on EVERY surface — PSY-1452 locked grammar
   * decision — so it is not part of this mode; see enableNodeDrag.)
   * (The pre-settle itself — warmupTicks, zero cooldown, instant one-shot
   * zoomToFit — shipped here for static in PSY-1442 and was generalized to
   * EVERY surface in PSY-1447; it is no longer mode-specific.)
   */
  staticViewport?: boolean
  /** Optional per-node typography for curated map surfaces. Wins over
   * `labelTiers` per node — a curated map's editorial ranking is the point. */
  nodeLabelStyles?: ReadonlyMap<number, GraphNodeLabelStyle>
  /**
   * Degree-tiered label typography (locked design spec): pass a ladder
   * (e.g. `SECTION_LABEL_TIERS` from graphLabels) to size labels by tercile
   * of degree over the RENDERED node set (post cluster/edge-type filtering),
   * so hubs read before leaves at rest. Ladder sizes are screen px — the
   * label pass counter-scales them by zoom. Omit for the legacy flat
   * `labelFontSize` clamp. Collision priority, hover force-label, and the
   * zoom gate are unaffected. Only the Section-class surfaces the spec names
   * (scene, station, venue bill network) opt in; other consumers (explore
   * inline graph, collection graph) deliberately keep the flat clamp until
   * the spec classifies them.
   */
  labelTiers?: readonly GraphLabelTierStyle[]
  /** Always draw every node label, even when labels overlap (curated ≤20-node maps). */
  forceNodeLabels?: boolean
  /**
   * DOM overlays anchored to settled node positions. The graph primitive owns
   * canvas→screen coordinate conversion; callers own overlay content/styling.
   */
  nodeOverlays?: ReadonlyMap<number, ReactNode>
  /** Above by default; outward keeps paired headline chips from colliding. */
  nodeOverlayPlacement?: 'above' | 'outward'
  /** Outward anchor inset, including the caller's bounded overlay width + gap. */
  nodeOverlayOutwardClearance?: number
  /**
   * Render keyboard-accessible controls that invoke the same callback as a
   * canvas node click. The compact control tray reveals itself on keyboard
   * focus; richer expandable graphs provide their own accessible tree.
   */
  showAccessibleNodeControls?: boolean
  /**
   * PSY-1345: notified on canvas background clicks (in addition to the
   * internal connection-panel dismissal) so consumers can close their own
   * floating overlays (e.g. the artist context panel) on click-away.
   */
  onBackgroundClick?: () => void
  /**
   * PSY-1478 (locked grammar amendment): pin the neighborhood focus-dim to
   * this node while its panel is open. While set, the node + its 1-hop
   * neighborhood hold the same focus treatment hover applies, kept after
   * mouse-out until the caller clears it on deselection. Hover PREVIEWS over
   * the pin: hovering another node temporarily shifts the focus, and on
   * hover-out it reverts to the pinned node — never to undimmed while a
   * selection exists. Panel-bearing callers pass their
   * `useArtistPanelSelection` selection id (`selectedNode?.id ?? null`).
   */
  focusNodeId?: number | null
  /**
   * Label the isolate shelf as a group (locked grammar decision 4): faint
   * containment band + hairline behind the pinned shelf row, plus a
   * "+{N} not yet connected artists" caption drawn in the label pass. N is
   * the CURRENTLY RENDERED isolate count (post cluster filtering), not the
   * raw payload count. Off by default — Section surfaces (scene, station)
   * opt in; the homepage teaser excludes isolates from its payload and the
   * ego graph has none, so neither is affected either way.
   *
   * Isolate names go hover-only on labeled-shelf surfaces (the caption names
   * the group), EXCEPT under `forceNodeLabels`, which wins — its "every
   * label always" curated-map contract must hold on static surfaces where
   * hover cannot recover a suppressed name.
   */
  showIsolateShelfLabel?: boolean
  /**
   * The presentation of a label's own graph, off by default. Clusters only
   * colour their nodes: no pull toward a centroid ring and no hulls, so the
   * label hub stays in the middle of its roster (the recenter pull holds it
   * there, which needs a payload with no isolates). The hub's spokes draw as
   * faint grey lines with no hover tip. Every other link is unchanged.
   */
  labelRosterStyle?: boolean
}

export interface GraphNodeLabelStyle {
  fontSize: number
  fontWeight: 400 | 500 | 600 | 700
}

interface NodeOverlayPosition {
  id: number
  x: number
  y: number
}

export function ForceGraphView({
  nodes,
  links,
  clusters = EMPTY_CLUSTERS,
  containerWidth,
  height,
  hiddenClusterIDs,
  ariaLabel,
  onNodeClick,
  showEdgeLegend = false,
  showConnectionPanel = false,
  onConnectionInspectOpen,
  staticViewport = false,
  nodeLabelStyles = EMPTY_NODE_LABEL_STYLES,
  labelTiers,
  forceNodeLabels = false,
  nodeOverlays = EMPTY_NODE_OVERLAYS,
  nodeOverlayPlacement = 'above',
  nodeOverlayOutwardClearance = 0,
  showAccessibleNodeControls = false,
  onBackgroundClick,
  focusNodeId = null,
  showIsolateShelfLabel = false,
  labelRosterStyle = false,
}: ForceGraphViewProps) {
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  const graphRef = useRef<any>(null)
  const containerRef = useRef<HTMLDivElement>(null)
  const reducedMotion = useReducedMotion()
  const palette = useGraphPalette()
  const [hoveredNode, setHoveredNode] = useState<RenderNode | null>(null)
  // Edge types the user has hidden via the legend toggles (PSY-1083).
  // Purely presentational, so the component owns it — parents opt in via
  // `showEdgeLegend` without threading filter state.
  const [hiddenEdgeTypes, setHiddenEdgeTypes] = useState<ReadonlySet<string>>(
    () => new Set<string>()
  )
  // PSY-1334: soloed edge type (legend "only" affordance). Solo WINS over the
  // hidden set while active; the hidden set is never mutated by soloing, so
  // leaving solo restores exactly the hide state the user had before.
  const [soloEdgeType, setSoloEdgeType] = useState<string | null>(null)
  // PSY-1334: which artist pair the ConnectionPanel is inspecting.
  const connectionInspect = useConnectionInspect()
  // Tooltip anchor in CONTAINER coords (the tooltip is position:absolute within
  // the relative container). Set from the hovered node's screen position in
  // handleNodeHover via the shared nodeTooltipPlacement helper; flipX/flipY steer
  // it toward the container interior near the right/bottom edges (PSY-1217).
  const [tooltipPos, setTooltipPos] = useState<TooltipPlacement>({
    x: 0,
    y: 0,
    flipX: false,
    flipY: false,
  })
  // "Dynamic chunk has mounted" signal — set by the a11y effect below when
  // the canvas appears. Declared up here because the force-config effect
  // depends on it (see its comment); the a11y effect owns setting it.
  const [canvasReady, setCanvasReady] = useState(false)
  const [nodeOverlayPositions, setNodeOverlayPositions] = useState<
    NodeOverlayPosition[]
  >([])
  const nodeOverlaySyncNeededRef = useRef(true)

  useEffect(() => {
    if (nodeOverlays.size === 0) {
      setNodeOverlayPositions(current => (current.length === 0 ? current : []))
    }
  }, [nodeOverlays])

  const graphHeight = height ?? graphCanvasHeight(containerWidth)

  const clustersByID = useMemo(() => {
    const map = new Map<string, GraphCluster>()
    for (const c of clusters) map.set(c.id, c)
    return map
  }, [clusters])

  // Filter out hidden clusters' nodes + any edges that touch them. Normalize
  // cluster_id and is_isolate so the rest of the component never has to
  // special-case the underspecified payload from venue-shape callers.
  //
  // PSY-1083: the same pass also (a) counts links per edge type for the
  // legend — AFTER the cluster filter (so counts match what's displayable)
  // but BEFORE the edge-type filter (so a hidden type still shows the count
  // you'd get back by re-enabling it) — and (b) drops links of hidden edge
  // types from the simulation. Nodes are NOT dropped when their last edge
  // hides: scope membership is node-level information, edge toggles are
  // edge-level. (The artist graph differs deliberately — it prunes
  // unconnected satellites because its nodes only exist as endpoints.)
  const renderData = useMemo(() => {
    const nodeKept = new Set<number>()
    const renderNodes: RenderNode[] = []
    for (const n of nodes) {
      // Label hubs resolve to NO cluster — rationale in graphClusterIdForNode.
      const clusterID = graphClusterIdForNode(n, OTHER_CLUSTER_ID)
      if (clusterID && hiddenClusterIDs && hiddenClusterIDs.has(clusterID))
        continue
      nodeKept.add(n.id)
      renderNodes.push({
        ...n,
        cluster_id: clusterID,
        is_isolate: n.is_isolate ?? false,
      })
    }
    const renderLinks: RenderLink[] = []
    const edgeTypeCounts = new Map<string, number>()
    for (const l of links) {
      if (!nodeKept.has(l.source_id) || !nodeKept.has(l.target_id)) continue
      if (l.type) {
        edgeTypeCounts.set(l.type, (edgeTypeCounts.get(l.type) ?? 0) + 1)
        // Solo wins over hidden (PSY-1334): while a type is soloed, only it
        // renders; the hidden set stays intact underneath for when solo ends.
        if (
          soloEdgeType ? l.type !== soloEdgeType : hiddenEdgeTypes.has(l.type)
        )
          continue
      }
      renderLinks.push({
        source: l.source_id,
        target: l.target_id,
        type: l.type,
        is_cross_cluster: l.is_cross_cluster ?? false,
        score: l.score,
        votes_up: l.votes_up,
        votes_down: l.votes_down,
        // `detail` is typed loosely at the payload boundary; the tooltip
        // builder defends against non-object shapes field-by-field.
        detail: l.detail as Record<string, unknown> | undefined,
      })
    }
    // A hub is a PROJECTION of its spokes, not a scope member like an artist:
    // the backend omits it entirely when the label edge type is filtered out
    // server-side, and the same must hold for client-side filtering. Without
    // this, hiding/soloing an edge type (or hiding the clusters its whole
    // roster sits in) leaves a big always-labeled square anchoring nothing —
    // with no link force, no centroid (its cluster is ''), no isolate shelf,
    // and no center force — so charge alone flings it off and inflates the
    // fitted bbox. "Nodes are NOT dropped when their last edge hides" was
    // written for artists, whose membership is node-level information.
    const spokeCounts = new Map<number, number>()
    for (const link of renderLinks) {
      if (link.type !== LABEL_HUB_SPOKE_EDGE_TYPE) continue
      const s = typeof link.source === 'object' ? link.source.id : link.source
      const t = typeof link.target === 'object' ? link.target.id : link.target
      spokeCounts.set(s, (spokeCounts.get(s) ?? 0) + 1)
      spokeCounts.set(t, (spokeCounts.get(t) ?? 0) + 1)
    }
    const visibleNodes = renderNodes.filter(
      node => !isLabelHubNode(node) || (spokeCounts.get(node.id) ?? 0) > 0
    )
    const visibleIds = new Set(visibleNodes.map(node => node.id))
    const visibleLinks = renderLinks.filter(link => {
      const s = typeof link.source === 'object' ? link.source.id : link.source
      const t = typeof link.target === 'object' ? link.target.id : link.target
      return visibleIds.has(s) && visibleIds.has(t)
    })

    return { nodes: visibleNodes, links: visibleLinks, edgeTypeCounts }
  }, [nodes, links, hiddenClusterIDs, hiddenEdgeTypes, soloEdgeType])

  // Cluster centroids steer non-isolate nodes via forceX/forceY; the isolate
  // shelf parks artists with no edges along the bottom margin.
  const centroids = useMemo(() => {
    if (labelRosterStyle) return NO_CENTROIDS
    const visibleClusterIDs = clusters
      .filter(c => !hiddenClusterIDs || !hiddenClusterIDs.has(c.id))
      .map(c => c.id)
    return computeCentroids(visibleClusterIDs, containerWidth, graphHeight)
  }, [clusters, hiddenClusterIDs, containerWidth, graphHeight, labelRosterStyle])

  // Labeled isolate shelf (PSY-1454): geometry shared with the pinning effect
  // below, and the caption's {N} — the isolates ACTUALLY rendered after the
  // cluster filter, not the raw payload count. (Edge-type toggles never drop
  // nodes, and an isolate has no edges to toggle, so the cluster filter is
  // the only thing that changes this count.)
  const shelfGeometry = useMemo(
    () => isolateShelfGeometry(containerWidth, graphHeight),
    [containerWidth, graphHeight]
  )
  const renderedIsolateCount = useMemo(
    () => renderData.nodes.reduce((n, node) => n + (node.is_isolate ? 1 : 0), 0),
    [renderData]
  )

  // ForceGraphView explicitly reheats the simulation (d3ReheatSimulation in the
  // effect below) whenever the data, edge-type/cluster filter, or viewport changes
  // — which pans the nodes and would strand an already-open tooltip at its now-stale
  // screen position over empty canvas or an unrelated node. Dismiss it on those same
  // changes (same deps as the reheat effect, minus its canvasReady mount signal — no
  // tooltip can be open before the canvas exists) so it re-anchors on the next hover.
  // This is the counterpart to ArtistGraph's reset-on-recenter — both dismiss when the
  // layout shifts under an open tooltip, but each keys on its OWN surface's layout
  // signal (ForceGraphView's in-canvas EdgeLegend + viewport here; ArtistGraph's
  // click-to-recenter there), so the triggers are deliberately NOT identical. Surfaced
  // by the PSY-1217 code-review.
  useEffect(() => {
    setHoveredNode(null)
  }, [renderData, centroids, containerWidth, graphHeight])

  // PSY-1442/PSY-1447: the pre-settle needs the forces below configured
  // BEFORE the library runs its synchronous warmupTicks, and warmup runs in
  // a 1ms-debounced digest scheduled the moment the graphData prop lands
  // (react-kapsule propagates changed props during RENDER, so the timer can
  // beat a passive useEffect). Two mechanisms make the ordering
  // deterministic instead of a scheduler race:
  //   1. `canvasReady` — the payload is held back from the engine until the
  //      dynamic chunk has mounted (see `engineData`), so the first
  //      real-data digest is scheduled by the SAME render whose commit runs
  //      this effect;
  //   2. useLayoutEffect — flushes synchronously inside that commit, before
  //      paint and therefore before any timer, so the forces (and isolate
  //      fx/fy pins) are always in place when warmup ticks.

  // Configure cluster-aware d3 forces. Re-runs whenever the graph data, the
  // viewport, or the visible cluster set changes — d3-force-3d's API allows
  // swapping individual forces in place via `d3Force(name, force)`.
  useLayoutEffect(() => {
    const fg = graphRef.current
    if (!fg) return
    // Skip runs before the chunk mounts — the engine holds the empty
    // payload until then (engineData), so there is nothing to configure,
    // and the canvasReady flip re-runs this effect in the same commit that
    // hands the engine its real payload.
    if (!canvasReady) return

    // Pin isolates to a shelf along the bottom of the canvas. `shelfGeometry`
    // is the single source shared with the labeled-shelf band/caption draws
    // (isolateShelf) so the group treatment can never drift from where the
    // dots pin.
    const isolates = renderData.nodes.filter(n => n.is_isolate)
    const shelf = shelfGeometry
    const stride =
      isolates.length > 1
        ? (shelf.endX - shelf.startX) / (isolates.length - 1)
        : 0
    // d3-force-3d steers the layout by mutating the node datums in place:
    // `fx`/`fy` pin/unpin coordinates, `x`/`y` are the live positions it reads
    // and writes each tick. The graph holds these exact object instances, so we
    // must mutate them here rather than produce new objects — cloning would
    // detach our edits from the running simulation. `renderData` is a useMemo
    // result, which the immutability rule treats as frozen; this mutation is
    // the documented d3 contract, not an accidental write (RenderNode's `x/y/
    // fx/fy` are explicitly typed as runtime fields). Suppressed for this span
    // — note the analyzer's reach shifts with unrelated edits to this
    // component (it stopped flagging these lines mid-PSY-1321, then resumed),
    // so if the directive ever reports as unused, prefer leaving it in place.
    /* eslint-disable react-hooks/immutability */
    isolates.forEach((node, i) => {
      // A lone isolate centers on the shelf — pinned at startX it would sit
      // in the far-left corner of the labeled band (PSY-1454), visually
      // framing an empty group.
      node.fx =
        isolates.length === 1
          ? (shelf.startX + shelf.endX) / 2
          : shelf.startX + stride * i
      node.fy = shelf.y
    })
    for (const node of renderData.nodes) {
      if (!node.is_isolate) {
        node.fx = null
        node.fy = null
      }
    }
    /* eslint-enable react-hooks/immutability */

    // Cluster centroid forces (only meaningful when at least one centroid exists).
    fg.d3Force('clusterX', (alpha: number) => {
      for (const node of renderData.nodes) {
        if (node.is_isolate || node.x == null) continue
        const c = centroids.get(node.cluster_id)
        if (!c) continue
        node.x += (c.x - node.x) * FORCE_X_STRENGTH * alpha
      }
    })
    fg.d3Force('clusterY', (alpha: number) => {
      for (const node of renderData.nodes) {
        if (node.is_isolate || node.y == null) continue
        const c = centroids.get(node.cluster_id)
        if (!c) continue
        node.y += (c.y - node.y) * FORCE_Y_STRENGTH * alpha
      }
    })

    const hubNodeIds = new Set(
      renderData.nodes.filter(isLabelHubNode).map(node => node.id)
    )
    // Spoke length must scale with the HUB's roster, not with whatever else its
    // artist endpoint happens to be connected to — an artist with many co-bills
    // would otherwise get a much longer spoke than its roster siblings and skew
    // the ring, encoding a magnitude that membership does not have. So count
    // spokes per hub over the RENDERED links (edge-type toggles included).
    const spokeCountByHub = new Map<number, number>()
    for (const link of renderData.links) {
      if (link.type !== LABEL_HUB_SPOKE_EDGE_TYPE) continue
      const hubId = hubNodeIds.has(endpointId(link.source))
        ? endpointId(link.source)
        : endpointId(link.target)
      spokeCountByHub.set(hubId, (spokeCountByHub.get(hubId) ?? 0) + 1)
    }

    const linkForce = fg.d3Force('link')
    if (linkForce && typeof linkForce.strength === 'function') {
      linkForce.strength((link: RenderLink) => {
        return link.is_cross_cluster ? LINK_STRENGTH_CROSS : LINK_STRENGTH_INTRA
      })
    }
    // Label-hub spokes need a longer rest length than d3's ~30px default
    // (PSY-1530): a roster all sitting one default link from its hub packs the
    // ring tight enough that the names collide — the readability problem hubs
    // exist to solve. Scale with roster size, since ring circumference grows
    // with the number of artists on it, and clamp so a 3-artist label stays
    // compact and a 25-artist one stays on screen. Set here, before warmup,
    // because the link force caches distance at initialize (PSY-1275).
    if (linkForce && typeof linkForce.distance === 'function') {
      linkForce.distance((link: RenderLink) => {
        if (link.type !== LABEL_HUB_SPOKE_EDGE_TYPE) return DEFAULT_LINK_DISTANCE
        const hubId = hubNodeIds.has(endpointId(link.source))
          ? endpointId(link.source)
          : endpointId(link.target)
        return spokeRestLength(spokeCountByHub.get(hubId) ?? 0)
      })
    }

    const chargeForce = fg.d3Force('charge')
    if (chargeForce && typeof chargeForce.strength === 'function') {
      chargeForce.strength(CHARGE_STRENGTH)
    }

    // PSY-1380: kill react-force-graph's default forceCenter. It translates the
    // layout so the centroid of ALL nodes sits at (0,0) — but the isolate shelf
    // pins many nodes below center, so to balance the centroid it shoves the few
    // connected nodes FAR up (measured: 12·235 + 4·(-705) = 0), ballooning the
    // bbox vertically until zoomToFit zooms out and the graph reads as empty in
    // mostly-isolate scenes (most scenes are majority-isolate).
    fg.d3Force('center', null)

    // forceCenter was the ONLY absolute-position anchor for a consumer that
    // passes no clusters AND has no isolates (InlineGraph): its clusterX/clusterY
    // are no-ops (empty centroids) and the shelf never runs, so without a
    // replacement its layout drifts (link+charge conserve no absolute position).
    // Give exactly that case a gentle per-node pull to origin. Unlike forceCenter
    // it pulls each node toward 0 INDEPENDENTLY rather than balancing the aggregate
    // centroid, so the isolate shelf can't hijack it into the vertical blowup
    // above. Clustered / has-isolate graphs keep their own anchors and skip this.
    // The label-roster style relies on it too: with no centroids and no
    // isolates, this pull is what holds the label hub in the middle.
    const hasAbsoluteAnchor =
      centroids.size > 0 || renderData.nodes.some(n => n.is_isolate)
    fg.d3Force(
      'recenter',
      hasAbsoluteAnchor
        ? null
        : (alpha: number) => {
            for (const node of renderData.nodes) {
              if (node.x == null || node.y == null) continue
              node.x += (0 - node.x) * RECENTER_STRENGTH * alpha
              node.y += (0 - node.y) * RECENTER_STRENGTH * alpha
            }
          }
    )

    fg.d3ReheatSimulation()
  }, [
    renderData,
    centroids,
    containerWidth,
    graphHeight,
    canvasReady,
    shelfGeometry,
  ])

  // a11y: expose the canvas as an image with a descriptive label, mirroring
  // ArtistGraphVisualization (PSY-369). The canvas is created asynchronously
  // by the dynamic-imported force-graph chunk, usually AFTER this effect first
  // runs — a bare querySelector missed it and the label never applied (caught
  // live during PSY-1296 verification). Apply now if present, otherwise watch
  // the container until the canvas appears.
  // canvasReady doubles as the "dynamic chunk has mounted" signal for the
  // force-config and fit effects: graphRef assignment doesn't trigger
  // effects, so without a state flip those effects could run once against a
  // null ref and never retry (adversarial finding — cold-chunk mounts).
  useEffect(() => {
    const container = containerRef.current
    if (!container) return
    const apply = () => {
      const canvas = container.querySelector('canvas')
      if (!canvas) return false
      canvas.setAttribute('role', 'img')
      canvas.setAttribute('aria-label', ariaLabel)
      setCanvasReady(true)
      return true
    }
    if (apply()) return
    const observer = new MutationObserver(() => {
      if (apply()) observer.disconnect()
    })
    observer.observe(container, { childList: true, subtree: true })
    return () => observer.disconnect()
  }, [ariaLabel])

  // PSY-1321: frame the graph once the layout settles — but ONLY when the
  // settled content is out of view. On a fresh mount — the fullscreen-overlay
  // case — the default viewport centers on the coordinate origin while the
  // connected mass settles wherever the centroid ring + charge push it and
  // the isolate shelf pins to the bottom margin, so the initial overlay view
  // could show ONLY the shelf (verified on stage, minneapolis-mn).
  //
  // Contract (each clause pins a code-review finding):
  //   - The shot stays ARMED until there is content + a bbox to frame — an
  //     engine stop over an empty/loading graph must not burn it.
  //   - Content already fully in view → spend the shot WITHOUT fitting, so
  //     inline mounts that frame fine today are byte-identical (and keep
  //     their labels — a full zoomToFit can land below the label gate).
  //   - A canvas pointerdown/wheel means the user owns the viewport for the
  //     REST OF THE MOUNT: dimension changes re-arm the shot only until then.
  //     (Canvas-targeted, so EdgeLegend/tooltip clicks don't cancel.)
  //   - The fit pans the canvas under an open tooltip → dismiss it first.
  const needsFitRef = useRef(true)
  const userOwnsViewportRef = useRef(false)
  useEffect(() => {
    // Mount run redundantly re-arms an already-armed ref; every later run IS
    // a dimension change (any-pixel, deliberately not "material": the in-view
    // spend below absorbs trivial resizes, so a threshold would only add a
    // tuning knob). reducedMotion is a re-arm signal too — flipping it OFF
    // resumes the sim and re-settles the layout somewhere new, so a shot
    // spent on the paused snapshot must not stay spent (adversarial finding).
    if (!userOwnsViewportRef.current) {
      needsFitRef.current = true
    }
  }, [containerWidth, graphHeight, reducedMotion])

  useEffect(() => {
    // PSY-1344: in static-viewport mode the user CANNOT own the viewport
    // (zoom/pan are disabled), so a wheel passing over the canvas
    // mid-page-scroll must not burn the one-shot initial fit — there would
    // be no user gesture left to recover the framing.
    if (staticViewport) return
    const el = containerRef.current
    if (!el) return
    const cancelFit = (e: Event) => {
      if (!(e.target instanceof Element) || !e.target.closest('canvas')) return
      userOwnsViewportRef.current = true
      needsFitRef.current = false
    }
    el.addEventListener('pointerdown', cancelFit)
    el.addEventListener('wheel', cancelFit, { passive: true })
    return () => {
      el.removeEventListener('pointerdown', cancelFit)
      el.removeEventListener('wheel', cancelFit)
    }
  }, [staticViewport])

  // PSY-1447: fits are ALWAYS instant now. The layout pre-settles via
  // warmupTicks, so the initial fit happens before (or within a frame of)
  // the first meaningful paint — a 400ms camera glide there would defeat
  // "first painted frame is final". Re-fits after a dimension change frame
  // an already-settled layout the same way; the animated variant is retired.
  const maybeFitViewport = useCallback(() => {
    if (!needsFitRef.current) return
    const fg = graphRef.current
    if (!fg || renderData.nodes.length === 0) return // stay armed
    // Uninitialized positions don't yield a null bbox — force-graph returns
    // {x:[undefined,undefined],...} (d3 min/max over undefined), which would
    // sail into centerAt(NaN, NaN) and corrupt the d3-zoom transform for the
    // rest of the mount (adversarial finding). Validate numerically.
    const bbox = fg.getGraphBbox?.()
    if (
      !bbox ||
      !Number.isFinite(bbox.x[0]) ||
      !Number.isFinite(bbox.x[1]) ||
      !Number.isFinite(bbox.y[0]) ||
      !Number.isFinite(bbox.y[1])
    ) {
      return // positions not initialized yet — stay armed
    }
    needsFitRef.current = false
    const zoom = fg.zoom()
    const center = fg.centerAt()
    const halfW = containerWidth / zoom / 2
    const halfH = graphHeight / zoom / 2
    // 5% per-side slack: a bbox that pokes marginally past the viewport
    // (edge node half-clipped) still counts as in view — a viewport jump
    // for a few clipped pixels is a worse trade than the clip, and on
    // inline mounts the fit could drop below the 1.0 label gate.
    const slackX = halfW * 0.05
    const slackY = halfH * 0.05
    const inView =
      bbox.x[0] >= center.x - halfW - slackX &&
      bbox.x[1] <= center.x + halfW + slackX &&
      bbox.y[0] >= center.y - halfH - slackY &&
      bbox.y[1] <= center.y + halfH + slackY
    if (inView) return
    // The fit pans/zooms under an open tooltip and onEngineTick re-anchoring
    // has already stopped — dismiss like onZoom does.
    setHoveredNode(null)
    fg.zoomToFit(0, ZOOM_FIT_PADDING_PX)
  }, [renderData, containerWidth, graphHeight])

  // Engine-stop backstop for the mount-time fit below. With zero cooldown,
  // the engine stops on the first rAF frame after each graphData digest —
  // BEFORE that frame paints — so a fit from here still lands pre-paint
  // when the mount-time attempt ran too early (warmup positions arrive in
  // the library's 1ms-debounced digest).
  const handleEngineStop = useCallback(
    () => maybeFitViewport(),
    [maybeFitViewport]
  )

  // Reduced-motion: pause the simulation immediately on mount. A paused
  // engine never reaches onEngineStop, so the fit for that path relies on
  // the mount-time attempt + bounded poll below. The positions it frames
  // are already SETTLED (warmupTicks pre-settles before the loop pauses).
  useEffect(() => {
    if (reducedMotion && graphRef.current) {
      graphRef.current.pauseAnimation()
    }
  }, [reducedMotion])

  // Mount-time instant fit (PSY-1442 for static, PSY-1447 for every
  // surface): the layout pre-settles synchronously via warmupTicks, so the
  // one-shot fit runs as soon as the chunk is up instead of waiting seconds
  // for an animated cooldown to stop. canvasReady is a dep so a cold chunk
  // load (graphRef null on the first run) retries once the dynamic
  // component actually mounts; maybeFitViewport's identity re-runs this on
  // data/dimension changes, covering the re-armed overlay-open path too.
  // If the shot stays armed (warmup runs in the library's 1ms-debounced
  // digest, so positions may not exist yet — the NaN-bbox guard in
  // maybeFitViewport keeps it armed), the engine-stop handler is the
  // backstop — EXCEPT when reduced motion has paused the engine, which
  // never stops. Hence the brief poll; bounded so an empty payload doesn't
  // poll forever (a data change recreates maybeFitViewport and restarts the
  // budget). Budget (20 attempts × 50ms = 1s, below) predates PSY-1447 and
  // was validated only against small static-viewport embeds; PSY-1447
  // widens this poll to every reduced-motion surface, including venue-
  // bill-network payloads (node-capped since PSY-1461 — see the
  // WARMUP_TICKS comment above). The measured capped-worst-case warmup
  // digest (~48-98ms at 150 nodes) leaves >10x headroom under this 1s
  // budget, so the poll comfortably catches the bbox becoming readable at
  // that scale — not independently re-verified with a paused
  // (reduced-motion) engine specifically, only the default animated-loop
  // mount path, since jsdom/CI can't drive real rAF timing for that combo.
  useEffect(() => {
    if (!canvasReady) return
    maybeFitViewport()
    if (!needsFitRef.current) return
    let attempts = 0
    const id = window.setInterval(() => {
      maybeFitViewport()
      if (!needsFitRef.current || ++attempts >= 20) window.clearInterval(id)
    }, 50)
    return () => window.clearInterval(id)
    // reducedMotion is a re-run signal (not read): flipping it re-arms the
    // shot (see the re-arm effect above) and may pause/resume the engine,
    // so the fit attempt must re-run under the new regime.
  }, [maybeFitViewport, canvasReady, reducedMotion])

  // PSY-1235: restart force-graph's rAF render loop on (re-)mount. On a fresh page load
  // react-force-graph starts its own loop, but after a client back-navigation re-mount the
  // loop comes back DEAD (measured 0 fps vs ~158 fps fresh), which freezes the canvas and
  // every interaction it drives — hover, click, pan, zoom — until a full refresh.
  // resumeAnimation restarts it. Gated on !reducedMotion (PSY-1226) so it does NOT defeat the
  // pause above: for those users the static snapshot is intended (the accessible path is the
  // caller's list view) and a paused loop has no interaction to lose anyway. The effect re-runs
  // on every mount, so a re-mounted graph is revived; it also fires if reducedMotion flips off.
  useEffect(() => {
    if (!reducedMotion) {
      graphRef.current?.resumeAnimation()
    }
  }, [reducedMotion])

  const handleNodeClickInternal = useCallback(
    (node: RenderNode) => {
      // Node click closes an open inspect panel (PSY-1334) — the click either
      // navigates away or shifts attention to the node; a stale pair panel
      // would linger over the new context either way.
      connectionInspect.close()
      onNodeClick(node)
    },
    // The hook's return is useMemo'd (identity tracks `pair` only), so this
    // dep is stable across the hover-driven render storms these surfaces
    // see; the React Compiler requires the whole object, not `.close`.
    [onNodeClick, connectionInspect]
  )

  // PSY-1334: edge click opens the ConnectionPanel for that pair. d3-force
  // resolves source/target to node objects in place after mount, so read the
  // ids via endpointId (handles both the bare-id and resolved shapes).
  const handleLinkClick = useCallback(
    (link: RenderLink) => {
      if (!showConnectionPanel || !link.type) return
      // A label-hub spoke has no artist PAIR to explain (PSY-1530): the panel
      // renders both endpoints as /artists/{slug} links and its provenance
      // query asks for an artist-to-artist relationship, so a hub endpoint
      // would link to a 404 and fetch with a label id in an artist slot. The
      // membership is already fully stated by the hub's own panel.
      if (link.type === LABEL_HUB_SPOKE_EDGE_TYPE) return
      connectionInspect.open(endpointId(link.source), endpointId(link.target))
      onConnectionInspectOpen?.()
    },
    [showConnectionPanel, connectionInspect, onConnectionInspectOpen]
  )

  // PSY-1335: lazily fetch the entities behind each connection for the
  // inspected pair. Loading/error leaves the rows text-only (phase-1 copy) —
  // the panel never blanks and the fullscreen overlay's `available` signal is
  // untouched by this query's transients.
  const provenanceQuery = useConnectionProvenance(
    connectionInspect.pair,
    showConnectionPanel
  )

  // Panel data derives from the RAW props, not renderData: the panel lists
  // ALL typed connections between the pair — including types currently
  // hidden/soloed out of the simulation ("why connected" is about the data,
  // not the current filter view). Resolves to null (panel closed) when the
  // pair's nodes leave the payload — a data refresh that drops a node must
  // not strand a panel naming it.
  const connectionPanelData = useMemo(() => {
    const pair = connectionInspect.pair
    if (!showConnectionPanel || !pair) return null
    const source = nodes.find(n => n.id === pair.sourceId)
    const target = nodes.find(n => n.id === pair.targetId)
    if (!source || !target) return null
    const connections = aggregatePairConnections(links, pair)
    if (connections.length === 0) return null
    return {
      source: { name: source.name, slug: source.slug },
      target: { name: target.name, slug: target.slug },
      connections: mergeProvenanceEntities(connections, provenanceQuery.data),
    }
  }, [
    showConnectionPanel,
    connectionInspect.pair,
    nodes,
    links,
    provenanceQuery.data,
  ])

  // Release the selection when it can no longer resolve to panel data —
  // otherwise a payload refresh that drops and later re-adds the pair would
  // resurrect a panel the user never re-requested (self-review finding).
  useEffect(() => {
    if (connectionInspect.pair && !connectionPanelData) {
      connectionInspect.close()
    }
  }, [connectionInspect, connectionPanelData])

  // react-force-graph-2d invokes `onNodeHover` with `(node, previousNode)` and no
  // MouseEvent, so anchor the tooltip on the NODE via the shared
  // nodeTooltipPlacement helper — see its doc-comment for the graph2ScreenCoords +
  // position:absolute rationale (PSY-1217; previously the tooltip was pinned at
  // origin / top-left). Set hoveredNode ONLY when a placement is returned so
  // position and node never desync; a null placement (hover-out, or a node without
  // settled coords) hides the tooltip rather than stranding it at a stale position.
  const handleNodeHover = useCallback((node: RenderNode | null) => {
    const placement = nodeTooltipPlacement(
      graphRef.current,
      containerRef.current,
      node
    )
    if (placement) {
      setTooltipPos(placement)
      setHoveredNode(node)
    } else {
      setHoveredNode(null)
    }
  }, [])

  // PSY-1220: while the d3-force sim is live (onEngineTick), re-anchor the open tooltip to the
  // hovered node's CURRENT position via the shared placement helper. onNodeHover only re-fires
  // when the object UNDER the cursor changes, so a stationary cursor over a drifting node would
  // strand the anchored tooltip over empty canvas. The `hoveredNode` guard makes it a no-op when
  // nothing is hovered; a node that lost its settled coords (filtered out) yields null → dismiss.
  // PSY-1447/PSY-1452: with cooldownTicks=0 and node drag retired, the engine never runs the
  // tick-frame loop — mount/reheat settle is instant via warmupTicks — so in the CURRENT wiring
  // this callback never fires. Kept rather than removed because it's a correct, cheap backstop
  // if a future change ever reheats the sim while a tooltip is open.
  // (ForceGraphView's tooltip is pointer-events-none, so unlike ArtistGraph there's no
  // over-the-tooltip case to guard against re-anchoring out from under.)
  const handleEngineTick = useCallback(() => {
    nodeOverlaySyncNeededRef.current = true
    if (!hoveredNode) return
    const placement = nodeTooltipPlacement(
      graphRef.current,
      containerRef.current,
      hoveredNode
    )
    if (placement) setTooltipPos(placement)
    else setHoveredNode(null)
  }, [hoveredNode])

  // Hover-focus (PSY-1225): when a node is hovered, IT + its 1-hop neighbors (and the
  // links between two foreground nodes) stay foreground; every other node/link/label fades
  // to the background. Ported from ArtistGraph (PSY-1210) via the shared graphFocus helper
  // so the neighborhood math + fade alpha can't drift between the two canvas surfaces.
  // Unlike the artist graph there is NO single center node (no alwaysInclude anchor) —
  // the PSY-1225 "no center" open question, resolved per lean. Since PSY-1478 the focus
  // is hover-OR-selection driven: a pinned selection (focusNodeId) holds the same
  // treatment after mouse-out, and an inspected edge pins its two endpoints.
  //
  // The [renderData] dep on adjacency is load-bearing: the memo captures the freshly-built
  // BARE-id links (renderData maps source/target to numeric ids) before d3-force mutates
  // source/target into resolved objects in place. (buildAdjacency accepts either shape, but
  // only bare ids occur here; the resolved {id} shape only appears later, in the per-frame
  // linkColor lookups, also via endpointId.)
  const adjacency = useMemo(
    () => buildAdjacency(renderData.links),
    [renderData]
  )
  // PSY-1478: the effective focus anchor — hover PREVIEWS over the pinned
  // selection (focusNodeId), so hovering another node temporarily shifts the
  // focus and hover-out reverts to the selected node, never to undimmed while
  // a selection exists. Also the force-labeled node in the label passes below.
  const focusAnchorId = hoveredNode?.id ?? focusNodeId ?? null
  // The hover-over-pin precedence, the stale-anchor fallbacks, and the
  // edge-pair pin all live in the shared resolveFocusForeground
  // (graphFocus.ts) so the pin grammar can't drift between this surface and
  // ArtistGraph. Passing BOTH candidates (not the pre-collapsed
  // focusAnchorId) matters for the interim render where renderData changed
  // but the reset-on-renderData effect above hasn't cleared hoveredNode yet
  // (ArtistGraph resets hover DURING render, so it has no such gap): a stale
  // hover falls back to the pinned selection instead of flashing the graph
  // undimmed.
  // (Reduced-motion note: like hover-focus, a pin change repaints via the
  // continuously-running rAF loop, so under the PSY-1226 pause the pinned
  // dim — like the hover dim and tooltip — stays inert; those users' path is
  // the accessible node list + the panel itself.)
  const focusedIds = useMemo(
    () =>
      resolveFocusForeground(
        adjacency,
        [hoveredNode?.id, focusNodeId],
        connectionInspect.pair,
        id => renderData.nodes.some(n => n.id === id)
      ),
    [adjacency, hoveredNode, focusNodeId, connectionInspect.pair, renderData]
  )

  // Per-cluster fill from the theme `--chart` tokens with 70% alpha so
  // cross-cluster edges drawn on top remain visible.
  const nodeCanvasObject = useCallback(
    (node: RenderNode, ctx: CanvasRenderingContext2D) => {
      const x = node.x ?? 0
      const y = node.y ?? 0
      const isHub = isLabelHubNode(node)
      const cluster = clustersByID.get(node.cluster_id)
      // A hub has no cluster, so it takes the label family's own chart token
      // (the locked ego mapping) instead of a cluster hue.
      const fill = isHub
        ? egoFamilyFill(palette, 'label')
        : clusterColor(palette, cluster?.color_index ?? -1)
      const radius = isHub
        ? LABEL_HUB_HALF_EXTENT
        : node.is_isolate
          ? ISOLATE_RADIUS
          : NODE_RADIUS

      // Hover-focus (PSY-1225): dim nodes outside the foreground set. globalAlpha multiplies
      // every fill/stroke below (incl. the show indicator); reset to 1 at the end so the next
      // node + the post-frame labels render at full opacity. Snap (no fade animation). Because
      // this callback reads focusedIds, force-graph repaints on hover via onChange→notifyRedraw
      // (the rAF loop runs continuously for non-reduced-motion users), so NO resumeAnimation is
      // needed — and not adding one keeps the reduced-motion pause intact here, avoiding the
      // ArtistGraph/PSY-1226 pause-defeat. (Reduced-motion users get the static snapshot with no
      // hover-focus, consistent with the hover tooltip also being inert while the loop is paused.)
      ctx.globalAlpha =
        focusedIds != null && !focusedIds.has(node.id) ? BACKGROUND_ALPHA : 1

      if (isHub) {
        // Opaque fill (vs the artists' ~70%): the hub is the anchor its roster
        // orbits, and its own spokes converge under it.
        drawLabelHubMarker(ctx, x, y, radius, fill, palette.labelHalo)
      } else {
        ctx.beginPath()
        ctx.arc(x, y, radius, 0, Math.PI * 2)
        ctx.fillStyle = withHexAlpha(fill, 'B3') // ≈ 70% alpha
        ctx.fill()
        ctx.lineWidth = 1
        ctx.strokeStyle = node.is_isolate ? 'rgba(148, 163, 184, 0.5)' : fill
        ctx.stroke()
      }

      // PSY-1379: playable-audio marker — a ring hugging the node so playability
      // is scannable at a glance (selecting the node opens a MusicEmbed). Drawn
      // inside the globalAlpha block so it dims with hover-focus like the rest
      // of the node. Geometry + color shared via graphMarkers.
      if (node.has_playable_audio) {
        drawPlayableRing(ctx, x, y, radius)
      }

      if (node.upcoming_show_count > 0) {
        drawUpcomingShowDot(ctx, x, y, radius)
      }

      ctx.globalAlpha = 1 // reset so the next node / post-frame labels aren't dimmed
      // Labels are NOT drawn here — they're rendered in a single collision-culled
      // post-frame pass (nodeLabelsFrame) so overlapping labels can be dropped
      // across all nodes at once (PSY-1209).
    },
    [clustersByID, palette, focusedIds]
  )

  // Degree (link count) per node id → which label wins a collision; isolates
  // (degree 0) lose first. Shared with ArtistGraph via degreeMap so the two
  // surfaces can't drift.
  const degreeById = useMemo(() => degreeMap(renderData.links), [renderData])

  // Degree-tiered typography: terciles over the RENDERED node set,
  // so toggling a cluster or edge type re-terciles what's actually on screen.
  // Null when the surface didn't opt in (legacy flat clamp).
  const tierStylesById = useMemo(
    () =>
      labelTiers
        ? labelTierStyles(
            renderData.nodes.map(node => node.id),
            id => degreeById.get(id) ?? 0,
            labelTiers
          )
        : null,
    [labelTiers, renderData, degreeById]
  )

  const labelSpecForNode = useCallback(
    (node: RenderNode, globalScale: number): GraphLabelSpec => {
      const isHub = isLabelHubNode(node)
      const radius = isHub
        ? LABEL_HUB_HALF_EXTENT
        : node.is_isolate
          ? ISOLATE_RADIUS
          : NODE_RADIUS
      const labelStyle =
        nodeLabelStyles.get(node.id) ?? tierStylesById?.get(node.id)
      return {
        x: node.x ?? 0,
        y: (node.y ?? 0) + radius + 3,
        text: truncateLabel(node.name),
        // Curated and degree-tier sizes are screen-pixel contracts, so
        // counter-scale them by zoom. Collision boxes stay in graph space.
        fontSize: labelStyle
          ? labelStyle.fontSize / globalScale
          : labelFontSize(globalScale),
        fontWeight: labelStyle?.fontWeight,
        // The focus anchor (hovered node, or the pinned selection on hover-out —
        // PSY-1478) keeps its label within the zoom-gated label pass, same
        // treatment either way. (Below the zoom gate a HOVERED node is still
        // named by the DOM tooltip; a pinned one is named by its context
        // panel instead.)
        // A hub's name IS the scene fact it exists to state ("25 artists are
        // on 12XU"), so it is always drawn — never culled by a neighbour's
        // label. Its degree also makes it a top-tier label on the tercile
        // ladder, so the two mechanisms agree rather than fight.
        force: forceNodeLabels || node.id === focusAnchorId || isHub,
        priority: degreeById.get(node.id) ?? 0,
        // Home caption, hubs only: hubs are NOT gated to scene-local labels
        // (locked decision — a metro gate would strip NYC to two edges and
        // misfire on labels with no location on file), so the canvas has to say
        // where an anchor is actually from. City -> state -> country, so a label
        // known only as "England" still captions (PSY-1792); this reads the
        // parts off the LIVE node, where the map reads them off the nightly
        // snapshot's columns, but both compose through the one helper.
        caption: isHub ? labelHubHomeCaption(node) : undefined,
      }
    },
    [degreeById, forceNodeLabels, focusAnchorId, nodeLabelStyles, tierStylesById],
  )

  const syncNodeOverlayPositions = useCallback(() => {
    if (nodeOverlays.size === 0) return true
    const fg = graphRef.current
    if (!fg) return false
    const next: NodeOverlayPosition[] = []
    for (const node of renderData.nodes) {
      if (!nodeOverlays.has(node.id)) continue
      if (!Number.isFinite(node.x) || !Number.isFinite(node.y)) continue
      const point = fg.graph2ScreenCoords(node.x, node.y)
      if (!Number.isFinite(point.x) || !Number.isFinite(point.y)) continue
      next.push({ id: node.id, x: point.x, y: point.y })
    }
    setNodeOverlayPositions(current => {
      if (
        current.length === next.length &&
        current.every(
          (position, index) =>
            position.id === next[index].id &&
            Math.abs(position.x - next[index].x) < 0.5 &&
            Math.abs(position.y - next[index].y) < 0.5
        )
      ) {
        return current
      }
      return next
    })
    return true
  }, [nodeOverlays, renderData.nodes])

  // A settled static graph only needs one overlay measurement. Dynamic graphs
  // re-arm this flag on the events that can actually move the camera or nodes,
  // avoiding React state work on every continuously-painted canvas frame.
  useEffect(() => {
    nodeOverlaySyncNeededRef.current = true
  }, [nodeOverlays, renderData.nodes, containerWidth, graphHeight, canvasReady])

  // Node labels in one collision-culled post-frame pass (PSY-1209). Labels are
  // kept in degree order and dropped when they'd overlap a higher-priority one;
  // a culled node's name is still reachable via the hover tooltip below (reveal-
  // on-hover in the canvas is PSY-1210). Gate, font clamp, and truncation are
  // the shared label constants (graphLabels, PSY-1445), same as ArtistGraph;
  // the theme-aware halo+fill recipe lives in renderGraphLabels too.
  //
  // Static viewports bypass the zoom gate entirely: zoom interaction is disabled
  // there, so a fitted zoom at/below the gate would mean NO visitor could ever
  // see a label ("unlabeled dots at rest"). Collision culling keeps density
  // readable.
  const handleRenderFramePost = useCallback(
    (ctx: CanvasRenderingContext2D, globalScale: number) => {
      if (staticViewport || globalScale > LABEL_MIN_SCALE) {
        const specs: GraphLabelSpec[] = renderData.nodes
          // Hover-focus (PSY-1225): when focused, label only the foreground set so the
          // background de-clutters; at rest (focusedIds null) label all, as before. This pass
          // runs in onRenderFramePost, which does NOT self-trigger a repaint on closure change
          // (PSY-1209) — but the nodeCanvasObject/linkColor repaint on the same hover redraws
          // the whole frame, so the new filter is applied without a separate resumeAnimation.
          // Labeled shelf (PSY-1454, approved mock): the group caption names
          // the shelf, so individual isolate names are hover-only there — a
          // resting scatter of isolate labels would compete with the caption.
          // Hover still draws the name ABOVE the zoom gate (labelSpecForNode
          // forces the hovered node's label; below the gate the DOM tooltip
          // covers it). forceNodeLabels WINS over the suppression: it is
          // the curated-map "every label always" contract, and a static
          // surface combining both flags would otherwise lose isolate names
          // with no hover available to recover them.
          .filter(node =>
            forceNodeLabels
              ? true
              : (focusedIds == null || focusedIds.has(node.id)) &&
                (!showIsolateShelfLabel ||
                  !node.is_isolate ||
                  node.id === focusAnchorId),
          )
          .map(node => labelSpecForNode(node, globalScale))
        renderGraphLabels(ctx, palette, specs)
      }
      // Labeled-shelf caption (PSY-1454): drawn AFTER the collision-culled
      // node labels (the group label always wins) and OUTSIDE the zoom gate —
      // like the band, the caption is the group boundary and renders at every
      // zoom. Anchored to the shelf's world coords, so it pans/zooms with the
      // pinned dots.
      if (showIsolateShelfLabel && renderedIsolateCount > 0) {
        drawIsolateShelfCaption(
          ctx,
          palette,
          shelfGeometry,
          renderedIsolateCount,
          globalScale
        )
      }
      if (nodeOverlaySyncNeededRef.current && syncNodeOverlayPositions()) {
        nodeOverlaySyncNeededRef.current = false
      }
    },
    [
      renderData,
      palette,
      focusedIds,
      staticViewport,
      forceNodeLabels,
      labelSpecForNode,
      syncNodeOverlayPositions,
      showIsolateShelfLabel,
      renderedIsolateCount,
      shelfGeometry,
      focusAnchorId,
    ]
  )

  // Convex hulls behind each cluster — drawn under the edges via
  // `linkCanvasObjectMode='before'`. polygonHull needs ≥3 points; for clusters
  // with fewer visible nodes we draw a simple disk to indicate region.
  const drawHulls = useCallback(
    (_link: RenderLink, ctx: CanvasRenderingContext2D, globalScale: number) => {
      // Only draw the hull layer once per render pass — gate on the first
      // link so we don't repaint it for every link.
      // eslint-disable-next-line @typescript-eslint/no-explicit-any
      if ((ctx as any).__forceGraphHullPainted)
        return // eslint-disable-next-line @typescript-eslint/no-explicit-any
      ;(ctx as any).__forceGraphHullPainted = true

      if (labelRosterStyle) return
      if (globalScale >= HULL_FADE_END) return

      const fadeT = Math.max(
        0,
        Math.min(
          1,
          (HULL_FADE_END - globalScale) / (HULL_FADE_END - HULL_FADE_START)
        )
      )
      // Hover-focus (PSY-1225): when a node is focused, fade the cluster hulls down with the
      // rest of the background (same BACKGROUND_ALPHA factor the nodes/links use). Without
      // this the colored cluster washes — which are NOT dimmed by globalAlpha since they're
      // their own fill pass — visually dominate the dimmed graph and bury the focused
      // neighborhood (worst in light mode). At rest (no focus) hulls keep their normal
      // zoom-faded alpha. The hovered node's own cluster fades too: the tooltip already names
      // the cluster, and keeping one hull lit would re-introduce a competing bright wash.
      const alpha =
        HULL_FILL_ALPHA_MAX * fadeT * (focusedIds ? BACKGROUND_ALPHA : 1)

      // Group node positions by cluster (skip isolates and "other" — neither
      // wants a region indicator).
      const byCluster = new Map<string, [number, number][]>()
      for (const node of renderData.nodes) {
        if (node.is_isolate) continue
        if (node.cluster_id === OTHER_CLUSTER_ID) continue
        if (node.x == null || node.y == null) continue
        const points = byCluster.get(node.cluster_id) ?? []
        points.push([node.x, node.y])
        byCluster.set(node.cluster_id, points)
      }

      for (const [clusterID, points] of byCluster) {
        const cluster = clustersByID.get(clusterID)
        if (!cluster) continue
        const fill = clusterColor(palette, cluster.color_index)

        if (points.length >= 3) {
          const hull = polygonHull(points)
          if (!hull) continue
          ctx.beginPath()
          ctx.moveTo(hull[0][0], hull[0][1])
          for (let i = 1; i < hull.length; i++) {
            ctx.lineTo(hull[i][0], hull[i][1])
          }
          ctx.closePath()
          ctx.fillStyle = withHexAlpha(fill, alphaToHex(alpha))
          ctx.fill()
        } else {
          const cx = points.reduce((s, p) => s + p[0], 0) / points.length
          const cy = points.reduce((s, p) => s + p[1], 0) / points.length
          ctx.beginPath()
          ctx.arc(cx, cy, 28, 0, Math.PI * 2)
          ctx.fillStyle = withHexAlpha(fill, alphaToHex(alpha))
          ctx.fill()
        }
      }
    },
    [renderData.nodes, clustersByID, palette, focusedIds, labelRosterStyle]
  )

  // Reset the per-frame hull-painted flag at the start of each render pass,
  // then paint the labeled-shelf containment band (PSY-1454) under everything
  // the frame draws — pre-frame runs before hulls, links, and nodes, and the
  // ctx is already in graph coords, so the band pans/zooms with the pinned
  // dots and renders at EVERY zoom (it IS the group boundary — no hull-style
  // fade). Gated on the rendered isolate count so a cluster filter that
  // hides the last isolate removes the band with it.
  //
  // Identity caveat (same trap as onRenderFramePost, see
  // pattern_force_graph_onrenderframepost_norepaint): the library registers
  // this callback with triggerUpdate:false, so swapping it does NOT repaint
  // by itself. Every current dep change co-travels with a repaint-triggering
  // prop (renderData → graphData, resize → width/height, theme →
  // nodeCanvasObject); keep it that way when adding deps.
  const handleRenderFramePre = useCallback(
    (ctx: CanvasRenderingContext2D, globalScale: number) => {
      // eslint-disable-next-line @typescript-eslint/no-explicit-any
      ;(ctx as any).__forceGraphHullPainted = false
      if (showIsolateShelfLabel && renderedIsolateCount > 0) {
        drawIsolateShelfBand(ctx, palette, shelfGeometry, globalScale)
      }
    },
    [showIsolateShelfLabel, renderedIsolateCount, palette, shelfGeometry]
  )

  // In the label-roster style a spoke leaves the typed-edge grammar below and
  // draws as a faint solid line with no tip; every other link keeps it.
  const rosterSpokeColors = useMemo(
    () => ({
      rest: withHexAlpha(palette.mutedForeground, ROSTER_SPOKE_REST_ALPHA_HEX),
      focused: withHexAlpha(palette.mutedForeground, ROSTER_SPOKE_FOCUSED_ALPHA_HEX),
      dimmed: withHexAlpha(palette.mutedForeground, ROSTER_SPOKE_DIMMED_ALPHA_HEX),
    }),
    [palette.mutedForeground]
  )
  const isRosterSpoke = useCallback(
    (link: RenderLink) => labelRosterStyle && link.type === LABEL_HUB_SPOKE_EDGE_TYPE,
    [labelRosterStyle]
  )

  // ── PSY-1083: typed-edge grammar ──
  // Links that carry a `type` speak the shared grammar (per-type color,
  // dash, magnitude width, tooltip). Untyped links keep the pre-PSY-1083
  // monochrome styling so payloads without types regress nothing.
  const linkColor = useCallback(
    (link: RenderLink) => {
      if (isRosterSpoke(link)) {
        if (!focusedIds) return rosterSpokeColors.rest
        const inFocus =
          focusedIds.has(endpointId(link.source)) &&
          focusedIds.has(endpointId(link.target))
        return inFocus ? rosterSpokeColors.focused : rosterSpokeColors.dimmed
      }
      // Hover-focus (PSY-1225): a link is foreground only when BOTH its endpoints are in the
      // foreground set — those keep their resting full color so the focused neighborhood's
      // edges stay crisp; every other link fades to the background alpha. Typed links fade
      // via withHexAlpha on the 6-hex token; untyped links carry rgba() colors withHexAlpha
      // can't touch, so they fade via an explicit low-alpha grey using BACKGROUND_ALPHA.
      if (focusedIds) {
        const foreground =
          focusedIds.has(endpointId(link.source)) &&
          focusedIds.has(endpointId(link.target))
        if (!link.type) {
          // Foreground untyped → the resting intra grey (its "full"); background → faded.
          return foreground
            ? 'rgba(148, 163, 184, 0.6)'
            : `rgba(148, 163, 184, ${BACKGROUND_ALPHA})`
        }
        const color = palette.edges[link.type] ?? palette.unknownEdge
        return foreground ? color : withHexAlpha(color, BACKGROUND_ALPHA_HEX)
      }
      // Resting (no focus) — styling unchanged from before PSY-1225.
      if (!link.type) {
        return link.is_cross_cluster
          ? 'rgba(148, 163, 184, 0.35)'
          : 'rgba(148, 163, 184, 0.6)'
      }
      const color = palette.edges[link.type] ?? palette.unknownEdge
      // Cross-cluster ties dim to ≈40% alpha — same ratio the artist graph
      // applies to its cross-connections.
      return link.is_cross_cluster ? withHexAlpha(color, '66') : color
    },
    [palette, focusedIds, isRosterSpoke, rosterSpokeColors]
  )

  const linkWidth = useCallback((link: RenderLink) => {
    if (isRosterSpoke(link)) return ROSTER_SPOKE_WIDTH
    if (!link.type) return link.is_cross_cluster ? 0.6 : 1.1
    return edgeWidth(link.type, link.score)
  }, [isRosterSpoke])

  // force-graph's native linkLineDash (PSY-1079 spike: cheap, no custom
  // canvas renderer needed). edgeLineDash('') returns [] = solid.
  const linkLineDash = useCallback(
    (link: RenderLink) => (isRosterSpoke(link) ? NO_LINE_DASH : edgeLineDash(link.type)),
    [isRosterSpoke]
  )

  // PSY-362-style hover tooltip on typed edges, surfacing the raw signal
  // behind the connection. Untyped links and roster spokes get no tooltip.
  const linkLabel = useCallback(
    (link: RenderLink) => (link.type && !isRosterSpoke(link) ? buildLinkLabel(link) : ''),
    [isRosterSpoke]
  )

  // Self-heal a stranded solo (code-review finding): if the soloed type's
  // last edges leave the displayable set (e.g. its carrying cluster gets
  // hidden), its legend row disappears — and with it the only control that
  // clears the solo. Drop the solo so the filter can't outlive its row.
  useEffect(() => {
    if (soloEdgeType && !renderData.edgeTypeCounts.has(soloEdgeType)) {
      setSoloEdgeType(null)
    }
  }, [soloEdgeType, renderData.edgeTypeCounts])

  // PSY-1442/PSY-1447: what the ENGINE sees. The payload is held back until
  // the dynamic chunk has mounted so the first real-data warmup digest is
  // scheduled by the same render whose commit configures the d3 forces (see
  // the force-config effect's ordering comment).
  const engineData = canvasReady ? renderData : EMPTY_ENGINE_DATA

  const handleToggleEdgeType = useCallback((type: string) => {
    setHiddenEdgeTypes(prev => {
      const next = new Set(prev)
      if (next.has(type)) next.delete(type)
      else next.add(type)
      return next
    })
  }, [])

  return (
    <div
      ref={containerRef}
      className="relative rounded-lg border border-border/50 overflow-hidden bg-background"
    >
      <ForceGraph2D
        ref={graphRef}
        // `fx`/`fy` on `RenderNode` are `number | null | undefined`
        // because we intentionally re-release a pinned position by
        // setting them to `null` (d3-force's documented convention
        // for "unfix this node"). The lib's `GraphData` types
        // model these as `number | undefined`, so we cast through
        // the prop boundary. Runtime behaviour is unchanged.
        graphData={
          engineData as unknown as React.ComponentProps<
            typeof ForceGraph2D
          >['graphData']
        }
        width={containerWidth}
        height={graphHeight}
        nodeId="id"
        nodeCanvasObject={nodeCanvasObject}
        nodePointerAreaPaint={(
          node: RenderNode,
          color: string,
          ctx: CanvasRenderingContext2D
        ) => {
          ctx.beginPath()
          if (isLabelHubNode(node)) {
            // Match the hub's SQUARE geometry: an inscribed circle leaves the
            // corners unhoverable/unclickable, and deriving the size from the
            // shared half-extent keeps hit area and paint from drifting.
            const half = LABEL_HUB_HALF_EXTENT
            ctx.rect(
              (node.x ?? 0) - half,
              (node.y ?? 0) - half,
              half * 2,
              half * 2
            )
          } else {
            ctx.arc(
              node.x ?? 0,
              node.y ?? 0,
              node.is_isolate ? 8 : 11,
              0,
              Math.PI * 2
            )
          }
          ctx.fillStyle = color
          ctx.fill()

          const globalScale = graphRef.current?.zoom?.() ?? 1
          if (forceNodeLabels && (staticViewport || globalScale > LABEL_MIN_SCALE)) {
            paintGraphLabelPointerArea(
              ctx,
              labelSpecForNode(node, globalScale),
              color,
            )
          }
        }}
        onNodeClick={handleNodeClickInternal}
        onNodeHover={handleNodeHover}
        nodeLabel={escapedNameTip}
        // Wheel-zoom moves the node under a stationary pointer without re-firing
        // onNodeHover, stranding the tooltip at a stale screen position — dismiss
        // it on zoom (re-hover re-anchors it). Matches ArtistGraph (PSY-1217).
        onZoom={() => {
          setHoveredNode(null)
          nodeOverlaySyncNeededRef.current = true
        }}
        linkSource="source"
        linkTarget="target"
        linkColor={linkColor}
        linkWidth={linkWidth}
        linkLineDash={linkLineDash}
        linkLabel={linkLabel}
        // PSY-1334: widen the link hit target for the inspect click — the
        // lib's hit test is linkWidth + linkHoverPrecision and its DEFAULT
        // precision is already 4 (adversarial finding: setting 4 was a
        // no-op), so 8 is the actual widening for ~1px strokes.
        linkHoverPrecision={8}
        onLinkClick={handleLinkClick}
        // Background click closes the inspect panel (no-op when closed) and
        // notifies the consumer's own overlay (PSY-1345).
        onBackgroundClick={() => {
          connectionInspect.close()
          onBackgroundClick?.()
        }}
        linkCanvasObjectMode={() => 'before'}
        linkCanvasObject={drawHulls}
        onRenderFramePre={handleRenderFramePre}
        onRenderFramePost={handleRenderFramePost}
        // PSY-1220: keep the open tooltip pinned to its node as the node drifts during settle.
        onEngineTick={handleEngineTick}
        // PSY-1321: one-shot initial frame once the layout settles (see needsFitRef).
        onEngineStop={handleEngineStop}
        // PSY-1442/PSY-1447: every surface pre-settles synchronously
        // (warmup) and renders no cooldown at rest, so the first painted
        // frame is final; the fit runs from the canvasReady effect (engine
        // stop as backstop) instead of waiting seconds for an animated
        // settle. Accepted limitation of zero cooldown at rest: a post-mount
        // RESIZE recomputes centroids/shelf but runs no ticks, so the layout
        // keeps its old proportions (the re-armed instant fit still frames
        // it — nothing goes off-screen). Data changes are unaffected: every
        // graphData digest re-runs the warmup, so filter toggles snap to
        // their new settled layout (locked decision, PSY-1447: "no camera
        // motion ever").
        warmupTicks={WARMUP_TICKS}
        cooldownTicks={0}
        d3AlphaDecay={0.04}
        d3VelocityDecay={0.3}
        minZoom={0.4}
        maxZoom={3}
        // PSY-1344: embed surfaces opt out of viewport interaction so the
        // canvas never swallows page scroll; programmatic zoomToFit (the
        // one-shot initial frame) is unaffected by these flags.
        enableZoomInteraction={!staticViewport}
        enablePanInteraction={!staticViewport}
        // PSY-1452 locked grammar decision: node drag is retired on every
        // graph surface — "physics as toy" teaches nothing and lets users
        // wreck the layout. Explicit false (the library default is true).
        // If drag is ever un-retired: with cooldownTicks=0 a drag freezes
        // every neighbor mid-gesture, leaving permanently stretched edges —
        // the PSY-1447 drag-time cooldown re-arm must come back with it.
        enableNodeDrag={false}
        backgroundColor="transparent"
      />

      {nodeOverlayPositions.map(position => {
        const placeLeft = position.x < containerWidth / 2
        const x =
          nodeOverlayPlacement === 'outward'
            ? Math.min(
                Math.max(position.x, nodeOverlayOutwardClearance),
                containerWidth - nodeOverlayOutwardClearance,
              )
            : position.x
        return (
          <div
            key={position.id}
            className="pointer-events-none absolute z-30"
            style={{
              left: x,
              top: position.y,
              transform:
                nodeOverlayPlacement === 'outward'
                  ? placeLeft
                    ? 'translate(calc(-100% - 12px), -50%)'
                    : 'translate(12px, -50%)'
                  : 'translate(-50%, calc(-100% - 12px))',
            }}
          >
            {nodeOverlays.get(position.id)}
          </div>
        )
      })}

      {showAccessibleNodeControls && (
        <ul
          className="pointer-events-none absolute bottom-2 left-2 z-50 flex max-h-[calc(100%-1rem)] max-w-[calc(100%-1rem)] flex-wrap gap-1 overflow-auto rounded-md border border-border bg-background/95 p-2 opacity-0 shadow-lg transition-opacity focus-within:pointer-events-auto focus-within:opacity-100"
          // "Artists" would be a false population claim once label hubs are
          // present (PSY-1530); each hub button also names its own kind, so a
          // screen-reader user can tell a label from a band.
          aria-label={
            renderData.nodes.some(isLabelHubNode)
              ? 'Artists and labels in this graph'
              : 'Artists in this graph'
          }
        >
          {renderData.nodes.map(node => (
            <li key={node.id}>
              <button
                type="button"
                className="rounded-sm px-2 py-1 text-xs text-foreground outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"
                onClick={() => handleNodeClickInternal(node)}
              >
                {isLabelHubNode(node) ? `${node.name} (label)` : node.name}
              </button>
            </li>
          ))}
        </ul>
      )}

      {/* PSY-1083: interactive edge legend — per-type swatch, live count,
          show/hide toggle. Only for surfaces that opt in, and only when the
          payload actually carries typed edges. */}
      {showEdgeLegend && renderData.edgeTypeCounts.size > 0 && (
        <EdgeLegend
          className="absolute top-2 right-2"
          types={[...renderData.edgeTypeCounts.keys()]}
          counts={renderData.edgeTypeCounts}
          hiddenTypes={hiddenEdgeTypes}
          onToggleType={handleToggleEdgeType}
          soloType={soloEdgeType}
          onSoloType={setSoloEdgeType}
        />
      )}

      {/* PSY-1334: click-to-inspect connection panel. DOM (not canvas), so it
          works on touch, carries links, survives the fullscreen overlay, and
          clicks inside it don't trip the zoomToFit canvas pointerdown cancel. */}
      {connectionPanelData && (
        <ConnectionPanel
          className="absolute bottom-2 left-2 z-40"
          source={connectionPanelData.source}
          target={connectionPanelData.target}
          connections={connectionPanelData.connections}
          onClose={connectionInspect.close}
        />
      )}

      {hoveredNode && (
        <div
          className="absolute z-50 px-3 py-2 text-xs rounded-md bg-popover border border-border shadow-lg text-popover-foreground pointer-events-none"
          // Anchored at the node and flipped toward the interior near the edges —
          // shared with ArtistGraph via tooltipPlacementStyle (PSY-1217).
          style={tooltipPlacementStyle(tooltipPos)}
        >
          <div className="font-medium text-sm">{hoveredNode.name}</div>
          {(hoveredNode.city || hoveredNode.state) && (
            <div className="text-muted-foreground">
              {[hoveredNode.city, hoveredNode.state].filter(Boolean).join(', ')}
            </div>
          )}
          {(() => {
            const cluster = clustersByID.get(hoveredNode.cluster_id)
            if (!cluster) return null
            return (
              <div className="text-muted-foreground mt-0.5">
                Cluster:{' '}
                <span className="text-foreground">{cluster.label}</span>
              </div>
            )
          })()}
          {hoveredNode.upcoming_show_count > 0 && (
            <div className="mt-1 text-green-400">
              {hoveredNode.upcoming_show_count} upcoming{' '}
              {hoveredNode.upcoming_show_count === 1 ? 'show' : 'shows'}
            </div>
          )}
        </div>
      )}
    </div>
  )
}
