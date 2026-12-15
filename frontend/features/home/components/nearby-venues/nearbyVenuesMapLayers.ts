/**
 * What the "Venues near you" map draws: its layers and the features they
 * read. Pure (types only from MapLibre), so the paint and the properties it
 * reads are tested together without WebGL.
 */

import type { AtlasTheme } from '@/features/scenes/basemap/phBasemap'
import { DOT_HOVER_RADIUS_SCALE, MARKER_RAMPS } from '@/features/scenes/components/globeScale'
import type { RoomsMapLayer } from '@/features/scenes/components/roomsMapStyle'
import {
  VENUE_PIN_INK,
  VENUE_PIN_STROKE_PX,
  venuePinPaint,
  venuePinRadiusPx,
} from '@/features/scenes/components/venuePinLayer'
import type { VenueMark } from '../../nearbyVenues'

export const MARKS_SOURCE_ID = 'rooms'
/** The one circle layer: every dot and counted mark, and the hit layer. */
export const MARKS_LAYER_ID = 'room-marks'
const RING_LAYER_ID = 'room-mark-selected-ring'
const COUNTS_LAYER_ID = 'room-mark-counts'
const LABELS_LAYER_ID = 'room-mark-labels'

/** How faded a mark with nothing booked draws (the Venues page map's value). */
export const QUIET_MARK_OPACITY = 0.45

/** A counted mark's radius: a 24px badge, as on the Atlas. */
export const STACK_MARK_RADIUS_PX = 12

/** The selected mark's ring: 2px of the theme's primary, outside the mark. */
export const SELECTED_RING_PX = 2

/**
 * Where the ring starts, past the mark's own edge: clear of its rim, with a
 * pixel of the street showing between, so a ring in the primary colour reads
 * around a mark drawn in the primary colour too.
 */
const SELECTED_RING_GAP_PX = VENUE_PIN_STROKE_PX + 1

/** The one glyph stack the basemap's own place names use, so it is served. */
const LABEL_FONT = ['Noto Sans Regular']
const LABEL_SIZE_PX = 12

/** The theme colours the map paint needs, read from the app's tokens. */
export interface MapInk {
  /** --primary: the selected ring. */
  primary: string
  /** --foreground: label text. */
  text: string
  /** --background: label halo. */
  halo: string
}

/**
 * The map's layers for a theme: the marks (the hit layer), the counts on the
 * counted marks, and the labels.
 *
 * Draw order puts the selected mark above every other mark, a counted mark
 * included, and a busier mark above a quieter one; the selected mark's ring
 * is a layer of its own, outside it. Labels are a symbol layer
 * so MapLibre's own collision decides which survive, against each other and
 * against the basemap's place names; busier marks are placed first, so in a
 * collision the busier room keeps its name.
 */
export function nearbyVenuesLayers(theme: AtlasTheme, ink: MapInk): RoomsMapLayer[] {
  const ramp = MARKER_RAMPS[theme]
  return [
    {
      id: MARKS_LAYER_ID,
      type: 'circle',
      layout: {
        'circle-sort-key': ['case', ['get', 'isSelected'], 1e6, ['get', 'upcoming']],
      },
      paint: {
        ...venuePinPaint(ramp),
        'circle-opacity': ['case', ['get', 'isQuiet'], QUIET_MARK_OPACITY, 1],
        'circle-stroke-opacity': ['case', ['get', 'isQuiet'], QUIET_MARK_OPACITY, 1],
      },
    },
    {
      // A ring drawn as a stroke around a transparent circle a little larger
      // than the mark, hover growth included, so it sits outside the mark.
      id: RING_LAYER_ID,
      type: 'circle',
      filter: ['==', ['get', 'isSelected'], true],
      paint: {
        'circle-radius': [
          '+',
          [
            '*',
            ['get', 'radiusPx'],
            ['case', ['boolean', ['feature-state', 'hover'], false], DOT_HOVER_RADIUS_SCALE, 1],
          ],
          SELECTED_RING_GAP_PX,
        ],
        'circle-color': 'rgba(0,0,0,0)',
        'circle-stroke-width': SELECTED_RING_PX,
        'circle-stroke-color': ink.primary,
      },
    },
    {
      id: COUNTS_LAYER_ID,
      type: 'symbol',
      filter: ['==', ['get', 'kind'], 'stack'],
      layout: {
        'text-field': ['to-string', ['get', 'roomCount']],
        'text-font': LABEL_FONT,
        'text-size': LABEL_SIZE_PX,
        'text-allow-overlap': true,
        'text-ignore-placement': true,
      },
      paint: {
        'text-color': VENUE_PIN_INK,
        'text-opacity': ['case', ['get', 'isQuiet'], QUIET_MARK_OPACITY, 1],
      },
    },
    {
      id: LABELS_LAYER_ID,
      type: 'symbol',
      filter: ['!=', ['get', 'label'], ''],
      layout: {
        'text-field': ['get', 'label'],
        'text-font': LABEL_FONT,
        'text-size': LABEL_SIZE_PX,
        'text-variable-anchor': ['left', 'right', 'top', 'bottom'],
        'text-radial-offset': 1.2,
        'text-justify': 'auto',
        'symbol-sort-key': ['-', ['get', 'upcoming']],
      },
      paint: {
        'text-color': ink.text,
        'text-halo-color': ink.halo,
        'text-halo-width': 1.5,
      },
    },
  ]
}

/**
 * The features for `marks`, with the selected one flagged. Each carries its
 * mark id as `properties.id` (a room's id, or a counted mark's negated one),
 * which the source promotes to the feature id for hover state.
 */
export function nearbyVenuesFeatures(
  marks: readonly VenueMark[],
  theme: AtlasTheme,
  selectedId: number | null,
): GeoJSON.FeatureCollection {
  const ramp = MARKER_RAMPS[theme]
  return {
    type: 'FeatureCollection',
    features: marks.map((mark) => {
      const isSelected = mark.id === selectedId
      return {
        type: 'Feature',
        properties: {
          id: mark.id,
          kind: mark.kind,
          upcoming: mark.upcoming,
          radiusPx:
            mark.kind === 'stack' ? STACK_MARK_RADIUS_PX : venuePinRadiusPx(mark.upcoming),
          color: isSelected ? ramp.selected : ramp.base,
          isSelected,
          isQuiet: mark.upcoming === 0,
          roomCount: mark.kind === 'stack' ? mark.rooms.length : 1,
          label: mark.label ?? '',
        },
        geometry: { type: 'Point', coordinates: [mark.lng, mark.lat] },
      }
    }),
  }
}
