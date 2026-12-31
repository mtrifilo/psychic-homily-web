import { describe, expect, it } from 'vitest'
import {
  LABEL_UPCOMING_NEAR_LIMIT,
  LABEL_UPCOMING_PHONE_ROWS,
  basedInName,
  formatVenueDay,
  labelMatesLine,
  catalogYear,
  missingFactsSentence,
  missingLabelFacts,
  nearGroupTitle,
  sharedArtistsLine,
} from './labelPage'

describe('basedInName', () => {
  it.each([
    [{ city: 'Portland', state: 'ME', shares_name: true }, 'Portland, ME'],
    [{ city: 'Phoenix', state: 'AZ', shares_name: false }, 'Phoenix'],
    [{ city: 'London', shares_name: true }, 'London'],
  ])('%j prints as "%s"', (place, printed) => {
    expect(basedInName({ ...place, artist_count: 2 })).toBe(printed)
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

describe('labelMatesLine', () => {
  it('is null when nobody else from the label is on the show', () => {
    expect(labelMatesLine([], 0)).toBeNull()
  })

  it('names one', () => {
    expect(labelMatesLine(['Swervedriver'], 1)).toBe('with Swervedriver')
  })
})

describe('the Near cap', () => {
  it('never exceeds the rows a phone shows', () => {
    expect(LABEL_UPCOMING_NEAR_LIMIT).toBeLessThanOrEqual(LABEL_UPCOMING_PHONE_ROWS)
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

describe('formatVenueDay', () => {
  it('prints the venue calendar day as given', () => {
    expect(formatVenueDay('2027-01-09')).toBe('Sat, Jan 9')
  })

  it('refuses anything that is not a calendar date', () => {
    expect(formatVenueDay('')).toBeNull()
    expect(formatVenueDay('2027-01-09T03:00:00Z')).toBeNull()
  })
})
