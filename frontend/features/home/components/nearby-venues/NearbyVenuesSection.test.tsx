import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { HomeShowCitySelection } from '@/features/shows/hooks/useHomeShowCitySelection'
import type { VenueWithShowCount } from '@/features/venues/types'

// The map pane is its own concern (NearbyVenuesMap tests); here it only says
// which marks it was handed, so this file needs no MapLibre.
vi.mock('./NearbyVenuesMapPane', () => ({
  NEARBY_VENUES_PANE_CLASS: 'pane',
  NearbyVenuesMapPane: ({ marks }: { marks: unknown[] }) => (
    <div data-testid="map-pane" data-marks={marks.length} />
  ),
}))

let selection: Partial<HomeShowCitySelection>
vi.mock('@/features/shows/hooks/useHomeShowCitySelection', () => ({
  useHomeShowCitySelection: () => selection,
}))

const venuesCalls: { city?: string; state?: string; enabled?: boolean }[] = []
let venuesResult: { data?: { venues: VenueWithShowCount[] }; isError?: boolean; isPlaceholderData?: boolean }
vi.mock('@/features/venues/hooks/useVenues', () => ({
  useVenues: (options: { city?: string; state?: string; enabled?: boolean }) => {
    venuesCalls.push(options)
    return venuesResult
  },
}))

import { NearbyVenuesSection } from './NearbyVenuesSection'

const PHOENIX = { city: 'Phoenix', state: 'AZ' }

function venue(id: number, overrides: Partial<VenueWithShowCount> = {}): VenueWithShowCount {
  return {
    id,
    slug: `v-${id}`,
    name: `Venue ${id}`,
    city: 'Phoenix',
    state: 'AZ',
    address: '1 Main St',
    verified: true,
    upcoming_show_count: 0,
    latitude: 33.4484,
    longitude: -112.074,
    street_latitude: 33.45 + id / 1000,
    street_longitude: -112.07,
    created_at: '',
    updated_at: '',
    ...overrides,
  }
}

const ROOMS = [
  venue(1, { name: 'Crescent Ballroom', upcoming_show_count: 64, next_show_date: '2026-12-15' }),
  venue(2, { name: 'Yucca Tap Room', city: 'Tempe', upcoming_show_count: 58, next_show_date: '2026-12-15' }),
  venue(3, { name: 'Quiet Room' }),
]

function selectionFor(overrides: Partial<HomeShowCitySelection> = {}): Partial<HomeShowCitySelection> {
  return {
    cities: [
      { city: 'Phoenix', state: 'AZ', count: 40 },
      { city: 'Tucson', state: 'AZ', count: 12 },
    ],
    effectiveCities: [PHOENIX],
    source: 'favorites',
    isResolving: false,
    ...overrides,
  }
}

beforeEach(() => {
  selection = selectionFor()
  venuesResult = { data: { venues: ROOMS } }
  venuesCalls.length = 0
})

describe('NearbyVenuesSection', () => {
  it('reads the metro of the resolved city, with the next-show fields', () => {
    render(<NearbyVenuesSection id="venues" />)
    expect(venuesCalls.at(-1)).toMatchObject({
      city: 'Phoenix',
      state: 'AZ',
      metroRollup: true,
      includeRail: true,
      limit: 100,
      enabled: true,
    })
  })

  it('names the city, counts its rooms, and links every room and the Atlas', () => {
    render(<NearbyVenuesSection id="venues" />)
    expect(screen.getByRole('heading', { level: 2, name: 'Venues near you' })).toBeInTheDocument()
    expect(screen.getByText('Phoenix, AZ · 3 rooms · 2 with shows coming up')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'All venues in Phoenix →' })).toHaveAttribute(
      'href',
      '/venues?cities=Phoenix%2CAZ',
    )
    expect(screen.getByRole('link', { name: 'Open Phoenix in the Atlas ↗' })).toHaveAttribute(
      'href',
      expect.stringMatching(/^\/atlas\?/),
    )
    expect(screen.getByTestId('map-pane')).toHaveAttribute('data-marks', '3')
  })

  it('lists the busiest booked rooms beside the map, naming a city outside Phoenix', () => {
    render(<NearbyVenuesSection id="venues" />)
    const list = screen.getByTestId('nearby-venues-list')
    const rows = within(list).getAllByRole('listitem')
    expect(rows.map((row) => row.textContent)).toEqual([
      'Crescent BallroomNext: Tue, Dec 1564 upcoming',
      'Yucca Tap RoomTempe · Next: Tue, Dec 1558 upcoming',
    ])
    // Shown from desktop width only.
    expect(list).toHaveClass('hidden', 'lg:block')
  })

  it('names a guessed city rather than claiming it is near', () => {
    selection = selectionFor({ source: 'liveliest' })
    render(<NearbyVenuesSection id="venues" />)
    expect(screen.getByRole('heading', { level: 2, name: 'Venues in Phoenix' })).toBeInTheDocument()
    expect(
      screen.getByText('Phoenix, AZ · 3 rooms · 2 with shows coming up · the liveliest scene right now'),
    ).toBeInTheDocument()
  })

  it('holds the claim and the city control while geo decides, with the counts as a skeleton', () => {
    selection = selectionFor({ effectiveCities: [], source: 'none', isResolving: true })
    venuesResult = {}
    render(<NearbyVenuesSection id="venues" />)
    expect(screen.getByRole('heading', { level: 2, name: 'Venues' })).toBeInTheDocument()
    expect(screen.getByTestId('nearby-venues-subline-loading')).toBeInTheDocument()
    expect(screen.queryByTestId('nearby-venues-city-control')).not.toBeInTheDocument()
    expect(screen.queryByTestId('map-pane')).not.toBeInTheDocument()
    expect(venuesCalls.at(-1)).toMatchObject({ enabled: false })
  })

  it('shows the loading state while the city loads, not another city’s rooms', () => {
    venuesResult = { data: { venues: ROOMS }, isPlaceholderData: true }
    render(<NearbyVenuesSection id="venues" />)
    expect(screen.getByTestId('nearby-venues-subline-loading')).toBeInTheDocument()
    expect(screen.queryByTestId('map-pane')).not.toBeInTheDocument()
  })

  it.each([
    ['no rooms in the area', () => (venuesResult = { data: { venues: [] } })],
    [
      'rooms with no position at all',
      () =>
        (venuesResult = {
          data: { venues: [venue(9, { latitude: undefined, longitude: undefined, street_latitude: undefined, street_longitude: undefined })] },
        }),
    ],
    ['a failed read', () => (venuesResult = { isError: true })],
    ['no city at all', () => (selection = selectionFor({ effectiveCities: [], source: 'none' }))],
  ])('renders nothing for %s', (_name, arrange) => {
    arrange()
    const { container } = render(<NearbyVenuesSection id="venues" />)
    expect(container).toBeEmptyDOMElement()
  })

  it('changes only its own city from its single-city control, and claims nearness for the pick', async () => {
    const user = userEvent.setup()
    selection = selectionFor({ source: 'liveliest' })
    render(<NearbyVenuesSection id="venues" />)

    await user.click(screen.getByRole('button', { name: 'Change city, now Phoenix, AZ' }))
    // One city at a time: no "All Cities" entry.
    expect(screen.queryByText(/all cities/i)).not.toBeInTheDocument()
    await user.click(screen.getByText('Tucson, AZ'))

    expect(venuesCalls.at(-1)).toMatchObject({ city: 'Tucson', state: 'AZ' })
    expect(screen.getByRole('button', { name: 'Change city, now Tucson, AZ' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 2, name: 'Venues near you' })).toBeInTheDocument()
  })
})
