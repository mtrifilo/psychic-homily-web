/**
 * The style a small rooms map (RoomsMapCanvas) draws: the Atlas street
 * basemap, opaque at every zoom the camera can reach, with the caller's rooms
 * source and layers on top.
 *
 * Pure (no MapLibre runtime) so it unit-tests without WebGL.
 */

import type {
  CircleLayerSpecification,
  LayerSpecification,
  StyleSpecification,
  SymbolLayerSpecification,
} from 'maplibre-gl'
import {
  type AtlasTheme,
  PH_BASEMAP_MIN_ZOOM,
  phBasemapFragment,
} from '@/features/scenes/basemap/phBasemap'

/**
 * The lowest zoom a rooms map's camera reaches.
 *
 * The basemap's vector layers switch on at PH_BASEMAP_MIN_ZOOM, so the camera
 * never goes above it: a zoom that drew no streets would be a blank rectangle
 * with pins floating on it.
 */
export const ROOMS_MAP_MIN_ZOOM = PH_BASEMAP_MIN_ZOOM

/** The highest zoom a rooms map's camera reaches. */
export const ROOMS_MAP_MAX_ZOOM = 17

/**
 * A layer a caller draws over the basemap, without its `source`: every such
 * layer draws the rooms source, which roomsMapStyle fills in, so a layer can
 * never name a source the style does not declare.
 */
export type RoomsMapLayer =
  | Omit<CircleLayerSpecification, 'source'>
  | Omit<SymbolLayerSpecification, 'source'>

export interface RoomsMapStyleOptions {
  /** Which street style to draw. */
  variant: AtlasTheme
  /**
   * The GeoJSON source the rooms are written to. It is declared empty here;
   * RoomsMapCanvas fills it and writes hover state on it.
   */
  sourceId: string
  /** The caller's layers, drawn above the basemap in this order. */
  layers: readonly RoomsMapLayer[]
}

/**
 * A rooms map's full style.
 *
 * The basemap fragment's background ramp exists for the Atlas globe's descent,
 * where the background must stay transparent over the starfield. A rooms map
 * has no globe, so the ramp is collapsed below ROOMS_MAP_MIN_ZOOM and the
 * street style is simply on.
 *
 * A FUNCTION returning a fresh object: MapLibre keeps a reference to the style
 * it is handed, so two maps must never share one.
 */
export function roomsMapStyle({
  variant,
  sourceId,
  layers,
}: RoomsMapStyleOptions): StyleSpecification {
  const basemap = phBasemapFragment(
    ROOMS_MAP_MIN_ZOOM - 1,
    ROOMS_MAP_MIN_ZOOM,
    variant,
  )
  return {
    version: 8,
    glyphs: basemap.glyphs,
    sources: {
      ...basemap.sources,
      [sourceId]: {
        type: 'geojson',
        data: { type: 'FeatureCollection', features: [] },
        // feature-state needs a feature id; this lifts the room's own id
        // from `properties.id`.
        promoteId: 'id',
      },
    },
    layers: [
      ...basemap.layers,
      // Cloned so the caller's layer objects are never shared between maps.
      ...structuredClone(layers).map(
        (layer) => ({ ...layer, source: sourceId }) as LayerSpecification,
      ),
    ],
  }
}
