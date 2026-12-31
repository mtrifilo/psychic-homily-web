'use client'

import { useState } from 'react'
import Link from 'next/link'
import { Loader2 } from 'lucide-react'
import { DenseTable, DenseTableGroupHeader } from '@/components/shared/DenseTable'
import { ENTITY_LINK_CLASS } from '@/components/shared/entityLink'
import { LoadFailedStatus } from '@/components/shared/LoadFailedStatus'
import { STACKED_OFF_LINE, stackedLayout } from '@/components/shared/stackedTable'
import { formatLocation, LOCATION_UNKNOWN } from '@/lib/formatLocation'
import { replayOnHydrate } from '@/lib/hydration/clickReplay'
import { pluralize } from '@/lib/pagedList'
import { cn } from '@/lib/utils'
import { formatShowDate } from '@/lib/utils/formatters'
import { useLabelArtistShows } from '../hooks/useLabelPage'
import { LABEL_UPCOMING_PHONE_ROWS, formatVenueDay, billedWithLine } from '../labelPage'
import type { LabelShow, LabelTouringArtist } from '../types'
import { placeOfShow } from './LabelShowTable'

/** Artist, Next show, Venue, City, and the control for the other shows. */
const COLUMN_COUNT = 5

/**
 * Below `sm` a row is the artist and the control on one line, and the next show
 * under them. The group headings are the only inset part.
 */
const LAYOUT = stackedLayout(
  'max-sm:grid max-sm:grid-cols-[minmax(0,1fr)_auto] max-sm:items-baseline max-sm:gap-x-3 max-sm:gap-y-0.5'
)

/** One of an artist's other dates, under their row and in its columns. */
function OtherShowRow({
  show,
  isLast,
  hiddenOnPhone,
}: {
  show: LabelShow
  isLast: boolean
  hiddenOnPhone: boolean
}) {
  const venue = show.venues?.[0]
  const place = placeOfShow(show)
  return (
    <tr
      role="row"
      className={cn(
        'max-sm:grid max-sm:grid-cols-[5.25rem_minmax(0,1fr)] max-sm:items-baseline max-sm:gap-x-2 max-sm:pl-4 max-sm:[&>td]:px-0 max-sm:[&>td]:py-1',
        !isLast && 'border-b-0!',
        hiddenOnPhone && 'max-sm:hidden'
      )}
    >
      <td role="cell" className="max-sm:sr-only" />
      <td role="cell" className="whitespace-nowrap font-data text-[13px]">
        <Link href={`/shows/${show.slug || show.id}`} className={ENTITY_LINK_CLASS.restrained}>
          {formatShowDate(show.event_date, show.state, false, venue?.timezone ?? null)}
        </Link>
      </td>
      <td role="cell" className="max-sm:text-[13px] max-sm:text-muted-foreground">
        {venue?.slug ? (
          <Link href={`/venues/${venue.slug}`} className={ENTITY_LINK_CLASS.restrained}>
            {venue.name}
          </Link>
        ) : (
          (venue?.name ?? 'Venue TBA')
        )}
        {place && (
          <span aria-hidden="true" className="sm:hidden">
            {` · ${place}`}
          </span>
        )}
      </td>
      <td role="cell" className={cn('text-muted-foreground', STACKED_OFF_LINE)}>
        {place ?? ''}
      </td>
      <td role="cell" className="max-sm:sr-only" />
    </tr>
  )
}

/**
 * One artist and the one show the row names. "14 more shows" opens the artist's
 * other dates under the row; it says so only when there are any.
 */
function ArtistRow({
  labelIdOrSlug,
  artist,
  placeOnPhone,
  hiddenOnPhone,
}: {
  labelIdOrSlug: string | number
  artist: LabelTouringArtist
  /** A Near row's city is in its heading, so on a phone it prints the venue. */
  placeOnPhone: 'venue' | 'city'
  hiddenOnPhone: boolean
}) {
  const [open, setOpen] = useState(false)
  const others = useLabelArtistShows({ labelIdOrSlug, artistId: artist.id, enabled: open })
  const { show } = artist
  const location = formatLocation({ city: show.venue_city, state: show.venue_state })
  const city = location === LOCATION_UNKNOWN ? null : location
  const venueName = show.venue_name || 'Venue TBA'
  const billedWith = billedWithLine(artist.billed_with_names, artist.billed_with_count)
  const count = pluralize(artist.other_show_count, 'more show', 'more shows')
  // Pending, not loading: offline, the read waits for the connection.
  const isOpening = open && others.isPending
  const failed = open && others.isLoadingError
  const rows = open && others.data ? others.data.filter(other => other.id !== show.id) : []
  const isOpen = open && others.data !== undefined

  return (
    <>
      <tr
        {...LAYOUT.row}
        className={cn(LAYOUT.row.className, rows.length > 0 && 'border-b-0!', hiddenOnPhone && 'max-sm:hidden')}
      >
        <td {...LAYOUT.cell} className="font-medium max-sm:col-start-1 max-sm:row-start-1">
          {artist.slug ? (
            <Link href={`/artists/${artist.slug}`} className={ENTITY_LINK_CLASS.restrained}>
              {artist.name}
            </Link>
          ) : (
            artist.name
          )}
          {billedWith && (
            <span className={cn('block text-[13px] font-normal text-muted-foreground', STACKED_OFF_LINE)}>
              {billedWith}
            </span>
          )}
        </td>
        <td
          {...LAYOUT.cell}
          className="font-data text-[13px] max-sm:col-span-full max-sm:row-start-2 sm:whitespace-nowrap"
        >
          <Link href={`/shows/${show.slug || show.id}`} className={ENTITY_LINK_CLASS.restrained}>
            {formatVenueDay(show.event_date) ?? show.event_date}
          </Link>
          {/* Hidden from assistive tech, which reads the same facts from the
              Artist, Venue and City cells. */}
          <span aria-hidden="true" className="font-sans text-muted-foreground sm:hidden">
            {` · ${placeOnPhone === 'city' && city ? city : venueName}`}
            {billedWith && ` · ${billedWith}`}
          </span>
        </td>
        <td {...LAYOUT.cell} className={STACKED_OFF_LINE}>
          {show.venue_slug ? (
            <Link href={`/venues/${show.venue_slug}`} className={ENTITY_LINK_CLASS.restrained}>
              {venueName}
            </Link>
          ) : (
            venueName
          )}
        </td>
        <td {...LAYOUT.cell} className={cn('text-muted-foreground', STACKED_OFF_LINE)}>
          {city ?? ''}
        </td>
        <td
          {...LAYOUT.cell}
          className={cn(
            'whitespace-nowrap font-data text-[13px] max-sm:col-start-2 max-sm:row-start-1 sm:text-right',
            artist.other_show_count === 0 && STACKED_OFF_LINE
          )}
        >
          {artist.other_show_count > 0 && (
            <>
              <button
                {...replayOnHydrate}
                type="button"
                aria-expanded={isOpen}
                aria-disabled={isOpening || undefined}
                aria-label={
                  isOpening
                    ? `Loading shows by ${artist.name}`
                    : isOpen
                      ? `Hide ${pluralize(artist.other_show_count, 'show', 'shows')} by ${artist.name}`
                      : `${count} by ${artist.name}`
                }
                onClick={() => {
                  if (isOpening) return
                  if (failed) void others.refetch()
                  else setOpen(!open)
                }}
                className="inline-flex min-h-5 items-center text-link underline-offset-2 hover:underline max-sm:-my-2 max-sm:min-h-9"
              >
                {isOpening ? (
                  <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin text-muted-foreground" />
                ) : isOpen ? (
                  `Hide ${pluralize(artist.other_show_count, 'show', 'shows')}`
                ) : (
                  count
                )}
              </button>
              <LoadFailedStatus failed={failed} className="whitespace-normal font-sans empty:hidden" />
            </>
          )}
        </td>
      </tr>
      {rows.map((other, index) => (
        <OtherShowRow
          key={other.id}
          show={other}
          isLast={index === rows.length - 1}
          hiddenOnPhone={hiddenOnPhone}
        />
      ))}
    </>
  )
}

/**
 * The label's touring artists, one row each, the ones playing the visitor's
 * cities first.
 *
 * A phone shows the first `LABEL_UPCOMING_PHONE_ROWS` rows across both groups,
 * by CSS, so the server HTML is the same for every viewport.
 */
export function LabelTouringTable({
  labelIdOrSlug,
  near,
  nearTitle,
  nearShows,
  everywhere,
  everywhereDetail,
}: {
  labelIdOrSlug: string | number
  near: LabelTouringArtist[]
  nearTitle: string
  nearShows: number
  everywhere: LabelTouringArtist[]
  everywhereDetail: string
}) {
  const everywherePhoneRows = Math.max(LABEL_UPCOMING_PHONE_ROWS - near.length, 0)
  // One keyed list over both groups, so a row that moves between them when the
  // visitor's city arrives stays open and keeps its focus.
  const rows: React.ReactElement[] = []
  if (near.length > 0) {
    rows.push(
      <DenseTableGroupHeader
        key="near"
        stacked
        title={nearTitle}
        colSpan={COLUMN_COUNT}
        detail={pluralize(nearShows, 'show', 'shows')}
      />
    )
  }
  for (const artist of near) {
    rows.push(
      <ArtistRow
        key={artist.id}
        labelIdOrSlug={labelIdOrSlug}
        artist={artist}
        placeOnPhone="venue"
        hiddenOnPhone={false}
      />
    )
  }
  if (everywhere.length > 0) {
    rows.push(
      <DenseTableGroupHeader
        key="everywhere"
        stacked
        title="Everywhere"
        colSpan={COLUMN_COUNT}
        detail={everywhereDetail}
        className={cn(everywherePhoneRows === 0 && 'max-sm:hidden')}
      />
    )
  }
  everywhere.forEach((artist, index) => {
    rows.push(
      <ArtistRow
        key={artist.id}
        labelIdOrSlug={labelIdOrSlug}
        artist={artist}
        placeOnPhone="city"
        hiddenOnPhone={index >= everywherePhoneRows}
      />
    )
  })

  return (
    <DenseTable aria-label="Upcoming shows by artist" {...LAYOUT.table}>
      <thead {...LAYOUT.head}>
        <tr {...LAYOUT.headRow}>
          <th {...LAYOUT.columnHeader} className="sm:w-[196px]">Artist</th>
          <th {...LAYOUT.columnHeader} className="whitespace-nowrap sm:w-[108px]">Next show</th>
          <th {...LAYOUT.columnHeader}>Venue</th>
          <th {...LAYOUT.columnHeader} className="sm:w-[150px]">City</th>
          <th {...LAYOUT.columnHeader} className="sm:w-[116px]">
            <span className="sr-only">Other shows</span>
          </th>
        </tr>
      </thead>
      <tbody {...LAYOUT.body}>{rows}</tbody>
    </DenseTable>
  )
}
