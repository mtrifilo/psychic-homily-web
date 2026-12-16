'use client'

import type { Ref } from 'react'
import Link from 'next/link'
import { X } from 'lucide-react'
import { markTitle, roomCardCopy, stackCardCopy, type VenueMark } from '../../nearbyVenues'

const LINK = 'text-link hover:underline underline-offset-4'

/**
 * The card a tap or click on a map mark opens: one room (its name, its next
 * show by bill, how many shows are coming up, its page), or a counted mark's
 * rooms, each a link.
 *
 * Docked by its parent above the map's OpenStreetMap credit, which it must
 * never cover, and no taller than its parent allows: a counted mark's rows
 * scroll inside it rather than push its title and close button off the map.
 * The close button has a 44px target for a finger; the parent closes it on
 * Escape.
 */
export function NearbyVenuesCard({
  mark,
  onClose,
  bottomPx,
  maxHeight,
  ref,
}: {
  mark: VenueMark
  onClose: () => void
  /** Distance from the map's bottom edge: above the credit, with a gap. */
  bottomPx: number
  /** The tallest the card may grow, as a CSS length. */
  maxHeight?: string
  ref?: Ref<HTMLDivElement>
}) {
  const title = markTitle(mark)
  return (
    <div
      ref={ref}
      role="group"
      aria-label={title}
      data-testid="nearby-venues-card"
      className="absolute inset-x-2 z-[5] flex flex-col rounded-md border border-border bg-card px-3 pt-2 pb-3 shadow-md"
      style={{ bottom: bottomPx, maxHeight }}
    >
      {mark.kind === 'room' ? (
        <RoomCardBody mark={mark} onClose={onClose} />
      ) : (
        <StackCardBody mark={mark} onClose={onClose} />
      )}
    </div>
  )
}

function CloseButton({ onClose, label }: { onClose: () => void; label: string }) {
  return (
    <button
      type="button"
      onClick={onClose}
      aria-label={`Close ${label}`}
      className="-mr-2 -mt-1 inline-flex size-11 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
    >
      <X aria-hidden className="size-4" />
    </button>
  )
}

function RoomCardBody({
  mark,
  onClose,
}: {
  mark: Extract<VenueMark, { kind: 'room' }>
  onClose: () => void
}) {
  const copy = roomCardCopy(mark.room.venue)
  return (
    <>
      <div className="flex items-start justify-between gap-2">
        <Link href={copy.href} className={`min-w-0 pt-2 text-base font-medium ${LINK}`}>
          {copy.name}
        </Link>
        <CloseButton onClose={onClose} label={copy.name} />
      </div>
      {copy.next && <p className="text-sm text-foreground">{copy.next}</p>}
      <div className="mt-1 flex items-baseline justify-between gap-3">
        <p className="text-sm text-muted-foreground tabular-nums">{copy.count ?? copy.quiet}</p>
        <Link href={copy.href} className={`shrink-0 text-sm font-medium ${LINK}`}>
          Venue page →
        </Link>
      </div>
    </>
  )
}

function StackCardBody({
  mark,
  onClose,
}: {
  mark: Extract<VenueMark, { kind: 'stack' }>
  onClose: () => void
}) {
  const copy = stackCardCopy(mark)
  return (
    <>
      <div className="flex items-start justify-between gap-2">
        <div className="min-w-0 pt-2">
          <p className="text-base font-semibold text-foreground">{copy.title}</p>
          {copy.note && <p className="text-xs text-muted-foreground">{copy.note}</p>}
        </div>
        <CloseButton onClose={onClose} label={copy.title} />
      </div>
      <ul className="mt-1 min-h-0 overflow-y-auto">
        {copy.rows.map((row) => (
          <li
            key={row.id}
            className="flex min-h-11 items-center justify-between gap-3 border-t border-border first:border-t-0"
          >
            <div className="min-w-0">
              <Link href={row.href} className={`block truncate text-sm font-medium ${LINK}`}>
                {row.name}
              </Link>
              {row.next && (
                <p className="text-xs text-muted-foreground">{row.next}</p>
              )}
            </div>
            <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
              {row.count}
            </span>
          </li>
        ))}
      </ul>
    </>
  )
}
