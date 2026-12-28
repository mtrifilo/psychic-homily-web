import { describe, it, expect, vi, beforeEach } from 'vitest'
import { fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import PendingShowsPage from './page'

// The page renders its header + content inline and toggles between a pending
// and rejected view. Cards and the reject dialog are mocked so this stays a
// page-level smoke test; we assert the header and the empty-state branch.

let mockPending: {
  data: { shows: { id: number; venues: { name: string }[]; source?: string }[]; total: number } | undefined
  isLoading: boolean
  error: unknown
}
let mockRejected: {
  data: { shows: { id: number }[]; total: number } | undefined
  isLoading: boolean
  error: unknown
}

const mockBatchApprove = vi.fn()

vi.mock('@/lib/hooks/admin/useAdminShows', () => ({
  usePendingShows: () => mockPending,
  useRejectedShows: () => mockRejected,
  useBatchApproveShows: () => ({ mutate: mockBatchApprove, isPending: false }),
}))

vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({ user: { is_admin: true } }),
}))

vi.mock('@/components/admin', () => ({
  AdminEmptyState: ({ title }: { title: string }) => <h3>{title}</h3>,
}))

vi.mock('@/features/shows/admin', () => ({
  PendingShowCard: ({ show }: { show: { id: number } }) => (
    <div data-testid="pending-show-card">{show.id}</div>
  ),
  RejectedShowCard: ({ show }: { show: { id: number } }) => (
    <div data-testid="rejected-show-card">{show.id}</div>
  ),
  BatchRejectDialog: (): null => null,
}))

describe('PendingShowsPage (app/admin/pending-shows)', () => {
  beforeEach(() => {
    mockBatchApprove.mockClear()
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

  it('selects only the shows the venue filter leaves on screen', async () => {
    const user = userEvent.setup()
    mockPending = {
      data: {
        shows: [
          { id: 1, venues: [{ name: 'Rebel Lounge' }] },
          { id: 2, venues: [{ name: 'Valley Bar' }] },
          { id: 3, venues: [{ name: 'Valley Bar' }] },
        ],
        total: 3,
      },
      isLoading: false,
      error: null,
    }
    render(<PendingShowsPage />)

    await user.selectOptions(screen.getByRole('combobox'), 'Valley Bar')
    await user.click(screen.getByRole('checkbox', { name: 'Select all shows' }))
    expect(screen.getByText('2 of 2 selected')).toBeInTheDocument()

    fireEvent.keyDown(window, { key: 'a' })
    expect(mockBatchApprove).toHaveBeenCalledWith([2, 3], expect.anything())
  })
})
