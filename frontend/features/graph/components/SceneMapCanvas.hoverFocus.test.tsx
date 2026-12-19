import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act } from '@testing-library/react'

import { renderWithProviders } from '@/test/utils'
import { makeFakeCtx } from '@/test/canvasCtx'
import { BACKGROUND_ALPHA } from '@/components/graph/graphFocus'

import type { SceneMap, SceneMapNode } from '../sceneMap'

// The focus rule of the whole-map canvas, driven through the real component.
// jsdom cannot paint a canvas, so the graph library is replaced by a stub that
// records the props it is handed; the tests call the same paint callbacks the
// library would (node paint, link colour, the post-frame label pass) and read
// what each one draws. The neighbourhood maths itself is covered in
// `graphFocus.test.ts`.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
let forceGraphProps: any = null

vi.mock('next/dynamic', () => ({
  default: () =>
    function ForceGraph2DStub(props: Record<string, unknown>) {
      forceGraphProps = props
      return <div data-testid="force-graph" />
    },
}))

// The label pass draws through `renderGraphLabels`; recording what it is
// handed is how a test sees which names the frame would draw.
const { renderGraphLabels } = vi.hoisted(() => ({ renderGraphLabels: vi.fn() }))
vi.mock('@/components/graph/graphLabels', async importOriginal => {
  const actual = await importOriginal<typeof import('@/components/graph/graphLabels')>()
  return { ...actual, renderGraphLabels }
})

import {
  DIMMED_EDGE_ALPHA_HEX,
  EDGE_ALPHA_HEX,
  FOCUSED_EDGE_ALPHA_HEX,
  SPOKE_ALPHA_HEX,
  SceneMapCanvas,
} from './SceneMapCanvas'

const MATADOR = 900001
const SECOND_LABEL = 900002

function node(
  overrides: Partial<SceneMapNode> & Pick<SceneMapNode, 'id' | 'name' | 'x' | 'y'>,
): SceneMapNode {
  return {
    kind: 'artist',
    slug: overrides.name.toLowerCase().replace(/\s+/g, '-'),
    community: 1,
    degree: 1,
    rank: 0,
    hasUpcomingShow: false,
    hasPlayableAudio: false,
    homeCaption: null,
    appear: 0,
    ...overrides,
  }
}

// Matador's roster is Alpha and Beta. Gamma sits next to Beta and Delta, so
// hovering Gamma lights {Gamma, Beta, Delta}, a set that overlaps the label's
// group in Beta alone. The second label signs Delta and Epsilon. Nodes are far
// apart so the label grid never culls one name against another.
const MAP: SceneMap = {
  nodes: [
    node({ id: 1, name: 'Alpha', x: 0, y: 0, rank: 0 }),
    node({ id: 2, name: 'Beta', x: 1000, y: 0, rank: 1 }),
    node({ id: 3, name: 'Gamma', x: 2000, y: 0, rank: 2 }),
    node({ id: 4, name: 'Delta', x: 3000, y: 0, rank: 3 }),
    node({ id: 5, name: 'Epsilon', x: 4000, y: 0, rank: 4 }),
    node({ id: MATADOR, name: 'Matador Records', kind: 'label', community: -1, x: 500, y: 1000, rank: 5 }),
    node({ id: SECOND_LABEL, name: 'Second Label', kind: 'label', community: -1, x: 3500, y: 1000, rank: 6 }),
  ],
  edges: [
    { source: MATADOR, target: 1, kind: 'spoke', appear: 0 },
    { source: MATADOR, target: 2, kind: 'spoke', appear: 0 },
    { source: 1, target: 2, kind: 'similarity', appear: 0 },
    { source: 2, target: 3, kind: 'similarity', appear: 0 },
    { source: 3, target: 4, kind: 'similarity', appear: 0 },
    { source: SECOND_LABEL, target: 4, kind: 'spoke', appear: 0 },
    { source: SECOND_LABEL, target: 5, kind: 'spoke', appear: 0 },
  ],
  regions: [],
  artistCount: 5,
  labelCount: 2,
  isolateCount: 0,
  lastMapped: new Date('2026-12-01T04:00:00Z'),
  epoch: new Date('2020-01-01T00:00:00Z'),
}

const nodeById = new Map(MAP.nodes.map(n => [n.id, n]))
const mapNode = (id: number) => {
  const n = nodeById.get(id)!
  return { ...n, fx: n.x, fy: n.y, revealAt: 0 }
}


// Edge ink is a 6-hex colour plus the canvas's 2-hex alpha pair for the edge's
// state: inside the lit set, outside it, or resting (similarity, spoke).
const FOCUSED_INK = FOCUSED_EDGE_ALPHA_HEX
const DIMMED_INK = DIMMED_EDGE_ALPHA_HEX
const RESTING_INK = [EDGE_ALPHA_HEX, SPOKE_ALPHA_HEX]

type Ink = 'focused' | 'dimmed' | 'resting'

function inkOf(source: number, target: number): Ink {
  const edge = MAP.edges.find(
    e => (e.source === source && e.target === target) || (e.source === target && e.target === source),
  )!
  const color: string = forceGraphProps.linkColor({ ...edge, revealAt: 0 })
  const pair = color.slice(-2)
  if (pair === FOCUSED_INK) return 'focused'
  if (pair === DIMMED_INK) return 'dimmed'
  if (RESTING_INK.includes(pair)) return 'resting'
  throw new Error(`unexpected edge ink ${color}`)
}

/** The alpha a node (artist dot or label hub square) is painted at. */
function dotAlpha(id: number): number {
  // The hub square needs `rect`, which the shared stub does not carry.
  const ctx = Object.assign(makeFakeCtx(), { rect() {} })
  forceGraphProps.nodeCanvasObject(mapNode(id), ctx as unknown as CanvasRenderingContext2D)
  return ctx.alphas[0]
}

/** The names one post-frame label pass draws, sorted. */
function drawnNames(): string[] {
  renderGraphLabels.mockClear()
  // No getTransform on the stub ctx, so the pass runs with no viewport bound.
  forceGraphProps.onRenderFramePost({} as CanvasRenderingContext2D, 1)
  const specs: Array<{ text: string }> = renderGraphLabels.mock.calls.at(-1)?.[2] ?? []
  return specs.map(spec => spec.text).sort()
}

const hover = (id: number | null) =>
  act(() => forceGraphProps.onNodeHover(id === null ? null : mapNode(id)))

function canvas(selectedHubId: number | null) {
  return (
    <SceneMapCanvas
      map={MAP}
      containerWidth={1024}
      onSelectArtist={() => {}}
      onSelectHub={() => {}}
      selectedHubId={selectedHubId}
      onBackgroundClick={() => {}}
      ariaLabel="test map"
    />
  )
}

function renderCanvas(selectedHubId: number | null) {
  const view = renderWithProviders(canvas(selectedHubId))
  return { select: (id: number | null) => view.rerender(canvas(id)) }
}

type Edge = [number, number]

/**
 * What every paint path reads for one lit set: the link colour of edges inside
 * and outside it, the alpha of nodes inside and outside it, and the exact names
 * the label pass draws.
 */
function expectLit(lit: {
  focusedEdges: Edge[]
  dimmedEdges: Edge[]
  litDots: number[]
  darkDots: number[]
  names: string[]
}) {
  for (const [s, t] of lit.focusedEdges) expect(inkOf(s, t), `edge ${s}-${t}`).toBe('focused')
  for (const [s, t] of lit.dimmedEdges) expect(inkOf(s, t), `edge ${s}-${t}`).toBe('dimmed')
  for (const id of lit.litDots) expect(dotAlpha(id), `dot ${id}`).toBe(1)
  for (const id of lit.darkDots) expect(dotAlpha(id), `dot ${id}`).toBe(BACKGROUND_ALPHA)
  expect(drawnNames()).toEqual(lit.names)
}

const MATADOR_GROUP_LIT = {
  focusedEdges: [[MATADOR, 1], [MATADOR, 2], [1, 2]] as Edge[],
  dimmedEdges: [[2, 3], [3, 4], [SECOND_LABEL, 4], [SECOND_LABEL, 5]] as Edge[],
  litDots: [1, 2, MATADOR],
  darkDots: [3, 4, 5, SECOND_LABEL],
  names: ['Alpha', 'Beta', 'Matador Records'],
}

const GAMMA_NEIGHBOURHOOD_LIT = {
  focusedEdges: [[2, 3], [3, 4]] as Edge[],
  dimmedEdges: [[MATADOR, 1], [MATADOR, 2], [1, 2], [SECOND_LABEL, 4], [SECOND_LABEL, 5]] as Edge[],
  litDots: [2, 3, 4],
  darkDots: [1, 5, MATADOR, SECOND_LABEL],
  names: ['Beta', 'Delta', 'Gamma'],
}

const SECOND_LABEL_GROUP_LIT = {
  focusedEdges: [[SECOND_LABEL, 4], [SECOND_LABEL, 5]] as Edge[],
  dimmedEdges: [[MATADOR, 1], [MATADOR, 2], [1, 2], [2, 3], [3, 4]] as Edge[],
  litDots: [4, 5, SECOND_LABEL],
  darkDots: [1, 2, 3, MATADOR],
  names: ['Delta', 'Epsilon', 'Second Label'],
}

function expectResting() {
  for (const e of MAP.edges) expect(inkOf(e.source, e.target), `edge ${e.source}-${e.target}`).toBe('resting')
  for (const n of MAP.nodes) expect(dotAlpha(n.id), `dot ${n.id}`).toBe(1)
  expect(drawnNames()).toEqual(MAP.nodes.map(n => n.name).sort())
}

describe('SceneMapCanvas: a selected label holds the focus against hover', () => {
  beforeEach(() => {
    forceGraphProps = null
  })
  afterEach(() => {
    vi.clearAllMocks()
  })

  // The ink classifier below is only sound while the canvas's four edge alphas
  // differ: a dimmed edge must never be able to pass for a resting one.
  it('draws four distinct edge inks, so no edge state can pass for another', () => {
    expect(new Set([FOCUSED_INK, DIMMED_INK, ...RESTING_INK]).size).toBe(4)
  })

  it('keeps the selected label’s group lit whatever node the pointer is on, and off every node', () => {
    renderCanvas(MATADOR)
    expectLit(MATADOR_GROUP_LIT)

    // Outside the group, inside it, the selected label itself, another label,
    // then off every node.
    for (const id of [3, 2, MATADOR, 4, SECOND_LABEL, null]) {
      hover(id)
      expectLit(MATADOR_GROUP_LIT)
    }
  })

  it('lets hover set the lit set when no label is selected, and hover-out rests the map', () => {
    renderCanvas(null)
    expectResting()

    hover(3)
    expectLit(GAMMA_NEIGHBOURHOOD_LIT)

    hover(null)
    expectResting()
  })

  it('lights the hovered node’s neighbourhood the moment the selection is released', () => {
    const { select } = renderCanvas(MATADOR)
    hover(3)
    expectLit(MATADOR_GROUP_LIT)

    // No further pointer event: the hover was tracked while the label held.
    select(null)
    expectLit(GAMMA_NEIGHBOURHOOD_LIT)
  })

  it('returns to the resting map when the selection is released with nothing hovered', () => {
    const { select } = renderCanvas(MATADOR)
    hover(3)
    hover(null)
    select(null)
    expectResting()
  })

  it('moves the lit set to a second label when it is selected, whatever is hovered', () => {
    const { select } = renderCanvas(MATADOR)
    hover(3)

    select(SECOND_LABEL)
    expectLit(SECOND_LABEL_GROUP_LIT)
  })

  it('ignores a selected id that is not on the map: hover rules, and no hover rests', () => {
    renderCanvas(424242)
    expectResting()

    hover(3)
    expectLit(GAMMA_NEIGHBOURHOOD_LIT)
  })

  // The library repaints an auto-paused canvas when `nodeCanvasObject` or
  // `linkColor` changes identity, so those two decide whether a hover costs a
  // frame. The frame hooks do not trigger a repaint; they are pinned so a held
  // hover cannot leave them closing over a stale lit set either.
  it('hands the canvas the same paint callbacks for hovers that cannot change the lit set', () => {
    const { select } = renderCanvas(MATADOR)
    const paint = () => ({
      nodeCanvasObject: forceGraphProps.nodeCanvasObject,
      linkColor: forceGraphProps.linkColor,
      onRenderFramePost: forceGraphProps.onRenderFramePost,
      onRenderFramePre: forceGraphProps.onRenderFramePre,
    })
    const held = paint()

    for (const id of [3, 2, null]) {
      hover(id)
      const now = paint()
      for (const key of Object.keys(held) as Array<keyof typeof held>) {
        expect(now[key], `${key} after hovering ${id}`).toBe(held[key])
      }
    }

    // Releasing the selection changes the lit set, so the canvas is handed new
    // callbacks and repaints.
    hover(3)
    select(null)
    const released = paint()
    expect(released.nodeCanvasObject).not.toBe(held.nodeCanvasObject)
    expect(released.linkColor).not.toBe(held.linkColor)
    expect(released.onRenderFramePost).not.toBe(held.onRenderFramePost)
  })

  // The hovered name is the library's own tooltip: while pointer interaction is
  // on, it shows `nodeLabel` for the node under the pointer on every hover,
  // whatever the lit set is. The canvas's `nodeLabel` returns the HTML-escaped
  // name, which equals `name` here because no fixture name holds a character
  // that escaping changes; `?? 'name'` is the library's default.
  it('gives the hover tooltip every node’s name while a label holds', () => {
    renderCanvas(MATADOR)
    hover(3)
    expect(forceGraphProps.enablePointerInteraction).not.toBe(false)
    const tooltipFor = (id: number): string => {
      const label = forceGraphProps.nodeLabel ?? 'name'
      const n = mapNode(id)
      return typeof label === 'function' ? String(label(n)) : String(n[label as keyof typeof n])
    }
    // Every node: inside the held group, outside it, the held label and the other.
    for (const n of MAP.nodes) expect(tooltipFor(n.id), `node ${n.id}`).toBe(n.name)
  })
})
