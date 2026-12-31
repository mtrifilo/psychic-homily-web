import { describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { ShowAllInPlace } from './ShowAllInPlace'

function element(overrides: Partial<React.ComponentProps<typeof ShowAllInPlace>> = {}) {
  return (
    <ShowAllInPlace
      totalLabel="143 radio shows"
      noun="radio shows"
      onOpen={() => {}}
      isOpening={false}
      openFailed={false}
      {...overrides}
    />
  )
}

describe('ShowAllInPlace', () => {
  it('names the whole list and opens it', async () => {
    const onOpen = vi.fn()
    render(element({ onOpen }))
    expect(screen.getByRole('status')).toBeEmptyDOMElement()
    await userEvent.click(screen.getByRole('button', { name: 'Show all 143 radio shows →' }))
    expect(onOpen).toHaveBeenCalledTimes(1)
  })

  it('is one button and one status line through the wait, a failure and a retry', async () => {
    const onOpen = vi.fn()
    const { rerender } = render(element({ onOpen }))
    const button = screen.getByRole('button')
    const status = screen.getByRole('status')
    button.focus()

    rerender(element({ onOpen, isOpening: true }))
    expect(screen.getByRole('button', { name: 'Loading radio shows' })).toBe(button)
    expect(button).toHaveAttribute('aria-disabled', 'true')
    await userEvent.click(button)
    expect(onOpen).not.toHaveBeenCalled()

    rerender(element({ onOpen, openFailed: true }))
    expect(screen.getByText("Couldn't load. Try again.")).toBe(status)
    expect(screen.getByRole('button', { name: 'Show all 143 radio shows →' })).toBe(button)
    expect(button).toHaveFocus()
    await userEvent.click(button)
    expect(onOpen).toHaveBeenCalledTimes(1)

    rerender(element({ onOpen, isOpening: true }))
    expect(status).toBeEmptyDOMElement()
  })
})
