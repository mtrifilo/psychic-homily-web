import { describe, expect, it } from 'vitest'
import { labelOrderHref, labelPlaceLine, nearCountText, parseLabelSort } from './labelList'

describe('parseLabelSort', () => {
  it.each([
    [null, 'upcoming'],
    ['name', 'name'],
    ['upcoming', 'upcoming'],
    ['newest', 'upcoming'],
  ])('reads %s as %s', (raw, sort) => {
    expect(parseLabelSort(raw)).toBe(sort)
  })
})

describe('labelOrderHref', () => {
  it('keeps the default order on the bare address', () => {
    expect(labelOrderHref('upcoming')).toBe('/labels')
    expect(labelOrderHref('name')).toBe('/labels?sort=name')
  })
})

describe('labelPlaceLine', () => {
  it.each([
    [{ city: 'New York', state: 'NY', founded_year: 1989 }, 'New York, NY · since 1989'],
    [{ city: 'Copenhagen', state: null, founded_year: null }, 'Copenhagen'],
    [{ city: null, state: null, founded_year: 1989 }, 'since 1989'],
    [{ city: null, state: null, founded_year: null }, null],
  ])('%o', (label, line) => {
    expect(labelPlaceLine(label)).toBe(line)
  })
})

describe('nearCountText', () => {
  const chicago = { city: 'Chicago', state: 'IL' }

  it('names the one city', () => {
    expect(nearCountText(3, [chicago])).toBe('3 near Chicago')
  })

  it('names no city out of several', () => {
    expect(nearCountText(12, [chicago, { city: 'Gary', state: 'IN' }])).toBe('12 near your cities')
  })

  it('says nothing without shows or without a city', () => {
    expect(nearCountText(0, [chicago])).toBeNull()
    expect(nearCountText(3, [])).toBeNull()
  })
})
