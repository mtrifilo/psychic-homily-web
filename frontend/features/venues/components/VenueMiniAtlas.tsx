'use client'

import { useMemo } from 'react'
import {
  venuePinFeatures,
  venuePinPaint,
} from '@/features/scenes/components/venuePinLayer'
import { MARKER_RAMPS } from '@/features/scenes/components/globeScale'
import {
  RoomsMapCanvas,
  type RoomsMapSetup,
} from '@/features/scenes/components/RoomsMapCanvas'
import { MiniAtlasSkeleton } from './MiniAtlasSkeleton'
import {
  MINI_ATLAS_FIT_PADDING_PX,
  MINI_ATLAS_MAX_FIT_ZOOM,
  miniAtlasBounds,
  type MiniAtlasPin,
} from '../venueMiniAtlas'

const SOURCE_ID = 'rooms'
const LAYER_ID = 'room-pins'

/**
 * How faded a room with nothing booked draws.
 *
 * Quiet rooms stay on the map (they are rooms, and the table lists them), but
 * a reader scanning the pane for somewhere to go tonight should not have to
 * tell them apart by radius alone.
 */
const QUIET_PIN_OPACITY = 0.45

/**
 * The pane draws the dark street style and the dark pin ramp in both app
 * themes.
 */
const PIN_RAMP = MARKER_RAMPS.dark

/**
 * The pane's map, the same on every mount. The dark street style in both app
 * themes, its chrome included.
 */
const MAP_SETUP: RoomsMapSetup = {
  variant: 'dark',
  sourceId: SOURCE_ID,
  layers: [
    {
      id: LAYER_ID,
      type: 'circle',
      paint: {
        ...venuePinPaint(PIN_RAMP),
        'circle-opacity': ['case', ['get', 'isQuiet'], QUIET_PIN_OPACITY, 1],
        'circle-stroke-opacity': [
          'case',
          ['get', 'isQuiet'],
          QUIET_PIN_OPACITY,
          1,
        ],
      },
    },
  ],
  hitLayerId: LAYER_ID,
  zoomControlPosition: 'top-left',
}

export interface VenueMiniAtlasProps {
  /** The rows to draw, ALREADY positioned by `miniAtlasPins`. */
  pins: readonly MiniAtlasPin[]
  /** The room under the pointer, from either the table or this map. */
  hoveredVenueId: number | null
  /** Reports a pin the pointer entered or left. The page owns the id. */
  onHoverVenue: (venueId: number | null) => void
  /** Pin click. The page scrolls the room's row into view and focuses it. */
  onSelectVenue: (venueId: number) => void
}

/**
 * The `/venues` mini Atlas: this page of rooms, on the Atlas's street basemap.
 *
 * Built on the shared rooms map (RoomsMapCanvas) rather than by mounting the
 * Atlas canvas: that surface is a globe with scene dots, drift and a rail, and
 * none of it belongs beside a city table. What IS shared with the Atlas is
 * everything that decides how a room reads: the basemap, the pin radius
 * scale, and the pin paint. The same mark means the same thing on both
 * surfaces.
 *
 * Every room on the map is a row in the table beside it, which is where a
 * keyboard and a screen reader reach them.
 */
export function VenueMiniAtlas({
  pins,
  hoveredVenueId,
  onHoverVenue,
  onSelectVenue,
}: VenueMiniAtlasProps) {
  const features = useMemo(() => venuePinFeatures(pins, PIN_RAMP), [pins])

  // Keyed on the identity of the SET on screen, so the camera refits when the
  // page or the filter changes the rooms and leaves the old ones nowhere near
  // the frame. It does not refit when a re-render hands over the same rooms.
  const camera = useMemo(
    () => ({
      key: pins.map((p) => p.id).join(','),
      bounds: miniAtlasBounds(pins),
      padding: MINI_ATLAS_FIT_PADDING_PX,
      maxZoom: MINI_ATLAS_MAX_FIT_ZOOM,
    }),
    [pins],
  )

  return (
    <RoomsMapCanvas
      setup={MAP_SETUP}
      features={features}
      camera={camera}
      hoveredId={hoveredVenueId}
      // The page's hover is the room id alone; the mark's position is unused.
      onHover={(venueId) => onHoverVenue(venueId)}
      onSelect={onSelectVenue}
      placeholder={<MiniAtlasSkeleton />}
      testId="venue-mini-atlas-canvas"
    />
  )
}

export default VenueMiniAtlas
