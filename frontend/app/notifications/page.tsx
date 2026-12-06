'use client'

/**
 * /notifications — full inbox page (PSY-595).
 *
 * Sibling surface to the header bell popover (`NotificationBell`).
 * Reuses `useUserNotifications` and `NotificationList` so fetching and row
 * rendering stay identical. It does NOT share the bell's cache entry: the
 * query key is parameterized by {limit, offset} and this page deliberately
 * asks for 50 rows, so it is its own entry with its own poll. That is the
 * intended trade for a full inbox — see NOTIFICATION_LOG_SHARED_LIMIT, which
 * every surface that only wants the COUNT must stay on.
 *
 * Mark-read policy (PSY-1513, reverses PSY-1018's view-clears-count):
 * mounting this page marks NOTHING read. A row is marked read when
 * clicked (or via its [mark read] affordance); the explicit [Catch up]
 * affordance clears everything via the mark-all endpoint.
 *
 * Layout per Figma 1132:12 States A (light) / E (dark): unread-first
 * workbench with an [unread]/[all] view toggle. The default unread view
 * shows unread rows in a card followed by a dimmed "EARLIER" section of
 * already-read rows; [all] shows the interleaved history.
 *
 * Arrival (Figma 2349:1895): a URL fragment built by `notificationArrivalHref`
 * names one row. If that row is among the rows loaded here, it opens its show
 * list and, once per visit, scrolls into view and takes focus; otherwise the
 * page renders as it would without the fragment. The fragment never reaches
 * the server, so the server render is the same with or without it.
 */

import { useCallback, useEffect, useReducer, useRef, useState } from 'react'
import { Loader2 } from 'lucide-react'
import { useAuthRouteGuard } from '@/lib/hooks/common/useAuthRouteGuard'
import { useUrlHash } from '@/lib/hooks/common/useUrlHash'
import { cn } from '@/lib/utils'
import { BracketLink } from '@/components/shared/BracketLink'
import {
  arrivalNotificationId,
  EarlierDivider,
  NoNotificationsYet,
  NotificationList,
  partitionNotificationsByRead,
  useMarkNotificationsRead,
  useUserNotifications,
} from '@/features/notifications'
import type { NotificationLogEntry } from '@/features/notifications'
import { InlineErrorBanner } from '@/components/shared/InlineErrorBanner'

type InboxView = 'unread' | 'all'

// `overflow-clip`, not `overflow-hidden`: both clip the rows to the rounded
// corners, but `hidden` makes the card a scroll container, and scrolling the
// arrival row into view then spends its scroll margin inside the card and
// leaves the row's first line under the sticky top bar.
const INBOX_CARD_CLASS = 'overflow-clip rounded-lg border border-border/50 bg-card'

/** The arrival row last brought to the reader, and where in history. */
interface BroughtArrival {
  entryId: number
  historyEntry: string | null
}

// The Navigation API gives each history entry a key that stays the same when
// the reader leaves the entry and comes back to it. Null where the browser
// has no such API. The DOM typings in use describe the entry but not
// `window.navigation`.
type WindowWithNavigation = Window & {
  navigation?: { currentEntry: NavigationHistoryEntry | null }
}
const currentHistoryEntryKey = (): string | null =>
  (window as WindowWithNavigation).navigation?.currentEntry?.key ?? null

export default function NotificationInboxPage() {
  const gate = useAuthRouteGuard('redirect')
  const { data, isLoading, isError, error } = useUserNotifications({ limit: 50 })
  const markRead = useMarkNotificationsRead()
  const [view, setView] = useState<InboxView>('unread')
  const arrivalEntryId = arrivalNotificationId(useUrlHash())
  // The arrival row is brought to the reader once per visit. The fragment
  // stays in the address bar, and the row remounts when the view switches or
  // it moves to the read group; those remounts must not pull the page and
  // focus back. The router also keeps this page mounted but hidden when the
  // reader leaves, and showing it again runs the rows' effects again. Back or
  // forward returns to the history entry the row was brought on, and the page
  // is then left as the reader left it; a link followed again makes a new
  // entry, so it is a new visit. A ref, because the record is read and
  // written only when a row's effect asks.
  const broughtArrivalRef = useRef<BroughtArrival | null>(null)
  const [arrivalVisit, countArrivalVisit] = useReducer(
    (visits: number) => visits + 1,
    0
  )
  const claimArrivalReveal = useCallback((entryId: number) => {
    const historyEntry = currentHistoryEntryKey()
    const brought = broughtArrivalRef.current
    if (brought?.entryId === entryId && brought.historyEntry === historyEntry) {
      return false
    }
    broughtArrivalRef.current = { entryId, historyEntry }
    countArrivalVisit()
    return true
  }, [])
  // Without a key the history entry cannot be recognised on return. The
  // record then lasts only until the page is hidden or unmounts (both run
  // effect cleanups), and every return counts as a new visit.
  useEffect(() => {
    const broughtArrival = broughtArrivalRef
    return () => {
      if (broughtArrival.current?.historyEntry === null) {
        broughtArrival.current = null
      }
    }
  }, [])

  const unreadCount = data?.unread_count ?? 0
  const entries = data?.notifications ?? []
  const { unread, read } = partitionNotificationsByRead(entries)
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
            Comment replies, mentions, shows from artists and scenes you follow,
            and matches from your custom alerts.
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

      {isError ? (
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
        <div className={INBOX_CARD_CLASS}>
          <NotificationList
            entries={entries}
            variant="page"
            onItemClick={handleMarkRowRead}
            onMarkRead={handleMarkRowRead}
            arrivalEntryId={arrivalEntryId}
            arrivalVisit={arrivalVisit}
            claimArrivalReveal={claimArrivalReveal}
          />
        </div>
      ) : (
        <>
          {unread.length > 0 ? (
            <div className={INBOX_CARD_CLASS}>
              <NotificationList
                entries={unread}
                variant="page"
                onItemClick={handleMarkRowRead}
                onMarkRead={handleMarkRowRead}
                arrivalEntryId={arrivalEntryId}
                arrivalVisit={arrivalVisit}
                claimArrivalReveal={claimArrivalReveal}
              />
            </div>
          ) : (
            // The page-variant empty state carries its own dashed framing —
            // render it outside the card so it isn't double-bordered.
            <NotificationList entries={[]} variant="page" />
          )}
          {read.length > 0 && (
            <>
              <EarlierDivider className="mb-2 mt-6" />
              <div className={INBOX_CARD_CLASS}>
                <NotificationList
                  entries={read}
                  variant="page"
                  onItemClick={handleMarkRowRead}
                  dimmed
                  arrivalEntryId={arrivalEntryId}
                  arrivalVisit={arrivalVisit}
                  claimArrivalReveal={claimArrivalReveal}
                />
              </div>
            </>
          )}
        </>
      )}
    </div>
  )
}
