'use client'

import Link from 'next/link'
// Deep imports, not the barrels: `@/components/shared` and `@/features/shows`
// pull every shared component and the show mutation graph into this route.
import { DenseTable, DenseTableGroupHeader } from '@/components/shared/DenseTable'
import { ENTITY_LINK_CLASS } from '@/components/shared/entityLink'
import { STACKED_OFF_LINE } from '@/components/shared/stackedTable'
import { ShowBill } from '@/features/shows/components/ShowBill'
import { formatLocation, LOCATION_UNKNOWN } from '@/lib/formatLocation'
import { pluralize } from '@/lib/pagedList'
import { formatShowDate, formatShowMonthParts } from '@/lib/utils/formatters'
import { cn } from '@/lib/utils'
import type { LabelShow } from '../types'

/** Date, Artist, Venue, City. Group headings span all four. */
const COLUMN_COUNT = 4

export function placeOfShow(show: LabelShow): string | null {
  const venue = show.venues?.[0]
  const place = formatLocation({
    city: venue?.city ?? show.city,
    state: venue?.state ?? show.state,
  })
  return place === LOCATION_UNKNOWN ? null : place
}

/**
 * One show. A real table row at every width: on a phone the venue and city
 * cells are visually hidden (still read by assistive tech) and the artist cell
 * carries them as a second line, so the row reads date, then who, then where.
 */
function ShowRow({ show }: { show: LabelShow }) {
  const venue = show.venues?.[0]
  const timezone = venue?.timezone ?? null
  const day = formatShowDate(show.event_date, show.state, false, timezone)
  const { year } = formatShowMonthParts(show.event_date, show.state, timezone)
  const place = placeOfShow(show)
  const venueName = venue ? (
    venue.slug ? (
      <Link href={`/venues/${venue.slug}`} className={ENTITY_LINK_CLASS.restrained}>
        {venue.name}
      </Link>
    ) : (
      venue.name
    )
  ) : (
    'Venue TBA'
  )

  return (
    <tr>
      <td className="whitespace-nowrap font-data text-[13px]">
        <Link href={`/shows/${show.slug || show.id}`} className={ENTITY_LINK_CLASS.restrained}>
          {day}
          <span className="max-sm:block">
            <span className="max-sm:hidden">, </span>
            {year}
          </span>
        </Link>
      </td>
      <td>
        <ShowBill
          artists={show.artists ?? []}
          isCancelled={show.is_cancelled}
          isSoldOut={show.is_sold_out}
          linkTreatment="restrained"
        />
        {/* The phone's second line. Hidden from assistive tech, which reads the
            same facts from the Venue and City cells. */}
        <span aria-hidden="true" className="mt-0.5 block text-[13px] text-muted-foreground sm:hidden">
          {venue?.name ?? 'Venue TBA'}
          {place && ` · ${place}`}
        </span>
      </td>
      <td className={STACKED_OFF_LINE}>{venueName}</td>
      <td className={cn('whitespace-nowrap text-muted-foreground', STACKED_OFF_LINE)}>{place ?? ''}</td>
    </tr>
  )
}

/** The label's upcoming shows by date, the visitor's cities first. */
export function LabelShowTable({
  near,
  nearTitle,
  nearTotal,
  everywhere,
  everywhereDetail,
}: {
  near: LabelShow[]
  nearTitle: string
  nearTotal: number
  everywhere: LabelShow[]
  everywhereDetail: string
}) {
  return (
    <DenseTable aria-label="Upcoming shows">
      <thead className="max-sm:sr-only">
        <tr>
          <th className="sm:w-[150px]">Date</th>
          <th className="sm:w-[210px]">Artist</th>
          <th className={STACKED_OFF_LINE}>Venue</th>
          <th className={cn('sm:w-[170px]', STACKED_OFF_LINE)}>City</th>
        </tr>
      </thead>
      <tbody>
        {near.length > 0 && (
          <>
            <DenseTableGroupHeader
              title={nearTitle}
              colSpan={COLUMN_COUNT}
              detail={pluralize(nearTotal, 'show', 'shows')}
            />
            {near.map(show => (
              <ShowRow key={show.id} show={show} />
            ))}
          </>
        )}
        {everywhere.length > 0 && (
          <>
            <DenseTableGroupHeader title="Everywhere" colSpan={COLUMN_COUNT} detail={everywhereDetail} />
            {everywhere.map(show => (
              <ShowRow key={show.id} show={show} />
            ))}
          </>
        )}
      </tbody>
    </DenseTable>
  )
}
