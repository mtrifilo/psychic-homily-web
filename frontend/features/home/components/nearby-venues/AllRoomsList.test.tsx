import { describe, it, expect } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AllRoomsList } from './AllRoomsList'
import type { AllRoomsRow } from '../../nearbyVenues'

const PHOENIX = { city: 'Phoenix', state: 'AZ' }

const ROWS: AllRoomsRow[] = [
  { id: 1, name: 'Yucca Tap Room', href: '/venues/yucca', locality: 'Tempe', count: '58 upcoming' },
  { id: 2, name: 'Last Exit Live', href: '/venues/last-exit', locality: '', count: '12 upcoming' },
  { id: 3, name: 'Mesa Arts Center', href: '/venues/mesa-arts', locality: 'Mesa', count: 'Nothing booked' },
]

describe('AllRoomsList', () => {
  it('is one tab stop while collapsed: a button marked to show only on focus, its list hidden', async () => {
    const user = userEvent.setup()
    render(
      <>
        <a href="#before">before</a>
        <AllRoomsList rows={ROWS} city={PHOENIX} />
        <a href="#after">after</a>
      </>,
    )
    const toggle = screen.getByRole('button', { name: 'List all 3 rooms in this area' })
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    expect(toggle).toHaveClass('sr-only', 'focus:not-sr-only')
    expect(screen.getByTestId('nearby-venues-all-rooms')).not.toBeVisible()

    // One tab stop: the rooms' links are not in the tab order while collapsed.
    await user.tab()
    await user.tab()
    expect(toggle).toHaveFocus()
    await user.tab()
    expect(screen.getByRole('link', { name: 'after' })).toHaveFocus()
  })

  it('lists every room when opened, each a link with its count, and names a city outside the section city', async () => {
    const user = userEvent.setup()
    render(<AllRoomsList rows={ROWS} city={PHOENIX} />)
    const toggle = screen.getByRole('button', { name: 'List all 3 rooms in this area' })
    await user.click(toggle)

    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    // Stays visible once opened, so whoever opened it can close it.
    expect(toggle).not.toHaveClass('sr-only')
    const list = screen.getByRole('list', { name: 'Rooms in the Phoenix, AZ area' })
    expect(list).toBeVisible()
    expect(toggle).toHaveAttribute('aria-controls', list.id)
    const items = within(list).getAllByRole('listitem')
    expect(items.map((item) => item.textContent)).toEqual([
      'Yucca Tap RoomTempe58 upcoming',
      'Last Exit Live12 upcoming',
      'Mesa Arts CenterMesaNothing booked',
    ])
    expect(within(list).getByRole('link', { name: 'Mesa Arts Center' })).toHaveAttribute(
      'href',
      '/venues/mesa-arts',
    )

    await user.click(toggle)
    expect(list).not.toBeVisible()
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
  })

  it('counts a lone room in the singular', () => {
    render(<AllRoomsList rows={ROWS.slice(0, 1)} city={PHOENIX} />)
    expect(screen.getByRole('button', { name: 'List the 1 room in this area' })).toBeInTheDocument()
  })

  it('starts collapsed on every mount', async () => {
    const user = userEvent.setup()
    const { unmount } = render(<AllRoomsList rows={ROWS} city={PHOENIX} />)
    await user.click(screen.getByRole('button', { name: /List all/ }))
    unmount()
    render(<AllRoomsList rows={ROWS} city={PHOENIX} />)
    expect(screen.getByRole('button', { name: /List all/ })).toHaveAttribute('aria-expanded', 'false')
  })
})
