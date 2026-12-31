import Link from 'next/link'
import { DenseTable } from '@/components/shared/DenseTable'
import { formatCount } from '@/components/shared/paginationChrome'
import { STACKED_OFF_LINE, stackedLayout } from '@/components/shared/stackedTable'
import type { CityState } from '@/components/filters/CityFilters'
import { cn } from '@/lib/utils'
import { labelPlaceLine, nearCountText } from '../labelList'
import type { LabelListItem } from '../types'

/**
 * Stacked, the count column has a fixed width: the near text arrives after the
 * first paint, and a column that grew for it could rewrap the label's name and
 * move every row below.
 */
const LAYOUT = stackedLayout(
  'max-sm:relative max-sm:isolate max-sm:grid max-sm:grid-cols-[minmax(0,1fr)_9.5rem] max-sm:items-start max-sm:gap-x-3 max-sm:gap-y-0.5'
)

interface LabelListTableProps {
  labels: LabelListItem[]
  /** Upcoming shows near the visitor by label id; empty until they are known. */
  nearCounts: ReadonlyMap<number, number>
  /** The cities `nearCounts` was read for. */
  nearCities: CityState[]
}

/** The labels as a table, each row up to three stacked lines below `sm`. */
export function LabelListTable({ labels, nearCounts, nearCities }: LabelListTableProps) {
  return (
    <DenseTable
      {...LAYOUT.table}
      aria-label="Labels"
      className={cn(
        LAYOUT.table.className,
        'leading-5 sm:table-fixed max-sm:border-t max-sm:border-border',
        '[&_tbody_tr]:border-border [&_tbody_tr:last-child]:border-b [&_td]:py-[7px]'
      )}
    >
      <thead {...LAYOUT.head}>
        <tr {...LAYOUT.headRow}>
          <th {...LAYOUT.columnHeader} className="w-1/4">
            Label
          </th>
          <th {...LAYOUT.columnHeader} className="w-[22%]">
            Place
          </th>
          <th {...LAYOUT.columnHeader} className="w-[206px]">
            Upcoming shows
          </th>
          <th {...LAYOUT.columnHeader}>Artists</th>
        </tr>
      </thead>
      <tbody {...LAYOUT.body}>
        {labels.map(label => (
          <LabelRow
            key={label.id}
            label={label}
            near={nearCountText(nearCounts.get(label.id) ?? 0, nearCities)}
          />
        ))}
      </tbody>
    </DenseTable>
  )
}

function LabelRow({ label, near }: { label: LabelListItem; near: string | null }) {
  const place = labelPlaceLine(label)
  const count = label.upcoming_show_count
  const artists = label.artists ?? []

  return (
    <tr {...LAYOUT.row}>
      <td
        {...LAYOUT.cell}
        className="wrap-anywhere max-sm:col-start-1 max-sm:row-start-1 max-sm:leading-[22px]"
      >
        {/* Stacked, the link's overlay makes the whole row its tap area. */}
        <Link
          href={`/labels/${label.slug}`}
          className="font-medium text-foreground transition-colors hover:text-link max-sm:text-base max-sm:leading-[22px] max-sm:font-semibold max-sm:after:absolute max-sm:after:inset-0 max-sm:after:z-10"
        >
          {label.name}
        </Link>
      </td>
      <td
        {...LAYOUT.cell}
        className={cn(
          'text-muted-foreground max-sm:col-start-1 max-sm:row-start-2 max-sm:text-[13px] max-sm:leading-[18px]',
          !place && STACKED_OFF_LINE
        )}
      >
        {place}
      </td>
      <td
        {...LAYOUT.cell}
        className="text-[13px] max-sm:col-start-2 max-sm:row-span-2 max-sm:row-start-1"
      >
        {count !== undefined && <UpcomingCount count={count} near={near} />}
      </td>
      <td
        {...LAYOUT.cell}
        className={cn(
          'wrap-anywhere max-sm:text-[13px] max-sm:leading-[18px]',
          // Without a place the artists take its line, beside the near text.
          place
            ? 'max-sm:col-span-2 max-sm:row-start-3'
            : 'max-sm:col-start-1 max-sm:row-start-2',
          artists.length === 0 && STACKED_OFF_LINE
        )}
      >
        {count === 0 && artists.length > 0 && (
          <span className="text-muted-foreground">Roster: </span>
        )}
        {artists.map(artist => artist.name).join(', ')}
      </td>
    </tr>
  )
}

function UpcomingCount({ count, near }: { count: number; near: string | null }) {
  if (count === 0) {
    return (
      <span className="text-muted-foreground max-sm:block max-sm:text-right max-sm:leading-[22px]">
        <span className="sm:hidden">No shows booked</span>
        <span className="max-sm:hidden">None booked</span>
      </span>
    )
  }
  return (
    // The stacked minimum height is both lines, so the near text fills a place
    // already kept for it.
    <div className="flex items-baseline gap-2.5 max-sm:min-h-[42px] max-sm:flex-col max-sm:items-end max-sm:gap-0.5">
      <span className="max-sm:leading-[22px]">
        <span className="font-data font-medium tabular-nums max-sm:text-sm max-sm:leading-[22px] sm:inline-block sm:w-8 sm:text-right">
          {formatCount(count)}
        </span>
        <span className="text-muted-foreground sm:hidden">
          {count === 1 ? ' show' : ' shows'}
        </span>
      </span>
      {near && <span className="max-w-full min-w-0 truncate max-sm:leading-[18px]">{near}</span>}
    </div>
  )
}
