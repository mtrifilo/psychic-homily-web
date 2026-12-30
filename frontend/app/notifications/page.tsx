'use client'

/**
 * /notifications — full inbox page (PSY-595).
 *
 * Sibling surface to the header bell popover (`NotificationBell`).
 * Reuses `NotificationList`, so row rendering stays identical. It does NOT
 * share the bell's cache entry: `useNotificationInbox` reads 50 rows and adds
 * 50 with each [Load more], under its own key with its own poll. That is the
 * intended trade for a full inbox. See NOTIFICATION_LOG_SHARED_LIMIT, which
 * every surface that only wants the COUNT must stay on.
 *
 * Mark-read policy (PSY-1513, reverses PSY-1018's view-clears-count):
 * mounting this page marks NOTHING read. A row is marked read when the
 * reader follows a link in it or uses its [mark read] affordance; a venue
 * alert's list control marks nothing read. The explicit [Catch up]
 * affordance clears everything via the mark-all endpoint.
 *
 * Layout per Figma 1132:12 States A (light) / E (dark): unread-first
 * workbench with an [unread]/[all] view toggle. The default unread view
 * shows unread rows in a card followed by a dimmed "EARLIER" section of
 * already-read rows; [all] shows the interleaved history.
 *
 * Arrival (Figma 2349:1895): a URL fragment built by `notificationArrivalHref`
 * names one venue alert row. If that row is among the rows loaded here, it
 * opens its show list and, once per arrival, scrolls into view and takes
 * focus. If it is not, the page asks once for fresh rows and otherwise
 * renders as it would without the fragment. The fragment never reaches the
 * server, so the server render is the same with or without it.
 */

import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Loader2 } from 'lucide-react'
import { useAuthRouteGuard } from '@/lib/hooks/common/useAuthRouteGuard'
import { useUrlHash } from '@/lib/hooks/common/useUrlHash'
import { cn } from '@/lib/utils'
import { anyCommentsEnabled } from '@/lib/featureSwitches'
import { BracketLink } from '@/components/shared/BracketLink'
import {
  arrivalNotificationId,
  EarlierDivider,
  NoNotificationsYet,
  NotificationList,
  partitionNotificationsByRead,
  useMarkNotificationsRead,
  useShowListChoices,
  useNotificationInbox,
} from '@/features/notifications'
import type { NotificationLogEntry } from '@/features/notifications'
import { focusListRow } from '@/components/shared/focusListRow'
import { InlineErrorBanner } from '@/components/shared/InlineErrorBanner'

type InboxView = 'unread' | 'all'

/** Reads one press of [Load more] makes when mark-reads keep dropping them. */
const LOAD_MORE_ATTEMPTS = 3

// `overflow-clip`, not `overflow-hidden`: both clip the rows to the rounded
// corners, but `hidden` makes the card a scroll container, and scrolling the
// arrival row into view then spends its scroll margin inside the card and
// leaves the row's first line under the sticky top bar.
const INBOX_CARD_CLASS = 'overflow-clip rounded-lg border border-border/50 bg-card'

// The Navigation API gives each history entry a key that stays the same when
// the reader leaves the entry and comes back to it. Where the browser has no
// such API, every entry reads as this one. The DOM typings in use describe
// the entry but not `window.navigation`.
const UNNAMED_HISTORY_ENTRY = ''
type WindowWithNavigation = Window & {
  navigation?: { currentEntry: NavigationHistoryEntry | null }
}
const currentHistoryEntryKey = (): string =>
  (window as WindowWithNavigation).navigation?.currentEntry?.key ??
  UNNAMED_HISTORY_ENTRY

export default function NotificationInboxPage() {
  const gate = useAuthRouteGuard('redirect')
  const {
    data,
    isLoading,
    isLoadingError,
    error,
    refetch,
    isFetching,
    hasNextPage,
    fetchNextPage,
    isFetchNextPageError,
    errorUpdateCount,
  } = useNotificationInbox()
  const markRead = useMarkNotificationsRead()
  const [view, setView] = useState<InboxView>('unread')
  const arrivalEntryId = arrivalNotificationId(useUrlHash())
  // Shared by every list on the page, so a row keeps its list open or closed
  // when the view switches or when it is marked read and moves to the Earlier
  // group. The router keeps this page mounted but hidden when the reader
  // leaves, so the choices also last across a return.
  const showListChoices = useShowListChoices()
  const forgetShowListChoice = showListChoices.forget
  // The arrival row scrolls into view and takes focus once per arrival. The
  // fragment stays in the address bar, and the row's effect runs again when
  // the row remounts and when the hidden page is shown again; none of those
  // may pull the page and focus back. An arrival is told from a return by
  // its history entry: following a link makes a new entry, back or forward
  // returns to one already recorded here and leaves the page as the reader
  // left it. Read and written only when a row's effect asks, so a ref.
  const broughtArrivals = useRef(new Map<string, number>())
  const claimArrivalReveal = useCallback(
    (entryId: number) => {
      // When a hidden page is shown again, a row's effect can run with the
      // arrival of the page's last render. The address is already written by
      // then, so it decides.
      if (arrivalNotificationId(window.location.hash) !== entryId) return false
      const historyEntry = currentHistoryEntryKey()
      if (broughtArrivals.current.get(historyEntry) === entryId) return false
      broughtArrivals.current.set(historyEntry, entryId)
      // An arrival opens the list, whatever the reader chose before.
      forgetShowListChoice(entryId)
      return true
    },
    [forgetShowListChoice]
  )
  // An entry the browser cannot name is not recognised on return. Its record
  // lasts only until the page is hidden or unmounts (both run effect
  // cleanups), and every return to it counts as an arrival.
  useEffect(() => {
    const brought = broughtArrivals.current
    return () => {
      brought.delete(UNNAMED_HISTORY_ENTRY)
    }
  }, [])

  const unreadCount = data?.unread_count ?? 0
  const entries = data?.notifications ?? []
  const { unread, read } = partitionNotificationsByRead(entries)

  // The link that names a row can be newer than the rows cached here: the
  // surface it was followed from reads its own list, and following it marks
  // nothing read, so nothing else refreshes this one. Ask for fresh rows, once
  // per arrival, when the named row is not among them.
  const arrivalRowMissing =
    arrivalEntryId !== null &&
    data != null &&
    !entries.some(entry => entry.id === arrivalEntryId)
  const refreshedForArrival = useRef<string | null>(null)
  useEffect(() => {
    if (!arrivalRowMissing) return
    // As in `claimArrivalReveal`: shown again, the page can still hold the
    // arrival of its last render, and the address decides.
    if (arrivalNotificationId(window.location.hash) !== arrivalEntryId) return
    const arrival = `${currentHistoryEntryKey()}#${arrivalEntryId}`
    if (refreshedForArrival.current === arrival) return
    refreshedForArrival.current = arrival
    // Joins a fetch already under way instead of restarting it.
    void refetch({ cancelRefetch: false })
  }, [arrivalRowMissing, arrivalEntryId, refetch])

  // The last list on the page is the one [Load more] sits under.
  const lastListEntries = view === 'all' ? entries : read.length > 0 ? read : unread
  const lastListRef = useRef<HTMLDivElement>(null)
  const loadMoreRef = useRef<HTMLDivElement>(null)
  // The rows held when more were asked for, until the new ones are on screen.
  const idsBeforeLoad = useRef<Set<number> | null>(null)
  const [isLoadingMore, setIsLoadingMore] = useState(false)
  // A mark-read reads the loaded pages again, and the log runs one read at a
  // time: a load started over that read would drop it and leave read rows
  // shown as unread, and a mark-read drops a load that is running. So a load
  // lets the read finish first, and one that was dropped is asked for again.
  const loadMore = async () => {
    if (isLoadingMore) return
    setIsLoadingMore(true)
    let held = entries
    let errorsSeen = errorUpdateCount
    let readRunning = isFetching
    for (let attempt = 0; attempt < LOAD_MORE_ATTEMPTS; attempt++) {
      if (readRunning) {
        const reread = await refetch({ cancelRefetch: false })
        held = reread.data?.notifications ?? held
        errorsSeen = reread.errorUpdateCount
      }
      idsBeforeLoad.current = new Set(held.map(entry => entry.id))
      const result = await fetchNextPage()
      if ((result.data?.notifications.length ?? 0) > held.length) break
      // Rows the poll brings later are not the ones asked for here.
      idsBeforeLoad.current = null
      // A dropped load goes back to the state before it, which can be the
      // error of an earlier one: only a new error is this load's own.
      if (result.errorUpdateCount > errorsSeen || !result.hasNextPage) break
      readRunning = true
    }
    setIsLoadingMore(false)
  }
  // A keyboard reader goes on at the first new row above the control, which
  // has moved below all of them or is gone. In the unread view the new rows
  // can all join the unread group further up; then focus stays on the control,
  // or moves to the row above it when the control is gone.
  useLayoutEffect(() => {
    const before = idsBeforeLoad.current
    if (before === null || entries.length <= before.size) return
    idsBeforeLoad.current = null
    // A reader who moved on while the rows loaded keeps their place.
    const active = document.activeElement
    if (active && active !== document.body && !loadMoreRef.current?.contains(active)) return
    const list = lastListRef.current?.querySelector('ul') ?? null
    const firstNew = lastListEntries.findIndex(entry => !before.has(entry.id))
    if (firstNew !== -1) focusListRow(list, firstNew)
    else if (!loadMoreRef.current) focusListRow(list, lastListEntries.length - 1)
  })

  // An empty loaded list means nothing has ever arrived, which is a different
  // empty state from everything-read (rows exist, none unread).
  const neverReceived = data != null && entries.length === 0

  // Only 'loading' and 'ready' reach here: 'redirect' mode throws.
  if (gate !== 'ready') {
    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <Loader2 className="h-8 w-8 animate-spin text-muted-foreground" />
      </div>
    )
  }

  const handleMarkRowRead = (entry: NotificationLogEntry) => {
    if (entry.read_at == null) {
      markRead.mutate([entry.id])
    }
  }

  return (
    <div className="container mx-auto max-w-3xl px-4 py-6">
      <div className="mb-4 flex items-end justify-between gap-2">
        <div>
          <h1 className="text-2xl font-semibold">
            Notifications
            {unreadCount > 0 && (
              <span className="ml-2 align-middle font-data text-xs font-normal text-link">
                {unreadCount} unread
              </span>
            )}
          </h1>
          {/* Names what actually lands here. PSY-1896 put artist show alerts
              in this inbox, so an inventory that lists only custom alerts now
              omits the follow-driven alert type that works. */}
          <p className="mt-1 text-sm text-muted-foreground">
            {anyCommentsEnabled()
              ? 'Comment replies, mentions, shows from artists and scenes you follow, and matches from your custom alerts.'
              : 'Shows from artists and scenes you follow, and matches from your custom alerts.'}
          </p>
        </div>
        <BracketLink
          label="Custom alerts"
          href="/settings/notification-filters"
          className="font-data text-xs"
        />
      </div>

      <div className="mb-4 flex items-center justify-between gap-2 border-y border-border/50 py-2">
        <div className="flex items-center gap-2">
          <BracketLink
            label="unread"
            onClick={() => setView('unread')}
            active={view === 'unread'}
            className={cn('font-data text-xs', view === 'unread' && 'text-link')}
            ariaLabel="Show unread notifications first"
          />
          <BracketLink
            label="all"
            onClick={() => setView('all')}
            active={view === 'all'}
            className={cn('font-data text-xs', view === 'all' && 'text-link')}
            ariaLabel="Show all notifications interleaved"
          />
        </div>
        {unreadCount > 0 && (
          <BracketLink
            label="Catch up ✓"
            onClick={() => markRead.mutate(undefined)}
            disabled={markRead.isPending}
            className="font-data text-xs"
            ariaLabel="Catch up — mark all notifications read"
          />
        )}
      </div>

      {markRead.isError && (
        <div className="mb-4">
          <InlineErrorBanner>
            Couldn&apos;t mark notifications read.{' '}
            {markRead.error instanceof Error ? markRead.error.message : ''}
          </InlineErrorBanner>
        </div>
      )}

      {isLoadingError ? (
        <InlineErrorBanner variant="queryFallback">
          Couldn&apos;t load your notifications.{' '}
          {error instanceof Error ? error.message : ''}
        </InlineErrorBanner>
      ) : isLoading ? (
        <div className="flex h-40 items-center justify-center">
          <Loader2 className="h-6 w-6 animate-spin text-muted-foreground" />
        </div>
      ) : neverReceived ? (
        <NoNotificationsYet variant="page" />
      ) : view === 'all' ? (
        <div ref={lastListRef} className={INBOX_CARD_CLASS}>
          <NotificationList
            entries={entries}
            variant="page"
            onItemClick={handleMarkRowRead}
            onMarkRead={handleMarkRowRead}
            arrivalEntryId={arrivalEntryId}
            showListChoices={showListChoices}
            claimArrivalReveal={claimArrivalReveal}
          />
        </div>
      ) : (
        <>
          {unread.length > 0 ? (
            <div
              ref={read.length === 0 ? lastListRef : undefined}
              className={INBOX_CARD_CLASS}
            >
              <NotificationList
                entries={unread}
                variant="page"
                onItemClick={handleMarkRowRead}
                onMarkRead={handleMarkRowRead}
                arrivalEntryId={arrivalEntryId}
                showListChoices={showListChoices}
                claimArrivalReveal={claimArrivalReveal}
              />
            </div>
          ) : (
            // Not while the unread rows are older than the loaded ones. The
            // page-variant empty state carries its own dashed framing, so it
            // renders outside the card and isn't double-bordered.
            unreadCount === 0 && <NotificationList entries={[]} variant="page" />
          )}
          {read.length > 0 && (
            <>
              <EarlierDivider className="mb-2 mt-6" />
              <div ref={lastListRef} className={INBOX_CARD_CLASS}>
                <NotificationList
                  entries={read}
                  variant="page"
                  onItemClick={handleMarkRowRead}
                  dimmed
                  arrivalEntryId={arrivalEntryId}
                  showListChoices={showListChoices}
                  claimArrivalReveal={claimArrivalReveal}
                />
              </div>
            </>
          )}
        </>
      )}

      {hasNextPage && (
        <div
          ref={loadMoreRef}
          className="mt-2 flex min-h-11 flex-wrap items-center gap-x-3 sm:mt-2.5 sm:min-h-0"
        >
          <BracketLink
            label={isLoadingMore ? 'Loading…' : 'Load more'}
            // Stays focusable through its own load, so a keyboard reader's
            // place survives the wait and a failure.
            aria-disabled={isLoadingMore || undefined}
            onClick={loadMore}
            className={cn(
              'min-h-11 items-center sm:min-h-0',
              isLoadingMore && 'opacity-50'
            )}
          />
          <span role="status" className="font-data text-xs text-destructive">
            {isFetchNextPageError && !isLoadingMore
              ? "Couldn't load more. Try again."
              : null}
          </span>
        </div>
      )}
    </div>
  )
}
