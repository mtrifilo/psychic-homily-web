import { describe, expect, it } from 'vitest'

import {
  LABEL_HUB_ENTITY_TYPE,
  LABEL_HUB_SPOKE_EDGE_TYPE,
} from '@/components/graph/labelHub'

import {
  buildLabelGraph,
  findLabelHub,
  hasLabelGraph,
  labelGraphCountLine,
  labelGraphTally,
  toLabelGraphView,
} from './labelGraph'
import type { SceneMap, SceneMapEdge, SceneMapNode } from './sceneMap'

function artist(id: number, name: string, community: number, rank = id): SceneMapNode {
  return {
    id,
    kind: 'artist',
    name,
    slug: name.toLowerCase().replace(/\s+/g, '-'),
    x: 0,
    y: 0,
    community,
    degree: 1,
    rank,
    hasUpcomingShow: id === 3,
    hasPlayableAudio: id === 2,
    homeCaption: null,
    appear: 0,
  }
}

function hub(id: number, name: string, slug: string): SceneMapNode {
  return {
    id,
    kind: 'label',
    name,
    slug,
    x: 0,
    y: 0,
    community: -1,
    degree: 0,
    rank: 99,
    hasUpcomingShow: false,
    hasPlayableAudio: false,
    homeCaption: 'New York, NY',
    appear: 0,
  }
}

function edge(source: number, target: number, kind: SceneMapEdge['kind'] = 'similarity'): SceneMapEdge {
  return { source, target, kind, appear: 0 }
}

const MATADOR = 2_000_000_001
const TINY = 2_000_000_002

// Matador reaches four artists (1 to 4). Artists 1 and 2 are tied, 2 and 3 are
// tied across neighbourhoods, 3 and 5 are tied but 5 is not on the label, and
// artist 4 is tied to nobody on the label. A second hub reaches only two.
function fixtureMap(): SceneMap {
  const nodes = [
    artist(1, 'Kurt Vile', 10, 0),
    artist(2, 'Cat Power', 10, 2),
    artist(3, 'Liz Phair', 11, 1),
    artist(4, 'Pavement', -1, 3),
    artist(5, 'Not On Label', 11, 4),
    hub(MATADOR, 'Matador Records', 'matador-records'),
    hub(TINY, 'Tiny Label', 'tiny-label'),
  ]
  const edges = [
    edge(1, 2),
    edge(2, 3),
    edge(3, 5),
    edge(1, MATADOR, 'spoke'),
    edge(2, MATADOR, 'spoke'),
    edge(3, MATADOR, 'spoke'),
    edge(4, MATADOR, 'spoke'),
    edge(5, TINY, 'spoke'),
    edge(4, TINY, 'spoke'),
    // A line between two hubs is not an artist on either.
    edge(MATADOR, TINY, 'spoke'),
  ]
  return {
    nodes,
    edges,
    regions: [
      { community: 10, label: 'Around Kurt Vile', memberCount: 2, hull: [], captionAnchor: null },
    ],
    artistCount: 5,
    labelCount: 2,
    isolateCount: 0,
    lastMapped: new Date('2026-12-18T04:00:00Z'),
    epoch: new Date('2020-01-01T00:00:00Z'),
  }
}

describe('findLabelHub', () => {
  it('finds a hub by its label slug', () => {
    expect(findLabelHub(fixtureMap(), 'matador-records')?.id).toBe(MATADOR)
  })

  it('does not take an artist whose slug matches', () => {
    expect(findLabelHub(fixtureMap(), 'kurt-vile')).toBeNull()
  })

  it('returns null for a slug the map has no hub for', () => {
    expect(findLabelHub(fixtureMap(), 'merge-records')).toBeNull()
  })
})

describe('buildLabelGraph', () => {
  it('takes the hub, the artists its spokes reach, and only the ties among them', () => {
    const graph = buildLabelGraph(fixtureMap(), 'matador-records')
    expect(graph?.hub.id).toBe(MATADOR)
    // Most central first.
    expect(graph?.artists.map(a => a.id)).toEqual([1, 3, 2, 4])
    // 3-5 leaves the label; the hub-to-hub line is not an artist tie.
    expect(graph?.ties.map(t => [t.source, t.target])).toEqual([
      [1, 2],
      [2, 3],
    ])
  })

  it('gives no graph to a hub that reaches fewer than three artists', () => {
    expect(buildLabelGraph(fixtureMap(), 'tiny-label')).toBeNull()
    expect(hasLabelGraph(fixtureMap(), findLabelHub(fixtureMap(), 'tiny-label')!)).toBe(false)
  })

  it('gives no graph to a slug that is not a hub on the map', () => {
    expect(buildLabelGraph(fixtureMap(), 'not-a-label')).toBeNull()
  })

  it('says a hub with three or more artists has a graph', () => {
    const map = fixtureMap()
    expect(hasLabelGraph(map, findLabelHub(map, 'matador-records')!)).toBe(true)
  })
})

describe('labelGraphCountLine', () => {
  it('reads N of M when the roster is larger than the map', () => {
    expect(labelGraphCountLine(134, 273)).toBe('134 of 273 artists are on the map')
  })

  it('still reads correctly when the two numbers are equal', () => {
    expect(labelGraphCountLine(43, 43)).toBe('43 of 43 artists are on the map')
  })

  it('states the map count alone while the roster size is unknown', () => {
    expect(labelGraphCountLine(134, undefined)).toBe('134 artists on the map')
    expect(labelGraphCountLine(134, null)).toBe('134 artists on the map')
  })

  it('states the map count alone when the roster is smaller than the map', () => {
    expect(labelGraphCountLine(134, 120)).toBe('134 artists on the map')
  })

  it('groups thousands', () => {
    expect(labelGraphCountLine(134, 1273)).toBe('134 of 1,273 artists are on the map')
  })
})

describe('labelGraphTally', () => {
  it('counts the artists and the connections between them', () => {
    const graph = buildLabelGraph(fixtureMap(), 'matador-records')!
    expect(labelGraphTally(graph)).toBe('4 artists · 2 connections between them')
  })

  it('says one connection in the singular', () => {
    const graph = buildLabelGraph(fixtureMap(), 'matador-records')!
    expect(labelGraphTally({ ...graph, ties: graph.ties.slice(0, 1) })).toBe(
      '4 artists · 1 connection between them',
    )
  })
})

describe('toLabelGraphView', () => {
  const map = fixtureMap()
  const graph = buildLabelGraph(map, 'matador-records')!
  const view = toLabelGraphView(graph, map.regions, 8)

  it('draws the hub as a label hub with no cluster', () => {
    const hubNode = view.nodes.find(n => n.id === MATADOR)
    expect(hubNode?.entity_type).toBe(LABEL_HUB_ENTITY_TYPE)
    expect(hubNode?.cluster_id).toBeUndefined()
  })

  it('keeps each artist in its whole-map neighbourhood, coloured as the map colours it', () => {
    expect(view.clusters).toEqual([
      { id: 'community-10', label: 'Around Kurt Vile', size: 2, color_index: 2 },
      { id: 'community-11', label: 'Elsewhere on the map', size: 1, color_index: 3 },
    ])
    expect(view.nodes.find(n => n.id === 1)?.cluster_id).toBe('community-10')
    // An artist in no community carries no cluster and draws in the neutral grey.
    expect(view.nodes.find(n => n.id === 4)?.cluster_id).toBeUndefined()
  })

  it('carries the playable flag and never invents an upcoming-show count', () => {
    expect(view.nodes.find(n => n.id === 2)?.has_playable_audio).toBe(true)
    expect(view.nodes.every(n => n.upcoming_show_count === 0)).toBe(true)
  })

  it('draws a spoke to every artist and the ties untyped', () => {
    const spokes = view.links.filter(l => l.type === LABEL_HUB_SPOKE_EDGE_TYPE)
    expect(spokes.map(l => l.target_id).sort()).toEqual([1, 2, 3, 4])
    expect(spokes.every(l => l.source_id === MATADOR)).toBe(true)
    const ties = view.links.filter(l => l.type !== LABEL_HUB_SPOKE_EDGE_TYPE)
    expect(ties).toEqual([
      { source_id: 1, target_id: 2, type: '', is_cross_cluster: false },
      { source_id: 2, target_id: 3, type: '', is_cross_cluster: true },
    ])
  })
})
