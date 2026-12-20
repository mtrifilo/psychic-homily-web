import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { renderWithProviders } from '@/test/utils'

// The graph library is replaced by a stub that records the props it is handed
// and the forces the view registers on it, so the layout forces and the paint
// callbacks can be exercised directly. The view holds its nodes back from the
// library until a canvas exists, so the stub renders one.
const h = vi.hoisted(() => {
  const forces = new Map<string, unknown>()
  return {
    forces,
    graph: {
      pauseAnimation: () => {},
      resumeAnimation: () => {},
      d3Force: (name: string, force?: unknown) => {
        if (force !== undefined) forces.set(name, force)
        return undefined
      },
      d3ReheatSimulation: () => {},
      zoomToFit: () => {},
      zoom: () => 1,
      centerAt: () => ({ x: 0, y: 0 }),
      getGraphBbox: () => ({ x: [-100, 100], y: [-100, 100] }),
    },
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    props: { value: null as any },
  }
})

vi.mock('next/dynamic', async () => {
  const React = await import('react')
  return {
    default: () =>
      React.forwardRef(function ForceGraph2DStub(
        props: Record<string, unknown>,
        ref: React.Ref<unknown>,
      ) {
        React.useImperativeHandle(ref, () => h.graph)
        React.useEffect(() => {
          h.props.value = props
        })
        return React.createElement('canvas', { 'data-testid': 'stub-canvas' })
      }),
  }
})

import {
  ForceGraphView,
  type GraphCluster,
  type GraphLink,
  type GraphNode,
} from './ForceGraphView'
import { edgeLineDash } from './edgeGrammar'
import { LABEL_HUB_ENTITY_TYPE, LABEL_HUB_SPOKE_EDGE_TYPE } from './labelHub'

// The theme's muted foreground, set on the page so the palette reads it.
const MUTED = '#123456'

const HUB = 100
const clusters: GraphCluster[] = [
  { id: 'a', label: 'Around A', size: 3, color_index: 0 },
  { id: 'b', label: 'Around B', size: 1, color_index: 1 },
]
const nodes: GraphNode[] = [
  { id: HUB, name: 'Hub Records', slug: 'hub-records', upcoming_show_count: 0, entity_type: LABEL_HUB_ENTITY_TYPE },
  { id: 1, name: 'One', slug: 'one', upcoming_show_count: 0, cluster_id: 'a' },
  { id: 2, name: 'Two', slug: 'two', upcoming_show_count: 0, cluster_id: 'a' },
  { id: 3, name: 'Three', slug: 'three', upcoming_show_count: 0, cluster_id: 'a' },
  { id: 4, name: 'Four', slug: 'four', upcoming_show_count: 0, cluster_id: 'b' },
]
const links: GraphLink[] = [
  ...[1, 2, 3, 4].map(id => ({ source_id: HUB, target_id: id, type: LABEL_HUB_SPOKE_EDGE_TYPE })),
  { source_id: 1, target_id: 2, type: '' },
  { source_id: 2, target_id: 4, type: 'shared_bills', is_cross_cluster: true },
]

type Force = (alpha: number) => void
interface EngineNode { id: number; x?: number; y?: number }
interface EngineLink { type: string; source: number; target: number; is_cross_cluster: boolean }

function render(labelRosterStyle?: boolean) {
  renderWithProviders(
    <ForceGraphView
      nodes={nodes}
      links={links}
      clusters={clusters}
      containerWidth={1024}
      ariaLabel="test graph"
      onNodeClick={() => {}}
      labelRosterStyle={labelRosterStyle}
    />,
  )
}

function engineNodes(): EngineNode[] {
  return h.props.value.graphData.nodes
}

function engineLinks(): EngineLink[] {
  return h.props.value.graphData.links
}

function placeAllAt(x: number, y: number) {
  engineNodes().forEach((node, i) => {
    node.x = x + i
    node.y = y + i * 2
  })
}

function paintHulls() {
  const ctx = {
    beginPath: vi.fn(),
    moveTo: vi.fn(),
    lineTo: vi.fn(),
    closePath: vi.fn(),
    arc: vi.fn(),
    fill: vi.fn(),
    fillStyle: '',
  }
  h.props.value.linkCanvasObject(engineLinks()[0], ctx, 0.5)
  return ctx
}

const spoke = () => engineLinks().find(link => link.type === LABEL_HUB_SPOKE_EDGE_TYPE)!
const tie = () => engineLinks().find(link => link.type === '')!
const typed = () => engineLinks().find(link => link.type === 'shared_bills')!

describe('ForceGraphView label-roster style', () => {
  beforeEach(() => {
    h.forces.clear()
    h.props.value = null
    document.documentElement.style.setProperty('--muted-foreground', MUTED)
  })
  afterEach(() => {
    document.documentElement.style.removeProperty('--muted-foreground')
  })

  describe('off (every other graph)', () => {
    beforeEach(() => render())

    it('still pulls clustered nodes toward their centroid and leaves out the recentre force', () => {
      placeAllAt(0, 0)
      const before = engineNodes().find(n => n.id === 1)!.x!
      ;(h.forces.get('clusterX') as Force)(1)
      expect(engineNodes().find(n => n.id === 1)!.x).not.toBe(before)
      expect(h.forces.get('recenter')).toBeNull()
    })

    it('still draws the cluster hulls', () => {
      placeAllAt(0, 0)
      expect(paintHulls().fill).toHaveBeenCalled()
    })

    it('still draws a spoke dashed in the label colour with its tip', () => {
      const { linkColor, linkLineDash, linkLabel } = h.props.value
      expect(linkLineDash(spoke()).length).toBeGreaterThan(0)
      expect(linkLabel(spoke())).toBe('On label')
      expect(linkColor(spoke()).startsWith(MUTED)).toBe(false)
    })
  })

  describe('on (a label’s own graph)', () => {
    beforeEach(() => render(true))

    it('does not pull clustered nodes, and recentres instead', () => {
      placeAllAt(0, 0)
      const before = engineNodes().map(n => n.x)
      ;(h.forces.get('clusterX') as Force)(1)
      ;(h.forces.get('clusterY') as Force)(1)
      expect(engineNodes().map(n => n.x)).toEqual(before)
      expect(typeof h.forces.get('recenter')).toBe('function')
    })

    it('draws no hulls', () => {
      placeAllAt(0, 0)
      const ctx = paintHulls()
      expect(ctx.fill).not.toHaveBeenCalled()
      expect(ctx.arc).not.toHaveBeenCalled()
    })

    it('still colours nodes by cluster', () => {
      const fills: string[] = []
      const ctx = new Proxy(
        { set fillStyle(value: string) { fills.push(value) } } as Record<string, unknown>,
        { get: (target, key) => (key in target ? target[key as string] : () => {}) },
      )
      const one = engineNodes().find(n => n.id === 1)!
      const four = engineNodes().find(n => n.id === 4)!
      h.props.value.nodeCanvasObject(one, ctx, 1)
      const oneFill = fills[0]
      fills.length = 0
      h.props.value.nodeCanvasObject(four, ctx, 1)
      expect(oneFill).toBeTruthy()
      expect(fills[0]).not.toBe(oneFill)
    })

    it('draws a spoke as a faint solid grey line with no tip', () => {
      const { linkColor, linkLineDash, linkLabel, linkWidth } = h.props.value
      expect(linkColor(spoke())).toBe(`${MUTED}2e`)
      expect(linkLineDash(spoke())).toEqual([])
      expect(linkWidth(spoke())).toBe(1.5)
      expect(linkLabel(spoke())).toBe('')
    })

    it('leaves every other link as it was', () => {
      const { linkColor, linkLineDash, linkLabel, linkWidth } = h.props.value
      expect(linkColor(tie())).toBe('rgba(148, 163, 184, 0.6)')
      expect(linkWidth(tie())).toBe(1.1)
      expect(linkLabel(tie())).toBe('')
      expect(linkLabel(typed())).not.toBe('')
      expect(linkLineDash(typed())).toEqual(edgeLineDash('shared_bills'))
    })
  })
})
