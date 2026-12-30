import type { ReactNode } from 'react'
import {
  STACKED_OFF_LINE,
  stackedTableLayout,
} from '@/components/shared/stackedTable'
import { cn } from '@/lib/utils'

const LAYOUT = stackedTableLayout('max-sm:grid-cols-[minmax(0,1fr)_auto_auto]')

/**
 * The layout of a playlist table (`DenseTable`): a table from `sm` up; below,
 * each row stacks into the date with the track count, then a title line, then
 * the played artists at full width. The stacked text starts at the section
 * heading's left edge.
 */
export const STACKED_PLAYLIST_LAYOUT = {
  ...LAYOUT,
  row: {
    ...LAYOUT.row,
    className: cn(LAYOUT.row.className, 'max-sm:gap-x-0 max-sm:px-0'),
  },
}

/** Places the date cell at the start of the stacked row's first line. */
export const STACKED_DATE_CELL_CLASS = 'max-sm:col-start-1 max-sm:row-start-1'

/** Gives a cell a full-width line of its own; an unbroken word wraps in it. */
export const STACKED_LINE_CELL_CLASS = 'max-sm:col-span-full max-sm:wrap-anywhere'

/**
 * The "Played" cell. The stacked row shows no column header, so the line labels
 * itself there; assistive tech has the header. An empty cell loses its line.
 */
export function PlayedCell({
  isEmpty,
  className,
  children,
}: {
  isEmpty: boolean
  className?: string
  children: ReactNode
}) {
  return (
    <td
      {...LAYOUT.cell}
      className={cn(
        STACKED_LINE_CELL_CLASS,
        isEmpty && STACKED_OFF_LINE,
        className
      )}
    >
      {!isEmpty && (
        <span
          aria-hidden="true"
          className="mr-2 text-xs text-muted-foreground sm:hidden"
        >
          Played
        </span>
      )}
      {children}
    </td>
  )
}

/** The "Tracks" cell. Stacked, it carries the unit its header names. */
export function TracksCell({ count }: { count: number }) {
  return (
    <td
      {...LAYOUT.cell}
      className="whitespace-nowrap text-right tabular-nums text-muted-foreground max-sm:col-start-2 max-sm:row-start-1 max-sm:font-data max-sm:text-xs"
    >
      {count}
      <span className="sm:hidden">{count === 1 ? ' track' : ' tracks'}</span>
    </td>
  )
}
