import { act, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ARRIVAL_ONLY_STOP_MS, BAR_MARK_CANDIDATES } from '../_lib/barMarkCandidates'
import { BarMarkStudy } from './BarMarkStudy'

/** The mark's width caps, as TopBar's phone rule gives them in a 390 bar. */
const BAR_WIDTH = 'max-w-[calc(100cqw-5.25rem)]'
const BAR_WIDTH_WITH_PAUSE = 'max-w-[calc(100cqw-7.5rem)]'

/** What the stub wordmark and the forget did, in order. */
const events = vi.hoisted(() => [] as string[])
const forgetSettleIntroPlayed = vi.hoisted(() => vi.fn(() => events.push('forget')))
const reducedMotion = vi.hoisted(() => ({ value: false }))

vi.mock('@/features/home/components/scrying-grid/ScryingGridWordmark', async () => {
  const { useContext, useLayoutEffect } = await import('react')
  const { RigLabOverridesContext } = await import('@/features/home/components/scrying-grid/rigLabOverrides')
  return {
    forgetSettleIntroPlayed,
    ScryingGridWordmark: function WordmarkStub(props: Record<string, unknown>) {
      const { renderer } = useContext(RigLabOverridesContext)
      // The real mark decides whether to play its arrival in its layout
      // effect at mount.
      useLayoutEffect(() => {
        events.push('mark begins')
      }, [])
      return (
        <div
          data-testid="wordmark"
          data-motion={String(props.motion)}
          data-paused={String(props.paused)}
          data-renderer={String(renderer)}
          data-class={String(props.className)}
        />
      )
    },
  }
})

vi.mock('@/features/home/components/scrying-grid/loadRigEngine', () => ({
  loadRigEngine: () => Promise.resolve({}),
}))

vi.mock('@/lib/hooks/common/useReducedMotion', () => ({
  useReducedMotion: () => reducedMotion.value,
}))

/** Every observer the study creates, so a test can bring mocks into view. */
function trackIntersections() {
  const observers: { callback: IntersectionObserverCallback; element: Element | null }[] = []
  const original = window.IntersectionObserver
  window.IntersectionObserver = class {
    private entry: { callback: IntersectionObserverCallback; element: Element | null }
    constructor(callback: IntersectionObserverCallback) {
      this.entry = { callback, element: null }
      observers.push(this.entry)
    }
    observe(element: Element) {
      this.entry.element = element
    }
    unobserve() {}
    disconnect() {
      this.entry.element = null
    }
    takeRecords() {
      return []
    }
  } as unknown as typeof IntersectionObserver
  const report = (container: Element, isIntersecting: boolean) => {
    act(() => {
      for (const observer of [...observers]) {
        if (observer.element && container.contains(observer.element)) {
          observer.callback([{ isIntersecting } as IntersectionObserverEntry], {} as IntersectionObserver)
        }
      }
    })
  }
  return {
    /** Brings into view every observed element inside `container`. */
    show(container: Element) {
      report(container, true)
    },
    /** Reports every observed element inside `container` out of view, as a
     *  real observer's first report does for an element off screen. */
    hide(container: Element) {
      report(container, false)
    },
    restore() {
      window.IntersectionObserver = original
    },
  }
}

/** Sets whether the tab is hidden and tells the page, as the browser does. */
function setTabHidden(hidden: boolean) {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden })
  act(() => {
    document.dispatchEvent(new Event('visibilitychange'))
  })
}

/** Lets the mocked engine load resolve. */
async function engineLanded() {
  await act(async () => {
    await Promise.resolve()
  })
}

function candidateBlock(id: string): HTMLElement {
  const block = document.querySelector<HTMLElement>(`[data-bar-candidate="${id}"]`)
  if (!block) throw new Error(`no candidate ${id}`)
  return block
}

describe('BarMarkStudy', () => {
  let intersections: ReturnType<typeof trackIntersections>

  beforeEach(() => {
    reducedMotion.value = false
    events.length = 0
    intersections = trackIntersections()
  })

  afterEach(() => {
    // The own property shadows jsdom's getter on Document.prototype.
    delete (document as { hidden?: boolean }).hidden
    intersections.restore()
    vi.useRealTimers()
  })

  it('shows every candidate with what it does, its basis, its pause control and its cost', () => {
    render(<BarMarkStudy />)
    for (const candidate of BAR_MARK_CANDIDATES) {
      const block = within(candidateBlock(candidate.id))
      expect(block.getByRole('heading', { level: 3 })).toHaveTextContent(candidate.name)
      for (const term of ['What it does', 'In this study', 'Basis', 'Pause control', 'Measured cost']) {
        expect(block.getByText(term)).toBeInTheDocument()
      }
    }
  })

  it('shows one candidate with `only`', () => {
    render(<BarMarkStudy only="breath" />)
    expect(document.querySelectorAll('[data-bar-candidate]')).toHaveLength(1)
    expect(candidateBlock('breath')).toBeInTheDocument()
  })

  it('labels the candidates within the study, not with the lab\'s option letters', () => {
    render(<BarMarkStudy />)
    expect(within(candidateBlock('as-is')).getByRole('heading', { level: 3 })).toHaveTextContent(/^A3\.1/)
    expect(within(candidateBlock('breath')).getByRole('heading', { level: 3 })).toHaveTextContent(/^A3\.4/)
  })

  it('mounts a settle candidate once its bar is in view, forgetting the played arrival as it mounts', () => {
    render(<BarMarkStudy only="as-is" />)
    expect(screen.queryAllByTestId('wordmark')).toHaveLength(0)

    intersections.show(candidateBlock('as-is'))

    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-motion', 'settle')
    expect(forgetSettleIntroPlayed).toHaveBeenCalledTimes(1)
  })

  it('mounts a rig candidate only once the rig engine has loaded too', async () => {
    render(<BarMarkStudy only="arrival-only" />)
    intersections.show(candidateBlock('arrival-only'))
    expect(screen.queryAllByTestId('wordmark')).toHaveLength(0)
    expect(forgetSettleIntroPlayed).not.toHaveBeenCalled()

    await engineLanded()

    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-motion', 'rig')
    expect(forgetSettleIntroPlayed).toHaveBeenCalledTimes(1)
  })

  it('reserves the rig stats line before its first reading', () => {
    render(<BarMarkStudy />)
    expect(candidateBlock('rig').querySelector('[data-bar-candidate-stats]')).toBeInTheDocument()
    expect(candidateBlock('as-is').querySelector('[data-bar-candidate-stats]')).not.toBeInTheDocument()
  })

  it('stills arrival-only once its arrival has run in view, and a tap restarts the wait', async () => {
    vi.useFakeTimers()
    render(<BarMarkStudy only="arrival-only" />)
    await arrive('arrival-only')
    const mark = () => screen.getByTestId('wordmark')
    expect(mark()).toHaveAttribute('data-paused', 'false')

    act(() => {
      vi.advanceTimersByTime(ARRIVAL_ONLY_STOP_MS - 1000)
    })
    fireEvent.click(mark())
    intersections.show(candidateBlock('arrival-only'))
    act(() => {
      vi.advanceTimersByTime(ARRIVAL_ONLY_STOP_MS - 1)
    })
    expect(mark()).toHaveAttribute('data-paused', 'false')

    act(() => {
      vi.advanceTimersByTime(1)
    })
    expect(mark()).toHaveAttribute('data-paused', 'true')
  })

  it('does not count a touch that is not a click as a tap', async () => {
    vi.useFakeTimers()
    render(<BarMarkStudy only="arrival-only" />)
    await arrive('arrival-only')
    act(() => {
      vi.advanceTimersByTime(ARRIVAL_ONLY_STOP_MS - 1000)
    })
    fireEvent.pointerDown(screen.getByTestId('wordmark'))
    act(() => {
      vi.advanceTimersByTime(1000)
    })
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-paused', 'true')
  })

  it('does not count time arrival-only spends out of view toward its stop', async () => {
    vi.useFakeTimers()
    render(<BarMarkStudy only="arrival-only" />)
    intersections.show(candidateBlock('arrival-only'))
    await engineLanded()
    // The mounted mark's first report: off screen.
    intersections.hide(candidateBlock('arrival-only'))
    const mark = () => screen.getByTestId('wordmark')

    act(() => {
      vi.advanceTimersByTime(ARRIVAL_ONLY_STOP_MS * 3)
    })
    expect(mark()).toHaveAttribute('data-paused', 'false')

    intersections.show(candidateBlock('arrival-only'))
    act(() => {
      vi.advanceTimersByTime(ARRIVAL_ONLY_STOP_MS - 1)
    })
    expect(mark()).toHaveAttribute('data-paused', 'false')
    act(() => {
      vi.advanceTimersByTime(1)
    })
    expect(mark()).toHaveAttribute('data-paused', 'true')
  })

  it('does not count time arrival-only spends in a hidden tab toward its stop', async () => {
    vi.useFakeTimers()
    render(<BarMarkStudy only="arrival-only" />)
    await arrive('arrival-only')
    const mark = () => screen.getByTestId('wordmark')

    setTabHidden(true)
    act(() => {
      vi.advanceTimersByTime(ARRIVAL_ONLY_STOP_MS * 3)
    })
    expect(mark()).toHaveAttribute('data-paused', 'false')

    setTabHidden(false)
    act(() => {
      vi.advanceTimersByTime(ARRIVAL_ONLY_STOP_MS - 1)
    })
    expect(mark()).toHaveAttribute('data-paused', 'false')
    act(() => {
      vi.advanceTimersByTime(1)
    })
    expect(mark()).toHaveAttribute('data-paused', 'true')
  })

  it('adds up arrival-only\'s time in view across spells out of view', async () => {
    vi.useFakeTimers()
    render(<BarMarkStudy only="arrival-only" />)
    await arrive('arrival-only')
    const mark = () => screen.getByTestId('wordmark')

    act(() => {
      vi.advanceTimersByTime(3000)
    })
    intersections.hide(candidateBlock('arrival-only'))
    act(() => {
      vi.advanceTimersByTime(10_000)
    })
    intersections.show(candidateBlock('arrival-only'))
    act(() => {
      vi.advanceTimersByTime(ARRIVAL_ONLY_STOP_MS - 3000 - 1)
    })
    expect(mark()).toHaveAttribute('data-paused', 'false')
    act(() => {
      vi.advanceTimersByTime(1)
    })
    expect(mark()).toHaveAttribute('data-paused', 'true')
  })

  it('forgets the played arrival just before the mark begins, on mount and on replay', async () => {
    render(<BarMarkStudy only="arrival-only" />)
    await arrive('arrival-only')
    expect(events).toEqual(['forget', 'mark begins'])

    fireEvent.click(screen.getByRole('button', { name: 'Replay arrival' }))
    expect(events).toEqual(['forget', 'mark begins', 'forget', 'mark begins'])
  })

  it('replays arrival-only from the start after it has stilled', async () => {
    vi.useFakeTimers()
    render(<BarMarkStudy only="arrival-only" />)
    await arrive('arrival-only')
    act(() => {
      vi.advanceTimersByTime(ARRIVAL_ONLY_STOP_MS)
    })
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-paused', 'true')

    fireEvent.click(screen.getByRole('button', { name: 'Replay arrival' }))
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-paused', 'false')
    expect(forgetSettleIntroPlayed).toHaveBeenCalledTimes(2)
  })

  it('leaves the other candidates running', async () => {
    vi.useFakeTimers()
    render(<BarMarkStudy only="rig" />)
    await arrive('rig')
    act(() => {
      vi.advanceTimersByTime(ARRIVAL_ONLY_STOP_MS * 4)
    })
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-paused', 'false')
  })

  it('runs every candidate at the bar width until the pause control is drawn in the bar', async () => {
    render(<BarMarkStudy only="rig" />)
    await arrive('rig')
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-class', BAR_WIDTH)
    expect(screen.queryByRole('button', { name: 'Pause animation' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'In the bar (mark 270)' }))

    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-class', BAR_WIDTH_WITH_PAUSE)
    expect(screen.getByRole('button', { name: 'Pause animation' })).toBeInTheDocument()
  })

  it('pauses and plays from the sketched control, which renames itself', async () => {
    render(<BarMarkStudy only="rig" />)
    await arrive('rig')
    fireEvent.click(screen.getByRole('button', { name: 'In the bar (mark 270)' }))

    fireEvent.click(screen.getByRole('button', { name: 'Pause animation' }))
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-paused', 'true')

    fireEvent.click(screen.getByRole('button', { name: 'Play animation' }))
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-paused', 'false')
  })

  it('pauses from the lab button while the sketched control is not drawn', async () => {
    render(<BarMarkStudy only="breath" />)
    await arrive('breath')

    fireEvent.click(screen.getByRole('button', { name: 'Pause' }))
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-paused', 'true')

    fireEvent.click(screen.getByRole('button', { name: 'Play' }))
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-paused', 'false')
  })

  it('offers a pause only for the candidates that need one', () => {
    render(<BarMarkStudy />)
    fireEvent.click(screen.getByRole('button', { name: 'In the bar (mark 270)' }))
    for (const candidate of BAR_MARK_CANDIDATES) {
      const button = within(candidateBlock(candidate.id)).queryByRole('button', { name: 'Pause animation' })
      if (candidate.pauseControl) expect(button).toBeInTheDocument()
      else expect(button).not.toBeInTheDocument()
    }
  })

  it('under reduced motion offers no pause and gives the mark back its width', async () => {
    reducedMotion.value = true
    render(<BarMarkStudy only="rig" />)
    fireEvent.click(screen.getByRole('button', { name: 'In the bar (mark 270)' }))
    await arrive('rig')

    expect(screen.queryByRole('button', { name: 'Pause animation' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Pause' })).not.toBeInTheDocument()
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-class', BAR_WIDTH)
  })

  it('forces the chosen drawing layer on the rig candidates', async () => {
    render(<BarMarkStudy only="rig" initialRenderer="canvas2d" />)
    await arrive('rig')
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-renderer', 'canvas2d')

    fireEvent.click(screen.getByRole('button', { name: 'WebGL2 first' }))
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-renderer', 'webgl2')
  })

  /** Brings a candidate's bar into view, lets the engine land, then brings
   *  the mounted mark into view too. */
  async function arrive(id: string) {
    intersections.show(candidateBlock(id))
    await engineLanded()
    intersections.show(candidateBlock(id))
  }
})

