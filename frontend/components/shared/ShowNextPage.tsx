'use client'

import { cn } from '@/lib/utils'
import { BracketLink } from './BracketLink'
import { formatCount } from './paginationChrome'

interface ShowNextPageProps {
  /** Rows on screen. */
  shown: number
  /** The whole list, counted and named: "143 radio shows". */
  totalLabel: string
  /** What the rows are, in the plural: "radio shows". */
  noun: string
  /** How many rows the next page brings. */
  nextCount: number
  onShowNext: () => void
  isFetching: boolean
  isError: boolean
  /** Extra classes on the control. */
  controlClassName?: string
}

/**
 * Under a list opened in place that still has rows on the server: how much of
 * it is on screen, and the control that brings the next page.
 *
 * The control stays focusable while its page loads, so a keyboard user's place
 * survives the wait and a failure; a press in that time does nothing.
 */
export function ShowNextPage({
  shown,
  totalLabel,
  noun,
  nextCount,
  onShowNext,
  isFetching,
  isError,
  controlClassName,
}: ShowNextPageProps) {
  return (
    <>
      <p className="font-data text-xs text-muted-foreground">
        Showing {formatCount(shown)} of {totalLabel}
      </p>
      <BracketLink
        label={`Show next ${nextCount} →`}
        onClick={() => {
          if (!isFetching) onShowNext()
        }}
        aria-disabled={isFetching || undefined}
        className={cn(isFetching && 'opacity-50', controlClassName)}
      />
      <p role="status" className="text-xs text-muted-foreground">
        {isError && !isFetching ? `Couldn't load more ${noun}. Try again.` : null}
      </p>
    </>
  )
}
