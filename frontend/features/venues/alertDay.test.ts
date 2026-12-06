import { describe, it, expect } from 'vitest'
import {
  VENUE_ALERT_DAY_FRAGMENT_PREFIX,
  parseVenueAlertDay,
  venueAlertCaption,
} from './alertDay'

describe('parseVenueAlertDay', () => {
  it('reads the day an alert link carries', () => {
    expect(parseVenueAlertDay('#added-2026-11-19')).toBe('2026-11-19')
    expect(parseVenueAlertDay('#added-2028-02-29')).toBe('2028-02-29')
  })

  it('spells the prefix the backend appends', () => {
    expect(VENUE_ALERT_DAY_FRAGMENT_PREFIX).toBe('#added-')
  })

  it.each([
    '',
    '#',
    '#added-',
    '#added-2026-02-30',
    '#added-2027-02-29',
    '#added-2026-13-01',
    '#added-2026-00-10',
    '#added-2026-11-9',
    '#added-2026-11-19x',
    '#added-2026-11-19&x',
    '#added-Nov-19',
    '#ADDED-2026-11-19',
    '#2026-11-19',
    'added-2026-11-19',
    '#venue-past-shows',
    '#graph',
  ])('reads %j as no day', hash => {
    expect(parseVenueAlertDay(hash)).toBeNull()
  })
})

describe('venueAlertCaption', () => {
  it('counts several shows', () => {
    expect(venueAlertCaption(11, '2026-11-19')).toBe(
      '11 shows added Nov 19 are marked New.'
    )
  })

  it('counts one show', () => {
    expect(venueAlertCaption(1, '2026-11-19')).toBe(
      '1 show added Nov 19 is marked New.'
    )
  })

  it('names the day as written, on no clock but its own', () => {
    // The first and last days of a year are where a zone conversion would
    // move the date.
    expect(venueAlertCaption(2, '2026-01-01')).toBe(
      '2 shows added Jan 1 are marked New.'
    )
    expect(venueAlertCaption(2, '2026-12-31')).toBe(
      '2 shows added Dec 31 are marked New.'
    )
  })
})
