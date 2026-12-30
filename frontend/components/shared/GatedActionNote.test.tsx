import { useRef } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen } from '@testing-library/react'
import type { GatedActionNoteState } from '@/lib/hooks/common/useAuthGatedAction'
import { GatedActionNote } from './GatedActionNote'

const close = vi.fn()
const retry = vi.fn()

function Harness({
  note,
  disabled,
}: {
  note: Partial<GatedActionNoteState> | null
  disabled?: boolean
}) {
  const anchorRef = useRef<HTMLButtonElement>(null)
  return (
    <>
      <button ref={anchorRef} disabled={disabled}>
        Follow
      </button>
      <input aria-label="Search" />
      <GatedActionNote
        note={
          note && {
            status: 'done',
            attempt: 0,
            isRetrying: false,
            retry,
            close,
            ...note,
          }
        }
        anchorRef={anchorRef}
        done="Following Quiet Meridian."
        failed="Couldn't follow Quiet Meridian."
      />
    </>
  )
}

describe('GatedActionNote', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.clearAllMocks()
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('closes a success by itself, but not under the pointer or the focus', () => {
    render(<Harness note={{}} />)
    const note = screen.getByTestId('gated-action-done')

    fireEvent.pointerEnter(note)
    act(() => vi.advanceTimersByTime(60_000))
    expect(close).not.toHaveBeenCalled()
    fireEvent.pointerLeave(note)
    fireEvent.focus(screen.getByLabelText('Dismiss'))
    act(() => vi.advanceTimersByTime(60_000))
    expect(close).not.toHaveBeenCalled()

    fireEvent.blur(screen.getByLabelText('Dismiss'))
    act(() => vi.advanceTimersByTime(6000))
    expect(close).toHaveBeenCalledTimes(1)
  })

  it('does not close when the pointer leaves while focus is still inside', () => {
    render(<Harness note={{}} />)
    const note = screen.getByTestId('gated-action-done')
    fireEvent.pointerEnter(note)
    act(() => screen.getByLabelText('Dismiss').focus())
    fireEvent.pointerLeave(note)
    act(() => vi.advanceTimersByTime(60_000))
    expect(close).not.toHaveBeenCalled()

    act(() => screen.getByLabelText('Dismiss').blur())
    act(() => vi.advanceTimersByTime(6000))
    expect(close).toHaveBeenCalledTimes(1)
  })

  it('does not close when focus leaves while the pointer is still inside', () => {
    render(<Harness note={{}} />)
    const note = screen.getByTestId('gated-action-done')
    act(() => screen.getByLabelText('Dismiss').focus())
    fireEvent.pointerEnter(note)
    act(() => screen.getByLabelText('Dismiss').blur())
    act(() => vi.advanceTimersByTime(60_000))
    expect(close).not.toHaveBeenCalled()
  })

  it('keeps a refusal up until it is closed', () => {
    render(<Harness note={{ status: 'failed', attempt: 1 }} />)
    act(() => vi.advanceTimersByTime(600_000))
    expect(close).not.toHaveBeenCalled()

    fireEvent.keyDown(document, { key: 'Escape' })
    expect(close).toHaveBeenCalledTimes(1)
  })

  it('returns focus to the control when it closes from inside', () => {
    render(<Harness note={{ status: 'failed', attempt: 1 }} />)
    screen.getByLabelText('Dismiss').focus()
    fireEvent.click(screen.getByLabelText('Dismiss'))

    expect(screen.getByText('Follow')).toHaveFocus()
  })

  it('keeps focus on Try again while it runs, and ignores more presses', () => {
    const { rerender } = render(<Harness note={{ status: 'failed', attempt: 1 }} />)
    const again = screen.getByText('Try again')
    again.focus()
    fireEvent.click(again)
    expect(retry).toHaveBeenCalledTimes(1)

    rerender(<Harness note={{ status: 'failed', attempt: 1, isRetrying: true }} />)
    fireEvent.click(again)
    expect(retry).toHaveBeenCalledTimes(1)
    expect(again).toHaveFocus()
    expect(again).toHaveAttribute('aria-disabled', 'true')
  })

  it('moves focus to the control when Try again works, once it can take it', () => {
    const { rerender } = render(<Harness note={{ status: 'failed', attempt: 1 }} />)
    act(() => screen.getByText('Try again').focus())
    rerender(<Harness note={{ status: 'done' }} disabled />)
    expect(document.body).toHaveFocus()

    rerender(<Harness note={{ status: 'done' }} />)
    expect(screen.getByText('Follow')).toHaveFocus()
  })

  it('leaves focus where the viewer has put it since', () => {
    const { rerender } = render(<Harness note={{ status: 'failed', attempt: 1 }} />)
    act(() => screen.getByText('Try again').focus())
    rerender(<Harness note={{ status: 'done' }} disabled />)
    act(() => screen.getByLabelText('Search').focus())
    rerender(<Harness note={{ status: 'done' }} />)
    expect(screen.getByLabelText('Search')).toHaveFocus()
  })

  it('announces a repeated refusal as a new message', () => {
    const { rerender } = render(<Harness note={{ status: 'failed', attempt: 1 }} />)
    const first = screen.getByText("Couldn't follow Quiet Meridian.")
    rerender(<Harness note={{ status: 'failed', attempt: 2 }} />)

    expect(screen.getByText("Couldn't follow Quiet Meridian.")).not.toBe(first)
  })
})
