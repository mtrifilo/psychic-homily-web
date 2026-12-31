'use client'

import { Loader2 } from 'lucide-react'
import { cn } from '@/lib/utils'
import { LoadFailedStatus } from './LoadFailedStatus'
import { PHONE_TAP_TARGET_CLASS, SHOW_ALL_LINK_CLASS } from './showAllLink'

interface ShowAllInPlaceProps {
  /** The whole list, counted and named: "143 radio shows". */
  totalLabel: string
  /** What the rows are, in the plural: "radio shows". */
  noun: string
  /** Opens the list, or tries again after a failure. */
  onOpen: () => void
  isOpening: boolean
  openFailed: boolean
  /** A 44px tall tap target below `sm`. */
  phoneTapTarget?: boolean
  className?: string
}

/**
 * Under a shortened list that opens where it stands: "Show all N", and the
 * line that says the rest could not be loaded.
 *
 * One button through the wait and a failure: the spinner takes the label's
 * place and a keyboard user's focus stays on it. A press while it loads does
 * nothing.
 */
export function ShowAllInPlace({
  totalLabel,
  noun,
  onOpen,
  isOpening,
  openFailed,
  phoneTapTarget = false,
  className,
}: ShowAllInPlaceProps) {
  return (
    <div className={cn('flex flex-col items-start', className)}>
      <button
        type="button"
        onClick={() => {
          if (!isOpening) onOpen()
        }}
        aria-disabled={isOpening || undefined}
        aria-label={isOpening ? `Loading ${noun}` : undefined}
        className={cn(
          'inline-flex items-center',
          phoneTapTarget && PHONE_TAP_TARGET_CLASS,
          // The spinner is shorter than the label it replaces.
          phoneTapTarget ? 'sm:min-h-5' : 'min-h-5',
          SHOW_ALL_LINK_CLASS
        )}
      >
        {isOpening ? (
          <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin text-muted-foreground" />
        ) : (
          <>Show all {totalLabel} →</>
        )}
      </button>
      <LoadFailedStatus failed={openFailed} className="mt-1 empty:mt-0" />
    </div>
  )
}
