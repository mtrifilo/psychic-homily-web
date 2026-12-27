import { Activity } from 'react'
import { hydrateRoot } from 'react-dom/client'
import { renderToString } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { act, fireEvent, render, screen, within } from '@testing-library/react'
import { CLICK_REPLAY_SCRIPT } from '@/lib/hydration/clickReplay'
import { clickAsUser, installTrustedEventBridge } from '@/lib/hydration/testing/trustedEvents'
import type { LabelMate } from '../types'
import { LabelMates } from './LabelProfile'

function mate(n: number, overrides: Partial<LabelMate> = {}): LabelMate {
  return {
    id: n,
    slug: `mate-${n}`,
    name: `Mate ${n}`,
    shared_artist_count: 2,
    shared_artist_names: ['Cold Cave', 'Iceage'],
    ...overrides,
  }
}

const mates = (count: number) => Array.from({ length: count }, (_, i) => mate(i + 1))

describe('LabelMates', () => {
  it('renders nothing, heading included, without a mate', () => {
    const { container } = render(<LabelMates mates={[]} total={0} />)
    expect(container).toBeEmptyDOMElement()
  })

  it('names each label with its shared count and the shared artists', () => {
    render(
      <LabelMates
        mates={[
          mate(1, {
            slug: 'in-the-red-records',
            name: 'In the Red Records',
            shared_artist_count: 8,
            shared_artist_names: ['Bassholes', 'Jay Reatard'],
          }),
          mate(2, { name: 'Dais Records' }),
        ]}
        total={2}
      />
    )
    expect(screen.getByRole('heading', { name: 'Labels that share artists 2' })).toBeInTheDocument()
    const [first, second] = screen.getAllByRole('listitem')
    expect(within(first).getByRole('link', { name: 'In the Red Records' })).toHaveAttribute(
      'href',
      '/labels/in-the-red-records'
    )
    expect(first).toHaveTextContent('8 artists')
    expect(first).toHaveTextContent('Bassholes, Jay Reatard and 6 more')
    expect(second).toHaveTextContent('Cold Cave and Iceage')
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('shows five and opens the rest in place', () => {
    render(<LabelMates mates={mates(7)} total={7} />)
    expect(screen.getAllByRole('listitem')).toHaveLength(5)
    fireEvent.click(screen.getByRole('button', { name: 'Show all 7 →' }))
    expect(screen.getAllByRole('listitem')).toHaveLength(7)
    expect(screen.queryByRole('button')).toBeNull()
    expect(screen.queryByText(/^Showing/)).toBeNull()
  })

  it('moves focus to the first label it reveals, since the control goes away', () => {
    render(<LabelMates mates={mates(7)} total={7} />)
    const control = screen.getByRole('button', { name: 'Show all 7 →' })
    control.focus()
    fireEvent.click(control)
    expect(screen.getByRole('link', { name: 'Mate 6' })).toHaveFocus()
  })

  it('leaves focus alone when a kept page is shown again', () => {
    const page = (mode: 'visible' | 'hidden') => (
      <>
        <button type="button">Elsewhere</button>
        <Activity mode={mode}>
          <LabelMates mates={mates(7)} total={7} />
        </Activity>
      </>
    )
    const { rerender } = render(page('visible'))
    fireEvent.click(screen.getByRole('button', { name: 'Show all 7 →' }))
    const elsewhere = screen.getByRole('button', { name: 'Elsewhere' })
    elsewhere.focus()
    rerender(page('hidden'))
    rerender(page('visible'))
    expect(elsewhere).toHaveFocus()
  })

  it('opens, and moves focus, for a click made before the page hydrates', () => {
    const teardownBridge = installTrustedEventBridge()
    new Function(CLICK_REPLAY_SCRIPT)()
    const container = document.createElement('div')
    document.body.appendChild(container)
    const section = <LabelMates mates={mates(7)} total={7} />
    container.innerHTML = renderToString(section)
    clickAsUser(within(container).getByRole('button', { name: 'Show all 7 →' }))

    act(() => {
      hydrateRoot(container, section)
    })
    expect(within(container).getAllByRole('listitem')).toHaveLength(7)
    expect(within(container).getByRole('link', { name: 'Mate 6' })).toHaveFocus()

    container.remove()
    teardownBridge()
  })

  it('promises only the rows it holds when the total is larger', () => {
    render(<LabelMates mates={mates(6)} total={130} />)
    expect(screen.queryByText(/^Showing/)).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Show 6 of 130 →' }))
    expect(screen.getByText('Showing 6 of 130 labels')).toBeInTheDocument()
  })
})
