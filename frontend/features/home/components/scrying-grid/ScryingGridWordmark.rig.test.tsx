import { describe, it, expect, vi, beforeAll, beforeEach, afterEach } from 'vitest'
import { createRef, type Ref } from 'react'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { installMatchMedia } from '@/test/mocks/matchMedia'
import {
  SETTLE_INTRO_PLAYED_KEY,
  ScryingGridWordmark,
  type WordmarkRigHandle,
} from './ScryingGridWordmark'
import { loadRigEngine } from './loadRigEngine'
import type { RigEngine } from './rigEngine'
import type { RigTuning } from './rigTuning'
import { WORDMARK_ONE_LINE } from './wordmarkPresets'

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
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(
      FAKE_CTX as unknown as CanvasRenderingContext2D,
    )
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

  it('fires one along strike as the chase ends', () => {
    render(<Rig />)
    clock.advance(1100)
    expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
    clock.advance(200)
    expect(FAKE_CTX.stroke).toHaveBeenCalled()
  })

  it('strikes on a click, and not while paused', () => {
    window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
    const view = render(<Rig paused />)
    fireEvent.click(screen.getByRole('img'), { clientX: 300, clientY: 50 })
    clock.advance(300)
    expect(FAKE_CTX.stroke).not.toHaveBeenCalled()

    view.rerender(<Rig paused={false} />)
    clock.advance(100)
    expect(FAKE_CTX.stroke).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('img'), { clientX: 300, clientY: 50 })
    clock.advance(100)
    expect(FAKE_CTX.stroke).toHaveBeenCalled()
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

    it('runs the rig once the engine arrives, past the box, with no chase over the frame shown', async () => {
      const pending = deferredLoad()
      const handle = createRef<WordmarkRigHandle>()
      const { container } = render(<Rig rigRef={handle} />)
      expect(handle.current?.readStats().cells).toBe(0)

      await act(async () => pending.resolve(engine))
      expect(clock.pending).toBe(1)
      expect(parseFloat(container.querySelector('canvas')!.style.top)).toBeLessThan(0)
      expect(handle.current?.readStats().cells).toBe(100)
      // The resting frame was the arrival: no chase from faint cells over it.
      expect(lastDrawnAlpha()).toBeGreaterThan(0.5)
      expect(window.sessionStorage.getItem(SETTLE_INTRO_PLAYED_KEY)).toBeNull()

      fireEvent.click(screen.getByRole('img'), { clientX: 300, clientY: 50 })
      clock.advance(100)
      expect(FAKE_CTX.stroke).toHaveBeenCalled()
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
