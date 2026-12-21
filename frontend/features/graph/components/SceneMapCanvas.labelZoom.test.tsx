import { useImperativeHandle, type Ref } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { renderWithProviders } from '@/test/utils'

import type { SceneMap, SceneMapNode } from '../sceneMap'

// The camera on the whole-map canvas: the opening fit, the fit to a label's
// artists, and the way back. jsdom has no canvas, so the graph library is a
// stub that hands the canvas a recording camera; each test reads which fits
// were asked for, with what duration, and which nodes a fit kept.
const OPENING_ZOOM = 0.41

const { camera, motion } = vi.hoisted(() => ({
  camera: {
    current: 1,
    zoomToFit: vi.fn(),
    zoom: vi.fn(),
    resumeAnimation: vi.fn(),
  },
  motion: { reduced: false },
}))

vi.mock('next/dynamic', () => ({
  default: () =>
    function ForceGraph2DStub(props: Record<string, unknown> & { ref?: Ref<unknown> }) {
      useImperativeHandle(props.ref, () => camera, [])
      return <div data-testid="force-graph" />
    },
}))

vi.mock('@/lib/hooks/common/useReducedMotion', () => ({
  useReducedMotion: () => motion.reduced,
}))

import { LABEL_ZOOM_GLIDE_MS, SceneMapCanvas } from './SceneMapCanvas'

const PADDING = 60
const MATADOR = 900001
const SILTBREEZE = 900002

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

// Matador signs Alpha and Beta; Gamma is Beta's neighbour but not Matador's.
// Siltbreeze signs Gamma alone.
const MAP: SceneMap = {
  nodes: [
    node({ id: 1, name: 'Alpha', x: 0, y: 0 }),
    node({ id: 2, name: 'Beta', x: 100, y: 0 }),
    node({ id: 3, name: 'Gamma', x: 2000, y: 0 }),
    node({ id: MATADOR, name: 'Matador Records', kind: 'label', community: -1, x: 50, y: 100 }),
    node({ id: SILTBREEZE, name: 'Siltbreeze', kind: 'label', community: -1, x: 2000, y: 100 }),
  ],
  edges: [
    { source: MATADOR, target: 1, kind: 'spoke', appear: 0 },
    { source: MATADOR, target: 2, kind: 'spoke', appear: 0 },
    { source: 2, target: 3, kind: 'similarity', appear: 0 },
    { source: SILTBREEZE, target: 3, kind: 'spoke', appear: 0 },
  ],
  regions: [],
  artistCount: 3,
  labelCount: 2,
  isolateCount: 0,
  lastMapped: new Date('2026-12-01T04:00:00Z'),
  epoch: new Date('2020-01-01T00:00:00Z'),
}

type Fit = { ms: number; padding: number; kept: number[] | 'all' }

/** Every fit the canvas asked for, in order, with the node ids each kept. */
function fits(): Fit[] {
  return camera.zoomToFit.mock.calls.map(([ms, padding, filter]) => ({
    ms,
    padding,
    kept:
      typeof filter === 'function'
        ? MAP.nodes.filter(n => (filter as (n: { id: number }) => boolean)(n)).map(n => n.id)
        : 'all',
  }))
}

function canvas(props: {
  zoomedHubId?: number | null
  selectedHubId?: number | null
  width?: number
  zoomRequest?: number
}) {
  return (
    <SceneMapCanvas
      map={MAP}
      containerWidth={props.width ?? 1024}
      onSelectArtist={() => {}}
      onSelectHub={() => {}}
      selectedHubId={props.selectedHubId ?? null}
      zoomedHubId={props.zoomedHubId ?? null}
      zoomRequest={props.zoomRequest ?? 0}
      onBackgroundClick={() => {}}
      ariaLabel="test map"
    />
  )
}

describe('SceneMapCanvas: zooming to a label', () => {
  beforeEach(() => {
    camera.current = 1
    camera.zoomToFit.mockImplementation(() => {
      camera.current = OPENING_ZOOM
    })
    camera.zoom.mockImplementation(() => camera.current)
    motion.reduced = false
  })
  afterEach(() => {
    vi.clearAllMocks()
  })

  it('opens on the whole map, fitted at once', () => {
    renderWithProviders(canvas({}))

    expect(fits()).toEqual([{ ms: 0, padding: PADDING, kept: 'all' }])
  })

  it('opens a zoomed label at once: the whole-map fit first, then the label and its artists', () => {
    renderWithProviders(canvas({ zoomedHubId: MATADOR, selectedHubId: MATADOR }))

    expect(fits()).toEqual([
      { ms: 0, padding: PADDING, kept: 'all' },
      { ms: 0, padding: PADDING, kept: [1, 2, MATADOR] },
    ])
    // The opening zoom, which every marker is sized against, is read after the
    // whole-map fit and before the label's.
    const wholeMapFit = camera.zoomToFit.mock.invocationCallOrder[0]
    const labelFit = camera.zoomToFit.mock.invocationCallOrder[1]
    const read = camera.zoom.mock.invocationCallOrder[0]
    expect(read).toBeGreaterThan(wholeMapFit)
    expect(read).toBeLessThan(labelFit)
  })

  it('glides to the label’s artists, and back to the whole map', () => {
    const { rerender } = renderWithProviders(canvas({ selectedHubId: MATADOR }))
    camera.zoomToFit.mockClear()

    rerender(canvas({ selectedHubId: MATADOR, zoomedHubId: MATADOR }))
    expect(fits()).toEqual([{ ms: LABEL_ZOOM_GLIDE_MS, padding: PADDING, kept: [1, 2, MATADOR] }])
    // The tween only advances while the library's loop runs.
    expect(camera.resumeAnimation).toHaveBeenCalled()

    camera.zoomToFit.mockClear()
    rerender(canvas({}))
    expect(fits()).toEqual([{ ms: LABEL_ZOOM_GLIDE_MS, padding: PADDING, kept: 'all' }])
  })

  it('glides back to the zoomed label when its link is pressed again', () => {
    const { rerender } = renderWithProviders(canvas({ zoomedHubId: MATADOR }))
    camera.zoomToFit.mockClear()

    rerender(canvas({ zoomedHubId: MATADOR, zoomRequest: 1 }))

    expect(fits()).toEqual([{ ms: LABEL_ZOOM_GLIDE_MS, padding: PADDING, kept: [1, 2, MATADOR] }])
  })

  it('glides from one label to another', () => {
    const { rerender } = renderWithProviders(canvas({ zoomedHubId: MATADOR }))
    camera.zoomToFit.mockClear()

    rerender(canvas({ zoomedHubId: SILTBREEZE }))

    expect(fits()).toEqual([{ ms: LABEL_ZOOM_GLIDE_MS, padding: PADDING, kept: [3, SILTBREEZE] }])
  })

  it('moves instantly under reduced motion', () => {
    motion.reduced = true
    const { rerender } = renderWithProviders(canvas({}))
    camera.zoomToFit.mockClear()

    rerender(canvas({ zoomedHubId: MATADOR }))
    expect(fits()).toEqual([{ ms: 0, padding: PADDING, kept: [1, 2, MATADOR] }])
    // An instant move still needs the loop running to be painted.
    expect(camera.resumeAnimation).toHaveBeenCalled()

    camera.zoomToFit.mockClear()
    rerender(canvas({}))
    expect(fits()).toEqual([{ ms: 0, padding: PADDING, kept: 'all' }])
  })

  it('does not move the camera when a label is only selected', () => {
    const { rerender } = renderWithProviders(canvas({}))
    camera.zoomToFit.mockClear()

    rerender(canvas({ selectedHubId: MATADOR }))
    rerender(canvas({ selectedHubId: SILTBREEZE }))
    rerender(canvas({ selectedHubId: null }))

    expect(camera.zoomToFit).not.toHaveBeenCalled()
  })

  it('does not move the camera again on a render that changes nothing it fits', () => {
    const { rerender } = renderWithProviders(canvas({ zoomedHubId: MATADOR }))
    camera.zoomToFit.mockClear()

    rerender(canvas({ zoomedHubId: MATADOR, selectedHubId: MATADOR }))

    expect(camera.zoomToFit).not.toHaveBeenCalled()
  })

  it('refits at once, still on the label, when the canvas is resized', () => {
    const { rerender } = renderWithProviders(canvas({ zoomedHubId: MATADOR }))
    camera.zoomToFit.mockClear()

    rerender(canvas({ zoomedHubId: MATADOR, width: 800 }))

    expect(fits()).toEqual([
      { ms: 0, padding: PADDING, kept: 'all' },
      { ms: 0, padding: PADDING, kept: [1, 2, MATADOR] },
    ])
  })

  it('fits the whole map for an id the map does not draw', () => {
    renderWithProviders(canvas({ zoomedHubId: 424242 }))

    expect(fits()).toEqual([{ ms: 0, padding: PADDING, kept: 'all' }])
  })
})
