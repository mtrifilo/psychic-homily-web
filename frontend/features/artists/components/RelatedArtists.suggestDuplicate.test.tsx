import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { screen, fireEvent, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'
import { installImmediateResizeObserver } from '@/test/mocks/resizeObserver'
import type { ArtistGraph } from '../types'

// The suggest form against the API's real answers, a new link and the refusal
// of a pair that is already linked by hand: the request goes through the real create hook and
// apiRequest, and only fetch is replaced.

const graph = vi.hoisted(() => ({ current: null as ArtistGraph | null }))

const oneNeighbour: ArtistGraph = {
  center: { id: 1, name: 'Gatecreeper', slug: 'gatecreeper', city: 'Phoenix', state: 'AZ', upcoming_show_count: 0 },
  nodes: [{ id: 2, name: 'Frozen Soul', slug: 'frozen-soul', city: 'Fort Worth', state: 'TX', upcoming_show_count: 0 }],
  links: [{ source_id: 1, target_id: 2, type: 'similar', score: 0.5, votes_up: 1, votes_down: 0 }],
  user_votes: {},
}

vi.mock('../hooks/useArtistGraph', async importOriginal => {
  const actual = await importOriginal<typeof import('../hooks/useArtistGraph')>()
  return {
    ...actual,
    useArtistGraph: () => ({ data: graph.current, isLoading: false, error: null }),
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

describe('Suggest similar artist', () => {
  let ro: ReturnType<typeof installImmediateResizeObserver>

  beforeEach(() => {
    ro = installImmediateResizeObserver()
    graph.current = oneNeighbour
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
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    await user.click(screen.getByRole('button', { name: 'Suggest similar' }))
    await user.type(screen.getByPlaceholderText('Search for a similar artist...'), 'Und')
    fireEvent.mouseDown(screen.getByRole('button', { name: /Undeath/ }))

    await waitFor(() =>
      expect(screen.getByText('This artist pair already has a similarity relationship.')).toBeInTheDocument()
    )
    expect(fetchMock).toHaveBeenCalledOnce()
  })
  it('opens the list after a suggestion, so a low-ranked new artist is on screen', async () => {
    const nodes = Array.from({ length: 12 }, (_, i) => ({
      ...oneNeighbour.nodes[0], id: 10 + i, name: `Neighbour ${i + 1}`, slug: `neighbour-${i + 1}`,
    }))
    graph.current = {
      ...oneNeighbour,
      nodes,
      links: nodes.map((node, i) => ({ ...oneNeighbour.links[0], target_id: node.id, score: 0.9 - i * 0.05 })),
    }
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ success: true })))

    // The control under the list sits 300px lower once the list is open.
    const scrollBy = vi.fn()
    vi.stubGlobal('scrollBy', scrollBy)
    const rect = vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(
      () => new DOMRect(0, screen.queryByRole('button', { name: 'Show fewer' }) ? 800 : 500, 300, 40)
    )

    const user = userEvent.setup()
    renderWithProviders(<ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />)
    expect(screen.queryByRole('link', { name: 'Neighbour 12' })).toBeNull()

    await user.click(screen.getByRole('button', { name: 'Suggest similar' }))
    await user.type(screen.getByPlaceholderText('Search for a similar artist...'), 'Und')
    fireEvent.mouseDown(screen.getByRole('button', { name: /Undeath/ }))

    expect(await screen.findByRole('link', { name: 'Neighbour 12' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Show fewer' })).toBeInTheDocument()
    expect(scrollBy).toHaveBeenCalledWith({ top: 300, behavior: 'instant' })
    rect.mockRestore()
  })
})
