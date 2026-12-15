import { describe, it, expect, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { venueFixture } from '@/test/venueFixture'
import { placeRooms, venueMarks } from '../../nearbyVenues'
import { NearbyVenuesCard } from './NearbyVenuesCard'

const MESA = { city: 'Mesa', latitude: 33.4152, longitude: -111.8315 }
const venue = (id: number, overrides: Parameters<typeof venueFixture>[1]) =>
  venueFixture(id, { ...MESA, ...overrides })

const [ROOM] = venueMarks(
  placeRooms([
    venue(1, {
      name: 'Crescent Ballroom',
      slug: 'crescent-ballroom',
      street_latitude: 33.45,
      street_longitude: -112.07,
      upcoming_show_count: 64,
      next_show_date: '2026-12-15',
      next_show_artists: ['Venna'],
    }),
  ]),
)
const [QUIET] = venueMarks(
  placeRooms([venue(2, { name: 'Linger Longer Lounge', street_latitude: 33.5, street_longitude: -112.1 })]),
)
const [STACK] = venueMarks(
  placeRooms([venue(3, { name: 'Mesa Arts Center' }), venue(4, { name: 'The Rock' })]),
)

describe('NearbyVenuesCard', () => {
  it('names the room, its next show by bill, its count, and links its page twice', () => {
    render(<NearbyVenuesCard mark={ROOM} bottomPx={30} onClose={vi.fn()} />)
    expect(screen.getByRole('group', { name: 'Crescent Ballroom' })).toBeInTheDocument()
    expect(screen.getByText('Next: Tue, Dec 15 · Venna')).toBeInTheDocument()
    expect(screen.getByText('64 shows coming up')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Crescent Ballroom' })).toHaveAttribute('href', '/venues/crescent-ballroom')
    expect(screen.getByRole('link', { name: 'Venue page →' })).toHaveAttribute('href', '/venues/crescent-ballroom')
  })

  it('says a quiet room has nothing booked', () => {
    render(<NearbyVenuesCard mark={QUIET} bottomPx={30} onClose={vi.fn()} />)
    expect(screen.getByText('Nothing booked right now')).toBeInTheDocument()
    expect(screen.queryByText(/coming up/)).not.toBeInTheDocument()
  })

  it('lists a counted mark’s rooms, each a link', () => {
    render(<NearbyVenuesCard mark={STACK} bottomPx={30} onClose={vi.fn()} />)
    expect(screen.getByText('2 rooms at the Mesa city centre')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Mesa Arts Center' })).toHaveAttribute('href', '/venues/v-3')
    expect(screen.getByRole('link', { name: 'The Rock' })).toHaveAttribute('href', '/venues/v-4')
    expect(screen.getAllByText('Nothing booked')).toHaveLength(2)
  })

  it('docks where its parent says, above the credit', () => {
    render(<NearbyVenuesCard mark={ROOM} bottomPx={30} onClose={vi.fn()} />)
    expect(screen.getByTestId('nearby-venues-card')).toHaveStyle({ bottom: '30px' })
  })

  it('closes from its 44px close button', async () => {
    const user = userEvent.setup()
    const onClose = vi.fn()
    render(<NearbyVenuesCard mark={ROOM} bottomPx={30} onClose={onClose} />)

    const close = screen.getByRole('button', { name: 'Close Crescent Ballroom' })
    expect(close).toHaveClass('size-11')
    await user.click(close)
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('caps its height and scrolls a counted mark’s rows instead', () => {
    render(
      <NearbyVenuesCard mark={STACK} bottomPx={30} maxHeight="calc(100% - 86px)" onClose={vi.fn()} />,
    )
    expect(screen.getByTestId('nearby-venues-card')).toHaveStyle({ maxHeight: 'calc(100% - 86px)' })
    expect(screen.getByRole('list')).toHaveClass('overflow-y-auto')
  })
})
