'use client'

import { useId, useState } from 'react'
import Link from 'next/link'
import { plural } from '@/features/scenes/sceneCalendar'
import { cn } from '@/lib/utils'
import type { AllRoomsRow } from '../../nearbyVenues'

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
 */
export function AllRoomsList({ rows }: { rows: readonly AllRoomsRow[] }) {
  const [open, setOpen] = useState(false)
  const listId = useId()

  return (
    <div className="mt-2">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={listId}
        data-testid="nearby-venues-all-rooms-toggle"
        onClick={() => setOpen((was) => !was)}
        className={cn(
          'rounded-sm text-sm font-medium text-link focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
          !open && 'sr-only focus:not-sr-only',
        )}
      >
        List all {plural(rows.length, 'room')} on this map
      </button>
      <ul id={listId} hidden={!open} data-testid="nearby-venues-all-rooms" className="mt-2 border-t border-border">
        {rows.map((row) => (
          <li
            key={row.id}
            className="flex items-baseline justify-between gap-3 border-b border-border py-2"
          >
            <span className="min-w-0">
              <Link href={row.href} className="text-sm font-medium text-link hover:underline underline-offset-4">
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
