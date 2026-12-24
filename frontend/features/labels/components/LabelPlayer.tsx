'use client'

import { useState } from 'react'
import Link from 'next/link'
import { BANDCAMP_EMBED_HEIGHT_PX, MusicEmbed } from '@/components/shared/MusicEmbed'
import { hasRenderableMusic } from '@/lib/musicAvailability'
import { useLabelRosterSummary } from '../hooks/useLabelPage'
import { formatVenueDay } from '../labelPage'
import type { LabelPlayerArtist } from '../types'

/** "playing Sun, Dec 27 in Chicago", or null for an artist with no show. */
function playingLine(show: LabelPlayerArtist['next_show']): string | null {
  if (!show) return null
  const day = formatVenueDay(show.event_date)
  if (!day) return null
  return show.venue_city ? `playing ${day} in ${show.venue_city}` : `playing ${day}`
}

function captionText(name: string, playing: string | null): string {
  return ['Bandcamp', name, ...(playing ? [playing] : [])].join(' · ')
}

/**
 * The label page's one player: the roster artist the server picked, with a
 * caption naming them and their next show.
 *
 * Resolving a player costs a request to Bandcamp, and a page view may make only
 * one. So the pick waits for the roster read made on mount, because the rows the
 * server rendered can be old enough to name an artist whose show has happened,
 * and is then held for as long as this is mounted. Rows already held stand in
 * when that read fails or cannot go out. Mount it keyed on the label, or one
 * label's pick outlives a move to another.
 *
 * The show is never held: the caption dates only what the latest roster says of
 * the artist playing, and nothing once that roster has moved on to another.
 */
export function LabelPlayer({ labelIdOrSlug }: { labelIdOrSlug: string | number }) {
  const { data, isFetching } = useLabelRosterSummary({ labelIdOrSlug })
  const [held, setHeld] = useState<LabelPlayerArtist | null>(null)

  const latest = data?.player_artist
  const artist = held ?? (isFetching ? null : latest)
  if (!held && artist) setHeld(artist)

  if (!artist) {
    // Room for the player the held rows promise, so the page below stays put.
    return latest ? (
      <div className="mt-4 max-w-2xl" aria-hidden="true" data-testid="label-player-pending">
        <div className="mb-2 rounded-md bg-muted/30" style={{ height: BANDCAMP_EMBED_HEIGHT_PX }} />
        <p className="invisible text-xs">
          {captionText(latest.name, playingLine(latest.next_show))}
        </p>
      </div>
    ) : null
  }
  if (!hasRenderableMusic({ bandcampAlbumUrl: artist.bandcamp_embed_url })) return null

  const playing = latest?.id === artist.id ? playingLine(latest.next_show) : null
  return (
    <div className="mt-4 max-w-2xl" data-testid="label-player">
      {/* The stored URL doubles as the profile link, so a page that turns out to
          hold no player leaves a link to it rather than a caption over nothing. */}
      <MusicEmbed
        bandcampAlbumUrl={artist.bandcamp_embed_url}
        bandcampProfileUrl={artist.bandcamp_embed_url}
        artistName={artist.name}
        compact
        lookUpOnce
      />
      <p className="text-xs text-muted-foreground">
        Bandcamp ·{' '}
        {artist.slug ? (
          <Link href={`/artists/${artist.slug}`} className="underline underline-offset-2 hover:text-foreground">
            {artist.name}
          </Link>
        ) : (
          artist.name
        )}
        {playing && ` · ${playing}`}
      </p>
    </div>
  )
}
