'use client'

import { useMemo } from 'react'
import { Loader2 } from 'lucide-react'
import { BracketLink } from './BracketLink'
import { PickerFieldTrigger, SingleSelectPicker } from './SingleSelectPicker'
// Subpath, not the feature barrel: Turbopack does not tree-shake a
// `'use client'` barrel per-export, so importing one from a widely-reachable
// shared component drags the whole charts surface into the global shared
// chunk (PSY-1772).
import { useChartScenes } from '@/features/charts/hooks/useCharts'
import { useSetHomeMetro } from '@/features/auth/hooks/useAlertPreferences'
import { cn } from '@/lib/utils'

/**
 * The metro list offered as a home area.
 *
 * `all_time` rather than a rolling window on purpose: this is a standing
 * preference, and a metro that happened to book nothing last month is still
 * somewhere a person lives. The codes are CBSA codes in the same space as
 * `venues.metro`, which is why near-me matching compares codes instead of
 * typed city names.
 */
const HOME_METRO_WINDOW = 'all_time'

const METRO_NOUN = { singular: 'metro', plural: 'metros' }

/**
 * Resolve a stored CBSA code to something a person recognises.
 *
 * Falls back to the bare code rather than to a guess: a code with no matching
 * scene means the metro is not one we track shows in, and inventing a name for
 * it would hide that.
 */
export function useHomeMetroLabel(metro: string | null | undefined) {
  // Gated: with no area set there is no code to resolve, and the directory is
  // unbounded (every metro that has ever had five approved shows), so fetching
  // it to answer "null" is the one request most Library viewers would pay.
  const { data } = useChartScenes(HOME_METRO_WINDOW, Boolean(metro))
  return useMemo(() => {
    if (!metro) return null
    return data?.scenes.find(scene => scene.metro === metro)?.name ?? metro
  }, [data, metro])
}

interface HomeMetroSelectProps {
  /** The currently stored CBSA code, or null when no home area is set. */
  metro: string | null | undefined
  className?: string
  /**
   * Accessible name, read before the current choice. Both call sites take the default today; the override
   * exists for a caller whose surrounding copy already says "your area", where
   * repeating it would be redundant to a screen reader.
   */
  ariaLabel?: string
  onSaved?: () => void
}

/**
 * The one control that writes `user_preferences.home_metro` (PSY-1907).
 *
 * Shared by the Library alerts bar and the Settings "Your area" card because
 * both edit the same single value, and a second implementation is where the
 * clear-to-null path would get forgotten.
 */
export function HomeMetroSelect({
  metro,
  className,
  ariaLabel = 'Your area',
  onSaved,
}: HomeMetroSelectProps) {
  const { data, isLoading, isError, refetch } =
    useChartScenes(HOME_METRO_WINDOW)
  const setHomeMetro = useSetHomeMetro()

  const scenes = data?.scenes ?? []

  // A failed fetch is not a fact about the catalog. Falling through to the
  // empty-list copy below would tell the user we track shows in no metro at
  // all, which is a confident claim invented from a network error.
  if (isError) {
    return (
      <div className={cn('flex flex-wrap items-center gap-2', className)}>
        <span className="text-sm text-destructive" role="alert">
          Couldn&apos;t load the list of metros.
        </span>
        <BracketLink
          label="retry"
          onClick={() => void refetch()}
          className="font-data text-xs"
        />
      </div>
    )
  }

  // The offered list is NARROWER than what the server accepts: it is metros
  // with past shows above a floor, while the backend validates against the
  // whole CBSA dataset. So a legitimately stored area can be missing from it,
  // and without this row the open list would mark nothing as the current
  // choice, inviting the user to overwrite a SET area by accident.
  const storedIsListed = !metro || scenes.some(scene => scene.metro === metro)

  // The list can also come back empty (a brand-new index, or an outage). Say
  // so rather than rendering a select whose only row is "no home area", which
  // reads as a broken control.
  if (!isLoading && scenes.length === 0 && storedIsListed) {
    return (
      <p className={cn('text-sm text-muted-foreground', className)}>
        No metros are available to choose from yet. An area can be set once the
        index tracks shows in one.
      </p>
    )
  }

  const options = [
    ...(!storedIsListed && metro ? [{ value: metro, label: metro }] : []),
    ...scenes.map(scene => ({ value: scene.metro, label: scene.name })),
  ]
  const currentLabel = metro
    ? options.find(option => option.value === metro)?.label
    : null

  return (
    <div className={cn('flex flex-wrap items-center gap-2', className)}>
      <SingleSelectPicker
        options={options}
        value={metro ?? null}
        disabled={isLoading || setHomeMetro.isPending}
        onChange={next =>
          setHomeMetro.mutate(next, { onSuccess: () => onSaved?.() })
        }
        noChoiceLabel="No home area"
        title="Your area"
        noun={METRO_NOUN}
        popoverClassName="w-[360px]"
      >
        <PickerFieldTrigger
          className="w-[280px]"
          aria-label={`${ariaLabel}: ${currentLabel ?? 'Choose your area'}`}
        >
          {currentLabel ?? 'Choose your area'}
        </PickerFieldTrigger>
      </SingleSelectPicker>

      {setHomeMetro.isPending && (
        <Loader2
          className="h-4 w-4 animate-spin text-muted-foreground"
          aria-hidden
        />
      )}

      {setHomeMetro.isError && (
        <span className="text-xs text-destructive" role="alert">
          Couldn&apos;t save your area. Try again.
        </span>
      )}
    </div>
  )
}
