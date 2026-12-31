import { describe, it, expect, vi, beforeEach } from 'vitest'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import { renderWithProviders } from '@/test/utils'
import type { LabelRosterArtist, LabelRosterPage } from '../types'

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

import { LabelRoster } from './LabelRoster'

function artist(id: number, overrides: Partial<LabelRosterArtist> = {}): LabelRosterArtist {
  return {
    id,
    slug: `artist-${id}`,
    name: `Artist ${id}`,
    city: 'Chicago',
    state: 'IL',
    upcoming_show_count: 0,
    ...overrides,
  }
}

function page(artists: LabelRosterArtist[], total: number): LabelRosterPage {
  return { artists, count: artists.length, total }
}

function range(from: number, to: number): LabelRosterArtist[] {
  return Array.from({ length: to - from + 1 }, (_, i) => artist(from + i))
}

/** Answers by the request's limit and offset. */
function serve(pages: Record<string, LabelRosterPage>) {
  mockApiRequest.mockImplementation(async (url: string) => {
    const search = new URL(url, 'http://test.local').searchParams
    const key = `${search.get('limit')}:${search.get('offset') ?? '0'}`
    const body = pages[key]
    if (!body) throw new Error(`unexpected roster read ${url}`)
    return body
  })
}

/** The names on screen, in the short run or in the opened table. */
function rosterNames(): string[] {
  const roster = screen.queryByRole('table', { name: 'Roster' }) ?? screen.getByRole('list', { name: 'Roster' })
  return within(roster)
    .getAllByRole('link')
    .filter(link => link.getAttribute('href')?.startsWith('/artists/'))
    .map(link => link.textContent ?? '')
}

describe('LabelRoster', () => {
  beforeEach(() => {
    mockApiRequest.mockReset()
  })

  it('renders nothing for an empty roster', async () => {
    serve({ '12:0': page([], 0) })
    const { container } = renderWithProviders(<LabelRoster labelIdOrSlug="matador" />)
    await waitFor(() => expect(mockApiRequest).toHaveBeenCalled())
    await waitFor(() => expect(container.querySelector('section')).toBeNull())
    expect(container.querySelector('.animate-spin')).toBeNull()
  })

  it('is a run of linked names, with no control and no order line when twelve hold it all', async () => {
    serve({ '12:0': page(range(1, 12), 12) })
    renderWithProviders(<LabelRoster labelIdOrSlug="matador" />)

    expect(await screen.findByRole('link', { name: 'Artist 1' })).toHaveAttribute('href', '/artists/artist-1')
    expect(rosterNames()).toHaveLength(12)
    expect(screen.queryByRole('table')).toBeNull()
    expect(screen.queryByText('A to Z.')).toBeNull()
    expect(screen.queryByRole('button')).toBeNull()
    expect(screen.queryByText('Chicago, IL')).toBeNull()
  })

  it('says "A to Z." over twelve of a longer roster', async () => {
    serve({ '12:0': page(range(1, 12), 272) })
    renderWithProviders(<LabelRoster labelIdOrSlug="matador" />)

    expect(await screen.findByText('A to Z.')).toBeInTheDocument()
    expect(rosterNames()).toHaveLength(12)
    expect(screen.getByRole('button', { name: 'Show all 272 artists →' })).toBeInTheDocument()
  })

  async function openWith(artists: LabelRosterArtist[]) {
    serve({ '12:0': page(range(1, 12), 13), '100:0': page(artists, 13) })
    renderWithProviders(<LabelRoster labelIdOrSlug="matador" />)
    fireEvent.click(await screen.findByRole('button', { name: 'Show all 13 artists →' }))
    await screen.findByRole('table', { name: 'Roster' })
  }

  it('has no Next show column when nothing on the opened page is booked', async () => {
    await openWith(range(1, 13))
    expect(screen.queryByRole('columnheader', { name: 'Next show' })).toBeNull()
    expect(screen.getAllByRole('row')[1].querySelectorAll('td')).toHaveLength(2)
    expect(screen.queryByText('Soonest first, then A to Z.')).toBeNull()
  })

  it('shows the next show on a booked row and nothing on a quiet one', async () => {
    await openWith([
      artist(1, {
        upcoming_show_count: 2,
        next_show: {
          id: 50,
          slug: 'pale-harbor-2026-12-27',
          event_date: '2026-12-27',
          venue_city: 'Chicago',
          venue_state: 'IL',
          venue_name: 'The Lantern Room',
          venue_slug: 'the-lantern-room',
        },
      }),
      ...range(2, 13),
    ])

    const booked = screen.getByText('Artist 1').closest('tr')!
    // Only a phone, which has no column heads, says "next:".
    expect(within(booked).getByText('next:')).toHaveClass('sm:hidden')
    // The venue's own day, never shifted a day back by a UTC-midnight parse.
    expect(within(booked).getByRole('link', { name: 'Sun, Dec 27' })).toHaveAttribute(
      'href',
      '/shows/pale-harbor-2026-12-27'
    )
    const quiet = screen.getByText('Artist 2').closest('tr')!
    expect(quiet.textContent).not.toMatch(/next|no upcoming/i)
  })

  it('opens 100 in place, then pages the next 100 and drops repeated artists', async () => {
    serve({
      '12:0': page(range(1, 12), 230),
      '100:0': page(range(1, 100), 230),
      // The order moved between reads: artist 100 comes back on page two.
      '100:100': page([artist(100), ...range(101, 199)], 230),
    })
    renderWithProviders(<LabelRoster labelIdOrSlug="matador" />)

    expect(await screen.findByText('Artist 12')).toBeInTheDocument()
    expect(rosterNames()).toHaveLength(12)

    fireEvent.click(screen.getByRole('button', { name: 'Show all 230 artists →' }))
    await screen.findByText('Artist 100')
    expect(rosterNames()).toHaveLength(100)
    expect(screen.getByText('Showing 100 of 230 artists')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Show next 100 →' }))
    await screen.findByText('Artist 199')
    const names = rosterNames()
    expect(names).toHaveLength(199)
    expect(names.filter(name => name === 'Artist 100')).toHaveLength(1)
    expect(screen.getByText('Showing 199 of 230 artists')).toBeInTheDocument()
    // The server has 30 rows left past offset 200, whatever repeats dropped.
    expect(screen.getByRole('button', { name: 'Show next 30 →' })).toBeInTheDocument()

    const offsets = mockApiRequest.mock.calls.map(([url]) =>
      new URL(String(url), 'http://test.local').search
    )
    expect(offsets).toEqual([
      '?sort=name&limit=12',
      '?sort=name&limit=100',
      '?sort=name&limit=100&offset=100',
    ])
  })

  it('offers no map link unless one is given', async () => {
    serve({ '12:0': page([artist(1)], 1) })
    const { rerender } = renderWithProviders(<LabelRoster labelIdOrSlug="matador" />)
    await screen.findByText('Artist 1')
    expect(screen.queryByText(/See them on the map/)).toBeNull()

    rerender(<LabelRoster labelIdOrSlug="matador" mapHref="/graph?label=matador" />)
    expect(screen.getByRole('link', { name: /See them on the map/ })).toHaveAttribute(
      'href',
      '/graph?label=matador'
    )
  })

  it('puts "Show all" back after a failed open, and clicking it asks again', async () => {
    const twelve = range(1, 12)
    const fifteen = range(1, 15)
    let openAttempts = 0
    let arrive = () => {}
    mockApiRequest.mockImplementation(async (url: string) => {
      if (new URL(url, 'http://test.local').searchParams.get('limit') === '12') return page(twelve, 15)
      openAttempts += 1
      if (openAttempts === 1) throw new Error('500')
      await new Promise<void>(resolve => { arrive = resolve })
      return page(fifteen, 15)
    })
    const { container } = renderWithProviders(<LabelRoster labelIdOrSlug="matador" />)

    const button = await screen.findByRole('button', { name: 'Show all 15 artists →' })
    button.focus()
    fireEvent.click(button)
    const line = await screen.findByText("Couldn't load. Try again.")
    expect(line).toHaveRole('status')
    expect(line).not.toHaveClass('sr-only')
    expect(container.querySelector('.animate-spin')).toBeNull()
    expect(rosterNames()).toHaveLength(12)

    const retry = screen.getByRole('button', { name: 'Show all 15 artists →' })
    expect(retry).toHaveFocus()
    fireEvent.click(retry)
    expect(await screen.findByRole('button', { name: 'Loading artists' })).toHaveFocus()
    expect(screen.queryByText(/Couldn't load/)).toBeNull()
    arrive()
    await waitFor(() => expect(rosterNames()).toHaveLength(15))
    expect(screen.queryByText(/Couldn't load/)).toBeNull()
    expect(openAttempts).toBe(2)
  })

  it('says so when a next page fails, and leaves the control to try again', async () => {
    mockApiRequest.mockImplementation(async (url: string) => {
      const search = new URL(url, 'http://test.local').searchParams
      if (search.get('limit') === '12') return page(range(1, 12), 230)
      if (search.get('offset') === null) return page(range(1, 100), 230)
      throw new Error('500')
    })
    renderWithProviders(<LabelRoster labelIdOrSlug="matador" />)

    fireEvent.click(await screen.findByRole('button', { name: 'Show all 230 artists →' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Show next 100 →' }))
    expect(await screen.findByRole('status')).toHaveTextContent("Couldn't load. Try again.")
    expect(screen.getByRole('button', { name: 'Show next 100 →' })).toBeEnabled()
  })

  it('renders nothing when its read fails', async () => {
    mockApiRequest.mockRejectedValue(new Error('500'))
    const { container } = renderWithProviders(<LabelRoster labelIdOrSlug="matador" />)

    await waitFor(() => expect(container.querySelector('.animate-spin')).toBeNull())
    expect(container).toBeEmptyDOMElement()
  })
})
