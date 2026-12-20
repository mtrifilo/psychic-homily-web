import { describe, it, expect, vi, beforeAll, beforeEach, afterEach } from 'vitest'
import { createRef, StrictMode, type Ref } from 'react'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { installMatchMedia } from '@/test/mocks/matchMedia'
import {
  SETTLE_INTRO_PLAYED_KEY,
  ScryingGridWordmark,
  type WordmarkRigHandle,
} from './ScryingGridWordmark'
import { loadRigEngine } from './loadRigEngine'
import type { RigEngine } from './rigEngine'
import { RigLabOverridesContext } from './rigLabOverrides'
import { DISPLAY_FRAME_RATE, type RigTuning } from './rigTuning'
import { WORDMARK_ONE_LINE } from './wordmarkPresets'
import {
  createFakeWebGL2,
  liveFakeContexts,
  liveGLObjects,
  type FakeWebGL2,
} from '@/test/fakeWebGL2'

// The literal query, not an import of it: a drifted query must fail here.
const REDUCED_MOTION_QUERY = '(prefers-reduced-motion: reduce)'

// jsdom cannot rasterise text, so sampling returns a fixed row of cells
// across the middle of the 1084x100 box.
const sampleSpy = vi.hoisted(() =>
  vi.fn(() => Array.from({ length: 100 }, (_, i) => ({ x: 40 + i * 10, y: 50 }))),
)
vi.mock('./sampleWordmark', async importOriginal => ({
  ...(await importOriginal<typeof import('./sampleWordmark')>()),
  sampleWordmark: sampleSpy,
}))

// The real loader unless a test sets `load`: then the engine is not loaded
// and each load is the promise `load` returns.
const engineLoad = vi.hoisted(() => ({
  load: null as null | (() => Promise<RigEngine>),
}))
vi.mock('./loadRigEngine', async importOriginal => {
  const actual = await importOriginal<typeof import('./loadRigEngine')>()
  return {
    loadedRigEngine: () => (engineLoad.load ? null : actual.loadedRigEngine()),
    loadRigEngine: () => (engineLoad.load ? engineLoad.load() : actual.loadRigEngine()),
  }
})

const FAKE_CTX = {
  canvas: { width: 0, height: 0 },
  clearRect: vi.fn(),
  setTransform: vi.fn(),
  beginPath: vi.fn(),
  arc: vi.fn(),
  fill: vi.fn(),
  moveTo: vi.fn(),
  lineTo: vi.fn(),
  stroke: vi.fn(),
  drawImage: vi.fn(),
  fillRect: vi.fn(),
  createRadialGradient: () => ({ addColorStop: vi.fn() }),
  createImageData: (w: number, h: number) => ({ data: new Uint8ClampedArray(w * h * 4) }),
  putImageData: vi.fn(),
  fillStyle: '',
  globalAlpha: 1,
}

// jsdom has no WebGL2: a canvas asking for it gets null unless a test sets
// `create`, which then makes its context.
const webgl = {
  create: null as
    | null
    | ((canvas: HTMLCanvasElement, attributes?: WebGLContextAttributes) => WebGL2RenderingContext | null),
}

/** The canvas's halo draws (the frame's, placed above and left of the box)
 *  record the alpha they were drawn at. */
function recordHaloAlphas(): number[] {
  const alphas: number[] = []
  FAKE_CTX.drawImage.mockImplementation((...args: unknown[]) => {
    if (args.length === 3 && (args[1] as number) < 0) alphas.push(FAKE_CTX.globalAlpha)
  })
  return alphas
}

/** The alpha of the last cell drawn. */
function lastDrawnAlpha(): number {
  const match = /rgba\([^)]*,\s*([\d.e-]+)\)$/.exec(FAKE_CTX.fillStyle)
  if (!match) throw new Error(`no rgba fill drawn: ${FAKE_CTX.fillStyle}`)
  return Number(match[1])
}

function installFrameClock() {
  let now = 1000
  let nextId = 1
  const queue = new Map<number, FrameRequestCallback>()
  vi.spyOn(window, 'requestAnimationFrame').mockImplementation(callback => {
    const id = nextId++
    queue.set(id, callback)
    return id
  })
  vi.spyOn(window, 'cancelAnimationFrame').mockImplementation(id => {
    queue.delete(id)
  })
  // Frame timestamps and performance.now() share a timebase, as in a browser.
  vi.spyOn(performance, 'now').mockImplementation(() => now)
  return {
    advance(ms: number) {
      const end = now + ms
      while (now < end) {
        now += 16
        const due = [...queue.values()]
        queue.clear()
        act(() => {
          for (const callback of due) callback(now)
        })
      }
    },
    get pending() {
      return queue.size
    },
  }
}

function installIntersection() {
  const callbacks: IntersectionObserverCallback[] = []
  const original = window.IntersectionObserver
  window.IntersectionObserver = class {
    constructor(callback: IntersectionObserverCallback) {
      callbacks.push(callback)
    }
    observe() {}
    unobserve() {}
    disconnect() {}
    takeRecords() {
      return []
    }
  } as unknown as typeof IntersectionObserver
  return {
    set(isIntersecting: boolean) {
      act(() => {
        for (const callback of callbacks) {
          callback([{ isIntersecting } as IntersectionObserverEntry], {} as IntersectionObserver)
        }
      })
    },
    restore() {
      window.IntersectionObserver = original
    },
  }
}

function setDocumentHidden(hidden: boolean) {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden })
  act(() => {
    document.dispatchEvent(new Event('visibilitychange'))
  })
}

function Rig(props: {
  paused?: boolean
  rigHeld?: boolean
  rigRef?: Ref<WordmarkRigHandle>
  rigTuning?: Partial<RigTuning>
}) {
  return (
    <ScryingGridWordmark
      preset="nameplate"
      lines={WORDMARK_ONE_LINE}
      heading={false}
      motion="rig"
      {...props}
    />
  )
}

describe("ScryingGridWordmark motion='rig'", () => {
  let matchMedia: ReturnType<typeof installMatchMedia>
  let clock: ReturnType<typeof installFrameClock>
  let intersection: ReturnType<typeof installIntersection>

  // Loaded before any mount, so a mount gets the engine at once, as every
  // mount after the first in a page does.
  let engine: RigEngine
  beforeAll(async () => {
    engine = await loadRigEngine()
  })

  beforeEach(() => {
    engineLoad.load = null
    matchMedia = installMatchMedia({ [REDUCED_MOTION_QUERY]: false })
    intersection = installIntersection()
    webgl.create = null
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockImplementation(function (
      this: HTMLCanvasElement,
      type: string,
      attributes?: WebGLContextAttributes,
    ) {
      if (type === '2d') return FAKE_CTX
      return type === 'webgl2' && webgl.create ? webgl.create(this, attributes) : null
    } as unknown as HTMLCanvasElement['getContext'])
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({
      width: 1084,
      height: 100,
      left: 0,
      top: 0,
      right: 1084,
      bottom: 100,
    } as DOMRect)
    clock = installFrameClock()
    for (const fn of [FAKE_CTX.clearRect, FAKE_CTX.arc, FAKE_CTX.stroke]) fn.mockClear()
    FAKE_CTX.drawImage.mockReset()
    FAKE_CTX.globalAlpha = 1
    sampleSpy.mockClear()
    window.sessionStorage.clear()
    FAKE_CTX.fillStyle = ''
  })

  afterEach(() => {
    matchMedia.restore()
    intersection.restore()
    document.documentElement.classList.remove('dark')
    setDocumentHidden(false)
    vi.restoreAllMocks()
  })

  it('runs its loop while on screen: the breath never settles', () => {
    render(<Rig />)
    clock.advance(5000)
    expect(clock.pending).toBe(1)
  })

  it('stops the loop on the resting frame while paused, and runs again when released', () => {
    const view = render(<Rig />)
    clock.advance(200)
    expect(clock.pending).toBe(1)

    view.rerender(<Rig paused />)
    expect(clock.pending).toBe(0)
    expect(lastDrawnAlpha()).toBeGreaterThan(0.85)
    const drawn = FAKE_CTX.clearRect.mock.calls.length
    clock.advance(20_000)
    expect(FAKE_CTX.clearRect.mock.calls.length).toBe(drawn)

    view.rerender(<Rig paused={false} />)
    expect(clock.pending).toBe(1)
  })

  it('starts no loop, draws the resting frame and ignores clicks under reduced motion', () => {
    matchMedia.set(REDUCED_MOTION_QUERY, true)
    render(<Rig />)
    expect(clock.pending).toBe(0)
    expect(FAKE_CTX.arc).toHaveBeenCalled()
    expect(lastDrawnAlpha()).toBeGreaterThan(0.85)

    fireEvent.click(screen.getByRole('img'), { clientX: 300, clientY: 50 })
    fireEvent.pointerMove(screen.getByRole('img'), { clientX: 300, clientY: 50 })
    clock.advance(500)
    expect(clock.pending).toBe(0)
    expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
  })

  it('goes still when reduced motion turns on mid-session', () => {
    render(<Rig />)
    expect(clock.pending).toBe(1)
    matchMedia.set(REDUCED_MOTION_QUERY, true)
    expect(clock.pending).toBe(0)
  })

  it('stops the loop off-screen and resumes it on screen', () => {
    render(<Rig />)
    intersection.set(false)
    expect(clock.pending).toBe(0)
    clock.advance(10_000)
    expect(clock.pending).toBe(0)
    intersection.set(true)
    expect(clock.pending).toBe(1)
  })

  it('stops the loop in a hidden tab and resumes it when the tab is shown', () => {
    render(<Rig />)
    setDocumentHidden(true)
    expect(clock.pending).toBe(0)
    clock.advance(10_000)
    expect(clock.pending).toBe(0)
    setDocumentHidden(false)
    expect(clock.pending).toBe(1)
  })

  it("plays the arrival chase on a client-side mount and records it in settle's once-per-tab key", () => {
    const first = render(<Rig />)
    // The chase opens on faint cells.
    expect(lastDrawnAlpha()).toBeLessThanOrEqual(0.1)
    clock.advance(16)
    expect(window.sessionStorage.getItem(SETTLE_INTRO_PLAYED_KEY)).not.toBeNull()
    first.unmount()

    render(<Rig />)
    // Already played this session: the next arrival starts at rest.
    expect(lastDrawnAlpha()).toBeGreaterThan(0.5)
  })

  it('still plays the arrival chase after a mount that was torn down before its first paint', () => {
    // StrictMode mounts, tears down and mounts again in one commit.
    render(
      <StrictMode>
        <Rig />
      </StrictMode>,
    )
    expect(lastDrawnAlpha()).toBeLessThanOrEqual(0.1)
    clock.advance(16)
    expect(window.sessionStorage.getItem(SETTLE_INTRO_PLAYED_KEY)).not.toBeNull()
  })

  it('fires one along strike as the chase ends', () => {
    render(<Rig />)
    clock.advance(1100)
    expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
    clock.advance(200)
    expect(FAKE_CTX.stroke).toHaveBeenCalled()
  })

  it('strikes on a click', () => {
    window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
    render(<Rig />)
    clock.advance(100)
    expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('img'), { clientX: 300, clientY: 50 })
    clock.advance(100)
    expect(FAKE_CTX.stroke).toHaveBeenCalled()
  })

  describe('with timed strikes off', () => {
    const NO_TIMED_STRIKES = { timedStrikes: false, strikeIntervalMs: [1000, 1000] as const }

    it('plays the chase and its strike, then only breathes: no strike in the next minute', () => {
      render(<Rig rigTuning={NO_TIMED_STRIKES} />)
      clock.advance(1300)
      expect(FAKE_CTX.stroke).toHaveBeenCalled()
      // The closing strike's bolt has died away well within two seconds.
      clock.advance(2000)
      FAKE_CTX.stroke.mockClear()
      clock.advance(60_000)
      expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
      // The breath keeps the loop running.
      expect(clock.pending).toBe(1)
    })

    it('still strikes on a click', () => {
      window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
      render(<Rig rigTuning={NO_TIMED_STRIKES} />)
      clock.advance(5000)
      expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
      fireEvent.click(screen.getByRole('img'), { clientX: 300, clientY: 50 })
      clock.advance(100)
      expect(FAKE_CTX.stroke).toHaveBeenCalled()
    })

    it('starts striking on its timer once timed strikes are turned on', () => {
      window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
      const view = render(<Rig rigTuning={NO_TIMED_STRIKES} />)
      clock.advance(5000)
      expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
      view.rerender(<Rig rigTuning={{ ...NO_TIMED_STRIKES, timedStrikes: true }} />)
      clock.advance(1100)
      expect(FAKE_CTX.stroke).toHaveBeenCalled()
    })
  })

  describe('while paused', () => {
    it('plays no chase, breathes not and strikes nothing by itself', () => {
      render(<Rig paused />)
      expect(lastDrawnAlpha()).toBeGreaterThan(0.85)
      expect(clock.pending).toBe(0)
      clock.advance(30_000)
      expect(clock.pending).toBe(0)
      expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
      expect(window.sessionStorage.getItem(SETTLE_INTRO_PLAYED_KEY)).toBeNull()
    })

    it('lights the cells under the pointer, then is still again once it leaves', () => {
      window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
      render(<Rig paused />)
      const resting = FAKE_CTX.fillStyle
      const mark = screen.getByRole('img')

      // Over the last cell drawn (x 1030).
      fireEvent.pointerMove(mark, { clientX: 1030, clientY: 50 })
      expect(clock.pending).toBe(1)
      clock.advance(200)
      expect(FAKE_CTX.fillStyle).not.toBe(resting)

      fireEvent.pointerLeave(mark)
      clock.advance(5000)
      expect(clock.pending).toBe(0)
      expect(FAKE_CTX.fillStyle).toBe(resting)
      const drawn = FAKE_CTX.clearRect.mock.calls.length
      clock.advance(20_000)
      expect(FAKE_CTX.clearRect.mock.calls.length).toBe(drawn)
      expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
    })

    it('strikes on a click, then stops its loop on the resting frame', () => {
      window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
      render(<Rig paused />)
      fireEvent.click(screen.getByRole('img'), { clientX: 300, clientY: 50 })
      clock.advance(100)
      expect(FAKE_CTX.stroke).toHaveBeenCalled()

      clock.advance(5000)
      expect(clock.pending).toBe(0)
      expect(lastDrawnAlpha()).toBeGreaterThan(0.85)
      FAKE_CTX.stroke.mockClear()
      clock.advance(20_000)
      expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
    })

    // The pointer keeps a paused rig's loop running, so the field steps and
    // draws: the only window in which a timed strike or the breath could leak.
    it('fires no timed strike while the pointer keeps its loop running', () => {
      window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
      render(<Rig paused />)
      fireEvent.pointerMove(screen.getByRole('img'), { clientX: 1030, clientY: 50 })
      // Three times the longest strike interval (10 s).
      clock.advance(30_000)
      expect(clock.pending).toBe(1)
      expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
    })

    it('draws a cell out of the pointer reach at its resting size while the pointer keeps its loop running', () => {
      window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
      render(<Rig paused />)
      // The first cell (x 40), far outside the pointer's 120 px reach at x 1030.
      const radiiAtFirstCell = () =>
        FAKE_CTX.arc.mock.calls.filter(call => call[0] === 40).map(call => call[2] as number)
      const resting = radiiAtFirstCell()
      expect(resting).toHaveLength(1)
      FAKE_CTX.arc.mockClear()

      fireEvent.pointerMove(screen.getByRole('img'), { clientX: 1030, clientY: 50 })
      clock.advance(3000)
      const hovered = radiiAtFirstCell()
      expect(hovered.length).toBeGreaterThan(100)
      expect(new Set(hovered)).toEqual(new Set(resting))
    })

    it('times the next strike from the release, not from a schedule that fell due while paused', () => {
      window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
      const view = render(<Rig paused />)
      const mark = screen.getByRole('img')
      // The pointer runs the field's clock past the first scheduled strike
      // (at most 10 s from mount).
      fireEvent.pointerMove(mark, { clientX: 1030, clientY: 50 })
      clock.advance(12_000)
      fireEvent.pointerLeave(mark)
      clock.advance(5000)
      expect(clock.pending).toBe(0)
      FAKE_CTX.stroke.mockClear()

      view.rerender(<Rig paused={false} />)
      expect(clock.pending).toBe(1)
      // The interval is 5 to 10 s from the release.
      clock.advance(4500)
      expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
      clock.advance(6000)
      expect(FAKE_CTX.stroke).toHaveBeenCalled()
    })
  })

  it('strikes from its handle, and not while paused', () => {
    window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
    const handle = createRef<WordmarkRigHandle>()
    const view = render(<Rig rigRef={handle} paused />)
    act(() => handle.current?.strikeNow())
    clock.advance(200)
    expect(FAKE_CTX.stroke).not.toHaveBeenCalled()

    view.rerender(<Rig rigRef={handle} paused={false} />)
    act(() => handle.current?.strikeNow())
    clock.advance(100)
    expect(FAKE_CTX.stroke).toHaveBeenCalled()
    expect(handle.current?.readStats().cells).toBe(100)
  })

  it('reaches past the box for bolts, but never past the viewport', () => {
    const clientWidth = vi
      .spyOn(Element.prototype, 'clientWidth', 'get')
      .mockReturnValue(1440)
    vi.mocked(HTMLElement.prototype.getBoundingClientRect).mockReturnValue({
      width: 1084,
      height: 100,
      left: 178,
      top: 300,
      right: 1262,
      bottom: 400,
    } as DOMRect)
    const { container } = render(<Rig />)
    const canvas = container.querySelector('canvas')!
    expect(canvas.style.left).toBe('-178px')
    expect(canvas.style.width).toBe('1440px')
    // Above: at least to where a down strike starts.
    expect(parseFloat(canvas.style.top)).toBeLessThanOrEqual(-40)
    expect(parseFloat(canvas.style.height)).toBeGreaterThan(100)
    expect(canvas).toHaveClass('pointer-events-none', 'max-w-none')
    clientWidth.mockRestore()
  })

  it('cancels its frame and its window resize listener on unmount', () => {
    const view = render(<Rig />)
    expect(clock.pending).toBe(1)
    view.unmount()
    expect(clock.pending).toBe(0)
    const drawn = FAKE_CTX.clearRect.mock.calls.length
    act(() => {
      window.dispatchEvent(new Event('resize'))
    })
    // A leaked resize listener would queue its relayout frame here.
    expect(clock.pending).toBe(0)
    clock.advance(100)
    expect(FAKE_CTX.clearRect.mock.calls.length).toBe(drawn)
  })

  it('redraws a quiet field after a theme flip with the breath off', async () => {
    window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
    render(<Rig rigTuning={{ breathAmplitude: 0 }} />)
    clock.advance(500)
    const quiet = FAKE_CTX.clearRect.mock.calls.length
    clock.advance(200)
    // Quiet with the breath off: nothing to redraw.
    expect(FAKE_CTX.clearRect.mock.calls.length).toBe(quiet)

    FAKE_CTX.drawImage.mockClear()
    await act(async () => {
      document.documentElement.classList.add('dark')
    })
    clock.advance(16)
    expect(FAKE_CTX.clearRect.mock.calls.length).toBeGreaterThan(quiet)
    // Dark: the halo is drawn under the cells.
    expect(FAKE_CTX.drawImage).toHaveBeenCalled()
  })

  for (const still of ['paused', 'reduced motion'] as const) {
    it(`redraws a ${still} rig once in the new palette on a theme flip, and starts no loop`, async () => {
      window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
      if (still === 'reduced motion') matchMedia.set(REDUCED_MOTION_QUERY, true)
      render(<Rig paused={still === 'paused'} />)
      expect(clock.pending).toBe(0)
      const halo = recordHaloAlphas()
      const drawn = FAKE_CTX.clearRect.mock.calls.length

      await act(async () => {
        document.documentElement.classList.add('dark')
      })
      expect(FAKE_CTX.clearRect.mock.calls.length).toBe(drawn + 1)
      // Dark's resting frame: the full halo, the cells at 0.32 + 0.68 x 0.72.
      expect(halo).toHaveLength(1)
      expect(halo[0]).toBeCloseTo(0.5, 5)
      expect(lastDrawnAlpha()).toBeCloseTo(0.8096, 4)
      expect(clock.pending).toBe(0)

      clock.advance(5000)
      expect(clock.pending).toBe(0)
      expect(FAKE_CTX.clearRect.mock.calls.length).toBe(drawn + 1)
    })
  }

  it('runs no rig in a settle or rest mark once the page has loaded the engine', () => {
    window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
    for (const motion of ['settle', 'rest'] as const) {
      const view = render(
        <ScryingGridWordmark preset="nameplate" lines={WORDMARK_ONE_LINE} heading={false} motion={motion} />,
      )
      const canvas = view.container.querySelector('canvas')!
      expect(canvas.style.top).toBe('')
      expect(canvas).toHaveClass('inset-0')
      fireEvent.click(screen.getByRole('img'), { clientX: 300, clientY: 50 })
      clock.advance(5000)
      expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
      view.unmount()
    }
  })

  it('leaves no rig offsets on the canvas when the mode changes', () => {
    const view = render(
      <ScryingGridWordmark preset="nameplate" lines={WORDMARK_ONE_LINE} heading={false} motion="rig" />,
    )
    const canvas = view.container.querySelector('canvas')!
    expect(canvas.style.top).not.toBe('')
    view.rerender(
      <ScryingGridWordmark preset="nameplate" lines={WORDMARK_ONE_LINE} heading={false} motion="settle" />,
    )
    expect(canvas.style.left).toBe('')
    expect(canvas.style.top).toBe('')
  })

  it('makes room above the box for a strike origin moved higher', () => {
    const view = render(<Rig rigTuning={{ strikeOriginAbove: 40 }} />)
    const canvas = view.container.querySelector('canvas')!
    expect(parseFloat(canvas.style.top)).toBeGreaterThan(-200)

    view.rerender(<Rig rigTuning={{ strikeOriginAbove: 200 }} />)
    clock.advance(16)
    expect(canvas.style.top).toBe('-200px')
  })

  describe('its drawing layer', () => {
    let fakes: FakeWebGL2[]
    function allowWebGL2(options?: { shadersCompile?: boolean }) {
      webgl.create = canvas => {
        const fake = createFakeWebGL2(canvas, options)
        fakes.push(fake)
        return fake.context
      }
    }
    beforeEach(() => {
      fakes = []
      liveFakeContexts.clear()
    })

    function canvases(container: HTMLElement) {
      return [...container.querySelectorAll('canvas')]
    }

    it('draws with WebGL2 where it can run, on a canvas of its own past the box', () => {
      allowWebGL2()
      const handle = createRef<WordmarkRigHandle>()
      const { container } = render(<Rig rigRef={handle} />)
      expect(handle.current?.readStats().renderer).toBe('webgl2')
      const [canvas2d, glCanvas] = canvases(container)
      expect(glCanvas).toBeDefined()
      expect(parseFloat(glCanvas.style.top)).toBeLessThan(0)
      expect(parseFloat(glCanvas.style.height)).toBeGreaterThan(100)
      expect(canvas2d.width).toBe(0)
      expect(fakes[0].drawArraysInstanced).toHaveBeenCalled()
      expect(FAKE_CTX.arc).not.toHaveBeenCalled()
    })

    it('draws with Canvas 2D, silently, where WebGL2 is unavailable', () => {
      const handle = createRef<WordmarkRigHandle>()
      const { container } = render(<Rig rigRef={handle} />)
      expect(handle.current?.readStats().renderer).toBe('canvas2d')
      expect(canvases(container)).toHaveLength(1)
      expect(FAKE_CTX.arc).toHaveBeenCalled()
    })

    it('draws with Canvas 2D, silently, where the browser would run WebGL2 only in software', () => {
      const logged = vi.spyOn(console, 'error').mockImplementation(() => {})
      // A browser refuses a context that asks to fail on a major performance
      // caveat when only its software rasterizer could serve it.
      webgl.create = (canvas, attributes) => {
        if (attributes?.failIfMajorPerformanceCaveat) return null
        const fake = createFakeWebGL2(canvas)
        fakes.push(fake)
        return fake.context
      }
      const handle = createRef<WordmarkRigHandle>()
      const { container } = render(<Rig rigRef={handle} />)
      expect(handle.current?.readStats().renderer).toBe('canvas2d')
      expect(canvases(container)).toHaveLength(1)
      expect(FAKE_CTX.arc).toHaveBeenCalled()
      expect(logged).not.toHaveBeenCalled()
    })

    it('draws with Canvas 2D when creating the WebGL2 context throws, and logs why outside production', () => {
      const logged = vi.spyOn(console, 'error').mockImplementation(() => {})
      webgl.create = () => {
        throw new Error('context creation refused')
      }
      const handle = createRef<WordmarkRigHandle>()
      render(<Rig rigRef={handle} />)
      expect(handle.current?.readStats().renderer).toBe('canvas2d')
      expect(FAKE_CTX.arc).toHaveBeenCalled()
      expect(logged).toHaveBeenCalledWith(expect.objectContaining({ message: 'context creation refused' }))
    })

    it('draws with Canvas 2D when a shader fails, logs why outside production, and releases the context it made', () => {
      const logged = vi.spyOn(console, 'error').mockImplementation(() => {})
      allowWebGL2({ shadersCompile: false })
      const handle = createRef<WordmarkRigHandle>()
      const { container } = render(<Rig rigRef={handle} />)
      expect(handle.current?.readStats().renderer).toBe('canvas2d')
      expect(logged).toHaveBeenCalledWith(expect.objectContaining({ message: expect.stringContaining('fake') }))
      expect(fakes[0].loseContext).toHaveBeenCalled()
      expect(liveFakeContexts.size).toBe(0)
      expect(canvases(container)).toHaveLength(1)
      expect(FAKE_CTX.arc).toHaveBeenCalled()
    })

    it('hands over to Canvas 2D at once when the context is lost, so the canvas is never blank', () => {
      allowWebGL2()
      const handle = createRef<WordmarkRigHandle>()
      const { container } = render(<Rig rigRef={handle} />)
      clock.advance(100)
      expect(FAKE_CTX.arc).not.toHaveBeenCalled()

      act(() => fakes[0].simulateLoss())
      expect(handle.current?.readStats().renderer).toBe('canvas2d')
      const remaining = canvases(container)
      expect(remaining).toHaveLength(1)
      expect(parseFloat(remaining[0].style.top)).toBeLessThan(0)
      expect(remaining[0].width).toBeGreaterThan(0)
      // Drawn in the same task as the loss, before any frame.
      expect(FAKE_CTX.arc).toHaveBeenCalled()
      clock.advance(100)
      expect(clock.pending).toBe(1)
    })

    it('frees its context, GL objects and canvas on unmount; 20 mounts leave no context live', () => {
      allowWebGL2()
      for (let i = 0; i < 20; i++) {
        const view = render(<Rig />)
        expect(liveFakeContexts.size).toBe(1)
        const fake = fakes[fakes.length - 1]
        expect(liveGLObjects(fake)).toBeGreaterThan(0)
        view.unmount()
        expect(liveGLObjects(fake)).toBe(0)
        expect(fake.lost).toBe(true)
        expect(liveFakeContexts.size).toBe(0)
        expect(view.container.querySelectorAll('canvas')).toHaveLength(0)
      }
    })

    it('looks up only uniforms its shaders declare', () => {
      document.documentElement.classList.add('dark')
      allowWebGL2()
      render(<Rig />)
      expect(fakes[0].undeclaredUniforms).toEqual(new Set())
    })

    it('in dark, rebuilds its halo on a theme flip without leaking, and frees it all on unmount', async () => {
      document.documentElement.classList.add('dark')
      allowWebGL2()
      const view = render(<Rig />)
      const fake = fakes[0]
      const dark = { textures: fake.live.texture.size, framebuffers: fake.live.framebuffer.size }
      // The halo's target; the blur's scratch target is already freed.
      expect(dark.textures).toBe(1)
      expect(dark.framebuffers).toBe(1)

      await act(async () => document.documentElement.classList.remove('dark'))
      expect(fake.live.texture.size).toBe(0)
      expect(fake.live.framebuffer.size).toBe(0)

      await act(async () => document.documentElement.classList.add('dark'))
      expect(fake.live.texture.size).toBe(dark.textures)
      expect(fake.live.framebuffer.size).toBe(dark.framebuffers)
      expect(fakes).toHaveLength(1)

      view.unmount()
      expect(liveGLObjects(fake)).toBe(0)
      expect(liveFakeContexts.size).toBe(0)
    })

    it('makes a new context on a re-run and frees the old one', () => {
      allowWebGL2()
      const view = render(<Rig />)
      matchMedia.set(REDUCED_MOTION_QUERY, true)
      expect(fakes.length).toBeGreaterThan(1)
      expect(liveFakeContexts.size).toBe(1)
      expect(canvases(view.container)).toHaveLength(2)
    })

    it('uses Canvas 2D when Hero Lab forces it, without asking for WebGL2', () => {
      allowWebGL2()
      const handle = createRef<WordmarkRigHandle>()
      render(
        <RigLabOverridesContext.Provider value={{ renderer: 'canvas2d' }}>
          <Rig rigRef={handle} />
        </RigLabOverridesContext.Provider>,
      )
      expect(handle.current?.readStats().renderer).toBe('canvas2d')
      expect(fakes).toHaveLength(0)
    })
  })

  describe('its frame rate', () => {
    function framesDrawnOver(ms: number) {
      const before = FAKE_CTX.clearRect.mock.calls.length
      clock.advance(ms)
      return FAKE_CTX.clearRect.mock.calls.length - before
    }

    it('draws at the rest rate while only the breath moves, and every frame while a strike runs', () => {
      window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
      const handle = createRef<WordmarkRigHandle>()
      render(<Rig rigRef={handle} rigTuning={{ restFrameRate: 30, strikeIntervalMs: [60_000, 60_000] }} />)
      // The takeover rise and settling first.
      clock.advance(500)
      // A 60 Hz clock (16 ms) at a 30 fps rest rate: every second frame.
      const atRest = framesDrawnOver(1600)
      expect(atRest).toBeGreaterThanOrEqual(45)
      expect(atRest).toBeLessThanOrEqual(55)

      act(() => handle.current?.strikeNow())
      expect(framesDrawnOver(320)).toBe(20)
    })

    it('draws every frame at rest with the rate at the display rate', () => {
      window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
      render(<Rig rigTuning={{ restFrameRate: DISPLAY_FRAME_RATE, strikeIntervalMs: [60_000, 60_000] }} />)
      clock.advance(500)
      expect(framesDrawnOver(1600)).toBe(100)
    })
  })

  describe('while its engine loads', () => {
    function deferredLoad() {
      let settle!: { resolve(engine: RigEngine): void; reject(error: Error): void }
      const promise = new Promise<RigEngine>((resolve, reject) => {
        settle = { resolve, reject }
      })
      const load = vi.fn(() => promise)
      engineLoad.load = load
      return { load, ...settle }
    }

    function expectRestingFrameAtTheBox(canvas: HTMLCanvasElement) {
      expect(FAKE_CTX.arc).toHaveBeenCalled()
      expect(canvas.style.width).toBe('1084px')
      expect(canvas.style.height).toBe('100px')
      expect(canvas.style.left).toBe('')
      expect(canvas.style.top).toBe('')
      expect(canvas).toHaveClass('opacity-100')
    }

    it('shows the resting frame at the box, still and inert, until the engine arrives', () => {
      const pending = deferredLoad()
      const { container } = render(<Rig />)
      expect(pending.load).toHaveBeenCalledTimes(1)
      expectRestingFrameAtTheBox(container.querySelector('canvas')!)

      fireEvent.click(screen.getByRole('img'), { clientX: 300, clientY: 50 })
      fireEvent.pointerMove(screen.getByRole('img'), { clientX: 300, clientY: 50 })
      clock.advance(1000)
      expect(clock.pending).toBe(0)
      expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
    })

    it('takes over with the chase due: it runs over the lit cells, never dims them, and records it', async () => {
      const pending = deferredLoad()
      const handle = createRef<WordmarkRigHandle>()
      const { container } = render(<Rig rigRef={handle} />)
      expect(handle.current?.readStats().cells).toBe(0)

      await act(async () => pending.resolve(engine))
      expect(clock.pending).toBe(1)
      expect(parseFloat(container.querySelector('canvas')!.style.top)).toBeLessThan(0)
      expect(handle.current?.readStats().cells).toBe(100)
      // Over the loading frame: the chase does not open on faint cells.
      expect(lastDrawnAlpha()).toBeGreaterThan(0.85)
      clock.advance(16)
      expect(window.sessionStorage.getItem(SETTLE_INTRO_PLAYED_KEY)).not.toBeNull()
      for (let t = 0; t < 1000; t += 64) {
        clock.advance(64)
        expect(lastDrawnAlpha()).toBeGreaterThan(0.5)
      }
      // The chase ends in its along strike.
      expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
      clock.advance(300)
      expect(FAKE_CTX.stroke).toHaveBeenCalled()
    })

    it('takes over with the chase due in dark: the halo rises from nothing with it', async () => {
      document.documentElement.classList.add('dark')
      const pending = deferredLoad()
      render(<Rig />)
      const halo = recordHaloAlphas()
      await act(async () => pending.resolve(engine))
      clock.advance(1100)
      expect(halo.length).toBeGreaterThan(10)
      // The loading frame had no halo: none at first, then it only rises.
      expect(halo[0]).toBeLessThan(0.05)
      for (let i = 1; i < halo.length; i++) expect(halo[i]).toBeGreaterThanOrEqual(halo[i - 1] - 1e-9)
      clock.advance(1000)
      expect(halo[halo.length - 1]).toBeCloseTo(0.5, 5)
    })

    it('takes over on WebGL2 in dark with the chase played: the loading frame goes in the same task, and the halo rises from nothing', async () => {
      // No chase, so the chase's own halo ramp is not what rises.
      window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
      document.documentElement.classList.add('dark')
      const fakes: FakeWebGL2[] = []
      webgl.create = canvas => {
        const fake = createFakeWebGL2(canvas)
        fakes.push(fake)
        return fake.context
      }
      const pending = deferredLoad()
      const { container } = render(<Rig />)
      const loadingCanvas = container.querySelector('canvas')!
      expect(loadingCanvas.width).toBeGreaterThan(0)

      await act(async () => pending.resolve(engine))
      expect(loadingCanvas.width).toBe(0)
      expect(fakes[0].drawArraysInstanced).toHaveBeenCalled()
      clock.advance(2200)
      const halo = fakes[0].floatUniforms.get('u_alpha') ?? []
      expect(halo.length).toBeGreaterThan(10)
      expect(halo[0]).toBeLessThan(0.1)
      for (let i = 1; i < halo.length; i++) expect(halo[i]).toBeGreaterThanOrEqual(halo[i - 1] - 1e-9)
      expect(halo[halo.length - 1]).toBeCloseTo(0.5, 5)
    })

    for (const still of ['paused', 'reduced motion'] as const) {
      it(`takes over ${still}: no chase, and in dark only the halo rises, gently, then the loop stays stopped`, async () => {
        if (still === 'reduced motion') matchMedia.set(REDUCED_MOTION_QUERY, true)
        document.documentElement.classList.add('dark')
        const pending = deferredLoad()
        render(<Rig paused={still === 'paused'} />)
        const halo = recordHaloAlphas()
        await act(async () => pending.resolve(engine))
        // The first rig frame matches the loading frame: no halo yet, and
        // the cells at dark's resting alpha (0.32 + 0.68 x 0.72).
        expect(halo.every(alpha => alpha < 0.01)).toBe(true)
        expect(lastDrawnAlpha()).toBeCloseTo(0.8096, 4)

        clock.advance(600)
        const midway = halo[halo.length - 1]
        expect(midway).toBeGreaterThan(0.05)
        expect(midway).toBeLessThan(0.45)
        clock.advance(1000)
        expect(halo[halo.length - 1]).toBeCloseTo(0.5, 5)
        for (let i = 1; i < halo.length; i++) expect(halo[i]).toBeGreaterThanOrEqual(halo[i - 1] - 1e-9)
        // Risen: nothing runs, nothing struck, no chase recorded.
        expect(clock.pending).toBe(0)
        expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
        expect(window.sessionStorage.getItem(SETTLE_INTRO_PLAYED_KEY)).toBeNull()
        const drawn = FAKE_CTX.clearRect.mock.calls.length
        clock.advance(5000)
        expect(FAKE_CTX.clearRect.mock.calls.length).toBe(drawn)
      })
    }

    it('takes over paused in light with no change and no frames: the two frames are the same', async () => {
      const pending = deferredLoad()
      render(<Rig paused />)
      await act(async () => pending.resolve(engine))
      expect(lastDrawnAlpha()).toBeGreaterThan(0.85)
      expect(clock.pending).toBe(0)
    })

    it('takes over a rig whose chase has played: no chase, from the lit frame, with its loop running', async () => {
      window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
      const pending = deferredLoad()
      render(<Rig />)
      await act(async () => pending.resolve(engine))
      expect(lastDrawnAlpha()).toBeGreaterThan(0.85)
      clock.advance(2000)
      expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
      expect(clock.pending).toBe(1)
    })

    it('waits for a loader Hero Lab supplies, even when the page has the engine', async () => {
      const handle = createRef<WordmarkRigHandle>()
      let land!: (engine: RigEngine) => void
      const loadEngine = vi.fn(() => new Promise<RigEngine>(resolve => (land = resolve)))
      render(
        <RigLabOverridesContext.Provider value={{ loadEngine }}>
          <Rig rigRef={handle} />
        </RigLabOverridesContext.Provider>,
      )
      expect(loadEngine).toHaveBeenCalledTimes(1)
      expect(handle.current?.readStats().cells).toBe(0)
      await act(async () => land(engine))
      expect(handle.current?.readStats().cells).toBe(100)
    })

    it('holds the still loading frame, inert, while held, even with the engine loaded', () => {
      const { container } = render(<Rig rigHeld />)
      expectRestingFrameAtTheBox(container.querySelector('canvas')!)
      fireEvent.click(screen.getByRole('img'), { clientX: 300, clientY: 50 })
      fireEvent.pointerMove(screen.getByRole('img'), { clientX: 300, clientY: 50 })
      clock.advance(5000)
      expect(clock.pending).toBe(0)
      expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
      expect(window.sessionStorage.getItem(SETTLE_INTRO_PLAYED_KEY)).toBeNull()
    })

    it('takes over from the held frame with the chase due once released, over the lit cells', async () => {
      const view = render(<Rig rigHeld />)
      // The answer arrives in a later task, after the held frame is on screen.
      await act(async () => {})
      view.rerender(<Rig />)
      // Over lit cells: nothing dims below the resting frame.
      expect(lastDrawnAlpha()).toBeGreaterThan(0.5)
      clock.advance(16)
      expect(window.sessionStorage.getItem(SETTLE_INTRO_PLAYED_KEY)).not.toBeNull()
      expect(clock.pending).toBe(1)
    })

    it('released paused, plays no chase and starts no loop', async () => {
      const view = render(<Rig rigHeld />)
      await act(async () => {})
      view.rerender(<Rig paused />)
      clock.advance(5000)
      expect(clock.pending).toBe(0)
      expect(window.sessionStorage.getItem(SETTLE_INTRO_PLAYED_KEY)).toBeNull()
      expect(lastDrawnAlpha()).toBeGreaterThan(0.85)
    })

    it('asks for no engine while the mark has no box, and loads it once the box appears', () => {
      const pending = deferredLoad()
      const box = vi.mocked(HTMLElement.prototype.getBoundingClientRect)
      const shown = box()
      box.mockReturnValue({ width: 0, height: 0, left: 0, top: 0, right: 0, bottom: 0 } as DOMRect)
      const observers: ResizeObserverCallback[] = []
      const original = window.ResizeObserver
      window.ResizeObserver = class {
        constructor(callback: ResizeObserverCallback) {
          observers.push(callback)
        }
        observe() {}
        unobserve() {}
        disconnect() {}
      } as unknown as typeof ResizeObserver
      try {
        render(<Rig />)
        act(() => {
          for (const report of observers) report([], {} as ResizeObserver)
        })
        expect(pending.load).not.toHaveBeenCalled()

        box.mockReturnValue(shown)
        act(() => {
          for (const report of observers) report([], {} as ResizeObserver)
        })
        expect(pending.load).toHaveBeenCalledTimes(1)
      } finally {
        window.ResizeObserver = original
      }
    })

    it('stays on the resting frame when the engine fails to load, and reports it only to the console', async () => {
      const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
      const pending = deferredLoad()
      const { container } = render(<Rig />)
      const failure = new Error('chunk failed')
      await act(async () => pending.reject(failure))
      expectRestingFrameAtTheBox(container.querySelector('canvas')!)
      clock.advance(1000)
      expect(clock.pending).toBe(0)
      expect(consoleError).toHaveBeenCalledWith(failure)
    })

    it('does not rebuild a mark switched away from rig when the engine arrives', async () => {
      const pending = deferredLoad()
      const props = { preset: 'nameplate', lines: WORDMARK_ONE_LINE, heading: false } as const
      const view = render(<ScryingGridWordmark {...props} motion="rig" />)
      view.rerender(<ScryingGridWordmark {...props} motion="rest" />)
      const sampled = sampleSpy.mock.calls.length

      await act(async () => pending.resolve(engine))
      expect(sampleSpy.mock.calls.length).toBe(sampled)
    })

    // React 19 drops a state update on an unmounted component silently, so
    // only what the update would start is observable.
    it('starts no loop, frame or listener when unmounted before the engine arrives', async () => {
      const pending = deferredLoad()
      const view = render(<Rig />)
      view.unmount()
      const drawn = FAKE_CTX.clearRect.mock.calls.length

      await act(async () => pending.resolve(engine))
      act(() => {
        window.dispatchEvent(new Event('resize'))
      })
      clock.advance(1000)
      expect(clock.pending).toBe(0)
      expect(FAKE_CTX.clearRect.mock.calls.length).toBe(drawn)
    })
  })
})
