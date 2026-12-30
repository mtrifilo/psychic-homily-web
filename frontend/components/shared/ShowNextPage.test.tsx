import { describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { ShowNextPage } from './ShowNextPage'

function renderPage(overrides: Partial<React.ComponentProps<typeof ShowNextPage>> = {}) {
  const onShowNext = vi.fn()
  render(
    <ShowNextPage
      shown={1100}
      totalLabel="1,143 radio shows"
      noun="radio shows"
      nextCount={43}
      onShowNext={onShowNext}
      isFetching={false}
      isError={false}
      {...overrides}
    />
  )
  return { onShowNext, control: screen.getByRole('button', { name: 'Show next 43 →' }) }
}

describe('ShowNextPage', () => {
  it('names how much is on screen and asks for the next page', async () => {
    const { onShowNext, control } = renderPage()
    expect(screen.getByText('Showing 1,100 of 1,143 radio shows')).toBeInTheDocument()
    expect(screen.getByRole('status')).toBeEmptyDOMElement()
    await userEvent.click(control)
    expect(onShowNext).toHaveBeenCalledTimes(1)
  })

  it('keeps focus and ignores a press while the page loads', async () => {
    const { onShowNext, control } = renderPage({ isFetching: true })
    expect(control).toHaveAttribute('aria-disabled', 'true')
    await userEvent.click(control)
    expect(control).toHaveFocus()
    expect(onShowNext).not.toHaveBeenCalled()
  })

  it('says a page failed, but not while the next try is under way', () => {
    renderPage({ isError: true })
    expect(screen.getByRole('status')).toHaveTextContent("Couldn't load more radio shows. Try again.")
  })

  it('drops the failure while trying again', () => {
    renderPage({ isError: true, isFetching: true })
    expect(screen.getByRole('status')).toBeEmptyDOMElement()
  })
})
