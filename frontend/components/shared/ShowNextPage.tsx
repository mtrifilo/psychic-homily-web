'use client'

import { LoadFailedStatus } from './LoadFailedStatus'
import { LoadMoreBracket } from './LoadMoreBracket'
import { formatCount } from './paginationChrome'

interface ShowNextPageProps {
  /** Rows on screen. */
  shown: number
  /** The whole list, counted and named: "143 radio shows". */
  totalLabel: string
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
 */
export function ShowNextPage({
  shown,
  totalLabel,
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
      <LoadMoreBracket
        label={`Show next ${nextCount} →`}
        onPress={onShowNext}
        isLoading={isFetching}
        className={controlClassName}
      />
      <LoadFailedStatus failed={isError && !isFetching} />
    </>
  )
}
