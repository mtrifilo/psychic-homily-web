import { beforeEach, describe, expect, it, vi } from 'vitest'

import { renderWithProviders } from '@/test/utils'

// The graph library writes a node's hover tip into the page as HTML. jsdom
// cannot run the library, so it is replaced by a stub that records the props it
// is handed, and the tests resolve the tip exactly as the library does, on the
// node objects the view hands it. The view holds its nodes back from the
// library until a canvas exists, so the stub renders one and exposes the
// graph methods the view calls once it does.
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

import { ForceGraphView, type GraphLink, type GraphNode } from './ForceGraphView'
import { LABEL_HUB_ENTITY_TYPE, LABEL_HUB_SPOKE_EDGE_TYPE } from './labelHub'

const MARKUP = '<img src=x onerror=alert(1)>'
const AMPERSAND = 'Belle & Sebastian'
const ENTITY = 'She&#x27;s Green'
const MARKUP_LABEL = 4

const nodes: GraphNode[] = [
  { id: 1, name: MARKUP, slug: 'markup', upcoming_show_count: 0 },
  { id: 2, name: AMPERSAND, slug: 'belle-and-sebastian', upcoming_show_count: 0 },
  { id: 3, name: ENTITY, slug: 'shes-green', upcoming_show_count: 0 },
  { id: MARKUP_LABEL, name: MARKUP, slug: 'markup-records', upcoming_show_count: 0, entity_type: LABEL_HUB_ENTITY_TYPE },
]
// A label hub is drawn only while it has a spoke.
const links: GraphLink[] = [
  { source_id: MARKUP_LABEL, target_id: 1, type: LABEL_HUB_SPOKE_EDGE_TYPE },
]

// The string the library hands its tooltip for a node: the `nodeLabel`
// accessor (a function is called, a string names a field, the default is
// `name`) applied to the node object the view passed in `graphData`.
function libraryTip(id: number): string {
  const props = h.props.value
  const label = props.nodeLabel ?? 'name'
  const n = props.graphData.nodes.find((d: { id: number }) => d.id === id)
  return String(typeof label === 'function' ? label(n) : n[label])
}

// What the tooltip shows once that string is written as HTML. A template
// parses inertly: nothing in it loads or runs.
function shown(html: string) {
  const template = document.createElement('template')
  template.innerHTML = html
  return { text: template.content.textContent, elements: template.content.children.length }
}

describe('ForceGraphView node hover tip', () => {
  beforeEach(() => {
    h.props.value = null
    renderWithProviders(
      <ForceGraphView
        nodes={nodes}
        links={links}
        containerWidth={1024}
        ariaLabel="test graph"
        onNodeClick={() => {}}
      />,
    )
  })

  it('hands the view’s nodes to the library once its canvas exists', () => {
    expect(h.props.value.graphData.nodes.map((d: { id: number }) => d.id).sort()).toEqual([1, 2, 3, 4])
  })

  it('hands the library no markup for an artist or label name that contains markup', () => {
    for (const id of [1, MARKUP_LABEL]) {
      const tip = libraryTip(id)
      expect(tip, `node ${id}`).not.toMatch(/[<>]/)
      expect(shown(tip), `node ${id}`).toEqual({ text: MARKUP, elements: 0 })
    }
  })

  it('shows a name with an ampersand unchanged', () => {
    const tip = libraryTip(2)
    expect(tip).toBe('Belle &amp; Sebastian')
    expect(shown(tip).text).toBe(AMPERSAND)
  })

  it('shows a name stored with a literal entity as typed', () => {
    expect(shown(libraryTip(3)).text).toBe(ENTITY)
  })
})
