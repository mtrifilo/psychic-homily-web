import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { FestivalsListResponse } from '../types'

// next/navigation
const mockPush = vi.fn()
const mockGet = vi.fn<(key: string) => string | null>()
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: mockPush }),
  useSearchParams: () => ({ get: mockGet }),
}))

// Data hook
const mockUseFestivals = vi.fn()
vi.mock('../hooks/useFestivals', () => ({
  useFestivals: (opts: unknown) => mockUseFestivals(opts),
}))

// Density preference
vi.mock('@/lib/hooks/common/useDensity', () => ({
  useDensity: () => ({ density: 'comfortable', setDensity: vi.fn() }),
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
    mockGet.mockReturnValue(null)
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
      data: { festivals: [], count: 0 },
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
      data: { festivals: [makeFestival(1, 'FORM')], count: 1 },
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
    mockGet.mockImplementation(key => (key === 'status' ? raw : null))
    mockUseFestivals.mockReturnValue({
      data: { festivals: [makeFestival(1, 'FORM')], count: 1 },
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
      data: { festivals: [makeFestival(1, 'FORM')], count: 1 },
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
  const rows = { festivals: [makeFestival(1, 'FORM')], count: 1 }
  const errorText = 'Failed to load festivals. Please try again later.'

  beforeEach(() => {
    vi.clearAllMocks()
    mockGet.mockReturnValue(null)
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
