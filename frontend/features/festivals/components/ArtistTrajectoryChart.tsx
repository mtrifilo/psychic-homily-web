'use client'

import { useState } from 'react'
import Link from 'next/link'
import { Loader2 } from 'lucide-react'
import { BracketLink } from '@/components/shared/BracketLink'
import { useArtistFestivalTrajectory } from '../hooks/useFestivals'
import { cn } from '@/lib/utils'
import { displayBillingTier, getStatedLevelLabel } from '../types'
import type { ArtistTrajectory } from '../types'

interface ArtistTrajectoryChartProps {
  artistIdOrSlug: string | number
  enabled?: boolean
  /**
   * Start collapsed (PSY-644 dense main column). Renders the header with a
   * `[Show]`/`[Hide]` toggle; the body renders only when expanded. The data
   * fetch stays eager (matches the pre-PSY-644 behavior and the established
   * sidebar/main-column pattern); when there's no festival history the
   * component returns null so the section disappears entirely.
   */
  defaultCollapsed?: boolean
}

/** The level a source stated for the act, or nothing when none did. */
function StatedLevel({ tier }: { tier: string }) {
  const label = getStatedLevelLabel(tier)
  if (!label) return null
  return (
    <>
      {' '}
      <span
        className={cn(
          'ml-0.5 text-xs',
          displayBillingTier(tier) === 'headliner'
            ? 'font-bold text-link'
            : 'font-normal text-muted-foreground'
        )}
      >
        {label}
      </span>
    </>
  )
}

function AppearanceRows({ data }: { data: ArtistTrajectory }) {
  // The API answers oldest first; the page reads newest first.
  const newestFirst = [...data.appearances].reverse()
  return (
    <>
      <div className="flex items-baseline gap-4 pb-1.5 border-b border-border/60 text-xs uppercase tracking-[0.08em] text-muted-foreground">
        <span className="w-12 shrink-0">Year</span>
        <span className="min-w-0 flex-1">Festival</span>
      </div>
      <div className="divide-y divide-border/60">
        {newestFirst.map(entry => (
          <div
            key={`${entry.festival_slug}-${entry.year}`}
            className="flex items-baseline gap-4 py-2 text-sm"
          >
            <span className="w-12 shrink-0 font-data text-xs text-muted-foreground tabular-nums">
              {entry.year}
            </span>
            <span className="min-w-0 flex-1 font-medium">
              <Link
                href={`/festivals/${entry.festival_slug}`}
                className={cn(
                  'hover:text-link',
                  entry.cancelled ? 'text-muted-foreground' : 'hover:underline'
                )}
              >
                {entry.cancelled ? (
                  // Inside the link: a strike is silent to a screen reader.
                  <>
                    <s>{entry.festival_name}</s>{' '}
                    <span className="ml-0.5 text-xs font-normal text-destructive">
                      cancelled
                    </span>
                  </>
                ) : (
                  entry.festival_name
                )}
              </Link>
              {!entry.cancelled && <StatedLevel tier={entry.tier} />}
            </span>
          </div>
        ))}
      </div>
      {(data.total_appearances > 1 || data.cancelled_count > 0) && (
        <div className="mt-2 font-data text-xs text-muted-foreground">
          {/* Factual count only — Rising/Steady trend judgments were removed
              (PSY-1056): our lineup history is incomplete, so any trend read
              off it is a guess. */}
          <span>
            {data.total_appearances} festival{' '}
            {data.total_appearances === 1 ? 'appearance' : 'appearances'}
            {data.cancelled_count > 0 &&
              `. ${data.cancelled_count} cancelled, not counted.`}
          </span>
        </div>
      )}
    </>
  )
}

export function ArtistTrajectoryChart({
  artistIdOrSlug,
  enabled = true,
  defaultCollapsed = false,
}: ArtistTrajectoryChartProps) {
  const [open, setOpen] = useState(!defaultCollapsed)
  const { data, isLoading } = useArtistFestivalTrajectory({
    artistIdOrSlug,
    enabled,
  })

  if (isLoading) {
    return (
      <div className="flex justify-center py-4">
        <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
      </div>
    )
  }

  if (!data || data.appearances.length === 0) {
    return null
  }

  if (defaultCollapsed) {
    return (
      <div>
        <div className="flex items-baseline justify-between gap-2 mb-2">
          <h2 className="text-sm font-semibold text-muted-foreground">
            Festival appearances
          </h2>
          <BracketLink
            label={open ? 'Hide' : 'Show'}
            onClick={() => setOpen(!open)}
          />
        </div>
        {open && <AppearanceRows data={data} />}
      </div>
    )
  }

  return (
    <div>
      <h2 className="text-sm font-semibold text-muted-foreground mb-3">
        Festival appearances
      </h2>
      <AppearanceRows data={data} />
    </div>
  )
}
