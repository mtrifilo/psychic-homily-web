import { useImperativeHandle, type Ref } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { renderWithProviders } from '@/test/utils'

import type { ReplayTimeline } from '../replayTimeline'
import type { SceneMap, SceneMapNode } from '../sceneMap'
import type { SceneReplayFrame } from '../useSceneReplay'

// Marker sizes, hit areas, name placement and lines on the whole-map canvas,
// driven through the real component. jsdom cannot paint a canvas, so the graph
// library is replaced by a stub that records its props and hands the canvas a
// camera whose fit lands on `OPENING_ZOOM`; the tests call the paint callbacks
// the library would, at the zoom the library would pass, and read the geometry
// each one draws. Screen px = map units x zoom.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
let forceGraphProps: any = null

const OPENING_ZOOM = 0.41

const camera = {
  current: 1,
  zoomToFit: vi.fn(() => {
    camera.current = OPENING_ZOOM
  }),
  zoom: vi.fn(() => camera.current),
  resumeAnimation: vi.fn(),
}

vi.mock('next/dynamic', () => ({
  default: () =>
    function ForceGraph2DStub(props: Record<string, unknown> & { ref?: Ref<unknown> }) {
      forceGraphProps = props
      useImperativeHandle(props.ref, () => camera, [])
      return <div data-testid="force-graph" />
    },
}))

const { renderGraphLabels } = vi.hoisted(() => ({ renderGraphLabels: vi.fn() }))
vi.mock('@/components/graph/graphLabels', async importOriginal => {
  const actual = await importOriginal<typeof import('@/components/graph/graphLabels')>()
  return { ...actual, renderGraphLabels }
})

import { ARTIST_HIT_RADIUS_RATIO, SceneMapCanvas, type SceneMapReplay } from './SceneMapCanvas'

const LABEL = 900001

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
    node({ id: 1, name: 'Alpha', x: 0, y: 0 }),
    node({ id: 2, name: 'Beta', x: 1000, y: 0, hasUpcomingShow: true }),
    node({
      id: LABEL,
      name: 'Matador Records',
      kind: 'label',
      community: -1,
      x: 0,
      y: 1000,
      homeCaption: 'New York, NY',
    }),
  ],
  edges: [
    { source: LABEL, target: 1, kind: 'spoke', appear: 0 },
    { source: 1, target: 2, kind: 'similarity', appear: 0 },
  ],
  regions: [
    { community: 1, label: 'Around Alpha', memberCount: 2, hull: [[0, 0], [10, 0], [0, 10]], captionAnchor: [3, 3] },
  ],
  artistCount: 2,
  labelCount: 1,
  isolateCount: 0,
  lastMapped: new Date('2026-12-01T04:00:00Z'),
  epoch: new Date('2020-01-01T00:00:00Z'),
}

const mapNode = (id: number) => {
  const n = MAP.nodes.find(candidate => candidate.id === id)!
  return { ...n, fx: n.x, fy: n.y, revealAt: 0.5 }
}

interface Recorded {
  arcs: number[]
  rects: Array<[number, number, number, number]>
  translates: Array<[number, number]>
  scales: number[]
  saves: number
  restores: number
}

function recordingCtx() {
  const recorded: Recorded = { arcs: [], rects: [], translates: [], scales: [], saves: 0, restores: 0 }
  const ctx = {
    globalAlpha: 1,
    fillStyle: '',
    strokeStyle: '',
    lineWidth: 0,
    beginPath() {},
    fill() {},
    stroke() {},
    arc(_x: number, _y: number, r: number) {
      recorded.arcs.push(r)
    },
    rect(x: number, y: number, w: number, h: number) {
      recorded.rects.push([x, y, w, h])
    },
    roundRect(x: number, y: number, w: number, h: number) {
      recorded.rects.push([x, y, w, h])
    },
    save() {
      recorded.saves += 1
    },
    restore() {
      recorded.restores += 1
    },
    translate(x: number, y: number) {
      recorded.translates.push([x, y])
    },
    scale(x: number) {
      recorded.scales.push(x)
    },
  }
  return { ctx: ctx as unknown as CanvasRenderingContext2D, recorded }
}

/** Screen px diameter of the artist dot the canvas draws at `zoom`. */
function drawnDotDiameter(id: number, zoom: number): number {
  const { ctx, recorded } = recordingCtx()
  forceGraphProps.nodeCanvasObject(mapNode(id), ctx, zoom)
  return recorded.arcs[0] * 2 * zoom
}

/**
 * The label square the canvas draws at `zoom`, as the VISIBLE fill in map
 * units, and its halo width: the halo is the background colour, centred on the
 * path, so half of it covers the fill.
 */
function drawnSquare(zoom: number): { fill: [number, number, number, number]; halo: number } {
  const { ctx, recorded } = recordingCtx()
  forceGraphProps.nodeCanvasObject(mapNode(LABEL), ctx, zoom)
  const halo = ctx.lineWidth
  const [x, y, w, h] = recorded.rects[0]
  return { fill: [x + halo / 2, y + halo / 2, w - halo, h - halo], halo }
}

function drawnSquareFill(zoom: number): [number, number, number, number] {
  return drawnSquare(zoom).fill
}

/** Screen px width of the label square's visible fill at `zoom`. */
function drawnSquareWidth(zoom: number): number {
  return drawnSquareFill(zoom)[2] * zoom
}

function hitArea(id: number, zoom: number): Recorded {
  const { ctx, recorded } = recordingCtx()
  forceGraphProps.nodePointerAreaPaint(mapNode(id), '#000001', ctx, zoom)
  return recorded
}

function labelSpecs(zoom: number): Array<{ text: string; y: number; fontSize: number; fontWeight: number; caption?: string }> {
  renderGraphLabels.mockClear()
  forceGraphProps.onRenderFramePost({} as CanvasRenderingContext2D, zoom)
  return renderGraphLabels.mock.calls.at(-1)?.[2] ?? []
}

function renderCanvas(replay: SceneMapReplay | null = null) {
  return renderWithProviders(
    <SceneMapCanvas
      map={MAP}
      containerWidth={1024}
      onSelectArtist={() => {}}
      onSelectHub={() => {}}
      selectedHubId={null}
      onBackgroundClick={() => {}}
      ariaLabel="test map"
      replay={replay}
      isReplayActive={replay !== null}
    />,
  )
}

describe('SceneMapCanvas: markers sized from the opening view', () => {
  beforeEach(() => {
    forceGraphProps = null
    camera.current = 1
  })
  afterEach(() => {
    vi.clearAllMocks()
  })

  it('draws an artist dot 6 px wide at the opening view and 9 px at three times it', () => {
    renderCanvas()
    expect(camera.zoomToFit).toHaveBeenCalled()
    // The camera reports 1 before the fit and the opening zoom after it, so
    // 6 px here also proves the opening zoom was read after the fit.
    expect(drawnDotDiameter(1, OPENING_ZOOM)).toBeCloseTo(6, 6)
    expect(drawnDotDiameter(1, 3 * OPENING_ZOOM)).toBeCloseTo(9, 6)
  })

  it('draws a label square 12 px wide at the opening view and 16 px at three times it', () => {
    renderCanvas()
    expect(drawnSquareWidth(OPENING_ZOOM)).toBeCloseTo(12, 6)
    expect(drawnSquareWidth(3 * OPENING_ZOOM)).toBeCloseTo(16, 6)
  })

  it('keeps the label square’s halo in proportion to the square at every zoom', () => {
    renderCanvas()
    for (const zoom of [OPENING_ZOOM, 3 * OPENING_ZOOM, 12]) {
      const { fill, halo } = drawnSquare(zoom)
      // The shared marker's proportion: a 1-unit halo on an 11-unit half-width.
      expect(halo / (fill[2] / 2), `at ${zoom}`).toBeCloseTo(1 / 11, 9)
    }
  })

  it('makes an artist hit circle twice the dot and a label hit square the square plus one screen px, at both zooms', () => {
    renderCanvas()
    for (const [zoom, artistHitDiameterPx] of [
      [OPENING_ZOOM, 12],
      [3 * OPENING_ZOOM, 18],
    ]) {
      const { ctx, recorded: drawn } = recordingCtx()
      forceGraphProps.nodeCanvasObject(mapNode(1), ctx, zoom)
      const [hitRadius] = hitArea(1, zoom).arcs
      expect(hitRadius / drawn.arcs[0], `artist ratio at ${zoom}`).toBeCloseTo(ARTIST_HIT_RADIUS_RATIO, 9)
      expect(2 * hitRadius * zoom, `artist diameter at ${zoom}`).toBeCloseTo(artistHitDiameterPx, 9)

      const [hit] = hitArea(LABEL, zoom).rects
      const fill = drawnSquareFill(zoom)
      expect((fill[0] - hit[0]) * zoom, `label left at ${zoom}`).toBeCloseTo(1, 9)
      expect((hit[2] - fill[2]) * zoom, `label width at ${zoom}`).toBeCloseTo(2, 9)
    }
  })

  it('keeps the upcoming-show marker in proportion to its dot', () => {
    renderCanvas()
    for (const zoom of [OPENING_ZOOM, 3 * OPENING_ZOOM]) {
      const { ctx, recorded } = recordingCtx()
      forceGraphProps.nodeCanvasObject(mapNode(2), ctx, zoom)
      const [dotRadius, markerRadius] = recorded.arcs
      expect(recorded.translates).toEqual([[1000, 0]])
      expect(recorded.scales[0]).toBeCloseTo(dotRadius / 7, 9)
      // The shared marker's radius is drawn at the reference scale: the same
      // fraction of the dot at every zoom.
      expect((markerRadius * recorded.scales[0]) / dotRadius).toBeCloseTo(2.5 / 7, 9)
      expect(recorded.saves).toBe(recorded.restores)
    }
  })

  it('hangs each name just below its marker, at both zooms', () => {
    renderCanvas()
    for (const zoom of [OPENING_ZOOM, 3 * OPENING_ZOOM]) {
      const specs = labelSpecs(zoom)
      const alpha = specs.find(s => s.text === 'Alpha')!
      const label = specs.find(s => s.text === 'Matador Records')!
      // Marker radius + the 3 px gap, in screen px.
      const artistGap = zoom === OPENING_ZOOM ? 3 + 3 : 4.5 + 3
      const labelGap = zoom === OPENING_ZOOM ? 6 + 3 : 8 + 3
      expect((alpha.y - 0) * zoom).toBeCloseTo(artistGap, 6)
      expect((label.y - 1000) * zoom).toBeCloseTo(labelGap, 6)
    }
  })

  it('draws every name at 12 px or more on screen, labels at 13 px weight 600, and no second line', () => {
    renderCanvas()
    for (const zoom of [OPENING_ZOOM, 3 * OPENING_ZOOM]) {
      const specs = labelSpecs(zoom)
      expect(specs.map(s => s.text).sort()).toEqual(['Alpha', 'Beta', 'Matador Records'])
      for (const spec of specs) {
        expect(spec.fontSize * zoom).toBeGreaterThanOrEqual(12)
        expect(spec.caption).toBeUndefined()
      }
      const label = specs.find(s => s.text === 'Matador Records')!
      expect(label.fontSize * zoom).toBeCloseTo(13, 9)
      expect(label.fontWeight).toBe(600)
    }
  })

  it('draws no region caption and no outline', () => {
    renderCanvas()
    expect(forceGraphProps.onRenderFramePre).toBeUndefined()
    for (const spec of labelSpecs(OPENING_ZOOM)) expect(spec.text).not.toMatch(/^Around /)
  })

  it('draws lines 1 px wide', () => {
    renderCanvas()
    expect(forceGraphProps.linkWidth).toBe(1)
  })
})

describe('SceneMapCanvas: the replay grows a dot in to its live size', () => {
  const frame: SceneReplayFrame = { progress: 0, decorationAlpha: 0, active: true }
  const timeline = {
    bins: [],
    fadeProgress: 0.1,
    // Narrower than any gap below, so no frame here is on the arrival beat.
    pulseProgress: 0.001,
    revealByNodeId: new Map([[1, 0.5], [2, 0.5]]),
  } as unknown as ReplayTimeline

  beforeEach(() => {
    forceGraphProps = null
    camera.current = 1
  })

  it('starts a fresh dot small and ends at the size the zoom gives it', () => {
    renderCanvas({ timeline, readFrame: () => frame })
    for (const zoom of [OPENING_ZOOM, 3 * OPENING_ZOOM]) {
      const rest = zoom === OPENING_ZOOM ? 6 : 9

      frame.progress = 0.5 + 0.05 // half way through the fade: reveal 0.5
      const midway = drawnDotDiameter(1, zoom)
      expect(midway).toBeCloseTo(rest * (0.45 + 0.55 * 0.5), 6)

      frame.progress = 1
      expect(drawnDotDiameter(1, zoom)).toBeCloseTo(rest, 6)
    }
  })
})
