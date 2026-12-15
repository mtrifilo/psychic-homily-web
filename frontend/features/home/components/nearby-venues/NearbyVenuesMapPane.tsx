'use client'

import { useState } from 'react'
import dynamic from 'next/dynamic'
import Link from 'next/link'
import type { CityState } from '@/components/filters/CityFilters'
import { CanvasSectionErrorBoundary } from '@/components/shared/CanvasSectionErrorBoundary'
import { useLazyGraphMount } from '@/components/graph/useLazyGraphMount'
import {
  atlasMapBoundaryReporting,
  atlasMapSectionFailedThisPage,
  latchAtlasMapFailure,
} from '@/features/scenes/components/atlasMapHealth'
import { MiniAtlasSkeleton } from '@/features/venues/components/MiniAtlasSkeleton'
import { type LngLatBounds, type VenueMark, venuesDirectoryHref } from '../../nearbyVenues'

/** The Sentry section the map reports under, and its latch key. */
const MAP_SECTION = 'home-nearby-venues'

// MapLibre is a large, window-bound chunk. `ssr: false` and this being the
// only import path keep it out of the home page's initial JS: it is fetched
// when the pane mounts its map, which waits for the pane to near the
// viewport. A failed fetch throws to the boundary around the map below.
const NearbyVenuesMap = dynamic(() => import('./NearbyVenuesMap'), {
  ssr: false,
  loading: () => <MiniAtlasSkeleton />,
})

/** The pane's box: its final size before the map arrives. */
export const NEARBY_VENUES_PANE_CLASS =
  'relative h-[280px] overflow-hidden rounded-md border border-border bg-muted/20 lg:h-[360px]'

function MapUnavailable({ city }: { city: CityState }) {
  return (
    <div
      role="status"
      data-testid="nearby-venues-map-unavailable"
      className="absolute inset-0 flex flex-col items-center justify-center gap-1 p-4 text-center"
    >
      <p className="text-sm text-muted-foreground">The map is unavailable on this device.</p>
      <Link
        href={venuesDirectoryHref(city)}
        className="inline-flex min-h-11 items-center text-sm font-medium text-link hover:underline underline-offset-4"
      >
        All venues in {city.city} →
      </Link>
    </div>
  )
}

/**
 * The map's box. The map mounts only once the box nears the viewport, so a
 * reader who never scrolls to the section never downloads MapLibre.
 *
 * A map that fails, as a chunk that cannot be fetched or a map that cannot
 * draw, is caught inside the box: it says the map is unavailable and links
 * the city's venues, the rest of the page stands, and Sentry hears once. A map that
 * could not draw latches the section for the page load (latchAtlasMapFailure),
 * so a later mount (another city, the section shown again) shows the box
 * without building a map or reporting again.
 */
export function NearbyVenuesMapPane({
  city,
  marks,
  openingBounds,
  hoveredMarkId,
  onHoverMark,
}: {
  city: CityState
  marks: readonly VenueMark[]
  openingBounds: LngLatBounds | null
  hoveredMarkId: number | null
  onHoverMark: (markId: number | null) => void
}) {
  const { containerRef, isMounted } = useLazyGraphMount()
  // Read once per mount, as the Venues page pane reads its latch.
  const [mapFailedThisPage] = useState(() => atlasMapSectionFailedThisPage(MAP_SECTION))

  return (
    <div ref={containerRef} data-testid="nearby-venues-map" className={NEARBY_VENUES_PANE_CLASS}>
      {mapFailedThisPage ? (
        <MapUnavailable city={city} />
      ) : isMounted ? (
        <CanvasSectionErrorBoundary
          {...atlasMapBoundaryReporting(MAP_SECTION)}
          fallback={<MapUnavailable city={city} />}
          onError={(error) => latchAtlasMapFailure(MAP_SECTION, error)}
        >
          <NearbyVenuesMap
            marks={marks}
            openingBounds={openingBounds}
            hoveredMarkId={hoveredMarkId}
            onHoverMark={onHoverMark}
          />
        </CanvasSectionErrorBoundary>
      ) : (
        <MiniAtlasSkeleton />
      )}
    </div>
  )
}
