import { describe, it, expect } from 'vitest'
import { MARKER_RAMPS } from '@/features/scenes/components/globeScale'
import { venuePinRadiusPx } from '@/features/scenes/components/venuePinLayer'
import type { VenueWithShowCount } from '@/features/venues/types'
import { placeRooms, venueMarks } from '../../nearbyVenues'
import {
  MARKS_LAYER_ID,
  QUIET_MARK_OPACITY,
  SELECTED_RING_PX,
  STACK_MARK_RADIUS_PX,
  nearbyVenuesFeatures,
  nearbyVenuesLayers,
} from './nearbyVenuesMapLayers'

const INK = { primary: '#d2541b', text: '#1a1714', halo: '#f4f1ea' }

function venue(id: number, overrides: Partial<VenueWithShowCount>): VenueWithShowCount {
  return {
    id,
    slug: `v-${id}`,
    name: `Venue ${id}`,
    city: 'Phoenix',
    state: 'AZ',
    address: '1 Main St',
    verified: true,
    upcoming_show_count: 0,
    latitude: 33.4484,
    longitude: -112.074,
    created_at: '',
    updated_at: '',
    ...overrides,
  }
}

const MARKS = venueMarks(
  placeRooms([
    venue(1, { street_latitude: 33.45, street_longitude: -112.07, upcoming_show_count: 64, name: 'Crescent Ballroom' }),
    venue(2, { street_latitude: 33.5, street_longitude: -112.1 }),
    venue(3, { upcoming_show_count: 12 }),
    venue(4, {}),
  ]),
)

describe('nearbyVenuesFeatures', () => {
  it('writes what the paint reads, for dots and counted marks alike', () => {
    const features = nearbyVenuesFeatures(MARKS, 'light', null).features
    expect(features.map((f) => f.properties)).toEqual([
      expect.objectContaining({ id: 1, kind: 'room', upcoming: 64, radiusPx: venuePinRadiusPx(64), isQuiet: false, label: 'Crescent Ballroom', roomCount: 1 }),
      expect.objectContaining({ id: 2, kind: 'room', upcoming: 0, isQuiet: true, label: '' }),
      expect.objectContaining({ id: -3, kind: 'stack', upcoming: 12, radiusPx: STACK_MARK_RADIUS_PX, roomCount: 2, label: '2 · city centre' }),
    ])
  })

  it('flags the selected mark in the ramp selected colour, and only it', () => {
    const features = nearbyVenuesFeatures(MARKS, 'dark', -3).features
    const selected = features.filter((f) => f.properties?.isSelected)
    expect(selected.map((f) => f.properties?.id)).toEqual([-3])
    expect(selected[0].properties?.color).toBe(MARKER_RAMPS.dark.selected)
    expect(features[0].properties?.color).toBe(MARKER_RAMPS.dark.base)
  })
})

describe('nearbyVenuesLayers', () => {
  const layers = nearbyVenuesLayers('light', INK)
  const byId = Object.fromEntries(layers.map((l) => [l.id, l])) as Record<
    string,
    { type: string; paint?: Record<string, unknown>; layout?: Record<string, unknown> }
  >

  it('hit-tests the first circle layer, which holds every mark', () => {
    expect(byId[MARKS_LAYER_ID].type).toBe('circle')
    expect(layers[0].id).toBe(MARKS_LAYER_ID)
  })

  it('fades a quiet mark, rim included', () => {
    for (const key of ['circle-opacity', 'circle-stroke-opacity']) {
      expect(byId[MARKS_LAYER_ID].paint?.[key]).toEqual(['case', ['get', 'isQuiet'], QUIET_MARK_OPACITY, 1])
    }
  })

  it('rings the selected mark in the theme primary, outside it, and draws it above every other', () => {
    const ring = layers.find((l) => l.id.includes('ring')) as {
      filter: unknown
      paint: Record<string, unknown>
    }
    expect(ring.filter).toEqual(['==', ['get', 'isSelected'], true])
    expect(ring.paint['circle-stroke-color']).toBe(INK.primary)
    expect(ring.paint['circle-stroke-width']).toBe(SELECTED_RING_PX)
    expect(ring.paint['circle-color']).toBe('rgba(0,0,0,0)')
    // Larger than the mark: its radius adds a gap to the mark's own.
    expect((ring.paint['circle-radius'] as unknown[])[0]).toBe('+')
    expect(byId[MARKS_LAYER_ID].layout?.['circle-sort-key']).toEqual([
      'case',
      ['get', 'isSelected'],
      1e6,
      ['get', 'upcoming'],
    ])
  })

  it('labels in the theme ink, places busier marks first, and lets MapLibre collide them', () => {
    const labels = layers.find((l) => l.type === 'symbol' && l.id.includes('label'))!
    const { layout, paint } = labels as { layout: Record<string, unknown>; paint: Record<string, unknown> }
    expect(layout['symbol-sort-key']).toEqual(['-', ['get', 'upcoming']])
    expect(layout['text-allow-overlap']).toBeUndefined()
    expect(layout['text-size']).toBeGreaterThanOrEqual(12)
    expect(paint['text-color']).toBe(INK.text)
    expect(paint['text-halo-color']).toBe(INK.halo)
  })
})
