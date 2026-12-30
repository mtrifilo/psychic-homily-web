'use client'

import type { ReactNode } from 'react'
import Link from 'next/link'
import { BracketLink } from '@/components/shared/BracketLink'
import { DenseTable } from '@/components/shared/DenseTable'
import { STACKED_OFF_LINE } from '@/components/shared/stackedTable'
import {
  AirDateCellContent,
  airDateCellText,
  ArtistHops,
  isLiveNow,
  PlayedCell,
  previewToHops,
  STACKED_DATE_CELL_CLASS,
  STACKED_LINE_CELL_CLASS,
  STACKED_PLAYLIST_LAYOUT as LAYOUT,
  TracksCell,
} from '@/features/radio'
import type { RadioEpisodeListItem } from '@/features/radio'
import { unanchoredLinkHref } from '@/lib/socialLinks'
import { cn } from '@/lib/utils'

interface EpisodeArchiveTableProps {
  episodes: RadioEpisodeListItem[]
  stationSlug: string
  showSlug: string
}

/**
 * The show page's playlist archive (PSY-1051): one reverse-chron episode
 * table — date · episode title · played preview · tracks · [mp3]. The show
 * page IS its archive (WFMU model, locked PSY-1049 decision 4); there is no
 * separate episodes sub-page. Episode previews come from the PSY-1048
 * artist_preview extension on the episodes list — no per-row detail fetch.
 *
 * ONE element tree across the breakpoint, reflowed by CSS rather than swapped,
 * so no row's text is in the document twice. From `sm` up it is the
 * five-column table. Below `sm` the header row is visually hidden (it stays
 * for assistive tech) and each row is a three-line grid: date with tracks and
 * archive, then the title, then the played artists at full width, wrapping.
 * A line with nothing to say (no title, no played artists) is dropped there.
 */
export function EpisodeArchiveTable({
  episodes,
  stationSlug,
  showSlug,
}: EpisodeArchiveTableProps) {
  return (
    <DenseTable {...LAYOUT.table}>
      <thead {...LAYOUT.head}>
        <tr {...LAYOUT.headRow}>
          <th {...LAYOUT.columnHeader} scope="col" className="w-28">
            Date
          </th>
          <th {...LAYOUT.columnHeader} scope="col" className="w-48">
            Episode
          </th>
          <th {...LAYOUT.columnHeader} scope="col">
            Played
          </th>
          <th {...LAYOUT.columnHeader} scope="col" className="w-16 text-right">
            Tracks
          </th>
          <th {...LAYOUT.columnHeader} scope="col" className="w-20 text-right">
            <span className="sr-only">Archive</span>
          </th>
        </tr>
      </thead>
      <tbody {...LAYOUT.body}>
        {episodes.map(episode => {
          // Upcoming rows aren't linkable — there's no playlist yet, so a link
          // would lead to an empty, not-yet-aired page (PSY-1205).
          const episodeUrl = episode.is_upcoming
            ? undefined
            : `/radio/${stationSlug}/${showSlug}/${episode.air_date}`
          const isLive = isLiveNow(episode.starts_at, episode.ends_at)
          // Same gate as the episode page's Play-archive button, so one stored
          // value cannot link in the table and not on the page it links to.
          // BracketLink's own floor is a scheme prefix test on the raw string;
          // this decides the href BEFORE the primitive sees it, so a value the
          // gate refuses renders no bracket at all rather than a greyed one.
          const archiveHref = unanchoredLinkHref(episode.archive_url)
          // Same viewer-local date the cell shows — accessible names must not
          // announce a different day than the rendered text (PSY-1306).
          const cellDate = airDateCellText(episode.starts_at, episode.ends_at, episode.air_date, {
            withYear: true,
          }).dateLine
          const hops = previewToHops(episode.artist_preview)
          const archiveStatus = episode.is_upcoming ? (
            // Not yet aired: labelled rather than linked to an empty,
            // aired-looking [mp3] archive page.
            <span className="text-muted-foreground">upcoming</span>
          ) : isLive ? (
            <span className="text-link">
              <span aria-hidden="true" className="text-primary">●</span> live
            </span>
          ) : archiveHref ? (
            <BracketLink
              label="mp3"
              href={archiveHref}
              external
              // text-xs beats BracketLink's text-sm base; the enclosing
              // <td> already supplies font-data.
              variant="accent"
              className="text-xs"
              // Dates the row, because every row's bracket reads "mp3";
              // the new-tab half is BracketLink's to append.
              ariaLabel={`Listen to the ${cellDate} archive`}
            />
          ) : null

          return (
            <tr key={episode.id} {...LAYOUT.row}>
              {/* PSY-1306: viewer-local date (+ air-time block) — the same
                  AirDateCellContent treatment as the playlists feeds, with the
                  year (archives span years). */}
              <td {...LAYOUT.cell} className={cn('whitespace-nowrap', STACKED_DATE_CELL_CLASS)}>
                <MaybeLink
                  href={episodeUrl}
                  linkedClassName="font-data text-xs uppercase text-link hover:underline"
                  plainClassName="font-data text-xs uppercase text-muted-foreground"
                >
                  <AirDateCellContent
                    startsAt={episode.starts_at}
                    endsAt={episode.ends_at}
                    airDate={episode.air_date}
                    withYear
                  />
                </MaybeLink>
              </td>
              <td
                {...LAYOUT.cell}
                className={cn(
                  'wrap-anywhere',
                  STACKED_LINE_CELL_CLASS,
                  !episode.title && STACKED_OFF_LINE
                )}
              >
                {episode.title ? (
                  <MaybeLink
                    href={episodeUrl}
                    linkedClassName="text-link hover:underline"
                    plainClassName="text-muted-foreground"
                  >
                    {episode.title}
                  </MaybeLink>
                ) : (
                  <span className="text-muted-foreground/50" aria-hidden="true">
                    —
                  </span>
                )}
              </td>
              {/* Wraps at every width: the played names are the row's bridge
                  into the artist graph, so they are never clipped.
                  `wrap-anywhere` keeps one unbreakable name from widening the
                  table past its container. */}
              <PlayedCell isEmpty={hops.length === 0} className="wrap-anywhere">
                {hops.length > 0 ? (
                  <ArtistHops
                    hops={hops}
                    className="text-muted-foreground [&_a]:hover:text-link"
                  />
                ) : (
                  <span className="text-muted-foreground/50">&nbsp;</span>
                )}
              </PlayedCell>
              <TracksCell count={episode.play_count} />
              <td
                {...LAYOUT.cell}
                className="max-sm:col-start-3 max-sm:row-start-1 text-right whitespace-nowrap font-data text-xs"
              >
                {/* The gap before the archive status lives on the status, not
                    the grid, so a row without one keeps its tracks flush right. */}
                {archiveStatus && <span className="max-sm:pl-3">{archiveStatus}</span>}
              </td>
            </tr>
          )
        })}
      </tbody>
    </DenseTable>
  )
}

/**
 * Renders children inside a Link when `href` is set, else as a plain span. Lets
 * the archive show an upcoming (non-linkable) row's date/title as text — one
 * boolean (`linkable`) instead of a duplicated link-vs-text branch per cell.
 */
function MaybeLink({
  href,
  linkedClassName,
  plainClassName,
  children,
}: {
  href: string | undefined
  linkedClassName: string
  plainClassName: string
  children: ReactNode
}) {
  return href ? (
    <Link href={href} className={linkedClassName}>
      {children}
    </Link>
  ) : (
    <span className={plainClassName}>{children}</span>
  )
}
