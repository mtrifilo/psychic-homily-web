import { describe, it, expect, vi, beforeEach } from 'vitest'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import { createTestQueryClient, renderWithProviders } from '@/test/utils'
import { labelQueryKeys } from '../api'
import type { LabelShow, LabelShowsPage } from '../types'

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

vi.mock('@/features/notifications', () => ({
  NotifyMeButton: ({ bracketLabel, bracketActiveLabel }: { bracketLabel?: string; bracketActiveLabel?: string }) => (
    <button type="button" data-active-label={bracketActiveLabel}>
      {bracketLabel}
    </button>
  ),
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

function settled(cities: { city: string; state: string }[]) {
  mockSelection.mockReturnValue({ isSettled: true, effectiveCities: cities })
}

// Rows are read from the DOM: role queries check each row and cell for
// accessibility through computed styles, which is slow at 100 rows and repeats
// on each waitFor retry.
function upcomingRows(): HTMLTableRowElement[] {
  const table = screen.getByRole<HTMLTableElement>('table', { name: 'Upcoming shows' })
  return Array.from(table.rows).filter(row => row.querySelector('td') !== null)
}

describe('LabelUpcoming', () => {
  beforeEach(() => {
    mockApiRequest.mockReset()
    mockSelection.mockReset()
  })

  it('is one line with the alert control when the roster has no shows', async () => {
    settled([])
    mockApiRequest.mockResolvedValue(body([], 0, [], 0, { shows: 0, cities: 0 }))
    renderWithProviders(<LabelUpcoming labelIdOrSlug="panther" labelId={3} labelName="Panther Factory" />)

    const line = await screen.findByTestId('label-upcoming-empty')
    expect(line.textContent).toContain('No Panther Factory artists have shows booked.')
    expect(within(line).getByRole('button', { name: 'Alert me to shows' })).toHaveAttribute(
      'data-active-label',
      'Alerts on'
    )
    expect(screen.queryByRole('heading')).toBeNull()
    expect(screen.queryByRole('table')).toBeNull()
  })

  it('lists Near then Everywhere with their totals, and hides rows past five on a phone', async () => {
    settled([{ city: 'Phoenix', state: 'AZ' }])
    mockApiRequest.mockResolvedValue(
      body(
        [show(1, 'Phoenix', 'AZ'), show(2, 'Phoenix', 'AZ')],
        2,
        Array.from({ length: 10 }, (_, i) => show(10 + i)),
        114,
        { shows: 116, cities: 56 }
      )
    )
    renderWithProviders(<LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />)

    expect(await screen.findByRole('heading', { name: /Upcoming from Matador Records/ })).toHaveTextContent('116')
    expect(screen.getByText('Near Phoenix')).toBeInTheDocument()
    expect(screen.getByText('2 shows')).toBeInTheDocument()
    expect(screen.getByText('116 shows in 56 cities')).toBeInTheDocument()
    expect(screen.getByText(/Get an alert when an artist on Matador Records books a show\./)).toBeInTheDocument()

    const rows = upcomingRows()
    // Two Near rows and eight Everywhere rows make the desktop's ten.
    expect(rows).toHaveLength(10)
    const phoneHidden = rows.map(row => row.className.includes('max-sm:hidden'))
    expect(phoneHidden).toEqual([false, false, false, false, false, true, true, true, true, true])

    const url = new URL(String(mockApiRequest.mock.calls[0][0]), 'http://test.local')
    expect(url.searchParams.get('cities')).toBe('Phoenix,AZ')
    expect(url.searchParams.get('near_limit')).toBe('2')
    expect(url.searchParams.get('limit')).toBe('10')
  })

  it('asks for the geo city for signed-in visitors too, and never the liveliest guess', () => {
    settled([])
    mockApiRequest.mockResolvedValue(body([], 0, [], 0, { shows: 0, cities: 0 }))
    renderWithProviders(<LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />)
    expect(mockSelection).toHaveBeenCalledWith({ geoForSignedIn: true })
  })

  it('shows the server rows and asks nothing while the visitor city is resolving, then asks once', async () => {
    mockSelection.mockReturnValue({ isSettled: false, effectiveCities: [{ city: 'Phoenix', state: 'AZ' }] })
    const queryClient = createTestQueryClient()
    queryClient.setQueryDefaults(labelQueryKeys.upcomingSummary('matador', ''), { gcTime: Infinity })
    queryClient.setQueryData(
      labelQueryKeys.upcomingSummary('matador', ''),
      body([], 0, [show(1)], 1, { shows: 1, cities: 1 })
    )
    mockApiRequest.mockResolvedValue(
      body([show(2, 'Phoenix', 'AZ')], 1, [show(1)], 1, { shows: 2, cities: 2 })
    )
    const { rerender } = renderWithProviders(
      <LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />,
      { queryClient }
    )

    expect(await screen.findByText('Artist 1')).toBeInTheDocument()
    expect(screen.queryByText(/^Near /)).toBeNull()
    expect(mockApiRequest).not.toHaveBeenCalled()

    settled([{ city: 'Phoenix', state: 'AZ' }])
    rerender(<LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />)
    expect(await screen.findByText('Near Phoenix')).toBeInTheDocument()
    // The seeded no-city key is never re-asked for a visitor with a city.
    expect(mockApiRequest).toHaveBeenCalledTimes(1)
    const url = new URL(String(mockApiRequest.mock.calls[0][0]), 'http://test.local')
    expect(url.searchParams.get('cities')).toBe('Phoenix,AZ')
  })

  it('opens in place and drops Everywhere rows already listed', async () => {
    settled([{ city: 'Phoenix', state: 'AZ' }])
    const near = [show(1, 'Phoenix', 'AZ'), show(2, 'Phoenix', 'AZ')]
    mockApiRequest.mockImplementation(async (url: string) => {
      const search = new URL(url, 'http://test.local').searchParams
      if (search.get('limit') === '10') {
        return body(near, 3, Array.from({ length: 10 }, (_, i) => show(10 + i)), 14, {
          shows: 17,
          cities: 3,
        })
      }
      // Opened, Near lists every near show. The page repeats show 10 and a
      // Near row; neither may print twice.
      return body(
        [...near, show(3, 'Phoenix', 'AZ')],
        3,
        [show(10), show(2, 'Phoenix', 'AZ'), ...Array.from({ length: 13 }, (_, i) => show(11 + i))],
        14,
        { shows: 17, cities: 3 }
      )
    })
    renderWithProviders(<LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />)

    fireEvent.click(await screen.findByRole('button', { name: 'Show all 17 shows →' }))
    await waitFor(() => expect(upcomingRows()).toHaveLength(17))
    expect(upcomingRows().slice(0, 3).map(row => within(row).getAllByRole('link')[0].getAttribute('href'))).toEqual([
      '/shows/show-1',
      '/shows/show-2',
      '/shows/show-3',
    ])
    const ids = upcomingRows().map(row => within(row).getAllByRole('link')[0].getAttribute('href'))
    expect(new Set(ids).size).toBe(ids.length)
    for (const row of upcomingRows()) {
      expect(row.className).not.toContain('max-sm:hidden')
    }
    const expandedUrl = new URL(String(mockApiRequest.mock.calls.at(-1)?.[0]), 'http://test.local')
    expect(expandedUrl.searchParams.get('limit')).toBe('100')
    expect(expandedUrl.searchParams.get('cities')).toBe('Phoenix,AZ')
    expect(expandedUrl.searchParams.get('near_limit')).toBe('100')
  })

  it('offers "Show all" at every width when the Near group counts more than it lists', async () => {
    settled([{ city: 'Phoenix', state: 'AZ' }])
    const phoenix = Array.from({ length: 5 }, (_, i) => show(i + 1, 'Phoenix', 'AZ'))
    mockApiRequest.mockResolvedValue(
      body(phoenix.slice(0, 2), 5, phoenix.slice(2), 3, { shows: 5, cities: 1 })
    )
    renderWithProviders(<LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />)

    const button = await screen.findByRole('button', { name: 'Show all 5 shows →' })
    expect(button.closest('.sm\\:hidden')).toBeNull()
  })

  it('offers "Show all" only on a phone when every show fits the desktop summary', async () => {
    settled([])
    mockApiRequest.mockResolvedValue(
      body([], 0, Array.from({ length: 7 }, (_, i) => show(i + 1)), 7, { shows: 7, cities: 1 })
    )
    renderWithProviders(<LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />)

    const button = await screen.findByRole('button', { name: 'Show all 7 shows →' })
    expect(button.closest('.sm\\:hidden')).not.toBeNull()
  })

  it('keeps the no-city list on screen when the read for the visitor city fails', async () => {
    settled([{ city: 'Phoenix', state: 'AZ' }])
    const queryClient = createTestQueryClient()
    // The page's server seed outlives a test client's zero gcTime.
    queryClient.setQueryDefaults(labelQueryKeys.upcomingSummary('matador', ''), { gcTime: Infinity })
    queryClient.setQueryData(
      labelQueryKeys.upcomingSummary('matador', ''),
      body([], 0, [show(1)], 1, { shows: 1, cities: 1 })
    )
    mockApiRequest.mockRejectedValue(new Error('503'))
    renderWithProviders(<LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />, {
      queryClient,
    })

    await waitFor(() => expect(mockApiRequest).toHaveBeenCalled())
    await waitFor(() =>
      expect(queryClient.getQueryState(labelQueryKeys.upcomingSummary('matador', 'Phoenix,AZ'))?.status).toBe('error')
    )
    expect(screen.getByRole('heading', { name: /Upcoming from Matador Records/ })).toBeInTheDocument()
    expect(upcomingRows()).toHaveLength(1)
  })

  it('puts "Show all" back after a failed open, and clicking it asks again', async () => {
    settled([])
    let openAttempts = 0
    let arrive = () => {}
    mockApiRequest.mockImplementation(async (url: string) => {
      const search = new URL(url, 'http://test.local').searchParams
      if (search.get('limit') === '10') {
        return body([], 0, Array.from({ length: 10 }, (_, i) => show(i + 1)), 12, { shows: 12, cities: 1 })
      }
      openAttempts += 1
      if (openAttempts === 1) throw new Error('500')
      await new Promise<void>(resolve => { arrive = resolve })
      return body([], 0, Array.from({ length: 12 }, (_, i) => show(i + 1)), 12, { shows: 12, cities: 1 })
    })
    renderWithProviders(<LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />)

    const button = await screen.findByRole('button', { name: 'Show all 12 shows →' })
    button.focus()
    fireEvent.click(button)
    const line = await screen.findByText("Couldn't load. Try again.")
    expect(line).toHaveRole('status')
    expect(line).not.toHaveClass('sr-only')
    expect(document.querySelector('.animate-spin')).toBeNull()
    expect(upcomingRows()).toHaveLength(10)

    const retry = screen.getByRole('button', { name: 'Show all 12 shows →' })
    expect(retry).toHaveFocus()
    fireEvent.click(retry)
    expect(await screen.findByRole('button', { name: 'Loading shows' })).toHaveFocus()
    expect(screen.queryByText(/Couldn't load/)).toBeNull()
    arrive()
    await waitFor(() => expect(upcomingRows()).toHaveLength(12))
    expect(screen.queryByText(/Couldn't load/)).toBeNull()
    expect(openAttempts).toBe(2)
  })

  it('pages past the first 100 rows, and a failed page keeps the rows and says so', async () => {
    settled([])
    const offsets: (string | null)[] = []
    mockApiRequest.mockImplementation(async (url: string) => {
      const search = new URL(url, 'http://test.local').searchParams
      const totals = { shows: 130, cities: 1 }
      if (search.get('limit') === '10') {
        return body([], 0, Array.from({ length: 10 }, (_, i) => show(i + 1)), 130, totals)
      }
      const offset = Number(search.get('offset') ?? 0)
      if (offset === 0) return body([], 0, Array.from({ length: 100 }, (_, i) => show(i + 1)), 130, totals)
      offsets.push(search.get('offset'))
      if (offsets.length === 1) throw new Error('500')
      // Row 100 repeats, as it would when a show is added between two reads.
      return body([], 0, Array.from({ length: 31 }, (_, i) => show(100 + i)), 130, totals)
    })
    renderWithProviders(<LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />)

    fireEvent.click(await screen.findByRole('button', { name: 'Show all 130 shows →' }))
    expect(await screen.findByText('Showing 100 of 130 shows')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /Show next 30/ }))
    expect(await screen.findByText("Couldn't load. Try again.")).toBeInTheDocument()
    expect(upcomingRows()).toHaveLength(100)

    fireEvent.click(screen.getByRole('button', { name: /Show next 30/ }))
    await waitFor(() => expect(upcomingRows()).toHaveLength(130))
    expect(screen.queryByRole('button', { name: /Show next/ })).toBeNull()
    expect(offsets).toEqual(['100', '100'])
  })

  it('is left out when its read fails and no rows are held', async () => {
    settled([])
    mockApiRequest.mockRejectedValue(new Error('503'))
    const { container } = renderWithProviders(
      <LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />
    )
    await waitFor(() => expect(container.querySelector('.animate-spin')).toBeNull())
    expect(screen.queryByRole('heading')).toBeNull()
    expect(screen.queryByRole('table')).toBeNull()
  })

  it('leaves the venue and city cells readable to assistive tech on a phone', async () => {
    settled([])
    mockApiRequest.mockResolvedValue(body([], 0, [show(1)], 1, { shows: 1, cities: 1 }))
    renderWithProviders(<LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />)

    const cells = within((await screen.findByText('Artist 1')).closest('tr')!).getAllByRole('cell')
    expect(cells[2]).toHaveClass('max-sm:sr-only')
    expect(cells[3]).toHaveClass('max-sm:sr-only')
    expect(cells[2]).not.toHaveClass('max-sm:hidden')
  })

  it('reads the no-city list at once when nothing was seeded, even before the city settles', async () => {
    mockSelection.mockReturnValue({ isSettled: false, effectiveCities: [] })
    mockApiRequest.mockResolvedValue(body([], 0, [show(1)], 1, { shows: 1, cities: 1 }))
    renderWithProviders(<LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />)

    expect(await screen.findByText('Artist 1')).toBeInTheDocument()
    expect(mockApiRequest).toHaveBeenCalledTimes(1)
    expect(new URL(String(mockApiRequest.mock.calls[0][0]), 'http://test.local').searchParams.has('cities')).toBe(
      false
    )
  })

  it('opens at once before the city settles, and keeps the rows when the city moves the key', async () => {
    mockSelection.mockReturnValue({ isSettled: false, effectiveCities: [] })
    mockApiRequest.mockImplementation(async (url: string) => {
      const search = new URL(url, 'http://test.local').searchParams
      const rows = search.get('limit') === '10' ? 10 : 12
      return body([], 0, Array.from({ length: rows }, (_, i) => show(i + 1)), 12, { shows: 12, cities: 1 })
    })
    const { rerender } = renderWithProviders(
      <LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />
    )

    fireEvent.click(await screen.findByRole('button', { name: 'Show all 12 shows →' }))
    await waitFor(() => expect(upcomingRows()).toHaveLength(12))

    const held: (() => void)[] = []
    mockApiRequest.mockImplementation(async (url: string) => {
      await new Promise<void>(resolve => held.push(resolve))
      const search = new URL(url, 'http://test.local').searchParams
      const rows = search.get('limit') === '10' ? 10 : 12
      return body([], 0, Array.from({ length: rows }, (_, i) => show(i + 1)), 12, { shows: 12, cities: 1 })
    })
    settled([{ city: 'Phoenix', state: 'AZ' }])
    rerender(<LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />)
    // The city's opened list is in flight; the rows already open stay.
    await waitFor(() =>
      expect(
        mockApiRequest.mock.calls.some(([url]) =>
          new URL(String(url), 'http://test.local').searchParams.get('cities') === 'Phoenix,AZ'
        )
      ).toBe(true)
    )
    expect(upcomingRows()).toHaveLength(12)
    held.forEach(release => release())
    await waitFor(() => expect(screen.queryByText('Near Phoenix')).toBeNull())
  })
})
