import { describe, it, expect } from 'vitest'

import { loadBackendCorpus } from '@/test/loadBackendCorpus'

import {
  FALLBACK_SHOW_TIMEZONE,
  getTimezoneForState,
  combineDateTimeToUTC,
  resolveLocalClockToUTC,
  formatInTimezone,
  formatMonthDayInTimezone,
  formatWeekdayMonthDayInTimezone,
  formatDateInTimezone,
  formatTimeInTimezone,
  formatCompactTimeInTimezone,
  parseISOToDateAndTime,
  toZonedDateOnly,
  toZonedISOString,
} from './timeUtils'

describe('getTimezoneForState', () => {
  it('returns correct timezone for known states', () => {
    expect(getTimezoneForState('AZ')).toBe('America/Phoenix')
    expect(getTimezoneForState('CA')).toBe('America/Los_Angeles')
    expect(getTimezoneForState('NV')).toBe('America/Los_Angeles')
    expect(getTimezoneForState('CO')).toBe('America/Denver')
    expect(getTimezoneForState('NM')).toBe('America/Denver')
    expect(getTimezoneForState('TX')).toBe('America/Chicago')
    expect(getTimezoneForState('NY')).toBe('America/New_York')
  })

  // PSY-986 regression: the map was synced to full US coverage. These states
  // previously fell through to America/Phoenix (the live display bug). MI/ND/NE/SD
  // were the last gaps found in adversarial review.
  it('covers US states beyond the original 7 (full-US sync)', () => {
    expect(getTimezoneForState('IL')).toBe('America/Chicago')
    expect(getTimezoneForState('MN')).toBe('America/Chicago')
    expect(getTimezoneForState('WA')).toBe('America/Los_Angeles')
    expect(getTimezoneForState('OR')).toBe('America/Los_Angeles')
    expect(getTimezoneForState('MA')).toBe('America/New_York')
    expect(getTimezoneForState('FL')).toBe('America/New_York')
    expect(getTimezoneForState('UT')).toBe('America/Denver')
    expect(getTimezoneForState('MI')).toBe('America/New_York')
    expect(getTimezoneForState('ND')).toBe('America/Chicago')
    expect(getTimezoneForState('NE')).toBe('America/Chicago')
    expect(getTimezoneForState('SD')).toBe('America/Chicago')
    expect(getTimezoneForState('AK')).toBe('America/Anchorage')
    expect(getTimezoneForState('HI')).toBe('Pacific/Honolulu')
  })

  // Stronger guard: every US state + DC must resolve to a real zone, never the
  // Arizona default (except AZ itself). Catches any future dropped state.
  it('maps all 50 states + DC without falling back to Phoenix (except AZ)', () => {
    const allStates = [
      'AL', 'AK', 'AZ', 'AR', 'CA', 'CO', 'CT', 'DE', 'DC', 'FL', 'GA',
      'HI', 'ID', 'IL', 'IN', 'IA', 'KS', 'KY', 'LA', 'ME', 'MD', 'MA',
      'MI', 'MN', 'MS', 'MO', 'MT', 'NE', 'NV', 'NH', 'NJ', 'NM', 'NY',
      'NC', 'ND', 'OH', 'OK', 'OR', 'PA', 'RI', 'SC', 'SD', 'TN', 'TX',
      'UT', 'VT', 'VA', 'WA', 'WV', 'WI', 'WY',
    ]
    for (const s of allStates) {
      if (s === 'AZ') continue
      expect(getTimezoneForState(s)).not.toBe('America/Phoenix')
    }
  })

  it('handles lowercase state codes', () => {
    expect(getTimezoneForState('az')).toBe('America/Phoenix')
    expect(getTimezoneForState('ca')).toBe('America/Los_Angeles')
  })

  it('handles mixed case state codes', () => {
    expect(getTimezoneForState('Az')).toBe('America/Phoenix')
    expect(getTimezoneForState('cA')).toBe('America/Los_Angeles')
  })

  // Asserted through the exported constant, not a fourth copy of the literal:
  // the value was once spelled twice (here and as `resolveShowTimezone`'s
  // `state || 'AZ'`) and the two only happened to agree (PSY-1696).
  it('defaults to the one fallback constant for unknown states', () => {
    expect(FALLBACK_SHOW_TIMEZONE).toBe('America/Phoenix')
    expect(getTimezoneForState('XX')).toBe(FALLBACK_SHOW_TIMEZONE)
    expect(getTimezoneForState('ZZ')).toBe(FALLBACK_SHOW_TIMEZONE)
    expect(getTimezoneForState('')).toBe(FALLBACK_SHOW_TIMEZONE)
  })
})

describe('combineDateTimeToUTC', () => {
  it('combines date and time into UTC ISO string', () => {
    const result = combineDateTimeToUTC('2024-12-15', '19:30')
    // Result should be a valid ISO string ending with Z (UTC)
    expect(result).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/)
  })

  it('produces Go-compatible format without milliseconds', () => {
    const result = combineDateTimeToUTC('2024-06-01', '14:00')
    // Should NOT have milliseconds (.000)
    expect(result).not.toContain('.')
    expect(result).toMatch(/Z$/)
  })

  it('handles midnight correctly', () => {
    const result = combineDateTimeToUTC('2024-01-01', '00:00')
    expect(result).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/)
  })

  it('handles noon correctly', () => {
    const result = combineDateTimeToUTC('2024-07-04', '12:00')
    expect(result).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/)
  })

  it('handles end of day correctly', () => {
    const result = combineDateTimeToUTC('2024-12-31', '23:59')
    expect(result).toMatch(/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/)
  })

  it('uses specified timezone (America/Phoenix is UTC-7 year-round)', () => {
    // 8:00 PM in Phoenix (UTC-7) = 3:00 AM next day UTC
    const result = combineDateTimeToUTC('2026-01-25', '20:00', 'America/Phoenix')
    expect(result).toBe('2026-01-26T03:00:00Z')
  })

  it('uses specified timezone (America/New_York EST is UTC-5)', () => {
    // 8:00 PM in New York (EST, UTC-5) = 1:00 AM next day UTC
    const result = combineDateTimeToUTC('2026-01-25', '20:00', 'America/New_York')
    expect(result).toBe('2026-01-26T01:00:00Z')
  })

  it('produces different UTC times for different timezones with same local time', () => {
    const phoenix = combineDateTimeToUTC('2026-01-25', '20:00', 'America/Phoenix')
    const newYork = combineDateTimeToUTC('2026-01-25', '20:00', 'America/New_York')
    // Phoenix (UTC-7) should be 2 hours later in UTC than New York (UTC-5)
    expect(phoenix).toBe('2026-01-26T03:00:00Z')
    expect(newYork).toBe('2026-01-26T01:00:00Z')
  })

  it('handles DST correctly for America/Los_Angeles', () => {
    // Summer (PDT, UTC-7): 8 PM = 3 AM next day UTC
    const summer = combineDateTimeToUTC('2026-07-15', '20:00', 'America/Los_Angeles')
    expect(summer).toBe('2026-07-16T03:00:00Z')

    // Winter (PST, UTC-8): 8 PM = 4 AM next day UTC
    const winter = combineDateTimeToUTC('2026-01-15', '20:00', 'America/Los_Angeles')
    expect(winter).toBe('2026-01-16T04:00:00Z')
  })

  it('handles America/Chicago (CST/CDT)', () => {
    // Winter (CST, UTC-6): 8 PM = 2 AM next day UTC
    const result = combineDateTimeToUTC('2026-01-25', '20:00', 'America/Chicago')
    expect(result).toBe('2026-01-26T02:00:00Z')
  })
})

describe('formatInTimezone', () => {
  it('formats UTC date in specified timezone', () => {
    const utcDate = '2024-12-15T02:30:00Z' // 2:30 AM UTC
    const result = formatInTimezone(utcDate, 'America/Phoenix', {
      hour: 'numeric',
      minute: '2-digit',
      hour12: true,
    })
    // Phoenix is UTC-7, so 2:30 AM UTC = 7:30 PM previous day
    expect(result).toBe('7:30 PM')
  })

  it('handles Arizona (no DST) correctly', () => {
    // In summer, Phoenix is UTC-7 (same as PDT)
    const summerDate = '2024-07-15T19:00:00Z' // 7 PM UTC
    const summerResult = formatInTimezone(summerDate, 'America/Phoenix', {
      hour: 'numeric',
      hour12: true,
    })
    expect(summerResult).toBe('12 PM') // 7 PM - 7 hours = 12 PM

    // In winter, Phoenix is still UTC-7 (while PST is UTC-8)
    const winterDate = '2024-01-15T19:00:00Z' // 7 PM UTC
    const winterResult = formatInTimezone(winterDate, 'America/Phoenix', {
      hour: 'numeric',
      hour12: true,
    })
    expect(winterResult).toBe('12 PM') // Same offset year-round
  })

  it('handles DST transitions for other states', () => {
    // California observes DST
    // Summer: PDT (UTC-7), Winter: PST (UTC-8)
    const summerDate = '2024-07-15T19:00:00Z' // During PDT
    const winterDate = '2024-01-15T19:00:00Z' // During PST

    const summerResult = formatInTimezone(summerDate, 'America/Los_Angeles', {
      hour: 'numeric',
      hour12: true,
    })
    const winterResult = formatInTimezone(winterDate, 'America/Los_Angeles', {
      hour: 'numeric',
      hour12: true,
    })

    // Summer: 7 PM UTC - 7 hours = 12 PM
    expect(summerResult).toBe('12 PM')
    // Winter: 7 PM UTC - 8 hours = 11 AM
    expect(winterResult).toBe('11 AM')
  })

  it('formats with various options', () => {
    const date = '2024-12-25T18:00:00Z'
    const result = formatInTimezone(date, 'America/New_York', {
      weekday: 'long',
      month: 'long',
      day: 'numeric',
      year: 'numeric',
    })
    expect(result).toContain('December')
    expect(result).toContain('25')
    expect(result).toContain('2024')
  })
})

describe('formatDateInTimezone', () => {
  it('formats date as "Mon, Dec 1" style', () => {
    const date = '2024-12-15T12:00:00Z'
    const result = formatDateInTimezone(date, 'America/Phoenix')
    // Should include weekday, month, and day
    expect(result).toMatch(/^[A-Z][a-z]{2}, [A-Z][a-z]{2} \d{1,2}$/)
  })

  it('displays correct date for timezone', () => {
    // 3 AM UTC on Dec 15 = 8 PM Dec 14 in Phoenix (UTC-7)
    const date = '2024-12-15T03:00:00Z'
    const result = formatDateInTimezone(date, 'America/Phoenix')
    expect(result).toContain('14') // Should show Dec 14, not Dec 15
    expect(result).toContain('Dec')
  })

  it('handles different timezones correctly', () => {
    const date = '2024-07-04T04:00:00Z' // 4 AM UTC on July 4

    // In New York (UTC-4 during DST): midnight July 4
    const nyResult = formatDateInTimezone(date, 'America/New_York')
    expect(nyResult).toContain('4')
    expect(nyResult).toContain('Jul')

    // In Phoenix (UTC-7): 9 PM July 3
    const phxResult = formatDateInTimezone(date, 'America/Phoenix')
    expect(phxResult).toContain('3')
    expect(phxResult).toContain('Jul')
  })
})

describe('formatMonthDayInTimezone', () => {
  it('prints the month and day on the given clock', () => {
    // 03:00 UTC on Jan 28 is still the evening of Jan 27 in Phoenix.
    expect(
      formatMonthDayInTimezone('2027-01-28T03:00:00Z', 'America/Phoenix')
    ).toBe('Jan 27')
    expect(formatMonthDayInTimezone('2027-01-28T03:00:00Z', 'UTC')).toBe('Jan 28')
  })
})

describe('formatWeekdayMonthDayInTimezone', () => {
  it('prints weekday, month and day with no comma, on the given clock', () => {
    expect(
      formatWeekdayMonthDayInTimezone('2027-01-28T03:00:00Z', 'America/Phoenix')
    ).toBe('Wed Jan 27')
    expect(
      formatWeekdayMonthDayInTimezone('2027-01-28T03:00:00Z', 'UTC')
    ).toBe('Thu Jan 28')
  })
})

describe('formatTimeInTimezone', () => {
  it('formats time as "7:30 PM" style', () => {
    const date = '2024-12-15T02:30:00Z' // 2:30 AM UTC
    const result = formatTimeInTimezone(date, 'America/Phoenix')
    // Phoenix is UTC-7, so 2:30 AM UTC = 7:30 PM previous day
    expect(result).toBe('7:30 PM')
  })

  it('uses 12-hour format with AM/PM', () => {
    const morningDate = '2024-12-15T15:00:00Z' // 3 PM UTC = 8 AM Phoenix
    const morningResult = formatTimeInTimezone(morningDate, 'America/Phoenix')
    expect(morningResult).toBe('8:00 AM')

    const eveningDate = '2024-12-15T02:00:00Z' // 2 AM UTC = 7 PM prev day Phoenix
    const eveningResult = formatTimeInTimezone(eveningDate, 'America/Phoenix')
    expect(eveningResult).toBe('7:00 PM')
  })

  it('handles midnight and noon', () => {
    // Noon in Phoenix = 7 PM UTC (Phoenix is UTC-7)
    const noonUtc = '2024-06-15T19:00:00Z'
    const noonResult = formatTimeInTimezone(noonUtc, 'America/Phoenix')
    expect(noonResult).toBe('12:00 PM')

    // Midnight in Phoenix = 7 AM UTC
    const midnightUtc = '2024-06-15T07:00:00Z'
    const midnightResult = formatTimeInTimezone(midnightUtc, 'America/Phoenix')
    expect(midnightResult).toBe('12:00 AM')
  })

  it('pads minutes correctly', () => {
    const date = '2024-12-15T02:05:00Z' // 2:05 AM UTC = 7:05 PM Phoenix
    const result = formatTimeInTimezone(date, 'America/Phoenix')
    expect(result).toBe('7:05 PM')
  })
})

describe('parseISOToDateAndTime', () => {
  // Note: parseISOToDateAndTime uses local time, so tests may vary by environment
  // These tests use toISOString() to create consistent UTC strings

  it('returns date in YYYY-MM-DD format', () => {
    const isoDate = new Date(2024, 11, 15, 19, 30).toISOString() // Dec 15, 2024 7:30 PM local
    const result = parseISOToDateAndTime(isoDate)
    expect(result.date).toMatch(/^\d{4}-\d{2}-\d{2}$/)
  })

  it('returns time in HH:MM format', () => {
    const isoDate = new Date(2024, 11, 15, 19, 30).toISOString()
    const result = parseISOToDateAndTime(isoDate)
    expect(result.time).toMatch(/^\d{2}:\d{2}$/)
  })

  it('pads single-digit months correctly', () => {
    const isoDate = new Date(2024, 0, 5, 10, 0).toISOString() // Jan 5
    const result = parseISOToDateAndTime(isoDate)
    // Month should be padded to 01
    expect(result.date).toMatch(/-0[1-9]-/)
  })

  it('pads single-digit days correctly', () => {
    const isoDate = new Date(2024, 11, 5, 10, 0).toISOString() // Dec 5
    const result = parseISOToDateAndTime(isoDate)
    expect(result.date).toMatch(/-05$/)
  })

  it('pads single-digit hours correctly', () => {
    const isoDate = new Date(2024, 11, 15, 9, 30).toISOString() // 9:30 AM
    const result = parseISOToDateAndTime(isoDate)
    expect(result.time).toMatch(/^0\d:/)
  })

  it('pads single-digit minutes correctly', () => {
    const isoDate = new Date(2024, 11, 15, 19, 5).toISOString() // 7:05 PM
    const result = parseISOToDateAndTime(isoDate)
    expect(result.time).toMatch(/:05$/)
  })

  it('handles midnight', () => {
    const isoDate = new Date(2024, 11, 15, 0, 0).toISOString()
    const result = parseISOToDateAndTime(isoDate)
    expect(result.time).toBe('00:00')
  })

  it('handles end of day', () => {
    const isoDate = new Date(2024, 11, 15, 23, 59).toISOString()
    const result = parseISOToDateAndTime(isoDate)
    expect(result.time).toBe('23:59')
  })

  it('parses UTC time into America/Phoenix timezone', () => {
    // 3:00 AM UTC on Jan 26 = 8:00 PM Jan 25 in Phoenix (UTC-7)
    const result = parseISOToDateAndTime('2026-01-26T03:00:00Z', 'America/Phoenix')
    expect(result.date).toBe('2026-01-25')
    expect(result.time).toBe('20:00')
  })

  it('parses UTC time into America/New_York timezone', () => {
    // 1:00 AM UTC on Jan 26 = 8:00 PM Jan 25 in New York (EST, UTC-5)
    const result = parseISOToDateAndTime('2026-01-26T01:00:00Z', 'America/New_York')
    expect(result.date).toBe('2026-01-25')
    expect(result.time).toBe('20:00')
  })

  it('handles DST for America/Los_Angeles', () => {
    // Summer (PDT, UTC-7): 3 AM UTC July 16 = 8 PM July 15 in LA
    const summer = parseISOToDateAndTime('2026-07-16T03:00:00Z', 'America/Los_Angeles')
    expect(summer.date).toBe('2026-07-15')
    expect(summer.time).toBe('20:00')

    // Winter (PST, UTC-8): 4 AM UTC Jan 16 = 8 PM Jan 15 in LA
    const winter = parseISOToDateAndTime('2026-01-16T04:00:00Z', 'America/Los_Angeles')
    expect(winter.date).toBe('2026-01-15')
    expect(winter.time).toBe('20:00')
  })
})

describe('round-trip conversions', () => {
  it('round-trips through parse and combine with a specific timezone', () => {
    // Start with a known UTC time: 3 AM UTC Jan 26 = 8 PM Jan 25 Phoenix
    const utcIso = '2026-01-26T03:00:00Z'
    const tz = 'America/Phoenix'

    const { date, time } = parseISOToDateAndTime(utcIso, tz)
    expect(date).toBe('2026-01-25')
    expect(time).toBe('20:00')

    const roundTripped = combineDateTimeToUTC(date, time, tz)
    expect(roundTripped).toBe(utcIso)
  })

  it('round-trips with America/New_York', () => {
    const utcIso = '2026-01-26T01:00:00Z'
    const tz = 'America/New_York'

    const { date, time } = parseISOToDateAndTime(utcIso, tz)
    const roundTripped = combineDateTimeToUTC(date, time, tz)
    expect(roundTripped).toBe(utcIso)
  })

  it('round-trips with DST timezone (summer)', () => {
    const utcIso = '2026-07-16T03:00:00Z'
    const tz = 'America/Los_Angeles'

    const { date, time } = parseISOToDateAndTime(utcIso, tz)
    const roundTripped = combineDateTimeToUTC(date, time, tz)
    expect(roundTripped).toBe(utcIso)
  })

  it('parseISOToDateAndTime output can be used with combineDateTimeToUTC (no timezone)', () => {
    const originalDate = new Date(2024, 11, 15, 19, 30) // Local time
    const isoString = originalDate.toISOString()

    const { date, time } = parseISOToDateAndTime(isoString)
    const roundTripped = combineDateTimeToUTC(date, time)

    // The round-tripped result should produce the same local time
    const roundTrippedDate = new Date(roundTripped)
    expect(roundTrippedDate.getFullYear()).toBe(originalDate.getFullYear())
    expect(roundTrippedDate.getMonth()).toBe(originalDate.getMonth())
    expect(roundTrippedDate.getDate()).toBe(originalDate.getDate())
    expect(roundTrippedDate.getHours()).toBe(originalDate.getHours())
    expect(roundTrippedDate.getMinutes()).toBe(originalDate.getMinutes())
  })
})

describe('error handling', () => {
  it('formatInTimezone handles invalid date gracefully', () => {
    const result = formatInTimezone('invalid-date', 'America/Phoenix', {
      hour: 'numeric',
    })
    // Invalid Date produces "Invalid Date" string in toLocaleString
    expect(result).toBe('Invalid Date')
  })

  it('parseISOToDateAndTime handles invalid date', () => {
    const result = parseISOToDateAndTime('invalid-date')
    // NaN values will be returned for invalid dates
    expect(result.date).toContain('NaN')
    expect(result.time).toContain('NaN')
  })
})

describe('toZonedISOString (PSY-986)', () => {
  // 8 PM Phoenix on Mar 14 is stored as 03:00Z Mar 15.
  const utc = '2026-03-15T03:00:00Z'

  it('emits ISO 8601 with the venue offset (Phoenix, no DST)', () => {
    expect(toZonedISOString(utc, 'America/Phoenix')).toBe('2026-03-14T20:00:00-07:00')
  })

  it('reflects DST for New York (EDT in March)', () => {
    expect(toZonedISOString(utc, 'America/New_York')).toBe('2026-03-14T23:00:00-04:00')
  })

  it('handles non-US zones (Europe/Berlin)', () => {
    // 03:00Z = 04:00 CET (Berlin is UTC+1 in mid-March, before EU DST starts).
    expect(toZonedISOString(utc, 'Europe/Berlin')).toBe('2026-03-15T04:00:00+01:00')
  })

  it('uses +00:00 for UTC', () => {
    expect(toZonedISOString(utc, 'UTC')).toBe('2026-03-15T03:00:00+00:00')
  })
})

describe('formatCompactTimeInTimezone', () => {
  it('drops the minutes on the hour', () => {
    // 03:00Z is 20:00 in Phoenix, which has no half hour to state.
    expect(
      formatCompactTimeInTimezone('2026-03-15T03:00:00Z', 'America/Phoenix')
    ).toBe('8PM')
  })

  it('keeps the minutes off the hour', () => {
    // A 19:30 door cannot be said as 7PM without moving it half an hour.
    expect(
      formatCompactTimeInTimezone('2026-03-15T02:30:00Z', 'America/Phoenix')
    ).toBe('7:30PM')
  })

  it('reads the hour in the ZONE it was given, not the runtime', () => {
    const utc = '2026-03-15T03:00:00Z'
    expect(formatCompactTimeInTimezone(utc, 'America/Phoenix')).toBe('8PM')
    expect(formatCompactTimeInTimezone(utc, 'America/New_York')).toBe('11PM')
  })

  it('says 12AM for midnight rather than 0AM', () => {
    expect(
      formatCompactTimeInTimezone('2026-03-15T07:00:00Z', 'America/Phoenix')
    ).toBe('12AM')
  })

  it('returns an empty string for an unreadable instant', () => {
    // `formatToParts` THROWS on an invalid date, and a rail row must not take
    // the page down because one payload field was junk.
    expect(formatCompactTimeInTimezone('not-a-date', 'America/Phoenix')).toBe('')
  })
})

describe('toZonedDateOnly', () => {
  // Same instant as the suite above: 8 PM Phoenix on Mar 14, stored 03:00Z on
  // the 15th, so every zone below disagrees about the calendar day.
  const utc = '2026-03-15T03:00:00Z'

  // Direct assertions rather than a comparison against `toZonedISOString`,
  // which this is derived from: a test written as a slice of the thing under
  // test could not fail if that thing's date half moved.
  it('names the venue-local calendar day, zero-padded', () => {
    expect(toZonedDateOnly(utc, 'America/Phoenix')).toBe('2026-03-14')
    expect(toZonedDateOnly(utc, 'America/New_York')).toBe('2026-03-14')
    expect(toZonedDateOnly(utc, 'Europe/Berlin')).toBe('2026-03-15')
    expect(toZonedDateOnly(utc, 'UTC')).toBe('2026-03-15')
  })

  it('pads a single-digit month and day', () => {
    expect(toZonedDateOnly('2026-01-05T18:00:00Z', 'UTC')).toBe('2026-01-05')
  })

  it('names the day the venue-local midnight boundary falls on', () => {
    // 07:00Z is exactly midnight in Phoenix, which is the day AFTER the
    // instant's own UTC evening in every negative-offset zone.
    expect(toZonedDateOnly('2026-03-15T07:00:00Z', 'America/Phoenix')).toBe(
      '2026-03-15'
    )
    expect(toZonedDateOnly('2026-03-15T06:59:00Z', 'America/Phoenix')).toBe(
      '2026-03-14'
    )
  })
})

const dstCorpus = loadBackendCorpus<{
  cases: {
    date: string
    clock: string
    zone: string
    utc: string
    exists: boolean
    ambiguous: boolean
    why: string
  }[]
}>('internal/utils/testdata/dst_clock_corpus.json')

describe('cross-language DST corpus (this resolver and the Go writers are one rule)', () => {
  it('has rows on every side of both transitions', () => {
    // Named explicitly: an empty array turns the it.each blocks below into zero
    // tests, so the whole gate would stop asserting with nothing failing.
    expect(dstCorpus.cases.length).toBeGreaterThan(0)
    expect(dstCorpus.cases.filter(c => !c.exists).length).toBeGreaterThanOrEqual(
      2
    )
    expect(
      dstCorpus.cases.filter(c => c.ambiguous).length
    ).toBeGreaterThanOrEqual(2)
  })

  it.each(
    dstCorpus.cases.map(c => [`${c.date} ${c.clock} ${c.zone}`, c] as const)
  )('%s resolves to the instant Go does', (_name, c) => {
    expect(combineDateTimeToUTC(c.date, c.clock, c.zone)).toBe(c.utc)
  })

  it.each(
    dstCorpus.cases.map(c => [`${c.date} ${c.clock} ${c.zone}`, c] as const)
  )('%s agrees with the corpus about whether the clock exists', (_name, c) => {
    expect(resolveLocalClockToUTC(c.date, c.clock, c.zone).exists).toBe(c.exists)
  })
})

describe('combineDateTimeToUTC across DST transitions', () => {
  // The cases the corpus rows exist for, spelled out so a failure names the
  // fact rather than a row index.

  it('keeps a doors/music pair an hour apart across a spring-forward gap', () => {
    // The one-probe form below is what this replaced, run here so the claim is
    // executable: it lands both stated clocks on one instant.
    const doors = combineDateTimeToUTC('2026-03-29', '00:30', 'Europe/Berlin')
    const music = combineDateTimeToUTC('2026-03-29', '01:30', 'Europe/Berlin')
    expect(doors).toBe('2026-03-28T23:30:00Z')
    expect(music).toBe('2026-03-29T00:30:00Z')
    expect(Date.parse(music) - Date.parse(doors)).toBe(60 * 60 * 1000)
  })

  it('reports the skipped hour as nonexistent in a US zone', () => {
    expect(resolveLocalClockToUTC('2026-03-08', '01:30', 'America/Chicago').exists).toBe(true)
    expect(resolveLocalClockToUTC('2026-03-08', '02:30', 'America/Chicago').exists).toBe(
      false
    )
    expect(resolveLocalClockToUTC('2026-03-08', '03:00', 'America/Chicago').exists).toBe(true)
  })

  it('reports the skipped hour as nonexistent in a European zone', () => {
    expect(resolveLocalClockToUTC('2026-03-29', '01:30', 'Europe/Berlin').exists).toBe(true)
    expect(resolveLocalClockToUTC('2026-03-29', '02:30', 'Europe/Berlin').exists).toBe(false)
    expect(resolveLocalClockToUTC('2026-03-29', '03:30', 'Europe/Berlin').exists).toBe(true)
  })

  it('accepts a clock a fall-back makes happen twice, and picks one', () => {
    // Ambiguity is not a refusal: the clock happened. Which of the two instants
    // comes back varies by zone rather than following a rule, so both are
    // pinned. Chicago lands on the earlier occurrence (still on daylight time)
    // and Berlin on the later one (already on standard time).
    expect(resolveLocalClockToUTC('2026-11-01', '01:30', 'America/Chicago').exists).toBe(true)
    expect(combineDateTimeToUTC('2026-11-01', '01:30', 'America/Chicago')).toBe(
      '2026-11-01T06:30:00Z'
    )
    expect(resolveLocalClockToUTC('2026-10-25', '02:30', 'Europe/Berlin').exists).toBe(true)
    expect(combineDateTimeToUTC('2026-10-25', '02:30', 'Europe/Berlin')).toBe(
      '2026-10-25T01:30:00Z'
    )
  })

  it('leaves a normal night alone in a US zone and a European one', () => {
    expect(combineDateTimeToUTC('2026-07-15', '20:00', 'America/Chicago')).toBe(
      '2026-07-16T01:00:00Z'
    )
    expect(combineDateTimeToUTC('2026-06-15', '20:00', 'Europe/Berlin')).toBe(
      '2026-06-15T18:00:00Z'
    )
    expect(resolveLocalClockToUTC('2026-07-15', '20:00', 'America/Chicago').exists).toBe(true)
    expect(resolveLocalClockToUTC('2026-06-15', '20:00', 'Europe/Berlin').exists).toBe(true)
  })

  it('holds on a transition night in a zone whose step is 30 minutes', () => {
    expect(resolveLocalClockToUTC('2026-10-04', '02:15', 'Australia/Lord_Howe').exists).toBe(
      false
    )
    expect(resolveLocalClockToUTC('2026-10-04', '01:45', 'Australia/Lord_Howe').exists).toBe(
      true
    )
  })
})

describe('the form round trip across a DST transition', () => {
  // The show form writes an instant through resolveFormEventDate, which calls
  // resolveLocalClockToUTC, and reads it back with parseISOToDateAndTime in the
  // same zone. combineDateTimeToUTC below is that same resolver's instant half.
  // A wall clock that survives the round trip is one the editor sees as the
  // clock the submitter typed.

  it.each([
    ['2027-03-28', '01:30', 'Europe/Berlin'],
    ['2027-03-14', '20:00', 'America/Chicago'],
    ['2026-11-01', '00:30', 'America/Chicago'],
    ['2026-11-01', '02:30', 'America/Chicago'],
    ['2026-10-25', '03:30', 'Europe/Berlin'],
  ])('%s %s in %s reads back as the clock that was written', (date, time, zone) => {
    const stored = combineDateTimeToUTC(date, time, zone)
    expect(parseISOToDateAndTime(stored, zone)).toEqual({ date, time })
  })

  it('re-saving an ambiguous clock moves the instant to the occurrence the resolver picks', () => {
    // A fall-back overlap has two instants for one clock, so the round trip
    // through a wall clock cannot preserve which one a row holds. Reading the
    // EARLIER Chicago occurrence gives 01:30, and writing 01:30 back gives that
    // same earlier one; reading the LATER one gives 01:30 too, and writing it
    // back moves the row an hour. This is a property of the overlap, not of a
    // zone, and it is why an ambiguous clock is stored rather than refused: one
    // of the two instants is always right and both render the clock the
    // submitter sees.
    const earlier = '2026-11-01T06:30:00Z'
    const later = '2026-11-01T07:30:00Z'
    const zone = 'America/Chicago'

    expect(parseISOToDateAndTime(earlier, zone)).toEqual({
      date: '2026-11-01',
      time: '01:30',
    })
    expect(parseISOToDateAndTime(later, zone)).toEqual({
      date: '2026-11-01',
      time: '01:30',
    })
    expect(combineDateTimeToUTC('2026-11-01', '01:30', zone)).toBe(earlier)
  })
})

/**
 * The one-probe resolution this module replaced: read the zone's offset once, at
 * the wall clock interpreted as UTC, and subtract it.
 *
 * Written out here rather than described in a comment so the difference between
 * the two algorithms is something the suite runs. It is a test fixture; nothing
 * in `lib/` calls it.
 */
function singleProbeCombine(
  dateString: string,
  timeString: string,
  timezone: string
): string {
  const [year, month, day] = dateString.split('-').map(Number)
  const [hours, minutes] = timeString.split(':').map(Number)
  const wanted = Date.UTC(year, month - 1, day, hours, minutes, 0, 0)
  const parts = new Intl.DateTimeFormat('en-US', {
    timeZone: timezone,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  }).formatToParts(new Date(wanted))
  const p = (type: string) => Number(parts.find(x => x.type === type)?.value ?? 0)
  const hour = p('hour') === 24 ? 0 : p('hour')
  const offset =
    Date.UTC(p('year'), p('month') - 1, p('day'), hour, p('minute'), 0, 0) - wanted
  return new Date(wanted - offset).toISOString().replace(/\.\d{3}Z$/, 'Z')
}

describe('the one-probe resolution this module replaced', () => {
  it('collapses a stated doors and music pair onto one instant', () => {
    const doors = singleProbeCombine('2026-03-29', '00:30', 'Europe/Berlin')
    const music = singleProbeCombine('2026-03-29', '01:30', 'Europe/Berlin')
    expect(doors).toBe(music)
    expect(combineDateTimeToUTC('2026-03-29', '00:30', 'Europe/Berlin')).not.toBe(
      combineDateTimeToUTC('2026-03-29', '01:30', 'Europe/Berlin')
    )
  })

  it('disagrees with the corpus on rows that bracket a transition', () => {
    // The corpus is what the two-probe form is held to, so the rows the one-probe
    // form gets wrong are the size of the defect. Asserted as a floor rather than
    // an exact number so adding corpus rows does not fail it.
    const wrong = dstCorpus.cases.filter(
      c => singleProbeCombine(c.date, c.clock, c.zone) !== c.utc
    )
    expect(wrong.length).toBeGreaterThanOrEqual(10)
    expect(
      dstCorpus.cases.filter(
        c => combineDateTimeToUTC(c.date, c.clock, c.zone) !== c.utc
      )
    ).toHaveLength(0)
  })
})

describe('the corpus ambiguous flag', () => {
  // Go re-derives this column from the zone's own transitions. Asserting it here
  // too is what stops it being a Go-side self-check that TypeScript carries and
  // never reads.
  const readsAs = (instantMs: number, zone: string) =>
    parseISOToDateAndTime(new Date(instantMs).toISOString(), zone)

  it.each(
    dstCorpus.cases
      .filter(c => c.ambiguous)
      .map(c => [`${c.date} ${c.clock} ${c.zone}`, c] as const)
  )('%s has a second instant reading as the same clock', (_name, c) => {
    const chosen = Date.parse(c.utc)
    const twins = [-60, -30, 30, 60]
      .map(m => chosen + m * 60_000)
      .filter(t => {
        const r = readsAs(t, c.zone)
        return r.date === c.date && r.time === c.clock
      })
    expect(twins.length).toBeGreaterThan(0)
  })

  it.each(
    dstCorpus.cases
      .filter(c => !c.ambiguous && c.exists)
      .map(c => [`${c.date} ${c.clock} ${c.zone}`, c] as const)
  )('%s has exactly one instant reading as that clock', (_name, c) => {
    const chosen = Date.parse(c.utc)
    const twins = [-120, -60, -30, 30, 60, 120]
      .map(m => chosen + m * 60_000)
      .filter(t => {
        const r = readsAs(t, c.zone)
        return r.date === c.date && r.time === c.clock
      })
    expect(twins).toHaveLength(0)
  })
})
