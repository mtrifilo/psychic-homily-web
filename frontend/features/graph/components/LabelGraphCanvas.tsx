'use client'

/**
 * The canvas of a label's own graph: the hub in the middle, its artists on
 * spokes around it, and the ties among them, drawn by the shared graph view.
 *
 * The view is split into its own chunk: most visits to /graph never open a
 * label's graph, so the whole map's first load does not carry it.
 */

import { useCallback, useMemo } from 'react'

import { GraphSkeleton } from '@/components/graph/GraphSkeleton'
import { GRAPH_BOX_HEIGHT_CLASS } from '@/components/graph/GraphStateCard'
import type { GraphNode } from '@/components/graph/ForceGraphView'
import { CHART_TOKEN_COUNT } from '@/components/graph/graphPalette'
import { TOOL_LABEL_TIERS } from '@/components/graph/graphLabels'
import { isLabelHubNode } from '@/components/graph/labelHub'
import { createLazyForceGraphView } from '@/components/graph/lazyForceGraphView'

import type { GraphAnchor } from '../graphAnchor'
import { toLabelGraphView, type LabelGraph } from '../labelGraph'
import type { SceneMapRegion } from '../sceneMap'

const ForceGraphView = createLazyForceGraphView(
  <GraphSkeleton className={GRAPH_BOX_HEIGHT_CLASS} />,
)

export interface LabelGraphCanvasProps {
  graph: LabelGraph
  /** The whole map's regions, which name each artist's neighbourhood. */
  regions: readonly SceneMapRegion[]
  containerWidth: number
  /** The selected artist, whose neighbourhood stays lit; null for none. */
  focusNodeId: number | null
  onSelectArtist: (artist: GraphAnchor) => void
  onSelectHub: () => void
  onBackgroundClick: () => void
}

export function LabelGraphCanvas({
  graph,
  regions,
  containerWidth,
  focusNodeId,
  onSelectArtist,
  onSelectHub,
  onBackgroundClick,
}: LabelGraphCanvasProps) {
  const view = useMemo(
    () => toLabelGraphView(graph, regions, CHART_TOKEN_COUNT),
    [graph, regions],
  )

  const handleNodeClick = useCallback(
    (node: GraphNode) => {
      if (isLabelHubNode(node)) {
        onSelectHub()
        return
      }
      onSelectArtist({ id: node.id, slug: node.slug, name: node.name })
    },
    [onSelectArtist, onSelectHub],
  )

  return (
    <ForceGraphView
      nodes={view.nodes}
      links={view.links}
      clusters={view.clusters}
      containerWidth={containerWidth}
      labelTiers={TOOL_LABEL_TIERS}
      ariaLabel={`The artists on ${graph.hub.name} and the connections between them. Use the Browse connections list below to select an artist.`}
      onNodeClick={handleNodeClick}
      onBackgroundClick={onBackgroundClick}
      focusNodeId={focusNodeId}
      labelRosterStyle
    />
  )
}
