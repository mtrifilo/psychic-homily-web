import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, within } from '@testing-library/react'
import { StationShowsDirectory } from './StationShowsDirectory'
import type { RadioShowListItem } from '../types'
import { localIso } from '../lib/localIso.testutil'

vi.mock('next/link', () => ({
  default: ({
    href,
    children,
    ...props
  }: {
    href: string
    children: React.ReactNode
    [key: string]: unknown
  }) => (
    <a href={href} {...props}>
      {children}
    </a>
  ),
}))

const mockUseRadioShows = vi.fn()
vi.mock('../hooks/useRadioShows', () => ({
  useRadioShows: (...args: unknown[]) => mockUseRadioShows(...args),
}))

function makeShow(overrides: Partial<RadioShowListItem> = {}): RadioShowListItem {
  return {
    id: 1,
    station_id: 1,
    station_name: 'WFMU',
    name: 'The Night Owl Show',
    slug: 'night-owl',
    host_name: 'Pedro Santos',
    schedule_display: 'Mon 9pm-12am',
    genre_tags: ['krautrock', 'psych'],
    image_url: null,
    is_active: true,
    lifecycle_state: 'active',
    episode_count: 142,
    latest_air_date: '2026-06-09',
    latest_starts_at: null,
    latest_ends_at: null,
    ...overrides,
  }
}

function setShows(shows: RadioShowListItem[]) {
  mockUseRadioShows.mockReturnValue({
    data: { shows, count: shows.length },
    isLoading: false,
  })
}

describe('StationShowsDirectory', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('requests the server-side latest sort', () => {
    setShows([makeShow()])
    render(<StationShowsDirectory stationId={1} stationSlug="wfmu" />)
    expect(mockUseRadioShows).toHaveBeenCalledWith(1, { sort: 'latest' })
  })

  it('renders show, host, schedule, genres, LAST date, and episode count', () => {
    setShows([makeShow()])
    render(<StationShowsDirectory stationId={1} stationSlug="wfmu" />)

    const showLink = screen.getByRole('link', { name: 'The Night Owl Show' })
    expect(showLink).toHaveAttribute('href', '/radio/wfmu/night-owl')
    expect(screen.getByText('Pedro Santos')).toBeInTheDocument()
    expect(screen.getByText('Mon 9pm-12am')).toBeInTheDocument()
    expect(screen.getByText('krautrock · psych')).toBeInTheDocument()
    expect(screen.getByText('Jun 9')).toBeInTheDocument()
    expect(screen.getByText('142')).toBeInTheDocument()
  })

  it('renders LAST viewer-local from the latest episode window (PSY-1306)', () => {
    // latest_air_date differs from the window's local day: discriminates the
    // starts_at-derived date (a station-date fallback would render Jun 8).
    setShows([
      makeShow({
        latest_air_date: '2026-06-08',
        latest_starts_at: localIso(2026, 5, 9, 15),
        latest_ends_at: localIso(2026, 5, 9, 18),
      }),
    ])
    render(<StationShowsDirectory stationId={1} stationSlug="wfmu" />)
    expect(screen.getByText('Jun 9')).toBeInTheDocument()
    expect(screen.queryByText('Jun 8')).not.toBeInTheDocument()
  })

  it('preserves the server order and dashes out missing LAST dates', () => {
    setShows([
      makeShow({ id: 1, name: 'Fresh Show', slug: 'fresh' }),
      makeShow({
        id: 2,
        name: 'Dormant Show',
        slug: 'dormant',
        host_name: null,
        schedule_display: null,
        genre_tags: null,
        latest_air_date: null,
        latest_starts_at: null,
        latest_ends_at: null,
        episode_count: 0,
      }),
    ])
    render(<StationShowsDirectory stationId={1} stationSlug="wfmu" />)

    const rows = screen.getAllByRole('row').slice(1) // skip header
    expect(within(rows[0]).getByText('Fresh Show')).toBeInTheDocument()
    expect(within(rows[1]).getByText('Dormant Show')).toBeInTheDocument()
    // Dormant row: host / schedule / genres / LAST all dash out.
    expect(within(rows[1]).getAllByText('—')).toHaveLength(4)
  })

  it('leaves missing values out of the stacked row but keeps their cells', () => {
    setShows([
      makeShow({ id: 1, episode_count: 412 }),
      makeShow({ id: 2, host_name: null, genre_tags: [], episode_count: 1 }),
      makeShow({
        id: 3,
        host_name: null,
        schedule_display: null,
        genre_tags: null,
        latest_air_date: null,
        episode_count: 0,
      }),
    ])
    render(<StationShowsDirectory stationId={1} stationSlug="wfmu" />)

    expect(
      screen.getAllByRole('columnheader').map(header => header.textContent)
    ).toEqual(['Show', 'Host', 'Schedule', 'Genres', 'Last', 'Eps'])
    const rows = screen
      .getAllByRole('row')
      .slice(1)
      .map(row => within(row).getAllByRole('cell'))
    expect(rows.map(cells => cells.length)).toEqual([6, 6, 6])
    expect(rows.map(cells => cells[5].textContent)).toEqual([
      '412 episodes',
      '1 episode',
      '0 episodes',
    ])

    const offLine = (cells: HTMLElement[]) =>
      cells.map(cell => cell.classList.contains('max-sm:sr-only'))
    expect(offLine(rows[0])).toEqual([false, false, false, false, false, false])
    expect(offLine(rows[1])).toEqual([false, true, false, true, false, false])
    expect(offLine(rows[2])).toEqual([false, true, true, true, true, false])

    // The dot joins host and schedule, so it needs both.
    expect(rows[0][2]).toHaveTextContent('· Mon 9pm-12am')
    expect(rows[1][2]).not.toHaveTextContent('·')
  })

  it('summarizes active vs archived counts', () => {
    setShows([
      makeShow({ id: 1 }),
      makeShow({ id: 2, name: 'Retired', slug: 'retired', lifecycle_state: 'retired' }),
      // Legacy is_active=false alone must NOT count as archived — it only
      // gates polling; lifecycle_state is the signal (PSY-1326).
      makeShow({ id: 3, name: 'Toggled', slug: 'toggled', is_active: false }),
    ])
    render(<StationShowsDirectory stationId={1} stationSlug="wfmu" />)
    expect(screen.getByText('2 active · 1 inactive')).toBeInTheDocument()
    // Dimming keys off lifecycle too: the retired row dims, the legacy
    // is_active=false row does not.
    const rows = screen.getAllByRole('row')
    expect(rows.find(r => within(r).queryByText('Retired'))).toHaveClass('opacity-60')
    expect(rows.find(r => within(r).queryByText('Toggled'))).not.toHaveClass('opacity-60')
  })

  describe('opening the list in steps', () => {
    const region = () => screen.getByRole('region', { name: 'Shows' })
    const showLinks = () => within(region()).getAllByRole('link')
    const button = (name: string) => screen.getByRole('button', { name })
    const buttonNames = () =>
      screen.queryAllByRole('button').map(b => b.getAttribute('aria-label'))

    function renderShows(count: number, active = count) {
      setShows(
        Array.from({ length: count }, (_, i) =>
          makeShow({
            id: i + 1,
            name: `Show ${i + 1}`,
            slug: `show-${i + 1}`,
            lifecycle_state: i < active ? 'active' : 'dormant',
          })
        )
      )
      render(<StationShowsDirectory stationId={1} stationSlug="wfmu" />)
    }

    it('adds 50 rows a step, names what is left, then drops "Showing"', () => {
      renderShows(88, 65)
      expect(showLinks()).toHaveLength(10)
      expect(region()).toHaveTextContent('Showing 10 of 88 shows · 65 active · 23 inactive')
      expect(buttonNames()).toEqual(['Show next 50 →'])

      fireEvent.click(button('Show next 50 →'))
      expect(showLinks()).toHaveLength(60)
      expect(region()).toHaveTextContent('Showing 60 of 88 shows · 65 active · 23 inactive')
      expect(buttonNames()).toEqual(['Show next 28 →', 'Show fewer'])

      fireEvent.click(button('Show next 28 →'))
      expect(showLinks()).toHaveLength(88)
      expect(region()).toHaveTextContent('88 shows · 65 active · 23 inactive')
      expect(region()).not.toHaveTextContent('Showing')
      expect(buttonNames()).toEqual(['Show fewer'])
    })

    it('returns to 10 rows from any step', () => {
      renderShows(130)
      fireEvent.click(button('Show next 50 →'))
      fireEvent.click(button('Show next 50 →'))
      expect(showLinks()).toHaveLength(110)

      fireEvent.click(button('Show fewer'))
      expect(showLinks()).toHaveLength(10)
      expect(buttonNames()).toEqual(['Show next 50 →'])
    })

    it('moves focus to the first new row, and back to "Show next" on close', () => {
      renderShows(14)
      fireEvent.click(button('Show next 4 →'))
      expect(screen.getByRole('link', { name: 'Show 11' })).toHaveFocus()

      fireEvent.click(button('Show fewer'))
      expect(button('Show next 4 →')).toHaveFocus()
    })

    it('closes with "Show next" at the height where "Show fewer" was', () => {
      const scrollBy = vi.spyOn(window, 'scrollBy').mockImplementation(() => {})
      const rect = vi
        .spyOn(HTMLElement.prototype, 'getBoundingClientRect')
        .mockImplementation(function (this: HTMLElement) {
          const top = this.getAttribute('aria-label') === 'Show fewer' ? 600 : -1400
          return new DOMRect(0, top, 100, 20)
        })
      renderShows(70)
      fireEvent.click(button('Show next 50 →'))
      fireEvent.click(button('Show fewer'))
      expect(scrollBy).toHaveBeenCalledExactlyOnceWith({ top: -2000, behavior: 'instant' })
      rect.mockRestore()
      scrollBy.mockRestore()
    })

    it('has no control and no count line at 10 shows', () => {
      renderShows(10)
      expect(showLinks()).toHaveLength(10)
      expect(screen.queryByRole('button')).not.toBeInTheDocument()
      expect(region()).not.toHaveTextContent('10 shows')
      expect(screen.getByText('10 active')).toBeInTheDocument()
    })
  })

  describe('finding a show', () => {
    const region = () => screen.getByRole('region', { name: 'Shows' })
    const field = () => screen.getByRole('textbox', { name: 'Find a show or host' })
    const type = (value: string) => fireEvent.change(field(), { target: { value } })
    const names = () =>
      within(region())
        .queryAllByRole('link')
        .map(link => link.textContent)
    /** What the page shows, which is not the copy the status element announces. */
    const seen = (text: string) => screen.getByText(text, { ignore: '[role="status"]' })
    const links = () =>
      within(region())
        .getAllByRole('button')
        .map(button => button.textContent)

    // Sixty active "The Show n", then rows that only a search over every show,
    // or over hosts, can reach.
    const station = [
      ...Array.from({ length: 60 }, (_, i) =>
        makeShow({ id: i + 1, name: `The Show ${i + 1}`, slug: `show-${i + 1}`, host_name: null })
      ),
      makeShow({ id: 61, name: 'Second Shift', slug: 'second', host_name: 'Dee Knight' }),
      makeShow({ id: 62, name: 'Overnight Freight', slug: 'over', host_name: null }),
      makeShow({
        id: 63,
        name: 'Musique Concrète',
        slug: 'musique',
        host_name: 'Zoë',
        lifecycle_state: 'dormant',
      }),
    ]

    function renderStation(shows = station) {
      setShows(shows)
      return render(<StationShowsDirectory stationId={1} stationSlug="wfmu" />)
    }

    it('has the field from 13 shows up', () => {
      const { unmount } = renderStation(station.slice(0, 12))
      expect(screen.queryByRole('textbox')).not.toBeInTheDocument()
      unmount()
      renderStation(station.slice(0, 13))
      expect(field()).toBeInTheDocument()
    })

    it('matches names and hosts over every show, in list order', () => {
      renderStation()
      type(' night ')
      expect(names()).toEqual(['Second Shift', 'Overnight Freight'])
      expect(screen.getByRole('status')).toHaveTextContent('2 shows match “night”')
      expect(seen('2 shows match “night”')).toBeInTheDocument()
      expect(region()).not.toHaveTextContent('active ·')
      expect(region()).not.toHaveTextContent('inactive')
    })

    it('ignores case and accents, on either side', () => {
      renderStation()
      for (const query of ['CONCRETE', 'concrète', 'zoe']) {
        type(query)
        expect(names()).toEqual(['Musique Concrète'])
      }
      expect(screen.getByRole('status')).toHaveTextContent('1 show matches “zoe”')
      expect(seen('1 show matches “zoe”')).toBeInTheDocument()
      expect(screen.getAllByRole('row')[1]).toHaveClass('opacity-60')
    })

    it('opens 50 matches at once and the rest in steps, without "Show fewer"', () => {
      renderStation()
      type('the')
      expect(names()).toHaveLength(50)
      expect(screen.getByRole('status')).toHaveTextContent(
        'Showing 50 of 60 shows that match “the”'
      )
      expect(seen('Showing 50 of 60 shows that match “the”')).toBeInTheDocument()
      // The field's own clear button has no text.
      expect(links()).toEqual(['', '[Show next 10 →]', '[Clear search]'])

      fireEvent.click(screen.getByRole('button', { name: 'Show next 10 →' }))
      expect(names()).toHaveLength(60)
      expect(screen.getByRole('link', { name: 'The Show 51' })).toHaveFocus()
      expect(screen.getByRole('status')).toHaveTextContent('60 shows match “the”')

      // A new query starts at 50 again.
      type('the ')
      expect(names()).toHaveLength(50)
    })

    it('says so when nothing matches', () => {
      renderStation()
      type('zzyzx')
      expect(screen.queryByRole('table')).not.toBeInTheDocument()
      expect(screen.getByRole('status')).toHaveTextContent(
        'No shows match “zzyzx”. The search looks at show names and hosts.'
      )
      expect(seen('No shows match “zzyzx”.')).toBeInTheDocument()
      expect(seen('The search looks at show names and hosts.')).toBeInTheDocument()

      expect(links()).toEqual(['', '[Clear search]'])
      fireEvent.click(screen.getAllByRole('button', { name: 'Clear search' })[1])
      expect(names()).toHaveLength(10)
      expect(field()).toHaveFocus()
    })

    it.each(['the field button', 'the link under the rows', 'deleting the text'])(
      'returns to the rows that were open, by %s',
      way => {
        renderStation()
        fireEvent.click(screen.getByRole('button', { name: 'Show next 50 →' }))
        expect(names()).toHaveLength(60)
        type('night')
        expect(names()).toHaveLength(2)

        const [inField, underRows] = screen.getAllByRole('button', { name: 'Clear search' })
        if (way === 'the field button') fireEvent.click(inField)
        else if (way === 'the link under the rows') fireEvent.click(underRows)
        else type('')

        expect(names()).toHaveLength(60)
        expect(field()).toHaveValue('')
        expect(screen.getByRole('status')).toBeEmptyDOMElement()
        expect(region()).toHaveTextContent('Showing 60 of 63 shows · 62 active · 1 inactive')
        if (way !== 'deleting the text') expect(field()).toHaveFocus()
      }
    )

    it('treats spaces alone as no search', () => {
      renderStation()
      type('   ')
      expect(names()).toHaveLength(10)
      expect(screen.getByRole('status')).toBeEmptyDOMElement()
    })
  })

  it('renders the empty state when a station has no shows', () => {
    setShows([])
    render(<StationShowsDirectory stationId={1} stationSlug="wfmu" />)
    expect(screen.getByText('No shows yet.')).toBeInTheDocument()
  })
})
