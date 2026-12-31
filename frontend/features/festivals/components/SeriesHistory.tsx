'use client'

import { useLayoutEffect, useRef, useState } from 'react'
import Link from 'next/link'
import { Loader2 } from 'lucide-react'
import { useSeriesComparison } from '../hooks/useFestivals'
import { getStatedLevelLabel } from '../types'
import type { ReturningArtist } from '../types'
import { Badge } from '@/components/ui/badge'
import { focusListRow } from '@/components/shared/focusListRow'
import { PHONE_TAP_TARGET_CLASS, SHOW_ALL_LINK_CLASS } from '@/components/shared/showAllLink'
import { pluralize } from '@/lib/pagedList'
import { cn } from '@/lib/utils'

/** Returning artists shown before "Show all". */
const RETURNING_SUMMARY_COUNT = 20

interface SeriesHistoryProps {
  seriesSlug: string
  editions: { year: number }[]
  enabled?: boolean
}

/**
 * The levels a returning artist was stated at, oldest first. The arrow alone
 * reads as "in every year", so when some years state none, each level says
 * which year it is from.
 */
function StatedLevels({ returning }: { returning: ReturningArtist }) {
  const stated = returning.years.flatMap((year) => {
    const label = getStatedLevelLabel(returning.tiers[String(year)])
    return label ? [{ year, label: label.toLowerCase() }] : []
  })
  if (stated.length === 0) return null
  const namesYears = stated.length < returning.years.length

  return (
    <div className="flex items-center gap-1 text-xs text-muted-foreground flex-wrap">
      {stated.map(({ year, label }, i) => (
        <span key={year} className="flex items-center gap-0.5">
          {i > 0 && (
            <span className="text-muted-foreground/40 mx-0.5">&rarr;</span>
          )}
          <span>{namesYears ? `${label} in ${year}` : label}</span>
        </span>
      ))}
    </div>
  )
}

/** The artists who came back, the first 20 until "Show all" opens the rest in place. */
function ReturningArtists({ artists }: { artists: ReturningArtist[] }) {
  const [showAll, setShowAll] = useState(false)
  const listRef = useRef<HTMLDivElement>(null)
  // The button is gone once the rows are here, so a keyboard reader goes on at
  // the first new one. Once per press: the router keeps a left page mounted, and
  // its effects run again on return with `showAll` still set.
  const justOpened = useRef(false)
  useLayoutEffect(() => {
    if (!justOpened.current) return
    justOpened.current = false
    focusListRow(listRef.current, RETURNING_SUMMARY_COUNT)
  }, [showAll])

  const shown = showAll ? artists : artists.slice(0, RETURNING_SUMMARY_COUNT)

  return (
    <div>
      <h3 className="text-sm font-semibold text-muted-foreground mb-3">
        Returning artists ({artists.length})
      </h3>
      <div ref={listRef} className="space-y-2">
        {shown.map((ra) => (
          <div key={ra.artist.id} className="flex items-center gap-3 text-sm">
            <Link
              href={`/artists/${ra.artist.slug}`}
              className="font-medium text-foreground hover:text-link transition-colors min-w-[120px]"
            >
              {ra.artist.name}
            </Link>
            <StatedLevels returning={ra} />
          </div>
        ))}
      </div>
      {shown.length < artists.length && (
        <button
          type="button"
          onClick={() => {
            justOpened.current = true
            setShowAll(true)
          }}
          className={cn('mt-2 sm:mt-2.5', PHONE_TAP_TARGET_CLASS, SHOW_ALL_LINK_CLASS)}
        >
          Show all {pluralize(artists.length, 'artist', 'artists')} →
        </button>
      )}
    </div>
  )
}

export function SeriesHistory({ seriesSlug, editions, enabled = true }: SeriesHistoryProps) {
  const years = editions.map((e) => e.year).sort((a, b) => a - b)

  const { data, isLoading } = useSeriesComparison({
    seriesSlug,
    years,
    enabled: enabled && years.length >= 2,
  })

  if (years.length < 2) {
    return null
  }

  if (isLoading) {
    return (
      <div className="flex justify-center py-4">
        <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
      </div>
    )
  }

  if (!data) {
    return null
  }

  const comparedYear = data.compared_year ?? null

  return (
    <div className="space-y-6">
      {/* Stats Summary */}
      <div className="flex flex-wrap gap-4">
        {data.editions.map((edition) => (
          <Link
            key={edition.festival_id}
            href={`/festivals/${edition.slug}`}
            className="flex flex-col items-center p-3 rounded-lg border border-border/50 bg-card hover:bg-muted/50 transition-colors min-w-[80px]"
          >
            <span className="text-lg font-bold">{edition.year}</span>
            {(edition.cancelled || edition.artist_count > 0) && (
              <span className="text-xs text-muted-foreground">
                {edition.cancelled
                  ? 'cancelled'
                  : `${edition.artist_count} artists`}
              </span>
            )}
          </Link>
        ))}
      </div>

      {/* Metrics */}
      {comparedYear !== null && (
        <div className="flex flex-wrap gap-6 text-sm">
          <div>
            <span className="text-muted-foreground">Retention:</span>{' '}
            <span className="font-medium">{(data.retention_rate * 100).toFixed(0)}%</span>
          </div>
          <div>
            <span className="text-muted-foreground">Lineup Growth:</span>{' '}
            <span className="font-medium">
              {data.lineup_growth > 0 ? '+' : ''}
              {(data.lineup_growth * 100).toFixed(0)}%
            </span>
          </div>
        </div>
      )}

      {/* Returning Artists */}
      {data.returning_artists.length > 0 && (
        // Keyed on the series: another one's list starts closed.
        <ReturningArtists key={seriesSlug} artists={data.returning_artists} />
      )}

      {/* Newcomers */}
      {comparedYear !== null && data.newcomers.length > 0 && (
        <div>
          <h3 className="text-sm font-semibold text-muted-foreground mb-3">
            {comparedYear} newcomers ({data.newcomers.length})
          </h3>
          <div className="flex flex-wrap gap-1.5">
            {data.newcomers.map((n) => {
              const level = getStatedLevelLabel(n.tier)
              return (
                <Link
                  key={n.artist.id}
                  href={`/artists/${n.artist.slug}`}
                >
                  <Badge variant="secondary" className="text-xs hover:bg-muted">
                    {n.artist.name}
                    {level && (
                      <span className="text-muted-foreground/60 ml-1">
                        {level.toLowerCase()}
                      </span>
                    )}
                  </Badge>
                </Link>
              )
            })}
          </div>
        </div>
      )}
    </div>
  )
}
