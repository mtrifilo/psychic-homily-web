'use client'

import { useMemo } from 'react'
import Link from 'next/link'
import { SectionHeader } from '@/components/shared'
import { badgeVariants } from '@/components/ui/badge'
import { cn } from '@/lib/utils'
import { actKey, showsStageHeadings, type ActKey } from '../lineupCoverage'
import type { FestivalArtist, FestivalCancelledDay, BillingTier } from '../types'
import { CancellationSource } from './CancellationNotice'
import {
  BILLING_TIER_ORDER,
  displayBillingTier,
  formatFestivalDay,
  getBillingTierLabel,
  getLineupOrderLine,
} from '../types'

interface FestivalLineupProps {
  artists: FestivalArtist[]
  /**
   * Group by day before billing tier. The consumer decides with
   * `showsDayHeadings`; without it every act is listed once, in one list,
   * apart from those of a cancelled day.
   */
  multiDay?: boolean
  /** The festival's stored `lineup_order`. */
  lineupOrder?: string
  /**
   * The festival's cancelled days. Each is shown under its own heading whatever
   * `multiDay` says, and whether or not an act is dated to it.
   */
  cancelledDays?: readonly FestivalCancelledDay[]
  /** The whole edition was cancelled, which says all that its days would. */
  editionCancelled?: boolean
  /** The festival's last day is over, so the page may say that nobody played. */
  ended?: boolean
}

interface TierGroup {
  tier: BillingTier
  artists: FestivalArtist[]
}

interface DayGroup {
  date: string | null
  label: string
  tiers: TierGroup[]
  /** Set when the day was cancelled. */
  cancelled?: FestivalCancelledDay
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
 * first known stage and kind, so that a fact stated only on another row still
 * shows. An act that played two stages is listed under the first, and one with
 * a row that was not cancelled is not marked cancelled.
 */
function groupArtistsByHighestTier(artists: FestivalArtist[]): TierGroup[] {
  const listed = new Set<ActKey>()
  const stages = new Map<ActKey, string>()
  const kinds = new Map<ActKey, string>()
  const standing = new Set<ActKey>()
  for (const row of artists) {
    const act = actKey(row)
    if (row.stage?.trim() && !stages.has(act)) stages.set(act, row.stage)
    if (row.act_kind?.trim() && !kinds.has(act)) kinds.set(act, row.act_kind)
    if (!row.cancelled_source_url) standing.add(act)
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
          cancelled_source_url: standing.has(actKey(artist))
            ? null
            : artist.cancelled_source_url,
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
 * stage last.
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
 * The lineup's groups in reading order. With `multiDay` that is every day, then
 * the acts with no known day. Without it, one unheaded list, then the cancelled
 * days: their acts must not read as part of a lineup that took place.
 */
function groupByDay(
  artists: FestivalArtist[],
  multiDay: boolean,
  cancelledDays: readonly FestivalCancelledDay[]
): DayGroup[] {
  const cancelledByDate = new Map(cancelledDays.map((day) => [day.day_date, day]))
  const byDate = new Map<string, FestivalArtist[]>(
    cancelledDays.map((day) => [day.day_date, []])
  )
  const rest: FestivalArtist[] = []

  for (const artist of artists) {
    const date = artist.day_date
    if (!date || !(multiDay || cancelledByDate.has(date))) {
      rest.push(artist)
      continue
    }
    const onDate = byDate.get(date)
    if (onDate) onDate.push(artist)
    else byDate.set(date, [artist])
  }

  const days: DayGroup[] = Array.from(byDate)
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([date, onDate]) => ({
      date,
      label: formatFestivalDay(date),
      tiers: groupByTier(onDate),
      cancelled: cancelledByDate.get(date),
    }))

  if (rest.length === 0) return days
  return multiDay
    ? [...days, { date: null, label: 'Day not known', tiers: groupByTier(rest) }]
    : [{ date: null, label: '', tiers: groupArtistsByHighestTier(rest) }, ...days]
}

const NO_DAYS: readonly FestivalCancelledDay[] = []

/**
 * Lineup display grouped by the billing level the source states. Headliners
 * get large text; acts with no stated level keep the API's order (the
 * source's order, else A to Z) under no heading, so the page never shows a
 * level nobody stated, split by stage when stages are known; DJs and hosts are
 * listed under their role. Every act is listed, however long the lineup.
 * Artists are links to their artist pages; text-only acts are plain text.
 *
 * Cancelled acts stay listed. A single one is struck through and marked; where
 * the day or the edition was cancelled, one mark covers its acts, which are
 * shown quietly and not struck one by one.
 */
export function FestivalLineup({
  artists,
  multiDay = false,
  lineupOrder,
  cancelledDays = NO_DAYS,
  editionCancelled = false,
  ended = false,
}: FestivalLineupProps) {
  const dayGroups = useMemo(
    () => groupByDay(artists, multiDay, editionCancelled ? NO_DAYS : cancelledDays),
    [artists, multiDay, cancelledDays, editionCancelled]
  )

  if (dayGroups.length === 0) {
    return null
  }

  const orderLine = editionCancelled
    ? `Announced before the cancellation.${ended ? ' Nobody played.' : ''}`
    : artists.length > 0 &&
      getLineupOrderLine(
        lineupOrder,
        artists.some((a) => displayBillingTier(a.billing_tier) === 'headliner')
      )

  return (
    <section>
      <SectionHeader
        title={editionCancelled ? 'Announced lineup' : 'Lineup'}
        as="h2"
        size="md"
      />
      {orderLine && (
        <p className="text-xs text-muted-foreground">{orderLine}</p>
      )}
      <div className="mt-6 space-y-8">
        {dayGroups.map((day, dayIdx) => (
          <div key={day.date ?? `day-${dayIdx}`}>
            {day.label && (
              <h3
                className={cn(
                  'text-lg font-semibold mb-4 pb-2 border-b border-border/50',
                  day.cancelled && 'mb-2 text-muted-foreground'
                )}
              >
                {day.label}
                {day.cancelled && (
                  <>
                    {' '}
                    <span
                      className={cn(
                        badgeVariants({ variant: 'destructive' }),
                        'ml-1 align-middle'
                      )}
                    >
                      Cancelled
                    </span>
                  </>
                )}
              </h3>
            )}
            {day.cancelled && (
              <p className="mb-4 text-xs text-muted-foreground">
                This day did not take place.{' '}
                {day.tiers.length > 0 &&
                  'These acts had been announced for it. '}
                <CancellationSource
                  url={day.cancelled.source_url}
                  of={`${day.label} was cancelled`}
                />
              </p>
            )}

            <div className="space-y-6">
              {day.tiers.map(tierGroup => (
                <TierSection
                  key={tierGroup.tier}
                  tierGroup={tierGroup}
                  heading={day.label ? 'h4' : 'h3'}
                  quiet={editionCancelled || !!day.cancelled}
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
  quiet,
}: {
  tierGroup: TierGroup
  /** One level below the heading the group sits under. */
  heading: 'h3' | 'h4'
  /** The day or the edition these acts were announced for was cancelled. */
  quiet: boolean
}) {
  const { tier, artists } = tierGroup

  if (tier === 'not_stated') {
    if (!showsStageHeadings(artists)) {
      return <ActLine tier={tier} artists={artists} quiet={quiet} />
    }
    return (
      <div className="space-y-6">
        {groupByStage(artists).map(({ stage, artists: stageArtists }) => (
          <div key={stage ?? 'stage-not-known'}>
            <Heading className={groupLabelClass}>
              {stage ?? 'Stage not known'}
            </Heading>
            <ActLine tier={tier} artists={stageArtists} quiet={quiet} />
          </div>
        ))}
      </div>
    )
  }

  const label = getBillingTierLabel(tier)
  return (
    <div>
      <Heading
        className={cn(
          groupLabelClass,
          tier === 'headliner' && 'font-bold',
          tier === 'headliner' && !quiet && 'text-link'
        )}
      >
        {tier === 'headliner' && artists.length > 1 ? `${label}s` : label}
      </Heading>
      <ActLine tier={tier} artists={artists} quiet={quiet} />
    </div>
  )
}

function ActLine({
  tier,
  artists,
  quiet,
}: {
  tier: BillingTier
  artists: FestivalArtist[]
  quiet: boolean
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
          <ActName tier={tier} artist={artist} quiet={quiet} />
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
  quiet,
}: {
  tier: BillingTier
  artist: FestivalArtist
  quiet: boolean
}) {
  const isStruck = !quiet && !!artist.cancelled_source_url
  const stateClass = (quiet || isStruck) && 'text-muted-foreground'
  const name = isStruck ? <s>{artist.artist_name}</s> : artist.artist_name
  // The space stands outside the span, or some engines drop it from the link's
  // name.
  const cancelledMark = isStruck && (
    <>
      {' '}
      <span className="text-xs font-normal text-destructive">cancelled</span>
    </>
  )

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
            tier === 'not_stated' && 'text-base text-muted-foreground',
            stateClass
          )}
        >
          {name}
        </span>
        {kind && (
          <span className="text-xs text-muted-foreground">{` (${kind})`}</span>
        )}
        {cancelledMark}
      </>
    )
  }

  return (
    <Link
      href={artist.artist_slug ? `/artists/${artist.artist_slug}` : '#'}
      className={cn(
        'transition-colors hover:text-link',
        tierClass,
        tier === 'not_stated' && 'text-base font-semibold text-foreground',
        stateClass
      )}
    >
      {name}
      {/* Inside the link: a strike is silent to a screen reader. */}
      {cancelledMark}
    </Link>
  )
}
