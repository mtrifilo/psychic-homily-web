import { Activity } from 'react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { SeriesComparison } from '../types'

const mockUseSeries = vi.fn()
vi.mock('../hooks/useFestivals', () => ({
  useSeriesComparison: (opts: unknown) => mockUseSeries(opts),
}))

import { SeriesHistory } from './SeriesHistory'

function makeComparison(
  overrides: Partial<SeriesComparison> = {}
): SeriesComparison {
  return {
    series_slug: 'form-arcosanti',
    editions: [
      { festival_id: 10, name: 'FORM 2023', slug: 'form-2023', year: 2023, artist_count: 30, cancelled: false },
      { festival_id: 11, name: 'FORM 2024', slug: 'form-2024', year: 2024, artist_count: 40, cancelled: false },
    ],
    returning_artists: [
      {
        artist: { id: 1, name: 'Returner', slug: 'returner' },
        years: [2023, 2024],
        tiers: { '2023': 'not_stated', '2024': 'headliner' },
      },
    ],
    newcomers: [
      { artist: { id: 2, name: 'Newbie', slug: 'newbie' }, tier: 'not_stated' },
    ],
    compared_year: 2024,
    retention_rate: 0.5,
    lineup_growth: 0.33,
    ...overrides,
  }
}

describe('SeriesHistory', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('renders nothing when fewer than 2 editions exist', () => {
    mockUseSeries.mockReturnValue({ data: undefined, isLoading: false })
    const { container } = render(
      <SeriesHistory seriesSlug="form-arcosanti" editions={[{ year: 2024 }]} />
    )
    expect(container.firstChild).toBeNull()
  })

  it('disables the hook until at least two years are present', () => {
    mockUseSeries.mockReturnValue({ data: undefined, isLoading: false })
    render(
      <SeriesHistory
        seriesSlug="form-arcosanti"
        editions={[{ year: 2023 }, { year: 2024 }]}
      />
    )
    expect(mockUseSeries).toHaveBeenCalledWith({
      seriesSlug: 'form-arcosanti',
      years: [2023, 2024],
      enabled: true,
    })
  })

  it('shows a loading spinner while fetching with enough years', () => {
    mockUseSeries.mockReturnValue({ data: undefined, isLoading: true })
    const { container } = render(
      <SeriesHistory
        seriesSlug="form-arcosanti"
        editions={[{ year: 2023 }, { year: 2024 }]}
      />
    )
    expect(container.querySelector('.animate-spin')).toBeInTheDocument()
  })

  it('renders nothing when the comparison data is absent', () => {
    mockUseSeries.mockReturnValue({ data: null, isLoading: false })
    const { container } = render(
      <SeriesHistory
        seriesSlug="form-arcosanti"
        editions={[{ year: 2023 }, { year: 2024 }]}
      />
    )
    expect(container.firstChild).toBeNull()
  })

  describe('returning artists', () => {
    const editions = [{ year: 2023 }, { year: 2024 }]
    const returning = (count: number) =>
      Array.from({ length: count }, (_, i) => ({
        artist: { id: i + 1, name: `Artist ${i + 1}`, slug: `artist-${i + 1}` },
        years: [2023, 2024],
        tiers: {},
      }))

    it('shows 20, then the rest in place with focus on the first new one', async () => {
      mockUseSeries.mockReturnValue({
        data: makeComparison({ returning_artists: returning(34) }),
        isLoading: false,
      })
      render(<SeriesHistory seriesSlug="form-arcosanti" editions={editions} />)
      expect(screen.getByText('Returning artists (34)')).toBeInTheDocument()
      expect(screen.getByRole('link', { name: 'Artist 20' })).toBeInTheDocument()
      expect(screen.queryByRole('link', { name: 'Artist 21' })).not.toBeInTheDocument()

      await userEvent.click(screen.getByRole('button', { name: 'Show all 34 artists →' }))

      expect(screen.getByRole('link', { name: 'Artist 34' })).toBeInTheDocument()
      expect(screen.getByRole('link', { name: 'Artist 21' })).toHaveFocus()
      expect(screen.queryByRole('button', { name: /Show all/ })).not.toBeInTheDocument()
    })

    it('leaves focus alone when the reader comes back to the opened list', async () => {
      mockUseSeries.mockReturnValue({
        data: makeComparison({ returning_artists: returning(34) }),
        isLoading: false,
      })
      const page = (mode: 'visible' | 'hidden') => (
        <Activity mode={mode}>
          <SeriesHistory seriesSlug="form-arcosanti" editions={editions} />
        </Activity>
      )
      const { rerender } = render(page('visible'))
      await userEvent.click(screen.getByRole('button', { name: 'Show all 34 artists →' }))
      screen.getByRole('link', { name: 'Artist 3' }).focus()
      rerender(page('hidden'))
      rerender(page('visible'))
      expect(screen.getByRole('link', { name: 'Artist 21' })).not.toHaveFocus()
    })

    it('has no control at 20', () => {
      mockUseSeries.mockReturnValue({
        data: makeComparison({ returning_artists: returning(20) }),
        isLoading: false,
      })
      render(<SeriesHistory seriesSlug="form-arcosanti" editions={editions} />)
      expect(screen.queryByRole('button', { name: /Show all/ })).not.toBeInTheDocument()
    })
  })

  it('names the newcomers by the compared year, not by a later cancelled one', () => {
    const data = makeComparison()
    data.editions.push({
      festival_id: 12, name: 'FORM 2025', slug: 'form-2025', year: 2025, artist_count: 20, cancelled: true,
    })
    mockUseSeries.mockReturnValue({ data, isLoading: false })
    render(
      <SeriesHistory
        seriesSlug="form-arcosanti"
        editions={[{ year: 2023 }, { year: 2024 }, { year: 2025 }]}
      />
    )
    expect(screen.getByText('2024 newcomers (1)')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: /2025/ })).toHaveTextContent('2025cancelled')
  })

  it('states no figures when there was nothing to compare', () => {
    mockUseSeries.mockReturnValue({
      data: makeComparison({
        compared_year: null, newcomers: [], retention_rate: 0, lineup_growth: 0,
      }),
      isLoading: false,
    })
    render(
      <SeriesHistory
        seriesSlug="form-arcosanti"
        editions={[{ year: 2023 }, { year: 2024 }]}
      />
    )
    expect(screen.queryByText(/Retention/)).not.toBeInTheDocument()
    expect(screen.queryByText(/Lineup Growth/)).not.toBeInTheDocument()
    expect(screen.queryByText(/newcomers/)).not.toBeInTheDocument()
  })

  it('renders editions, metrics, returning artists, and newcomers', () => {
    mockUseSeries.mockReturnValue({ data: makeComparison(), isLoading: false })
    render(
      <SeriesHistory
        seriesSlug="form-arcosanti"
        editions={[{ year: 2023 }, { year: 2024 }]}
      />
    )

    // Edition links
    const editionLink = screen.getByRole('link', { name: /2023/ })
    expect(editionLink).toHaveAttribute('href', '/festivals/form-2023')

    // Metrics formatting
    expect(screen.getByText('50%')).toBeInTheDocument()
    expect(screen.getByText('+33%')).toBeInTheDocument()

    // Returning artists header reflects the count and lists the artist
    expect(screen.getByText('Returning artists (1)')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Returner' })).toBeInTheDocument()

    // Newcomers header uses the latest year, and lists the newcomer
    expect(screen.getByText('2024 newcomers (1)')).toBeInTheDocument()
    expect(screen.getByText('Newbie')).toBeInTheDocument()
  })

  it.each([
    ['nothing when no year states a level', [2023, 2024], ['not_stated', 'opener'], ''],
    ['the one stated level with its year', [2023, 2024], ['not_stated', 'headliner'], 'headliner in 2024'],
    ['an arrow when every year states one', [2023, 2024], ['dj', 'headliner'], 'dj→headliner'],
    [
      'years with the arrow when some state none',
      [2022, 2023, 2024],
      ['dj', 'not_stated', 'headliner'],
      'dj in 2022→headliner in 2024',
    ],
  ])('shows a returning artist %s', (_name, years, levels, expected) => {
    mockUseSeries.mockReturnValue({
      data: makeComparison({
        returning_artists: [
          {
            artist: { id: 1, name: 'Returner', slug: 'returner' },
            years,
            tiers: Object.fromEntries(years.map((year, i) => [year, levels[i]])),
          },
        ],
      }),
      isLoading: false,
    })
    render(
      <SeriesHistory seriesSlug="form-arcosanti" editions={years.map((year) => ({ year }))} />
    )
    const row = screen.getByRole('link', { name: 'Returner' }).parentElement
    expect(row?.textContent).toBe(`Returner${expected}`)
    expect(screen.queryByText(/not stated/i)).not.toBeInTheDocument()
  })

  it('shows a newcomer level only when stated', () => {
    mockUseSeries.mockReturnValue({
      data: makeComparison({
        newcomers: [
          { artist: { id: 2, name: 'Newbie', slug: 'newbie' }, tier: 'not_stated' },
          { artist: { id: 3, name: 'Spinner', slug: 'spinner' }, tier: 'dj' },
        ],
      }),
      isLoading: false,
    })
    render(
      <SeriesHistory
        seriesSlug="form-arcosanti"
        editions={[{ year: 2023 }, { year: 2024 }]}
      />
    )
    expect(screen.getByRole('link', { name: 'Newbie' }).textContent).toBe('Newbie')
    expect(screen.getByRole('link', { name: /Spinner/ }).textContent).toBe('Spinnerdj')
  })

  it('shows a year with no stored acts by its year alone', () => {
    const [first, second] = makeComparison().editions
    mockUseSeries.mockReturnValue({
      data: makeComparison({ editions: [{ ...first, artist_count: 0, cancelled: false }, second] }),
      isLoading: false,
    })
    render(
      <SeriesHistory
        seriesSlug="form-arcosanti"
        editions={[{ year: 2023 }, { year: 2024 }]}
      />
    )
    const cards = screen
      .getAllByRole('link')
      .filter((link) => link.getAttribute('href')?.startsWith('/festivals/'))
    expect(cards.map((card) => card.textContent)).toEqual(['2023', '202440 artists'])
  })

  it('prefixes negative lineup growth with no plus sign', () => {
    mockUseSeries.mockReturnValue({
      data: makeComparison({ lineup_growth: -0.2 }),
      isLoading: false,
    })
    render(
      <SeriesHistory
        seriesSlug="form-arcosanti"
        editions={[{ year: 2023 }, { year: 2024 }]}
      />
    )
    expect(screen.getByText('-20%')).toBeInTheDocument()
  })
})
