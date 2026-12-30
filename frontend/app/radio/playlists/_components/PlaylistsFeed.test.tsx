import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import type { RadioStationEpisodeRow } from '@/features/radio'

const mockUseRecentRadioEpisodes = vi.fn()

vi.mock('@/features/radio', async importOriginal => {
  const actual = await importOriginal<typeof import('@/features/radio')>()
  return {
    ...actual,
    useRecentRadioEpisodes: (...args: unknown[]) =>
      mockUseRecentRadioEpisodes(...args),
  }
})

const { replace, nav } = vi.hoisted(() => ({
  replace: vi.fn(),
  nav: { params: new URLSearchParams() },
}))
vi.mock('next/navigation', () => ({
  useRouter: () => ({ replace }),
  useSearchParams: () => nav.params,
}))

import { PlaylistsFeed } from './PlaylistsFeed'

function makeRow(
  overrides: Partial<RadioStationEpisodeRow> = {}
): RadioStationEpisodeRow {
  return {
    id: 1,
    title: null,
    air_date: '2026-06-09',
    starts_at: null,
    ends_at: null,
    play_count: 24,
    archive_url: null,
    show_id: 3,
    show_name: 'The Night Owl Show',
    show_slug: 'night-owl',
    station_id: 2,
    station_name: 'WFMU',
    station_slug: 'wfmu',
    artist_preview: [
      { artist_name: 'CAN', artist_id: 9, artist_slug: 'can' },
      { artist_name: "it's all meat", artist_id: null, artist_slug: null },
    ],
    ...overrides,
  }
}

function setEpisodes(
  episodes: RadioStationEpisodeRow[],
  total = episodes.length
) {
  mockUseRecentRadioEpisodes.mockReturnValue({
    data: { episodes, total },
    isLoading: false,
    isFetching: false,
    error: null,
  })
}

describe('PlaylistsFeed', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    nav.params = new URLSearchParams()
  })

  it('renders the first 50 via the hub table, with page links to the rest', () => {
    setEpisodes([makeRow()], 5120)
    render(<PlaylistsFeed />)

    expect(mockUseRecentRadioEpisodes).toHaveBeenLastCalledWith({ limit: 50, offset: 0 })
    expect(screen.getByRole('link', { name: 'The Night Owl Show' })).toHaveAttribute(
      'href',
      '/radio/wfmu/night-owl'
    )
    expect(screen.getByRole('link', { name: 'CAN' })).toHaveAttribute('href', '/artists/can')
    expect(screen.getByText('Showing 1–50 of 5,120 · Page 1 of 103')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Page 103' })).toHaveAttribute(
      'href',
      '/radio/playlists?page=103'
    )
    expect(screen.getAllByRole('link', { name: 'Older' })[0]).toHaveAttribute(
      'href',
      '/radio/playlists?page=2'
    )
  })

  it('reads the page in the address', () => {
    nav.params = new URLSearchParams('page=103')
    setEpisodes([makeRow()], 5120)
    render(<PlaylistsFeed />)

    expect(mockUseRecentRadioEpisodes).toHaveBeenLastCalledWith({ limit: 50, offset: 5100 })
    expect(screen.getByText('Showing 5,101–5,120 of 5,120 · Page 103 of 103')).toBeInTheDocument()
    expect(replace).not.toHaveBeenCalled()
  })

  it('sends a page past the end to the last page, claiming nothing on the way', () => {
    nav.params = new URLSearchParams('page=999')
    setEpisodes([], 120)
    render(<PlaylistsFeed />)

    expect(replace).toHaveBeenCalledWith('/radio/playlists?page=3', { scroll: false })
    expect(screen.queryByText('No playlists tracked yet.')).not.toBeInTheDocument()
  })

  it('shows no control when everything fits on one page', () => {
    setEpisodes([makeRow()], 50)
    render(<PlaylistsFeed />)
    expect(screen.queryByRole('navigation')).not.toBeInTheDocument()
  })

  it('renders the shared error state when the feed fails', () => {
    mockUseRecentRadioEpisodes.mockReturnValue({
      data: undefined,
      isLoading: false,
      error: new Error('boom'),
    })
    render(<PlaylistsFeed />)
    expect(screen.getByText("Couldn't load the latest playlists.")).toBeInTheDocument()
  })

  it('keeps the rows on screen when re-reading them fails, but not another page\'s', () => {
    const failed = {
      data: { episodes: [makeRow()], total: 120 },
      isLoading: false,
      error: new Error('boom'),
    }
    mockUseRecentRadioEpisodes.mockReturnValue(failed)
    const { rerender } = render(<PlaylistsFeed />)
    expect(screen.getByRole('link', { name: 'CAN' })).toBeInTheDocument()

    mockUseRecentRadioEpisodes.mockReturnValue({ ...failed, isPlaceholderData: true })
    rerender(<PlaylistsFeed />)
    expect(screen.getByText("Couldn't load the latest playlists.")).toBeInTheDocument()
  })
})
