'use client'

import { useCallback, useState } from 'react'
import Link from 'next/link'
import type { SavedShowResponse } from '@/features/shows'
import {
  billNameTexts,
  billView,
  plainNameText,
  showTitleText,
} from '@/features/shows/billView'
import { formatShowMonthDay } from '@/lib/utils/showDateBadge'
// The hook FILE, not the `@/lib/hooks/common` barrel — see the note at the
// bottom of that barrel.
import { usePreAttachImageFailureRef } from '@/lib/hooks/common/usePreAttachImageFailureRef'

function displayName(show: SavedShowResponse): string {
  if (show.artists.length > 0) {
    return billNameTexts(show).join(' · ')
  }
  const { plainLead, support } = billView(show)
  return [plainLead, ...support.map(act => act.plain)]
    .flatMap(name => (name ? [plainNameText(name)] : []))
    .join(' · ')
}

function primaryName(show: SavedShowResponse): string {
  return show.artists[0]?.name ?? showTitleText(show)
}

function metaLine(show: SavedShowResponse): string {
  const monthDay = formatShowMonthDay(
    show.event_date,
    show.state,
    show.venues?.[0]?.timezone
  )
  const venue = show.venues[0]?.name
  return venue ? `${monthDay} · ${venue}` : monthDay
}

function TypographicFallback({ label }: { label: string }) {
  return (
    <div
      className="flex h-full w-full items-center justify-center bg-muted/50 px-3 text-center"
      data-testid="library-wall-tile-fallback"
    >
      <span className="line-clamp-3 text-sm font-medium leading-snug text-foreground/80">
        {label}
      </span>
    </div>
  )
}

function WallTile({
  show,
  onRemove,
  isRemoving,
  isRemovalPending,
}: {
  show: SavedShowResponse
  onRemove: (showId: number) => void
  isRemoving: boolean
  isRemovalPending: boolean
}) {
  const name = displayName(show)
  const tileLabel = primaryName(show)
  const href = `/shows/${show.slug || show.id}`
  const [imageFailed, setImageFailed] = useState(false)
  const showImage = Boolean(show.image_url) && !imageFailed

  // Belt and braces alongside `onError`, which cannot see a flyer that already
  // 404'd before React attached it. These tiles are not in the server HTML
  // today, so that gap is not currently reachable here — not because the page
  // is `'use client'` (App Router server-renders client components too), but
  // because the saved-shows data is fetched in the browser, so the server
  // render has no tiles to emit. The check is what keeps the tile correct if
  // that ever changes. See the hook for the mechanism and its caveats.
  const markFlyerFailed = useCallback(() => setImageFailed(true), [])
  const preAttachFailureRef = usePreAttachImageFailureRef(markFlyerFailed)

  return (
    <article
      aria-label={name}
      className="group flex min-w-0 flex-col gap-1.5"
      data-testid="library-wall-tile"
    >
      <Link
        href={href}
        className="block aspect-square overflow-hidden border border-border bg-muted/40 transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        {showImage ? (
          /* eslint-disable-next-line @next/next/no-img-element -- flyer URLs are hotlinked hosts outside next/image remotePatterns */
          <img
            ref={preAttachFailureRef}
            src={show.image_url ?? ''}
            alt=""
            className="h-full w-full object-cover"
            data-testid="library-wall-tile-image"
            onError={markFlyerFailed}
          />
        ) : (
          <TypographicFallback label={tileLabel} />
        )}
      </Link>

      <div className="min-w-0">
        <Link
          href={href}
          className="block truncate text-[13px] font-medium leading-tight transition-colors hover:text-link"
        >
          {name}
        </Link>
        <p className="mt-0.5 truncate text-xs text-muted-foreground">
          {metaLine(show)}
        </p>
        <button
          type="button"
          onClick={() => onRemove(show.id)}
          disabled={isRemovalPending}
          className="mt-1 font-data text-xs text-muted-foreground transition-colors hover:text-destructive disabled:cursor-wait disabled:opacity-60"
          aria-label={`Remove ${show.title} from saved shows`}
        >
          {isRemoving ? 'removing…' : '✕ remove'}
        </button>
      </div>
    </article>
  )
}

export interface LibraryWallGridProps {
  shows: SavedShowResponse[]
  onRemove: (showId: number) => void
  removingShowId?: number
  isRemovalPending: boolean
}

/**
 * Cover-art wall for saved shows (PSY-1429 State H).
 * No-image entities render as typographic tiles (muted surface + hairline +
 * centred name) — a legitimate design state, not a broken placeholder.
 */
export function LibraryWallGrid({
  shows,
  onRemove,
  removingShowId,
  isRemovalPending,
}: LibraryWallGridProps) {
  return (
    <div
      className="grid grid-cols-2 gap-x-3 gap-y-5 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5"
      data-testid="library-wall-grid"
    >
      {shows.map(show => (
        <WallTile
          key={show.id}
          show={show}
          onRemove={onRemove}
          isRemoving={removingShowId === show.id}
          isRemovalPending={isRemovalPending}
        />
      ))}
    </div>
  )
}
