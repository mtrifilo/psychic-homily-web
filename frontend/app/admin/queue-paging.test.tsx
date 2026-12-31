import { beforeEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen, within } from '@testing-library/react'
import AdminAuditLogPage from './audit-log/page'
import AdminReportsPage from './reports/page'
import UnverifiedVenuesPage from './unverified-venues/page'
import AdminUsersPage from './users/page'

const { replace, useList } = vi.hoisted(() => ({
  replace: vi.fn(),
  useList: vi.fn(),
}))
vi.mock('next/navigation', () => ({
  useRouter: () => ({ replace }),
  usePathname: () => '/admin',
  useSearchParams: () => new URLSearchParams(window.location.search),
}))

/** Moves the address without the spied history methods seeing it. */
const goTo = (query: string) =>
  History.prototype.replaceState.call(window.history, null, '', `/admin?${query}`)
vi.mock('@/lib/context/AuthContext', () => ({
  useAuthContext: () => ({ user: { is_admin: true } }),
}))
vi.mock('@/lib/hooks/admin/useAdminAuditLogs', () => ({ useAuditLogs: useList }))
vi.mock('@/lib/hooks/admin/useAdminReports', () => ({ usePendingReports: useList }))
vi.mock('@/lib/hooks/admin/useAdminUsers', () => ({ useAdminUsers: useList }))
vi.mock('@/lib/hooks/admin/useAdminVenues', () => ({
  useUnverifiedVenues: useList,
  useVerifyVenue: () => ({ mutate: vi.fn(), isPending: false }),
}))
vi.mock('@/features/shows/admin', () => ({ ShowReportCard: (): null => null }))
vi.mock('@/app/admin/audit-log/_components/AuditLogEntry', () => ({
  AuditLogEntry: (): null => null,
}))
vi.mock('@/app/admin/users/_components/AdminUserCard', () => ({
  AdminUserCard: (): null => null,
}))

/** One answer that fits every queue: each page reads its own row field. */
const answer = (rowCount: number, total: number) => {
  const rows = Array.from({ length: rowCount }, (_, id) => ({
    id,
    name: `Row ${id}`,
    created_at: '2026-12-12T00:00:00Z',
  }))
  useList.mockReturnValue({
    data: { logs: rows, reports: rows, users: rows, venues: rows, total },
    isLoading: false,
    isPlaceholderData: false,
    error: null,
  })
}

describe.each([
  ['audit-log', AdminAuditLogPage, 'Audit log pagination', '1,124 audit log entries'],
  ['reports', AdminReportsPage, 'Pending reports pagination', '1,124 pending reports requiring review'],
  ['unverified-venues', UnverifiedVenuesPage, 'Unverified venues pagination', '1,124 unverified venues awaiting review'],
  ['users', AdminUsersPage, 'Users pagination', '1,124 users'],
])('%s', (tab, Page, pagerName, countLine) => {
  beforeEach(() => {
    vi.clearAllMocks()
    goTo(`tab=${tab}&page=2`)
  })

  it('shows the page in the address, the true total and the way to the rest', () => {
    answer(2, 1124)
    render(<Page />)

    expect(useList).toHaveBeenLastCalledWith(expect.objectContaining({ offset: 50 }))
    expect(screen.getByText(countLine)).toBeInTheDocument()
    const pager = screen.getByRole('navigation', { name: pagerName })
    expect(within(pager).getAllByRole('link', { name: 'Next' })[0]).toHaveAttribute(
      'href',
      `/admin?tab=${tab}&page=3`
    )
    expect(within(pager).getAllByRole('link', { name: 'Previous' })[0]).toHaveAttribute(
      'href',
      `/admin?tab=${tab}`
    )
  })

  it('lands on the new last page when its own page is gone', () => {
    answer(0, 50)
    render(<Page />)
    expect(replace).toHaveBeenCalledExactlyOnceWith(`/admin?tab=${tab}`, { scroll: false })
    expect(screen.queryByRole('heading', { level: 3 })).not.toBeInTheDocument()
  })

  it('shows no control when everything fits on one page', () => {
    goTo(`tab=${tab}`)
    answer(2, 50)
    render(<Page />)
    expect(screen.queryByRole('navigation')).not.toBeInTheDocument()
  })
})

describe('users search', () => {
  it('names only the term the rows on screen answer', () => {
    vi.useFakeTimers()
    try {
      goTo('tab=users')
      answer(2, 437)
      const { rerender } = render(<AdminUsersPage />)
      const pending = { ...useList(), isPlaceholderData: true }
      useList.mockReturnValue(pending)
      fireEvent.change(screen.getByPlaceholderText('Search by email or username...'), {
        target: { value: 'marlow' },
      })
      act(() => vi.advanceTimersByTime(300))
      expect(screen.getByText('437 users')).toBeInTheDocument()

      useList.mockReturnValue({ ...pending, data: { users: [], total: 0 } })
      rerender(<AdminUsersPage />)
      expect(screen.queryByText('No Users Found')).not.toBeInTheDocument()

      answer(2, 2)
      rerender(<AdminUsersPage />)
      expect(screen.getByText('2 users matching "marlow"')).toBeInTheDocument()
    } finally {
      vi.useRealTimers()
    }
  })

  it('asks for page one of the new term before the address catches up', () => {
    vi.useFakeTimers()
    try {
      vi.clearAllMocks()
      goTo('tab=users&page=3')
      answer(2, 437)
      const { rerender } = render(<AdminUsersPage />)
      const box = screen.getByPlaceholderText('Search by email or username...')

      fireEvent.change(box, { target: { value: 'marlow' } })
      act(() => vi.advanceTimersByTime(300))

      expect(useList).toHaveBeenLastCalledWith({ search: 'marlow', offset: 0 })
      expect(useList).not.toHaveBeenCalledWith({ search: 'marlow', offset: 100 })
      // The term is often an email address, so it never reaches the address.
      expect(window.location.search).toBe('?tab=users')

      goTo('tab=users')
      rerender(<AdminUsersPage />)
      goTo('tab=users&page=3')
      rerender(<AdminUsersPage />)
      expect(useList).toHaveBeenLastCalledWith({ search: 'marlow', offset: 100 })
    } finally {
      vi.useRealTimers()
    }
  })
})
