import { describe, it, expect, vi, beforeEach } from 'vitest'
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'
import type { ArtistTrajectory } from '../types'

const mockUseTrajectory = vi.fn()
vi.mock('../hooks/useFestivals', () => ({
  useArtistFestivalTrajectory: (opts: unknown) => mockUseTrajectory(opts),
}))

import { ArtistTrajectoryChart } from './ArtistTrajectoryChart'

function makeTrajectory(overrides: Partial<ArtistTrajectory> = {}): ArtistTrajectory {
  return {
    artist: { id: 1, name: 'Test Artist', slug: 'test-artist' },
    appearances: [
      { festival_slug: 'sxsw-2024', festival_name: 'SXSW 2024', year: 2024, tier: 'not_stated', cancelled: false },
      { festival_slug: 'pitchfork-2023', festival_name: 'Pitchfork 2023', year: 2023, tier: 'opener', cancelled: false },
    ],
    best_tier: 'not_stated',
    total_appearances: 2,
    cancelled_count: 0,
    ...overrides,
  }
}

describe('ArtistTrajectoryChart', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('returns null when the artist has no festival appearances', () => {
    mockUseTrajectory.mockReturnValue({ data: null, isLoading: false })
    const { container } = renderWithProviders(
      <ArtistTrajectoryChart artistIdOrSlug={1} />
    )
    expect(container.firstChild).toBeNull()
  })

  it('renders the chart with header + appearances when data is present', () => {
    mockUseTrajectory.mockReturnValue({
      data: makeTrajectory(),
      isLoading: false,
    })
    renderWithProviders(<ArtistTrajectoryChart artistIdOrSlug={1} />)
    expect(screen.getByText('Festival appearances')).toBeInTheDocument()
    expect(screen.getByText('SXSW 2024')).toBeInTheDocument()
    expect(screen.getByText('Pitchfork 2023')).toBeInTheDocument()
    expect(screen.getByText('2 festival appearances')).toBeInTheDocument()
  })

  it.each([
    [2, '2 festival appearances. 1 cancelled, not counted.'],
    [1, '1 festival appearance. 1 cancelled, not counted.'],
    [0, '0 festival appearances. 1 cancelled, not counted.'],
  ])('strikes and marks a cancelled appearance beside %i others', (played, line) => {
    const data = makeTrajectory({ total_appearances: played, cancelled_count: 1 })
    data.appearances = [
      ...data.appearances.slice(0, played),
      { festival_slug: 'off-2025', festival_name: 'Off 2025', year: 2025, tier: 'headliner', cancelled: true },
    ]
    mockUseTrajectory.mockReturnValue({ data, isLoading: false })
    renderWithProviders(<ArtistTrajectoryChart artistIdOrSlug={1} />)
    const link = screen.getByRole('link', { name: 'Off 2025 cancelled' })
    expect(link).toHaveAttribute('href', '/festivals/off-2025')
    expect(document.querySelectorAll('s')).toHaveLength(1)
    expect(link.querySelector('s')).toHaveTextContent('Off 2025')
    // The mark stands where a stated level would.
    expect(link.parentElement).toHaveTextContent(/^Off 2025 cancelled$/)
    expect(screen.getAllByText('cancelled')).toHaveLength(1)
    expect(screen.getByText(line)).toBeInTheDocument()
  })

  it('follows the festival name with a stated level, and says nothing when none is stated', () => {
    mockUseTrajectory.mockReturnValue({
      data: makeTrajectory({
        appearances: [
          { festival_slug: 'a-2022', festival_name: 'A 2022', year: 2022, tier: 'opener', cancelled: false },
          { festival_slug: 'b-2023', festival_name: 'B 2023', year: 2023, tier: 'dj', cancelled: false },
          { festival_slug: 'c-2024', festival_name: 'C 2024', year: 2024, tier: 'not_stated', cancelled: false },
          { festival_slug: 'd-2025', festival_name: 'D 2025', year: 2025, tier: 'headliner', cancelled: false },
        ],
        total_appearances: 4,
      }),
      isLoading: false,
    })
    renderWithProviders(<ArtistTrajectoryChart artistIdOrSlug={1} />)

    expect(screen.queryByText('Billed as')).not.toBeInTheDocument()
    expect(screen.queryByText(/not stated/i)).not.toBeInTheDocument()
    // Newest first.
    const cells = screen
      .getAllByRole('link')
      .map((link) => link.parentElement?.textContent)
    expect(cells).toEqual(['D 2025 Headliner', 'C 2024', 'B 2023 DJ', 'A 2022'])
    expect(screen.getByRole('link', { name: 'D 2025' })).toHaveAttribute(
      'href',
      '/festivals/d-2025'
    )
  })

  it('renders the header with a [Show] toggle when defaultCollapsed and body is hidden', () => {
    mockUseTrajectory.mockReturnValue({
      data: makeTrajectory(),
      isLoading: false,
    })
    renderWithProviders(
      <ArtistTrajectoryChart artistIdOrSlug={1} defaultCollapsed />
    )
    expect(screen.getByText('Festival appearances')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Show' })).toBeInTheDocument()
    expect(screen.queryByText('SXSW 2024')).not.toBeInTheDocument()
  })

  it('reveals the body when [Show] is clicked in collapsed mode', async () => {
    const user = userEvent.setup()
    mockUseTrajectory.mockReturnValue({
      data: makeTrajectory(),
      isLoading: false,
    })
    renderWithProviders(
      <ArtistTrajectoryChart artistIdOrSlug={1} defaultCollapsed />
    )
    await user.click(screen.getByRole('button', { name: 'Show' }))
    expect(screen.getByText('SXSW 2024')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Hide' })).toBeInTheDocument()
  })

  it('still hides the entire component when collapsed and there are no appearances', () => {
    mockUseTrajectory.mockReturnValue({ data: null, isLoading: false })
    const { container } = renderWithProviders(
      <ArtistTrajectoryChart artistIdOrSlug={1} defaultCollapsed />
    )
    expect(container.firstChild).toBeNull()
  })
})
