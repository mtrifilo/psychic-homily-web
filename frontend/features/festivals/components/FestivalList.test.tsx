import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { FestivalsListResponse } from '../types'

// next/navigation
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

// Data hook
const mockUseFestivals = vi.fn()
vi.mock('../hooks/useFestivals', () => ({
  useFestivals: (opts: unknown) => mockUseFestivals(opts),
}))

// Density preference
const mockUseDensity = vi.fn(() => ({ density: 'comfortable', setDensity: vi.fn() }))
vi.mock('@/lib/hooks/common/useDensity', () => ({
  useDensity: () => mockUseDensity(),
}))

// Tag faceting (pulls in tag query infra otherwise). The panel mock forwards
// its `layout` prop onto `data-layout` so the test can assert the top-bar
// adoption (PSY-1005) without rendering the real tag-query stack — the bar
// rendering itself (counts, disabled facets, expander) is covered by
// TagFacetPanel.test.tsx.
vi.mock('@/features/tags', () => ({
  TagFacetPanel: ({ layout }: { layout?: string }) => (
    <div data-testid="tag-facet-panel" data-layout={layout ?? 'rail'} />
  ),
  TagFacetSheet: () => <div data-testid="tag-facet-sheet" />,
  parseTagsParam: (raw: string | null) =>
    raw ? raw.split(',').filter(Boolean) : [],
  buildTagsParam: (tags: string[]) => tags.join(','),
}))

import { FestivalList } from './FestivalList'

function makeFestival(
  id: number,
  name: string
): FestivalsListResponse['festivals'][number] {
  return {
    id,
    name,
    slug: `${name.toLowerCase().replace(/\s+/g, '-')}-2025`,
    series_slug: name.toLowerCase().replace(/\s+/g, '-'),
    edition_year: 2025,
    city: 'Phoenix',
    state: 'AZ',
    start_date: '2025-05-09',
    end_date: '2025-05-11',
    status: 'confirmed',
    artist_count: 5,
    venue_count: 1,
  }
}

describe('FestivalList', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    setUrl('')
  })

  it('shows the loading spinner on the initial load', () => {
    mockUseFestivals.mockReturnValue({
      data: undefined,
      isLoading: true,
      isFetching: true,
      error: null,
      refetch: vi.fn(),
    })
    const { container } = render(<FestivalList />)
    expect(container.querySelector('.animate-spin')).toBeInTheDocument()
  })

  it('renders an error state with a retry button that refetches', async () => {
    const refetch = vi.fn()
    mockUseFestivals.mockReturnValue({
      data: undefined,
      isLoading: false,
      isFetching: false,
      error: new Error('nope'),
      refetch,
    })
    render(<FestivalList />)

    expect(
      screen.getByText('Failed to load festivals. Please try again later.')
    ).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(refetch).toHaveBeenCalledTimes(1)
  })

  it('renders the empty state when no festivals exist', () => {
    mockUseFestivals.mockReturnValue({
      data: { festivals: [], count: 0, total: 0 },
      isLoading: false,
      isFetching: false,
      error: null,
      refetch: vi.fn(),
    })
    render(<FestivalList />)
    expect(
      screen.getByText('No festivals available at this time.')
    ).toBeInTheDocument()
  })

  it('renders festival cards and a count for a populated list', () => {
    mockUseFestivals.mockReturnValue({
      data: {
        festivals: [makeFestival(1, 'FORM'), makeFestival(2, 'Desert Daze')],
        count: 2,
        total: 2,
      },
      isLoading: false,
      isFetching: false,
      error: null,
      refetch: vi.fn(),
    })
    render(<FestivalList />)

    expect(screen.getByTestId('festival-count')).toHaveTextContent(
      '2 festivals'
    )
    expect(screen.getByRole('link', { name: 'FORM' })).toBeInTheDocument()
    expect(
      screen.getByRole('link', { name: 'Desert Daze' })
    ).toBeInTheDocument()
  })

  it('renders the desktop tag filter as a top bar (PSY-1005), not a rail', () => {
    mockUseFestivals.mockReturnValue({
      data: { festivals: [makeFestival(1, 'FORM')], count: 1, total: 1 },
      isLoading: false,
      isFetching: false,
      error: null,
      refetch: vi.fn(),
    })
    render(<FestivalList />)

    expect(screen.getByTestId('tag-facet-panel')).toHaveAttribute(
      'data-layout',
      'bar'
    )
  })

  it.each([
    ['bogus', undefined],
    ['Confirmed', undefined],
    ['cancelled', 'cancelled'],
  ])('reads ?status=%s as status %s', (raw, status) => {
    setUrl(`status=${raw}`)
    mockUseFestivals.mockReturnValue({
      data: { festivals: [makeFestival(1, 'FORM')], count: 1, total: 1 },
      isLoading: false,
      isFetching: false,
      error: null,
      refetch: vi.fn(),
    })

    render(<FestivalList />)
    expect(mockUseFestivals).toHaveBeenLastCalledWith(
      expect.objectContaining({ status })
    )
  })

  it('pushes a status filter to the URL when a status chip is clicked', async () => {
    mockUseFestivals.mockReturnValue({
      data: { festivals: [makeFestival(1, 'FORM')], count: 1, total: 1 },
      isLoading: false,
      isFetching: false,
      error: null,
      refetch: vi.fn(),
    })
    render(<FestivalList />)

    await userEvent.click(screen.getByRole('button', { name: 'Confirmed' }))
    expect(mockPush).toHaveBeenCalledWith('/festivals?status=confirmed', {
      scroll: false,
    })
  })
})

describe('FestivalList over rows that answer the current query', () => {
  const rows = { festivals: [makeFestival(1, 'FORM')], count: 1, total: 1 }
  const errorText = 'Failed to load festivals. Please try again later.'

  beforeEach(() => {
    vi.clearAllMocks()
    setUrl('')
  })

  const listWrapper = () => screen.getByTestId('festival-count').parentElement!

  it('does not dim during a same-key revalidation', () => {
    mockUseFestivals.mockReturnValue({
      data: rows,
      isLoading: false,
      isFetching: true,
      isPlaceholderData: false,
      error: null,
      refetch: vi.fn(),
    })
    render(<FestivalList />)

    expect(listWrapper()).not.toHaveClass('opacity-60')
  })

  it('dims while the previous filter’s rows stand in for the next', () => {
    mockUseFestivals.mockReturnValue({
      data: rows,
      isLoading: false,
      isFetching: true,
      isPlaceholderData: true,
      error: null,
      refetch: vi.fn(),
    })
    render(<FestivalList />)

    expect(listWrapper()).toHaveClass('opacity-60')
  })

  it('keeps the rows when their revalidation fails', () => {
    mockUseFestivals.mockReturnValue({
      data: rows,
      isLoading: false,
      isFetching: false,
      isPlaceholderData: false,
      error: new Error('Network error'),
      refetch: vi.fn(),
    })
    render(<FestivalList />)

    expect(screen.getByRole('link', { name: 'FORM' })).toBeInTheDocument()
    expect(screen.queryByText(errorText)).not.toBeInTheDocument()
  })

  it('shows the error when only placeholder rows are on screen', () => {
    mockUseFestivals.mockReturnValue({
      data: rows,
      isLoading: false,
      isFetching: false,
      isPlaceholderData: true,
      error: new Error('Network error'),
      refetch: vi.fn(),
    })
    render(<FestivalList />)

    expect(screen.getByText(errorText)).toBeInTheDocument()
  })
})

describe('FestivalList pages', () => {
  const answer = (total: number, overrides: Record<string, unknown> = {}) =>
    mockUseFestivals.mockReturnValue({
      data: {
        festivals: total > 0 ? [makeFestival(1, 'FORM')] : [],
        count: total > 0 ? 1 : 0,
        total,
      },
      isLoading: false,
      isFetching: false,
      isPlaceholderData: false,
      error: null,
      refetch: vi.fn(),
      ...overrides,
    })
  const pager = () =>
    screen.queryByRole('navigation', { name: 'Festivals pagination' })

  beforeEach(() => {
    vi.clearAllMocks()
    setUrl('')
  })

  it('asks for the page in the URL, 50 rows in every density', () => {
    setUrl('page=3')
    mockUseDensity.mockReturnValueOnce({ density: 'compact', setDensity: vi.fn() })
    answer(124)
    render(<FestivalList />)

    expect(mockUseFestivals).toHaveBeenLastCalledWith(
      expect.objectContaining({ limit: 50, offset: 100 })
    )
  })

  it('counts every festival, not the rows on the page', () => {
    answer(124)
    render(<FestivalList />)

    expect(screen.getByTestId('festival-count')).toHaveTextContent(
      /^124 festivals$/
    )
    expect(pager()).toHaveTextContent('Showing 1–50 of 124 · Page 1 of 3')
  })

  it('counts the rows when the API sends no total', () => {
    answer(1, { data: { festivals: [makeFestival(1, 'FORM')], count: 1 } })
    render(<FestivalList />)

    expect(screen.getByTestId('festival-count')).toHaveTextContent(
      /^1 festival$/
    )
    expect(mockReplace).not.toHaveBeenCalled()
  })

  it('names the tag filter after the total', () => {
    setUrl('tags=shoegaze')
    answer(7)
    render(<FestivalList />)

    expect(screen.getByTestId('festival-count')).toHaveTextContent(
      /^7 festivals matching shoegaze$/
    )
  })

  it.each([
    [50, false],
    [51, true],
  ])('with %i festivals, page links shown: %s', (total, shown) => {
    answer(total)
    render(<FestivalList />)

    expect(pager() !== null).toBe(shown)
  })

  it('links the other pages with the filters kept', () => {
    setUrl('year=2026&city=Phoenix&status=confirmed&page=2')
    answer(124)
    render(<FestivalList />)

    const hrefs = [...pager()!.querySelectorAll('a')].map(a => a.getAttribute('href'))
    expect(hrefs).toContain('/festivals?year=2026&city=Phoenix&status=confirmed')
    expect(hrefs).toContain('/festivals?year=2026&city=Phoenix&status=confirmed&page=3')
  })

  it('goes back to page one when a filter changes, keeping the others', async () => {
    setUrl('year=2026&page=2')
    answer(124)
    render(<FestivalList />)

    await userEvent.click(screen.getByRole('button', { name: 'Cancelled' }))
    expect(mockPush).toHaveBeenCalledWith('/festivals?status=cancelled&year=2026', {
      scroll: false,
    })
  })

  it('sends a page past the end to the last page, without an empty state', () => {
    setUrl('status=confirmed&page=9')
    answer(124, { data: { festivals: [], count: 0, total: 124 } })
    const { container } = render(<FestivalList />)

    expect(mockReplace).toHaveBeenCalledWith('/festivals?status=confirmed&page=3', {
      scroll: false,
    })
    expect(container.querySelector('.animate-spin')).toBeInTheDocument()
    expect(screen.queryByTestId('festival-count')).not.toBeInTheDocument()
  })
})
