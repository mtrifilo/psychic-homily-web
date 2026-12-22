import { describe, it, expect, vi, beforeEach } from 'vitest'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import { renderWithProviders } from '@/test/utils'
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
  useHomeShowCitySelection: () => mockSelection(),
}))

vi.mock('@/features/notifications', () => ({
  NotifyMeButton: ({ bracketLabel }: { bracketLabel?: string }) => (
    <button type="button">{bracketLabel}</button>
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

function upcomingRows(): HTMLElement[] {
  const table = screen.getByRole('table', { name: 'Upcoming shows' })
  return within(table)
    .getAllByRole('row')
    .filter(row => within(row).queryAllByRole('cell').length > 0)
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
    expect(within(line).getByRole('button', { name: 'Alert me to shows' })).toBeInTheDocument()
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

  it('asks with no city while the visitor city is still resolving', async () => {
    mockSelection.mockReturnValue({ isSettled: false, effectiveCities: [{ city: 'Phoenix', state: 'AZ' }] })
    mockApiRequest.mockResolvedValue(body([], 0, [show(1)], 1, { shows: 1, cities: 1 }))
    renderWithProviders(<LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />)

    await screen.findByText('Artist 1')
    const url = new URL(String(mockApiRequest.mock.calls[0][0]), 'http://test.local')
    expect(url.searchParams.has('cities')).toBe(false)
    expect(screen.queryByText(/^Near /)).toBeNull()
  })

  it('opens in place and drops Everywhere rows already listed', async () => {
    settled([{ city: 'Phoenix', state: 'AZ' }])
    const near = [show(1, 'Phoenix', 'AZ'), show(2, 'Phoenix', 'AZ')]
    mockApiRequest.mockImplementation(async (url: string) => {
      const search = new URL(url, 'http://test.local').searchParams
      if (search.get('limit') === '10') {
        return body(near, 2, Array.from({ length: 10 }, (_, i) => show(10 + i)), 14, {
          shows: 16,
          cities: 3,
        })
      }
      // The expanded page repeats show 10 and a Near row; neither may print twice.
      return body(
        near,
        2,
        [show(10), show(2, 'Phoenix', 'AZ'), ...Array.from({ length: 13 }, (_, i) => show(11 + i))],
        14,
        { shows: 16, cities: 3 }
      )
    })
    renderWithProviders(<LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />)

    fireEvent.click(await screen.findByRole('button', { name: 'Show all 16 shows →' }))
    await waitFor(() => expect(upcomingRows()).toHaveLength(16))
    const ids = upcomingRows().map(row => within(row).getAllByRole('link')[0].getAttribute('href'))
    expect(new Set(ids).size).toBe(ids.length)
    for (const row of upcomingRows()) {
      expect(row.className).not.toContain('max-sm:hidden')
    }
    const expandedUrl = new URL(String(mockApiRequest.mock.calls.at(-1)?.[0]), 'http://test.local')
    expect(expandedUrl.searchParams.get('limit')).toBe('100')
    expect(expandedUrl.searchParams.get('cities')).toBe('Phoenix,AZ')
    expect(expandedUrl.searchParams.get('near_limit')).toBe('2')
  })

  it('offers "Show all" only on a phone when every show fits the desktop summary', async () => {
    settled([])
    mockApiRequest.mockResolvedValue(
      body([], 0, Array.from({ length: 7 }, (_, i) => show(i + 1)), 7, { shows: 7, cities: 1 })
    )
    renderWithProviders(<LabelUpcoming labelIdOrSlug="matador" labelId={1} labelName="Matador Records" />)

    const button = await screen.findByRole('button', { name: 'Show all 7 shows →' })
    expect(button.className).toContain('sm:hidden')
  })
})
