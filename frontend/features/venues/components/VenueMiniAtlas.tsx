'use client'

import { useMemo } from 'react'
import type { LayerSpecification } from 'maplibre-gl'
import {
  venuePinFeatures,
  venuePinPaint,
} from '@/features/scenes/components/venuePinLayer'
import { MARKER_RAMPS } from '@/features/scenes/components/globeScale'
import { RoomsMapCanvas } from '@/features/scenes/components/RoomsMapCanvas'
import { roomsMapStyle } from '@/features/scenes/components/roomsMapStyle'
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

function miniAtlasPinLayer(): LayerSpecification {
  return {
    id: LAYER_ID,
    type: 'circle',
    source: SOURCE_ID,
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
  }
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
  const style = useMemo(
    () =>
      roomsMapStyle({
        variant: 'dark',
        sourceId: SOURCE_ID,
        layers: [miniAtlasPinLayer()],
      }),
    [],
  )

  const features = useMemo(() => venuePinFeatures(pins, PIN_RAMP), [pins])

  // The identity of the SET on screen, so the camera refits when the page or
  // the filter changes the rooms and leaves the old ones nowhere near the
  // frame. It does not refit when a re-render hands over the same rooms.
  const pinSetKey = useMemo(() => pins.map((p) => p.id).join(','), [pins])
  const camera = {
    key: pinSetKey,
    bounds: miniAtlasBounds(pins),
    padding: MINI_ATLAS_FIT_PADDING_PX,
    maxZoom: MINI_ATLAS_MAX_FIT_ZOOM,
  }

  return (
    <RoomsMapCanvas
      style={style}
      sourceId={SOURCE_ID}
      hitLayerId={LAYER_ID}
      features={features}
      camera={camera}
      hoveredId={hoveredVenueId}
      onHover={onHoverVenue}
      onSelect={onSelectVenue}
      zoomControlPosition="top-left"
      // The dark street style in both app themes, so the map's own chrome
      // (the credit pill) takes the dark theme's tokens too.
      chromeThemeClassName="dark"
      placeholder={<MiniAtlasSkeleton />}
      testId="venue-mini-atlas-canvas"
    />
  )
}

export default VenueMiniAtlas
