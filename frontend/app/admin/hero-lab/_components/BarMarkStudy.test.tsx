import { act, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ARRIVAL_ONLY_STOP_MS, BAR_MARK_CANDIDATES } from '../_lib/barMarkCandidates'
import { BarMarkStudy } from './BarMarkStudy'

const forgetSettleIntroPlayed = vi.hoisted(() => vi.fn())
const reducedMotion = vi.hoisted(() => ({ value: false }))

vi.mock('@/features/home/components/scrying-grid/ScryingGridWordmark', async () => {
  const { useContext } = await import('react')
  const { RigLabOverridesContext } = await import('@/features/home/components/scrying-grid/rigLabOverrides')
  return {
    forgetSettleIntroPlayed,
    ScryingGridWordmark: function WordmarkStub(props: Record<string, unknown>) {
      const { renderer } = useContext(RigLabOverridesContext)
      return (
        <div
          data-testid="wordmark"
          data-motion={String(props.motion)}
          data-paused={String(props.paused)}
          data-renderer={String(renderer)}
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
  return {
    /** Brings into view every observed element inside `container`. */
    show(container: Element) {
      act(() => {
        for (const observer of [...observers]) {
          if (observer.element && container.contains(observer.element)) {
            observer.callback([{ isIntersecting: true } as IntersectionObserverEntry], {} as IntersectionObserver)
          }
        }
      })
    },
    restore() {
      window.IntersectionObserver = original
    },
  }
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
    intersections = trackIntersections()
  })

  afterEach(() => {
    intersections.restore()
    vi.useRealTimers()
  })

  it('shows every candidate with what it does, its basis, its pause control and its cost', () => {
    render(<BarMarkStudy />)
    for (const candidate of BAR_MARK_CANDIDATES) {
      const block = within(candidateBlock(candidate.id))
      expect(block.getByRole('heading', { level: 3 })).toHaveTextContent(candidate.name)
      for (const term of ['What it does', 'Basis', 'Pause control', 'Measured cost']) {
        expect(block.getByText(term)).toBeInTheDocument()
      }
    }
  })

  it('shows one candidate with `only`', () => {
    render(<BarMarkStudy only="breath" />)
    expect(document.querySelectorAll('[data-bar-candidate]')).toHaveLength(1)
    expect(candidateBlock('breath')).toBeInTheDocument()
  })

  it('mounts a candidate only once its mock is in view, forgetting the played arrival first', () => {
    render(<BarMarkStudy />)
    expect(screen.queryAllByTestId('wordmark')).toHaveLength(0)

    intersections.show(candidateBlock('arrival-only'))

    const marks = screen.getAllByTestId('wordmark')
    expect(marks).toHaveLength(1)
    expect(marks[0]).toHaveAttribute('data-motion', 'rig')
    expect(forgetSettleIntroPlayed).toHaveBeenCalledTimes(1)
  })

  it('stills arrival-only once its arrival has run, and a tap restarts the wait', async () => {
    vi.useFakeTimers()
    render(<BarMarkStudy only="arrival-only" />)
    intersections.show(candidateBlock('arrival-only'))
    await engineLanded()
    const mark = () => screen.getByTestId('wordmark')
    expect(mark()).toHaveAttribute('data-paused', 'false')

    act(() => {
      vi.advanceTimersByTime(ARRIVAL_ONLY_STOP_MS - 1000)
    })
    fireEvent.pointerDown(mark())
    await engineLanded()
    act(() => {
      vi.advanceTimersByTime(ARRIVAL_ONLY_STOP_MS - 1)
    })
    expect(mark()).toHaveAttribute('data-paused', 'false')

    act(() => {
      vi.advanceTimersByTime(1)
    })
    expect(mark()).toHaveAttribute('data-paused', 'true')
  })

  it('replays arrival-only from the start after it has stilled', async () => {
    vi.useFakeTimers()
    render(<BarMarkStudy only="arrival-only" />)
    intersections.show(candidateBlock('arrival-only'))
    await engineLanded()
    act(() => {
      vi.advanceTimersByTime(ARRIVAL_ONLY_STOP_MS)
    })
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-paused', 'true')

    fireEvent.click(screen.getByRole('button', { name: 'Replay arrival' }))
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-paused', 'false')
    expect(forgetSettleIntroPlayed).toHaveBeenCalledTimes(2)
  })

  it('leaves the other candidates running', () => {
    vi.useFakeTimers()
    render(<BarMarkStudy only="rig" />)
    intersections.show(candidateBlock('rig'))
    act(() => {
      vi.advanceTimersByTime(ARRIVAL_ONLY_STOP_MS * 4)
    })
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-paused', 'false')
  })

  it('pauses and plays from the sketched control, which renames itself', () => {
    render(<BarMarkStudy only="rig" />)
    intersections.show(candidateBlock('rig'))

    fireEvent.click(screen.getByRole('button', { name: 'Pause animation' }))
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-paused', 'true')

    fireEvent.click(screen.getByRole('button', { name: 'Play animation' }))
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-paused', 'false')
  })

  it('draws the pause control only for the candidates that need one', () => {
    render(<BarMarkStudy />)
    for (const candidate of BAR_MARK_CANDIDATES) {
      const button = within(candidateBlock(candidate.id)).queryByRole('button', { name: 'Pause animation' })
      if (candidate.pauseControl) expect(button).toBeInTheDocument()
      else expect(button).not.toBeInTheDocument()
    }
  })

  it('hides the pause control under reduced motion', () => {
    reducedMotion.value = true
    render(<BarMarkStudy />)
    expect(screen.queryByRole('button', { name: 'Pause animation' })).not.toBeInTheDocument()
  })

  it('forces the chosen drawing layer on the rig candidates', () => {
    render(<BarMarkStudy only="rig" initialRenderer="canvas2d" />)
    intersections.show(candidateBlock('rig'))
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-renderer', 'canvas2d')

    fireEvent.click(screen.getByRole('button', { name: 'WebGL2 first' }))
    expect(screen.getByTestId('wordmark')).toHaveAttribute('data-renderer', 'webgl2')
  })
})
