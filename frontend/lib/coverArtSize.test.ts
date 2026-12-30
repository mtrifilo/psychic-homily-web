import { describe, expect, it } from 'vitest'
import { coverArtUrlForSize } from './coverArtSize'

const STORED =
  'https://coverartarchive.org/release-group/14c330e3-3445-42af-a0c8-3a91fae3b788/front'

describe('coverArtUrlForSize', () => {
  it.each([
    [24, 250],
    [125, 250],
    [126, 500],
    [250, 500],
    [251, 1200],
    [2000, 1200],
  ])('asks for a sharp thumbnail at 2x: drawn %i px, size %i', (drawn, size) => {
    expect(coverArtUrlForSize(STORED, drawn)).toBe(`${STORED}-${size}`)
  })

  it('resizes a cover stored against a single release', () => {
    const stored = STORED.replace('release-group', 'release')
    expect(coverArtUrlForSize(stored, 64)).toBe(`${stored}-250`)
  })

  it.each([
    'https://i.discogs.com/abc123/rs:fit/g:sm/q:90/h:600/w:600/czM6Ly9kaXNjb2dz.jpeg',
    'https://f4.bcbits.com/img/a3993977127_16.jpg',
    'https://coverartarchive.org.attacker.test/release-group/x/front',
    'https://example.com/https://coverartarchive.org/release-group/x/front',
    `${STORED}-500`,
    `${STORED}?v=1`,
    'https://coverartarchive.org/release/x/12345.jpg',
    '/seed-placeholders/release.svg',
    '',
  ])('leaves any other address unchanged: %s', url => {
    expect(coverArtUrlForSize(url, 64)).toBe(url)
  })
})
