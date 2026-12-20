import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { renderWithProviders } from '@/test/utils'

// The graph library writes a node's hover tip into the page as HTML. jsdom
// cannot run the library, so it is replaced by a stub that records the props it
// is handed, and the tests resolve the tip as the library does on the node
// objects the shared view hands it. The view's lazy wrapper is replaced by the
// view itself, so the stub sits under the real view.
const h = vi.hoisted(() => ({
  graph: {
    pauseAnimation: vi.fn(),
    resumeAnimation: vi.fn(),
    d3Force: vi.fn(),
    d3ReheatSimulation: vi.fn(),
    zoomToFit: vi.fn(),
    zoom: vi.fn(() => 1),
    centerAt: vi.fn(() => ({ x: 0, y: 0 })),
    getGraphBbox: vi.fn(() => ({ x: [-100, 100], y: [-100, 100] })),
  },
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  props: { value: null as any },
}))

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

vi.mock('@/components/graph/lazyForceGraphView', async () => {
  const { ForceGraphView } = await import('@/components/graph/ForceGraphView')
  return { createLazyForceGraphView: () => ForceGraphView }
})

import { libraryNodeTip, parsedAsHtml } from '@/components/graph/test-helpers'

import type { LabelGraph } from '../labelGraph'
import type { SceneMapNode } from '../sceneMap'
import { LabelGraphCanvas } from './LabelGraphCanvas'
import {
  DIMMED_EDGE_ALPHA_HEX,
  EDGE_ALPHA_HEX,
  FOCUSED_EDGE_ALPHA_HEX,
} from './SceneMapCanvas'

const MARKUP = '<img src=x onerror=alert(1)>'
const AMPERSAND = 'Belle & Sebastian'
const HUB_ID = 2_000_000_001

function mapNode(id: number, name: string, kind: SceneMapNode['kind'] = 'artist'): SceneMapNode {
  return {
    id,
    kind,
    name,
    slug: `node-${id}`,
    x: 0,
    y: 0,
    community: kind === 'label' ? -1 : 4,
    degree: 1,
    rank: id,
    hasUpcomingShow: false,
    hasPlayableAudio: false,
    homeCaption: null,
    appear: 0,
  }
}

const graph: LabelGraph = {
  hub: mapNode(HUB_ID, `${MARKUP} & Co`, 'label'),
  artists: [mapNode(1, MARKUP), mapNode(2, AMPERSAND), mapNode(3, 'Liz Phair')],
  ties: [{ source: 1, target: 2, kind: 'similarity', appear: 0 }],
}

const nodeTip = (id: number) => libraryNodeTip(h.props.value, id)

describe('LabelGraphCanvas node hover tip', () => {
  beforeEach(() => {
    h.props.value = null
    renderWithProviders(
      <LabelGraphCanvas
        graph={graph}
        regions={[]}
        containerWidth={1024}
        focusNodeId={null}
        onSelectArtist={() => {}}
        onSelectHub={() => {}}
        onBackgroundClick={() => {}}
      />,
    )
  })

  it('hands the library the hub and every artist', () => {
    const ids = h.props.value.graphData.nodes.map((d: { id: number }) => d.id)
    expect(ids.sort((a: number, b: number) => a - b)).toEqual([
      1,
      2,
      3,
      HUB_ID,
    ])
  })

  it('hands the library no markup for an artist or a label whose name contains < and &', () => {
    for (const [id, text] of [
      [1, MARKUP],
      [HUB_ID, `${MARKUP} & Co`],
    ] as const) {
      const tip = nodeTip(id)
      expect(tip, `node ${id}`).not.toMatch(/[<>]/)
      expect(parsedAsHtml(tip), `node ${id}`).toEqual({ text, elements: 0 })
    }
  })

  it('shows no tip on a tie between two artists or on a line from the label', () => {
    const { graphData, linkLabel } = h.props.value
    const tie = graphData.links.find((link: { type: string }) => link.type === '')
    const spoke = graphData.links.find((link: { type: string }) => link.type === 'on_label')
    expect(linkLabel(tie)).toBe('')
    expect(linkLabel(spoke)).toBe('')
  })

  it('shows a name with an ampersand unchanged', () => {
    const tip = nodeTip(2)
    expect(tip).toBe('Belle &amp; Sebastian')
    expect(parsedAsHtml(tip).text).toBe(AMPERSAND)
  })
})

describe('LabelGraphCanvas lines from the label', () => {
  const MUTED = '#123456'

  beforeEach(() => {
    h.props.value = null
    document.documentElement.style.setProperty('--muted-foreground', MUTED)
  })
  afterEach(() => {
    document.documentElement.style.removeProperty('--muted-foreground')
  })

  function render(focusNodeId: number | null) {
    renderWithProviders(
      <LabelGraphCanvas
        graph={graph}
        regions={[]}
        containerWidth={1024}
        focusNodeId={focusNodeId}
        onSelectArtist={() => {}}
        onSelectHub={() => {}}
        onBackgroundClick={() => {}}
      />,
    )
  }

  const spokeTo = (artistId: number) =>
    h.props.value.graphData.links.find(
      (link: { type: string; source: number; target: number }) =>
        link.type === 'on_label' && (link.source === artistId || link.target === artistId),
    )

  it('draws them in the whole map’s faint backbone ink, at rest and around a selection', () => {
    render(null)
    expect(h.props.value.linkColor(spokeTo(3))).toBe(`${MUTED}${EDGE_ALPHA_HEX}`)
    expect(h.props.value.linkWidth(spokeTo(3))).toBe(1.5)

    render(1)
    // Artist 1 and the hub are in the selection's neighbourhood; artist 3 is not.
    expect(h.props.value.linkColor(spokeTo(1))).toBe(`${MUTED}${FOCUSED_EDGE_ALPHA_HEX}`)
    expect(h.props.value.linkColor(spokeTo(3))).toBe(`${MUTED}${DIMMED_EDGE_ALPHA_HEX}`)
  })
})
