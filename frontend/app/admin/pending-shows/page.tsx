'use client'

import { useState, useCallback, useEffect, useMemo } from 'react'
import { Clock, Loader2, Inbox, XCircle, CheckCircle, Filter } from 'lucide-react'
import {
  usePendingShows,
  usePendingShowFilters,
  useRejectedShows,
  useBatchApproveShows,
} from '@/lib/hooks/admin/useAdminShows'
import { AdminEmptyState } from '@/components/admin'
import {
  PendingShowCard,
  RejectedShowCard,
  BatchRejectDialog,
} from '@/features/shows/admin'
import { useAuthContext } from '@/lib/context/AuthContext'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { ListPagination } from '@/components/shared/ListPagination'
import { formatCount } from '@/components/shared/paginationChrome'
import { useAdminListAddress } from '@/lib/hooks/admin/useAdminListAddress'
import { useLastPageRedirect } from '@/lib/hooks/common/useListPage'
import { formatLocation } from '@/lib/formatLocation'
import type { PendingShowFilterOptions } from '@/features/shows'

type ShowView = 'pending' | 'rejected'

const SETTLED_CLASS = 'transition-opacity duration-75'
const UPDATING_CLASS = `opacity-60 ${SETTLED_CLASS}`

const SOURCE_LABELS = { discovery: 'Discovery', user: 'User submitted' } as const
type ShowSource = keyof typeof SOURCE_LABELS

const isShowSource = (value: string | null): value is ShowSource =>
  value !== null && Object.hasOwn(SOURCE_LABELS, value)

/** Menu entries by venue id. Venues that share a name also show their city. */
function venueMenuOptions(venues: PendingShowFilterOptions['venues']) {
  const nameKey = (name: string) => name.trim().toLowerCase()
  const uses = new Map<string, number>()
  for (const { name } of venues) {
    uses.set(nameKey(name), (uses.get(nameKey(name)) ?? 0) + 1)
  }
  return venues.map(({ id, name, city, state }) => ({
    value: String(id),
    label:
      uses.get(nameKey(name)) === 1
        ? name
        : `${name} (${formatLocation({ city, state })})`,
  }))
}

const FILTER_SELECT_CLASS =
  'h-8 max-w-full rounded-md border border-input bg-transparent px-2 py-1 text-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring'

/** The source and venue menus over the pending queue. */
function PendingShowFilterBar({
  options,
  source,
  venue,
  onChange,
}: {
  options: PendingShowFilterOptions | undefined
  source: ShowSource | undefined
  /** A venue id, or empty for every venue. */
  venue: string
  onChange: (filters: { source?: string; venue?: string }) => void
}) {
  const sources = options?.sources ?? []
  const venues = venueMenuOptions(options?.venues ?? [])
  // Handling the last show at the chosen venue takes the venue off the menu
  // while it still filters the list, so the choice stays listed.
  const [chosenVenue, setChosenVenue] = useState({ value: '', label: '' })
  const listedVenue = venues.find(option => option.value === venue)
  if (
    listedVenue &&
    (listedVenue.value !== chosenVenue.value || listedVenue.label !== chosenVenue.label)
  ) {
    setChosenVenue(listedVenue)
  }
  if (venue && !listedVenue) {
    venues.unshift({
      value: venue,
      label: chosenVenue.value === venue ? chosenVenue.label : venue,
    })
  }

  const showSources = !!source || sources.length > 1
  const showVenues = !!options && (!!venue || venues.length > 1)
  const hasFilters = !!source || !!venue
  if (!showSources && !showVenues && !hasFilters) return null

  return (
    <div className="flex flex-wrap items-center gap-3 rounded-lg border border-border bg-card/50 p-3">
      <Filter className="h-4 w-4 text-muted-foreground" />
      {showSources && (
        <select
          aria-label="Filter by source"
          value={source ?? ''}
          onChange={e => onChange({ source: e.target.value })}
          className={FILTER_SELECT_CLASS}
        >
          <option value="">All sources</option>
          {Object.entries(SOURCE_LABELS)
            .filter(([value]) => value === source || sources.includes(value))
            .map(([value, label]) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
        </select>
      )}
      {showVenues && (
        <select
          aria-label="Filter by venue"
          value={venue}
          onChange={e => onChange({ venue: e.target.value })}
          className={FILTER_SELECT_CLASS}
        >
          <option value="">All venues</option>
          {venues.map(({ value, label }) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </select>
      )}
      {hasFilters && (
        <button
          onClick={() => onChange({ source: '', venue: '' })}
          className="text-xs text-muted-foreground hover:text-foreground underline"
        >
          Clear filters
        </button>
      )}
    </div>
  )
}

export default function PendingShowsPage() {
  const { page, offset, pageHref, searchParams, setFilters } = useAdminListAddress()
  const view: ShowView =
    searchParams.get('view') === 'rejected' ? 'rejected' : 'pending'
  const sourceParam = searchParams.get('source')
  const sourceFilter = isShowSource(sourceParam) ? sourceParam : undefined
  const venueParam = searchParams.get('venue') ?? ''
  const venueFilter = /^[1-9]\d{0,8}$/.test(venueParam) ? venueParam : ''
  const hasFilters = !!sourceFilter || !!venueFilter

  const showView = (next: ShowView) =>
    setFilters({ view: next === 'rejected' ? next : '' })

  const [pickedIds, setPickedIds] = useState<Set<number>>(new Set())
  const [showBatchRejectDialog, setShowBatchRejectDialog] = useState(false)
  const [quickRejectIds, setQuickRejectIds] = useState<number[]>([])
  const [showQuickRejectDialog, setShowQuickRejectDialog] = useState(false)

  // A selection belongs to the list it was made on. React 19.2: adjust state
  // during render via the canonical previous-value-guard idiom instead of a
  // cascading effect.
  const listKey = `${view}|${sourceFilter ?? ''}|${venueFilter}|${page}`
  const [prevListKey, setPrevListKey] = useState(listKey)
  if (listKey !== prevListKey) {
    setPrevListKey(listKey)
    setPickedIds(new Set())
  }

  const { user } = useAuthContext()
  const isAdmin = !!user?.is_admin
  const showsPending = isAdmin && view === 'pending'
  const pendingList = usePendingShows({
    enabled: showsPending,
    source: sourceFilter,
    venueId: venueFilter ? Number(venueFilter) : undefined,
    offset: view === 'pending' ? offset : 0,
  })
  const rejectedList = useRejectedShows({
    enabled: isAdmin,
    offset: view === 'rejected' ? offset : 0,
  })
  const { data: pendingData, error: pendingError } = pendingList
  const { data: rejectedData, error: rejectedError } = rejectedList

  // The whole queue's first page, for the tab's count: the list's own total
  // follows the filters. The admin navigation already holds this query.
  const { data: queueData } = usePendingShows({ enabled: isAdmin })
  const { data: filterOptions } = usePendingShowFilters({ enabled: showsPending })

  const activeList = view === 'pending' ? pendingList : rejectedList
  const pastTheEnd = useLastPageRedirect(page, activeList, pageHref)
  const isLoading = activeList.isLoading || pastTheEnd
  const isUpdating = activeList.isPlaceholderData
  const error = activeList.error

  const batchApproveMutation = useBatchApproveShows()

  const shows = pendingData?.shows ?? []
  const pendingTotal = pendingData?.total ?? 0
  // While a filter change is read, the rows on screen still answer the last one.
  const nothingFound = pendingTotal === 0 && !isUpdating
  const queueIsEmpty = nothingFound && (!hasFilters || queueData?.total === 0)

  // Only a row on screen can be acted on: a refetch may have moved a picked
  // show off this page.
  const selectedIds = useMemo(
    () =>
      new Set(
        pendingData?.shows.map(show => show.id).filter(id => pickedIds.has(id))
      ),
    [pendingData, pickedIds]
  )

  // Selection helpers
  const toggleSelect = useCallback((id: number, selected: boolean) => {
    setPickedIds(prev => {
      const next = new Set(prev)
      if (selected) {
        next.add(id)
      } else {
        next.delete(id)
      }
      return next
    })
  }, [])

  const selectAll = () => {
    setPickedIds(new Set(shows.map(s => s.id)))
  }

  const selectNone = useCallback(() => {
    setPickedIds(new Set())
  }, [])

  const allSelected = shows.length > 0 && selectedIds.size === shows.length
  const someSelected = selectedIds.size > 0
  const selectedCount = selectedIds.size

  // Batch approve
  const handleBatchApprove = useCallback(() => {
    if (selectedIds.size === 0) return
    const sentIds = Array.from(selectedIds)
    batchApproveMutation.mutate(sentIds, {
      // Only what was sent: the admin may have paged on and picked more.
      onSuccess: () =>
        setPickedIds(prev => {
          const next = new Set(prev)
          for (const id of sentIds) next.delete(id)
          return next
        }),
    })
  }, [selectedIds, batchApproveMutation])

  // Quick reject (not music) for a single show
  const handleQuickRejectNotMusic = useCallback((showId: number) => {
    setQuickRejectIds([showId])
    setShowQuickRejectDialog(true)
  }, [])

  // Keyboard shortcuts
  useEffect(() => {
    if (view !== 'pending') return

    const handler = (e: KeyboardEvent) => {
      // Don't trigger in inputs/textareas
      const tag = (e.target as HTMLElement)?.tagName
      if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return

      if (e.key === 'a' && !e.metaKey && !e.ctrlKey && selectedCount > 0) {
        e.preventDefault()
        handleBatchApprove()
      } else if (e.key === 'r' && !e.metaKey && !e.ctrlKey && selectedCount > 0) {
        e.preventDefault()
        setShowBatchRejectDialog(true)
      }
    }

    window.addEventListener('keydown', handler)
    return () => window.removeEventListener('keydown', handler)
  }, [view, selectedCount, handleBatchApprove])

  return (
    <div className="space-y-4">
      <div className="mb-6">
        <h2 className="text-xl font-semibold flex items-center gap-2">
          <Clock className="h-5 w-5" />
          Show Review
        </h2>
        <p className="text-sm text-muted-foreground mt-1">
          Review and approve or reject pending shows.
        </p>
      </div>

      {/* View toggle */}
      <div className="flex gap-1 rounded-lg border border-border bg-muted/50 p-1 w-fit">
        <button
          onClick={() => showView('pending')}
          className={`flex items-center gap-1.5 rounded-md px-3 py-1.5 text-sm font-medium transition-colors ${
            view === 'pending'
              ? 'bg-background text-foreground shadow-sm'
              : 'text-muted-foreground hover:text-foreground'
          }`}
        >
          <Clock className="h-3.5 w-3.5" />
          Pending
          {queueData?.total !== undefined && queueData.total > 0 && (
            <span className="rounded-full bg-amber-500 px-1.5 py-0.5 text-xs font-medium text-white leading-none tabular-nums">
              {formatCount(queueData.total)}
            </span>
          )}
        </button>
        <button
          onClick={() => showView('rejected')}
          className={`flex items-center gap-1.5 rounded-md px-3 py-1.5 text-sm font-medium transition-colors ${
            view === 'rejected'
              ? 'bg-background text-foreground shadow-sm'
              : 'text-muted-foreground hover:text-foreground'
          }`}
        >
          <XCircle className="h-3.5 w-3.5" />
          Rejected
          {rejectedData?.total !== undefined && rejectedData.total > 0 && (
            <span className="rounded-full bg-muted-foreground/20 px-1.5 py-0.5 text-xs font-medium leading-none tabular-nums">
              {formatCount(rejectedData.total)}
            </span>
          )}
        </button>
      </div>

      {isLoading && (
        <div className="flex items-center justify-center py-12">
          <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" />
        </div>
      )}

      {error && (
        <div className="rounded-lg border border-destructive/50 bg-destructive/10 p-4 text-center text-destructive">
          Failed to load shows. Please try again.
        </div>
      )}

      {/* Pending view */}
      {view === 'pending' && pendingData && !isLoading && !pendingError && (
        <>
          {queueIsEmpty ? (
            <AdminEmptyState
              icon={Inbox}
              title="No Pending Shows"
              message="All show submissions have been reviewed. Check back later for new submissions."
            />
          ) : (
            <div className={isUpdating ? UPDATING_CLASS : SETTLED_CLASS}>
              <div className="space-y-4">
                <PendingShowFilterBar
                  options={filterOptions}
                  source={sourceFilter}
                  venue={venueFilter}
                  onChange={setFilters}
                />

                {/* Batch action bar */}
                <div className="flex items-center justify-between gap-4">
                  <div className="flex items-center gap-3">
                    <Checkbox
                      checked={allSelected}
                      onCheckedChange={checked => {
                        if (checked) selectAll()
                        else selectNone()
                      }}
                      aria-label="Select all shows"
                    />
                    <p className="text-sm text-muted-foreground tabular-nums">
                      {someSelected
                        ? `${selectedCount} of ${shows.length} selected`
                        : `${formatCount(pendingTotal)} pending ${pendingTotal === 1 ? 'show' : 'shows'}`}
                    </p>
                  </div>

                  {someSelected && (
                    <div className="flex items-center gap-2">
                      <Button
                        size="sm"
                        className="gap-1.5"
                        onClick={handleBatchApprove}
                        disabled={batchApproveMutation.isPending}
                      >
                        {batchApproveMutation.isPending ? (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        ) : (
                          <CheckCircle className="h-3.5 w-3.5" />
                        )}
                        Approve ({selectedCount})
                        <kbd className="ml-1 hidden sm:inline rounded border border-border bg-muted px-1 py-0.5 text-xs text-muted-foreground">
                          A
                        </kbd>
                      </Button>
                      <Button
                        variant="outline"
                        size="sm"
                        className="gap-1.5 text-destructive hover:text-destructive"
                        onClick={() => setShowBatchRejectDialog(true)}
                      >
                        <XCircle className="h-3.5 w-3.5" />
                        Reject ({selectedCount})
                        <kbd className="ml-1 hidden sm:inline rounded border border-border bg-muted px-1 py-0.5 text-xs text-muted-foreground">
                          R
                        </kbd>
                      </Button>
                    </div>
                  )}
                </div>

                {/* Show cards */}
                {shows.map(show => (
                  <PendingShowCard
                    key={show.id}
                    show={show}
                    selected={selectedIds.has(show.id)}
                    onSelectChange={checked => toggleSelect(show.id, checked)}
                    onQuickRejectNotMusic={handleQuickRejectNotMusic}
                  />
                ))}

                {nothingFound && (
                  <div className="rounded-lg border border-border bg-card/50 p-6 text-center">
                    <p className="text-sm text-muted-foreground">
                      No shows match the current filters.
                    </p>
                  </div>
                )}
              </div>
              <ListPagination
                page={page}
                total={pendingTotal}
                pageHref={pageHref}
                ariaLabel="Pending shows pagination"
                previousLabel="Previous"
                nextLabel="Next"
              />
            </div>
          )}
        </>
      )}

      {/* Rejected view */}
      {view === 'rejected' && rejectedData && !isLoading && !rejectedError && (
        <>
          {rejectedData.shows.length === 0 ? (
            <AdminEmptyState
              icon={Inbox}
              title="No Rejected Shows"
              message="No shows have been rejected yet."
            />
          ) : (
            <div className={isUpdating ? UPDATING_CLASS : SETTLED_CLASS}>
              <div className="space-y-2">
                <p className="text-sm text-muted-foreground tabular-nums">
                  {formatCount(rejectedData.total)} rejected{' '}
                  {rejectedData.total === 1 ? 'show' : 'shows'}
                </p>
                {rejectedData.shows.map(show => (
                  <RejectedShowCard key={show.id} show={show} />
                ))}
              </div>
              <ListPagination
                page={page}
                total={rejectedData.total}
                pageHref={pageHref}
                ariaLabel="Rejected shows pagination"
                previousLabel="Previous"
                nextLabel="Next"
              />
            </div>
          )}
        </>
      )}

      {/* Batch reject dialog */}
      <BatchRejectDialog
        showIds={Array.from(selectedIds)}
        open={showBatchRejectDialog}
        onOpenChange={setShowBatchRejectDialog}
        onSuccess={() => setPickedIds(new Set())}
      />

      {/* Quick reject (not music) dialog */}
      <BatchRejectDialog
        showIds={quickRejectIds}
        open={showQuickRejectDialog}
        onOpenChange={setShowQuickRejectDialog}
        defaultCategory="non_music"
        defaultReason="Not a music event"
      />
    </div>
  )
}
