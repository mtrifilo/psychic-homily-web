'use client'

/**
 * Notification rows for both the bell popover (`variant="popover"`) and
 * the /notifications inbox page (`variant="page"`). Mark-read is owned by
 * the parent surface: `onItemClick` fires when the reader follows a link in
 * a row (a venue alert row holds several, and its list control marks
 * nothing read), and `onMarkRead` backs the explicit [mark read] affordance
 * on unread rows. Viewing a list marks nothing read; parents split
 * unread/read groups via `partitionNotificationsByRead` and render read
 * groups with `dimmed`.
 *
 * The one side effect is the arrival row (`arrivalEntryId`), which scrolls
 * into view and takes focus when it is brought to the reader.
 */

import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import Link from 'next/link'
import { MessageCircle, AtSign, Calendar, BellRing, CalendarPlus, ExternalLink, PackageCheck, Building2, Disc3 } from 'lucide-react'
import { cn } from '@/lib/utils'
import { resolveShowTimezone } from '@/lib/utils/formatters'
import { formatWeekdayMonthDayInTimezone } from '@/lib/utils/timeUtils'
import {
  revealAnchorTarget,
  SETTINGS_ANCHOR_SCROLL_MT,
} from '@/features/auth/components/settings/useAnchorScroll'
import {
  ALERT_ROW_FALLBACK,
  formatTimeAgo,
  releaseDigestVerb,
  isArtistReleaseDigestNotification,
  isArtistShowAlertNotification,
  isCommentNotification,
  isRequestNotification,
  isVenueShowAlertNotification,
  NOTIFICATION_ENTITY_COMMENT_MENTION,
} from '../types'
import type { NotificationLogEntry } from '../types'

type Variant = 'popover' | 'page'

export interface NotificationListProps {
  /** Rows to render (already sorted newest-first by the server). */
  entries: NotificationLogEntry[]
  /** Visual variant. `popover` is dense, `page` is roomier. */
  variant?: Variant
  /**
   * Optional callback fired when the user follows a link in a notification
   * row (the parent marks that row read).
   */
  onItemClick?: (entry: NotificationLogEntry) => void
  /**
   * Optional callback for the explicit [mark read] affordance rendered on
   * unread rows. Marks the row read without navigating.
   */
  onMarkRead?: (entry: NotificationLogEntry) => void
  /** Dim rows (used for the already-read "EARLIER" group). */
  dimmed?: boolean
  /**
   * The row the page was opened at (`notificationArrivalHref`). Only a venue
   * show alert row responds: it renders with its show list open unless the
   * reader chose otherwise, and scrolls into view and takes focus when it
   * mounts, when it becomes the arrival row, and when a page kept hidden is
   * shown again, unless `claimArrivalReveal` declines.
   */
  arrivalEntryId?: number | null
  /**
   * Asked each time the arrival row is about to scroll into view and take
   * focus; false skips it. A parent uses it to do that once per arrival, so a
   * remount of the row (another view, a move to the read group) leaves the
   * scroll position and focus alone. Without it, the row does so every time.
   */
  claimArrivalReveal?: (entryId: number) => boolean
  /**
   * Where the rows keep which show lists the reader opened or closed. A
   * parent that renders one inbox as several lists passes them the result
   * of one `useShowListChoices` call: a row moves to another list when it is
   * marked read, and its list must come with it as the reader left it.
   * Without it, the list keeps its own.
   */
  showListChoices?: ShowListChoices
}

/** Which venue alert show lists the reader opened or closed, by entry id. */
export interface ShowListChoices {
  /** True for open, false for closed, undefined where the reader made no choice. */
  get: (entryId: number) => boolean | undefined
  set: (entryId: number, open: boolean) => void
  /** Drops the reader's choice, so the row is back to its default. */
  forget: (entryId: number) => void
}

export function useShowListChoices(): ShowListChoices {
  const [choices, setChoices] = useState<ReadonlyMap<number, boolean>>(
    () => new Map()
  )
  const set = useCallback((entryId: number, open: boolean) => {
    setChoices(previous => new Map(previous).set(entryId, open))
  }, [])
  const forget = useCallback((entryId: number) => {
    setChoices(previous => {
      if (!previous.has(entryId)) return previous
      const next = new Map(previous)
      next.delete(entryId)
      return next
    })
  }, [])
  return useMemo(
    () => ({ get: (entryId: number) => choices.get(entryId), set, forget }),
    [choices, set, forget]
  )
}

/** Split entries into unread-first groups for sectioned rendering. */
export function partitionNotificationsByRead(entries: NotificationLogEntry[]): {
  unread: NotificationLogEntry[]
  read: NotificationLogEntry[]
} {
  const unread: NotificationLogEntry[] = []
  const read: NotificationLogEntry[] = []
  for (const entry of entries) {
    ;(entry.read_at == null ? unread : read).push(entry)
  }
  return { unread, read }
}

/**
 * Show lines a venue alert shows before the reader opens the rest (owner
 * decision). An alert with this many shows or fewer lists them all and has no
 * control.
 */
export const VENUE_ALERT_COLLAPSED_LINES = 5

/** Hairline "EARLIER" section label above the already-read group. */
export function EarlierDivider({ className }: { className?: string }) {
  return (
    <div className={cn('flex items-center gap-2', className)}>
      <span className="text-xs text-muted-foreground/70">
        Earlier
      </span>
      <span className="h-px flex-1 bg-border/50" aria-hidden />
    </div>
  )
}

export function NotificationList({
  entries,
  variant = 'page',
  onItemClick,
  onMarkRead,
  dimmed = false,
  arrivalEntryId = null,
  claimArrivalReveal,
  showListChoices,
}: NotificationListProps) {
  const ownShowListChoices = useShowListChoices()
  const listChoices = showListChoices ?? ownShowListChoices
  if (entries.length === 0) {
    return (
      <div
        className={cn(
          'flex items-center justify-center text-sm text-muted-foreground',
          variant === 'popover' ? 'h-32 px-4' : 'h-40 rounded-lg border border-dashed border-border/50 px-4'
        )}
      >
        You&apos;re all caught up
      </div>
    )
  }

  return (
    <ul className="divide-y divide-border/50">
      {entries.map(entry =>
        isVenueShowAlertNotification(entry) ? (
          <VenueShowAlertRow
            key={entry.id}
            entry={entry}
            variant={variant}
            onItemClick={onItemClick}
            onMarkRead={onMarkRead}
            dimmed={dimmed}
            arrival={entry.id === arrivalEntryId}
            claimReveal={claimArrivalReveal}
            listChoices={listChoices}
          />
        ) : (
          <NotificationRow
            key={entry.id}
            entry={entry}
            variant={variant}
            onItemClick={onItemClick}
            onMarkRead={onMarkRead}
            dimmed={dimmed}
          />
        )
      )}
    </ul>
  )
}

interface RowProps {
  entry: NotificationLogEntry
  variant: Variant
  onItemClick?: (entry: NotificationLogEntry) => void
  onMarkRead?: (entry: NotificationLogEntry) => void
  dimmed: boolean
}

/**
 * Meta line under each row: relative timestamp + optional trailing icon +
 * the [mark read] affordance on unread rows. On a row that is one <Link> the
 * affordance sits inside it, so it must preventDefault + stopPropagation to
 * mark read without navigating.
 */
function RowMeta({
  entry,
  onMarkRead,
  trailingIcon,
}: {
  entry: NotificationLogEntry
  onMarkRead?: (entry: NotificationLogEntry) => void
  trailingIcon?: React.ReactNode
}) {
  const unread = entry.read_at == null
  return (
    <p className="mt-1 flex items-center gap-2 text-xs text-muted-foreground/70">
      <span className="flex items-center gap-1">
        {formatTimeAgo(entry.sent_at)}
        {trailingIcon}
      </span>
      {unread && onMarkRead && (
        <button
          type="button"
          onClick={event => {
            event.preventDefault()
            event.stopPropagation()
            onMarkRead(entry)
          }}
          // On a one-link row the button sits inside the <Link>; middle-clicks
          // dispatch auxclick, whose default on the enclosing anchor opens a
          // new tab.
          onAuxClick={event => {
            event.preventDefault()
            event.stopPropagation()
          }}
          className="text-muted-foreground transition-colors hover:text-foreground"
        >
          [mark read]
        </button>
      )}
    </p>
  )
}

/** Row padding; the popover is the denser variant. */
function rowPadding(variant: Variant | undefined): string {
  return variant === 'popover' ? 'px-3 py-2.5' : 'px-4 py-3'
}

function NotificationRow({ entry, variant, onItemClick, onMarkRead, dimmed }: RowProps) {
  const unread = entry.read_at == null
  const rowClasses = cn(
    'flex items-start gap-3 transition-colors hover:bg-accent/40',
    rowPadding(variant),
    unread && 'bg-accent/20',
    dimmed && 'opacity-60 hover:opacity-100'
  )

  if (isCommentNotification(entry)) {
    const isMention = entry.entity_type === NOTIFICATION_ENTITY_COMMENT_MENTION
    // Deep links are normalized to relative paths by the query hook
    // (normalizeNotificationDeepLinks) so row clicks stay client-side.
    const href = entry.comment_url ?? '#'
    const verb = isMention ? 'mentioned you' : 'replied'
    const commenter = entry.commenter_name || 'Someone'
    const entityName = entry.comment_entity_name || 'a conversation'
    const Icon = isMention ? AtSign : MessageCircle
    return (
      <li>
        <Link
          href={href}
          onClick={() => onItemClick?.(entry)}
          className={rowClasses}
        >
          <div
            className={cn(
              'mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-full',
              isMention
                ? 'bg-primary/15 text-primary'
                : 'bg-muted text-muted-foreground'
            )}
            aria-hidden
          >
            <Icon className="h-3.5 w-3.5" />
          </div>
          <div className="min-w-0 flex-1">
            <p className="text-sm leading-snug">
              <span className="font-medium">{commenter}</span>{' '}
              <span className="text-muted-foreground">{verb} on</span>{' '}
              <span className="font-medium">{entityName}</span>
            </p>
            {entry.comment_excerpt && (
              <p className="mt-0.5 line-clamp-2 text-xs text-muted-foreground">
                {entry.comment_excerpt}
              </p>
            )}
            <RowMeta entry={entry} onMarkRead={onMarkRead} />
          </div>
          {unread && (
            <span
              className="mt-2 h-2 w-2 shrink-0 rounded-full bg-primary"
              aria-label="Unread"
            />
          )}
        </Link>
      </li>
    )
  }

  if (isRequestNotification(entry)) {
    const href = entry.request_url ?? '/requests'
    const requestTitle = entry.request_title || 'your request'
    return (
      <li>
        <Link
          href={href}
          onClick={() => onItemClick?.(entry)}
          className={rowClasses}
        >
          <div
            className="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-primary/15 text-primary"
            aria-hidden
          >
            <PackageCheck className="h-3.5 w-3.5" />
          </div>
          <div className="min-w-0 flex-1">
            <p className="text-sm leading-snug">
              <span className="text-muted-foreground">A fulfillment was proposed for</span>{' '}
              <span className="font-medium">{requestTitle}</span>
            </p>
            <p className="mt-0.5 text-xs text-muted-foreground">
              Review it to approve or reject.
            </p>
            <RowMeta entry={entry} onMarkRead={onMarkRead} />
          </div>
          {unread && (
            <span
              className="mt-2 h-2 w-2 shrink-0 rounded-full bg-primary"
              aria-label="Unread"
            />
          )}
        </Link>
      </li>
    )
  }

  if (isArtistShowAlertNotification(entry)) {
    // Unlike the generic show row below, this one has a real destination: the
    // backend enriches it with the show's own URL, already relativized by the
    // query hook so the click stays client-side and its mark-read survives.
    // Falling back to /shows only if enrichment came back empty (deleted show).
    // `||` rather than `??` so an empty string falls back too. The Go field is
    // `omitempty`, so a missing show should arrive as undefined either way; this
    // does not depend on that holding.
    const href = entry.alert_show_url || ALERT_ROW_FALLBACK.showHref
    const artist = entry.alert_artist_name || ALERT_ROW_FALLBACK.artistSubject
    return (
      <li>
        <Link
          href={href}
          onClick={() => onItemClick?.(entry)}
          className={rowClasses}
        >
          <div
            className="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-primary/15 text-primary"
            aria-hidden
          >
            <CalendarPlus className="h-3.5 w-3.5" />
          </div>
          <div className="min-w-0 flex-1">
            <p className="text-sm leading-snug">
              <span className="font-medium">{artist}</span>{' '}
              <span className="text-muted-foreground">announced a show</span>
            </p>
            {entry.alert_show_title && (
              <p className="mt-0.5 line-clamp-2 text-xs text-muted-foreground">
                {entry.alert_show_title}
              </p>
            )}
            <RowMeta entry={entry} onMarkRead={onMarkRead} />
          </div>
          {unread && (
            <span
              className="mt-2 h-2 w-2 shrink-0 rounded-full bg-primary"
              aria-label="Unread"
            />
          )}
        </Link>
      </li>
    )
  }

  if (isArtistReleaseDigestNotification(entry)) {
    // Figma 2197:193, Kind = Weekly digest. ONE row per reader per UTC week,
    // across every artist they follow. The server resolves its release list at
    // read time, so its counts can change after delivery.
    //
    // Only a one-release week has a single destination, so the release page is
    // the link only then; any larger week opens the reader's follow list.
    // Already relativized by the query hook so the click stays client-side and
    // its mark-read survives.
    const href = entry.alert_release_url || ALERT_ROW_FALLBACK.releaseHref
    // Both counts are FULL sizes from the server. A row whose members are all
    // gone (deleted, uncredited, unfollowed) arrives with no counts, and then
    // states no count rather than an invented one.
    const artistCount = entry.alert_release_artist_count
    const releaseCount = entry.alert_release_count
    const subject = !artistCount
      ? ALERT_ROW_FALLBACK.releaseSubject
      : artistCount === 1
        ? '1 artist you follow'
        : `${artistCount} artists you follow`
    const verb = releaseDigestVerb(releaseCount)
    return (
      <li>
        <Link
          href={href}
          onClick={() => onItemClick?.(entry)}
          className={rowClasses}
        >
          <div
            className="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-primary/15 text-primary"
            aria-hidden
          >
            <Disc3 className="h-3.5 w-3.5" />
          </div>
          <div className="min-w-0 flex-1">
            <p className="text-sm leading-snug">
              <span className="font-medium">{subject}</span>{' '}
              <span className="text-muted-foreground">{verb}</span>
            </p>
            {entry.alert_release_artists && (
              <p className="mt-0.5 line-clamp-2 text-xs text-muted-foreground">
                {entry.alert_release_artists}
              </p>
            )}
            <RowMeta entry={entry} onMarkRead={onMarkRead} />
          </div>
          {unread && (
            <span
              className="mt-2 h-2 w-2 shrink-0 rounded-full bg-primary"
              aria-label="Unread"
            />
          )}
        </Link>
      </li>
    )
  }

  // Show-filter row — fall back to the legacy shape. There's currently no
  // surface that deep-links into the filter's matched show by ID alone
  // (the email is the canonical surface for those). We render a stub
  // pointing to /shows so the inbox page doesn't 404.
  const showHref = `/shows`
  return (
    <li>
      <Link
        href={showHref}
        onClick={() => onItemClick?.(entry)}
        className={rowClasses}
      >
        <div
          className="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-muted text-muted-foreground"
          aria-hidden
        >
          {entry.filter_name ? (
            <BellRing className="h-3.5 w-3.5" />
          ) : (
            <Calendar className="h-3.5 w-3.5" />
          )}
        </div>
        <div className="min-w-0 flex-1">
          <p className="text-sm leading-snug">
            {entry.filter_name ? (
              <>
                <span className="text-muted-foreground">New match for</span>{' '}
                <span className="font-medium">{entry.filter_name}</span>
              </>
            ) : (
              <span className="font-medium">{entry.entity_type}</span>
            )}
          </p>
          <RowMeta
            entry={entry}
            onMarkRead={onMarkRead}
            trailingIcon={<ExternalLink className="h-3 w-3" />}
          />
        </div>
        {unread && (
          <span
            className="mt-2 h-2 w-2 shrink-0 rounded-full bg-primary"
            aria-label="Unread"
          />
        )}
      </Link>
    </li>
  )
}

interface VenueShowAlertRowProps extends RowProps {
  arrival: boolean
  claimReveal?: (entryId: number) => boolean
  listChoices: ShowListChoices
}

/**
 * A venue show alert (Figma `2344:894`). Coalesced: ONE row per venue per
 * venue-local day, however many shows landed, and the row can GROW after it
 * was delivered because the server resolves its shows at read time.
 *
 * The row is not one link, because it holds several: the venue name, one per
 * listed show, and past the server's cut a last line to the venue for the
 * rest. Following any of them marks the row read (`onItemClick`); the control
 * that opens the list does not. Every href is already same-origin relative
 * (normalizeNotificationDeepLinks), so a click stays a client navigation and
 * its mark-read request survives. `||` rather than `??` so an empty string (a
 * merged or deleted venue) falls back too.
 *
 * A row with no list (a backend that predates it, or a batch whose members
 * are all gone) renders the summary line instead, never an empty list.
 */
function VenueShowAlertRow({
  entry,
  variant,
  onItemClick,
  onMarkRead,
  dimmed,
  arrival,
  claimReveal,
  listChoices,
}: VenueShowAlertRowProps) {
  const unread = entry.read_at == null
  const rowRef = useRef<HTMLLIElement>(null)
  const listId = useId()
  // The reader's choice is kept outside the row (`ShowListChoices`), because
  // the row remounts when it moves between lists. Where the reader made no
  // choice, the arrival row is open.
  const expanded = listChoices.get(entry.id) ?? arrival

  // Keyed on `arrival`: on a client navigation the row can mount before the
  // address bar carries the fragment, and becomes the arrival row on a later
  // render. Effects also run again when a page the router kept hidden is
  // shown, which is how a later arrival brings the row back.
  useEffect(() => {
    if (!arrival || !rowRef.current) return
    if (claimReveal && !claimReveal(entry.id)) return
    revealAnchorTarget(rowRef.current)
  }, [arrival, claimReveal, entry.id])

  const venueHref = entry.alert_venue_url || ALERT_ROW_FALLBACK.venueHref
  const venue = entry.alert_venue_name || ALERT_ROW_FALLBACK.venueSubject
  // The FULL batch size. Defaulting to 1 keeps the sentence grammatical if
  // enrichment came back empty.
  const count = entry.alert_show_count || 1
  const verb = count === 1 ? 'added a new show' : `added ${count} new shows`
  const followLink = () => onItemClick?.(entry)

  const shows = entry.alert_shows ?? []
  const timezone = resolveShowTimezone(null, entry.alert_show_timezone)
  const listed = shows.length
  // The list is the counted set cut by the server, so any difference is the
  // shows past the cut.
  const unlisted = Math.max(0, (entry.alert_show_count ?? 0) - listed)
  const hasControl = listed > VENUE_ALERT_COLLAPSED_LINES
  const open = expanded || !hasControl
  const visible = open ? shows : shows.slice(0, VENUE_ALERT_COLLAPSED_LINES)
  const controlLabel = open
    ? '[Show fewer]'
    : unlisted > 0
      ? `[Show first ${listed}]`
      : `[Show all ${listed}]`
  // The bell is hidden below `sm`; the page's lines grow to a touch target there.
  const lineHeight = variant === 'popover' ? 'h-[26px]' : 'h-10 sm:h-[26px]'
  const controlHeight = variant === 'popover' ? 'h-6' : 'h-10 sm:h-6'

  return (
    <li
      ref={rowRef}
      tabIndex={arrival ? -1 : undefined}
      className={cn(
        'flex items-start gap-3',
        rowPadding(variant),
        unread && 'bg-accent/20',
        dimmed && 'opacity-60 transition-opacity hover:opacity-100',
        arrival &&
          cn(
            SETTINGS_ANCHOR_SCROLL_MT,
            'focus:outline-none focus:ring-[3px] focus:ring-inset focus:ring-ring/50'
          )
      )}
    >
      <div
        className="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-full bg-primary/15 text-primary"
        aria-hidden
      >
        <Building2 className="h-3.5 w-3.5" />
      </div>
      <div className="min-w-0 flex-1">
        <p className="text-sm leading-snug">
          <Link
            href={venueHref}
            onClick={followLink}
            className="font-medium underline-offset-2 hover:underline"
          >
            {venue}
          </Link>{' '}
          <span className="text-muted-foreground">{verb}</span>
        </p>
        {listed > 0 ? (
          <ul id={listId} className="pt-0.5">
            {visible.map(show => (
              <ShowLine
                key={show.id}
                href={show.url}
                day={formatWeekdayMonthDayInTimezone(show.event_date, timezone)}
                height={lineHeight}
                onFollow={followLink}
              >
                {show.title}
              </ShowLine>
            ))}
            {open && unlisted > 0 && (
              <ShowLine href={venueHref} height={lineHeight} onFollow={followLink}>
                and {unlisted} more at {venue}
              </ShowLine>
            )}
          </ul>
        ) : (
          entry.alert_show_summary && (
            <p className="mt-0.5 line-clamp-2 text-xs text-muted-foreground">
              {entry.alert_show_summary}
            </p>
          )
        )}
        {hasControl && (
          <button
            type="button"
            aria-expanded={open}
            aria-controls={listId}
            onClick={() => listChoices.set(entry.id, !open)}
            className={cn(
              'flex items-center text-xs text-muted-foreground transition-colors hover:text-foreground',
              controlHeight
            )}
          >
            {controlLabel}
          </button>
        )}
        <RowMeta entry={entry} onMarkRead={onMarkRead} />
      </div>
      {unread && (
        <span
          className="mt-2 h-2 w-2 shrink-0 rounded-full bg-primary"
          aria-label="Unread"
        />
      )}
    </li>
  )
}

/**
 * One line of a venue alert's list: the date in a fixed column, then the text
 * on one line with an ellipsis. A line with no date keeps the empty column, so
 * its text lines up with the titles above it.
 */
function ShowLine({
  href,
  day,
  height,
  onFollow,
  children,
}: {
  href: string
  day?: string
  height: string
  onFollow: () => void
  children: React.ReactNode
}) {
  return (
    <li>
      <Link
        href={href}
        onClick={onFollow}
        className={cn('group flex items-center gap-2', height)}
      >
        {day ? (
          <>
            <span className="w-[72px] shrink-0 text-xs text-muted-foreground">{day}</span>{' '}
          </>
        ) : (
          <span className="w-[72px] shrink-0" aria-hidden />
        )}
        <span className="min-w-0 flex-1 truncate text-[13px] leading-[18px] text-foreground underline-offset-2 group-hover:underline">
          {children}
        </span>
      </Link>
    </li>
  )
}
