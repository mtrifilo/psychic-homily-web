'use client'

import { Fragment, useState } from 'react'
import Link from 'next/link'
import { Loader2 } from 'lucide-react'
import { BracketLink, DenseTable, SectionHeader, formatCount } from '@/components/shared'
import { BRACKET_TAP_TARGET_CLASS } from '@/components/shared/showAllLink'
import { cn } from '@/lib/utils'
import { useStationEpisodes } from '../hooks/useStationEpisodes'
import { AirDateCellContent, airDateCellText } from './AirDateCell'
import {
  PlayedCell,
  STACKED_DATE_CELL_CLASS,
  STACKED_LINE_CELL_CLASS,
  STACKED_PLAYLIST_LAYOUT as LAYOUT,
  TracksCell,
} from './StackedPlaylistCells'
import type { RadioStationDetail, RadioStationEpisodeRow } from '../types'

const INITIAL_LIMIT = 10
const LOAD_MORE_STEP = 20
// The most rows the feed shows (the endpoint's limit cap). A station with more
// keeps the rest on its shows' own pages, and the line under the table says so.
const MAX_LIMIT = 100

interface StationPlaylistsFeedProps {
  station: RadioStationDetail
}

/**
 * "Latest playlists" dense table (PSY-1050): newest episodes across all of a
 * station's shows, from GET /radio-stations/{slug}/episodes (PSY-1048). The
 * feed is strictly per-station (PSY-1074) — a network flagship's tab shows
 * only its own playlists; channel shows live under their own tabs.
 *
 * Pagination is in-place: start at 10 rows, "More playlists" grows the query
 * limit by 20 (keepPreviousData keeps the table stable while the larger page
 * loads) up to the API's limit cap of 100.
 *
 * Below `sm` each row stacks, as in the show page's playlist archive.
 */
export function StationPlaylistsFeed({ station }: StationPlaylistsFeedProps) {
  const [limit, setLimit] = useState(INITIAL_LIMIT)
  const { data, isLoading, isFetching } = useStationEpisodes({
    stationSlug: station.slug,
    limit,
  })

  const episodes = data?.episodes ?? []
  const total = data?.total ?? 0

  const canLoadMore = episodes.length < total && limit < MAX_LIMIT
  const stopsShort = episodes.length >= MAX_LIMIT && total > episodes.length

  return (
    <section aria-label="Latest playlists">
      <SectionHeader title="Latest playlists" as="h2" size="md" />

      {isLoading && (
        <div className="flex justify-center py-6">
          <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
        </div>
      )}

      {!isLoading && episodes.length === 0 && (
        <p className="py-4 text-sm text-muted-foreground">No playlists logged yet.</p>
      )}

      {!isLoading && episodes.length > 0 && (
        <>
          <DenseTable variant="bare" {...LAYOUT.table}>
            <thead {...LAYOUT.head}>
              <tr {...LAYOUT.headRow}>
                <th {...LAYOUT.columnHeader} className="w-16">Date</th>
                <th {...LAYOUT.columnHeader}>Show</th>
                <th {...LAYOUT.columnHeader}>Played</th>
                <th {...LAYOUT.columnHeader} className="text-right w-16">Tracks</th>
              </tr>
            </thead>
            <tbody {...LAYOUT.body}>
              {episodes.map(row => (
                <PlaylistRow key={row.id} row={row} />
              ))}
            </tbody>
          </DenseTable>

          <div className="mt-2 flex items-baseline gap-2 max-sm:mt-0">
            {canLoadMore && (
              <BracketLink
                label={isFetching ? 'Loading…' : 'More playlists'}
                onClick={() => setLimit(l => Math.min(l + LOAD_MORE_STEP, MAX_LIMIT))}
                disabled={isFetching}
                className={BRACKET_TAP_TARGET_CLASS}
              />
            )}
            <span
              className={cn(
                'font-data text-xs text-muted-foreground',
                // The control's tap area supplies the space above; without it
                // the count needs its own.
                !canLoadMore && 'max-sm:mt-2'
              )}
            >
              {stopsShort
                ? `Showing the latest ${formatCount(episodes.length)} of ${formatCount(total)} playlists. Older playlists are on each show's page.`
                : `Showing ${formatCount(episodes.length)} of ${formatCount(total)} playlists`}
            </span>
          </div>
        </>
      )}
    </section>
  )
}

function PlaylistRow({ row }: { row: RadioStationEpisodeRow }) {
  const playlistUrl = `/radio/${row.station_slug}/${row.show_slug}/${row.air_date}`
  const showUrl = `/radio/${row.station_slug}/${row.show_slug}`
  // PSY-1298: date + time render fully viewer-local from the frozen air
  // window (stacked under the date, per the approved Figma frame); windowless
  // rows fall back to the station air_date, date-only. The deep-link stays
  // keyed on the station-dated air_date — the shown date can differ from the
  // URL segment for far-from-ET viewers (accepted design tradeoff). The
  // aria-label composes from the SAME airDateCellText the cell renders
  // (label-in-name: what a voice-control user says must match what they see).
  const { dateLine, timeBlock } = airDateCellText(
    row.starts_at,
    row.ends_at,
    row.air_date
  )

  return (
    <tr {...LAYOUT.row}>
      <td
        {...LAYOUT.cell}
        className={cn(
          'whitespace-nowrap font-data text-xs uppercase text-muted-foreground align-top',
          STACKED_DATE_CELL_CLASS
        )}
      >
        <Link
          href={playlistUrl}
          className="hover:text-foreground transition-colors"
          aria-label={`Playlist from ${dateLine}${timeBlock ? `, ${timeBlock}` : ''}`}
        >
          <AirDateCellContent
            startsAt={row.starts_at}
            endsAt={row.ends_at}
            airDate={row.air_date}
          />
        </Link>
      </td>
      <td {...LAYOUT.cell} className={STACKED_LINE_CELL_CLASS}>
        <Link
          href={showUrl}
          className="font-medium text-foreground hover:text-link transition-colors"
        >
          {row.show_name}
        </Link>
      </td>
      <PlayedCell
        isEmpty={!row.artist_preview?.length}
        className="text-muted-foreground"
      >
        <ArtistPreview artists={row.artist_preview} />
      </PlayedCell>
      <TracksCell count={row.play_count} />
    </tr>
  )
}

/**
 * Short " · "-joined artist preview. Matched artists (slug present) link into
 * the knowledge graph; unmatched names render as plain text — never a dead
 * link. An empty preview (no plays logged) renders an em dash.
 */
function ArtistPreview({
  artists,
}: {
  artists: RadioStationEpisodeRow['artist_preview']
}) {
  if (!artists || artists.length === 0) {
    return <span aria-hidden>—</span>
  }
  return (
    <>
      {artists.map((artist, i) => (
        <Fragment key={`${artist.artist_name}-${i}`}>
          {i > 0 && <span aria-hidden> · </span>}
          {artist.artist_slug ? (
            <Link
              href={`/artists/${artist.artist_slug}`}
              className="hover:text-foreground transition-colors"
            >
              {artist.artist_name}
            </Link>
          ) : (
            <span>{artist.artist_name}</span>
          )}
        </Fragment>
      ))}
    </>
  )
}
