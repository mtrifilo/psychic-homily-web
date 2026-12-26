import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'
import { PLACEHOLDER_ARTIST_NAMES, isPlaceholderArtistName } from './placeholderArtists'

const corpus = JSON.parse(
  readFileSync(
    join(
      __dirname,
      '../../../backend/internal/services/catalog/testdata/placeholder_artist_names.json'
    ),
    'utf8'
  )
) as { names: string[]; cases: { name: string; placeholder: boolean }[] }

describe('placeholder artist names', () => {
  it('are the backend list', () => {
    expect(corpus.names).toHaveLength(9)
    expect([...PLACEHOLDER_ARTIST_NAMES]).toEqual(corpus.names)
  })

  it('are recognised as the backend recognises them', () => {
    expect(corpus.cases.length).toBeGreaterThan(0)
    for (const { name, placeholder } of corpus.cases) {
      expect({ name, placeholder: isPlaceholderArtistName(name) }).toEqual({ name, placeholder })
    }
  })
})
