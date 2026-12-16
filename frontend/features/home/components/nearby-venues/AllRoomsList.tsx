'use client'

import { useId, useState } from 'react'
import Link from 'next/link'
import { cn } from '@/lib/utils'
import { allRoomsListLabel, allRoomsToggleLabel, type AllRoomsRow } from '../../nearbyVenues'
import type { CityState } from '@/components/filters/CityFilters'

/** Room under the sticky top bar for a control focus scrolls up to. */
const TOP_BAR_CLEARANCE = 'scroll-mt-[calc(var(--topbar-height)+0.25rem)]'

/**
 * Every room the section holds, as links, for a reader who cannot use the
 * map: the canvas is hidden from assistive tech and the busiest-rooms list
 * beside it shows five rooms and only on wide screens.
 *
 * One tab stop while collapsed: a button, visually hidden until it takes
 * keyboard focus (the skip-link pattern), so the page looks as drawn to
 * pointer and touch readers while screen readers meet it in reading order at
 * every width. Opened, the list sits in the page under the map, and the
 * button stays visible so whoever opened it can close it. Collapsed on every
 * mount.
 *
 * Collapsed and unfocused it takes no space: its gap above appears only with
 * the button. Every focusable here clears the sticky top bar when focus
 * scrolls it into view from below (Shift+Tab); the 0.25rem is the focus ring.
 */
export function AllRoomsList({ rows, city }: { rows: readonly AllRoomsRow[]; city: CityState }) {
  const [open, setOpen] = useState(false)
  const listId = useId()

  return (
    <div className={open ? 'mt-2' : 'focus-within:mt-2'}>
      <button
        type="button"
        aria-expanded={open}
        aria-controls={listId}
        data-testid="nearby-venues-all-rooms-toggle"
        onClick={() => setOpen((was) => !was)}
        className={cn(
          'rounded-sm text-sm font-medium text-link focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
          TOP_BAR_CLEARANCE,
          !open && 'sr-only focus:not-sr-only',
        )}
      >
        {allRoomsToggleLabel(rows.length)}
      </button>
      <ul
        id={listId}
        hidden={!open}
        aria-label={allRoomsListLabel(city)}
        data-testid="nearby-venues-all-rooms"
        className="mt-2 border-t border-border"
      >
        {rows.map((row) => (
          <li
            key={row.id}
            className="flex items-baseline justify-between gap-3 border-b border-border py-2"
          >
            <span className="min-w-0">
              <Link
                href={row.href}
                className={cn('text-sm font-medium text-link hover:underline underline-offset-4', TOP_BAR_CLEARANCE)}
              >
                {row.name}
              </Link>
              {row.locality && (
                <span className="ml-2 text-xs text-muted-foreground">{row.locality}</span>
              )}
            </span>
            <span className="shrink-0 text-xs text-muted-foreground tabular-nums">{row.count}</span>
          </li>
        ))}
      </ul>
    </div>
  )
}
