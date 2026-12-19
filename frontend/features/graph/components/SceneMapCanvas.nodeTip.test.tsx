import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { renderWithProviders } from '@/test/utils'

import type { SceneMap, SceneMapNode } from '../sceneMap'

// The graph library writes a node's hover tip into the page as HTML. jsdom
// cannot run the library, so it is replaced by a stub that records the props it
// is handed, and the tests resolve the tip exactly as the library does, on the
// node objects the canvas hands it.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
let forceGraphProps: any = null

vi.mock('next/dynamic', () => ({
  default: () =>
    function ForceGraph2DStub(props: Record<string, unknown>) {
      forceGraphProps = props
      return <div data-testid="force-graph" />
    },
}))

import { SceneMapCanvas } from './SceneMapCanvas'

const MARKUP = '<img src=x onerror=alert(1)>'
const AMPERSAND = 'Belle & Sebastian'
const ENTITY = 'She&#x27;s Green'
const MARKUP_LABEL = 900001

function node(
  overrides: Partial<SceneMapNode> & Pick<SceneMapNode, 'id' | 'name' | 'x' | 'y'>,
): SceneMapNode {
  return {
    kind: 'artist',
    slug: `node-${overrides.id}`,
    community: 1,
    degree: 1,
    rank: overrides.id,
    hasUpcomingShow: false,
    hasPlayableAudio: false,
    homeCaption: null,
    appear: 0,
    ...overrides,
  }
}

const MAP: SceneMap = {
  nodes: [
    node({ id: 1, name: MARKUP, x: 0, y: 0 }),
    node({ id: 2, name: AMPERSAND, x: 1000, y: 0 }),
    node({ id: 3, name: ENTITY, x: 2000, y: 0 }),
    node({ id: MARKUP_LABEL, name: MARKUP, kind: 'label', community: -1, x: 500, y: 1000 }),
  ],
  edges: [{ source: MARKUP_LABEL, target: 1, kind: 'spoke', appear: 0 }],
  regions: [],
  artistCount: 3,
  labelCount: 1,
  isolateCount: 0,
  lastMapped: new Date('2026-12-01T04:00:00Z'),
  epoch: new Date('2020-01-01T00:00:00Z'),
}

// The string the library hands its tooltip for a node: the `nodeLabel`
// accessor (a function is called, a string names a field, the default is
// `name`) applied to the node object the canvas passed in `graphData`.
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

describe('SceneMapCanvas node hover tip', () => {
  beforeEach(() => {
    forceGraphProps = null
    renderWithProviders(
      <SceneMapCanvas
        map={MAP}
        containerWidth={1024}
        onSelectArtist={() => {}}
        onSelectHub={() => {}}
        selectedHubId={null}
        onBackgroundClick={() => {}}
        ariaLabel="test map"
      />,
    )
  })
  afterEach(() => {
    vi.clearAllMocks()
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
