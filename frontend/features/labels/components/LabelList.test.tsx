import { describe, it, expect, vi, beforeEach } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { renderWithProviders } from '@/test/utils'
import type { LabelListItem } from '../types'

const mockReplace = vi.fn()
const nav = vi.hoisted(() => ({ params: new URLSearchParams() }))
vi.mock('next/navigation', () => ({
  useRouter: () => ({ push: vi.fn(), replace: mockReplace }),
  useSearchParams: () => nav.params,
}))
const setUrl = (query: string) => {
  nav.params = new URLSearchParams(query)
}

const mockUseLabels = vi.fn()
const mockUseNearCounts = vi.fn()
vi.mock('../hooks/useLabels', () => ({
  useLabels: (opts: unknown) => mockUseLabels(opts),
  useLabelNearCounts: (opts: unknown) => mockUseNearCounts(opts),
}))

const selection = vi.hoisted(() => ({
  current: { isSettled: true, effectiveCities: [] as { city: string; state: string }[] },
}))
vi.mock('@/features/shows/hooks/useHomeShowCitySelection', () => ({
  useHomeShowCitySelection: () => selection.current,
}))

// Its own suite covers it.
vi.mock('./LabelSearch', () => ({
  LabelSearch: () => <div data-testid="label-search" />,
}))

import { LabelList } from './LabelList'

const CHICAGO = { city: 'Chicago', state: 'IL' }

function makeLabel(overrides: Partial<LabelListItem> = {}): LabelListItem {
  return {
    id: 1,
    name: 'Matador Records',
    slug: 'matador-records',
    city: 'New York',
    state: 'NY',
    founded_year: 1989,
    status: 'active',
    artist_count: 12,
    release_count: 0,
    upcoming_show_count: 134,
    artists: [
      { id: 1, slug: 'spoon', name: 'Spoon' },
      { id: 2, slug: 'horsegirl', name: 'Horsegirl' },
      { id: 3, slug: 'lifeguard', name: 'Lifeguard' },
    ],
    ...overrides,
  }
}

const answer = (
  labels: LabelListItem[],
  total: number | undefined = labels.length,
  overrides: Record<string, unknown> = {}
) =>
  mockUseLabels.mockReturnValue({
    data: { labels, count: labels.length, total },
    isLoading: false,
    isFetching: false,
    isPlaceholderData: false,
    error: null,
    refetch: vi.fn(),
    ...overrides,
  })

const cellsOf = (name: string) =>
  within(screen.getByRole('link', { name }).closest('tr')!)
    .getAllByRole('cell')
    .map(cell => cell.textContent)

beforeEach(() => {
  vi.clearAllMocks()
  setUrl('')
  selection.current = { isSettled: true, effectiveCities: [] }
  mockUseNearCounts.mockReturnValue({ data: undefined })
  answer([makeLabel()])
})

describe('LabelList rows', () => {
  it('shows a label with its place, its shows and who plays soon', () => {
    renderWithProviders(<LabelList />)

    expect(cellsOf('Matador Records')).toEqual([
      'Matador Records',
      'New York, NY · since 1989',
      '134 shows',
      'Spoon, Horsegirl, Lifeguard',
    ])
  })

  it('links the label and nothing else in the row', () => {
    renderWithProviders(<LabelList />)

    const links = within(screen.getByRole('table')).getAllByRole('link')
    expect(links.map(link => link.getAttribute('href'))).toEqual(['/labels/matador-records'])
  })

  it('says "show" for one', () => {
    answer([makeLabel({ upcoming_show_count: 1 })])
    renderWithProviders(<LabelList />)

    expect(cellsOf('Matador Records')[2]).toBe('1 show')
  })

  it('names the roster of a label with no shows', () => {
    answer([makeLabel({ upcoming_show_count: 0, artists: [{ id: 9, slug: 'ml-buch', name: 'ML Buch' }] })])
    renderWithProviders(<LabelList />)

    expect(screen.getByText('No shows booked')).toBeInTheDocument()
    expect(screen.getByText('None booked')).toBeInTheDocument()
    expect(cellsOf('Matador Records')[3]).toBe('Roster: ML Buch')
  })

  it('leaves out what a label does not have', () => {
    answer([
      makeLabel({ city: null, state: null, founded_year: null, upcoming_show_count: 0, artists: [] }),
    ])
    renderWithProviders(<LabelList />)

    expect(cellsOf('Matador Records')[1]).toBe('')
    expect(cellsOf('Matador Records')[3]).toBe('')
  })

  it('claims nothing about shows when the API sends no count', () => {
    answer([makeLabel({ upcoming_show_count: undefined, artists: undefined })])
    renderWithProviders(<LabelList />)

    expect(cellsOf('Matador Records')[2]).toBe('')
  })

  it('shows neither a status nor a release count', () => {
    renderWithProviders(<LabelList />)

    expect(screen.queryByText(/active|release/i)).not.toBeInTheDocument()
  })
})

describe('LabelList near counts', () => {
  it('asks for the labels on the page in the visitor\'s cities', () => {
    selection.current = { isSettled: true, effectiveCities: [CHICAGO] }
    answer([makeLabel({ id: 7 }), makeLabel({ id: 3, name: 'Dais Records', slug: 'dais-records' })])
    renderWithProviders(<LabelList />)

    expect(mockUseNearCounts).toHaveBeenLastCalledWith({ labelIds: [7, 3], cities: 'Chicago,IL' })
  })

  it('names no city before the visitor\'s place is settled', () => {
    selection.current = { isSettled: false, effectiveCities: [CHICAGO] }
    renderWithProviders(<LabelList />)

    expect(mockUseNearCounts).toHaveBeenLastCalledWith({ labelIds: [1], cities: '' })
  })

  it('adds the count to the labels that have one', () => {
    selection.current = { isSettled: true, effectiveCities: [CHICAGO] }
    mockUseNearCounts.mockReturnValue({ data: { counts: [{ label_id: 1, show_count: 3 }] } })
    answer([makeLabel(), makeLabel({ id: 2, name: 'Dais Records', slug: 'dais-records' })])
    renderWithProviders(<LabelList />)

    expect(cellsOf('Matador Records')[2]).toBe('134 shows3 near Chicago')
    expect(cellsOf('Dais Records')[2]).toBe('134 shows')
  })
})

describe('LabelList order', () => {
  const order = () => screen.getByRole('navigation', { name: 'Label order' })

  it('starts with the most upcoming shows', () => {
    renderWithProviders(<LabelList />)

    expect(mockUseLabels).toHaveBeenLastCalledWith(
      expect.objectContaining({ sort: 'upcoming', includeUpcoming: true })
    )
    expect(within(order()).getByRole('link', { current: true })).toHaveTextContent(
      'Most upcoming shows'
    )
    expect(within(order()).getByRole('link', { name: 'A to Z' })).toHaveAttribute(
      'href',
      '/labels?sort=name'
    )
  })

  it('goes A to Z, and back to page one of the other order', () => {
    setUrl('sort=name&page=2')
    answer([makeLabel()], 124)
    renderWithProviders(<LabelList />)

    expect(mockUseLabels).toHaveBeenLastCalledWith(
      expect.objectContaining({ sort: 'name', offset: 50 })
    )
    expect(within(order()).getByRole('link', { current: true })).toHaveTextContent('A to Z')
    expect(within(order()).getByRole('link', { name: 'Most upcoming shows' })).toHaveAttribute(
      'href',
      '/labels'
    )
  })

  it('shows every label on an old ?status= or ?tags= address', () => {
    setUrl('status=defunct&tags=punk')
    renderWithProviders(<LabelList />)

    expect(mockUseLabels).toHaveBeenLastCalledWith({
      sort: 'upcoming',
      includeUpcoming: true,
      limit: 50,
      offset: 0,
    })
  })
})

describe('LabelList states', () => {
  it('shows the loader until the first answer', () => {
    answer([], 0, { data: undefined, isLoading: true })
    renderWithProviders(<LabelList />)

    expect(screen.queryByTestId('label-count')).not.toBeInTheDocument()
    expect(document.querySelector('.animate-spin')).toBeInTheDocument()
  })

  it('says so when there are no labels', () => {
    answer([])
    renderWithProviders(<LabelList />)

    expect(screen.getByText('No labels available at this time.')).toBeInTheDocument()
  })

  it('offers a retry when the read fails', async () => {
    const refetch = vi.fn()
    answer([], 0, { data: undefined, error: new Error('boom'), refetch })
    renderWithProviders(<LabelList />)

    await userEvent.setup().click(screen.getByRole('button', { name: 'Retry' }))
    expect(refetch).toHaveBeenCalledOnce()
  })

  it('keeps rows that answer the current query when their revalidation fails', () => {
    answer([makeLabel()], 1, { error: new Error('Network error') })
    renderWithProviders(<LabelList />)

    expect(screen.getByText('Matador Records')).toBeInTheDocument()
  })

  it('shows the error when only the other order\'s rows are on screen', () => {
    answer([makeLabel()], 1, { error: new Error('Network error'), isPlaceholderData: true })
    renderWithProviders(<LabelList />)

    expect(
      screen.getByText('Failed to load labels. Please try again later.')
    ).toBeInTheDocument()
  })

  it.each([
    [false, 'keeps current rows at full strength while they revalidate'],
    [true, 'dims rows that stand in for the next answer'],
  ])('isPlaceholderData %s: %s', isPlaceholderData => {
    answer([makeLabel()], 1, { isFetching: true, isPlaceholderData })
    renderWithProviders(<LabelList />)

    expect(screen.getByTestId('label-rows').classList.contains('opacity-60')).toBe(
      isPlaceholderData
    )
  })
})

describe('LabelList pages', () => {
  const pager = () => screen.queryByRole('navigation', { name: 'Labels pagination' })

  it('counts every label, not the rows on the page', () => {
    answer([makeLabel()], 124)
    renderWithProviders(<LabelList />)

    expect(screen.getByTestId('label-count')).toHaveTextContent(/^124 labels$/)
    expect(pager()).toHaveTextContent('Showing 1–50 of 124 · Page 1 of 3')
  })

  it('counts the rows when the API sends no total', () => {
    answer([makeLabel()], 1, { data: { labels: [makeLabel()], count: 1 } })
    renderWithProviders(<LabelList />)

    expect(screen.getByTestId('label-count')).toHaveTextContent(/^1 label$/)
    expect(mockReplace).not.toHaveBeenCalled()
  })

  it.each([
    [50, false],
    [51, true],
  ])('with %i labels, page links shown: %s', (total, shown) => {
    answer([makeLabel()], total)
    renderWithProviders(<LabelList />)

    expect(pager() !== null).toBe(shown)
  })

  it('links the other pages in the same order', () => {
    setUrl('sort=name&page=2')
    answer([makeLabel()], 124)
    renderWithProviders(<LabelList />)

    const hrefs = [...pager()!.querySelectorAll('a')].map(a => a.getAttribute('href'))
    expect(hrefs).toContain('/labels?sort=name')
    expect(hrefs).toContain('/labels?sort=name&page=3')
  })

  it('sends a page past the end to the last page, without an empty state', () => {
    setUrl('page=9')
    answer([], 124)
    renderWithProviders(<LabelList />)

    expect(mockReplace).toHaveBeenCalledWith('/labels?page=3', { scroll: false })
    expect(screen.queryByTestId('label-count')).not.toBeInTheDocument()
  })
})
