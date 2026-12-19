'use client'

import { useMemo, useState } from 'react'
import Link from 'next/link'
import type { CityState } from '@/components/filters/CityFilters'
import { cityKey } from '@/components/filters/cityParams'
import { Skeleton } from '@/components/ui/skeleton'
import { atlasCityHref } from '@/features/scenes/atlasCityEntry'
import { useHomeShowCitySelection } from '@/features/shows/hooks/useHomeShowCitySelection'
import { useVenues } from '@/features/venues/hooks/useVenues'
import { cn } from '@/lib/utils'
import { HOME_ACCENT_LINK_CLASS } from '../HomeCityShowsLink'
import {
  NEARBY_VENUES_FETCH_LIMIT,
  type ShownVenueCity,
  allRoomRows,
  busiestRooms,
  chooseVenueCity,
  nearbyVenuesHeading,
  nearbyVenuesMapSummary,
  nearbyVenuesRead,
  nearbyVenuesSubline,
  openingBounds,
  placeRooms,
  venueMarks,
  venuesDirectoryHref,
} from '../../nearbyVenues'
import { AllRoomsList } from './AllRoomsList'
import { NEARBY_VENUES_PANE_CLASS, NearbyVenuesMapPane } from './NearbyVenuesMapPane'
import { VenuesCityControl } from './VenuesCityControl'

const HEADING_ID = 'home-nearby-venues-heading'

/**
 * "Venues near you": a live map of the rooms in the viewer's metro, a dot per
 * room, a card on tap or click, and from desktop width the five busiest rooms
 * beside it.
 *
 * The city starts as the home's city selection resolves it (see
 * initialVenueCity), and the section's own control changes it for this
 * section only. The heading claims "near you" only for a city the viewer
 * chose, follows or is in; a guessed city is named instead.
 *
 * Renders nothing when the area has no rooms, when nothing resolved a city,
 * or when a read fails before any rooms arrived; a failed refetch keeps what
 * is on screen (see nearbyVenuesRead). Once a city's map is shown, churn in
 * the home's city selection does not take it back to loading (see
 * chooseVenueCity). Without the canvas, every room the section read (the
 * whole metro) is reached through the list behind the button after the map;
 * "All venues in <City>" lists the named city's rooms only.
 */
export function NearbyVenuesSection({ id }: { id: string }) {
  const selection = useHomeShowCitySelection({ resolveCityForCopy: true })
  const { cities, effectiveCities, isSettled } = selection
  const [pickedCity, setPickedCity] = useState<CityState | null>(null)
  // The last city whose map this section showed. State, not derived: the
  // shared selection is not a latch (clearing favorites or a recovering
  // profile read unsettles it), and holding the shown city across that churn
  // is this section's rule alone, so the Shows section is unaffected.
  const [shown, setShown] = useState<ShownVenueCity | null>(null)
  // Memoized so the React Compiler can tell the choice is never mutated;
  // without it the compiler cannot preserve the memos below and skips the
  // whole component.
  const { city, source, pending: cityPending } = useMemo(
    () => chooseVenueCity({ pickedCity, effectiveCities, source: selection.source, isSettled, shown }),
    [pickedCity, effectiveCities, selection.source, isSettled, shown],
  )

  const query = useVenues({
    city: city?.city,
    state: city?.state,
    metroRollup: true,
    includeRail: true,
    limit: NEARBY_VENUES_FETCH_LIMIT,
    enabled: city !== null && !cityPending,
  })
  const read = nearbyVenuesRead({
    pending: cityPending,
    venues: query.data?.venues,
    isPlaceholderData: query.isPlaceholderData,
    isError: query.isError,
  })
  const venues = read.state === 'rooms' ? read.venues : undefined
  const placed = useMemo(() => placeRooms(venues ?? []), [venues])
  const marks = useMemo(() => venueMarks(placed), [placed])
  const bounds = useMemo(() => openingBounds(placed), [placed])
  // Held apart from the hover state below, which re-renders on every move.
  const bookedCount = useMemo(
    () => (venues ?? []).filter((v) => v.upcoming_show_count > 0).length,
    [venues],
  )
  const rows = useMemo(() => (city ? busiestRooms(marks, city) : []), [marks, city])
  const allRows = useMemo(
    () => (city && venues ? allRoomRows(venues, city) : []),
    [venues, city],
  )
  const [hoveredMarkId, setHoveredMarkId] = useState<number | null>(null)

  if (read.state === 'failed') return null
  if (!city && !cityPending) return null
  // The city and its rooms, once both are known; null while loading.
  const ready = city && venues ? { city, venues } : null
  if (ready && placed.length === 0) return null
  // Record the city now on screen, adjusting state during render rather than
  // in an effect so the latch holds from the very next render.
  if (ready && (!shown || cityKey(shown.city) !== cityKey(ready.city) || shown.source !== source)) {
    setShown({ city: ready.city, source })
  }

  const pickedHere = pickedCity !== null
  // The city the section names: the one whose rooms are on screen, or the
  // viewer's own pick while it loads (so the control they used stays put).
  // Nothing else names a city, so the loading state looks the same from mount
  // until the rooms arrive, whatever the selection does meanwhile.
  const namedCity = ready ? ready.city : pickedCity
  const heading = nearbyVenuesHeading(namedCity, namedCity ? source : 'none', pickedHere)

  return (
    <section
      id={id}
      aria-labelledby={HEADING_ID}
      aria-busy={!ready || undefined}
      data-state={ready ? 'ready' : 'loading'}
      data-testid="home-nearby-venues"
      className="flex w-full flex-col gap-3"
    >
      <div className="flex flex-col gap-1">
        <div className="flex items-center justify-between gap-3 lg:justify-start">
          <h2
            id={HEADING_ID}
            className="min-w-0 text-2xl font-semibold tracking-tight text-foreground"
          >
            {heading}
          </h2>
          {namedCity && (
            <VenuesCityControl cities={cities} current={namedCity} onPick={setPickedCity} />
          )}
        </div>
        <div className="flex flex-col gap-1 lg:flex-row lg:items-baseline lg:justify-between lg:gap-4">
          {ready ? (
            <p className="text-sm text-muted-foreground">
              {nearbyVenuesSubline(
                ready.city,
                ready.venues.length,
                bookedCount,
                source === 'liveliest' && !pickedHere,
              )}
            </p>
          ) : (
            <Skeleton
              data-testid="nearby-venues-subline-loading"
              className="my-0.5 h-4 w-60 max-w-full rounded-sm"
            />
          )}
          {namedCity && (
            <Link
              href={venuesDirectoryHref(namedCity)}
              className={cn(HOME_ACCENT_LINK_CLASS, 'inline-flex min-h-11 items-center lg:min-h-0')}
            >
              All venues in {namedCity.city} →
            </Link>
          )}
        </div>
      </div>

      <div
        className={cn(
          'grid gap-x-8 gap-y-2',
          rows.length > 0 && 'lg:grid-cols-[minmax(0,640px)_minmax(0,1fr)]',
        )}
      >
        <div className="flex min-w-0 flex-col">
          {ready ? (
            <>
              <NearbyVenuesMapPane
                // A fresh map per city: its own camera, no card left open.
                key={cityKey(ready.city)}
                city={ready.city}
                marks={marks}
                openingBounds={bounds}
                hoveredMarkId={hoveredMarkId}
                onHoverMark={setHoveredMarkId}
              />
              <p className="sr-only">{nearbyVenuesMapSummary(placed.length, ready.venues.length, ready.city)}</p>
              {/* Keyed per city like the map, apart from it: a new city starts collapsed. */}
              <AllRoomsList key={`rooms-${cityKey(ready.city)}`} rows={allRows} city={ready.city} />
            </>
          ) : (
            <div className={NEARBY_VENUES_PANE_CLASS}>
              <Skeleton className="absolute inset-0 rounded-md" />
            </div>
          )}
          {namedCity && (
            <div className="mt-1 text-right">
              <Link
                href={atlasCityHref(namedCity.city, namedCity.state)}
                className="inline-flex min-h-11 items-center text-[13px] font-medium text-link hover:underline underline-offset-4"
              >
                Open {namedCity.city} in the Atlas ↗
              </Link>
            </div>
          )}
        </div>

        {ready && rows.length > 0 && (
          <ul
            aria-label={`Busiest venues in ${ready.city.city}`}
            data-testid="nearby-venues-list"
            className="hidden self-start border-t border-border lg:block"
          >
            {rows.map((row) => (
              <li
                key={row.id}
                onMouseEnter={() => setHoveredMarkId(row.markId)}
                onMouseLeave={() => setHoveredMarkId(null)}
                className={cn(
                  'flex items-start justify-between gap-3 border-b border-border px-2 py-2 transition-colors',
                  hoveredMarkId === row.markId && 'bg-muted',
                )}
              >
                <div className="min-w-0">
                  <Link
                    href={row.href}
                    onFocus={() => setHoveredMarkId(row.markId)}
                    onBlur={() => setHoveredMarkId(null)}
                    className="block truncate text-sm font-medium text-link hover:underline underline-offset-4"
                  >
                    {row.name}
                  </Link>
                  <p className="text-xs text-muted-foreground">{row.meta}</p>
                </div>
                <span className="shrink-0 pt-4 text-xs text-muted-foreground tabular-nums">
                  {row.count}
                </span>
              </li>
            ))}
          </ul>
        )}
      </div>
    </section>
  )
}
