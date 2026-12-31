'use client'

import { Loader2, ScrollText, Inbox } from 'lucide-react'
import { useAuditLogs } from '@/lib/hooks/admin/useAdminAuditLogs'
import { AuditLogEntry } from '@/app/admin/audit-log/_components/AuditLogEntry'
import { AdminEmptyState } from '@/components/admin'
import { ListPagination } from '@/components/shared/ListPagination'
import { formatCount } from '@/components/shared/paginationChrome'
import { useAdminListAddress } from '@/lib/hooks/admin/useAdminListAddress'
import { useLastPageRedirect } from '@/lib/hooks/common/useListPage'

export default function AdminAuditLogPage() {
  const { page, offset, pageHref } = useAdminListAddress()
  const list = useAuditLogs({ offset })
  const { data, isLoading, isPlaceholderData, error } = list
  const pastTheEnd = useLastPageRedirect(page, list, pageHref)

  if (isLoading || pastTheEnd) {
    return (
      <div className="flex items-center justify-center py-12">
        <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" />
      </div>
    )
  }

  if (error) {
    return (
      <div className="rounded-lg border border-destructive/50 bg-destructive/10 p-4 text-center">
        <p className="text-destructive">
          {error instanceof Error
            ? error.message
            : 'Failed to load audit logs. Please try again.'}
        </p>
      </div>
    )
  }

  const logs = data?.logs || []
  const total = data?.total ?? 0

  if (logs.length === 0) {
    return (
      <AdminEmptyState
        icon={Inbox}
        title="No Audit Logs"
        message="Admin actions will be recorded here. Approve a show, verify a venue, or resolve a report to see entries appear."
      />
    )
  }

  return (
    <div className={isPlaceholderData ? 'opacity-60 transition-opacity duration-75' : 'transition-opacity duration-75'}>
      <div className="mb-4 flex items-center gap-2 text-sm text-muted-foreground">
        <ScrollText className="h-4 w-4" />
        <span className="tabular-nums">
          {formatCount(total)} audit log entr{total !== 1 ? 'ies' : 'y'}
        </span>
      </div>

      <div className="space-y-2">
        {logs.map(entry => (
          <AuditLogEntry key={entry.id} entry={entry} />
        ))}
      </div>

      <ListPagination
        page={page}
        total={total}
        pageHref={pageHref}
        ariaLabel="Audit log pagination"
        previousLabel="Previous"
        nextLabel="Next"
      />
    </div>
  )
}
