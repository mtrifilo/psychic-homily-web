'use client'

import Link from 'next/link'
import { Calendar, MapPin, Users } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { EntityCardTitle } from '@/components/shared'
import { cn } from '@/lib/utils'
import {
  getFestivalStatusLabel,
  getFestivalStatusVariant,
  formatFestivalDateRange,
} from '../types'
import type { FestivalListItem } from '../types'

export type FestivalCardDensity = 'compact' | 'comfortable' | 'expanded'

/**
 * A festival's dates. A cancelled edition's are struck through, with the word
 * after them at every width (the year strip drops the word on a phone).
 */
function FestivalDates({ festival }: { festival: FestivalListItem }) {
  const dates = formatFestivalDateRange(festival.start_date, festival.end_date)
  if (festival.status !== 'cancelled') return dates
  return (
    <span className="whitespace-nowrap">
      <s>{dates}</s> (cancelled)
    </span>
  )
}

/** Follows a fact rather than leading one, so a wrapped line never starts with it. */
function PhoneFactDot() {
  return (
    <span aria-hidden="true" className="sm:hidden">
      {' ·'}
    </span>
  )
}

interface FestivalCardProps {
  festival: FestivalListItem
  density?: FestivalCardDensity
}

export function FestivalCard({
  festival,
  density = 'comfortable',
}: FestivalCardProps) {
  const location =
    festival.city && festival.state
      ? `${festival.city}, ${festival.state}`
      : festival.city ?? festival.state ?? null
  const festivalUrl = `/festivals/${festival.slug}`
  // The longer dates of a cancelled edition push the counts to a second line.
  const factsWrap = festival.status === 'cancelled' && 'flex-wrap'

  if (density === 'compact') {
    return (
      <article className="flex items-center gap-3 px-3 py-1.5 hover:bg-muted/50 rounded-md transition-colors max-sm:block max-sm:rounded-none max-sm:border-b max-sm:border-border max-sm:px-0">
        {festival.edition_year > 0 && (
          <span className="text-xs font-semibold text-muted-foreground shrink-0 tabular-nums max-sm:hidden">
            {festival.edition_year}
          </span>
        )}
        <Link
          href={festivalUrl}
          className="block font-medium text-sm hover:text-link max-sm:break-words sm:flex-1 sm:truncate"
        >
          {festival.name}
        </Link>
        {/* One line of facts under the name on a phone; from `sm` the wrapper
            has no box and the facts are columns of the row. The place is
            written twice, one copy per width, so that it is read out in the
            order it is shown: after the dates on a phone, before them wider. */}
        <div className="mt-0.5 flex flex-wrap gap-x-1 text-xs text-muted-foreground sm:contents">
          {location && (
            <span className="shrink-0 max-sm:hidden">{location}</span>
          )}
          <span className="sm:shrink-0">
            <FestivalDates festival={festival} />
            <PhoneFactDot />
          </span>
          {location && (
            <span className="sm:hidden">
              {location}
              <PhoneFactDot />
            </span>
          )}
          <span className="sm:shrink-0">{festival.artist_count} artists</span>
        </div>
      </article>
    )
  }

  if (density === 'expanded') {
    return (
      <article className="rounded-lg border border-border/50 bg-card transition-shadow hover:shadow-sm p-6">
        <div className="flex gap-4">
          {/* Date badge */}
          <div className="shrink-0 rounded-md bg-muted/50 flex flex-col items-center justify-center text-center h-20 w-20">
            <span className="text-lg font-bold leading-tight text-foreground">
              {festival.edition_year}
            </span>
          </div>

          {/* Text Content */}
          <div className="flex-1 min-w-0">
            <EntityCardTitle
              name={festival.name}
              href={festivalUrl}
              density="expanded"
            />

            <div className="flex items-center gap-2 flex-wrap mt-2">
              <Badge
                variant={getFestivalStatusVariant(festival.status)}
                className="px-1.5 py-0"
              >
                {getFestivalStatusLabel(festival.status)}
              </Badge>
              {location && (
                <span className="flex items-center gap-1 text-sm text-muted-foreground">
                  <MapPin className="h-3.5 w-3.5" />
                  {location}
                </span>
              )}
            </div>

            <div className={cn('mt-2 flex items-center gap-x-4 text-sm text-muted-foreground', factsWrap)}>
              <span className="flex items-center gap-1">
                <Calendar className="h-4 w-4" />
                <FestivalDates festival={festival} />
              </span>
              <span className="flex items-center gap-1">
                <Users className="h-4 w-4" />
                {festival.artist_count === 1
                  ? '1 artist'
                  : `${festival.artist_count} artists`}
              </span>
              {festival.venue_count > 0 && (
                <span className="text-sm text-muted-foreground">
                  {festival.venue_count === 1
                    ? '1 venue'
                    : `${festival.venue_count} venues`}
                </span>
              )}
            </div>
          </div>
        </div>
      </article>
    )
  }

  // Comfortable (default)
  return (
    <article className="rounded-lg border border-border/50 bg-card transition-shadow hover:shadow-sm p-4">
      <div className="flex gap-3">
        {/* Date badge */}
        <div className="shrink-0 rounded-md bg-muted/50 flex flex-col items-center justify-center text-center h-16 w-16">
          <span className="text-base font-bold leading-tight text-foreground">
            {festival.edition_year}
          </span>
        </div>

        {/* Text Content */}
        <div className="flex-1 min-w-0">
          <EntityCardTitle
            name={festival.name}
            href={festivalUrl}
            density="comfortable"
          />

          <div className="flex items-center gap-2 flex-wrap mt-1">
            <Badge
              variant={getFestivalStatusVariant(festival.status)}
              className="px-1.5 py-0"
            >
              {getFestivalStatusLabel(festival.status)}
            </Badge>
            {location && (
              <span className="flex items-center gap-1 text-sm text-muted-foreground">
                <MapPin className="h-3 w-3" />
                {location}
              </span>
            )}
          </div>

          <div className={cn('mt-1 flex items-center gap-x-3 text-sm text-muted-foreground', factsWrap)}>
            <span className="flex items-center gap-1">
              <Calendar className="h-3.5 w-3.5" />
              <FestivalDates festival={festival} />
            </span>
            <span className="flex items-center gap-1">
              <Users className="h-3.5 w-3.5" />
              {festival.artist_count === 1
                ? '1 artist'
                : `${festival.artist_count} artists`}
            </span>
          </div>
        </div>
      </div>
    </article>
  )
}
