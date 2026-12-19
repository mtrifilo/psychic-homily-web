import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { HomeShowCitySelection } from '@/features/shows/hooks/useHomeShowCitySelection'
import type { VenueWithShowCount } from '@/features/venues/types'
import { venueFixture } from '@/test/venueFixture'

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
let venuesResult: {
  data?: { venues: VenueWithShowCount[] }
  isError?: boolean
  isPlaceholderData?: boolean
  isFetching?: boolean
}
vi.mock('@/features/venues/hooks/useVenues', () => ({
  useVenues: (options: { city?: string; state?: string; enabled?: boolean }) => {
    venuesCalls.push(options)
    return venuesResult
  },
}))

import { NearbyVenuesSection } from './NearbyVenuesSection'

const PHOENIX = { city: 'Phoenix', state: 'AZ' }

/** Placed at a street position by default, a little north per id. */
const venue = (id: number, overrides: Parameters<typeof venueFixture>[1] = {}) =>
  venueFixture(id, { street_latitude: 33.45 + id / 1000, street_longitude: -112.07, ...overrides })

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
    isSettled: true,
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

  it('names the city, counts its rooms, and links its venues and the Atlas', () => {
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

  it('offers every room, the whole metro, behind one button after the map', async () => {
    const user = userEvent.setup()
    const centre = venue(4, { name: 'Last Exit Live', street_latitude: undefined, street_longitude: undefined })
    const unplaceable = venue(5, {
      name: 'Nowhere Hall',
      latitude: undefined,
      longitude: undefined,
      street_latitude: undefined,
      street_longitude: undefined,
    })
    venuesResult = { data: { venues: [...ROOMS, centre, unplaceable] } }
    render(<NearbyVenuesSection id="venues" />)

    const toggle = screen.getByRole('button', { name: 'List all 5 rooms in this area' })
    // The map draws the four it can place; the summary says so.
    expect(
      screen.getByText(
        'Map of 4 of the 5 rooms in the Phoenix, AZ area. The button after the map lists every room.',
      ),
    ).toBeInTheDocument()
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    // In reading order after the map, before the Atlas link.
    const atlas = screen.getByRole('link', { name: 'Open Phoenix in the Atlas ↗' })
    expect(toggle.compareDocumentPosition(atlas) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(screen.getByTestId('map-pane').compareDocumentPosition(toggle) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()

    await user.click(toggle)
    const list = within(screen.getByRole('list', { name: 'Rooms in the Phoenix, AZ area' }))
    expect(list.getAllByRole('link').map((l) => l.textContent)).toEqual([
      'Crescent Ballroom',
      'Yucca Tap Room',
      'Last Exit Live',
      'Nowhere Hall',
      'Quiet Room',
    ])
    expect(list.getByText('Tempe')).toBeInTheDocument()
  })

  it('renders the map and the room list as distinct children', () => {
    const errors = vi.spyOn(console, 'error').mockImplementation(() => {})
    render(<NearbyVenuesSection id="venues" />)
    const duplicateKey = errors.mock.calls.filter((call) => String(call[0]).includes('same key'))
    errors.mockRestore()
    expect(duplicateKey).toEqual([])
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
    selection = selectionFor({ effectiveCities: [], source: 'none', isResolving: true, isSettled: false })
    venuesResult = {}
    render(<NearbyVenuesSection id="venues" />)
    expect(screen.getByRole('heading', { level: 2, name: 'Venues' })).toBeInTheDocument()
    expect(screen.getByTestId('nearby-venues-subline-loading')).toBeInTheDocument()
    expect(screen.queryByTestId('nearby-venues-city-control')).not.toBeInTheDocument()
    expect(screen.queryByTestId('map-pane')).not.toBeInTheDocument()
    expect(venuesCalls.at(-1)).toMatchObject({ enabled: false })
  })

  it('holds one loading state, reading no rooms, while a later answer may still swap the city', () => {
    // The liveliest city is known, but the favorites have not answered yet.
    selection = selectionFor({ source: 'liveliest', isSettled: false })
    venuesResult = {}
    const { rerender } = render(<NearbyVenuesSection id="venues" />)
    const section = screen.getByTestId('home-nearby-venues')
    expect(section).toHaveAttribute('data-state', 'loading')
    expect(section).toHaveAttribute('aria-busy', 'true')
    expect(screen.getByRole('heading', { level: 2, name: 'Venues' })).toBeInTheDocument()
    expect(screen.queryByTestId('nearby-venues-city-control')).not.toBeInTheDocument()
    expect(screen.queryByRole('link')).not.toBeInTheDocument()
    expect(venuesCalls.at(-1)).toMatchObject({ enabled: false })

    // The favorites name another city: still the same loading state, and the
    // first read is for the settled city.
    selection = selectionFor({ effectiveCities: [{ city: 'Tucson', state: 'AZ' }], source: 'favorites' })
    rerender(<NearbyVenuesSection id="venues" />)
    expect(screen.getByTestId('home-nearby-venues')).toHaveAttribute('data-state', 'loading')
    const reads = venuesCalls.filter((call) => call.enabled)
    expect(reads.map((call) => call.city)).toEqual(['Tucson'])

    venuesResult = { data: { venues: ROOMS } }
    rerender(<NearbyVenuesSection id="venues" />)
    expect(screen.getByTestId('home-nearby-venues')).toHaveAttribute('data-state', 'ready')
    expect(screen.getByTestId('home-nearby-venues')).not.toHaveAttribute('aria-busy')
  })

  it('looks the same from mount until the rooms arrive, naming no city when it settles', () => {
    selection = selectionFor({ effectiveCities: [], source: 'none', isResolving: true, isSettled: false })
    venuesResult = {}
    const { rerender } = render(<NearbyVenuesSection id="venues" />)
    const loadingMarkup = screen.getByTestId('home-nearby-venues').innerHTML

    // Settled on a city whose rooms are still loading.
    selection = selectionFor({ source: 'liveliest' })
    rerender(<NearbyVenuesSection id="venues" />)
    expect(screen.getByTestId('home-nearby-venues').innerHTML).toBe(loadingMarkup)
    expect(venuesCalls.at(-1)).toMatchObject({ city: 'Phoenix', enabled: true })
  })

  it('ignores rooms the cache holds for a city that may yet be swapped', () => {
    selection = selectionFor({ source: 'liveliest', isSettled: false })
    render(<NearbyVenuesSection id="venues" />)
    expect(screen.getByTestId('home-nearby-venues')).toHaveAttribute('data-state', 'loading')
    expect(screen.queryByTestId('map-pane')).not.toBeInTheDocument()
  })

  it('holds its loading state over a cached error for a city that may yet be swapped', () => {
    selection = selectionFor({ source: 'liveliest', isSettled: false })
    venuesResult = { isError: true }
    render(<NearbyVenuesSection id="venues" />)
    expect(screen.getByTestId('home-nearby-venues')).toHaveAttribute('data-state', 'loading')
  })

  it('keeps the viewer on a new city collapsed, the control in place while it loads', async () => {
    const user = userEvent.setup()
    const { rerender } = render(<NearbyVenuesSection id="venues" />)
    await user.click(screen.getByRole('button', { name: 'List all 3 rooms in this area' }))
    expect(screen.getByRole('button', { name: 'List all 3 rooms in this area' })).toHaveAttribute('aria-expanded', 'true')

    venuesResult = { data: { venues: ROOMS }, isPlaceholderData: true }
    await user.click(screen.getByRole('button', { name: 'Change city, now Phoenix, AZ' }))
    await user.click(screen.getByText('Tucson, AZ'))
    // Loading the pick: the control the viewer used stays, naming the pick.
    expect(screen.getByTestId('home-nearby-venues')).toHaveAttribute('data-state', 'loading')
    expect(screen.getByRole('button', { name: 'Change city, now Tucson, AZ' })).toBeInTheDocument()

    venuesResult = { data: { venues: ROOMS } }
    rerender(<NearbyVenuesSection id="venues" />)
    expect(screen.getByRole('button', { name: 'List all 3 rooms in this area' })).toHaveAttribute('aria-expanded', 'false')
  })

  it('does not treat a background fetch of the shown city as loading', () => {
    const { rerender } = render(<NearbyVenuesSection id="venues" />)
    // A background refetch of the shown city keeps its data, not a placeholder.
    venuesResult = { data: { venues: ROOMS }, isFetching: true }
    rerender(<NearbyVenuesSection id="venues" />)
    expect(screen.getByTestId('home-nearby-venues')).toHaveAttribute('data-state', 'ready')
    expect(screen.getByTestId('map-pane')).toBeInTheDocument()
  })

  it('keeps a shown map, its header and its list through a failed refetch of that city', () => {
    const { rerender } = render(<NearbyVenuesSection id="venues" />)
    const shownMarkup = screen.getByTestId('home-nearby-venues').innerHTML
    // React Query keeps the last rooms on a failed refetch and reports the error.
    venuesResult = { data: { venues: ROOMS }, isError: true }
    rerender(<NearbyVenuesSection id="venues" />)
    expect(screen.getByTestId('home-nearby-venues')).toHaveAttribute('data-state', 'ready')
    expect(screen.getByTestId('home-nearby-venues').innerHTML).toBe(shownMarkup)
  })

  it('keeps a shown map while the selection unsettles and settles again on the same city', () => {
    const { rerender } = render(<NearbyVenuesSection id="venues" />)
    const shownMarkup = screen.getByTestId('home-nearby-venues').innerHTML

    // "Clear defaults": the favorites go, and geo has not answered yet.
    selection = selectionFor({ effectiveCities: [], source: 'none', isResolving: true, isSettled: false })
    rerender(<NearbyVenuesSection id="venues" />)
    expect(screen.getByTestId('home-nearby-venues')).toHaveAttribute('data-state', 'ready')
    expect(screen.getByTestId('home-nearby-venues').innerHTML).toBe(shownMarkup)
    expect(venuesCalls.at(-1)).toMatchObject({ city: 'Phoenix', enabled: true })

    // Geo answers with the same city.
    selection = selectionFor({ source: 'geo' })
    rerender(<NearbyVenuesSection id="venues" />)
    expect(screen.getByTestId('home-nearby-venues')).toHaveAttribute('data-state', 'ready')
    expect(screen.getByTestId('home-nearby-venues').innerHTML).toBe(shownMarkup)
    expect(venuesCalls.filter((call) => call.enabled).every((call) => call.city === 'Phoenix')).toBe(true)
  })

  it('keeps a shown map while the selection unsettles on another city, until it settles there', () => {
    const { rerender } = render(<NearbyVenuesSection id="venues" />)
    const shownMarkup = screen.getByTestId('home-nearby-venues').innerHTML

    selection = selectionFor({ effectiveCities: [{ city: 'Tucson', state: 'AZ' }], isSettled: false })
    rerender(<NearbyVenuesSection id="venues" />)
    expect(screen.getByTestId('home-nearby-venues').innerHTML).toBe(shownMarkup)
    expect(venuesCalls.at(-1)).toMatchObject({ city: 'Phoenix', enabled: true })

    // Settled on Tucson: its loading state, then its map, as for any new city.
    selection = selectionFor({ effectiveCities: [{ city: 'Tucson', state: 'AZ' }], source: 'geo' })
    venuesResult = { data: { venues: ROOMS }, isPlaceholderData: true }
    rerender(<NearbyVenuesSection id="venues" />)
    expect(screen.getByTestId('home-nearby-venues')).toHaveAttribute('data-state', 'loading')
    expect(venuesCalls.at(-1)).toMatchObject({ city: 'Tucson', enabled: true })

    venuesResult = { data: { venues: [venue(7, { name: 'Club Congress', city: 'Tucson', state: 'AZ' })] } }
    rerender(<NearbyVenuesSection id="venues" />)
    expect(screen.getByTestId('home-nearby-venues')).toHaveAttribute('data-state', 'ready')
    expect(screen.getByRole('link', { name: 'All venues in Tucson →' })).toBeInTheDocument()
  })

  it('holds the heading the shown map last had while the selection unsettles', () => {
    selection = selectionFor({ source: 'liveliest' })
    const { rerender } = render(<NearbyVenuesSection id="venues" />)
    expect(screen.getByRole('heading', { level: 2, name: 'Venues in Phoenix' })).toBeInTheDocument()

    // Geo settles on the same city: the claim may now be made.
    selection = selectionFor({ source: 'geo' })
    rerender(<NearbyVenuesSection id="venues" />)
    expect(screen.getByRole('heading', { level: 2, name: 'Venues near you' })).toBeInTheDocument()
    const shownMarkup = screen.getByTestId('home-nearby-venues').innerHTML

    selection = selectionFor({ effectiveCities: [], source: 'none', isResolving: true, isSettled: false })
    rerender(<NearbyVenuesSection id="venues" />)
    expect(screen.getByTestId('home-nearby-venues').innerHTML).toBe(shownMarkup)
  })

  it('does not bring back a city it has left when the selection later unsettles', () => {
    const { rerender, container } = render(<NearbyVenuesSection id="venues" />)
    // Settled on Tucson, which has no rooms: the section has left Phoenix.
    selection = selectionFor({ effectiveCities: [{ city: 'Tucson', state: 'AZ' }] })
    venuesResult = { data: { venues: [] } }
    rerender(<NearbyVenuesSection id="venues" />)
    expect(container).toBeEmptyDOMElement()

    // The selection unsettles; whatever the cache holds, Phoenix is not shown again.
    selection = selectionFor({ effectiveCities: [], source: 'none', isResolving: true, isSettled: false })
    venuesResult = { data: { venues: ROOMS } }
    venuesCalls.length = 0
    rerender(<NearbyVenuesSection id="venues" />)
    expect(screen.queryByTestId('map-pane')).not.toBeInTheDocument()
    expect(venuesCalls.every((call) => !(call.enabled && call.city === 'Phoenix'))).toBe(true)
  })

  it('renders nothing when the selection settles on no city after a map was shown', () => {
    const { rerender, container } = render(<NearbyVenuesSection id="venues" />)
    selection = selectionFor({ effectiveCities: [], source: 'none' })
    rerender(<NearbyVenuesSection id="venues" />)
    expect(container).toBeEmptyDOMElement()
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
    expect(screen.queryByRole('button', { name: /List all/ })).not.toBeInTheDocument()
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
