/**
 * A label's own graph, cut out of the whole map's snapshot: the label's hub,
 * the artists its spokes reach, and the ties among those artists.
 *
 * Built in the browser from the map `/graph` has already loaded, so only the
 * labels drawn on the map as hubs have one. Pure and framework-free, so the
 * cut is unit-tested rather than read off a canvas.
 */

import type { GraphCluster, GraphLink, GraphNode } from '@/components/graph/ForceGraphView'
import {
  LABEL_HUB_ENTITY_TYPE,
  LABEL_HUB_SPOKE_EDGE_TYPE,
} from '@/components/graph/labelHub'

import {
  sceneMapColorIndex,
  type SceneMap,
  type SceneMapEdge,
  type SceneMapNode,
  type SceneMapRegion,
} from './sceneMap'

/** A label with fewer artists on the map than this has no graph of its own. */
export const LABEL_GRAPH_MIN_ARTISTS = 3

export interface LabelGraph {
  hub: SceneMapNode
  /** The artists the hub's spokes reach, most central first. */
  artists: SceneMapNode[]
  /** Map edges whose two ends are both among `artists`. */
  ties: SceneMapEdge[]
}

/** The hub drawn for the label with this slug, or null when the map has none. */
export function findLabelHub(map: SceneMap, slug: string): SceneMapNode | null {
  return map.nodes.find(node => node.kind === 'label' && node.slug === slug) ?? null
}

/**
 * The label's own graph, or null when the map draws no hub for `slug` or the
 * hub reaches fewer than `LABEL_GRAPH_MIN_ARTISTS` artists.
 *
 * Every edge at a hub is a spoke to one of its artists, so the artist set is
 * read off the hub's edges; an edge at a hub that ends on another hub is not
 * an artist and is left out.
 */
export function buildLabelGraph(map: SceneMap, slug: string): LabelGraph | null {
  const hub = findLabelHub(map, slug)
  if (!hub) return null

  const artists = rosterOf(map, hub)
  if (artists.length < LABEL_GRAPH_MIN_ARTISTS) return null

  const artistIds = new Set(artists.map(artist => artist.id))
  const ties = map.edges.filter(edge => artistIds.has(edge.source) && artistIds.has(edge.target))
  artists.sort((a, b) => a.rank - b.rank || a.name.localeCompare(b.name))
  return { hub, artists, ties }
}

/** Whether the map can draw this hub's own graph. */
export function hasLabelGraph(map: SceneMap, hub: SceneMapNode): boolean {
  return hub.kind === 'label' && rosterOf(map, hub).length >= LABEL_GRAPH_MIN_ARTISTS
}

/** The artists at the other end of the hub's edges, in map order. */
function rosterOf(map: SceneMap, hub: SceneMapNode): SceneMapNode[] {
  const neighbourIds = new Set<number>()
  for (const edge of map.edges) {
    if (edge.source === hub.id) neighbourIds.add(edge.target)
    else if (edge.target === hub.id) neighbourIds.add(edge.source)
  }
  return map.nodes.filter(node => node.kind === 'artist' && neighbourIds.has(node.id))
}

/**
 * The count line under the label's name: how many of the label's artists the
 * graph shows, out of the label's whole roster.
 *
 * `rosterSize` is the label record's `artist_count`. When it is unknown, or
 * smaller than the count on the map (the snapshot is nightly, the roster is
 * live), the line states the map's count alone rather than a fraction that
 * reads as nonsense.
 */
export function labelGraphCountLine(onMap: number, rosterSize?: number | null): string {
  if (rosterSize == null || rosterSize < onMap) {
    return `${onMap.toLocaleString()} ${onMap === 1 ? 'artist' : 'artists'} on the map`
  }
  return `${onMap.toLocaleString()} of ${rosterSize.toLocaleString()} artists ${
    onMap === 1 ? 'is' : 'are'
  } on the map`
}

/** The label graph's footer tally: its artists and the ties among them. */
export function labelGraphTally(graph: LabelGraph): string {
  const artists = graph.artists.length
  const ties = graph.ties.length
  return `${artists.toLocaleString()} ${artists === 1 ? 'artist' : 'artists'} · ${ties.toLocaleString()} ${
    ties === 1 ? 'connection' : 'connections'
  } between them`
}

/** The region caption used for artists whose community has no region entry. */
const UNREGIONED_CLUSTER_LABEL = 'Elsewhere on the map'

function clusterIdForCommunity(community: number): string {
  return `community-${community}`
}

export interface LabelGraphView {
  nodes: GraphNode[]
  links: GraphLink[]
  clusters: GraphCluster[]
}

/**
 * The label graph in the shared graph view's payload shape.
 *
 * Each artist keeps its whole-map neighbourhood: one cluster per community,
 * coloured by the same `sceneMapColorIndex` the whole map uses, so an artist
 * is the same colour on both. The hub carries no cluster, as on every graph.
 * Drawn in the view's label-roster style, a cluster only colours its nodes.
 *
 * Spokes take the shared label-hub edge type, which the view needs to lay out
 * the ring and to keep the hub; the roster style draws them faint, with no
 * tip. Ties between artists carry no type: the map does not know why two
 * artists are tied, and an untyped link draws plain and shows no tip.
 *
 * `upcoming_show_count` is 0 on every node: the map knows only whether an
 * artist has an upcoming show, not how many, and the view prints the number.
 */
export function toLabelGraphView(
  graph: LabelGraph,
  regions: readonly SceneMapRegion[],
  rampSize: number,
): LabelGraphView {
  const regionLabels = new Map<number, string>()
  for (const region of regions) regionLabels.set(region.community, region.label)

  const clusterSizes = new Map<number, number>()
  for (const artist of graph.artists) {
    if (artist.community < 0) continue
    clusterSizes.set(artist.community, (clusterSizes.get(artist.community) ?? 0) + 1)
  }
  const clusters: GraphCluster[] = [...clusterSizes.entries()]
    .sort(([a], [b]) => a - b)
    .map(([community, size]) => ({
      id: clusterIdForCommunity(community),
      label: regionLabels.get(community) ?? UNREGIONED_CLUSTER_LABEL,
      size,
      color_index: sceneMapColorIndex(community, rampSize),
    }))

  const nodes: GraphNode[] = [
    {
      id: graph.hub.id,
      name: graph.hub.name,
      slug: graph.hub.slug,
      entity_type: LABEL_HUB_ENTITY_TYPE,
      upcoming_show_count: 0,
    },
    ...graph.artists.map(artist => ({
      id: artist.id,
      name: artist.name,
      slug: artist.slug,
      upcoming_show_count: 0,
      has_playable_audio: artist.hasPlayableAudio,
      cluster_id: artist.community >= 0 ? clusterIdForCommunity(artist.community) : undefined,
    })),
  ]

  const communityById = new Map<number, number>()
  for (const artist of graph.artists) communityById.set(artist.id, artist.community)
  const links: GraphLink[] = [
    ...graph.artists.map(artist => ({
      source_id: graph.hub.id,
      target_id: artist.id,
      type: LABEL_HUB_SPOKE_EDGE_TYPE,
    })),
    ...graph.ties.map(tie => ({
      source_id: tie.source,
      target_id: tie.target,
      type: '',
      is_cross_cluster: communityById.get(tie.source) !== communityById.get(tie.target),
    })),
  ]

  return { nodes, links, clusters }
}
