'use client'

/**
 * The Map of the Scene canvas (PSY-1725) — the whole catalog at rest, drawn
 * from the nightly snapshot.
 *
 * WHY THIS IS NOT ForceGraphView. Every other canvas surface hands d3-force a
 * graph and lets it find a layout; this one is handed a layout and must not
 * touch it. The nightly job runs the force simulation once for everybody, so
 * here `warmupTicks` and `cooldownTicks` are BOTH zero and every node is pinned
 * with fx/fy: react-force-graph is used purely as a canvas + camera, and the
 * physics never runs on a visitor's main thread (PSY-1724 spike — the measured
 * cost at 5k nodes / 20k edges is drawing, not simulating).
 *
 * It reuses the shared vocabulary modules rather than either canvas component:
 * `graphPalette` (theme-resolved colors), `graphLabels` (collision pass + halo
 * recipe), `graphMarkers` (upcoming-show dot), `graphFocus` (the
 * hover neighbourhood + dim grammar, though here an open hub panel holds the
 * focus against hover; see `focusedIds`). What is local is only what is genuinely
 * new: markers sized in screen px from the opening view (`sceneMapMarkerSize`),
 * a label square drawn at the shared marker's proportions at that size,
 * the map's own name sizes, and the grid label cull that keeps a catalog-sized
 * candidate set off the per-frame path (`sceneMapLabels`).
 *
 * The canvas draws dots, label squares, lines and names, nothing else: the
 * snapshot's regions colour the dots and feed the list under the map, and are
 * neither outlined nor captioned here.
 */

import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ComponentType,
  type Ref,
} from 'react'
import dynamic from 'next/dynamic'
import type { ForceGraphMethods, ForceGraphProps } from 'react-force-graph-2d'

import { escapeHtml } from '@/components/graph/escapeHtml'
import { LABEL_HUB_HALF_EXTENT } from '@/components/graph/labelHub'
import { drawUpcomingShowDot } from '@/components/graph/graphMarkers'
import {
  renderGraphLabels,
  truncateLabel,
} from '@/components/graph/graphLabels'
import {
  BACKGROUND_ALPHA,
  buildAdjacency,
  endpointId,
  resolveFocusForeground,
} from '@/components/graph/graphFocus'
import {
  alphaToHex,
  clusterColor,
  useGraphPalette,
  withHexAlpha,
} from '@/components/graph/graphPalette'
import { GraphSkeleton } from '@/components/graph/GraphSkeleton'
import { graphCanvasHeight } from '@/components/graph/GraphStateCard'
import { useReducedMotion } from '@/lib/hooks/common/useReducedMotion'

import { sceneMapColorIndex, type SceneMap, type SceneMapNode } from '../sceneMap'
import {
  progressAtAppear,
  replayIsPulsingAt,
  replayReveal,
  type ReplayTimeline,
} from '../replayTimeline'
import type { SceneReplayFrame } from '../useSceneReplay'
import {
  selectSceneMapLabels,
  sceneMapNameStyles,
  type SceneMapLabelCandidate,
  type WorldBounds,
} from '../sceneMapLabels'
import { createMapRadiiCache, sceneMapMarkerRadii } from '../sceneMapMarkerSize'

// Same generic-erasure cast the ego graph uses: `next/dynamic` strips
// react-force-graph-2d's generic parameters, so the callback props would fall
// back to the library's loose `NodeObject<{}>` and fail variance checks under
// `strictFunctionTypes`. Runtime behaviour is unchanged.
const ForceGraph2D = dynamic(() => import('react-force-graph-2d'), {
  ssr: false,
  loading: () => <GraphSkeleton className="h-full" />,
}) as unknown as ComponentType<
  ForceGraphProps<MapNode, MapLink> & {
    ref?: Ref<ForceGraphMethods<MapNode, MapLink> | null>
  }
>

/**
 * A snapshot node with the coordinate fields d3-force reads. `fx`/`fy` are set
 * once at construction and never cleared: on this surface a pin is permanent,
 * because the position IS the data.
 */
interface MapNode extends SceneMapNode {
  fx: number
  fy: number
  /**
   * Where this node arrives along the replay run, 0..1 — precomputed once per
   * snapshot (PSY-1737). 0 when the snapshot has no replayable history, which
   * only matters when a run is active, and there can be no run without one.
   */
  revealAt: number
}

interface MapLink {
  source: number
  target: number
  kind: 'similarity' | 'spoke'
  /** Same units as `MapNode.revealAt`, never earlier than either endpoint's. */
  revealAt: number
}

// The library's hover tip on every node is its name. The library writes this
// string into the page as HTML, so the name is escaped here.
const escapedNameTip = (node: MapNode) => escapeHtml(node.name)

// Links carry no tip. Set explicitly because the library's default reads a
// link's `name` field and writes it into the page unescaped.
const noLinkTip = () => ''

/**
 * The artist dot radius, in map units, that the shared upcoming-show marker's
 * map-unit geometry is drawn against. The marker is scaled from it to the dot's
 * live radius, so it keeps the same proportion to its dot at every zoom.
 */
const UPCOMING_SHOW_REFERENCE_RADIUS = 7

/** An artist's hit circle radius as a multiple of its drawn dot's radius. */
export const ARTIST_HIT_RADIUS_RATIO = 2

/** Screen px a label's hit square extends past its drawn square. */
const LABEL_HIT_AREA_PAD_PX = 1

/**
 * A label square's halo width and corner radius, as fractions of its visible
 * half-width and its path width: the proportions of the shared label-square
 * marker (a 1-unit halo on an 11-unit half-extent, corners at 0.28 of the
 * width). The shared marker strokes a fixed map unit, which would swamp a
 * square sized in screen px at a deep zoom, so this canvas draws its own
 * square at the same proportions at every size.
 */
const LABEL_SQUARE_HALO_RATIO = 1 / LABEL_HUB_HALF_EXTENT
const LABEL_SQUARE_CORNER_RATIO = 0.28

/**
 * A label square whose visible fill is `half` either side of its centre. The
 * halo is the background colour and straddles the path, so the path sits half
 * a halo outside the fill. Caller owns globalAlpha.
 */
function drawLabelSquare(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  half: number,
  fill: string,
  halo: string,
): void {
  const haloWidth = half * LABEL_SQUARE_HALO_RATIO
  const pathHalf = half + haloWidth / 2
  ctx.beginPath()
  // jsdom's partial 2D context has no roundRect.
  if (typeof ctx.roundRect === 'function') {
    ctx.roundRect(
      x - pathHalf,
      y - pathHalf,
      pathHalf * 2,
      pathHalf * 2,
      pathHalf * 2 * LABEL_SQUARE_CORNER_RATIO,
    )
  } else {
    ctx.rect(x - pathHalf, y - pathHalf, pathHalf * 2, pathHalf * 2)
  }
  ctx.fillStyle = fill
  ctx.fill()
  ctx.lineWidth = haloWidth
  ctx.strokeStyle = halo
  ctx.stroke()
}

/**
 * Ramp slot for the label family, matching the `--chart-6` the ego palette
 * locks to labels so the app keeps one color language.
 */
const LABEL_HUB_COLOR_INDEX = 5

/** Edge ink at rest. Backbone edges are structure, not content: barely there. */
export const EDGE_ALPHA_HEX = '2e'
export const SPOKE_ALPHA_HEX = '4d'
/** Edge ink inside the lit set, and outside it. */
export const FOCUSED_EDGE_ALPHA_HEX = 'cc'
export const DIMMED_EDGE_ALPHA_HEX = alphaToHex(BACKGROUND_ALPHA / 2)

/**
 * Line width in SCREEN px. The library divides it by the zoom, so a line is
 * this wide at every zoom.
 */
export const LINK_WIDTH_PX = 1

/**
 * Priority a label hub gets over an artist when they contend for a grid cell.
 * Far larger than any rank spread, so a hub always wins its cell — but it is a
 * BOOST, not an exemption: two hubs in one cell still yield to each other.
 */
const HUB_LABEL_PRIORITY_BOOST = 1e9

/**
 * Padding for every camera fit, in px: the full map and a label's artists
 * alike. Room for the labels that hang below.
 */
const ZOOM_FIT_PADDING = 60

/**
 * How long the camera glides to a label's artists and back, in ms. Zero under
 * `prefers-reduced-motion`.
 */
export const LABEL_ZOOM_GLIDE_MS = 500

/** Viewport-cull margin, as a fraction of the visible extent on each side. */
const VIEWPORT_CULL_MARGIN = 0.05

/**
 * Alpha steps an edge's reveal is quantised into during a replay.
 *
 * react-force-graph BATCHES link strokes by the colour string the accessor
 * returns, so a continuous per-edge alpha would hand it twenty thousand distinct
 * strings and one stroke call each. Five steps keeps the batching (ten cached
 * strings for the two kinds) and the crossfade still reads as a crossfade at the
 * hairline alphas backbone edges are drawn with.
 */
const REPLAY_EDGE_ALPHA_STEPS = 5

/**
 * How small a fresh dot starts, as a fraction of its final radius. It grows to
 * full size across the same window it fades in over, so an arrival lands rather
 * than switches on.
 */
const REPLAY_MIN_NODE_SCALE = 0.45

/** Extra radius a dot carries at the peak of its arrival beat. */
const REPLAY_PULSE_SCALE_BOOST = 0.5

/**
 * What the replay layer needs from its host. Passed at rest as well as during a
 * run, so `graphData` can bake reveal positions once per snapshot instead of
 * re-digesting the whole graph the moment a run starts; `isReplayActive` is what
 * says a run is actually in flight, and the two are combined once into
 * `liveReplay` so no paint callback has to re-derive it.
 */
export interface SceneMapReplay {
  timeline: ReplayTimeline
  /**
   * The transport's clock. Called INSIDE paint callbacks only: it changes sixty
   * times a second and is deliberately invisible to React. The object it returns
   * is mutated in place, so it is read per frame and never stored.
   */
  readFrame: () => SceneReplayFrame
}

export interface SceneMapCanvasProps {
  map: SceneMap
  containerWidth: number
  /** An artist dot was clicked — the host re-roots exactly as a search does. */
  onSelectArtist: (node: SceneMapNode) => void
  /** A label hub was clicked — the host opens (or toggles shut) its panel. */
  onSelectHub: (node: SceneMapNode) => void
  /** The hub whose panel is open, kept in focus while it is. */
  selectedHubId: number | null
  /**
   * The label hub the camera fits: the hub and the artists its selection
   * lights. Null fits the whole map. A change glides; a new canvas, map or
   * size fits at once.
   */
  zoomedHubId?: number | null
  /**
   * Bumped by each press of a label's zoom link. A new value refits to
   * `zoomedHubId` even when that hub is already zoomed, so a press after a pan
   * brings the label back into view.
   */
  zoomRequest?: number
  /** Background click — the host closes any open panel. */
  onBackgroundClick: () => void
  ariaLabel: string
  describedById?: string
  /** The growth replay layer, or null for the at-rest map (PSY-1737). */
  replay?: SceneMapReplay | null
  /**
   * True while a run is in flight. React state, changed a handful of times per
   * run — it switches the canvas out of its auto-pause redraw mode and nothing
   * else. The per-frame values all come through `replay.frameRef`.
   */
  isReplayActive?: boolean
}

export function SceneMapCanvas({
  map,
  containerWidth,
  onSelectArtist,
  onSelectHub,
  selectedHubId,
  zoomedHubId = null,
  zoomRequest = 0,
  onBackgroundClick,
  ariaLabel,
  describedById,
  replay = null,
  isReplayActive = false,
}: SceneMapCanvasProps) {
  const palette = useGraphPalette()
  const prefersReducedMotion = useReducedMotion()
  const graphRef = useRef<ForceGraphMethods<MapNode, MapLink> | null>(null)
  const [hoveredId, setHoveredId] = useState<number | null>(null)
  // The zoom the latest whole-map fit landed on: every marker is sized relative
  // to it. A fit to a label's artists leaves it alone, so markers grow slowly
  // with that zoom like any other. A ref, not state: it is written in the same
  // task as the fit, before the library paints the fitted frame, and only paint
  // callbacks read it.
  const openingZoomRef = useRef<number | null>(null)
  const [mapRadiiAt] = useState(createMapRadiiCache)

  // The dynamic chunk can attach the canvas AFTER the first render (cold mount),
  // so the initial fit has to depend on the attachment rather than on mount —
  // the `next/dynamic` ref gotcha the ego graph documents (PSY-1548).
  const [canvasReady, setCanvasReady] = useState(false)
  const attachGraphRef = useCallback(
    (instance: ForceGraphMethods<MapNode, MapLink> | null) => {
      graphRef.current = instance
      setCanvasReady(instance !== null)
    },
    [],
  )

  const height = graphCanvasHeight(containerWidth)

  // Render data is built ONCE per snapshot, and it is a COPY on purpose.
  // react-force-graph hands these exact objects to d3-force, which writes its
  // own bookkeeping onto them (`vx`/`vy`/`index`, and it swaps each link's
  // numeric endpoints for node references). Handing it `map.nodes` directly
  // would let the engine mutate the decoded snapshot that the list view and
  // every memo below also read.
  //
  // Deliberately NOT keyed on the palette. Rebuilding these objects on a theme
  // toggle would hand the engine an entirely new graph — a full data digest and
  // re-initialisation to change nothing but colour. The theme-dependent fill
  // lives in its own lookup below.
  //
  // The replay's reveal positions are baked in HERE, once per snapshot, rather
  // than resolved per node per frame: mapping an appear time onto the run is a
  // binary search over the bins, and the whole point of the fixed-layout design
  // is that a frame does arithmetic, not lookups. The timeline is derived from
  // the same snapshot, so this memo gains no new invalidations.
  const timeline = replay?.timeline ?? null
  const graphData = useMemo(() => {
    const bins = timeline?.bins
    // Nodes read the position the TIMELINE already computed. Recomputing it here
    // would be a second derivation of one number: the label pass reads
    // `revealByNodeId` while the dot pass reads this field, so any future change
    // to how an appear time maps onto the run would have to be made in both or a
    // name fades in on a frame its own dot does not. Edges have no such map and
    // genuinely need the search.
    const nodes: MapNode[] = map.nodes.map(node => ({
      ...node,
      fx: node.x,
      fy: node.y,
      revealAt: timeline?.revealByNodeId.get(node.id) ?? 0,
    }))
    const links: MapLink[] = map.edges.map(edge => ({
      ...edge,
      revealAt: bins ? progressAtAppear(bins, edge.appear) : 0,
    }))
    return { nodes, links }
  }, [map, timeline])

  // Node fill by id, resolved per snapshot + theme rather than per node per
  // frame: it depends only on the node's community and the palette, so
  // recomputing it inside the paint callback would be pure waste on the
  // hottest path in the component.
  const fillById = useMemo(() => {
    const fills = new Map<number, string>()
    const hubFill = clusterColor(palette, LABEL_HUB_COLOR_INDEX)
    for (const node of map.nodes) {
      fills.set(
        node.id,
        node.kind === 'label'
          ? hubFill
          : clusterColor(palette, sceneMapColorIndex(node.community, palette.chart.length)),
      )
    }
    return fills
  }, [map, palette])

  const nodeIds = useMemo(
    () => new Set(map.nodes.map(node => node.id)),
    [map],
  )
  const adjacency = useMemo(() => buildAdjacency(map.edges), [map])

  // ONE anchor lights the map, and `selectionHolds` picks it: an open hub
  // panel whose hub is on the map HOLDS the focus, and hover then only shows
  // the library's name tooltip (`escapedNameTip`).
  // This departs from the shared rule, where hover previews over a selection,
  // because this map's nodes cover nearly the whole canvas: a preview would
  // replace the selection the moment the pointer moved.
  //
  // While the panel holds, hover is not a memo input at all, so a pointer move
  // keeps every paint callback's identity and the auto-paused canvas does not
  // repaint an unchanged frame.
  //
  // `hoveredId` is still tracked, so closing the panel lights the neighbourhood
  // of the last node the library reported under the pointer, or rests the map
  // if it reported none. The library sends no hover-out when the pointer leaves
  // its canvas, so that node can be one the pointer has since left.
  const selectionHolds = selectedHubId != null && nodeIds.has(selectedHubId)
  const focusAnchorId = selectionHolds ? selectedHubId : hoveredId
  const focusedIds = useMemo(
    () =>
      resolveFocusForeground(
        adjacency,
        [focusAnchorId],
        null,
        id => nodeIds.has(id),
      ),
    [adjacency, focusAnchorId, nodeIds],
  )

  // What the camera fits when zoomed to a label: exactly the set the label's
  // selection lights, so the fitted view and the highlight are one group. Null
  // fits the whole map, as does an id this map does not draw.
  const zoomedIds = useMemo(
    () => resolveFocusForeground(adjacency, [zoomedHubId], null, id => nodeIds.has(id)),
    [adjacency, nodeIds, zoomedHubId],
  )

  const nameStyles = useMemo(() => sceneMapNameStyles(map.nodes), [map])

  // Everything about a label that does NOT depend on zoom or hover, computed
  // once per snapshot and pre-sorted by priority.
  //
  // This memo is the difference between a map that scrolls and one that does
  // not. `onRenderFramePost` runs every animation frame; building this list
  // there would allocate one object per node, sort it, and re-truncate every
  // name SIXTY TIMES A SECOND — at catalog scale, hundreds of thousands of
  // allocations per second for a result that changes only when the nightly
  // snapshot does. Per frame, only the zoom-dependent numbers are applied, and
  // only to the labels that survive the cull.
  const labelCandidates = useMemo(() => {
    const candidates: SceneMapLabelCandidate[] = []
    for (const node of map.nodes) {
      const style = nameStyles.get(node.id)
      if (!style) continue
      const isHub = node.kind === 'label'
      candidates.push({
        id: node.id,
        x: node.x,
        y: node.y,
        marker: node.kind,
        // The name only. A hub's home line would be drawn at the shared
        // caption ratio, under the 12 px floor; the hub's panel states it.
        text: truncateLabel(node.name),
        fontSize: style.fontSize,
        fontWeight: style.fontWeight,
        // Rank 0 is the most central node, and `renderGraphLabels` keeps the
        // HIGHER priority on a collision, so the rank is inverted here.
        //
        // A hub gets a large boost rather than `force`, so labels are placed
        // first without drawing through each other: the boost wins a hub its
        // cell against any artist, but cannot win the same cell twice.
        priority: isHub ? HUB_LABEL_PRIORITY_BOOST - node.rank : -node.rank,
        // A hub's name belongs to the map's orientation layer, which the growth
        // replay clears along with the hub squares themselves.
        isDecoration: isHub,
        // Baked in so the per-frame label pass reads a number off the candidate
        // instead of hashing an id into the timeline once per node per frame.
        revealAt: timeline?.revealByNodeId.get(node.id) ?? 0,
      })
    }
    // Sorted ONCE. The per-frame cull consumes this order as its tie-break, so
    // the same artists win the same cells on every frame and the labels never
    // flicker between neighbours.
    candidates.sort((a, b) => b.priority - a.priority || a.id - b.id)
    return candidates
  }, [map, nameStyles, timeline])

  // ONE value answers "is a run in flight", and every paint callback below reads
  // just this. The two props are separate for a reason: `timeline` has to be
  // available at REST so `graphData` bakes reveal positions once per snapshot
  // rather than re-digesting a 5k-node graph at the moment a run starts. But
  // nothing downstream should have to re-derive the conjunction, and the invalid
  // combination (`isReplayActive` with no `replay`) stops being expressible.
  //
  // Flipping null to object is also what forces the one repaint a run needs at
  // its start and its end: see `nodeCanvasObject`.
  const liveReplay = isReplayActive ? replay : null

  // ── Nodes ──────────────────────────────────────────────────────────────
  const nodeCanvasObject = useCallback(
    (node: MapNode, ctx: CanvasRenderingContext2D, globalScale: number) => {
      // No save/restore around the whole body, and NOT because the library
      // provides one: `paintNodes` saves once before the loop, but the default
      // `nodeCanvasObjectMode` is 'replace', whose branch restores INSIDE the
      // loop, so the first node empties the stack and every later restore is a
      // no-op. The real reason is narrower: globalAlpha is reset unconditionally
      // below, the one transform is balanced by its own save/restore, and the
      // rest of what is left behind (fillStyle, and the label square's
      // lineWidth and strokeStyle) is set afresh by every later paint that
      // reads it. Anything else added here (setLineDash, shadowBlur, textAlign,
      // filter) WILL leak into the label pass and the next frame.
      let alpha = !focusedIds || focusedIds.has(node.id) ? 1 : BACKGROUND_ALPHA

      // ── The reveal ─────────────────────────────────────────────────────
      // Alpha and RADIUS only. The position is read from the snapshot exactly
      // as it is at rest: a dot that moved would break the mental map the
      // fixed-layout design exists to preserve, and there is no simulation here
      // that could move one.
      const frame = liveReplay ? liveReplay.readFrame() : null
      const markerRadii = mapRadiiAt(globalScale, openingZoomRef.current)
      let radius = markerRadii.artist
      let fill = fillById.get(node.id) ?? palette.otherCluster
      if (frame?.active && timeline) {
        if (node.kind === 'label') {
          // Hubs are orientation, not arrivals: they fade with the label names.
          if (frame.decorationAlpha <= 0) return
          alpha *= frame.decorationAlpha
        } else {
          const reveal = replayReveal(frame.progress, node.revealAt, timeline.fadeProgress)
          if (reveal <= 0) return
          alpha *= reveal
          let scale = REPLAY_MIN_NODE_SCALE + (1 - REPLAY_MIN_NODE_SCALE) * reveal
          // A beat of primary orange on the way in, so the eye is drawn to what
          // just happened rather than having to find it in the field.
          //
          // The beat carries a SIZE overshoot as well as the hue, and that is
          // not decoration: the design tokens give `--primary` the same value as
          // `--chart-1`, so an arrival in a chart-1 community would pulse to its
          // own colour and read as nothing at all. Same reasoning the shared
          // suggested-direction affordance is documented with in `graphPalette`
          // — legibility through shape, not hue alone.
          const pulseAge = frame.progress - node.revealAt
          if (replayIsPulsingAt(pulseAge, timeline.pulseProgress)) {
            fill = palette.primary
            scale *= 1 + REPLAY_PULSE_SCALE_BOOST * (1 - pulseAge / timeline.pulseProgress)
          }
          radius *= scale
        }
      }

      ctx.globalAlpha = alpha

      if (node.kind === 'label') {
        // Hubs take the label family's own hue from the shared ramp; SHAPE, not
        // hue, is what separates them from artists.
        drawLabelSquare(ctx, node.x, node.y, markerRadii.label, fill, palette.labelHalo)
      } else {
        ctx.beginPath()
        ctx.arc(node.x, node.y, radius, 0, Math.PI * 2)
        ctx.fillStyle = fill
        ctx.fill()
        if (node.hasUpcomingShow) {
          // The shared marker's size and inset are map units, so it is drawn
          // against its reference radius and scaled to this dot.
          const markerScale = radius / UPCOMING_SHOW_REFERENCE_RADIUS
          ctx.save()
          ctx.translate(node.x, node.y)
          ctx.scale(markerScale, markerScale)
          drawUpcomingShowDot(ctx, 0, 0, UPCOMING_SHOW_REFERENCE_RADIUS)
          ctx.restore()
        }
      }

      ctx.globalAlpha = 1
    },
    [
      mapRadiiAt,
      fillById,
      palette.labelHalo,
      palette.otherCluster,
      palette.primary,
      focusedIds,
      timeline,
      // Also what forces ONE repaint when a run starts or ends.
      // `nodeCanvasObject` is the prop the library wires to `notifyRedraw`, so a
      // new identity is the only handle a component has on "draw the current
      // state once". Without this changing, the canvas would keep the last
      // replay frame on screen after settling, because auto-pause has just come
      // back on and nothing else React can see has changed.
      liveReplay,
    ],
  )

  // Hit areas follow the marker at rest, at the zoom the shadow canvas is
  // painted at. An artist's circle is twice its dot's radius, so a small dot is
  // still easy to point at; where circles overlap, the node painted later wins.
  // The snapshot lists every label after every artist, so a label's square is
  // never covered by an artist's circle. A label's square is its drawn square plus one screen px, the pad the
  // library gives its own nodes: the shadow canvas's anti-aliased rim pixels
  // carry blended colours that match no node, so without it the visible edge
  // of a square could not be pointed at.
  const nodePointerAreaPaint = useCallback(
    (node: MapNode, color: string, ctx: CanvasRenderingContext2D, globalScale: number) => {
      const markerRadii = mapRadiiAt(globalScale, openingZoomRef.current)
      ctx.beginPath()
      if (node.kind === 'label') {
        const half = markerRadii.label + LABEL_HIT_AREA_PAD_PX / globalScale
        ctx.rect(node.x - half, node.y - half, half * 2, half * 2)
      } else {
        ctx.arc(node.x, node.y, markerRadii.artist * ARTIST_HIT_RADIUS_RATIO, 0, Math.PI * 2)
      }
      ctx.fillStyle = color
      ctx.fill()
    },
    [mapRadiiAt],
  )

  // ── Labels ─────────────────────────────────────────────────────────────
  //
  // Labels are ALWAYS ON here. The zoom gate every other surface applies would
  // blank the map entirely, because a fitted whole-catalog view sits far below
  // it: this map's labels ARE its content, not a hover reward.
  const handleRenderFramePost = useCallback(
    (ctx: CanvasRenderingContext2D, globalScale: number) => {
      // The replay's label policy, resolved ONCE PER FRAME rather than per label.
      // Hub names crossfade with the hub squares; an artist's name arrives with
      // its own dot, which is what makes a run readable. Both read numbers
      // already on the candidate, so the inner loop does arithmetic and no
      // lookups.
      const frame = liveReplay?.readFrame()
      const alphaFor =
        frame?.active && timeline
          ? (candidate: SceneMapLabelCandidate) =>
              candidate.isDecoration
                ? frame.decorationAlpha
                : replayReveal(frame.progress, candidate.revealAt ?? 0, timeline.fadeProgress)
          : undefined
      renderGraphLabels(
        ctx,
        palette,
        selectSceneMapLabels(
          labelCandidates,
          globalScale,
          sceneMapMarkerRadii(globalScale, openingZoomRef.current),
          focusedIds,
          visibleWorldBounds(ctx),
          alphaFor,
        ),
      )
    },
    [labelCandidates, palette, focusedIds, liveReplay, timeline],
  )

  // ── Links ──────────────────────────────────────────────────────────────
  // The four colours an edge can ever be, resolved once per theme.
  //
  // react-force-graph calls the accessor below once per link per redraw, and it
  // then hashes what comes back to batch the strokes. Building the string in
  // the accessor meant a regex test and two string allocations per edge per
  // frame; returning one of four cached instances makes the batching cheaper
  // too, since identical strings compare by reference.
  const linkColors = useMemo(() => {
    const spokeBase = clusterColor(palette, LABEL_HUB_COLOR_INDEX)
    return {
      restSimilarity: withHexAlpha(palette.mutedForeground, EDGE_ALPHA_HEX),
      restSpoke: withHexAlpha(spokeBase, SPOKE_ALPHA_HEX),
      focusedSimilarity: withHexAlpha(palette.mutedForeground, FOCUSED_EDGE_ALPHA_HEX),
      focusedSpoke: withHexAlpha(spokeBase, FOCUSED_EDGE_ALPHA_HEX),
      dimmedSimilarity: withHexAlpha(palette.mutedForeground, DIMMED_EDGE_ALPHA_HEX),
      dimmedSpoke: withHexAlpha(spokeBase, DIMMED_EDGE_ALPHA_HEX),
    }
  }, [palette])

  // The replay's edge ramp: each kind's rest colour, stepped down to nothing.
  // Built per theme, exactly like the four above and for the same reason — the
  // accessor must return a CACHED instance or the library's stroke batching
  // degrades into one draw call per edge.
  const replayLinkColors = useMemo(() => {
    const spokeBase = clusterColor(palette, LABEL_HUB_COLOR_INDEX)
    const ramp = (base: string, restHex: string) => {
      const rest = parseInt(restHex, 16)
      return Array.from({ length: REPLAY_EDGE_ALPHA_STEPS }, (_, step) =>
        withHexAlpha(
          base,
          alphaToHex(((rest / 255) * step) / (REPLAY_EDGE_ALPHA_STEPS - 1)),
        ),
      )
    }
    return {
      similarity: ramp(palette.mutedForeground, EDGE_ALPHA_HEX),
      spoke: ramp(spokeBase, SPOKE_ALPHA_HEX),
    }
  }, [palette])

  const linkColor = useCallback(
    (link: MapLink) => {
      const isSpoke = link.kind === 'spoke'
      const frame = liveReplay ? liveReplay.readFrame() : null
      if (frame?.active && timeline) {
        const reveal = replayReveal(frame.progress, link.revealAt, timeline.fadeProgress)
        const step = Math.round(reveal * (REPLAY_EDGE_ALPHA_STEPS - 1))
        return (isSpoke ? replayLinkColors.spoke : replayLinkColors.similarity)[step]
      }
      if (!focusedIds) return isSpoke ? linkColors.restSpoke : linkColors.restSimilarity
      // Both endpoints in the focused set = a connection INSIDE the
      // neighbourhood; anything else recedes with the rest of the background.
      const inFocus =
        focusedIds.has(endpointId(link.source)) && focusedIds.has(endpointId(link.target))
      if (inFocus) return isSpoke ? linkColors.focusedSpoke : linkColors.focusedSimilarity
      return isSpoke ? linkColors.dimmedSpoke : linkColors.dimmedSimilarity
    },
    [linkColors, focusedIds, liveReplay, replayLinkColors, timeline],
  )

  // An edge whose reveal has not started is not drawn at all, rather than
  // stroked at alpha 0. Early in a run that is most of the catalog's twenty
  // thousand lines, and the library evaluates this before it does any geometry.
  const linkVisibility = useCallback(
    (link: MapLink) => {
      if (!liveReplay) return true
      const frame = liveReplay.readFrame()
      if (!frame.active) return true
      return link.revealAt <= frame.progress
    },
    [liveReplay],
  )

  // ── Interaction ────────────────────────────────────────────────────────
  const handleNodeClick = useCallback(
    (node: MapNode) => {
      if (node.kind === 'label') onSelectHub(node)
      else onSelectArtist(node)
    },
    [onSelectArtist, onSelectHub],
  )

  const handleNodeHover = useCallback((node: MapNode | null) => {
    setHoveredId(node?.id ?? null)
  }, [])

  // The camera's two moves: the opening fit of the whole map, and the fit to a
  // label's artists (`zoomedIds`) and back. Calling zoomToFit is a DOM side
  // effect, which is what an effect is for.
  //
  // The opening fit runs whenever the canvas, the map or the canvas size is new,
  // and is instant (duration 0): a map that flies in from an arbitrary engine
  // scale is motion for its own sake, and the layout is already final. Its zoom
  // is the opening view every marker is sized against; with a zero duration the
  // library applies the zoom synchronously, so it is read back here, before the
  // fitted frame is painted. A label named at that moment (a direct link, a
  // resize while zoomed) is then fitted at once too, so the page opens on it.
  // `canvasReady` is the dependency that makes this fire on a COLD mount, where
  // the dynamic chunk attaches the canvas after the first render; without it
  // the effect runs once against a null ref and the map keeps the engine's own
  // scale (the PSY-1548 gotcha).
  //
  // Otherwise only a change of `zoomedHubId` or `zoomRequest` on the same
  // canvas, map and size moves the camera: it glides to the fit, or jumps under
  // reduced motion. The library paints a camera move only while its animation
  // loop runs, so the loop is resumed first (it can come back dead after a
  // remount; resuming is idempotent).
  const fittedRef = useRef<{
    graph: ForceGraphMethods<MapNode, MapLink>
    map: SceneMap
    width: number
    height: number
    zoomedHubId: number | null
    zoomRequest: number
  } | null>(null)
  useEffect(() => {
    const graph = canvasReady ? graphRef.current : null
    if (!graph) {
      fittedRef.current = null
      return
    }
    const fitted = fittedRef.current
    const isNewView =
      fitted === null ||
      fitted.graph !== graph ||
      fitted.map !== map ||
      fitted.width !== containerWidth ||
      fitted.height !== height
    if (!isNewView && fitted.zoomedHubId === zoomedHubId && fitted.zoomRequest === zoomRequest) return
    fittedRef.current = { graph, map, width: containerWidth, height, zoomedHubId, zoomRequest }

    if (isNewView) {
      graph.zoomToFit(0, ZOOM_FIT_PADDING)
      openingZoomRef.current = graph.zoom()
      if (!zoomedIds) return
    }
    const ms = isNewView || prefersReducedMotion ? 0 : LABEL_ZOOM_GLIDE_MS
    if (!isNewView) graph.resumeAnimation()
    graph.zoomToFit(ms, ZOOM_FIT_PADDING, zoomedIds ? node => zoomedIds.has(node.id) : undefined)
  }, [canvasReady, map, containerWidth, height, zoomedHubId, zoomRequest, zoomedIds, prefersReducedMotion])

  // A run needs the library's animation loop to actually be running. It normally
  // is — but PSY-1235 measured it coming back DEAD after an App Router back-nav
  // remount, and a replay on a dead loop is a frozen empty map with a scrubber
  // ticking beside it. Resuming is idempotent, and this is the only surface that
  // depends on the loop rather than on repaint-on-change.
  useEffect(() => {
    if (liveReplay) graphRef.current?.resumeAnimation()
  }, [liveReplay])

  return (
    <div
      className="w-full overflow-hidden rounded-lg"
      style={{ height }}
      role="img"
      aria-label={ariaLabel}
      aria-describedby={describedById}
    >
      <ForceGraph2D
        ref={attachGraphRef}
        graphData={
          graphData as unknown as React.ComponentProps<typeof ForceGraph2D>['graphData']
        }
        width={containerWidth}
        height={height}
        nodeId="id"
        nodeCanvasObject={nodeCanvasObject}
        nodePointerAreaPaint={nodePointerAreaPaint}
        onNodeClick={handleNodeClick}
        onNodeHover={handleNodeHover}
        nodeLabel={escapedNameTip}
        onBackgroundClick={onBackgroundClick}
        linkSource="source"
        linkTarget="target"
        linkColor={linkColor}
        linkVisibility={linkVisibility}
        linkWidth={LINK_WIDTH_PX}
        linkLabel={noLinkTip}
        // THE ONE THING THAT MAKES A RUN ANIMATE. With auto-pause on (the
        // default) the canvas repaints only when something React-visible
        // changes or the visitor pans — and the replay's clock is deliberately
        // invisible to React, so every frame would draw the same picture. It is
        // switched back on the moment a run ends, because at rest a
        // continuously redrawing whole-catalog canvas is a battery bug.
        autoPauseRedraw={liveReplay === null}
        onRenderFramePost={handleRenderFramePost}
        // ZERO client simulation — the whole point of the nightly snapshot.
        // Every node is pinned, so even a stray tick could not move anything,
        // but the engine is switched off rather than merely constrained: this
        // is the surface where the node count makes a warmup measurable.
        warmupTicks={0}
        cooldownTicks={0}
        minZoom={0.1}
        maxZoom={12}
        enableNodeDrag={false}
        backgroundColor="transparent"
      />
    </div>
  )
}

/**
 * The graph-space rectangle currently on screen, read back from the canvas.
 *
 * Inside a render-frame hook the ctx transform IS the graph transform (pan +
 * zoom + device pixel ratio), so inverting it maps the canvas corners to world
 * coordinates without duplicating the camera maths. Returns null if the browser
 * cannot invert it, which the label pass reads as "no viewport bound" and
 * degrades to the grid and the cap alone.
 */
function visibleWorldBounds(ctx: CanvasRenderingContext2D): WorldBounds | null {
  let minX: number
  let maxX: number
  let minY: number
  let maxY: number
  // The WHOLE read is guarded, not just the inversion. This runs inside a
  // render-frame callback, where an exception would kill the frame loop rather
  // than surface anywhere useful — and it touches three separate optional
  // platform APIs (getTransform, DOMMatrix.inverse, transformPoint). Returning
  // null degrades to "no viewport bound", which the label pass handles.
  // Plain point literals rather than `new DOMPoint(...)`: transformPoint takes
  // a DOMPointInit, so this needs no constructor that a runtime might lack.
  try {
    const transform = ctx.getTransform?.()
    if (!transform) return null
    const inverse = transform.inverse()
    const topLeft = inverse.transformPoint({ x: 0, y: 0 })
    const bottomRight = inverse.transformPoint({
      x: ctx.canvas.width,
      y: ctx.canvas.height,
    })
    minX = Math.min(topLeft.x, bottomRight.x)
    maxX = Math.max(topLeft.x, bottomRight.x)
    minY = Math.min(topLeft.y, bottomRight.y)
    maxY = Math.max(topLeft.y, bottomRight.y)
  } catch {
    return null
  }
  if (!Number.isFinite(minX) || !Number.isFinite(minY)) return null
  if (!Number.isFinite(maxX) || !Number.isFinite(maxY)) return null
  // A margin, so a label anchored just off-screen still draws the part of
  // itself that reaches into view instead of popping in at the edge.
  const marginX = (maxX - minX) * VIEWPORT_CULL_MARGIN
  const marginY = (maxY - minY) * VIEWPORT_CULL_MARGIN
  return {
    minX: minX - marginX,
    maxX: maxX + marginX,
    minY: minY - marginY,
    maxY: maxY + marginY,
  }
}
