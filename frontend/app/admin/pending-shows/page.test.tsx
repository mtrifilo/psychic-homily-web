import { describe, it, expect, vi, beforeEach } from 'vitest'
import { act, fireEvent, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import PendingShowsPage from './page'

const { replace } = vi.hoisted(() => ({
  replace: vi.fn(),
}))
vi.mock('next/navigation', () => ({
  useRouter: () => ({ replace }),
  usePathname: () => '/admin',
  useSearchParams: () => new URLSearchParams(window.location.search),
}))

/** Moves the address without the spied history methods seeing it. */
const goTo = (query: string) =>
  History.prototype.replaceState.call(window.history, null, '', `/admin?${query}`)

// The page renders its header + content inline and toggles between a pending
// and rejected view. Cards and the reject dialog are mocked so this stays a
// page-level smoke test; we assert the header and the empty-state branch.

let mockPending: {
  data: { shows: { id: number; venues: { name: string }[]; source?: string }[]; total: number } | undefined
  isLoading: boolean
  isPlaceholderData?: boolean
  error: unknown
}
let mockRejected: {
  data: { shows: { id: number }[]; total: number } | undefined
  isLoading: boolean
  error: unknown
}

// The whole queue behind the tab's count. The unfiltered first page unless set.
let mockQueueTotal: number | undefined
let mockFilters: {
  sources: string[]
  venues: { id: number; name: string; city: string; state: string }[]
}

const mockBatchApprove = vi.fn()
const pendingOptions = vi.fn()
const rejectedOptions = vi.fn()

vi.mock('@/lib/hooks/admin/useAdminShows', () => ({
  usePendingShows: (options: object) => {
    if (!('offset' in options)) {
      return { data: { total: mockQueueTotal ?? mockPending.data?.total } }
    }
    pendingOptions(options)
    return mockPending
  },
  usePendingShowFilters: () => ({ data: mockFilters }),
  useRejectedShows: (options: object) => {
    rejectedOptions(options)
    return mockRejected
  },
  useBatchApproveShows: () => ({ mutate: mockBatchApprove, isPending: false }),
}))

vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({ user: { is_admin: true } }),
}))

vi.mock('@/components/admin', () => ({
  AdminEmptyState: ({ title }: { title: string }) => <h3>{title}</h3>,
}))

vi.mock('@/features/shows/admin', () => ({
  PendingShowCard: ({ show, selected }: { show: { id: number }; selected: boolean }) => (
    <div data-testid="pending-show-card" data-selected={selected}>{show.id}</div>
  ),
  RejectedShowCard: ({ show }: { show: { id: number } }) => (
    <div data-testid="rejected-show-card">{show.id}</div>
  ),
  BatchRejectDialog: (): null => null,
}))

describe('PendingShowsPage (app/admin/pending-shows)', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.spyOn(window.history, 'pushState')
    goTo('tab=pending-shows')
    mockQueueTotal = undefined
    mockFilters = { sources: [], venues: [] }
    mockPending = { data: undefined, isLoading: false, error: null }
    mockRejected = { data: undefined, isLoading: false, error: null }
  })

  it('renders the Show Review heading without throwing', () => {
    render(<PendingShowsPage />)

    expect(
      screen.getByRole('heading', { name: 'Show Review' })
    ).toBeInTheDocument()
  })

  it('renders the no-pending-shows empty state', () => {
    mockPending = { data: { shows: [], total: 0 }, isLoading: false, error: null }
    mockRejected = { data: { shows: [], total: 0 }, isLoading: false, error: null }

    render(<PendingShowsPage />)

    expect(
      screen.getByRole('heading', { name: 'No Pending Shows' })
    ).toBeInTheDocument()
  })

  it('renders a pending show card when shows are present', () => {
    mockPending = {
      data: { shows: [{ id: 1, venues: [{ name: 'The Venue' }], source: 'user' }], total: 1 },
      isLoading: false,
      error: null,
    }
    mockRejected = { data: { shows: [], total: 0 }, isLoading: false, error: null }

    render(<PendingShowsPage />)

    expect(screen.getByTestId('pending-show-card')).toBeInTheDocument()
  })

  const rows = (from: number, count: number) =>
    Array.from({ length: count }, (_, i) => ({ id: from + i, venues: [] as { name: string }[] }))
  const showPending = (from: number, count: number, total: number) => {
    mockPending = { data: { shows: rows(from, count), total }, isLoading: false, error: null }
  }
  const selectAll = () => screen.getByRole('checkbox', { name: 'Select all shows' })

  it('asks for the page in the address and gives the true total', () => {
    goTo('tab=pending-shows&source=discovery&venue=12&page=2')
    showPending(51, 50, 134)
    mockQueueTotal = 400
    render(<PendingShowsPage />)

    expect(pendingOptions).toHaveBeenLastCalledWith({
      enabled: true,
      source: 'discovery',
      venueId: 12,
      offset: 50,
    })
    expect(screen.getByText('134 pending shows')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Pending/ })).toHaveTextContent('400')
    const pager = screen.getByRole('navigation', { name: 'Pending shows pagination' })
    expect(within(pager).getAllByRole('link', { name: 'Next' })[0]).toHaveAttribute(
      'href',
      '/admin?tab=pending-shows&source=discovery&venue=12&page=3'
    )
  })

  it('ignores filters the queue does not have', () => {
    goTo('tab=pending-shows&source=bogus&venue=abc')
    showPending(1, 1, 1)
    render(<PendingShowsPage />)

    expect(pendingOptions).toHaveBeenLastCalledWith(
      expect.objectContaining({ source: undefined, venueId: undefined })
    )
    expect(screen.queryByText('Clear filters')).not.toBeInTheDocument()
  })

  it('builds the menus from the whole queue and starts a filter on page one', async () => {
    const user = userEvent.setup()
    goTo('tab=pending-shows&page=2')
    showPending(51, 50, 134)
    mockFilters = {
      sources: ['discovery', 'user'],
      venues: [
        { id: 7, name: 'The Lamp Room', city: 'Mesa', state: 'AZ' },
        { id: 8, name: 'The Lamp Room', city: 'Tempe', state: 'AZ' },
        { id: 9, name: 'Valley Bar', city: 'Phoenix', state: 'AZ' },
      ],
    }
    render(<PendingShowsPage />)

    const optionsOf = (name: string) =>
      within(screen.getByRole('combobox', { name }))
        .getAllByRole('option')
        .map(option => option.textContent)
    expect(optionsOf('Filter by source')).toEqual(['All sources', 'Discovery', 'User submitted'])
    expect(optionsOf('Filter by venue')).toEqual([
      'All venues',
      'The Lamp Room (Mesa, AZ)',
      'The Lamp Room (Tempe, AZ)',
      'Valley Bar',
    ])

    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Filter by venue' }),
      'Valley Bar'
    )
    expect(window.history.pushState).toHaveBeenCalledExactlyOnceWith(null, '', '/admin?tab=pending-shows&venue=9')
  })

  it('keeps the chosen venue on the menu once its last show is handled', async () => {
    const user = userEvent.setup()
    goTo('tab=pending-shows&venue=9')
    showPending(1, 2, 2)
    mockFilters.venues = [
      { id: 8, name: 'Tin Roof Hall', city: 'Tempe', state: 'AZ' },
      { id: 9, name: 'Valley Bar', city: 'Phoenix', state: 'AZ' },
    ]
    const { rerender } = render(<PendingShowsPage />)

    showPending(1, 0, 0)
    mockQueueTotal = 1
    mockFilters = { sources: [], venues: mockFilters.venues.slice(0, 1) }
    rerender(<PendingShowsPage />)

    expect(screen.getByRole('combobox')).toHaveDisplayValue('Valley Bar')
    expect(screen.getByText('No shows match the current filters.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Clear filters' }))
    expect(window.history.pushState).toHaveBeenLastCalledWith(null, '', '/admin?tab=pending-shows')
  })

  it('says the queue is empty when a filter hides nothing', () => {
    goTo('tab=pending-shows&source=user')
    showPending(1, 0, 0)
    mockQueueTotal = 0
    render(<PendingShowsPage />)
    expect(screen.getByRole('heading', { name: 'No Pending Shows' })).toBeInTheDocument()
  })

  it('selects this page only, and a page change clears the selection', async () => {
    const user = userEvent.setup()
    showPending(1, 50, 134)
    const { rerender } = render(<PendingShowsPage />)

    await user.click(selectAll())
    expect(screen.getByText('50 of 50 selected')).toBeInTheDocument()

    goTo('tab=pending-shows&page=2')
    showPending(51, 50, 134)
    rerender(<PendingShowsPage />)
    expect(screen.getByText('134 pending shows')).toBeInTheDocument()

    goTo('tab=pending-shows')
    showPending(1, 50, 134)
    rerender(<PendingShowsPage />)
    expect(screen.getByText('134 pending shows')).toBeInTheDocument()
  })

  it('approves only picked shows that are still on screen', async () => {
    const user = userEvent.setup()
    showPending(1, 3, 3)
    const { rerender } = render(<PendingShowsPage />)
    await user.click(selectAll())

    // A refetch: show 1 left the queue and show 4 moved up.
    showPending(2, 3, 3)
    rerender(<PendingShowsPage />)
    expect(screen.getByText('2 of 3 selected')).toBeInTheDocument()

    fireEvent.keyDown(window, { key: 'a' })
    expect(mockBatchApprove).toHaveBeenCalledWith([2, 3], expect.anything())
  })

  it('keeps shows picked on the next page when the last approval lands', async () => {
    const user = userEvent.setup()
    showPending(1, 50, 134)
    const { rerender } = render(<PendingShowsPage />)
    await user.click(selectAll())
    fireEvent.keyDown(window, { key: 'a' })

    goTo('tab=pending-shows&page=2')
    showPending(51, 50, 134)
    rerender(<PendingShowsPage />)
    await user.click(selectAll())
    act(() => mockBatchApprove.mock.calls[0][1].onSuccess())
    expect(screen.getByText('50 of 50 selected')).toBeInTheDocument()
  })

  it('does not call the queue empty while the rows for new filters are read', () => {
    showPending(1, 0, 0)
    mockPending.isPlaceholderData = true
    render(<PendingShowsPage />)
    expect(screen.queryByText(/No shows match|No Pending Shows/)).not.toBeInTheDocument()
  })

  it('lands on the new last page when the last row of the last page is handled', () => {
    goTo('tab=pending-shows&page=3')
    showPending(101, 0, 100)
    render(<PendingShowsPage />)

    expect(replace).toHaveBeenCalledExactlyOnceWith('/admin?tab=pending-shows&page=2', {
      scroll: false,
    })
    expect(screen.queryByText(/No shows match|No Pending Shows/)).not.toBeInTheDocument()
  })

  it('pages the rejected tab on its own', async () => {
    const user = userEvent.setup()
    showPending(1, 1, 1)
    goTo('tab=pending-shows&view=rejected&page=2')
    mockRejected = { data: { shows: rows(51, 50), total: 212 }, isLoading: false, error: null }
    render(<PendingShowsPage />)

    expect(rejectedOptions).toHaveBeenLastCalledWith({ enabled: true, offset: 50 })
    expect(pendingOptions).toHaveBeenLastCalledWith(expect.objectContaining({ offset: 0 }))
    expect(screen.getByText('212 rejected shows')).toBeInTheDocument()
    expect(
      screen.getByRole('navigation', { name: 'Rejected shows pagination' })
    ).toHaveTextContent('Showing 51–100 of 212 · Page 2 of 5')

    await user.click(screen.getByRole('button', { name: /Pending/ }))
    expect(window.history.pushState).toHaveBeenLastCalledWith(null, '', '/admin?tab=pending-shows')
  })
})
