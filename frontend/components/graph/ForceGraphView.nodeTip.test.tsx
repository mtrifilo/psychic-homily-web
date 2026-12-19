import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { renderWithProviders } from '@/test/utils'

// The graph library writes a node's hover tip into the page as HTML. jsdom
// cannot run the library, so it is replaced by a stub that records the props it
// is handed, and the tests resolve the tip exactly as the library does.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
let forceGraphProps: any = null

vi.mock('next/dynamic', () => ({
  default: () =>
    function ForceGraph2DStub(props: Record<string, unknown>) {
      forceGraphProps = props
      return <div data-testid="force-graph" />
    },
}))

import { ForceGraphView, type GraphNode } from './ForceGraphView'
import { LABEL_HUB_ENTITY_TYPE } from './labelHub'

const MARKUP = '<img src=x onerror=alert(1)>'
const AMPERSAND = 'Belle & Sebastian'
const ENTITY = 'She&#x27;s Green'

const nodes: GraphNode[] = [
  { id: 1, name: MARKUP, slug: 'markup', upcoming_show_count: 0 },
  { id: 2, name: AMPERSAND, slug: 'belle-and-sebastian', upcoming_show_count: 0 },
  { id: 3, name: ENTITY, slug: 'shes-green', upcoming_show_count: 0 },
  { id: 4, name: MARKUP, slug: 'markup-records', upcoming_show_count: 0, entity_type: LABEL_HUB_ENTITY_TYPE },
]

// A node in the shape the library hands the accessor (post-normalisation).
const renderNode = (node: GraphNode) => ({
  ...node,
  cluster_id: 'other',
  is_isolate: false,
  x: 0,
  y: 0,
})

// The string the library hands its tooltip for a node: the `nodeLabel`
// accessor (a function is called, a string names a field, the default is
// `name`) applied to the node.
function libraryTip(node: GraphNode): string {
  const label = forceGraphProps.nodeLabel ?? 'name'
  const n = renderNode(node) as Record<string, unknown>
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
    forceGraphProps = null
    renderWithProviders(
      <ForceGraphView
        nodes={nodes}
        links={[]}
        containerWidth={1024}
        ariaLabel="test graph"
        onNodeClick={() => {}}
      />,
    )
  })
  afterEach(() => {
    vi.clearAllMocks()
  })

  it('hands the library no markup for a name that contains markup', () => {
    for (const node of [nodes[0], nodes[3]]) {
      const tip = libraryTip(node)
      expect(tip, `node ${node.id}`).not.toMatch(/[<>]/)
      expect(shown(tip), `node ${node.id}`).toEqual({ text: MARKUP, elements: 0 })
    }
  })

  it('shows a name with an ampersand unchanged', () => {
    const tip = libraryTip(nodes[1])
    expect(tip).toBe('Belle &amp; Sebastian')
    expect(shown(tip).text).toBe(AMPERSAND)
  })

  it('shows a name stored with a literal entity as typed', () => {
    expect(shown(libraryTip(nodes[2])).text).toBe(ENTITY)
  })
})
