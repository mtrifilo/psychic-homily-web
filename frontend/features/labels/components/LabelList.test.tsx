import { describe, it, expect, vi, beforeEach } from 'vitest'
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'
import type { LabelListItem } from '../types'

// Mock next/navigation
const mockPush = vi.fn()
const mockReplace = vi.fn()
const nav = vi.hoisted(() => ({ params: new URLSearchParams() }))
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: mockPush, replace: mockReplace }),
  useSearchParams: () => nav.params,
}))
const setUrl = (query: string) => {
  nav.params = new URLSearchParams(query)
}

// Mock data hook
const mockUseLabels = vi.fn()
vi.mock('../hooks/useLabels', () => ({
  useLabels: (opts: unknown) => mockUseLabels(opts),
}))

const mockUseDensity = vi.fn()
vi.mock('@/lib/hooks/common/useDensity', () => ({
  useDensity: (key: string) => mockUseDensity(key),
}))

// Mock the search child (its own suite covers it).
vi.mock('./LabelSearch', () => ({
  LabelSearch: () => <div data-testid="label-search">LabelSearch</div>,
}))

vi.mock('@/components/shared', () => ({
  LoadingSpinner: () => <div data-testid="loading-spinner">Loading...</div>,
  DensityToggle: ({ density }: { density: string; onDensityChange: (v: string) => void }) => (
    <div data-testid="density-toggle">{density}</div>
  ),
  EntityCardTitle: ({ name, href }: { name: string; href: string }) => (
    <a href={href}>
      <h3 title={name}>{name}</h3>
    </a>
  ),
}))

vi.mock('@/features/tags', () => ({
  // Surface the `layout` prop via data-layout so the suite can assert the
  // page renders the panel as a top bar (PSY-1004) rather than a rail.
  TagFacetPanel: ({ layout }: { layout?: string }) => (
    <div data-testid="tag-facet-panel" data-layout={layout ?? 'rail'} />
  ),
  TagFacetSheet: ({ onToggle }: { onToggle: (slugs: string[]) => void }) => (
    <div data-testid="tag-facet-sheet">
      <button onClick={() => onToggle(['punk', 'noise'])}>Pick tags</button>
    </div>
  ),
  parseTagsParam: (s: string | null) => (s ? s.split(',').filter(Boolean) : []),
  buildTagsParam: (slugs: string[]) => slugs.join(','),
}))

import { LabelList } from './LabelList'

function makeLabel(overrides: Partial<LabelListItem> = {}): LabelListItem {
  return {
    id: 1,
    name: 'Sub Pop',
    slug: 'sub-pop',
    city: 'Seattle',
    state: 'WA',
    status: 'active',
    artist_count: 12,
    release_count: 340,
    ...overrides,
  }
}

describe('LabelList', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    setUrl('')
    mockUseDensity.mockReturnValue({ density: 'comfortable', setDensity: vi.fn() })
    mockUseLabels.mockReturnValue({
      data: { labels: [], count: 0, total: 0 },
      isLoading: false,
      isFetching: false,
      error: null,
      refetch: vi.fn(),
    })
  })

  it('shows the loading spinner on initial load (no data yet)', () => {
    mockUseLabels.mockReturnValue({
      data: undefined,
      isLoading: true,
      isFetching: true,
      error: null,
      refetch: vi.fn(),
    })

    renderWithProviders(<LabelList />)
    expect(screen.getByTestId('loading-spinner')).toBeInTheDocument()
  })

  it('renders the search component and density toggle', () => {
    renderWithProviders(<LabelList />)
    expect(screen.getByTestId('label-search')).toBeInTheDocument()
    expect(screen.getByTestId('density-toggle')).toHaveTextContent('comfortable')
  })

  it('renders the tag facet panel as a top bar, not a rail (PSY-1004)', () => {
    renderWithProviders(<LabelList />)
    expect(screen.getByTestId('tag-facet-panel')).toHaveAttribute(
      'data-layout',
      'bar'
    )
  })

  it('renders the unfiltered empty state when there are no labels', () => {
    renderWithProviders(<LabelList />)
    expect(
      screen.getByText('No labels available at this time.')
    ).toBeInTheDocument()
  })

  it('renders the filtered empty state when a tag filter is applied', () => {
    setUrl('tags=punk')

    renderWithProviders(<LabelList />)
    expect(
      screen.getByText('No labels found matching your filters.')
    ).toBeInTheDocument()
    expect(screen.getByText('View all labels')).toBeInTheDocument()
  })

  it('renders label cards and the count line when data is present', () => {
    mockUseLabels.mockReturnValue({
      data: {
        labels: [
          makeLabel({ id: 1, name: 'Sub Pop', slug: 'sub-pop' }),
          makeLabel({ id: 2, name: 'Merge Records', slug: 'merge-records' }),
        ],
        count: 2,
        total: 2,
      },
      isLoading: false,
      isFetching: false,
      error: null,
      refetch: vi.fn(),
    })

    renderWithProviders(<LabelList />)
    expect(screen.getByText('Sub Pop')).toBeInTheDocument()
    expect(screen.getByText('Merge Records')).toBeInTheDocument()
    expect(screen.getByTestId('label-count')).toHaveTextContent('2 labels')
  })

  it('uses the singular noun for a single label', () => {
    mockUseLabels.mockReturnValue({
      data: { labels: [makeLabel()], count: 1, total: 1 },
      isLoading: false,
      isFetching: false,
      error: null,
      refetch: vi.fn(),
    })

    renderWithProviders(<LabelList />)
    expect(screen.getByTestId('label-count')).toHaveTextContent('1 label')
  })

  it('shows an error state with a retry button', () => {
    mockUseLabels.mockReturnValue({
      data: undefined,
      isLoading: false,
      isFetching: false,
      error: new Error('boom'),
      refetch: vi.fn(),
    })

    renderWithProviders(<LabelList />)
    expect(
      screen.getByText('Failed to load labels. Please try again later.')
    ).toBeInTheDocument()
    expect(screen.getByText('Retry')).toBeInTheDocument()
  })

  it('calls refetch when the retry button is clicked', async () => {
    const user = userEvent.setup()
    const refetch = vi.fn()
    mockUseLabels.mockReturnValue({
      data: undefined,
      isLoading: false,
      isFetching: false,
      error: new Error('boom'),
      refetch,
    })

    renderWithProviders(<LabelList />)
    await user.click(screen.getByText('Retry'))
    expect(refetch).toHaveBeenCalledOnce()
  })

  it('parses tags + tag_match from the URL and forwards them', () => {
    setUrl('tags=punk,noise&tag_match=any')

    renderWithProviders(<LabelList />)
    expect(mockUseLabels).toHaveBeenCalledWith(
      expect.objectContaining({
        tags: ['punk', 'noise'],
        tagMatch: 'any',
      })
    )
  })

  it('shows every label on an old ?status= address, with no status control', () => {
    setUrl('status=defunct')

    renderWithProviders(<LabelList />)
    expect(mockUseLabels.mock.lastCall?.[0]).not.toHaveProperty('status')
    expect(screen.getByText('No labels available at this time.')).toBeInTheDocument()
    expect(screen.queryByText(/status|active|defunct/i)).not.toBeInTheDocument()
  })
})

/**
 * A server-seeded first screen arrives stale, so the hook revalidates it on the
 * first client commit. Rows that answer the current query stay at full
 * opacity while that happens, and stay on screen if it fails.
 */
describe('LabelList over rows that answer the current query', () => {
  const rows = {
    labels: [makeLabel({ id: 1, name: 'Sub Pop', slug: 'sub-pop' })],
    count: 1,
    total: 1,
  }

  beforeEach(() => {
    vi.clearAllMocks()
    setUrl('')
    mockUseDensity.mockReturnValue({ density: 'comfortable', setDensity: vi.fn() })
  })

  const listWrapper = () => screen.getByTestId('label-count').parentElement!

  it('does not dim during a same-key revalidation', () => {
    mockUseLabels.mockReturnValue({
      data: rows,
      isLoading: false,
      isFetching: true,
      isPlaceholderData: false,
      error: null,
      refetch: vi.fn(),
    })
    renderWithProviders(<LabelList />)

    expect(listWrapper()).not.toHaveClass('opacity-60')
  })

  it('dims while the previous filter’s rows stand in for the next', () => {
    mockUseLabels.mockReturnValue({
      data: rows,
      isLoading: false,
      isFetching: true,
      isPlaceholderData: true,
      error: null,
      refetch: vi.fn(),
    })
    renderWithProviders(<LabelList />)

    expect(listWrapper()).toHaveClass('opacity-60')
  })

  it('keeps the rows when their revalidation fails', () => {
    mockUseLabels.mockReturnValue({
      data: rows,
      isLoading: false,
      isFetching: false,
      isPlaceholderData: false,
      error: new Error('Network error'),
      refetch: vi.fn(),
    })
    renderWithProviders(<LabelList />)

    expect(screen.getByText('Sub Pop')).toBeInTheDocument()
    expect(
      screen.queryByText('Failed to load labels. Please try again later.')
    ).not.toBeInTheDocument()
  })

  it('shows the error when only placeholder rows are on screen', () => {
    mockUseLabels.mockReturnValue({
      data: rows,
      isLoading: false,
      isFetching: false,
      isPlaceholderData: true,
      error: new Error('Network error'),
      refetch: vi.fn(),
    })
    renderWithProviders(<LabelList />)

    expect(
      screen.getByText('Failed to load labels. Please try again later.')
    ).toBeInTheDocument()
  })
})

describe('LabelList pages', () => {
  const answer = (total: number, overrides: Record<string, unknown> = {}) =>
    mockUseLabels.mockReturnValue({
      data: { labels: total > 0 ? [makeLabel()] : [], count: 1, total },
      isLoading: false,
      isFetching: false,
      isPlaceholderData: false,
      error: null,
      refetch: vi.fn(),
      ...overrides,
    })
  const pager = () =>
    screen.queryByRole('navigation', { name: 'Labels pagination' })

  beforeEach(() => {
    vi.clearAllMocks()
    setUrl('')
    mockUseDensity.mockReturnValue({ density: 'comfortable', setDensity: vi.fn() })
  })

  it('asks for the page in the URL, 50 rows in every density', () => {
    setUrl('page=3')
    mockUseDensity.mockReturnValue({ density: 'compact', setDensity: vi.fn() })
    answer(124)
    renderWithProviders(<LabelList />)

    expect(mockUseLabels).toHaveBeenLastCalledWith(
      expect.objectContaining({ limit: 50, offset: 100 })
    )
  })

  it('counts every label, not the rows on the page', () => {
    answer(124)
    renderWithProviders(<LabelList />)

    expect(screen.getByTestId('label-count')).toHaveTextContent(/^124 labels$/)
    expect(pager()).toHaveTextContent('Showing 1–50 of 124 · Page 1 of 3')
  })

  it('counts the rows when the API sends no total', () => {
    answer(1, { data: { labels: [makeLabel()], count: 1 } })
    renderWithProviders(<LabelList />)

    expect(screen.getByTestId('label-count')).toHaveTextContent(/^1 label$/)
    expect(mockReplace).not.toHaveBeenCalled()
  })

  it('names the tag filter after the total', () => {
    setUrl('tags=shoegaze')
    answer(7)
    renderWithProviders(<LabelList />)

    expect(screen.getByTestId('label-count')).toHaveTextContent(
      /^7 labels matching shoegaze$/
    )
  })

  it.each([
    [50, false],
    [51, true],
  ])('with %i labels, page links shown: %s', (total, shown) => {
    answer(total)
    renderWithProviders(<LabelList />)

    expect(pager() !== null).toBe(shown)
  })

  it('links the other pages with the filters kept', () => {
    setUrl('tags=punk&tag_match=any&page=2')
    answer(124)
    renderWithProviders(<LabelList />)

    const hrefs = [...pager()!.querySelectorAll('a')].map(a => a.getAttribute('href'))
    expect(hrefs).toContain('/labels?tags=punk&tag_match=any')
    expect(hrefs).toContain('/labels?tags=punk&tag_match=any&page=3')
  })

  it('goes back to page one when a filter changes', async () => {
    const user = userEvent.setup()
    setUrl('tags=punk&page=2')
    answer(124)
    renderWithProviders(<LabelList />)

    await user.click(screen.getByRole('button', { name: 'Pick tags' }))
    expect(mockPush).toHaveBeenCalledWith(
      `/labels?${new URLSearchParams({ tags: 'punk,noise' })}`,
      { scroll: false }
    )
  })

  it('sends a page past the end to the last page, without an empty state', () => {
    setUrl('tags=punk&page=9')
    answer(124, { data: { labels: [], count: 0, total: 124 } })
    renderWithProviders(<LabelList />)

    expect(mockReplace).toHaveBeenCalledWith('/labels?tags=punk&page=3', {
      scroll: false,
    })
    expect(screen.getByTestId('loading-spinner')).toBeInTheDocument()
    expect(screen.queryByTestId('label-count')).not.toBeInTheDocument()
  })
})
