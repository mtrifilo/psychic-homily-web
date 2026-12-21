import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { screen, fireEvent, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'
import { installImmediateResizeObserver } from '@/test/mocks/resizeObserver'
import type { ArtistGraph } from '../types'

// The suggest form against the API's real refusal of an artist pair that is
// already linked by hand: the request goes through the real create hook and
// apiRequest, and only fetch is replaced.

const graph: ArtistGraph = {
  center: { id: 1, name: 'Gatecreeper', slug: 'gatecreeper', city: 'Phoenix', state: 'AZ', upcoming_show_count: 0 },
  nodes: [{ id: 2, name: 'Frozen Soul', slug: 'frozen-soul', city: 'Fort Worth', state: 'TX', upcoming_show_count: 0 }],
  links: [{ source_id: 1, target_id: 2, type: 'similar', score: 0.5, votes_up: 1, votes_down: 0 }],
  user_votes: {},
}

vi.mock('../hooks/useArtistGraph', async importOriginal => {
  const actual = await importOriginal<typeof import('../hooks/useArtistGraph')>()
  return {
    ...actual,
    useArtistGraph: () => ({ data: graph, isLoading: false, error: null }),
    useFetchArtistGraph: () => vi.fn(),
  }
})

vi.mock('../hooks/useArtistSearch', () => ({
  useArtistSearch: () => ({
    data: { artists: [{ id: 3, name: 'Undeath', slug: 'undeath', city: 'Rochester', state: 'NY' }] },
  }),
}))

vi.mock('@/features/auth', () => ({
  useIsAuthenticated: () => ({ user: { id: 1, is_admin: false }, isAuthenticated: true }),
}))

vi.mock('next/navigation', () => ({
  useRouter: vi.fn(() => ({ push: vi.fn() })),
  usePathname: vi.fn(() => '/artists/gatecreeper'),
  useSearchParams: vi.fn(() => new URLSearchParams()),
}))

vi.mock('./ArtistGraph', () => ({
  ArtistGraphVisualization: () => <div data-testid="artist-graph" />,
}))

import { ArtistSimilarSidebar } from './RelatedArtists'

describe('Suggest similar artist: an already-linked pair', () => {
  let ro: ReturnType<typeof installImmediateResizeObserver>

  beforeEach(() => {
    ro = installImmediateResizeObserver()
  })

  afterEach(() => {
    ro.restore()
    vi.unstubAllGlobals()
  })

  it('shows the existing duplicate message for the API 409 answer', async () => {
    const fetchMock = vi.fn(async () =>
      new Response(
        JSON.stringify({
          title: 'Conflict',
          status: 409,
          detail: 'relationship already exists between artists 1 and 3 (type: similar)',
        }),
        { status: 409, headers: { 'Content-Type': 'application/problem+json' } }
      )
    )
    vi.stubGlobal('fetch', fetchMock)

    const user = userEvent.setup()
    renderWithProviders(
      <ArtistSimilarSidebar artistId={1} artistSlug="gatecreeper" onOpenGraph={() => {}} />
    )
    await user.click(screen.getByRole('button', { name: 'Suggest similar' }))
    await user.type(screen.getByPlaceholderText('Search for a similar artist...'), 'Und')
    fireEvent.mouseDown(screen.getByRole('button', { name: /Undeath/ }))

    await waitFor(() =>
      expect(screen.getByText('This artist pair already has a similarity relationship.')).toBeInTheDocument()
    )
    expect(fetchMock).toHaveBeenCalledOnce()
  })
})
