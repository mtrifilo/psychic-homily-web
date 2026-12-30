import { cityKey, cityLabel } from './cityParamsFormat'
import type { CityWithCount } from './CityFilters'

const ALPHABET = [...'ABCDEFGHIJKLMNOPQRSTUVWXYZ']

/** The strip cell of the cities whose name does not start with a Latin letter. */
export const OTHER_LETTER = '#'

/**
 * Letters Unicode does not decompose into a base letter and an accent, so
 * stripping accents leaves them as they are.
 */
const UNDECOMPOSED: Record<string, string> = {
  æ: 'ae',
  œ: 'oe',
  ø: 'o',
  ł: 'l',
  đ: 'd',
  ð: 'd',
  ħ: 'h',
  ı: 'i',
  ß: 'ss',
  þ: 'th',
}

/** Text as search and the letter strip compare it: no accents, no case. */
export function foldCityText(text: string): string {
  return text
    .trim()
    .toLowerCase()
    .normalize('NFD')
    .replace(/\p{M}/gu, '')
    .replace(/[æœøłđðħıßþ]/g, letter => UNDECOMPOSED[letter])
}

/**
 * The same, with punctuation evened out, so "portland or" finds
 * "Portland, OR", "winston salem" finds "Winston-Salem", and a phone's curly
 * apostrophe matches a straight one.
 */
function foldForSearch(text: string): string {
  return foldCityText(text)
    .replace(/['’‘ʻʼ.]/g, '')
    .replace(/[\s,\p{Pd}]+/gu, ' ')
    .trim()
}

/** The strip cell a city files under. Every city has exactly one. */
export function cityLetter(city: { city: string }): string {
  const first = foldCityText(city.city).charAt(0).toUpperCase()
  return ALPHABET.includes(first) ? first : OTHER_LETTER
}

export interface CityLetterGroup {
  letter: string
  /** A to Z by name, then by state. Empty for a letter with no cities. */
  cities: CityWithCount[]
}

/**
 * The cities by first letter: always A to Z, then `#` only when some city
 * needs it.
 */
export function groupCitiesByLetter(cities: CityWithCount[]): CityLetterGroup[] {
  // The separator sorts before any printable character, so a name comes before
  // every longer name it starts.
  const sorted = cities
    .map(city => ({
      city,
      sortKey: `${foldCityText(city.city)}\u0000${foldCityText(city.state)}`,
    }))
    .sort((a, b) => (a.sortKey < b.sortKey ? -1 : a.sortKey > b.sortKey ? 1 : 0))
  const byLetter = new Map<string, CityWithCount[]>()
  for (const { city } of sorted) {
    const letter = cityLetter(city)
    const group = byLetter.get(letter)
    if (group) group.push(city)
    else byLetter.set(letter, [city])
  }
  const letters = byLetter.has(OTHER_LETTER)
    ? [...ALPHABET, OTHER_LETTER]
    : ALPHABET
  return letters.map(letter => ({ letter, cities: byLetter.get(letter) ?? [] }))
}

/**
 * Cities whose "City, State" contains the text: the ones that start with it
 * first, then the rest, most shows first in each group. Blank text matches
 * nothing.
 */
export function searchCities(
  cities: CityWithCount[],
  query: string
): CityWithCount[] {
  const needle = foldForSearch(query)
  if (!needle) return []
  const starts: CityWithCount[] = []
  const contains: CityWithCount[] = []
  for (const city of cities) {
    const at = foldForSearch(cityLabel(city)).indexOf(needle)
    if (at === 0) starts.push(city)
    else if (at > 0) contains.push(city)
  }
  const mostShowsFirst = (a: CityWithCount, b: CityWithCount) =>
    b.count - a.count || (cityKey(a) < cityKey(b) ? -1 : 1)
  return [...starts.sort(mostShowsFirst), ...contains.sort(mostShowsFirst)]
}
