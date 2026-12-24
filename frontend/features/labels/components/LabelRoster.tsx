'use client'

import { useMemo, useState } from 'react'
import Link from 'next/link'
import { Loader2 } from 'lucide-react'
import { BracketLink } from '@/components/shared/BracketLink'
import { DenseTable } from '@/components/shared/DenseTable'
import { SectionHeader } from '@/components/shared/SectionHeader'
import { ENTITY_LINK_CLASS } from '@/components/shared/entityLink'
import { STACKED_OFF_LINE, stackedTableLayout } from '@/components/shared/stackedTable'
import { formatLocation, LOCATION_UNKNOWN } from '@/lib/formatLocation'
import { cn } from '@/lib/utils'
import { useLabelRosterExpanded, useLabelRosterSummary } from '../hooks/useLabelPage'
import { formatVenueDay, nextPageCount, pluralize, uniqueById } from '../labelPage'
import { SHOW_ALL_LINK_CLASS } from './showAllLink'
import type { LabelRosterArtist } from '../types'

/** Below `sm` a row is the name and home city on one line, the next show under. */
const LAYOUT = stackedTableLayout('max-sm:grid-cols-[auto_minmax(0,1fr)]')

function homeOf(artist: LabelRosterArtist): string | null {
  const place = formatLocation({ city: artist.city, state: artist.state })
  return place === LOCATION_UNKNOWN ? null : place
}

/**
 * One artist: name, where they are based, and their next show.
 *
 * A quiet artist is a name and a city and nothing else: most of a roster has
 * nothing booked, and rows that each declare it are noise.
 */
function RosterRow({ artist, withNextShow }: { artist: LabelRosterArtist; withNextShow: boolean }) {
  const next = artist.next_show
  const home = homeOf(artist)
  const nextPlace = next ? formatLocation({ city: next.venue_city, state: next.venue_state }) : null
  const nextDay = next ? formatVenueDay(next.event_date) : null

  return (
    <tr {...LAYOUT.row}>
      <td {...LAYOUT.cell} className="font-medium max-sm:col-start-1 max-sm:row-start-1">
        {artist.slug ? (
          <Link href={`/artists/${artist.slug}`} className={ENTITY_LINK_CLASS.restrained}>
            {artist.name}
          </Link>
        ) : (
          artist.name
        )}
      </td>
      <td
        {...LAYOUT.cell}
        className={cn(
          'text-muted-foreground max-sm:col-start-2 max-sm:row-start-1 max-sm:truncate',
          !home && 'max-sm:hidden'
        )}
      >
        {home ?? ''}
      </td>
      {withNextShow && (
        <td
          {...LAYOUT.cell}
          className={cn(
            'font-data text-[13px] text-muted-foreground max-sm:col-span-full max-sm:row-start-2',
            !next && STACKED_OFF_LINE
          )}
        >
          {next && (
            <>
              {'next: '}
              <Link href={`/shows/${next.slug || next.id}`} className={ENTITY_LINK_CLASS.restrained}>
                {nextDay ?? next.event_date}
              </Link>
              {nextPlace && nextPlace !== LOCATION_UNKNOWN && ` · ${nextPlace}`}
            </>
          )}
        </td>
      )}
    </tr>
  )
}

interface LabelRosterProps {
  labelIdOrSlug: string | number
  /**
   * Where the roster can be seen on the map, for a label the map draws. A
   * desktop-only link beside the heading; omitted, there is no link.
   */
  mapHref?: string
}

/**
 * The roster, artists with a show booked first (soonest first), then A to Z.
 *
 * Ten rows, then "Show all N" opens the first 100 in place and "Show next 100"
 * pages on from there. The paged order moves as shows are booked, so a later
 * page can repeat an artist already on screen; repeats are dropped.
 */
export function LabelRoster({ labelIdOrSlug, mapHref }: LabelRosterProps) {
  const [expanded, setExpanded] = useState(false)
  const summary = useLabelRosterSummary({ labelIdOrSlug })
  const opened = useLabelRosterExpanded({ labelIdOrSlug, enabled: expanded })

  const openedRows = useMemo(
    () => (opened.data ? uniqueById(opened.data.pages.map(page => page.artists)) : null),
    [opened.data]
  )
  const latestPage = opened.data?.pages.at(-1)
  const openedTotal = latestPage?.total ?? summary.data?.total ?? 0
  const nextCount = nextPageCount(opened.data?.pages.length ?? 0, openedTotal)

  if (!summary.data) {
    if (summary.isError) return null
    return (
      <div className="flex justify-center py-6">
        <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
      </div>
    )
  }

  const total = summary.data.total
  if (total === 0) return null

  const rows = expanded && openedRows ? openedRows : (summary.data.artists ?? [])
  // A failed open puts "Show all" back, which retries.
  const openFailed = expanded && !openedRows && opened.isError
  // Booked artists sort first, so a page whose rows have no next show is a
  // roster with nothing booked: the column would be empty all the way down.
  const anyBooked = rows.some(artist => artist.next_show)

  return (
    <section>
      <SectionHeader
        title="Roster"
        count={total}
        as="h2"
        size="md"
        action={
          mapHref ? (
            <Link
              href={mapHref}
              className="hidden text-[13px] font-medium text-link underline-offset-2 hover:underline lg:inline"
            >
              See them on the map →
            </Link>
          ) : undefined
        }
      />
      {anyBooked && (
        <p className="mb-2 text-xs text-muted-foreground">
          Soonest first, then A to Z.
        </p>
      )}
      <DenseTable aria-label="Roster" {...LAYOUT.table}>
        <thead {...LAYOUT.head}>
          <tr {...LAYOUT.headRow}>
            <th {...LAYOUT.columnHeader} className="sm:w-[250px]">Artist</th>
            <th {...LAYOUT.columnHeader} className="sm:w-[190px]">Based in</th>
            {anyBooked && <th {...LAYOUT.columnHeader}>Next show</th>}
          </tr>
        </thead>
        <tbody {...LAYOUT.body}>
          {rows.map(artist => (
            <RosterRow key={artist.id} artist={artist} withNextShow={anyBooked} />
          ))}
        </tbody>
      </DenseTable>
      <div className="mt-2 space-y-1">
        {(!expanded || openFailed) && total > rows.length && (
          <button
            type="button"
            onClick={() => (openFailed ? void opened.refetch() : setExpanded(true))}
            className={SHOW_ALL_LINK_CLASS}
          >
            Show all {pluralize(total, 'artist', 'artists')} →
          </button>
        )}
        {expanded && !openedRows && !openFailed && <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" />}
        {expanded && openedRows && opened.hasNextPage && (
          <>
            <p className="font-data text-xs text-muted-foreground">
              Showing {openedRows.length.toLocaleString('en-US')} of {openedTotal.toLocaleString('en-US')} artists
            </p>
            <BracketLink
              label={`Show next ${nextCount} →`}
              onClick={() => void opened.fetchNextPage()}
              disabled={opened.isFetchingNextPage}
            />
            <p role="status" className="text-xs text-muted-foreground">
              {opened.isFetchNextPageError && !opened.isFetchingNextPage
                ? "Couldn't load more artists. Try again."
                : null}
            </p>
          </>
        )}
      </div>
    </section>
  )
}
