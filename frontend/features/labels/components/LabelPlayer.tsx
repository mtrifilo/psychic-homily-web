'use client'

import { useState } from 'react'
import Link from 'next/link'
import { MusicEmbed } from '@/components/shared/MusicEmbed'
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

/**
 * The label page's one player: the roster artist the server picked, with a
 * caption naming them and their next show.
 *
 * Resolving a player costs a request to Bandcamp, and a page view may make only
 * one. The roster summary is read again after the server's rows paint, and that
 * answer can name another artist, so the first pick is held for as long as this
 * is mounted. Mount it keyed on the label, or one label's pick outlives a move
 * to another.
 *
 * The show is never held: the server's rows can be old enough to name one that
 * has happened, so the caption dates only what the latest roster says of the
 * artist playing, and nothing once that roster has moved on to another.
 */
export function LabelPlayer({ labelIdOrSlug }: { labelIdOrSlug: string | number }) {
  const { data } = useLabelRosterSummary({ labelIdOrSlug })
  const [held, setHeld] = useState<LabelPlayerArtist | null>(null)

  const artist = held ?? data?.player_artist ?? null
  if (!held && artist) setHeld(artist)

  if (!artist || !hasRenderableMusic({ bandcampAlbumUrl: artist.bandcamp_embed_url })) return null

  const latest = data?.player_artist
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
