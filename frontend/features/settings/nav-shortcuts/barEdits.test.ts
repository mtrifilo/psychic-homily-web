import { describe, it, expect } from 'vitest'
import { withSlotChanged, withSlotMoved, withSlotRemoved } from './barEdits'

const BAR = ['shows', 'library', 'browse'] as const

describe('withSlotChanged', () => {
  it('puts a page that is not on the bar in the slot', () => {
    expect(withSlotChanged(BAR, 1, 'atlas')).toEqual(['shows', 'atlas', 'browse'])
  })

  it('swaps the two when the page is already on the bar', () => {
    expect(withSlotChanged(BAR, 0, 'browse')).toEqual(['browse', 'library', 'shows'])
  })

  it('leaves the bar as it was when the slot already shows the page', () => {
    expect(withSlotChanged(BAR, 2, 'browse')).toEqual([...BAR])
  })

  it('does not change the list it was given', () => {
    const ids = [...BAR]
    withSlotChanged(ids, 0, 'atlas')
    expect(ids).toEqual([...BAR])
  })
})

describe('withSlotMoved', () => {
  it('moves a slot one place left or right', () => {
    expect(withSlotMoved(BAR, 1, 'left')).toEqual(['library', 'shows', 'browse'])
    expect(withSlotMoved(BAR, 1, 'right')).toEqual(['shows', 'browse', 'library'])
  })

  it('leaves the bar as it was at either end', () => {
    expect(withSlotMoved(BAR, 0, 'left')).toEqual([...BAR])
    expect(withSlotMoved(BAR, 2, 'right')).toEqual([...BAR])
  })
})

describe('withSlotRemoved', () => {
  it('takes one slot off the bar and keeps the order of the rest', () => {
    expect(withSlotRemoved(BAR, 1)).toEqual(['shows', 'browse'])
    expect(withSlotRemoved(['shows'], 0)).toEqual([])
  })
})
