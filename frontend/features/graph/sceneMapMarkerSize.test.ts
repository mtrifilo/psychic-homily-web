import { describe, expect, it } from 'vitest'

import {
  ARTIST_DOT_DIAMETER,
  LABEL_SQUARE_WIDTH,
  markerMapRadius,
  markerScreenSize,
  sceneMapMarkerRadii,
} from './sceneMapMarkerSize'

// The opening zoom production's whole map fitted to on a 1,374 px canvas.
const K0 = 0.41

describe('markerScreenSize', () => {
  it('draws an artist dot 6 px wide at the opening view and 9 px at three times its zoom', () => {
    expect(markerScreenSize(ARTIST_DOT_DIAMETER, K0, K0)).toBeCloseTo(6, 6)
    expect(markerScreenSize(ARTIST_DOT_DIAMETER, 3 * K0, K0)).toBeCloseTo(9, 6)
  })

  it('draws a label square 12 px wide at the opening view and 16 px at three times its zoom', () => {
    expect(markerScreenSize(LABEL_SQUARE_WIDTH, K0, K0)).toBeCloseTo(12, 6)
    expect(markerScreenSize(LABEL_SQUARE_WIDTH, 3 * K0, K0)).toBeCloseTo(16, 6)
  })

  it('depends on the zoom relative to the opening view, not on the absolute zoom', () => {
    for (const openingZoom of [0.2, 0.41, 1, 2.5]) {
      expect(markerScreenSize(ARTIST_DOT_DIAMETER, openingZoom, openingZoom)).toBeCloseTo(6, 6)
      expect(markerScreenSize(ARTIST_DOT_DIAMETER, 3 * openingZoom, openingZoom)).toBeCloseTo(9, 6)
    }
  })

  it('grows far more slowly than the zoom, so zooming in separates a crowd', () => {
    // Ten times the zoom: a map-unit dot would be 60 px; this one is under 15.
    const tenTimes = markerScreenSize(ARTIST_DOT_DIAMETER, 10 * K0, K0)
    expect(tenTimes).toBeGreaterThan(9)
    expect(tenTimes).toBeLessThan(15)
    // A dot's gap to its neighbour in screen px grows with the zoom, its size does not keep up.
    expect(tenTimes / 6).toBeLessThan(10)
  })

  it('keeps shrinking along the same curve below the opening view, with no floor', () => {
    const half = markerScreenSize(ARTIST_DOT_DIAMETER, K0 / 2, K0)
    expect(half).toBeLessThan(6)
    expect(half).toBeCloseTo(6 * 0.5 ** ARTIST_DOT_DIAMETER.exponent, 6)
    expect(markerScreenSize(ARTIST_DOT_DIAMETER, K0 / 3, K0)).toBeCloseTo(4, 6)
  })

  it('grows monotonically with the zoom', () => {
    let previous = 0
    for (let zoom = 0.1; zoom <= 12; zoom *= 1.3) {
      const size = markerScreenSize(ARTIST_DOT_DIAMETER, zoom, K0)
      expect(size).toBeGreaterThan(previous)
      previous = size
    }
  })

  it('uses the opening size while the opening zoom is unknown or unusable', () => {
    expect(markerScreenSize(ARTIST_DOT_DIAMETER, 2, null)).toBe(6)
    expect(markerScreenSize(LABEL_SQUARE_WIDTH, 2, 0)).toBe(12)
    expect(markerScreenSize(ARTIST_DOT_DIAMETER, Number.NaN, K0)).toBe(6)
    expect(markerScreenSize(ARTIST_DOT_DIAMETER, 0, K0)).toBe(6)
  })
})

describe('markerMapRadius', () => {
  it('converts half the screen size into map units at the zoom', () => {
    // 3 px at the opening zoom is 3 / 0.41 map units; 4.5 px at three times it.
    expect(markerMapRadius(ARTIST_DOT_DIAMETER, K0, K0)).toBeCloseTo(3 / K0, 9)
    expect(markerMapRadius(ARTIST_DOT_DIAMETER, 3 * K0, K0)).toBeCloseTo(4.5 / (3 * K0), 9)
    expect(markerMapRadius(LABEL_SQUARE_WIDTH, 3 * K0, K0) * 3 * K0).toBeCloseTo(8, 9)
  })
})

describe('sceneMapMarkerRadii', () => {
  it('halves both sizes into the radius a dot is drawn at and the half-width of a square', () => {
    expect(sceneMapMarkerRadii(K0, K0)).toEqual({ artist: 3, label: 6 })
    const zoomed = sceneMapMarkerRadii(3 * K0, K0)
    expect(zoomed.artist).toBeCloseTo(4.5, 6)
    expect(zoomed.label).toBeCloseTo(8, 6)
  })
})
