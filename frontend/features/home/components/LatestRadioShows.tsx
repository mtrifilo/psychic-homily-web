'use client'

import Link from 'next/link'
import { ChevronRight } from 'lucide-react'
import { useLazyGraphMount } from '@/components/graph/useLazyGraphMount'
import { useStationPreviews } from '@/features/radio/hooks'
import type { RadioStationPreview } from '@/features/radio/types'
import { cn } from '@/lib/utils'
import { HOME_ACCENT_LINK_CLASS } from './HomeCityShowsLink'

/**
 * LatestRadioShows (PSY-389, real data per PSY-1329): three station previews,
 * cards on the logged-out homepage (Figma `491:29`, section "Latest radio
 * shows"), rows on the signed-in home (Signed-in Home v2, `2167:33`).
 *
 * The call sign / city / one-line vibe are EDITORIAL (hand-written per
 * station, stable facts + curation — fine to hardcode). The show name and
 * artist line come from the station's newest aired episode, and the "live"
 * dot from its now-playing `on_air`, the same truthful signal as the /radio
 * dial strips. All stations are read in one request
 * (GET /radio/station-previews), which answers each station separately.
 *
 * Degrades gracefully: while loading, for a station with no aired episode
 * yet, or for a station or half the server could not read, the card or row
 * renders its editorial shell (call sign / city / vibe) without a show name,
 * never fictional data and never an error. Both deep-link to the station's
 * own /radio tab.
 *
 * No request is made until the section nears the viewport, so a visit that
 * never scrolls here makes no radio request; the editorial shell renders
 * meanwhile.
 */

interface StationEditorial {
  /** Station call sign (KEXP / WFMU / NTS). */
  station: string
  /** Station slug — the /radio/{slug} tab + API identifier. */
  slug: string
  /** Home city, shown next to the call sign. */
  city: string
  /** One-line "what it's like" for a newcomer. */
  vibe: string
}

// Slugs must track radio_stations.slug (seeded from backend/internal/seeddata/
// radio.go) — a renamed station silently degrades its card to the editorial
// shell (its preview answers not_found) while the href dead-links, so verify
// here on any station-slug migration.
//
// At most MAX_STATION_PREVIEW_SLUGS stations (features/radio/api.ts): the
// whole list goes in one previews request, and the server refuses a longer
// list outright, which would leave every station on its editorial shell.
export const STATIONS: ReadonlyArray<StationEditorial> = [
  {
    station: 'KEXP',
    slug: 'kexp',
    city: 'Seattle',
    vibe: 'Eclectic host’s-choice',
  },
  {
    station: 'WFMU',
    slug: 'wfmu',
    city: 'Jersey City',
    vibe: 'Freeform, anything-goes',
  },
  {
    station: 'NTS',
    slug: 'nts-radio',
    city: 'London',
    // Station-level line (the placeholder's "Global morning show" described
    // its fictional show, not the station) — owner may reword.
    vibe: 'Global, two live channels',
  },
]

const STATION_SLUGS = STATIONS.map(station => station.slug)

/** Max artist names in the card's artist line and in both forms' accessible
 *  names (the row shows no artist line). */
const ARTIST_PREVIEW_CAP = 3

/**
 * How the section draws its stations. `cards` is the logged-out homepage's
 * contract (see AnonymousHome); `rows` is the signed-in home's list, one
 * vocabulary at every width.
 */
export type LatestRadioShowsVariant = 'cards' | 'rows'

/** What a card or row shows from a station's preview. */
interface StationPreview {
  showName: string | undefined
  artists: string[]
  live: boolean
}

const NO_PREVIEW: StationPreview = { showName: undefined, artists: [], live: false }

/**
 * Reads one station's entry, shared by both forms so the card and the row
 * cannot disagree on what is live or what aired last. A half is read only
 * when the station and that half are `ok`; anything else is treated as no
 * data. Names are trimmed and blank ones dropped: a blank name would print
 * nothing, and in a card it would also collapse the line held for it.
 */
function toStationPreview(entry: RadioStationPreview | undefined): StationPreview {
  if (entry?.status !== 'ok') return NO_PREVIEW
  const latest =
    entry.latest_episode_status === 'ok' ? entry.latest_episode : null
  const nowPlaying = entry.now_playing_status === 'ok' ? entry.now_playing : null

  const showName = latest?.show_name?.trim() || undefined
  const artists = (latest?.artist_preview ?? [])
    .map(a => a.artist_name?.trim())
    .filter((name): name is string => Boolean(name))
    .slice(0, ARTIST_PREVIEW_CAP)
  const live = nowPlaying?.on_air === true

  return { showName, artists, live }
}

interface StationPreviewProps {
  editorial: StationEditorial
  preview: StationPreview
}

function StationCard({ editorial, preview }: StationPreviewProps) {
  const { showName, artists, live } = preview

  // aria-label REPLACES the accessible name computed from the card's content.
  // It opens with the card's first visible line (station · city), then the
  // live status, latest show, and up to ARTIST_PREVIEW_CAP artists.
  const ariaLabel = [
    `${editorial.station} · ${editorial.city}`,
    live ? '— live now' : '',
    showName ? `— latest: ${showName}` : '',
    artists.length > 0 ? `with ${artists.join(', ')}` : '',
    '. Open the station page.',
  ]
    .filter(Boolean)
    .join(' ')
    .replace(' .', '.')

  return (
    <Link
      href={`/radio/${editorial.slug}`}
      aria-label={ariaLabel}
      className="flex min-w-0 flex-1 flex-col gap-[7px] rounded-xl border border-border bg-card p-[18px] transition-colors hover:border-foreground/30 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
    >
      {/* One line in every state: when the live badge arrives it may truncate
          the city but can never wrap the row and change the card's height. */}
      <div className="flex items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-[7px]">
          <span className="shrink-0 font-data text-sm font-bold text-foreground">
            {editorial.station}
          </span>
          <span className="truncate text-xs text-muted-foreground">{editorial.city}</span>
        </div>
        {live && (
          <span className="flex shrink-0 items-center gap-1.5 text-xs text-muted-foreground">
            <span className="text-[8px] text-primary" aria-hidden>
              ●
            </span>
            live
          </span>
        )}
      </div>
      {/* The card's height must not depend on its data, so nothing moves when
          the data fills in after a scroll. Both data lines are always present
          (a non-breaking space until there is data) and truncate to one line.
          The aria-label above carries the data for assistive tech. */}
      <p
        className="truncate text-[15px] font-semibold text-foreground"
        data-placeholder={!showName || undefined}
      >
        {showName ?? '\u00a0'}
      </p>
      <p className="text-xs text-muted-foreground">{editorial.vibe}</p>
      <p
        className="truncate text-[13px] font-medium text-foreground"
        data-placeholder={artists.length === 0 || undefined}
      >
        {artists.length > 0 ? artists.join(' · ') : '\u00a0'}
      </p>
    </Link>
  )
}

/**
 * The signed-in home's station row (Figma `v2 / Radio row` 2167:79): an 8px
 * live-dot slot, "station · latest show" over "city · live now" or, off air,
 * "city · vibe", and a trailing chevron. The dot slot holds its width when the
 * station is off air so every row's text starts on the same edge. Both lines
 * truncate with a set line height, so the row's height does not depend on its
 * data.
 */
function StationRow({ editorial, preview }: StationPreviewProps) {
  const { showName, artists, live } = preview
  const title = showName
    ? `${editorial.station} · ${showName}`
    : editorial.station
  const detail = `${editorial.city} · ${live ? 'live now' : editorial.vibe}`

  // aria-label REPLACES the accessible name computed from the row's content.
  // It opens with the row's visible text in visual order, so a speech user
  // can say what they see (WCAG 2.5.3). The "Latest show" sentence follows
  // whenever the latest episode has a show name: line 1 sits beside "live now"
  // but names the newest imported episode, which need not be the show on air.
  const ariaLabel = [
    `${title}, ${detail}.`,
    showName
      ? `Latest show: ${showName}${
          artists.length > 0 ? ` with ${artists.join(', ')}` : ''
        }.`
      : '',
    'Open the station page.',
  ]
    .filter(Boolean)
    .join(' ')

  return (
    <Link
      href={`/radio/${editorial.slug}`}
      aria-label={ariaLabel}
      className="group flex min-h-12 items-center gap-2.5 py-[7px] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
    >
      <span
        aria-hidden
        data-live={live || undefined}
        className={cn('size-2 shrink-0 rounded-full', live && 'bg-primary')}
      />
      <span className="flex min-w-0 flex-1 flex-col gap-px">
        <span className="truncate text-sm leading-[18px] text-foreground">
          {title}
        </span>
        <span className="truncate text-xs leading-[14px] text-muted-foreground">
          {detail}
        </span>
      </span>
      <ChevronRight
        aria-hidden
        className="size-4 shrink-0 text-muted-foreground transition-colors group-hover:text-foreground"
      />
    </Link>
  )
}

export function LatestRadioShows({
  variant,
}: {
  variant: LatestRadioShowsVariant
}) {
  const asRows = variant === 'rows'
  // Observes the whole section, heading included, so the request starts once
  // the heading is within the hook's margin of the viewport.
  const { containerRef, isMounted: nearViewport } = useLazyGraphMount()
  const { data } = useStationPreviews(STATION_SLUGS, { enabled: nearViewport })
  const previewFor = (slug: string) =>
    toStationPreview(data?.stations?.find(entry => entry.slug === slug))
  return (
    <section
      ref={containerRef}
      aria-labelledby="home-radio-heading"
      className="flex w-full flex-col gap-4"
    >
      <div className="flex items-center justify-between gap-4">
        <h2
          id="home-radio-heading"
          className="min-w-0 text-2xl font-semibold tracking-tight text-foreground"
        >
          Latest radio shows
        </h2>
        <Link
          href="/radio"
          className={cn(
            'shrink-0 whitespace-nowrap',
            asRows
              ? HOME_ACCENT_LINK_CLASS
              : 'text-sm font-medium text-muted-foreground transition-colors hover:text-link hover:underline underline-offset-4'
          )}
        >
          {asRows ? 'All stations' : 'Browse all stations'} →
        </Link>
      </div>
      {asRows ? (
        <ul className="border-t border-border">
          {STATIONS.map(editorial => (
            <li key={editorial.slug} className="border-b border-border">
              <StationRow
                editorial={editorial}
                preview={previewFor(editorial.slug)}
              />
            </li>
          ))}
        </ul>
      ) : (
        <div className="flex flex-col gap-4 sm:flex-row sm:items-stretch">
          {STATIONS.map(editorial => (
            <StationCard
              key={editorial.slug}
              editorial={editorial}
              preview={previewFor(editorial.slug)}
            />
          ))}
        </div>
      )}
    </section>
  )
}
