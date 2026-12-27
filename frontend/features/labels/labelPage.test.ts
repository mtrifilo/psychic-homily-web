import { describe, expect, it } from 'vitest'
import {
  basedInName,
  nextPageCount,
  formatVenueDay,
  catalogYear,
  missingFactsSentence,
  missingLabelFacts,
  nearGroupTitle,
  pluralize,
  sharedArtistsLine,
  uniqueById,
} from './labelPage'

describe('basedInName', () => {
  const city = (name: string, state?: string) => ({ city: name, state, artist_count: 2 })

  it.each([
    ['one name in two states', [city('Portland', 'ME'), city('Portland', 'OR')], ['Portland, ME', 'Portland, OR']],
    ['no shared name', [city('Phoenix', 'AZ'), city('London')], ['Phoenix', 'London']],
    ['only the shared name', [city('Phoenix', 'AZ'), city('London'), city('London', 'KY')], ['Phoenix', 'London', 'London, KY']],
    ['one name in two spellings', [city('Montréal'), city('Montreal', 'WI')], ['Montréal', 'Montreal, WI']],
  ])('prints the state for a shared name only: %s', (_case, places, printed) => {
    expect(places.map(place => basedInName(place, places))).toEqual(printed)
  })
})

describe('sharedArtistsLine', () => {
  it.each([
    [['Bassholes', 'Jay Reatard'], 8, 'Bassholes, Jay Reatard and 6 more'],
    [['Bassholes', 'Jay Reatard'], 3, 'Bassholes, Jay Reatard and 1 more'],
    [['Cold Cave', 'Iceage'], 2, 'Cold Cave and Iceage'],
    [[], 2, ''],
  ])('%j of %i reads "%s"', (names, count, line) => {
    expect(sharedArtistsLine(names, count)).toBe(line)
  })
})

describe('catalogYear', () => {
  it('reads the year from the release date when there is one', () => {
    expect(catalogYear({ release_date: '2024-11-08', release_year: 2023 })).toBe(2024)
  })

  it('falls back to the stored year without a date', () => {
    expect(catalogYear({ release_date: null, release_year: 2019 })).toBe(2019)
  })

  it('is null with neither', () => {
    expect(catalogYear({ release_date: null, release_year: null })).toBeNull()
  })
})

describe('uniqueById', () => {
  it('keeps page order and drops a row repeated on a later page', () => {
    const rows = uniqueById([
      [{ id: 1 }, { id: 2 }],
      [{ id: 2 }, { id: 3 }],
    ])
    expect(rows.map(row => row.id)).toEqual([1, 2, 3])
  })

  it('drops rows already shown elsewhere', () => {
    const rows = uniqueById([[{ id: 1 }, { id: 4 }]], new Set([1]))
    expect(rows.map(row => row.id)).toEqual([4])
  })

  it('tolerates a null page', () => {
    expect(uniqueById([null, [{ id: 7 }]]).map(row => row.id)).toEqual([7])
  })
})

describe('missingLabelFacts', () => {
  it('names the city and the founded year when both are missing', () => {
    const facts = missingLabelFacts({ city: '  ', founded_year: null })
    expect(facts).toEqual(['city', 'founded_year'])
    expect(missingFactsSentence(facts)).toBe('Not filled in yet: city, founded year.')
  })

  it('names nothing when both are filled in', () => {
    expect(missingLabelFacts({ city: 'Leeds', founded_year: 1994 })).toEqual([])
  })
})

describe('nearGroupTitle', () => {
  it('names a single city', () => {
    expect(nearGroupTitle([{ city: 'Phoenix', state: 'AZ' }])).toBe('Near Phoenix')
  })

  it('names no city for several', () => {
    expect(
      nearGroupTitle([
        { city: 'Phoenix', state: 'AZ' },
        { city: 'Tucson', state: 'AZ' },
      ])
    ).toBe('Near your cities')
  })
})

describe('pluralize', () => {
  it('uses the singular for one and groups thousands', () => {
    expect(pluralize(1, 'show', 'shows')).toBe('1 show')
    expect(pluralize(1200, 'show', 'shows')).toBe('1,200 shows')
  })
})

describe('formatVenueDay', () => {
  it('prints the venue calendar day as given', () => {
    expect(formatVenueDay('2027-01-09')).toBe('Sat, Jan 9')
  })

  it('refuses anything that is not a calendar date', () => {
    expect(formatVenueDay('')).toBeNull()
    expect(formatVenueDay('2027-01-09T03:00:00Z')).toBeNull()
  })
})

describe('nextPageCount', () => {
  it('counts what the server has left past the pages asked for, at most a page', () => {
    expect(nextPageCount(1, 230)).toBe(100)
    expect(nextPageCount(2, 230)).toBe(30)
    expect(nextPageCount(3, 230)).toBe(0)
  })
})
