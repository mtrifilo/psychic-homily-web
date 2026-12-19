import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act } from '@testing-library/react'

import { renderWithProviders } from '@/test/utils'
import { makeFakeCtx } from '@/test/canvasCtx'
import { BACKGROUND_ALPHA } from '@/components/graph/graphFocus'
import { alphaToHex } from '@/components/graph/graphPalette'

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

import { SceneMapCanvas } from './SceneMapCanvas'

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

// Edge ink is a 6-hex colour plus a 2-hex alpha pair. These pairs mirror the
// canvas's own edge alphas: one for an edge inside the lit set, one for an edge
// outside it, and the two resting alphas (similarity, spoke).
const FOCUSED_INK = 'cc'
const DIMMED_INK = alphaToHex(BACKGROUND_ALPHA / 2)
const RESTING_INK = ['2e', '4d']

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

/** Every edge's ink, keyed "source-target". */
function allInks(): Record<string, Ink> {
  return Object.fromEntries(MAP.edges.map(e => [`${e.source}-${e.target}`, inkOf(e.source, e.target)]))
}

/** The alpha an artist dot is painted at. */
function dotAlpha(id: number): number {
  const ctx = makeFakeCtx()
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

const MATADOR_GROUP_NAMES = ['Alpha', 'Beta', 'Matador Records']

/** What every paint path reads while Matador's group is lit. */
function expectMatadorGroupLit() {
  expect(inkOf(MATADOR, 1)).toBe('focused')
  expect(inkOf(1, 2)).toBe('focused')
  expect(inkOf(2, 3)).toBe('dimmed')
  expect(inkOf(3, 4)).toBe('dimmed')
  expect(dotAlpha(1)).toBe(1)
  expect(dotAlpha(2)).toBe(1)
  expect(dotAlpha(3)).toBe(BACKGROUND_ALPHA)
  expect(dotAlpha(4)).toBe(BACKGROUND_ALPHA)
  expect(drawnNames()).toEqual(MATADOR_GROUP_NAMES)
}

/** What every paint path reads while Gamma's neighbourhood is lit. */
function expectGammaNeighbourhoodLit() {
  expect(inkOf(2, 3)).toBe('focused')
  expect(inkOf(3, 4)).toBe('focused')
  expect(inkOf(MATADOR, 1)).toBe('dimmed')
  expect(inkOf(1, 2)).toBe('dimmed')
  expect(dotAlpha(3)).toBe(1)
  expect(dotAlpha(1)).toBe(BACKGROUND_ALPHA)
  expect(drawnNames()).toEqual(['Beta', 'Delta', 'Gamma'])
}

function expectResting() {
  expect(Object.values(allInks()).every(ink => ink === 'resting')).toBe(true)
  expect([1, 2, 3, 4, 5].map(dotAlpha)).toEqual([1, 1, 1, 1, 1])
  expect(drawnNames()).toEqual(MAP.nodes.map(n => n.name).sort())
}

describe('SceneMapCanvas: a selected label holds the focus against hover', () => {
  beforeEach(() => {
    forceGraphProps = null
  })
  afterEach(() => {
    vi.clearAllMocks()
  })

  it('keeps the selected label’s group lit while the pointer is on a node outside it', () => {
    renderCanvas(MATADOR)
    expectMatadorGroupLit()

    hover(3)
    expectMatadorGroupLit()
  })

  it('keeps the group lit across hovers inside it, outside it and off every node', () => {
    renderCanvas(MATADOR)
    const held = allInks()

    for (const id of [2, 4, SECOND_LABEL, null]) {
      hover(id)
      expect(allInks()).toEqual(held)
      expect(drawnNames()).toEqual(MATADOR_GROUP_NAMES)
    }
  })

  it('lets hover set the lit set when no label is selected, and hover-out rests the map', () => {
    renderCanvas(null)
    expectResting()

    hover(3)
    expectGammaNeighbourhoodLit()

    hover(null)
    expectResting()
  })

  it('lights the hovered node’s neighbourhood the moment the selection is released', () => {
    const { select } = renderCanvas(MATADOR)
    hover(3)
    expectMatadorGroupLit()

    // No further pointer event: the hover was tracked while the label held.
    select(null)
    expectGammaNeighbourhoodLit()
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
    expect(inkOf(SECOND_LABEL, 4)).toBe('focused')
    expect(inkOf(SECOND_LABEL, 5)).toBe('focused')
    expect(inkOf(MATADOR, 1)).toBe('dimmed')
    expect(inkOf(2, 3)).toBe('dimmed')
    expect(dotAlpha(5)).toBe(1)
    expect(dotAlpha(3)).toBe(BACKGROUND_ALPHA)
    expect(drawnNames()).toEqual(['Delta', 'Epsilon', 'Second Label'])
  })

  it('ignores a selected id that is not on the map: hover rules, and no hover rests', () => {
    renderCanvas(424242)
    expectResting()

    hover(3)
    expectGammaNeighbourhoodLit()
  })
})
