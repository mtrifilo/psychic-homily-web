import { describe, it, expect } from 'vitest'
import type { LayerSpecification } from 'maplibre-gl'
import { ROOMS_MAP_MIN_ZOOM, type RoomsMapLayer, roomsMapStyle } from './roomsMapStyle'

const PIN_LAYER: RoomsMapLayer = {
  id: 'pins',
  type: 'circle',
  paint: { 'circle-radius': 4 },
}

function layer(
  style: ReturnType<typeof roomsMapStyle>,
  id: string,
): LayerSpecification | undefined {
  return style.layers.find((l) => l.id === id)
}

describe('roomsMapStyle', () => {
  it('declares the rooms source empty, keyed by the rooms own ids for feature state', () => {
    const style = roomsMapStyle({ variant: 'dark', sourceId: 'rooms', layers: [] })
    expect(style.sources.rooms).toEqual({
      type: 'geojson',
      data: { type: 'FeatureCollection', features: [] },
      promoteId: 'id',
    })
  })

  it('draws the caller layers above every basemap layer, in order', () => {
    const second: RoomsMapLayer = { id: 'labels', type: 'symbol' }
    const style = roomsMapStyle({
      variant: 'dark',
      sourceId: 'rooms',
      layers: [PIN_LAYER, second],
    })
    const ids = style.layers.map((l) => l.id)
    expect(ids.slice(-2)).toEqual(['pins', 'labels'])
    expect(ids[0]).toBe('ph-background')
  })

  it('draws an opaque background from the lowest zoom the camera reaches', () => {
    const style = roomsMapStyle({ variant: 'dark', sourceId: 'rooms', layers: [] })
    const paint = layer(style, 'ph-background')?.paint as Record<string, unknown>
    // ['interpolate', ['linear'], ['zoom'], start, from, end, to]
    const ramp = paint['background-opacity'] as unknown[]
    expect(ramp.slice(3)).toEqual([ROOMS_MAP_MIN_ZOOM - 1, 0, ROOMS_MAP_MIN_ZOOM, 1])
  })

  it('draws the street style of the variant it is asked for', () => {
    const color = (variant: 'dark' | 'light') => {
      const style = roomsMapStyle({ variant, sourceId: 'rooms', layers: [] })
      return (layer(style, 'ph-background')?.paint as Record<string, unknown>)[
        'background-color'
      ]
    }
    expect(color('dark')).toBe('#0d0805')
    // The light variant ramps from the dark colour up to the paper ground by
    // the camera's floor.
    expect(JSON.stringify(color('light'))).toContain('#f4f1ea')
  })

  it('draws every caller layer from the rooms source', () => {
    const style = roomsMapStyle({ variant: 'dark', sourceId: 'spots', layers: [PIN_LAYER] })
    expect(layer(style, 'pins')).toMatchObject({ source: 'spots' })
  })

  it('hands each map a style of its own, the caller layers included', () => {
    const a = roomsMapStyle({ variant: 'dark', sourceId: 'rooms', layers: [PIN_LAYER] })
    const b = roomsMapStyle({ variant: 'dark', sourceId: 'rooms', layers: [PIN_LAYER] })
    expect(a).not.toBe(b)
    expect(a.sources).not.toBe(b.sources)
    expect(a.layers[0]).not.toBe(b.layers[0])
    const pinsA = layer(a, 'pins') as { paint?: object }
    const pinsB = layer(b, 'pins') as { paint?: object }
    expect(pinsA.paint).not.toBe(PIN_LAYER.paint)
    expect(pinsA.paint).not.toBe(pinsB.paint)
  })
})
