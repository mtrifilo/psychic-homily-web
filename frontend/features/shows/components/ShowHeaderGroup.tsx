'use client'

import { useId } from 'react'
import { cn } from '@/lib/utils'

/**
 * The small uppercase label of a show header group: THIS SHOW, THE VENUE,
 * ON THIS TOUR, LAST TIME HERE, ADMIN. Exported for the admin row, which sets
 * the same label inline rather than in a column.
 */
export const SHOW_HEADER_LABEL_CLASS =
  'text-xs tracking-widest text-muted-foreground'

interface ShowHeaderGroupProps {
  /** Printed as written: the labels are capitals in the copy, not in CSS. */
  label: string
  children: React.ReactNode
  /**
   * When set, the group is a `nav` landmark with this accessible name and the
   * visible label is plain text inside it. For a group that is navigation in
   * its own right (the gig timeline), whose landmark name says more than the
   * short label can.
   */
  landmarkLabel?: string
  className?: string
  'data-testid'?: string
}

/**
 * One labelled group of the show page header: a short label, then its
 * content.
 *
 * The label names the group for assistive tech (`role="group"` with
 * `aria-labelledby`) and is NOT a heading: the page's headings are the bill
 * and the sections, and five one-line groups announced as headings would
 * crowd the outline a screen reader user navigates by.
 *
 * Below `sm` the label sits above its content, as the phone frame draws it;
 * from `sm` it takes a fixed column beside the content, so every group's
 * content starts at the same x. Separate grids with one fixed first column
 * align as well as one shared grid would, and they let each group hide alone
 * without leaving an orphaned grid cell.
 */
export function ShowHeaderGroup({
  label,
  children,
  landmarkLabel,
  className,
  'data-testid': testId,
}: ShowHeaderGroupProps) {
  const labelId = useId()
  const layout = cn(
    'flex flex-col sm:grid sm:grid-cols-[5.75rem_minmax(0,1fr)] sm:items-baseline sm:gap-x-3',
    className
  )
  const labelElement = (
    <span id={labelId} className={SHOW_HEADER_LABEL_CLASS}>
      {label}
    </span>
  )

  if (landmarkLabel) {
    return (
      <nav aria-label={landmarkLabel} data-testid={testId} className={layout}>
        {labelElement}
        {children}
      </nav>
    )
  }
  return (
    <div
      role="group"
      aria-labelledby={labelId}
      data-testid={testId}
      className={layout}
    >
      {labelElement}
      {children}
    </div>
  )
}
