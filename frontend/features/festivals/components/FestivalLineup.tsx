'use client'

import { useMemo } from 'react'
import Link from 'next/link'
import { SectionHeader } from '@/components/shared'
import { cn } from '@/lib/utils'
import { actKey, type ActKey } from '../lineupCoverage'
import type { FestivalArtist, BillingTier } from '../types'
import {
  BILLING_TIER_ORDER,
  displayBillingTier,
  getBillingTierLabel,
  getLineupOrderLine,
} from '../types'

interface FestivalLineupProps {
  artists: FestivalArtist[]
  /** If true, group by day_date before billing tier */
  multiDay?: boolean
  /** The festival's stored `lineup_order`. */
  lineupOrder?: string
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
 * For a lineup shown without days, where an act's second row (another day, or
 * no known day) would read as a repeated name. The row kept takes the act's
 * first known stage and kind, so that a fact stated on another row is not lost.
 */
function groupArtistsByHighestTier(artists: FestivalArtist[]): TierGroup[] {
  const listed = new Set<ActKey>()
  const stages = new Map<ActKey, string>()
  const kinds = new Map<ActKey, string>()
  for (const row of artists) {
    const act = actKey(row)
    if (row.stage?.trim() && !stages.has(act)) stages.set(act, row.stage)
    if (row.act_kind?.trim() && !kinds.has(act)) kinds.set(act, row.act_kind)
  }
  return groupByTier(artists)
    .map(({ tier, artists: tierArtists }) => ({
      tier,
      artists: tierArtists
        .filter((artist) => {
          const act = actKey(artist)
          if (listed.has(act)) return false
          listed.add(act)
          return true
        })
        .map((artist) => ({
          ...artist,
          stage: stages.get(actKey(artist)) ?? null,
          act_kind: kinds.get(actKey(artist)) ?? null,
        })),
    }))
    .filter((group) => group.artists.length > 0)
}

interface StageGroup {
  /** Null when the source gives no stage for these acts. */
  stage: string | null
  artists: FestivalArtist[]
}

/**
 * Splits acts by stage, stages in the order they first appear and acts with no
 * stage last. A list where no act has a stage is one group.
 */
function groupByStage(artists: FestivalArtist[]): StageGroup[] {
  const byStage = new Map<string, FestivalArtist[]>()
  const noStage: FestivalArtist[] = []

  for (const artist of artists) {
    const stage = artist.stage?.trim()
    if (!stage) {
      noStage.push(artist)
      continue
    }
    const onStage = byStage.get(stage)
    if (onStage) onStage.push(artist)
    else byStage.set(stage, [artist])
  }

  const groups: StageGroup[] = Array.from(byStage, ([stage, onStage]) => ({
    stage,
    artists: onStage,
  }))
  if (noStage.length > 0) groups.push({ stage: null, artists: noStage })
  return groups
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
<<<<<<< HEAD
 * level nobody stated, split by stage when stages are known; DJs and hosts are
 * listed under their role. Every act is listed, however long the lineup.
 * Artists are links to their artist pages.
=======
 * level nobody stated; DJs and hosts are listed under their role.
 * Artists are links to their artist pages; text-only acts are plain text.
>>>>>>> origin/PSY-2923/text-only-lineup-rows
 */
export function FestivalLineup({
  artists,
  multiDay = false,
  lineupOrder,
}: FestivalLineupProps) {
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
        label: 'Day not known',
        tiers: groupByTier(unassigned),
      })
    }

    return groups
  }, [artists, multiDay])

  if (artists.length === 0) {
    return null
  }

  const orderLine = getLineupOrderLine(lineupOrder)

  return (
    <section>
      <SectionHeader title="Lineup" as="h2" size="md" />
      {orderLine && (
        <p className="text-xs text-muted-foreground">{orderLine}</p>
      )}
      <div className="mt-6 space-y-8">
        {dayGroups.map((day, dayIdx) => (
          <div key={day.date ?? `day-${dayIdx}`}>
            {day.label && (
              <h3 className="text-lg font-semibold mb-4 pb-2 border-b border-border/50">
                {day.label}
              </h3>
            )}

            <div className="space-y-6">
              {day.tiers.map(tierGroup => (
                <TierSection
                    key={tierGroup.tier}
                    tierGroup={tierGroup}
                    heading={day.label ? 'h4' : 'h3'}
                  />
              ))}
            </div>
          </div>
        ))}
      </div>
    </section>
  )
}

const groupLabelClass = 'mb-3 text-xs font-medium text-muted-foreground'

function TierSection({
  tierGroup,
  heading: Heading,
}: {
  tierGroup: TierGroup
  /** One level below the heading the group sits under. */
  heading: 'h3' | 'h4'
}) {
  const { tier, artists } = tierGroup

  if (tier === 'not_stated') {
    const stages = groupByStage(artists)
    const stagesKnown = stages.some((group) => group.stage !== null)
    return (
      <div className="space-y-6">
        {stages.map(({ stage, artists: stageArtists }) => (
          <div key={stage ?? 'stage-not-known'}>
            {stagesKnown && (
              <Heading className={groupLabelClass}>
                {stage ?? 'Stage not known'}
              </Heading>
            )}
            <ActLine tier={tier} artists={stageArtists} />
          </div>
        ))}
      </div>
    )
  }

  const label = getBillingTierLabel(tier)
  return (
    <div>
      <Heading
        className={
          tier === 'headliner' ? 'mb-3 text-xs font-bold text-link' : groupLabelClass
        }
      >
        {tier === 'headliner' && artists.length > 1 ? `${label}s` : label}
      </Heading>
      <ActLine tier={tier} artists={artists} />
    </div>
  )
}

function ActLine({
  tier,
  artists,
}: {
  tier: BillingTier
  artists: FestivalArtist[]
}) {
  return (
    <div
      className={cn(
        'flex flex-wrap items-baseline',
        tier === 'headliner' ? 'gap-x-6 gap-y-2' : 'gap-x-1 gap-y-1'
      )}
    >
      {artists.map((artist, idx) => (
        <span key={artist.id} className="min-w-0 break-words">
          <ActName tier={tier} artist={artist} />
          {idx < artists.length - 1 && (
            <span
              className={cn(
                'ml-1 select-none',
                tier === 'headliner'
                  ? 'text-primary/30 text-xl'
                  : 'text-muted-foreground text-sm'
              )}
            >
              {'\u00b7'}
            </span>
          )}
        </span>
      ))}
    </div>
  )
}

/** A linked artist, or a text-only act: quiet text with the source's kind. */
function ActName({
  tier,
  artist,
}: {
  tier: BillingTier
  artist: FestivalArtist
}) {
  const tierClass = cn(
    tier === 'headliner' && 'text-xl md:text-2xl font-black text-foreground',
    (tier === 'dj' || tier === 'host') &&
      'text-sm font-normal text-muted-foreground'
  )

  if (artist.text_only) {
    const kind = artist.act_kind?.trim()
    return (
      <>
        <span
          className={cn(
            tierClass,
            tier === 'not_stated' && 'text-base text-muted-foreground'
          )}
        >
          {artist.artist_name}
        </span>
        {kind && (
          <span className="text-xs text-muted-foreground">{` (${kind})`}</span>
        )}
      </>
    )
  }

  return (
    <Link
      href={artist.artist_slug ? `/artists/${artist.artist_slug}` : '#'}
      className={cn(
        'transition-colors hover:text-link',
        tierClass,
        tier === 'not_stated' && 'text-base font-semibold text-foreground'
      )}
    >
      {artist.artist_name}
    </Link>
  )
}
