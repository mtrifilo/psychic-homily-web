import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { screen, fireEvent, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'
import { installImmediateResizeObserver } from '@/test/mocks/resizeObserver'
import type { ArtistGraph } from '../types'

// Default fixture — Gatecreeper with three related artists. Tests override
// via `mockUseArtistGraph.mockReturnValue(...)` per case.
const mockGraphData: ArtistGraph = {
  center: {
    id: 1,
    name: 'Gatecreeper',
    slug: 'gatecreeper',
    city: 'Phoenix',
    state: 'AZ',
    upcoming_show_count: 3,
  },
  nodes: [
    { id: 2, name: 'Frozen Soul', slug: 'frozen-soul', city: 'Fort Worth', state: 'TX', upcoming_show_count: 1 },
    { id: 3, name: 'Undeath', slug: 'undeath', city: 'Rochester', state: 'NY', upcoming_show_count: 2 },
    { id: 4, name: 'Creeping Death', slug: 'creeping-death', city: 'Dallas', state: 'TX', upcoming_show_count: 0 },
  ],
  links: [
    { source_id: 1, target_id: 2, type: 'similar', score: 0.85, votes_up: 8, votes_down: 2 },
    { source_id: 1, target_id: 3, type: 'similar', score: 0.68, votes_up: 5, votes_down: 1 },
    { source_id: 1, target_id: 4, type: 'shared_bills', score: 0.6, votes_up: 0, votes_down: 0, detail: { shared_count: 4, last_shared: '2026-03-01' } },
  ],
  user_votes: { '1-2-similar': 'up' },
}

type MockUseArtistGraphValue = {
  data: ArtistGraph | undefined
  isLoading: boolean
  error: Error | null
}
const mockUseArtistGraph = vi.fn<(_opts?: unknown) => MockUseArtistGraphValue>(
  () => ({
    data: mockGraphData,
    isLoading: false,
    error: null,
  })
)

vi.mock('../hooks/useArtistGraph', () => ({
  useArtistGraph: (opts: unknown) => mockUseArtistGraph(opts),
  // PSY-1259: the imperative expand fetcher. Returns a stable no-op fetcher — these tests
  // exercise the dialog/filter/festival flows, not expand-on-demand (covered by the
  // mergeEgoGraphs unit tests + browser verification).
  useFetchArtistGraph: () => vi.fn(),
  useArtistRelationshipVote: vi.fn(() => ({ mutate: vi.fn(), isPending: false })),
  useCreateArtistRelationship: vi.fn(() => ({ mutate: vi.fn(), isPending: false })),
}))

// The suggest form's search; these tests type into it but never pick a result.
vi.mock('../hooks/useArtistSearch', () => ({
  useArtistSearch: () => ({ data: undefined }),
}))

type MockUseIsAuthenticatedValue = {
  user: { id: number; is_admin: boolean } | null
  isAuthenticated: boolean
}
const mockUseIsAuthenticated = vi.fn<() => MockUseIsAuthenticatedValue>(() => ({
  user: { id: 1, is_admin: false },
  isAuthenticated: true,
}))

vi.mock('@/features/auth', () => ({
  useIsAuthenticated: () => mockUseIsAuthenticated(),
}))

// `RecenteringGraph` (rendered inside the Dialog) calls usePathname +
// useSearchParams; vitest throws "No <hook> export is defined" without them.
vi.mock('next/navigation', () => ({
  useRouter: vi.fn(() => ({ push: vi.fn() })),
  usePathname: vi.fn(() => '/artists/gatecreeper'),
  useSearchParams: vi.fn(() => new URLSearchParams()),
}))

// Mock the canvas-based ArtistGraph viz.
vi.mock('./ArtistGraph', () => ({
  ArtistGraphVisualization: () => <div data-testid="artist-graph">Graph Visualization</div>,
}))

import { ArtistSimilarSidebar, ArtistGraphDialog } from './RelatedArtists'
import { REPLAY_ATTR } from '@/lib/hydration/clickReplay'
// The REAL constant (not a literal) — a rename that missed one side would
// otherwise still pass.
import { SIMILAR_ARTISTS_ANCHOR } from './ArtistConnectionsSection'
import { ENTITY_LINK_CLASS } from '@/components/shared/entityLink'

// ResizeObserver mock — the Dialog measures its content via ResizeObserver.
// Shared immediate shim (PSY-1305).

describe('ArtistSimilarSidebar', () => {
  let ro: ReturnType<typeof installImmediateResizeObserver>

  beforeEach(() => {
    mockUseArtistGraph.mockReturnValue({ data: mockGraphData, isLoading: false, error: null })
    mockUseIsAuthenticated.mockReturnValue({
      user: { id: 1, is_admin: false },
      isAuthenticated: true,
    })
    ro = installImmediateResizeObserver()
  })

  afterEach(() => {
    ro.restore()
  })

  it('returns null while loading', () => {
    mockUseArtistGraph.mockReturnValue({ data: undefined, isLoading: true, error: null })
    const { container } = renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    expect(container.firstChild).toBeNull()
  })

  it('hides the section entirely for unauthenticated users when there are no relationships', () => {
    mockUseArtistGraph.mockReturnValue({
      data: { ...mockGraphData, nodes: [], links: [] },
      isLoading: false,
      error: null,
    })
    mockUseIsAuthenticated.mockReturnValue({ user: null, isAuthenticated: false })
    const { container } = renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    expect(container.firstChild).toBeNull()
  })

  it('carries the `#similar-artists` deep-link anchor id', () => {
    // The id is declared by ArtistConnectionsSection and stamped here; the
    // Connections canvas's aria-label points screen-reader users at this list
    // by name, so the anchor has to land somewhere.
    const { container } = renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    expect(
      container.querySelector(`#${SIMILAR_ARTISTS_ANCHOR}`)
    ).toBeInTheDocument()
  })

  it('renders the Similar artists section header', () => {
    renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    expect(screen.getByText('Similar artists')).toBeInTheDocument()
  })

  it('renders related artist names from the graph', () => {
    renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    expect(screen.getByText('Frozen Soul')).toBeInTheDocument()
    expect(screen.getByText('Undeath')).toBeInTheDocument()
    expect(screen.getByText('Creeping Death')).toBeInTheDocument()
  })

  // A discovery list: every name carries the accent tier from the shared
  // definition, so it reads as a link at rest rather than only on hover.
  it('gives each similar-artist name the accent entity-link treatment', () => {
    renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    const link = screen.getByText('Frozen Soul').closest('a')
    expect(link).not.toBeNull()
    for (const token of ENTITY_LINK_CLASS.accent.split(' ')) {
      expect(link!.className.split(' ')).toContain(token)
    }
    // The inline badge group beside the name is the `sm`-and-up form; below
    // `sm` the reason renders on its own line (covered below).
    expect(link!.nextElementSibling?.className).toContain('hidden sm:flex')
    // The name is an accent link and its underline carries the row's hover,
    // so the row takes no muted fill, at rest or on hover.
    expect(link!.parentElement?.className).not.toMatch(/(^|\s)(hover:)?bg-muted/)
  })

  describe('narrow reason line', () => {
    const reasonLineFor = (name: string) => {
      const row = screen.getByText(name).closest('a')!.parentElement!
      return within(row).getByTestId('similar-artist-reason')
    }

    it('renders the badges and score text of each row on a line of its own below sm', () => {
      renderWithProviders(
        <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
      )
      const similarLine = reasonLineFor('Frozen Soul')
      expect(within(similarLine).getByText('Similar')).toBeInTheDocument()
      expect(within(similarLine).getByText('85% similar')).toBeInTheDocument()

      const billsLine = reasonLineFor('Creeping Death')
      expect(within(billsLine).getByText('Shared Bills')).toBeInTheDocument()
      expect(within(billsLine).getByText('4 shared shows')).toBeInTheDocument()

      // Its own wrapped line: full width under the name, gone at sm and up,
      // where the inline badges take over (the inline score from md).
      expect(similarLine.className).toContain('basis-full')
      expect(similarLine.className).toContain('sm:hidden')
      const row = similarLine.parentElement!
      expect(row.className).toContain('flex-wrap')
      expect(row.className).toContain('sm:flex-nowrap')
    })

    it('lists every badge before the joined score text, wrapping as one run', () => {
      mockUseArtistGraph.mockReturnValue({
        data: {
          ...mockGraphData,
          nodes: [mockGraphData.nodes[0]],
          links: [
            { source_id: 1, target_id: 2, type: 'shared_bills', score: 0.8, votes_up: 0, votes_down: 0, detail: { shared_count: 2 } },
            { source_id: 1, target_id: 2, type: 'shared_label', score: 0.7, votes_up: 0, votes_down: 0 },
            { source_id: 1, target_id: 2, type: 'radio_cooccurrence', score: 0.5, votes_up: 0, votes_down: 0, detail: { co_occurrence_count: 3, station_count: 1 } },
          ],
        },
        isLoading: false,
        error: null,
      })
      renderWithProviders(
        <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
      )
      const line = reasonLineFor('Frozen Soul')
      expect(Array.from(line.children).map(el => el.textContent)).toEqual([
        'Shared Bills',
        'Shared Label',
        'Radio Co-occurrence',
        '2 shared shows · 3x on radio',
      ])
      expect(line.className).toContain('flex-wrap')
    })

    it('draws the chips as untinted outline badges and the score in the muted data face', () => {
      renderWithProviders(
        <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
      )
      const line = reasonLineFor('Creeping Death')
      const chip = within(line).getByText('Shared Bills')
      expect(chip.className).toContain('text-foreground')
      expect(chip.className).not.toMatch(/(^|\s)(dark:)?(bg|text|border)-blue-/)
      const score = within(line).getByText('4 shared shows')
      expect(score.className).toContain('font-data')
      expect(score.className).toContain('text-muted-foreground')
    })

    it('renders no reason line for a row with neither a known badge nor a score', () => {
      mockUseArtistGraph.mockReturnValue({
        data: {
          ...mockGraphData,
          nodes: [mockGraphData.nodes[0]],
          links: [
            { source_id: 1, target_id: 2, type: 'not_a_known_type', score: 0.5, votes_up: 0, votes_down: 0 },
          ],
        },
        isLoading: false,
        error: null,
      })
      renderWithProviders(
        <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
      )
      expect(screen.getByText('Frozen Soul')).toBeInTheDocument()
      expect(screen.queryByTestId('similar-artist-reason')).not.toBeInTheDocument()
    })
  })

  it('reopens an Escape-closed suggest form empty', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    await user.click(screen.getByRole('button', { name: 'Suggest similar' }))
    const search = screen.getByPlaceholderText('Search for a similar artist...')
    expect(search).toHaveFocus()
    await user.type(search, 'Fro{Escape}')
    expect(screen.queryByPlaceholderText('Search for a similar artist...')).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Suggest similar' }))
    expect(screen.getByPlaceholderText('Search for a similar artist...')).toHaveValue('')
  })

  // The list is in server HTML, so its vote buttons are clickable before
  // hydration; the replay marker is what keeps such a tap from being dropped.
  it('marks every vote button for click replay', () => {
    renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    const votes = [
      ...screen.getAllByTitle('Upvote similarity'),
      ...screen.getAllByTitle('Downvote similarity'),
    ]
    expect(votes.length).toBeGreaterThan(0)
    for (const vote of votes) expect(vote).toHaveAttribute(REPLAY_ATTR)
  })

  it('renders an [Explore graph] link when relationships exist', () => {
    renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    expect(screen.getByRole('button', { name: 'Explore graph' })).toBeInTheDocument()
  })

  it('omits the [Explore graph] link when there are no relationships', () => {
    mockUseArtistGraph.mockReturnValue({
      data: { ...mockGraphData, nodes: [], links: [] },
      isLoading: false,
      error: null,
    })
    renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    expect(screen.queryByRole('button', { name: 'Explore graph' })).not.toBeInTheDocument()
  })

  it('calls onOpenGraph when [Explore graph] is clicked', async () => {
    const user = userEvent.setup()
    const onOpenGraph = vi.fn()
    renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={onOpenGraph} />
    )
    await user.click(screen.getByRole('button', { name: 'Explore graph' }))
    expect(onOpenGraph).toHaveBeenCalledOnce()
  })

  it('shows a [Suggest similar] affordance for authenticated users', () => {
    renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    expect(screen.getByRole('button', { name: 'Suggest similar' })).toBeInTheDocument()
  })

  it('does not show [Suggest similar] for unauthenticated users', () => {
    mockUseIsAuthenticated.mockReturnValue({ user: null, isAuthenticated: false })
    renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    expect(screen.queryByRole('button', { name: 'Suggest similar' })).not.toBeInTheDocument()
  })

  // PSY-954: the sidebar fetches the backend default (no `types`), which now
  // returns STORED types only — festival_cobill is excluded, so the sidebar
  // can never surface a bogus "similar via 1 shared festival" entry.
  it('fetches the default graph with no types filter (stored types only)', () => {
    mockUseArtistGraph.mockClear()
    renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    const opts = mockUseArtistGraph.mock.calls[0]?.[0] as { types?: unknown } | undefined
    expect(opts?.types).toBeUndefined()
  })

  // PSY-1280: accessible DOI sort. Default = max-edge-score order; a Discovery mode re-orders the
  // list by the canvas's Degree-of-Interest ranking (motion-free DOM reflow), announced via aria-live.
  // mockGraphData scores: Frozen Soul similar 0.85, Undeath similar 0.68, Creeping Death shared_bills 0.6.
  // Document order of the unique artist-name nodes:
  const artistOrder = (): string[] => {
    const names = ['Frozen Soul', 'Undeath', 'Creeping Death']
    return names
      .map(n => ({ n, el: screen.getByText(n) }))
      .sort((a, b) =>
        a.el.compareDocumentPosition(b.el) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1,
      )
      .map(x => x.n)
  }

  it('defaults to the max-edge-score order with the sort control set to Most relevant', () => {
    renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    // Score order: 0.85 > 0.68 > 0.6.
    expect(artistOrder()).toEqual(['Frozen Soul', 'Undeath', 'Creeping Death'])
    expect((screen.getByLabelText('Sort') as HTMLSelectElement).value).toBe('relevant')
  })

  it('re-orders by DOI and announces it when a Discovery mode is chosen', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    await user.selectOptions(screen.getByLabelText('Sort'), 'niche')

    // DOI normalizes relevance PER edge type, so Creeping Death's shared_bills (the strongest of
    // its type → 1.0) beats Undeath's weaker similar tie (0.68/0.85 = 0.8); that per-type gap is
    // THEN min-max-normalized across the scored set (graphDoi.ts), widening 1.0-vs-0.8 to the full
    // relevance weight — so Creeping Death moves above Undeath despite a lower raw score (the whole
    // point of surfacing DOI). (Frozen Soul and Creeping Death tie on DOI here; the score tiebreak
    // keeps Frozen Soul top.)
    expect(artistOrder()).toEqual(['Frozen Soul', 'Creeping Death', 'Undeath'])
    // aria-live announcement of the re-rank.
    expect(
      screen.getByText('Similar artists sorted by discovery, niche-first.')
    ).toBeInTheDocument()
    // AC: the SAME artists are shown across modes — DOI only re-orders, never adds/removes.
    expect(screen.getByText('Frozen Soul')).toBeInTheDocument()
    expect(screen.getByText('Undeath')).toBeInTheDocument()
    expect(screen.getByText('Creeping Death')).toBeInTheDocument()
  })

  it('restores the default order when switched back to Most relevant', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    await user.selectOptions(screen.getByLabelText('Sort'), 'popular')
    expect(artistOrder()).toEqual(['Frozen Soul', 'Creeping Death', 'Undeath'])
    await user.selectOptions(screen.getByLabelText('Sort'), 'relevant')
    expect(artistOrder()).toEqual(['Frozen Soul', 'Undeath', 'Creeping Death'])
    expect(
      screen.getByText('Similar artists sorted by most relevant.')
    ).toBeInTheDocument()
  })

  describe('short list', () => {
    /** `count` neighbours, "Artist 1" the strongest tie, then down in order. */
    function graphOf(count: number): ArtistGraph {
      const ids = Array.from({ length: count }, (_, i) => i + 1)
      return {
        ...mockGraphData,
        nodes: ids.map(n => ({
          id: 100 + n, name: `Artist ${n}`, slug: `artist-${n}`, city: '', state: '', upcoming_show_count: 0,
        })),
        links: ids.map(n => ({
          source_id: 1, target_id: 100 + n, type: 'similar', score: 1 - n / 100, votes_up: 0, votes_down: 0,
        })),
        user_votes: {},
      }
    }
    const names = (from: number, to: number) =>
      Array.from({ length: to - from + 1 }, (_, i) => `Artist ${from + i}`)
    const links = () => screen.queryAllByRole('link', { name: /^Artist \d+$/ })
    const shown = () => links().map(link => link.textContent)
    /** The rows CSS drops below `sm`; jsdom applies no stylesheet. */
    const offPhone = () => links().filter(link => link.closest('.max-sm\\:hidden')).map(link => link.textContent)
    const control = (name: string) => screen.queryByRole('button', { name })

    function renderCount(count: number) {
      mockUseArtistGraph.mockReturnValue({ data: graphOf(count), isLoading: false, error: null })
      return renderWithProviders(<ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />)
    }

    it('holds ten rows, five of them on a phone, and names the whole count', () => {
      renderCount(24)
      expect(shown()).toEqual(names(1, 10))
      expect(offPhone()).toEqual(names(6, 10))
      expect(control('Show all 24 artists →')).toBeInTheDocument()
      expect(control('Show fewer')).toBeNull()
    })

    it('opens the rest in place and puts focus on the first new artist', async () => {
      const user = userEvent.setup()
      renderCount(24)
      await user.click(control('Show all 24 artists →')!)
      expect(shown()).toEqual(names(1, 24))
      expect(offPhone()).toEqual([])
      expect(screen.getByRole('link', { name: 'Artist 11' })).toHaveFocus()
    })

    it('puts focus on the sixth artist where only five were on screen', async () => {
      const user = userEvent.setup()
      const style = document.createElement('style')
      style.textContent = '.max-sm\\:hidden { display: none }'
      document.head.append(style)
      try {
        renderCount(24)
        await user.click(control('Show all 24 artists →')!)
        expect(screen.getByRole('link', { name: 'Artist 6' })).toHaveFocus()
      } finally {
        style.remove()
      }
    })

    it('closes with "Show fewer", keeping focus on the control and its place on the screen', async () => {
      const user = userEvent.setup()
      const scrollBy = vi.spyOn(window, 'scrollBy').mockImplementation(() => {})
      renderCount(24)
      await user.click(control('Show all 24 artists →')!)
      const box = control('Show fewer')!.parentElement!
      // Below 24 rows the control is at 600; with the rows gone it is at -100.
      vi.spyOn(box, 'getBoundingClientRect').mockImplementation(
        () => ({ top: shown().length === 24 ? 600 : -100 }) as DOMRect
      )
      await user.click(control('Show fewer')!)
      expect(shown()).toEqual(names(1, 10))
      expect(offPhone()).toEqual(names(6, 10))
      expect(control('Show all 24 artists →')).toHaveFocus()
      expect(scrollBy).toHaveBeenCalledWith({ top: -700, behavior: 'instant' })
      scrollBy.mockRestore()
    })

    it('has no control for five artists, and one only phones see for six to ten', () => {
      const { unmount } = renderCount(5)
      expect(shown()).toHaveLength(5)
      expect(screen.queryByRole('button', { name: /Show all/ })).toBeNull()
      unmount()

      renderCount(10)
      expect(control('Show all 10 artists →')!.closest('.sm\\:hidden')).not.toBeNull()
    })

    it('takes the short list from the top of the chosen order, and keeps an opened list open', async () => {
      const user = userEvent.setup()
      const graph = graphOf(24)
      // Artist 24 is tied to many others: last by score, first by popularity.
      graph.links.push(
        ...graph.nodes.slice(0, 12).map(node => ({
          source_id: 124, target_id: node.id, type: 'radio_cooccurrence', score: 0.5, votes_up: 0, votes_down: 0,
        }))
      )
      mockUseArtistGraph.mockReturnValue({ data: graph, isLoading: false, error: null })
      renderWithProviders(<ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />)

      expect(shown()).not.toContain('Artist 24')
      await user.selectOptions(screen.getByLabelText('Sort'), 'popular')
      expect(shown()).toHaveLength(10)
      const popularFirst = shown()[0]
      expect(popularFirst).not.toBe('Artist 1')

      await user.click(control('Show all 24 artists →')!)
      expect(shown()).toHaveLength(24)
      expect(shown()[0]).toBe(popularFirst)
      await user.selectOptions(screen.getByLabelText('Sort'), 'relevant')
      expect(shown()).toEqual(names(1, 24))
    })

    it('keeps a row the visitor voted on when the vote ranks it below the cut', async () => {
      const user = userEvent.setup()
      const { rerender } = renderCount(24)
      const row = screen.getByRole('link', { name: 'Artist 3' }).closest<HTMLElement>('div:has(button)')!
      await user.click(within(row).getAllByRole('button')[1])

      const voted = graphOf(24)
      voted.links[2].score = 0
      mockUseArtistGraph.mockReturnValue({ data: voted, isLoading: false, error: null })
      rerender(<ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />)
      expect(shown()).toEqual([...names(1, 2), ...names(4, 11), 'Artist 3'])
      expect(offPhone()).not.toContain('Artist 3')

      await user.click(control('Show all 24 artists →')!)
      expect(screen.getByRole('link', { name: 'Artist 12' })).toHaveFocus()
    })

    it('has no control once a vote leaves nothing past the cut', async () => {
      const user = userEvent.setup()
      const { rerender } = renderCount(11)
      const desktopControl = () => control('Show all 11 artists →')?.closest('.sm\\:hidden')
      expect(desktopControl()).toBeNull()

      const row = screen.getByRole('link', { name: 'Artist 3' }).closest<HTMLElement>('div:has(button)')!
      await user.click(within(row).getAllByRole('button')[1])
      const voted = graphOf(11)
      voted.links[2].score = 0
      mockUseArtistGraph.mockReturnValue({ data: voted, isLoading: false, error: null })
      rerender(<ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />)

      expect(shown()).toHaveLength(11)
      expect(desktopControl()).toBeInTheDocument()
    })

    it('goes back to the plain short list on "Show fewer" after votes', async () => {
      const user = userEvent.setup()
      renderCount(24)
      await user.click(control('Show all 24 artists →')!)
      const row = screen.getByRole('link', { name: 'Artist 20' }).closest<HTMLElement>('div:has(button)')!
      await user.click(within(row).getAllByRole('button')[0])
      await user.click(control('Show fewer')!)
      expect(shown()).toEqual(names(1, 10))
    })

    it('marks the control for click replay', () => {
      renderCount(24)
      expect(control('Show all 24 artists →')).toHaveAttribute(REPLAY_ATTR)
    })
  })

  it('hides the sort control when there is at most one related artist', () => {
    mockUseArtistGraph.mockReturnValue({
      data: {
        ...mockGraphData,
        nodes: [mockGraphData.nodes[0]],
        links: [mockGraphData.links[0]],
      },
      isLoading: false,
      error: null,
    })
    renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    expect(screen.queryByLabelText('Sort')).not.toBeInTheDocument()
  })

  // The star fixture above (every neighbor degree 1) CANNOT distinguish popular from niche: the
  // bias only moves DOI's importance term (in-subgraph degree), which degenerate-normalizes to a
  // constant when all degrees are equal — so both modes produce the same order, and a swapped/
  // broken SORT_MODE_BIAS would still pass. This fixture varies degree: "High Degree" (id 2) has
  // cross-edges to two other neighbors (degree 3); "Low Degree" (id 3) has only its center edge
  // (degree 1) with the SAME center-tie strength (0.8) → they differ ONLY in importance. The
  // cross-edges are radio (not center edges), so the sidebar's score-sort never sees them — only
  // DOI does, via the full merged graph. So popular (importance +) ranks High Degree up; niche
  // (importance −) ranks it down. They must FLIP — which is the whole point of the two modes.
  const hubGraphData: ArtistGraph = {
    center: { id: 1, name: 'Gatecreeper', slug: 'gatecreeper', upcoming_show_count: 0 },
    nodes: [
      { id: 2, name: 'High Degree', slug: 'high-degree', upcoming_show_count: 0 },
      { id: 3, name: 'Low Degree', slug: 'low-degree', upcoming_show_count: 0 },
      { id: 4, name: 'Cross One', slug: 'cross-one', upcoming_show_count: 0 },
      { id: 5, name: 'Cross Two', slug: 'cross-two', upcoming_show_count: 0 },
    ],
    links: [
      { source_id: 1, target_id: 2, type: 'similar', score: 0.8, votes_up: 0, votes_down: 0 },
      { source_id: 1, target_id: 3, type: 'similar', score: 0.8, votes_up: 0, votes_down: 0 },
      { source_id: 1, target_id: 4, type: 'similar', score: 0.5, votes_up: 0, votes_down: 0 },
      { source_id: 1, target_id: 5, type: 'similar', score: 0.5, votes_up: 0, votes_down: 0 },
      // Cross-edges give "High Degree" (id 2) its extra in-subgraph degree.
      { source_id: 2, target_id: 4, type: 'radio_cooccurrence', score: 0.5, votes_up: 0, votes_down: 0 },
      { source_id: 2, target_id: 5, type: 'radio_cooccurrence', score: 0.5, votes_up: 0, votes_down: 0 },
    ],
    user_votes: {},
  }

  it('flips popular-first vs niche-first by in-subgraph degree (proves the bias mapping)', async () => {
    const user = userEvent.setup()
    mockUseArtistGraph.mockReturnValue({ data: hubGraphData, isLoading: false, error: null })
    renderWithProviders(
      <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
    )
    const isBefore = (a: string, b: string) =>
      Boolean(
        screen.getByText(a).compareDocumentPosition(screen.getByText(b)) &
          Node.DOCUMENT_POSITION_FOLLOWING,
      )

    await user.selectOptions(screen.getByLabelText('Sort'), 'popular')
    expect(isBefore('High Degree', 'Low Degree')).toBe(true) // popular favors the high-degree hub

    await user.selectOptions(screen.getByLabelText('Sort'), 'niche')
    expect(isBefore('Low Degree', 'High Degree')).toBe(true) // niche favors the low-degree leaf
  })

  // The Suggest-similar panel's blur delay used to be an untracked
  // `setTimeout`, so it still fired ~150ms after unmount and called `setState`
  // into a torn-down React DOM. Under vitest that lands after jsdom teardown
  // and throws `ReferenceError: window is not defined`, failing the whole run.
  it('leaves no pending Suggest-similar blur timer behind on unmount', () => {
    vi.useFakeTimers()
    try {
      const { unmount } = renderWithProviders(
        <ArtistSimilarSidebar artistId={1} onOpenGraph={() => {}} />
      )
      fireEvent.click(screen.getByRole('button', { name: 'Suggest similar' }))
      // Baseline-delta rather than an absolute 0: react-query keeps its own
      // timers alive past unmount, which this test is not about.
      const baseline = vi.getTimerCount()
      fireEvent.blur(screen.getByPlaceholderText('Search for a similar artist...'))
      expect(vi.getTimerCount()).toBeGreaterThan(baseline)

      unmount()
      expect(vi.getTimerCount()).toBeLessThanOrEqual(baseline)
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('ArtistGraphDialog', () => {
  let ro: ReturnType<typeof installImmediateResizeObserver>

  beforeEach(() => {
    mockUseArtistGraph.mockReturnValue({ data: mockGraphData, isLoading: false, error: null })
    ro = installImmediateResizeObserver()
  })

  afterEach(() => {
    ro.restore()
  })

  it('renders nothing when open=false (Radix lazy mount)', () => {
    renderWithProviders(
      <ArtistGraphDialog
        artistId={1}
        artistSlug="gatecreeper"
        artistName="Gatecreeper"
        open={false}
        onOpenChange={() => {}}
      />
    )
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('renders the Dialog with the artist name in the title when open', () => {
    renderWithProviders(
      <ArtistGraphDialog
        artistId={1}
        artistSlug="gatecreeper"
        artistName="Gatecreeper"
        open={true}
        onOpenChange={() => {}}
      />
    )
    expect(
      screen.getByRole('dialog', { name: /Similar artists/ })
    ).toBeInTheDocument()
  })

  it('mounts the graph visualization inside the Dialog', () => {
    renderWithProviders(
      <ArtistGraphDialog
        artistId={1}
        artistSlug="gatecreeper"
        artistName="Gatecreeper"
        open={true}
        onOpenChange={() => {}}
      />
    )
    expect(screen.getByTestId('artist-graph')).toBeInTheDocument()
  })
})

// PSY-954: festival co-lineup is opt-in. The default graph fetch must NOT
// request festival_cobill; the festival toggle always renders and turning it
// on lazy-fetches with festival_cobill in `types`.
describe('ArtistGraphDialog — festival_cobill opt-in (PSY-954)', () => {
  let ro: ReturnType<typeof installImmediateResizeObserver>

  beforeEach(() => {
    mockUseArtistGraph.mockClear()
    mockUseArtistGraph.mockReturnValue({ data: mockGraphData, isLoading: false, error: null })
    ro = installImmediateResizeObserver()
  })

  afterEach(() => {
    ro.restore()
  })

  // Helper: pull the `types` arg out of the most recent useArtistGraph call
  // that came from the RecenteringGraph fetch (the one with a positive id).
  const lastFetchTypes = (): unknown => {
    const calls = mockUseArtistGraph.mock.calls
    const last = calls[calls.length - 1]?.[0] as { types?: unknown } | undefined
    return last?.types
  }

  it('fetches the default graph (no festival_cobill in types) on open', () => {
    renderWithProviders(
      <ArtistGraphDialog
        artistId={1}
        artistSlug="gatecreeper"
        artistName="Gatecreeper"
        open={true}
        onOpenChange={() => {}}
      />
    )
    // Default: festival toggle OFF → fetch types is undefined (stored types only).
    expect(lastFetchTypes()).toBeUndefined()
  })

  it('always renders the Festival co-lineup toggle even when absent from the payload', () => {
    // mockGraphData has only `similar` + `shared_bills` links — no festival.
    renderWithProviders(
      <ArtistGraphDialog
        artistId={1}
        artistSlug="gatecreeper"
        artistName="Gatecreeper"
        open={true}
        onOpenChange={() => {}}
      />
    )
    expect(
      screen.getByRole('button', { name: /Festival co-lineup/ })
    ).toBeInTheDocument()
  })

  it('does not show the Festival co-lineup toggle as active by default', () => {
    renderWithProviders(
      <ArtistGraphDialog
        artistId={1}
        artistSlug="gatecreeper"
        artistName="Gatecreeper"
        open={true}
        onOpenChange={() => {}}
      />
    )
    // Inactive toggles render at opacity-60 (PSY-1290 bumped from 40 for light-mode legibility);
    // active at opacity-100. Asserting the inactive value confirms the toggle is not active by default.
    const toggle = screen.getByRole('button', { name: /Festival co-lineup/ })
    expect(toggle.className).toContain('opacity-60')
    expect(toggle.className).not.toContain('opacity-100')
  })

  it('lazy-fetches with festival_cobill in types when the toggle is turned on', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <ArtistGraphDialog
        artistId={1}
        artistSlug="gatecreeper"
        artistName="Gatecreeper"
        open={true}
        onOpenChange={() => {}}
      />
    )
    await user.click(screen.getByRole('button', { name: /Festival co-lineup/ }))
    // After opt-in the fetch carries festival_cobill (alongside stored types so
    // the backend keeps returning stored relationships).
    const types = lastFetchTypes()
    expect(Array.isArray(types)).toBe(true)
    expect(types as string[]).toContain('festival_cobill')
  })
})
