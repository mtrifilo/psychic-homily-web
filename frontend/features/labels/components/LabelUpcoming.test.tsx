import { describe, it, expect, vi, beforeEach } from 'vitest'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import { createTestQueryClient, renderWithProviders } from '@/test/utils'
import { labelQueryKeys } from '../api'
import type { LabelShow, LabelShowsPage, LabelTouring, LabelTouringArtist } from '../types'

vi.mock('next/link', () => ({
  default: ({ href, children, ...rest }: { href: string; children: React.ReactNode }) => (
    <a href={href} {...rest}>
      {children}
    </a>
  ),
}))

const mockApiRequest = vi.fn()
vi.mock('@/lib/api', () => ({
  apiRequest: (...args: unknown[]) => mockApiRequest(...args),
}))

const mockSelection = vi.fn()
vi.mock('@/features/shows/hooks/useHomeShowCitySelection', () => ({
  useHomeShowCitySelection: (options: unknown) => mockSelection(options),
}))

import { LabelUpcoming } from './LabelUpcoming'

function show(id: number, city = 'Chicago', state = 'IL'): LabelShow {
  return {
    id,
    slug: `show-${id}`,
    title: `Show ${id}`,
    event_date: `2027-01-${String((id % 27) + 1).padStart(2, '0')}T03:00:00Z`,
    city,
    state,
    status: 'approved',
    is_cancelled: false,
    is_sold_out: false,
    artists: [
      {
        id: 1000 + id,
        slug: `artist-${id}`,
        name: `Artist ${id}`,
        is_headliner: true,
        set_type: 'headliner',
        position: 0,
        bandcamp_embed_url: null,
        city: null,
        state: null,
        country: null,
        is_new_artist: null,
        socials: {},
      },
    ],
    venues: [
      {
        id: 2000 + id,
        slug: `venue-${id}`,
        name: `Venue ${id}`,
        city,
        state,
        timezone: null,
        address: null,
        age_policy: null,
        capacity: null,
        is_new_venue: null,
        verified: true,
      },
    ],
  } as unknown as LabelShow
}

function body(
  near: LabelShow[],
  nearTotal: number,
  everywhere: LabelShow[],
  everywhereTotal: number,
  totals: { shows: number; cities: number }
): LabelShowsPage {
  return {
    near: { shows: near, total: nearTotal },
    everywhere: { shows: everywhere, total: everywhereTotal },
    total_shows: totals.shows,
    total_cities: totals.cities,
    limit: 10,
    offset: 0,
  }
}

type ArtistOverrides = Partial<Omit<LabelTouringArtist, 'show'>> & { show?: Partial<LabelTouringArtist['show']> }

function artist(id: number, { show: showOverrides, ...overrides }: ArtistOverrides = {}): LabelTouringArtist {
  return {
    id,
    slug: `artist-${id}`,
    name: `Artist ${id}`,
    show: {
      id,
      slug: `show-${id}`,
      event_date: '2027-01-09',
      venue_name: `Venue ${id}`,
      venue_slug: `venue-${id}`,
      venue_city: 'Chicago',
      venue_state: 'IL',
      ...showOverrides,
    },
    other_show_count: 0,
    billed_with_names: [],
    billed_with_count: 0,
    ...overrides,
  }
}

const phoenix = (id: number, overrides: ArtistOverrides = {}) =>
  artist(id, { ...overrides, show: { venue_city: 'Phoenix', venue_state: 'AZ', ...overrides.show } })

function touring(
  near: LabelTouringArtist[],
  everywhere: LabelTouringArtist[],
  totals: { artists: number; shows: number; cities: number; nearArtists?: number; nearShows?: number }
): LabelTouring {
  return {
    near: {
      artists: near,
      total_artists: totals.nearArtists ?? near.length,
      total_shows: totals.nearShows ?? near.length,
    },
    everywhere,
    total_artists: totals.artists,
    total_shows: totals.shows,
    total_cities: totals.cities,
  }
}

const EMPTY = touring([], [], { artists: 0, shows: 0, cities: 0 })
const range = (from: number, count: number, make: (id: number) => LabelTouringArtist = artist) =>
  Array.from({ length: count }, (_, i) => make(from + i))

const searchOf = (url: unknown) => new URL(String(url), 'http://test.local').searchParams
const isTouring = (url: unknown) => new URL(String(url), 'http://test.local').pathname.endsWith('/touring-artists')
const touringCalls = () => mockApiRequest.mock.calls.filter(([url]) => isTouring(url))

/** Answers the rows by artist from one body and every list of shows from the other. */
function serve(summary: LabelTouring, shows?: (search: URLSearchParams) => LabelShowsPage | Promise<LabelShowsPage>) {
  mockApiRequest.mockImplementation(async (url: string) => {
    if (isTouring(url)) return summary
    if (!shows) throw new Error(`unexpected read ${url}`)
    return shows(searchOf(url))
  })
}

function settled(cities: { city: string; state: string }[]) {
  mockSelection.mockReturnValue({ isSettled: true, effectiveCities: cities })
}

// Rows are read from the DOM: role queries check each row and cell for
// accessibility through computed styles, which is slow at 100 rows and repeats
// on each waitFor retry.
function rowsOf(name: string): HTMLTableRowElement[] {
  const table = screen.queryByRole<HTMLTableElement>('table', { name })
  return Array.from(table?.rows ?? []).filter(row => row.querySelector('td') !== null)
}
const artistRows = () => rowsOf('Upcoming shows by artist')
const dateRows = () => rowsOf('Upcoming shows')
const hrefs = (row: HTMLElement) => within(row).getAllByRole('link').map(link => link.getAttribute('href'))

describe('LabelUpcoming', () => {
  beforeEach(() => {
    mockApiRequest.mockReset()
    mockSelection.mockReset()
  })

  const view = <LabelUpcoming labelIdOrSlug="matador" labelName="Matador Records" />

  it('is one line and no control when the roster has no shows', async () => {
    settled([])
    serve(EMPTY)
    renderWithProviders(<LabelUpcoming labelIdOrSlug="panther" labelName="Panther Factory" />)

    const line = await screen.findByTestId('label-upcoming-empty')
    expect(line).toHaveTextContent(/^No Panther Factory artists have shows booked\.$/)
    expect(screen.queryByRole('button')).toBeNull()
    expect(screen.queryByRole('heading')).toBeNull()
    expect(screen.queryByRole('table')).toBeNull()
  })

  it('lists Near then Everywhere with their totals, and hides rows past five on a phone', async () => {
    settled([{ city: 'Phoenix', state: 'AZ' }])
    serve(
      touring([phoenix(1), phoenix(2)], range(10, 10), {
        artists: 40, shows: 134, cities: 60, nearShows: 7,
      })
    )
    renderWithProviders(view)

    expect(await screen.findByRole('heading', { name: /Upcoming from Matador Records/ })).toHaveTextContent('134')
    expect(screen.getByText('Near Phoenix')).toBeInTheDocument()
    expect(screen.getByText('7 shows')).toBeInTheDocument()
    expect(screen.getByText('134 shows in 60 cities')).toBeInTheDocument()
    expect(screen.queryByText(/Get an alert/)).toBeNull()

    // Two Near rows and eight Everywhere rows make the desktop's ten.
    expect(artistRows()).toHaveLength(10)
    expect(artistRows().map(row => row.className.includes('max-sm:hidden'))).toEqual([
      false, false, false, false, false, true, true, true, true, true,
    ])

    const search = searchOf(mockApiRequest.mock.calls[0][0])
    expect(Object.fromEntries(search)).toEqual({ cities: 'Phoenix,AZ', near_limit: '5', limit: '10' })
  })

  it('hides the Everywhere heading on a phone when Near fills its five rows', async () => {
    settled([{ city: 'Phoenix', state: 'AZ' }])
    serve(touring(range(1, 5, phoenix), range(10, 5), { artists: 10, shows: 10, cities: 2 }))
    renderWithProviders(view)

    expect((await screen.findByText('Everywhere')).closest('tr')).toHaveClass('max-sm:hidden')
    expect(screen.getByText('Near Phoenix').closest('tr')).not.toHaveClass('max-sm:hidden')
  })

  it('draws no Near heading and no control when there is nothing to put behind them', async () => {
    settled([{ city: 'Phoenix', state: 'AZ' }])
    serve(touring([], [artist(1)], { artists: 1, shows: 1, cities: 1 }))
    renderWithProviders(view)

    expect(await screen.findByText('Artist 1')).toBeInTheDocument()
    expect(screen.queryByText(/^Near /)).toBeNull()
    expect(screen.queryByRole('button')).toBeNull()
  })

  it("prints an artist's next show without a year, the venue on a Near phone line and the city elsewhere", async () => {
    settled([{ city: 'Phoenix', state: 'AZ' }])
    serve(touring([phoenix(1)], [artist(2)], { artists: 2, shows: 2, cities: 2 }))
    renderWithProviders(view)

    await screen.findByText('Near Phoenix')
    const [near, elsewhere] = artistRows()
    expect(within(near).getByRole('link', { name: 'Sat, Jan 9' })).toHaveAttribute('href', '/shows/show-1')
    expect(hrefs(near)).toEqual(['/artists/artist-1', '/shows/show-1', '/venues/venue-1'])
    expect(within(near).getByText('· Venue 1')).toHaveAttribute('aria-hidden', 'true')
    expect(within(elsewhere).getByText('· Chicago, IL')).toHaveAttribute('aria-hidden', 'true')
    // The Venue and City cells stay readable to assistive tech on a phone.
    const cells = within(near).getAllByRole('cell')
    expect(cells[2]).toHaveClass('max-sm:sr-only')
    expect(cells[3]).toHaveClass('max-sm:sr-only')
  })

  it.each([
    [['Swervedriver'], 1, 'with Swervedriver'],
    [['Swervedriver', 'Yo La Tengo'], 2, 'with Swervedriver and Yo La Tengo'],
    [['Swervedriver', 'Yo La Tengo'], 5, 'with Swervedriver, Yo La Tengo and 3 more'],
  ])('names the label mates on the same show: %j of %i', async (names, count, line) => {
    settled([])
    serve(
      touring([], [artist(1, { billed_with_names: names, billed_with_count: count })], {
        artists: 1, shows: 1, cities: 1,
      })
    )
    renderWithProviders(view)
    // Once under the name from `sm` up, once on the phone's line.
    expect(await screen.findByText(line)).toHaveClass('max-sm:sr-only')
    expect(screen.getByText(`· Chicago, IL · ${line}`)).toHaveClass('sm:hidden')
  })

  it("opens an artist's other shows under the row, leaves out the one it names, and closes again", async () => {
    settled([])
    serve(
      touring([], [artist(1, { other_show_count: 2 }), artist(2)], { artists: 2, shows: 4, cities: 3 }),
      () => body([], 0, [show(1), show(21, 'Austin', 'TX'), show(22, 'Tucson', 'AZ')], 3, { shows: 3, cities: 3 })
    )
    renderWithProviders(view)

    const control = await screen.findByRole('button', { name: '2 more shows by Artist 1' })
    expect(control).toHaveTextContent('2 more shows')
    expect(control).toHaveAttribute('aria-expanded', 'false')
    // Artist 2 has no other show, so no control.
    expect(screen.queryByRole('button', { name: /by Artist 2/ })).toBeNull()
    expect(mockApiRequest).toHaveBeenCalledTimes(1)

    fireEvent.click(control)
    const hide = await screen.findByRole('button', { name: 'Hide 2 shows by Artist 1' })
    expect(hide).toBe(control)
    expect(hide).toHaveAttribute('aria-expanded', 'true')
    expect(artistRows().map(row => hrefs(row).find(href => href?.startsWith('/shows/')))).toEqual([
      '/shows/show-1', '/shows/show-21', '/shows/show-22', '/shows/show-2',
    ])
    expect(artistRows()[1]).toHaveTextContent('Austin, TX')
    expect(Object.fromEntries(searchOf(mockApiRequest.mock.calls[1][0]))).toEqual({
      artist_id: '1', near_limit: '0', limit: '100', offset: '0',
    })

    fireEvent.click(hide)
    expect(artistRows()).toHaveLength(2)
    expect(screen.getByRole('button', { name: '2 more shows by Artist 1' })).toBeInTheDocument()
  })

  it('says "1 more show", and says so when the other shows fail to load, then tries again', async () => {
    settled([])
    let attempts = 0
    serve(touring([], [artist(1, { other_show_count: 1 })], { artists: 1, shows: 2, cities: 2 }), () => {
      attempts += 1
      if (attempts === 1) throw new Error('500')
      return body([], 0, [show(1), show(2)], 2, { shows: 2, cities: 1 })
    })
    renderWithProviders(view)

    fireEvent.click(await screen.findByRole('button', { name: '1 more show by Artist 1' }))
    expect(await screen.findByText("Couldn't load. Try again.")).toHaveRole('status')
    fireEvent.click(screen.getByRole('button', { name: '1 more show by Artist 1' }))
    expect(await screen.findByRole('button', { name: 'Hide 1 show by Artist 1' })).toBeInTheDocument()
    expect(artistRows()).toHaveLength(2)
    expect(screen.queryByText(/Couldn't load/)).toBeNull()
  })

  it('asks for the geo city for signed-in visitors too, and never the liveliest guess', () => {
    settled([])
    serve(EMPTY)
    renderWithProviders(view)
    expect(mockSelection).toHaveBeenCalledWith({ geoForSignedIn: true })
  })

  it('shows the server rows and asks nothing while the visitor city is resolving, then asks once', async () => {
    mockSelection.mockReturnValue({ isSettled: false, effectiveCities: [{ city: 'Phoenix', state: 'AZ' }] })
    const queryClient = createTestQueryClient()
    queryClient.setQueryDefaults(labelQueryKeys.upcomingSummary('matador', ''), { gcTime: Infinity })
    queryClient.setQueryData(
      labelQueryKeys.upcomingSummary('matador', ''),
      touring([], [artist(1)], { artists: 1, shows: 1, cities: 1 })
    )
    serve(touring([phoenix(2)], [artist(1)], { artists: 2, shows: 2, cities: 2 }))
    const { rerender } = renderWithProviders(view, { queryClient })

    expect(await screen.findByText('Artist 1')).toBeInTheDocument()
    expect(screen.queryByText(/^Near /)).toBeNull()
    expect(mockApiRequest).not.toHaveBeenCalled()

    settled([{ city: 'Phoenix', state: 'AZ' }])
    rerender(<LabelUpcoming labelIdOrSlug="matador" labelName="Matador Records" />)
    expect(await screen.findByText('Near Phoenix')).toBeInTheDocument()
    // The seeded no-city key is never re-asked for a visitor with a city.
    expect(mockApiRequest).toHaveBeenCalledTimes(1)
    expect(searchOf(mockApiRequest.mock.calls[0][0]).get('cities')).toBe('Phoenix,AZ')
  })

  it('swaps to the list by date without repeats, and back, moving focus with it', async () => {
    settled([{ city: 'Phoenix', state: 'AZ' }])
    const near = [show(1, 'Phoenix', 'AZ'), show(2, 'Phoenix', 'AZ'), show(3, 'Phoenix', 'AZ')]
    serve(
      touring([phoenix(1), phoenix(2)], range(10, 8), { artists: 12, shows: 17, cities: 3, nearShows: 3 }),
      // The page repeats show 10 and a Near row; neither may print twice.
      () =>
        body(near, 3, [show(10), show(2, 'Phoenix', 'AZ'), ...Array.from({ length: 13 }, (_, i) => show(11 + i))], 14, {
          shows: 17,
          cities: 3,
        })
    )
    renderWithProviders(view)

    const open = await screen.findByRole('button', { name: 'Show all 17 shows by date →' })
    open.focus()
    fireEvent.click(open)
    await waitFor(() => expect(dateRows()).toHaveLength(17))
    expect(artistRows()).toHaveLength(0)
    const shows = dateRows().map(row => hrefs(row)[0])
    // With the year, which the rows by artist leave out.
    expect(within(dateRows()[0]).getAllByRole('link')[0]).toHaveTextContent('2027')
    expect(shows.slice(0, 3)).toEqual(['/shows/show-1', '/shows/show-2', '/shows/show-3'])
    expect(new Set(shows).size).toBe(17)
    expect(Object.fromEntries(searchOf(mockApiRequest.mock.calls.at(-1)?.[0]))).toMatchObject({
      limit: '100', near_limit: '100', cities: 'Phoenix,AZ',
    })

    const back = screen.getByRole('button', { name: 'Show by artist' })
    expect(back).toHaveFocus()
    fireEvent.click(back)
    expect(artistRows()).toHaveLength(10)
    expect(dateRows()).toHaveLength(0)
    expect(screen.getByRole('button', { name: 'Show all 17 shows by date →' })).toHaveFocus()
  })

  it.each([
    ['an artist has another show', [artist(1, { other_show_count: 1 })], { artists: 1, shows: 2 }, 'every'],
    ['more artists than the desktop rows', range(1, 10), { artists: 12, shows: 12 }, 'every'],
    ['more artists than the phone rows only', range(1, 7), { artists: 7, shows: 7 }, 'phone'],
  ])('offers the list by date when %s', async (_name, everywhere, totals, width) => {
    settled([])
    serve(touring([], everywhere, { ...totals, cities: 1 }))
    renderWithProviders(view)
    const button = await screen.findByRole('button', { name: `Show all ${totals.shows} shows by date →` })
    expect(button.closest('.sm\\:hidden') !== null).toBe(width === 'phone')
  })

  it('offers the list by date at every width when the Near group counts more artists than it lists', async () => {
    settled([{ city: 'Phoenix', state: 'AZ' }])
    serve(
      touring(range(1, 5, phoenix), [phoenix(6)], { artists: 6, shows: 6, cities: 1, nearArtists: 6, nearShows: 6 })
    )
    renderWithProviders(view)
    const button = await screen.findByRole('button', { name: 'Show all 6 shows by date →' })
    expect(button.closest('.sm\\:hidden')).toBeNull()
  })

  it('keeps the no-city list on screen when the read for the visitor city fails', async () => {
    settled([{ city: 'Phoenix', state: 'AZ' }])
    const queryClient = createTestQueryClient()
    // The page's server seed outlives a test client's zero gcTime.
    queryClient.setQueryDefaults(labelQueryKeys.upcomingSummary('matador', ''), { gcTime: Infinity })
    queryClient.setQueryData(
      labelQueryKeys.upcomingSummary('matador', ''),
      touring([], [artist(1)], { artists: 1, shows: 1, cities: 1 })
    )
    mockApiRequest.mockRejectedValue(new Error('503'))
    renderWithProviders(view, { queryClient })

    await waitFor(() =>
      expect(queryClient.getQueryState(labelQueryKeys.upcomingSummary('matador', 'Phoenix,AZ'))?.status).toBe('error')
    )
    expect(screen.getByRole('heading', { name: /Upcoming from Matador Records/ })).toBeInTheDocument()
    expect(artistRows()).toHaveLength(1)
  })

  it('puts "Show all" back after a failed open, and clicking it asks again', async () => {
    settled([])
    let openAttempts = 0
    let arrive = () => {}
    serve(touring([], range(1, 10), { artists: 12, shows: 12, cities: 1 }), async () => {
      openAttempts += 1
      if (openAttempts === 1) throw new Error('500')
      await new Promise<void>(resolve => { arrive = resolve })
      return body([], 0, Array.from({ length: 12 }, (_, i) => show(i + 1)), 12, { shows: 12, cities: 1 })
    })
    renderWithProviders(view)

    const button = await screen.findByRole('button', { name: 'Show all 12 shows by date →' })
    button.focus()
    fireEvent.click(button)
    const line = await screen.findByText("Couldn't load. Try again.")
    expect(line).toHaveRole('status')
    expect(line).not.toHaveClass('sr-only')
    expect(document.querySelector('.animate-spin')).toBeNull()
    expect(artistRows()).toHaveLength(10)

    const retry = screen.getByRole('button', { name: 'Show all 12 shows by date →' })
    expect(retry).toHaveFocus()
    fireEvent.click(retry)
    expect(await screen.findByRole('button', { name: 'Loading shows' })).toHaveFocus()
    expect(screen.queryByText(/Couldn't load/)).toBeNull()
    arrive()
    await waitFor(() => expect(dateRows()).toHaveLength(12))
    expect(openAttempts).toBe(2)
  })

  it('pages past the first 100 shows, and a failed page keeps the rows and says so', async () => {
    settled([])
    const offsets: (string | null)[] = []
    const totals = { shows: 130, cities: 1 }
    serve(touring([], range(1, 10), { artists: 40, ...totals }), search => {
      const offset = Number(search.get('offset') ?? 0)
      if (offset === 0) return body([], 0, Array.from({ length: 100 }, (_, i) => show(i + 1)), 130, totals)
      offsets.push(search.get('offset'))
      if (offsets.length === 1) throw new Error('500')
      // Row 100 repeats, as it would when a show is added between two reads.
      return body([], 0, Array.from({ length: 31 }, (_, i) => show(100 + i)), 130, totals)
    })
    renderWithProviders(view)

    fireEvent.click(await screen.findByRole('button', { name: 'Show all 130 shows by date →' }))
    expect(await screen.findByText('Showing 100 of 130 shows')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /Show next 30/ }))
    expect(await screen.findByText("Couldn't load. Try again.")).toBeInTheDocument()
    expect(dateRows()).toHaveLength(100)

    fireEvent.click(screen.getByRole('button', { name: /Show next 30/ }))
    await waitFor(() => expect(dateRows()).toHaveLength(130))
    expect(screen.queryByRole('button', { name: /Show next/ })).toBeNull()
    expect(offsets).toEqual(['100', '100'])
  })

  it("keeps an artist's other shows open when the visitor's city moves the row to Near", async () => {
    mockSelection.mockReturnValue({ isSettled: false, effectiveCities: [] })
    const others = body([], 0, [show(1), show(2)], 2, { shows: 2, cities: 1 })
    const summary = (near: boolean) =>
      near
        ? touring([phoenix(1, { other_show_count: 1 })], [artist(3)], { artists: 2, shows: 3, cities: 2 })
        : touring([], [artist(3), artist(1, { other_show_count: 1 })], { artists: 2, shows: 3, cities: 2 })
    mockApiRequest.mockImplementation(async (url: string) =>
      isTouring(url) ? summary(searchOf(url).has('cities')) : others
    )
    const { rerender } = renderWithProviders(view)
    fireEvent.click(await screen.findByRole('button', { name: '1 more show by Artist 1' }))
    const hide = await screen.findByRole('button', { name: 'Hide 1 show by Artist 1' })
    hide.focus()

    settled([{ city: 'Phoenix', state: 'AZ' }])
    rerender(<LabelUpcoming labelIdOrSlug="matador" labelName="Matador Records" />)
    expect(await screen.findByText('Near Phoenix')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Hide 1 show by Artist 1' })).toBe(hide)
    expect(hide).toHaveFocus()
    expect(artistRows()).toHaveLength(3)
  })

  it('hides the opened shows of a row that a phone does not show', async () => {
    settled([])
    serve(
      touring([], [...range(1, 5), artist(6, { other_show_count: 1 })], { artists: 6, shows: 7, cities: 1 }),
      () => body([], 0, [show(6), show(7)], 2, { shows: 2, cities: 1 })
    )
    renderWithProviders(view)
    fireEvent.click(await screen.findByRole('button', { name: '1 more show by Artist 6' }))
    await waitFor(() => expect(artistRows()).toHaveLength(7))
    expect(artistRows()[5]).toHaveClass('max-sm:hidden')
    expect(artistRows()[6]).toHaveClass('max-sm:hidden')
  })

  it('is left out when its read fails and no rows are held', async () => {
    settled([])
    mockApiRequest.mockRejectedValue(new Error('503'))
    const { container } = renderWithProviders(view)
    await waitFor(() => expect(container.querySelector('.animate-spin')).toBeNull())
    expect(screen.queryByRole('heading')).toBeNull()
    expect(screen.queryByRole('table')).toBeNull()
  })

  it('reads the no-city list at once when nothing was seeded, even before the city settles', async () => {
    mockSelection.mockReturnValue({ isSettled: false, effectiveCities: [] })
    serve(touring([], [artist(1)], { artists: 1, shows: 1, cities: 1 }))
    renderWithProviders(view)

    expect(await screen.findByText('Artist 1')).toBeInTheDocument()
    expect(mockApiRequest).toHaveBeenCalledTimes(1)
    expect(searchOf(mockApiRequest.mock.calls[0][0]).has('cities')).toBe(false)
  })

  it('opens at once before the city settles, and keeps the list when the city moves the key', async () => {
    mockSelection.mockReturnValue({ isSettled: false, effectiveCities: [] })
    const summary = touring([], range(1, 10), { artists: 12, shows: 12, cities: 1 })
    const list = body([], 0, Array.from({ length: 12 }, (_, i) => show(i + 1)), 12, { shows: 12, cities: 1 })
    serve(summary, () => list)
    const { rerender } = renderWithProviders(view)

    fireEvent.click(await screen.findByRole('button', { name: 'Show all 12 shows by date →' }))
    await waitFor(() => expect(dateRows()).toHaveLength(12))

    const held: (() => void)[] = []
    mockApiRequest.mockImplementation(async (url: string) => {
      await new Promise<void>(resolve => held.push(resolve))
      return isTouring(url) ? summary : list
    })
    settled([{ city: 'Phoenix', state: 'AZ' }])
    rerender(<LabelUpcoming labelIdOrSlug="matador" labelName="Matador Records" />)
    // The city's lists are in flight; the rows already open stay.
    await waitFor(() => expect(touringCalls().at(-1)?.[0]).toContain('cities=Phoenix'))
    expect(dateRows()).toHaveLength(12)
    held.forEach(release => release())
    await waitFor(() => expect(dateRows()).toHaveLength(12))
  })
})
