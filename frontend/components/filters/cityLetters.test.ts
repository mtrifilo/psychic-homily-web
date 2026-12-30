import { describe, it, expect } from 'vitest'
import {
  cityLetter,
  foldCityText,
  groupCitiesByLetter,
  searchCities,
} from './cityLetters'
import type { CityWithCount } from './CityFilters'

const city = (name: string, state = 'AZ', count = 1): CityWithCount => ({
  city: name,
  state,
  count,
})
const names = (cities: CityWithCount[]) => cities.map(c => c.city)

describe('foldCityText', () => {
  it.each([
    ['San José', 'san jose'],
    ['ÅRHUS', 'arhus'],
    ['Łódź', 'lodz'],
    ['Tromsø', 'tromso'],
    ['  Mesa ', 'mesa'],
  ])('folds %s to %s', (from, to) => {
    expect(foldCityText(from)).toBe(to)
  })
})

describe('cityLetter', () => {
  it.each([
    ['Phoenix', 'P'],
    ['tempe', 'T'],
    ['Århus', 'A'],
    ['Østerbro', 'O'],
    ['Łódź', 'L'],
    ['29 Palms', '#'],
    ["'s-Hertogenbosch", '#'],
    ['東京', '#'],
    ['', '#'],
  ])('files %s under %s', (name, letter) => {
    expect(cityLetter({ city: name })).toBe(letter)
  })
})

describe('groupCitiesByLetter', () => {
  it('lists A to Z with the empty letters, and no # when nothing needs it', () => {
    const groups = groupCitiesByLetter([city('Mesa')])
    expect(groups.map(g => g.letter).join('')).toBe('ABCDEFGHIJKLMNOPQRSTUVWXYZ')
    expect(groups.filter(g => g.cities.length > 0)).toHaveLength(1)
  })

  it('adds # last for a city no letter holds, so every city is in one group', () => {
    const cities = [city('29 Palms', 'CA'), city('Mesa'), city('東京', 'Japan')]
    const groups = groupCitiesByLetter(cities)
    expect(groups.at(-1)?.letter).toBe('#')
    expect(groups.flatMap(g => g.cities)).toHaveLength(cities.length)
  })

  it('orders a letter A to Z whatever the counts, accents and case ignored', () => {
    const groups = groupCitiesByLetter([
      city('Sapporo', 'Japan', 50),
      city('São Paulo', 'Brazil', 2),
      city('Santiago', 'Chile', 9),
      city('San Jose', 'CA', 1),
      city('Santa Ana', 'CA', 30),
      city('Springfield', 'MO', 9),
      city('Springfield', 'IL', 1),
    ])
    const s = groups.find(g => g.letter === 'S')!.cities
    expect(s.map(c => `${c.city}, ${c.state}`)).toEqual([
      'San Jose, CA',
      'Santa Ana, CA',
      'Santiago, Chile',
      'São Paulo, Brazil',
      'Sapporo, Japan',
      'Springfield, IL',
      'Springfield, MO',
    ])
  })
})

describe('searchCities', () => {
  const cities = [
    city('Busan', 'South Korea', 40),
    city('San Diego', 'CA', 6),
    city('San José', 'CA', 13),
    city('Lausanne', 'Switzerland', 90),
    city('Tempe', 'AZ', 3),
  ]

  it('puts names that start with the text first, most shows first in each group', () => {
    expect(names(searchCities(cities, 'san'))).toEqual([
      'San José',
      'San Diego',
      'Lausanne',
      'Busan',
    ])
  })

  it('ignores accents and case both ways', () => {
    expect(names(searchCities(cities, 'san jose'))).toEqual(['San José'])
    expect(names(searchCities(cities, 'SAN DIÉGO'))).toEqual(['San Diego'])
  })

  it('matches the state, so "az" finds Arizona cities', () => {
    expect(names(searchCities(cities, 'az'))).toEqual(['Tempe'])
  })

  it.each([
    ['tempe az', 'Tempe', 'AZ'],
    ['tempe, a', 'Tempe', 'AZ'],
    ['st louis', 'St. Louis', 'MO'],
    ['Coeur d’Al', "Coeur d'Alene", 'ID'],
    ['winston salem', 'Winston-Salem', 'NC'],
    ['wilkes-barre', 'Wilkes–Barre', 'PA'],
    ['kaneohe', 'Kāneʻohe', 'HI'],
  ])('finds by %s whatever the punctuation', (query, name, state) => {
    expect(names(searchCities([city(name, state)], query))).toEqual([name])
  })

  it('matches nothing for blank text', () => {
    expect(searchCities(cities, '   ')).toEqual([])
  })
})
