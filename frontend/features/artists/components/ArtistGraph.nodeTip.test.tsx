import { afterEach, describe, expect, it, vi } from 'vitest'

import { renderWithProviders } from '@/test/utils'
import type { ArtistGraph } from '../types'

// The graph library writes a node's hover tip into the page as HTML. jsdom
// cannot run the library, so it is replaced by a stub that records the props it
// is handed, and the tests resolve the tip exactly as the library does, on the
// node objects the graph hands it.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
let forceGraphProps: any = null

vi.mock('next/dynamic', () => ({
  default: () =>
    function ForceGraph2DStub(props: Record<string, unknown>) {
      forceGraphProps = props
      return <div data-testid="force-graph" />
    },
}))

import { ArtistGraphVisualization } from './ArtistGraph'

const MARKUP = '<img src=x onerror=alert(1)>'

function renderGraph(centerName: string) {
  forceGraphProps = null
  const data: ArtistGraph = {
    center: { id: 1, name: centerName, slug: 'center', upcoming_show_count: 0 },
    nodes: [{ id: 2, name: MARKUP, slug: 'satellite', upcoming_show_count: 0 }],
    links: [
      { source_id: 1, target_id: 2, type: 'shared_bills', score: 0.9, votes_up: 0, votes_down: 0 },
    ],
    user_votes: {},
  }
  renderWithProviders(
    <ArtistGraphVisualization
      data={data}
      activeTypes={new Set(['shared_bills'])}
      containerWidth={1024}
    />,
  )
}

// The string the library hands its tooltip for a node: the `nodeLabel`
// accessor (a function is called, a string names a field, the default is
// `name`) applied to the node object the graph passed in `graphData`.
function libraryTip(id: number): string {
  const label = forceGraphProps.nodeLabel ?? 'name'
  const n = forceGraphProps.graphData.nodes.find((d: { id: number }) => d.id === id)
  return String(typeof label === 'function' ? label(n) : n[label])
}

// What the tooltip shows once that string is written as HTML. A template
// parses inertly: nothing in it loads or runs.
function shown(html: string) {
  const template = document.createElement('template')
  template.innerHTML = html
  return { text: template.content.textContent, elements: template.content.children.length }
}

describe('ArtistGraphVisualization node hover tip', () => {
  afterEach(() => {
    vi.clearAllMocks()
  })

  it('hands the library no markup for a centre name that contains markup', () => {
    renderGraph(MARKUP)
    const tip = libraryTip(1)
    expect(tip).not.toMatch(/[<>]/)
    expect(shown(tip)).toEqual({ text: MARKUP, elements: 0 })
  })

  it('shows a centre name with an ampersand unchanged', () => {
    renderGraph('Belle & Sebastian')
    const tip = libraryTip(1)
    expect(tip).toBe('Belle &amp; Sebastian')
    expect(shown(tip).text).toBe('Belle & Sebastian')
  })

  it('shows a centre name stored with a literal entity as typed', () => {
    renderGraph('She&#x27;s Green')
    expect(shown(libraryTip(1)).text).toBe('She&#x27;s Green')
  })

  // A satellite's name lives in the graph's own tooltip, so the library shows
  // none: the empty string is the library's "no tip".
  it('gives the library an empty tip for every other node', () => {
    renderGraph('Matador Records')
    expect(libraryTip(1)).toBe('Matador Records')
    expect(libraryTip(2)).toBe('')
  })
})
