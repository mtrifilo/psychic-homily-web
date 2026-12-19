'use client'

import { useId } from 'react'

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
  /**
   * The label and its content on one wrapping line at every width, as the
   * admin row draws them, instead of a label column.
   */
  inline?: boolean
  'data-testid'?: string
}

/**
 * One labelled group of the show page header: a short label (THIS SHOW,
 * THE VENUE, ON THIS TOUR, LAST TIME HERE, ADMIN), then its content.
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
  inline = false,
  'data-testid': testId,
}: ShowHeaderGroupProps) {
  const labelId = useId()
  const layout = inline
    ? 'flex flex-wrap items-center gap-2'
    : 'flex flex-col sm:grid sm:grid-cols-[5.75rem_minmax(0,1fr)] sm:items-baseline sm:gap-x-3'
  const labelElement = (
    <span id={labelId} className="text-xs tracking-widest text-muted-foreground">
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
