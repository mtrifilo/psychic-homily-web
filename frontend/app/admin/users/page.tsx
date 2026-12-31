'use client'

import { useState } from 'react'
import { useRouter } from 'next/navigation'
import { Loader2, Users, Inbox, Search } from 'lucide-react'
import { useAdminUsers } from '@/lib/hooks/admin/useAdminUsers'
import { AdminUserCard } from '@/app/admin/users/_components/AdminUserCard'
import { AdminEmptyState } from '@/components/admin'
import { Input } from '@/components/ui/input'
import { ListPagination } from '@/components/shared/ListPagination'
import { formatCount, LIST_PAGE_SIZE } from '@/components/shared/paginationChrome'
import { useAdminListAddress } from '@/lib/hooks/admin/useAdminListAddress'
import { useLastPageRedirect } from '@/lib/hooks/common/useListPage'
import { useDismissTimer } from '@/lib/hooks/common/useDismissTimer'

const SEARCH_DEBOUNCE_MS = 300

export default function AdminUsersPage() {
  const [searchInput, setSearchInput] = useState('')
  const router = useRouter()
  const { page: addressPage, pageHref } = useAdminListAddress()

  // The term stays out of the address: it is often an email address. The page
  // is in the address, so a new term lands a moment before the address is back
  // on page one, and `leavingPage` reads as page one until then.
  const [search, setSearch] = useState<{ term: string; leavingPage: number | null }>({
    term: '',
    leavingPage: null,
  })
  if (search.leavingPage !== null && search.leavingPage !== addressPage) {
    setSearch({ ...search, leavingPage: null })
  }
  const page = search.leavingPage === addressPage ? 1 : addressPage

  const { schedule: scheduleSearch } = useDismissTimer(() => {
    if (searchInput === search.term) return
    setSearch({
      term: searchInput,
      leavingPage: addressPage > 1 ? addressPage : null,
    })
    if (addressPage > 1) router.replace(pageHref(1), { scroll: false })
  }, SEARCH_DEBOUNCE_MS)

  const handleSearchChange = (value: string) => {
    setSearchInput(value)
    scheduleSearch()
  }

  const list = useAdminUsers({
    search: search.term,
    offset: (page - 1) * LIST_PAGE_SIZE,
  })
  const { data, isLoading, isPlaceholderData, error } = list
  const pastTheEnd = useLastPageRedirect(page, list, pageHref)

  if (isLoading || pastTheEnd) {
    return (
      <div className="space-y-4">
        <div className="relative">
          <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            placeholder="Search by email or username..."
            value={searchInput}
            onChange={e => handleSearchChange(e.target.value)}
            className="pl-9"
          />
        </div>
        <div className="flex items-center justify-center py-12">
          <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" />
        </div>
      </div>
    )
  }

  if (error) {
    return (
      <div className="rounded-lg border border-destructive/50 bg-destructive/10 p-4 text-center">
        <p className="text-destructive">
          {error instanceof Error
            ? error.message
            : 'Failed to load users. Please try again.'}
        </p>
      </div>
    )
  }

  const users = data?.users || []
  const total = data?.total ?? 0

  return (
    <div className="space-y-4">
      {/* Search */}
      <div className="relative">
        <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
        <Input
          placeholder="Search by email or username..."
          value={searchInput}
          onChange={e => handleSearchChange(e.target.value)}
          className="pl-9"
        />
      </div>

      {users.length === 0 ? (
        <AdminEmptyState
          icon={Inbox}
          title="No Users Found"
          message={
            search.term
              ? `No users match "${search.term}". Try a different search.`
              : 'No users registered yet.'
          }
        />
      ) : (
        <div className={isPlaceholderData ? 'opacity-60 transition-opacity duration-75' : 'transition-opacity duration-75'}>
          <div className="mb-4 flex items-center gap-2 text-sm text-muted-foreground">
            <Users className="h-4 w-4" />
            <span className="tabular-nums">
              {formatCount(total)} user{total !== 1 ? 's' : ''}
              {search.term && ` matching "${search.term}"`}
            </span>
          </div>

          <div className="space-y-2">
            {users.map(user => (
              <AdminUserCard key={user.id} user={user} />
            ))}
          </div>

          <ListPagination
            page={page}
            total={total}
            pageHref={pageHref}
            ariaLabel="Users pagination"
            previousLabel="Previous"
            nextLabel="Next"
          />
        </div>
      )}
    </div>
  )
}
