'use client'

import { useMemo } from 'react'
import Link from 'next/link'
import { cn } from '@/lib/utils'
import type { FestivalArtist, BillingTier } from '../types'
import {
  BILLING_TIER_ORDER,
  displayBillingTier,
  getBillingTierLabel,
} from '../types'

interface FestivalLineupProps {
  artists: FestivalArtist[]
  /** If true, group by day_date before billing tier */
  multiDay?: boolean
}

interface TierGroup {
  tier: BillingTier
  artists: FestivalArtist[]
}

interface DayGroup {
  date: string | null
  label: string
  tiers: TierGroup[]
}

/**
 * Groups artists by billing tier, maintaining the tier ordering.
 */
function groupByTier(artists: FestivalArtist[]): TierGroup[] {
  const tierMap = new Map<string, FestivalArtist[]>()

  for (const artist of artists) {
    const tier = displayBillingTier(artist.billing_tier)
    if (!tierMap.has(tier)) {
      tierMap.set(tier, [])
    }
    tierMap.get(tier)!.push(artist)
  }

  // Return in the defined display order
  const groups: TierGroup[] = []
  for (const tier of BILLING_TIER_ORDER) {
    const tierArtists = tierMap.get(tier)
    if (tierArtists && tierArtists.length > 0) {
      groups.push({ tier, artists: tierArtists })
    }
  }

  return groups
}

/**
 * Tier groups with each act listed once, under the highest of their tiers.
 * For a lineup shown without days, where an act's second row (another day,
 * or no known day) would read as a repeated name.
 */
function groupArtistsByHighestTier(artists: FestivalArtist[]): TierGroup[] {
  const listed = new Set<number | string | null>()
  return groupByTier(artists)
    .map(({ tier, artists: tierArtists }) => ({
      tier,
      artists: tierArtists.filter((artist) => {
        // A text-only act has no artist id; its name identifies it.
        const act = artist.text_only
          ? artist.artist_name.toLowerCase()
          : artist.artist_id
        if (listed.has(act)) return false
        listed.add(act)
        return true
      }),
    }))
    .filter((group) => group.artists.length > 0)
}

/**
 * Format a day date for display as a day header.
 */
function formatDayLabel(dateStr: string): string {
  const date = new Date(dateStr + 'T00:00:00')
  return date.toLocaleDateString('en-US', {
    weekday: 'long',
    month: 'long',
    day: 'numeric',
  })
}

/**
 * Lineup display grouped by the billing level the source states. Headliners
 * get large text; acts with no stated level keep the API's order (the
 * source's order, else A to Z) under no heading, so the page never shows a
 * level nobody stated; DJs and hosts are listed under their role.
 * Artists are links to their artist pages; text-only acts are plain text.
 */
export function FestivalLineup({ artists, multiDay = false }: FestivalLineupProps) {
  const dayGroups = useMemo((): DayGroup[] => {
    if (!multiDay) {
      return [
        {
          date: null,
          label: '',
          tiers: groupArtistsByHighestTier(artists),
        },
      ]
    }

    // Group by day_date first
    const dayMap = new Map<string, FestivalArtist[]>()
    const unassigned: FestivalArtist[] = []

    for (const artist of artists) {
      if (artist.day_date) {
        if (!dayMap.has(artist.day_date)) {
          dayMap.set(artist.day_date, [])
        }
        dayMap.get(artist.day_date)!.push(artist)
      } else {
        unassigned.push(artist)
      }
    }

    // Sort days chronologically
    const sortedDays = Array.from(dayMap.entries()).sort(([a], [b]) =>
      a.localeCompare(b)
    )

    const groups: DayGroup[] = sortedDays.map(([date, dayArtists]) => ({
      date,
      label: formatDayLabel(date),
      tiers: groupByTier(dayArtists),
    }))

    if (unassigned.length > 0) {
      groups.push({
        date: null,
        label: 'Additional Artists',
        tiers: groupByTier(unassigned),
      })
    }

    return groups
  }, [artists, multiDay])

  if (artists.length === 0) {
    return null
  }

  return (
    <div className="space-y-8">
      {dayGroups.map((day, dayIdx) => (
        <div key={day.date ?? `day-${dayIdx}`}>
          {day.label && (
            <h3 className="text-lg font-semibold mb-4 pb-2 border-b border-border/50">
              {day.label}
            </h3>
          )}

          <div className="space-y-6">
            {day.tiers.map(tierGroup => (
              <TierSection key={tierGroup.tier} tierGroup={tierGroup} />
            ))}
          </div>
        </div>
      ))}
    </div>
  )
}

function TierSection({ tierGroup }: { tierGroup: TierGroup }) {
  const { tier, artists } = tierGroup
  const nameClass = cn(
    tier === 'headliner' && 'text-xl md:text-2xl font-black text-foreground',
    tier === 'not_stated' && 'text-base font-semibold text-foreground/80',
    (tier === 'dj' || tier === 'host') &&
      'text-sm font-normal text-muted-foreground'
  )

  return (
    <div>
      {tier !== 'not_stated' && (
        <h4
          className={cn(
            'mb-3',
            tier === 'headliner'
              ? 'text-xs font-bold text-link'
              : 'text-xs font-medium text-muted-foreground/70'
          )}
        >
          {getBillingTierLabel(tier)}
        </h4>
      )}

      <div
        className={cn(
          'flex flex-wrap items-baseline',
          tier === 'headliner' ? 'gap-x-6 gap-y-2' : 'gap-x-3 gap-y-1'
        )}
      >
        {artists.map((artist, idx) => (
          <span key={artist.id} className="inline-flex items-baseline">
            {artist.text_only ? (
              <span className={nameClass}>{artist.artist_name}</span>
            ) : (
              <Link
                href={artist.artist_slug ? `/artists/${artist.artist_slug}` : '#'}
                className={cn('transition-colors hover:text-link', nameClass)}
              >
                {artist.artist_name}
              </Link>
            )}
            {idx < artists.length - 1 && (
              <span
                className={cn(
                  'mx-1 select-none',
                  tier === 'headliner'
                    ? 'text-primary/30 text-xl'
                    : 'text-muted-foreground/20 text-sm'
                )}
              >
                {'\u00b7'}
              </span>
            )}
          </span>
        ))}
      </div>
    </div>
  )
}
