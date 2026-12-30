'use client'

import { useId, useLayoutEffect, useMemo, useRef, useState } from 'react'
import Link from 'next/link'
import { ChevronDown, Loader2, Radio } from 'lucide-react'
import { focusListRow } from '@/components/shared/focusListRow'
import { SectionHeader } from '@/components/shared/SectionHeader'
import { PHONE_TAP_TARGET_CLASS, SHOW_ALL_LINK_CLASS } from '@/components/shared/showAllLink'
import { ShowNextPage } from '@/components/shared/ShowNextPage'
import { nextPageCount, pluralize, uniqueBy } from '@/lib/pagedList'
import { cn } from '@/lib/utils'
import { useAsHeardOnExpanded, useAsHeardOnSummary } from '../hooks/useAsHeardOn'
import { toEpisodeDate } from '../lib/episodeDate'
import { BRACKET_TAP_TARGET_CLASS } from '../lib/phoneTapTarget'
import { episodePlayHref } from '../lib/playAnchor'
import { formatShortAirDate } from '../lib/stationOverview'
import type { RadioAsHeardOn, RadioPlayedEntityType } from '../types'

interface AsHeardOnProps {
  entityType: RadioPlayedEntityType
  entitySlug: string
  enabled?: boolean
}

/**
 * One station+show the entity was played on. The row links to `episodes[0]`,
 * the newest episode a day URL can open, at its play (`#play-{play_id}`);
 * with no listed episode it opens the `last_played` day unanchored, and
 * without that date it falls back to the show page and names no date. The
 * second line's date is always `last_played`, the true latest play. A show
 * with more than one play also gets a disclosure listing each episode as its
 * own deep link.
 */
function AsHeardOnRow({ item }: { item: RadioAsHeardOn }) {
  const [expanded, setExpanded] = useState(false)
  const listId = useId()
  const showHref = `/radio/${item.station_slug}/${item.show_slug}`
  const episodeDate = toEpisodeDate(item.last_played)
  const episodes = item.episodes ?? []
  const newest = episodes[0]
  const href = newest
    ? episodePlayHref(item.station_slug, item.show_slug, newest.air_date, newest.play_id)
    : episodeDate
      ? `${showHref}/${episodeDate}`
      : showHref
  const expandable = item.play_count > 1 && episodes.length > 0

  return (
    <div>
      <div className="flex items-center gap-1">
        <Link
          href={href}
          className="flex flex-1 min-w-0 items-center gap-2 text-sm text-muted-foreground hover:text-foreground transition-colors py-0.5 group"
        >
          <Radio className="h-3.5 w-3.5 shrink-0 text-muted-foreground/60 group-hover:text-foreground" />
          <div className="flex-1 min-w-0">
            <span className="truncate block">{item.show_name}</span>
            <span className="text-xs text-muted-foreground/60">
              {item.station_name} · {item.play_count} {item.play_count === 1 ? 'play' : 'plays'}
              {episodeDate && (
                <>
                  {' · last on '}
                  <span className="font-data">{formatShortAirDate(episodeDate)}</span>
                </>
              )}
            </span>
          </div>
        </Link>
        {expandable && (
          <button
            type="button"
            aria-expanded={expanded}
            aria-controls={listId}
            onClick={() => setExpanded(open => !open)}
            className="flex h-6 w-6 shrink-0 items-center justify-center rounded-sm text-muted-foreground hover:text-foreground transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <ChevronDown
              aria-hidden="true"
              className={cn(
                'h-3.5 w-3.5 transition-transform motion-reduce:transition-none',
                expanded && 'rotate-180'
              )}
            />
            <span className="sr-only">Plays on {item.show_name}</span>
          </button>
        )}
      </div>
      {expandable && (
        <ul id={listId} hidden={!expanded} className="mt-1 mb-1 space-y-1 pl-5.5">
          {episodes.map(episode => (
            <li key={episode.play_id}>
              <Link
                href={episodePlayHref(item.station_slug, item.show_slug, episode.air_date, episode.play_id)}
                className="flex min-w-0 items-baseline gap-2 text-xs py-0.5 group/play"
              >
                <span className="shrink-0 font-data tabular-nums text-link group-hover/play:underline">
                  {formatShortAirDate(episode.air_date)}
                </span>
                {episode.track_title && (
                  <span className="truncate text-muted-foreground group-hover/play:text-foreground transition-colors">
                    {episode.track_title}
                  </span>
                )}
              </Link>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

/**
 * The radio shows that played an artist or a release, most plays first.
 *
 * Ten rows, then "Show all N" opens the first 100 in place and "Show next N"
 * pages on from there. The paged order moves as plays are imported, so a later
 * page can repeat a show already on screen; repeats are dropped. Hidden while
 * loading and when nothing played the entity.
 */
export function AsHeardOn({ entityType, entitySlug, enabled = true }: AsHeardOnProps) {
  const [expanded, setExpanded] = useState(false)
  const summary = useAsHeardOnSummary({ entityType, entitySlug, enabled })
  const opened = useAsHeardOnExpanded({ entityType, entitySlug, enabled: enabled && expanded })

  const openedRows = useMemo(
    () => (opened.data ? uniqueBy(opened.data.pages.map(page => page.stations), row => row.show_id) : null),
    [opened.data]
  )
  const showingOpened = expanded && openedRows !== null
  const rows = showingOpened ? openedRows : (summary.data?.stations ?? [])

  const listRef = useRef<HTMLDivElement>(null)
  const controlsRef = useRef<HTMLDivElement>(null)
  // The row count when the visitor asked for more rows, until they arrive.
  const rowsBeforeRequest = useRef<number | null>(null)
  useLayoutEffect(() => {
    const firstNew = rowsBeforeRequest.current
    if (firstNew === null || rows.length <= firstNew) return
    rowsBeforeRequest.current = null
    // A visitor who moved on while the rows loaded keeps their place.
    const active = document.activeElement
    if (active && active !== document.body && !controlsRef.current?.contains(active)) return
    focusListRow(listRef.current, firstNew)
  }, [rows.length])

  if (!summary.data || rows.length === 0) return null

  const total = (showingOpened ? opened.data?.pages.at(-1)?.total : undefined) ?? summary.data.total
  // Pending, not loading: offline, the read waits for the connection.
  const isOpening = expanded && opened.isPending
  // A failed open puts "Show all" back, which retries.
  const openFailed = expanded && opened.isLoadingError

  const open = () => {
    if (isOpening) return
    rowsBeforeRequest.current = rows.length
    if (expanded) void opened.refetch()
    else setExpanded(true)
  }
  const showNext = () => {
    rowsBeforeRequest.current = rows.length
    void opened.fetchNextPage()
  }

  return (
    <div>
      <SectionHeader title="As heard on" count={total} underline={false} className="mb-2" />
      <div ref={listRef} className="space-y-2">
        {rows.map(item => (
          <AsHeardOnRow key={`${item.station_id}-${item.show_id}`} item={item} />
        ))}
      </div>
      <div ref={controlsRef}>
        {!showingOpened && total > rows.length && (
          // One button through the wait: the spinner takes the label's place
          // and a keyboard user's focus stays on it.
          <button
            type="button"
            onClick={open}
            aria-disabled={isOpening || undefined}
            aria-label={isOpening ? 'Loading radio shows' : undefined}
            className={cn('sm:mt-2', PHONE_TAP_TARGET_CLASS, SHOW_ALL_LINK_CLASS)}
          >
            {isOpening ? (
              <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin text-muted-foreground" />
            ) : (
              <>Show all {pluralize(total, 'radio show', 'radio shows')} →</>
            )}
          </button>
        )}
        {!showingOpened && (
          // Mounted before it has text: a live region that arrives with its
          // message is not announced everywhere.
          <p role="status" className="sr-only">
            {openFailed ? "Couldn't load more radio shows. Try again." : null}
          </p>
        )}
        {showingOpened && opened.hasNextPage && (
          <div className="mt-2 space-y-1">
            <ShowNextPage
              shown={rows.length}
              totalLabel={pluralize(total, 'radio show', 'radio shows')}
              noun="radio shows"
              nextCount={nextPageCount(opened.data?.pages.length ?? 0, total)}
              onShowNext={showNext}
              isFetching={opened.isFetchingNextPage}
              isError={opened.isFetchNextPageError}
              controlClassName={BRACKET_TAP_TARGET_CLASS}
            />
          </div>
        )}
      </div>
    </div>
  )
}
