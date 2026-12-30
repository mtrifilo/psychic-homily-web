'use client'

import { useRef, useState } from 'react'
import { flushSync } from 'react-dom'
import Link from 'next/link'
import { Loader2 } from 'lucide-react'
import { cn } from '@/lib/utils'
import { BracketLink, DenseTable, SectionHeader, formatCount } from '@/components/shared'
import { useRadioShows } from '../hooks/useRadioShows'
import { airDateCellText } from './AirDateCell'
import type { RadioShowListItem } from '../types'

const COLLAPSED_ROW_COUNT = 10

/** Rows each "Show next" adds. */
const ROWS_PER_STEP = 50

/** Below `sm`, a 44px tall tap target for a footer control. */
const PHONE_TAP_TARGET_CLASS = 'max-sm:min-h-11 max-sm:items-center'

/** The directory's one definition of "active" (count, dimming): the
 * janitor-maintained lifecycle signal — dormant and retired shows are the
 * historical bucket. */
const isLifecycleActive = (show: RadioShowListItem) =>
  show.lifecycle_state === 'active'

interface StationShowsDirectoryProps {
  stationId: number
  stationSlug: string
}

/**
 * Dense sortable shows directory (PSY-1050) — replaces the old card grid.
 * Ordering is server-side via GET /radio-shows?sort=latest (PSY-1048):
 * active shows first, most recent playlist first, archived shows last. The
 * station page deliberately serves INACTIVE stations'/shows' archives too,
 * so archived rows render (muted) rather than being filtered out.
 *
 * The list endpoint returns every show in one response, so opening the list a
 * step at a time is a client-side slice with no fetch and no loading state.
 */
export function StationShowsDirectory({
  stationId,
  stationSlug,
}: StationShowsDirectoryProps) {
  const [rowLimit, setRowLimit] = useState(COLLAPSED_ROW_COUNT)
  const rowsRef = useRef<HTMLTableSectionElement>(null)
  const showNextRef = useRef<HTMLButtonElement>(null)
  const { data, isLoading } = useRadioShows(stationId, { sort: 'latest' })

  const shows = data?.shows ?? []
  const visible = shows.slice(0, rowLimit)
  const nextCount = Math.min(ROWS_PER_STEP, shows.length - visible.length)
  // lifecycle_state, NOT the legacy is_active flag: is_active stays true for
  // nearly every row (it keeps dormant shows polling), which is how WFMU's
  // directory claimed "488 active" against a ~65-slot schedule (PSY-1326).
  const activeCount = shows.filter(isLifecycleActive).length
  // "inactive", not "archived": dormant is a leave-of-absence state
  // (seasonal churn, PSY-1152) — "archived" would claim these shows ended.
  const archivedCount = shows.length - activeCount

  // Focus goes to the first new row, which appears where the control was: a
  // keyboard user reads on from there, and the last step removes the control.
  const showNext = () => {
    const firstNew = visible.length
    flushSync(() => setRowLimit(firstNew + ROWS_PER_STEP))
    rowsRef.current?.children[firstNew]
      ?.querySelector('a')
      ?.focus({ preventScroll: true })
  }

  // "Show fewer" leaves the page with the focus on it, so "Show next" takes the
  // focus, at the height on the screen where the reader pressed.
  const showFewer = (event: React.MouseEvent<HTMLButtonElement>) => {
    const before = event.currentTarget.getBoundingClientRect().top
    flushSync(() => setRowLimit(COLLAPSED_ROW_COUNT))
    const control = showNextRef.current
    if (!control) return
    control.focus({ preventScroll: true })
    window.scrollBy({
      top: control.getBoundingClientRect().top - before,
      behavior: 'instant',
    })
  }

  // The `aria-label` below is a TEST LOCATOR as well as an a11y name:
  // e2e/pages/radio.spec.ts scopes to `region "Shows"` to separate these cards
  // from the on-air box and playlists feed, which link the same show names.
  // One of those scoped queries clicks. Renaming it to match the visible
  // SectionHeader title would leave that query matching nothing; rename
  // SHOWS_REGION in the spec too.
  return (
    <section aria-label="Shows">
      <SectionHeader
        title="Shows — active first, sorted by latest playlist"
        as="h2"
        size="md"
      />

      {isLoading && (
        <div className="flex justify-center py-6">
          <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
        </div>
      )}

      {!isLoading && shows.length === 0 && (
        <p className="py-4 text-sm text-muted-foreground">No shows yet.</p>
      )}

      {!isLoading && shows.length > 0 && (
        <>
          <DenseTable variant="bare">
            <thead>
              <tr>
                <th>Show</th>
                <th>Host</th>
                <th>Schedule</th>
                <th>Genres</th>
                <th className="whitespace-nowrap w-16">Last</th>
                <th className="text-right w-12">Eps</th>
              </tr>
            </thead>
            <tbody ref={rowsRef}>
              {visible.map(show => (
                <ShowRow key={show.id} show={show} stationSlug={stationSlug} />
              ))}
            </tbody>
          </DenseTable>

          <div className="mt-2 flex flex-col gap-0.5 sm:flex-row sm:flex-wrap sm:items-baseline sm:gap-x-2">
            <p className="font-data text-xs text-muted-foreground">
              {shows.length > COLLAPSED_ROW_COUNT && (
                <>
                  <span className="max-sm:block">
                    {nextCount > 0 && `Showing ${formatCount(visible.length)} of `}
                    {formatCount(shows.length)} shows
                  </span>
                  <span className="max-sm:hidden"> · </span>
                </>
              )}
              <span>
                {formatCount(activeCount)} active
                {archivedCount > 0 && ` · ${formatCount(archivedCount)} inactive`}
              </span>
            </p>
            {shows.length > COLLAPSED_ROW_COUNT && (
              <div className="flex gap-5 sm:gap-2">
                {nextCount > 0 && (
                  <BracketLink
                    ref={showNextRef}
                    label={`Show next ${nextCount} →`}
                    onClick={showNext}
                    className={PHONE_TAP_TARGET_CLASS}
                  />
                )}
                {visible.length > COLLAPSED_ROW_COUNT && (
                  <BracketLink
                    label="Show fewer"
                    onClick={showFewer}
                    className={PHONE_TAP_TARGET_CLASS}
                  />
                )}
              </div>
            )}
          </div>
        </>
      )}
    </section>
  )
}

function ShowRow({
  show,
  stationSlug,
}: {
  show: RadioShowListItem
  stationSlug: string
}) {
  // PSY-1306: LAST renders viewer-local from the latest episode's window so
  // it agrees with the playlists feed one section up; windowless/undated
  // shows fall back to the station date (or '').
  const lastDate = airDateCellText(
    show.latest_starts_at,
    show.latest_ends_at,
    show.latest_air_date ?? ''
  ).dateLine
  const genres = (show.genre_tags ?? []).slice(0, 3).join(' · ')

  return (
    <tr className={cn(!isLifecycleActive(show) && 'opacity-60')}>
      <td>
        <Link
          href={`/radio/${stationSlug}/${show.slug}`}
          className="font-medium text-foreground hover:text-link transition-colors"
        >
          {show.name}
        </Link>
      </td>
      <td className="text-muted-foreground">{show.host_name ?? '—'}</td>
      <td className="whitespace-nowrap font-data text-xs text-muted-foreground">
        {show.schedule_display ?? '—'}
      </td>
      <td className="font-data text-xs text-muted-foreground">{genres || '—'}</td>
      <td className="whitespace-nowrap font-data text-xs uppercase text-muted-foreground">
        {lastDate || '—'}
      </td>
      <td className="text-right text-muted-foreground">{show.episode_count}</td>
    </tr>
  )
}
