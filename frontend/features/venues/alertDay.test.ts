import { describe, it, expect } from 'vitest'
import {
  VENUE_ALERT_DAY_FRAGMENT_PREFIX,
  keepVisitAlertDay,
  parseVenueAlertDay,
  venueAlertCaption,
  visitAlertDay,
} from './alertDay'

describe('parseVenueAlertDay', () => {
  it('reads the day an alert link carries', () => {
    expect(parseVenueAlertDay('#added-2026-11-19')).toBe('2026-11-19')
    expect(parseVenueAlertDay('#added-2028-02-29')).toBe('2028-02-29')
  })

  // The backend's link builder is pinned by TestVenueAlertDayURL and the inbox
  // and email tests in backend/internal/services/notification; this reads the
  // address they assert, so a rename on one side alone fails here or there.
  it('reads the address the backend builds for an alert link', () => {
    const link = 'http://localhost:3000/venues/Valley Bar#added-2026-11-19'
    expect(parseVenueAlertDay(new URL(link).hash)).toBe('2026-11-19')
    expect(VENUE_ALERT_DAY_FRAGMENT_PREFIX).toBe('added-')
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

describe('visitAlertDay', () => {
  // Venue ids unique to this block: the kept days live for the module.
  const VENUE = 901

  it('names the fragment day, and keeps it only at the past archive anchor', () => {
    expect(visitAlertDay(VENUE, '#venue-past-shows')).toBeNull()

    keepVisitAlertDay(VENUE, '#added-2026-11-19')
    expect(visitAlertDay(VENUE, '#added-2026-11-20')).toBe('2026-11-20')
    expect(visitAlertDay(VENUE, '#venue-past-shows')).toBe('2026-11-19')
    expect(visitAlertDay(VENUE, '')).toBeNull()
    expect(visitAlertDay(VENUE, '#graph')).toBeNull()
    expect(visitAlertDay(VENUE + 1, '#venue-past-shows')).toBeNull()

    keepVisitAlertDay(VENUE, '#venue-past-shows')
    expect(visitAlertDay(VENUE, '#venue-past-shows')).toBe('2026-11-19')

    keepVisitAlertDay(VENUE, '')
    expect(visitAlertDay(VENUE, '#venue-past-shows')).toBeNull()
  })
})
