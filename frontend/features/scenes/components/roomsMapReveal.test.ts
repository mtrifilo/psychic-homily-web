import { describe, it, expect } from 'vitest'
import { REVEAL_MARGIN_PX, revealPanBy } from './roomsMapReveal'

const SIZE = { width: 358, height: 280 }
const NONE = { top: 0, right: 0, bottom: 0, left: 0 }
// A card docked over the bottom 120px, zoom buttons down the top right.
const CARD = { top: 0, right: 0, bottom: 120, left: 0 }

describe('revealPanBy', () => {
  it.each([
    ['in plain view', { x: 100, y: 100 }, NONE, [0, 0]],
    ['already above the card', { x: 100, y: 100 }, CARD, [0, 0]],
    // 280 - 120 - 16 = 144: a point at 200 moves up by 56, and no further.
    ['under the card', { x: 100, y: 200 }, CARD, [0, 56]],
    ['past the left edge', { x: 4, y: 100 }, NONE, [4 - REVEAL_MARGIN_PX, 0]],
    [
      'under the card and the zoom column',
      { x: 340, y: 200 },
      { top: 0, right: 56, bottom: 120, left: 0 },
      [340 - (358 - 56 - 16), 56],
    ],
    ['above the top edge', { x: 100, y: 5 }, NONE, [0, 5 - REVEAL_MARGIN_PX]],
  ] as const)('%s', (_name, point, insets, expected) => {
    expect(revealPanBy(point, SIZE, insets)).toEqual(expected)
  })

  it('aims for the middle of an uncovered span too short to hold the point', () => {
    // 280 - 260 leaves 20px, less than two margins: the middle is y = 10.
    const [, dy] = revealPanBy({ x: 100, y: 200 }, SIZE, { ...NONE, bottom: 260 })
    expect(dy).toBe(200 - 10)
  })
})
