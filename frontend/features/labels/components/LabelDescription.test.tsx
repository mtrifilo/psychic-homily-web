import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { installImmediateResizeObserver } from '@/test/mocks/resizeObserver'
import { LabelDescription } from './LabelDescription'

const LONG = 'Matador is an independent label from New York. '.repeat(6).trim()

/** jsdom lays nothing out, so the paragraph's box is stated. */
function layOut(box: { width: number; full: number; shown: number }) {
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(box.width)
  vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get').mockReturnValue(box.full)
  vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(box.shown)
}

afterEach(() => vi.restoreAllMocks())

describe('LabelDescription', () => {
  it('cuts a long text to two lines, opens it in place and closes it again', () => {
    layOut({ width: 358, full: 120, shown: 40 })
    render(<LabelDescription text={LONG} />)

    const text = screen.getByText(LONG)
    expect(text).toHaveClass('line-clamp-2')
    fireEvent.click(screen.getByRole('button', { name: 'Read more' }))
    expect(text).not.toHaveClass('line-clamp-2')
    const close = screen.getByRole('button', { name: 'Show less' })
    expect(close).toHaveAttribute('aria-expanded', 'true')
    fireEvent.click(close)
    expect(text).toHaveClass('line-clamp-2')
    expect(screen.getByRole('button', { name: 'Read more' })).toBeInTheDocument()
  })

  it('has no control when two lines hold the text, whatever its length', () => {
    layOut({ width: 700, full: 40, shown: 40 })
    render(<LabelDescription text={LONG} />)
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('offers the control for a text that is short in characters but does not fit', () => {
    layOut({ width: 200, full: 60, shown: 40 })
    render(<LabelDescription text="An independent label from New York." />)
    expect(screen.getByRole('button', { name: 'Read more' })).toBeInTheDocument()
  })

  it('measures again when the width changes, and keeps its guess while it is not shown', () => {
    const observer = installImmediateResizeObserver()
    try {
      layOut({ width: 0, full: 0, shown: 0 })
      render(<LabelDescription text={LONG} />)
      expect(screen.getByRole('button', { name: 'Read more' })).toBeInTheDocument()
      layOut({ width: 1000, full: 40, shown: 40 })
      act(() => observer.fireResize(1000))
      expect(screen.queryByRole('button')).toBeNull()
    } finally {
      observer.restore()
    }
  })
})
