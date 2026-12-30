import { describe, it, expect, vi, beforeEach } from 'vitest'
import { screen, within, fireEvent } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'
import type { ReleaseListItem } from '../types'

// next/navigation: URL params drive every filter in this component.
const mockPush = vi.fn()
const mockReplace = vi.fn()
const mockGet = vi.fn()
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: mockPush, replace: mockReplace }),
  useSearchParams: () => ({ get: mockGet }),
}))

const mockUseReleases = vi.fn()
vi.mock('../hooks/useReleases', () => ({
  useReleases: (opts: unknown) => mockUseReleases(opts),
}))

const mockUseReleaseSaveCountBatch = vi.fn()
vi.mock('../hooks/useSavedReleases', () => ({
  useReleaseSaveCountBatch: (ids: number[], isAuthenticated: boolean) =>
    mockUseReleaseSaveCountBatch(ids, isAuthenticated),
}))

vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({ isAuthenticated: true }),
}))

const mockUseLabels = vi.fn()
vi.mock('@/features/labels/hooks/useLabels', () => ({
  useLabels: () => mockUseLabels(),
}))

const mockUseDensity = vi.fn()
vi.mock('@/lib/hooks/common/useDensity', () => ({
  useDensity: (key: string) => mockUseDensity(key),
}))

// ReleaseCard is exercised by its own sibling test; stub it to a title marker.
vi.mock('./ReleaseCard', () => ({
  ReleaseCard: ({ release }: { release: ReleaseListItem }) => (
    <div data-testid="release-card">{release.title}</div>
  ),
}))

// The barrel is stubbed to keep unrelated shared components out of this suite,
// but the pager is the thing under test here, so the real one is spliced back
// in from its own module.
vi.mock('@/components/shared', async () => {
  const { Pagination } = await vi.importActual<
    typeof import('@/components/shared/Pagination')
  >('@/components/shared/Pagination')
  return {
    Pagination,
    LoadingSpinner: () => <div data-testid="loading-spinner">Loading...</div>,
    DensityToggle: ({ density }: { density: string }) => (
      <div data-testid="density-toggle">{density}</div>
    ),
  }
})

// Forward the `layout` prop into `data-layout` so tests can assert the
// desktop panel renders as the top bar (PSY-1002) without re-testing the
// real panel internals (covered by TagFacetPanel's own suite).
vi.mock('@/features/tags', () => ({
  TagFacetPanel: ({
    layout,
    onToggle,
  }: {
    layout?: string
    onToggle: (nextSlugs: string[]) => void
  }) => (
    <div data-testid="tag-facet-panel" data-layout={layout ?? 'rail'}>
      <button onClick={() => onToggle(['punk', 'emo'])}>pick two tags</button>
      <button onClick={() => onToggle([])}>pick no tags</button>
    </div>
  ),
  TagFacetSheet: () => <div data-testid="tag-facet-sheet" />,
  parseTagsParam: (s: string | null) => (s ? s.split(',').filter(Boolean) : []),
  buildTagsParam: (slugs: string[]) => slugs.join(','),
}))

import { ReleaseList } from './ReleaseList'

function makeRelease(
  overrides: Partial<ReleaseListItem> = {}
): ReleaseListItem {
  return {
    id: 1,
    title: 'In Rainbows',
    slug: 'in-rainbows',
    release_type: 'lp',
    release_year: 2007,
    cover_art_url: null,
    artist_count: 1,
    artists: [{ id: 1, name: 'Radiohead', slug: 'radiohead' }],
    label_name: 'XL Recordings',
    label_slug: 'xl-recordings',
    ...overrides,
  }
}

describe('ReleaseList', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockGet.mockReturnValue(null)
    mockUseDensity.mockReturnValue({
      density: 'comfortable',
      setDensity: vi.fn(),
    })
    mockUseLabels.mockReturnValue({ data: { labels: [] } })
    mockUseReleases.mockReturnValue({
      data: { releases: [], total: 0, limit: 50, offset: 0 },
      isLoading: false,
      isFetching: false,
      error: null,
      refetch: vi.fn(),
    })
    mockUseReleaseSaveCountBatch.mockReturnValue({
      data: {},
      isLoading: false,
    })
  })

  it('shows the loading spinner on initial load', () => {
    mockUseReleases.mockReturnValue({
      data: undefined,
      isLoading: true,
      isFetching: true,
      error: null,
      refetch: vi.fn(),
    })
    renderWithProviders(<ReleaseList />)
    expect(screen.getByTestId('loading-spinner')).toBeInTheDocument()
  })

  it('renders the density toggle with the current density', () => {
    renderWithProviders(<ReleaseList />)
    expect(screen.getByTestId('density-toggle')).toHaveTextContent(
      'comfortable'
    )
  })

  it('renders the desktop tag filter as a top bar (PSY-1002)', () => {
    renderWithProviders(<ReleaseList />)
    // The desktop TagFacetPanel adopts the horizontal bar layout above a
    // full-width list — no left rail. The mobile Sheet is unaffected.
    expect(screen.getByTestId('tag-facet-panel')).toHaveAttribute(
      'data-layout',
      'bar'
    )
  })

  it('writes picked tags into the URL, keeping other filters and dropping the page', () => {
    const params: Record<string, string> = {
      type: 'lp',
      tags: 'punk',
      tag_match: 'any',
      page: '3',
    }
    mockGet.mockImplementation((key: string) => params[key] ?? null)
    renderWithProviders(<ReleaseList />)

    fireEvent.click(screen.getByRole('button', { name: 'pick two tags' }))
    expect(mockPush).toHaveBeenLastCalledWith(
      '/releases?type=lp&tags=punk%2Cemo&tag_match=any',
      { scroll: false }
    )

    fireEvent.click(screen.getByRole('button', { name: 'pick no tags' }))
    expect(mockPush).toHaveBeenLastCalledWith(
      '/releases?type=lp&tag_match=any',
      { scroll: false }
    )
  })

  it('renders the unfiltered empty state', () => {
    renderWithProviders(<ReleaseList />)
    expect(
      screen.getByText('No releases available at this time.')
    ).toBeInTheDocument()
  })

  it('renders the filtered empty state when a type filter is set', () => {
    mockGet.mockImplementation((key: string) => (key === 'type' ? 'lp' : null))
    renderWithProviders(<ReleaseList />)
    expect(
      screen.getByText('No releases found matching your filters.')
    ).toBeInTheDocument()
    expect(screen.getByText('View all releases')).toBeInTheDocument()
  })

  it('renders release cards when data is available', () => {
    mockUseReleases.mockReturnValue({
      data: {
        releases: [
          makeRelease({ id: 1, title: 'In Rainbows' }),
          makeRelease({ id: 2, title: 'Kid A', slug: 'kid-a' }),
        ],
        total: 2,
        limit: 50,
        offset: 0,
      },
      isLoading: false,
      isFetching: false,
      error: null,
      refetch: vi.fn(),
    })
    renderWithProviders(<ReleaseList />)
    expect(screen.getByText('In Rainbows')).toBeInTheDocument()
    expect(screen.getByText('Kid A')).toBeInTheDocument()
    expect(mockUseReleaseSaveCountBatch).toHaveBeenCalledWith([1, 2], true)
  })

  it('renders the result count with correct pluralization', () => {
    mockUseReleases.mockReturnValue({
      data: {
        releases: [makeRelease()],
        total: 1,
        limit: 50,
        offset: 0,
      },
      isLoading: false,
      isFetching: false,
      error: null,
      refetch: vi.fn(),
    })
    renderWithProviders(<ReleaseList />)
    expect(screen.getByTestId('release-count')).toHaveTextContent('1 release')
  })

  it('shows the error state with a retry button', () => {
    mockUseReleases.mockReturnValue({
      data: undefined,
      isLoading: false,
      isFetching: false,
      error: new Error('Network error'),
      refetch: vi.fn(),
    })
    renderWithProviders(<ReleaseList />)
    expect(
      screen.getByText('Failed to load releases. Please try again later.')
    ).toBeInTheDocument()
    expect(screen.getByText('Retry')).toBeInTheDocument()
  })

  it('calls refetch when the retry button is clicked', async () => {
    const user = userEvent.setup()
    const refetch = vi.fn()
    mockUseReleases.mockReturnValue({
      data: undefined,
      isLoading: false,
      isFetching: false,
      error: new Error('Network error'),
      refetch,
    })
    renderWithProviders(<ReleaseList />)
    await user.click(screen.getByText('Retry'))
    expect(refetch).toHaveBeenCalledOnce()
  })

  describe('label filter', () => {
    const LABELS = Array.from({ length: 13 }, (_, i) => ({
      id: i + 1,
      name: `Label ${String(i + 1).padStart(2, '0')}`,
    }))
    const trigger = () =>
      screen.getByRole('button', { name: /^Filter by label:/ })
    const queryTrigger = () =>
      screen.queryByRole('button', { name: /^Filter by label:/ })
    const setUrl = (params: Record<string, string>) =>
      mockGet.mockImplementation((key: string) => params[key] ?? null)

    beforeEach(() => {
      mockUseLabels.mockReturnValue({ data: { labels: LABELS } })
    })

    it('lists "All labels" first, then the labels in the order given', async () => {
      const user = userEvent.setup()
      renderWithProviders(<ReleaseList />)
      expect(trigger()).toHaveTextContent('All labels')

      await user.click(trigger())
      expect(
        // Scoped: the native sort select holds options too.
        within(screen.getByRole('listbox', { name: 'Filter by label' }))
          .getAllByRole('option')
          .map(option => option.textContent)
      ).toEqual(['All labels', ...LABELS.map(label => label.name)])
      expect(screen.getByRole('option', { name: 'All labels' })).toHaveAttribute(
        'aria-current',
        'true'
      )
    })

    it('writes a searched label into the URL, keeping other filters and dropping the page', async () => {
      const user = userEvent.setup()
      setUrl({ type: 'lp', sort: 'oldest', tags: 'punk', page: '3' })
      mockReleasesTotal(200)
      renderWithProviders(<ReleaseList />)

      await user.click(trigger())
      await user.type(screen.getByPlaceholderText('Search labels...'), '12')
      await user.click(screen.getByRole('option', { name: 'Label 12' }))

      expect(mockPush).toHaveBeenCalledOnce()
      expect(mockPush).toHaveBeenCalledWith(
        '/releases?type=lp&sort=oldest&label_id=12&tags=punk',
        { scroll: false }
      )
    })

    it('shows the label in the URL and clears it with "All labels"', async () => {
      const user = userEvent.setup()
      setUrl({ type: 'lp', label_id: '2' })
      renderWithProviders(<ReleaseList />)
      expect(trigger()).toHaveAccessibleName('Filter by label: Label 02')

      await user.click(trigger())
      await user.click(screen.getByRole('option', { name: 'All labels' }))
      expect(mockPush).toHaveBeenCalledWith('/releases?type=lp', {
        scroll: false,
      })
    })

    it.each([
      ['a list without it', LABELS],
      ['an empty list', []],
    ])('keeps a label from the URL as the current choice with %s', async (_, labels) => {
      const user = userEvent.setup()
      mockUseLabels.mockReturnValue({ data: { labels } })
      setUrl({ label_id: '999' })
      renderWithProviders(<ReleaseList />)
      expect(trigger()).toHaveTextContent('999')

      await user.click(trigger())
      expect(screen.getByRole('option', { name: '999' })).toHaveAttribute(
        'aria-current',
        'true'
      )
    })

    it('shows no choice for an id that filters nothing', () => {
      setUrl({ label_id: 'abc' })
      renderWithProviders(<ReleaseList />)
      expect(trigger()).toHaveTextContent('All labels')
    })

    it('is absent when there are no labels', () => {
      mockUseLabels.mockReturnValue({ data: { labels: [] } })
      renderWithProviders(<ReleaseList />)
      expect(queryTrigger()).not.toBeInTheDocument()
    })

    it('is absent until the labels have loaded', () => {
      mockUseLabels.mockReturnValue({ data: undefined })
      setUrl({ label_id: '2' })
      renderWithProviders(<ReleaseList />)
      expect(queryTrigger()).not.toBeInTheDocument()
    })
  })

  it('passes URL filters through to useReleases', () => {
    mockGet.mockImplementation((key: string) => {
      const params: Record<string, string> = {
        type: 'ep',
        year: '2020',
        search: 'rainbows',
        sort: 'oldest',
        label_id: '3',
      }
      return params[key] ?? null
    })
    renderWithProviders(<ReleaseList />)
    expect(mockUseReleases).toHaveBeenCalledWith(
      expect.objectContaining({
        releaseType: 'ep',
        year: 2020,
        search: 'rainbows',
        sort: 'oldest',
        labelId: 3,
      })
    )
  })

  it('parses tags from the URL and passes them with AND semantics by default', () => {
    mockGet.mockImplementation((key: string) =>
      key === 'tags' ? 'post-punk,shoegaze' : null
    )
    renderWithProviders(<ReleaseList />)
    expect(mockUseReleases).toHaveBeenCalledWith(
      expect.objectContaining({
        tags: ['post-punk', 'shoegaze'],
        tagMatch: 'all',
      })
    )
  })

  it('honors tag_match=any from the URL', () => {
    mockGet.mockImplementation((key: string) => {
      if (key === 'tags') return 'post-punk'
      if (key === 'tag_match') return 'any'
      return null
    })
    renderWithProviders(<ReleaseList />)
    expect(mockUseReleases).toHaveBeenCalledWith(
      expect.objectContaining({ tagMatch: 'any' })
    )
  })

  it('computes the page offset from the page URL param', () => {
    mockGet.mockImplementation((key: string) => (key === 'page' ? '3' : null))
    renderWithProviders(<ReleaseList />)
    // Page 3 with PAGE_SIZE 50 → offset 100.
    expect(mockUseReleases).toHaveBeenCalledWith(
      expect.objectContaining({ offset: 100, limit: 50 })
    )
  })

  /** One page of rows out of `total`, which is what drives the page count. */
  function mockReleasesTotal(total: number) {
    mockUseReleases.mockReturnValue({
      data: {
        releases: [makeRelease()],
        total,
        limit: 50,
        offset: 0,
      },
      isLoading: false,
      isFetching: false,
      error: null,
      refetch: vi.fn(),
    })
  }

  it('renders pagination controls when there is more than one page', () => {
    mockReleasesTotal(120)
    renderWithProviders(<ReleaseList />)
    const desktop = within(screen.getByTestId('pagination-desktop'))
    expect(desktop.getByText('Page 1 of 3')).toBeInTheDocument()
    expect(desktop.getByRole('link', { name: /Next/ })).toBeInTheDocument()
  })

  it('renders every page as a crawlable link rather than a button', () => {
    mockReleasesTotal(120)
    renderWithProviders(<ReleaseList />)
    const desktop = within(screen.getByTestId('pagination-desktop'))
    // Page one drops `?page=` so the head of the list has one canonical URL.
    expect(desktop.getByRole('link', { name: 'Page 1' })).toHaveAttribute(
      'href',
      '/releases'
    )
    expect(desktop.getByRole('link', { name: 'Page 2' })).toHaveAttribute(
      'href',
      '/releases?page=2'
    )
  })

  it('carries the active filters into the page links', () => {
    mockGet.mockImplementation((key: string) => {
      if (key === 'type') return 'lp'
      if (key === 'search') return 'rainbows'
      if (key === 'sort') return 'oldest'
      if (key === 'tags') return 'post-punk'
      return null
    })
    mockReleasesTotal(120)
    renderWithProviders(<ReleaseList />)
    const desktop = within(screen.getByTestId('pagination-desktop'))
    expect(desktop.getByRole('link', { name: 'Page 3' })).toHaveAttribute(
      'href',
      '/releases?type=lp&search=rainbows&sort=oldest&page=3&tags=post-punk'
    )
  })

  it('does not render pagination for a single page of results', () => {
    mockReleasesTotal(10)
    renderWithProviders(<ReleaseList />)
    expect(screen.queryByTestId('pagination')).not.toBeInTheDocument()
  })

  it('snaps a stale deep-page URL back onto the last real page (PSY-1768)', () => {
    // The pager clamps for DISPLAY, so without this the strip reads "Page 3 of
    // 3" while the URL still claims `?page=999`, and the URL is what gets
    // shared, bookmarked, and reloaded.
    mockGet.mockImplementation((key: string) => (key === 'page' ? '999' : null))
    mockReleasesTotal(120)
    renderWithProviders(<ReleaseList />)

    // `replace`, not `push`: Back must not walk the reader into the page that
    // was just rejected.
    expect(mockReplace).toHaveBeenCalledWith('/releases?page=3', {
      scroll: false,
    })
    expect(mockPush).not.toHaveBeenCalled()
  })

  it('carries the active filters through the snap-back', () => {
    mockGet.mockImplementation((key: string) => {
      if (key === 'page') return '999'
      if (key === 'type') return 'lp'
      return null
    })
    mockReleasesTotal(120)
    renderWithProviders(<ReleaseList />)

    expect(mockReplace).toHaveBeenCalledWith('/releases?type=lp&page=3', {
      scroll: false,
    })
  })

  it('holds the spinner rather than claiming no releases match while snapping back', () => {
    // The offset is past the end, so the API legitimately returns nothing,
    // but "No releases found matching your filters" answers a question the
    // reader never asked.
    mockGet.mockImplementation((key: string) => (key === 'page' ? '999' : null))
    mockUseReleases.mockReturnValue({
      data: { releases: [], total: 120, limit: 50, offset: 49_900 },
      isLoading: false,
      isFetching: false,
      error: null,
      refetch: vi.fn(),
    })
    renderWithProviders(<ReleaseList />)

    expect(screen.getByTestId('loading-spinner')).toBeInTheDocument()
    expect(
      screen.queryByText('No releases available at this time.')
    ).not.toBeInTheDocument()
  })

  it('stays silent through the snap-back, which is not a page change the reader made', () => {
    // The pager already clamps 999 onto 3 for display, so the correction moves
    // the URL without moving the pager's position, leaving nothing for the region
    // to announce. A spurious "Page 3 of 3" here would be the pager speaking
    // about a navigation nobody performed.
    mockGet.mockImplementation((key: string) => (key === 'page' ? '999' : null))
    mockReleasesTotal(120)
    renderWithProviders(<ReleaseList />)

    const pagerRegion = screen
      .getByTestId('pagination')
      .querySelector('[role="status"]')
    expect(pagerRegion).toBeEmptyDOMElement()
  })

  it('collapses a non-numeric page param to page one instead of querying offset NaN', () => {
    // NaN defeats every comparison it touches: it slips past the out-of-range
    // check silently AND reaches the API as `offset=NaN`.
    mockGet.mockImplementation((key: string) => (key === 'page' ? 'abc' : null))
    mockReleasesTotal(120)
    renderWithProviders(<ReleaseList />)

    expect(mockUseReleases).toHaveBeenCalledWith(
      expect.objectContaining({ offset: 0 })
    )
    expect(mockReplace).not.toHaveBeenCalled()
  })

  it('leaves an in-range page alone, including while the first count is loading', () => {
    // `total` is 0 until the first response lands; treating that as
    // out-of-range would bounce every deep link back to page 1 on cold load.
    mockGet.mockImplementation((key: string) => (key === 'page' ? '2' : null))
    mockUseReleases.mockReturnValue({
      data: undefined,
      isLoading: true,
      isFetching: true,
      error: null,
      refetch: vi.fn(),
    })
    renderWithProviders(<ReleaseList />)

    expect(mockReplace).not.toHaveBeenCalled()
  })

  // The search debounce was cleared before each restart but never on unmount,
  // so the last keystroke's timer still fired ~300ms after the list was gone
  // and pushed a `setState` into a torn-down React DOM. Under vitest that lands
  // after jsdom teardown and throws `ReferenceError: window is not defined`,
  // failing the whole run with every test passing.
  it('leaves no pending search debounce behind on unmount', () => {
    vi.useFakeTimers()
    try {
      const { unmount } = renderWithProviders(<ReleaseList />)
      fireEvent.change(
        screen.getByPlaceholderText('Search by title or artist...'),
        { target: { value: 'rainbows' } }
      )
      expect(vi.getTimerCount()).toBeGreaterThan(0)

      unmount()
      expect(vi.getTimerCount()).toBe(0)
    } finally {
      vi.useRealTimers()
    }
  })

  // Back/Forward, a link, or a cleared filter moves `?search=` without the
  // box being typed in; the box must follow the URL each time.
  it('keeps the search box in step with the search URL param', () => {
    const { rerender } = renderWithProviders(<ReleaseList />)
    const searchBox = screen.getByPlaceholderText(
      'Search by title or artist...'
    ) as HTMLInputElement
    expect(searchBox.value).toBe('')

    mockGet.mockImplementation((key: string) =>
      key === 'search' ? 'rainbows' : null
    )
    rerender(<ReleaseList />)
    expect(searchBox.value).toBe('rainbows')

    mockGet.mockImplementation(() => null)
    rerender(<ReleaseList />)
    expect(searchBox.value).toBe('')
  })

  it('keeps a typed draft while the search URL param is unchanged', () => {
    // Fake timers so the typed draft's search debounce never outlives the test.
    vi.useFakeTimers()
    try {
      const { rerender, unmount } = renderWithProviders(<ReleaseList />)
      const searchBox = screen.getByPlaceholderText(
        'Search by title or artist...'
      ) as HTMLInputElement
      fireEvent.change(searchBox, { target: { value: 'rain' } })

      rerender(<ReleaseList />)
      expect(searchBox.value).toBe('rain')
      unmount()
    } finally {
      vi.useRealTimers()
    }
  })
})

/**
 * A server-seeded first screen arrives stale, so the hook revalidates it on the
 * first client commit. Rows that answer the current query stay at full
 * opacity while that happens, and stay on screen if it fails.
 */
describe('ReleaseList over rows that answer the current query', () => {
  const rows = {
    releases: [makeRelease()],
    total: 1,
    limit: 50,
    offset: 0,
  }

  beforeEach(() => {
    vi.clearAllMocks()
    mockGet.mockReturnValue(null)
    mockUseDensity.mockReturnValue({ density: 'comfortable', setDensity: vi.fn() })
    mockUseLabels.mockReturnValue({ data: { labels: [] } })
    mockUseReleaseSaveCountBatch.mockReturnValue({ data: {}, isLoading: false })
  })

  const listWrapper = () =>
    screen.getByTestId('release-card').closest('.min-w-0')!

  it('does not dim during a same-key revalidation', () => {
    mockUseReleases.mockReturnValue({
      data: rows,
      isLoading: false,
      isFetching: true,
      isPlaceholderData: false,
      error: null,
      refetch: vi.fn(),
    })
    renderWithProviders(<ReleaseList />)

    expect(listWrapper()).not.toHaveClass('opacity-60')
  })

  it('dims while the previous filter’s rows stand in for the next', () => {
    mockUseReleases.mockReturnValue({
      data: rows,
      isLoading: false,
      isFetching: true,
      isPlaceholderData: true,
      error: null,
      refetch: vi.fn(),
    })
    renderWithProviders(<ReleaseList />)

    expect(listWrapper()).toHaveClass('opacity-60')
  })

  it('keeps the rows when their revalidation fails', () => {
    mockUseReleases.mockReturnValue({
      data: rows,
      isLoading: false,
      isFetching: false,
      isPlaceholderData: false,
      error: new Error('Network error'),
      refetch: vi.fn(),
    })
    renderWithProviders(<ReleaseList />)

    expect(screen.getByTestId('release-card')).toHaveTextContent('In Rainbows')
    expect(
      screen.queryByText('Failed to load releases. Please try again later.')
    ).not.toBeInTheDocument()
  })

  it('shows the error when only placeholder rows are on screen', () => {
    mockUseReleases.mockReturnValue({
      data: rows,
      isLoading: false,
      isFetching: false,
      isPlaceholderData: true,
      error: new Error('Network error'),
      refetch: vi.fn(),
    })
    renderWithProviders(<ReleaseList />)

    expect(
      screen.getByText('Failed to load releases. Please try again later.')
    ).toBeInTheDocument()
  })
})

/**
 * An empty `?type=` or `?sort=` is the bare list: the default sort is selected,
 * every type is shown, and there is no filter to clear.
 */
describe('ReleaseList with empty filter params', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockUseDensity.mockReturnValue({ density: 'comfortable', setDensity: vi.fn() })
    mockUseLabels.mockReturnValue({ data: { labels: [] } })
    mockUseReleaseSaveCountBatch.mockReturnValue({ data: {}, isLoading: false })
    mockUseReleases.mockReturnValue({
      data: { releases: [makeRelease()], total: 1, limit: 50, offset: 0 },
      isLoading: false,
      isFetching: false,
      error: null,
      refetch: vi.fn(),
    })
  })

  it.each([['type'], ['sort']])('reads an empty ?%s= as absent', key => {
    mockGet.mockImplementation((name: string) => (name === key ? '' : null))

    renderWithProviders(<ReleaseList />)

    expect(mockUseReleases).toHaveBeenCalledWith(
      expect.objectContaining({ releaseType: undefined, sort: 'newest' })
    )
    expect(screen.getByDisplayValue('Newest First')).toBeInTheDocument()
    expect(screen.queryByText('Clear filters')).not.toBeInTheDocument()
  })
})
