import { describe, expect, it } from 'vitest'

import { FALLBACK_RETURN_TO } from '@/lib/auth-href'
import { loadBackendCorpus } from '@/test/loadBackendCorpus'

import { promptingPageFrom, sanitizeReturnTo } from './auth-redirect-utils'

// The Go sanitizer's test reads the same file; its _comment states the contract.
const corpus = loadBackendCorpus<{
  fallback: string
  cases: { name: string; input: string; want: string; rule: string }[]
}>('internal/api/handlers/auth/testdata/return_to_corpus.json')

describe('sanitizeReturnTo', () => {
  // Named explicitly: an empty array turns its `it.each` into zero tests.
  it('reads cases from the shared corpus', () => {
    expect(corpus.cases.length).toBeGreaterThan(0)
  })

  it('falls back to the path the backend falls back to', () => {
    expect(FALLBACK_RETURN_TO).toBe(corpus.fallback)
  })

  it.each(corpus.cases)('$name', ({ input, want, rule }) => {
    expect(sanitizeReturnTo(input), rule).toBe(want)
  })

  // The Go sanitizer takes a string, so the shared corpus has no case for these.
  it('returns fallback for null and undefined', () => {
    expect(sanitizeReturnTo(undefined)).toBe(FALLBACK_RETURN_TO)
    expect(sanitizeReturnTo(null)).toBe(FALLBACK_RETURN_TO)
  })
})

describe('promptingPageFrom', () => {
  it.each([
    ['a page', 'returnTo=%2Fshows%2Fsome-band', '/shows/some-band'],
    ['a page without its query or fragment', 'returnTo=%2Fshows%3Fcity%3Dx%23top', '/shows'],
    ['the home page with a query', 'returnTo=%2F%3Fcity%3Dx', '/'],
    ['the home page', 'returnTo=%2F', '/'],
    ["the home hero's sign-up link", 'tab=signup', '/'],
    ['a gated control on the home page', 'intent=save', '/'],
    ['a gated control elsewhere', 'returnTo=%2Fvenues%2Fx&intent=follow', '/venues/x'],
    ['a plain sign-in link', '', undefined],
    ['an intent no control names', 'intent=other', undefined],
    ['a refused destination', 'returnTo=%2F%2Fevil.example%2Fshows%2Fx', undefined],
    ['a refused destination on the sign-up tab', 'returnTo=https%3A%2F%2Fevil.example&tab=signup', undefined],
    ['the sign-in page itself', 'returnTo=%2Fauth', undefined],
  ])('reads %s', (_name, query, want) => {
    expect(promptingPageFrom(new URLSearchParams(query))).toBe(want)
  })
})
