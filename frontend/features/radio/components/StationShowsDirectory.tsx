'use client'

import { useRef, useState } from 'react'
import { flushSync } from 'react-dom'
import Link from 'next/link'
import { Loader2 } from 'lucide-react'
import { foldForSearch } from '@/lib/foldForSearch'
import { pluralize } from '@/lib/pagedList'
import { cn } from '@/lib/utils'
import { BracketLink, DenseTable, SectionHeader, formatCount } from '@/components/shared'
import { SearchField } from '@/components/shared/SearchField'
import { BRACKET_TAP_TARGET_CLASS } from '@/components/shared/showAllLink'
import {
  STACKED_OFF_LINE,
  stackedLayout,
} from '@/components/shared/stackedTable'
import { useRadioShows } from '../hooks/useRadioShows'
import { airDateCellText } from './AirDateCell'
import type { RadioShowListItem } from '../types'

const COLLAPSED_ROW_COUNT = 10

/** Rows each "Show next" adds, and the matches a search opens with. */
const ROWS_PER_STEP = 50

/** A directory with more shows than this gets the search field. */
const SEARCH_THRESHOLD = 12

/**
 * A stacked row is a block, not a grid, so that host and schedule flow as one
 * wrapping line of text. The date and the count are positioned against its
 * right edge: the right padding is their column, and the minimum height is
 * what their two lines need. A count too wide for the column wraps inside it.
 */
const LAYOUT = stackedLayout(
  'max-sm:relative max-sm:isolate max-sm:block max-sm:min-h-13 max-sm:pr-24 max-sm:leading-5 max-sm:wrap-anywhere'
)

/** The directory's one definition of "active" (count, dimming): the
 * janitor-maintained lifecycle signal — dormant and retired shows are the
 * historical bucket. */
const isLifecycleActive = (show: RadioShowListItem) =>
  show.lifecycle_state === 'active'

/** `needle` is folded already. */
const matchesSearch = (show: RadioShowListItem, needle: string) =>
  foldForSearch(show.name).includes(needle) ||
  foldForSearch(show.host_name ?? '').includes(needle)

const SEARCH_SCOPE_HINT = 'The search looks at show names and hosts.'

function searchSummary(term: string, shown: number, total: number): string {
  const quoted = `“${term}”`
  if (total === 0) return `No shows match ${quoted}.`
  if (shown < total) {
    return `Showing ${formatCount(shown)} of ${formatCount(total)} shows that match ${quoted}`
  }
  return `${pluralize(total, 'show matches', 'shows match')} ${quoted}`
}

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
 * step at a time and searching it are client-side, with no fetch and no loading
 * state. A search covers every show, not only the open rows, and has its own
 * row limit, so clearing it brings back the rows that were open.
 *
 * Below `sm` each row stacks: name, host with schedule, and genres on the left,
 * the latest playlist's date over the episode count on the right.
 */
export function StationShowsDirectory({
  stationId,
  stationSlug,
}: StationShowsDirectoryProps) {
  const [rowLimit, setRowLimit] = useState(COLLAPSED_ROW_COUNT)
  const [query, setQuery] = useState('')
  const [matchLimit, setMatchLimit] = useState(ROWS_PER_STEP)
  const searchRef = useRef<HTMLInputElement>(null)
  const rowsRef = useRef<HTMLTableSectionElement>(null)
  const showNextRef = useRef<HTMLButtonElement>(null)
  const { data, isLoading } = useRadioShows(stationId, { sort: 'latest' })

  const shows = data?.shows ?? []
  const opensInSteps = shows.length > COLLAPSED_ROW_COUNT
  const hasSearch = shows.length > SEARCH_THRESHOLD
  const term = hasSearch ? query.trim() : ''
  const needle = foldForSearch(term)
  const isSearching = needle !== ''
  const listed = isSearching
    ? shows.filter(show => matchesSearch(show, needle))
    : shows
  const visible = listed.slice(0, isSearching ? matchLimit : rowLimit)
  const nextCount = Math.min(ROWS_PER_STEP, listed.length - visible.length)
  const summary = searchSummary(term, visible.length, listed.length)
  // lifecycle_state, NOT the legacy is_active flag: is_active stays true for
  // nearly every row (it keeps dormant shows polling), which is how WFMU's
  // directory claimed "488 active" against a ~65-slot schedule (PSY-1326).
  const activeCount = shows.filter(isLifecycleActive).length
  // "inactive", not "archived": dormant is a leave-of-absence state
  // (seasonal churn, PSY-1152) — "archived" would claim these shows ended.
  const archivedCount = shows.length - activeCount

  const changeQuery = (next: string) => {
    setQuery(next)
    setMatchLimit(ROWS_PER_STEP)
  }

  // The control that clears leaves the page with the search, so the field takes
  // the focus. The browser counts a field under the sticky top bar as in view,
  // so the page scrolls here, and only when the bar would cover the field: its
  // scroll margin is the room the bar needs.
  const clearSearch = () => {
    flushSync(() => changeQuery(''))
    const field = searchRef.current
    if (!field) return
    field.focus({ preventScroll: true })
    const clearance = parseFloat(getComputedStyle(field).scrollMarginTop)
    if (field.getBoundingClientRect().top < clearance) {
      field.scrollIntoView({ block: 'start', behavior: 'instant' })
    }
  }

  // Focus goes to the first new row, which appears where the control was: a
  // keyboard user reads on from there, and the last step removes the control.
  const showNext = () => {
    const firstNew = visible.length
    const setLimit = isSearching ? setMatchLimit : setRowLimit
    flushSync(() => setLimit(firstNew + ROWS_PER_STEP))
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
        title="Shows: active first, sorted by latest playlist"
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

      {!isLoading && hasSearch && (
        <>
          <SearchField
            value={query}
            onChange={changeQuery}
            label="Find a show or host"
            inputRef={searchRef}
            className="mt-3 mb-1 sm:mb-2 sm:h-9 sm:w-80"
            inputClassName="scroll-mt-[calc(var(--topbar-height)+1rem)] max-sm:text-base"
          />
          {/* Typing changes the rows without moving focus, so the result is
              announced; its visible copies are hidden from assistive tech. */}
          <p role="status" className="sr-only">
            {isSearching &&
              (listed.length === 0 ? `${summary} ${SEARCH_SCOPE_HINT}` : summary)}
          </p>
        </>
      )}

      {!isLoading && isSearching && listed.length === 0 && (
        <div className="pt-3 text-sm">
          <div aria-hidden="true">
            <p className="wrap-anywhere">{summary}</p>
            <p className="mt-1 text-muted-foreground">{SEARCH_SCOPE_HINT}</p>
          </div>
          <BracketLink
            label="Clear search"
            onClick={clearSearch}
            className={cn('mt-1 sm:mt-2', BRACKET_TAP_TARGET_CLASS)}
          />
        </div>
      )}

      {!isLoading && listed.length > 0 && (
        <>
          <DenseTable variant="bare" {...LAYOUT.table}>
            <thead {...LAYOUT.head}>
              <tr {...LAYOUT.headRow}>
                <th {...LAYOUT.columnHeader}>Show</th>
                <th {...LAYOUT.columnHeader}>Host</th>
                <th {...LAYOUT.columnHeader}>Schedule</th>
                <th {...LAYOUT.columnHeader}>Genres</th>
                <th {...LAYOUT.columnHeader} className="whitespace-nowrap w-16">Last</th>
                <th {...LAYOUT.columnHeader} className="text-right w-12">Eps</th>
              </tr>
            </thead>
            <tbody ref={rowsRef} {...LAYOUT.body}>
              {visible.map(show => (
                <ShowRow key={show.id} show={show} stationSlug={stationSlug} />
              ))}
            </tbody>
          </DenseTable>

          <div className="mt-2 flex flex-col gap-0.5 sm:flex-row sm:flex-wrap sm:items-baseline sm:gap-x-2">
            <p
              className="font-data text-xs text-muted-foreground wrap-anywhere"
              aria-hidden={isSearching || undefined}
            >
              {isSearching ? (
                summary
              ) : (
                <>
                  {opensInSteps && (
                    <>
                      <span className="max-sm:block">
                        {nextCount > 0 && `Showing ${formatCount(visible.length)} of `}
                        {formatCount(shows.length)} shows
                      </span>
                      <span className="max-sm:hidden"> · </span>
                    </>
                  )}
                  {formatCount(activeCount)} active
                  {archivedCount > 0 && ` · ${formatCount(archivedCount)} inactive`}
                </>
              )}
            </p>
            {opensInSteps && (
              <div className="flex gap-5 sm:gap-2">
                {nextCount > 0 && (
                  <BracketLink
                    ref={showNextRef}
                    label={`Show next ${nextCount} →`}
                    onClick={showNext}
                    className={BRACKET_TAP_TARGET_CLASS}
                  />
                )}
                {isSearching && (
                  <BracketLink
                    label="Clear search"
                    onClick={clearSearch}
                    className={BRACKET_TAP_TARGET_CLASS}
                  />
                )}
                {!isSearching && visible.length > COLLAPSED_ROW_COUNT && (
                  <BracketLink
                    label="Show fewer"
                    onClick={showFewer}
                    className={BRACKET_TAP_TARGET_CLASS}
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
    <tr
      {...LAYOUT.row}
      className={cn(
        LAYOUT.row.className,
        !isLifecycleActive(show) && 'opacity-60'
      )}
    >
      <td {...LAYOUT.cell} className="max-sm:block">
        {/* Stacked, the link's overlay makes the whole row its tap area. The
            z-index puts it above the positioned date and count. */}
        <Link
          href={`/radio/${stationSlug}/${show.slug}`}
          className="font-medium text-foreground hover:text-link transition-colors max-sm:after:absolute max-sm:after:inset-0 max-sm:after:z-10"
        >
          {show.name}
        </Link>
      </td>
      <td
        {...LAYOUT.cell}
        className={cn(
          'text-muted-foreground max-sm:inline',
          !show.host_name && STACKED_OFF_LINE
        )}
      >
        {show.host_name || '—'}
      </td>
      <td
        {...LAYOUT.cell}
        className={cn(
          'whitespace-nowrap font-data text-xs text-muted-foreground max-sm:inline max-sm:whitespace-normal max-sm:leading-5',
          !show.schedule_display && STACKED_OFF_LINE
        )}
      >
        {show.host_name && show.schedule_display && (
          <span aria-hidden="true" className="font-sans text-sm sm:hidden">
            {'\u00a0· '}
          </span>
        )}
        {show.schedule_display || '—'}
      </td>
      <td
        {...LAYOUT.cell}
        className={cn(
          'font-data text-xs text-muted-foreground max-sm:mt-0.5 max-sm:block',
          !genres && STACKED_OFF_LINE
        )}
      >
        {genres || '—'}
      </td>
      <td
        {...LAYOUT.cell}
        className={cn(
          'whitespace-nowrap font-data text-xs uppercase text-muted-foreground max-sm:absolute max-sm:top-2.5 max-sm:right-0',
          !lastDate && STACKED_OFF_LINE
        )}
      >
        {lastDate || '—'}
      </td>
      <td
        {...LAYOUT.cell}
        className={cn(
          'text-right text-muted-foreground max-sm:absolute max-sm:right-0 max-sm:max-w-23 max-sm:font-data max-sm:text-xs',
          lastDate ? 'max-sm:top-7' : 'max-sm:top-2.5'
        )}
      >
        {show.episode_count}
        <span className="sm:hidden">
          {show.episode_count === 1 ? ' episode' : ' episodes'}
        </span>
      </td>
    </tr>
  )
}
