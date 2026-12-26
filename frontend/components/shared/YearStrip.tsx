'use client'

import { useEffect, useId, useRef, useState } from 'react'
import Link from 'next/link'
import { cn } from '@/lib/utils'
import {
  formatCount,
  isPlainNavigationClick,
  navCurrentClass,
  navLinkClass,
  navStripClass,
  navStripListClass,
  navStripSeparatorClass,
} from './paginationChrome'

export interface YearStripEntry {
  /** Calendar year. Also the React key, so it must be unique in `years`. */
  year: number
  /**
   * Rows in that year. Entries at 0 are dropped, because an empty year is a
   * dead end, unless `keepEmptyYears` says otherwise.
   */
  count: number
  /** Fully built href, anchors included. The consumer owns URL shape. */
  href: string
  /**
   * What the year stands for did not take place. The year is a link, struck
   * through, with "(cancelled)" where the count would be. The current year is
   * not struck and says "(cancelled)" at every width. A count of 0 still drops
   * the year unless `keepEmptyYears` is set.
   */
  cancelled?: boolean
}

interface YearStripBaseProps {
  /**
   * Years in display order (newest first, by convention). Rendered as given —
   * this component never sorts, so the consumer's ordering is the contract.
   */
  years: YearStripEntry[]
  /** Selected year, or `null`/omitted when the unfiltered "all years" view is active. */
  currentYear?: number | null
  /** Accessible name for the `<nav>` landmark. Unique per page. */
  ariaLabel: string
  /**
   * Hide years past this many behind an "older" disclosure. Off by default; set
   * it on surfaces with a deep archive, where the strip would otherwise be a
   * long horizontal scroll. Hidden years stay in the DOM as real links so
   * crawlers still reach them.
   */
  collapseAfter?: number
  /**
   * Keep years whose count is 0, shown as the year alone. For strips where each year has a page of its
   * own, which exists whatever the count.
   */
  keepEmptyYears?: boolean
  /**
   * Below `sm`, show every year in the sideways-scrolling row (the
   * `collapseAfter` disclosure applies from `sm` up) and open it scrolled to
   * the current year.
   */
  scrollAllOnPhone?: boolean
  /** Fired with the target year (`null` for "all years") alongside navigation. */
  onNavigate?: (year: number | null) => void
  /** Extra classes on the `<nav>`. */
  className?: string
}

/**
 * Either an "all years" link leads the strip, or, where no all-years view
 * exists, a plain-text label the consumer must name. A filter strip that
 * forgot its href would otherwise leave the reader no way to clear the filter.
 */
export type YearStripProps = YearStripBaseProps &
  (
    | {
        allYearsHref: string
        /** Label for the leading link. Defaults to "All years". */
        allYearsLabel?: string
      }
    | { allYearsHref?: undefined; allYearsLabel: string }
  )

/**
 * Year filter strip for archive lists: `All years · 2026 (34) · 2025 (161) …`.
 * Composes above a {@link Pagination} row rather than being part of it — the
 * two navigate different axes and consumers mix and match.
 *
 * Every year is a real `<a href>`. Counts are hidden below the `sm` breakpoint
 * (the strip scrolls horizontally there and the numbers are the first thing to
 * lose), and the strip renders `null` when no year has any rows.
 *
 * Usage:
 *   <YearStrip
 *     ariaLabel="Filter shows by year"
 *     allYearsHref="/venues/the-rebel-lounge#venue-past-shows"
 *     currentYear={2025}
 *     years={[{ year: 2026, count: 34, href: '/venues/the-rebel-lounge/shows/2026' }]}
 *   />
 */
export function YearStrip({
  years,
  currentYear = null,
  allYearsHref,
  ariaLabel,
  allYearsLabel = 'All years',
  collapseAfter,
  keepEmptyYears = false,
  scrollAllOnPhone = false,
  onNavigate,
  className,
}: YearStripProps) {
  // Both comparisons also drop a NaN count rather than rendering "NaN".
  const visibleYears = years.filter((entry) =>
    keepEmptyYears ? entry.count >= 0 : entry.count > 0
  )

  // A non-finite year is treated as "no year selected". Beyond rendering
  // sensibly, this keeps the tracked-year comparison below from comparing NaN
  // to itself, which is never equal and would re-render forever.
  const selectedYear =
    currentYear !== null && Number.isFinite(currentYear) ? currentYear : null

  const collapseAt =
    collapseAfter !== undefined && collapseAfter > 0 ? collapseAfter : null
  const isCollapsible =
    collapseAt !== null && visibleYears.length > collapseAt + 1
  const headCount = isCollapsible ? collapseAt : visibleYears.length

  // Multiple strips can share a page (top and bottom of a list), so the
  // disclosure's aria-controls target has to be per-instance.
  const yearListId = useId()

  // Land expanded when the selected year is in the hidden tail, so the reader
  // can always see where they are without opening the disclosure first.
  const currentYearIsInTail =
    isCollapsible &&
    visibleYears.slice(headCount).some((entry) => entry.year === selectedYear)

  const [expanded, setExpanded] = useState(currentYearIsInTail)

  // These are <Link>s, so a click is usually a soft navigation that re-renders
  // this component rather than remounting it. Without this, the mount-time
  // initializer above is the only thing that ever opens the disclosure, and
  // selecting a tail year would leave the reader on a strip where nothing is
  // marked current. Re-checked only when the selected year actually changes,
  // so a reader's manual collapse is not fought on every render.
  const [trackedYear, setTrackedYear] = useState(selectedYear)
  if (trackedYear !== selectedYear) {
    setTrackedYear(selectedYear)
    if (currentYearIsInTail) setExpanded(true)
  }

  const navRef = useRef<HTMLElement>(null)
  useEffect(() => {
    const nav = navRef.current
    if (!scrollAllOnPhone || !nav) return
    const current = nav.querySelector('[aria-current="page"]')
    if (!current) return
    // Moves only the strip. `scrollIntoView` would scroll the page as well.
    const navBox = nav.getBoundingClientRect()
    const box = current.getBoundingClientRect()
    nav.scrollLeft +=
      box.left - navBox.left - (navBox.width - box.width) / 2
  }, [scrollAllOnPhone, selectedYear])

  if (visibleYears.length === 0) return null

  return (
    <nav
      ref={navRef}
      aria-label={ariaLabel}
      className={cn(
        navStripClass,
        // A sideways-scrolling row clips below its line box, which is where
        // the current year's underline is drawn.
        scrollAllOnPhone && '-mb-1.5 pb-1.5',
        className
      )}
      data-testid="year-strip"
    >
      <ul
        id={yearListId}
        className={navStripListClass}
      >
        <li className={cn(!allYearsHref && 'text-muted-foreground')}>
          {allYearsHref ? (
            <Link
              href={allYearsHref}
              aria-current={selectedYear === null ? 'page' : undefined}
              onClick={(event) => {
                if (isPlainNavigationClick(event)) onNavigate?.(null)
              }}
              className={cn(
                navLinkClass,
                selectedYear === null && navCurrentClass
              )}
            >
              {allYearsLabel}
            </Link>
          ) : (
            allYearsLabel
          )}
        </li>
        {visibleYears.map((entry, index) => {
          const isFolded = !expanded && index >= headCount
          const isCurrent = entry.year === selectedYear
          const detail = entry.cancelled
            ? ' (cancelled)'
            : entry.count > 0
              ? ` (${formatCount(entry.count)})`
              : ''
          return (
            <li
              key={entry.year}
              // Folded years keep their href in the DOM for crawlers while
              // `display: none`, from the attribute or the class, takes them out
              // of the accessibility tree and tab order.
              hidden={isFolded && !scrollAllOnPhone}
              className={cn(isFolded && scrollAllOnPhone && 'sm:hidden')}
            >
              {(allYearsHref || index > 0) && (
                <span aria-hidden="true" className={navStripSeparatorClass}>
                  ·
                </span>
              )}
              <Link
                href={entry.href}
                aria-current={isCurrent ? 'page' : undefined}
                onClick={(event) => {
                  if (isPlainNavigationClick(event)) onNavigate?.(entry.year)
                }}
                // Named explicitly so the detail survives the breakpoint that
                // hides it, and so name computation cannot drop the space
                // between the year and its detail (engines disagree about
                // separators between sibling text elements). The visible text
                // stays a subset of the name, so voice control still works.
                aria-label={`${entry.year}${detail}`}
                className={cn(
                  navLinkClass,
                  entry.cancelled && 'text-muted-foreground',
                  isCurrent && navCurrentClass
                )}
              >
                {/* The current year is underlined; a strike as well would
                    hide which mark it carries. */}
                {entry.cancelled && !isCurrent ? (
                  <s>{entry.year}</s>
                ) : (
                  entry.year
                )}
                {/* Details are the first casualty of a narrow viewport. A
                    cancelled current year keeps its own, having no strike. */}
                <span
                  className={cn(
                    !(entry.cancelled && isCurrent) && 'hidden sm:inline'
                  )}
                >
                  {detail}
                </span>
              </Link>
            </li>
          )
        })}
      </ul>
      {isCollapsible ? (
        <button
          type="button"
          aria-expanded={expanded}
          aria-controls={yearListId}
          onClick={() => setExpanded((open) => !open)}
          className={cn(
            navLinkClass,
            'whitespace-nowrap text-muted-foreground',
            scrollAllOnPhone && 'hidden sm:inline'
          )}
        >
          {expanded ? 'fewer' : 'older'}
          <span aria-hidden="true">{expanded ? ' ▴' : ' ▾'}</span>
        </button>
      ) : null}
    </nav>
  )
}
