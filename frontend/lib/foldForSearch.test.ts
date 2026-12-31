import { describe, expect, it } from 'vitest'
import { foldForSearch } from './foldForSearch'

describe('foldForSearch', () => {
  it.each([
    ['Musique Concrète', 'musique concrete'],
    ['Røyksopp', 'royksopp'],
    ['STRAßE', 'strasse'],
    ['World’s Fair', "world's fair"],
  ])('folds %s and %s alike', (stored, typed) => {
    expect(foldForSearch(stored)).toBe(foldForSearch(typed))
  })

  it('keeps other punctuation and spaces', () => {
    expect(foldForSearch('Go-Go, 9 AM')).toBe('go-go, 9 am')
  })
})
