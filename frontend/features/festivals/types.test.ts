import { describe, it, expect } from 'vitest'
import {
  FESTIVAL_STATUSES,
  FESTIVAL_STATUS_LABELS,
  BILLING_TIERS,
  BILLING_TIER_ORDER,
  BILLING_TIER_LABELS,
  getFestivalStatusVariant,
  getFestivalStatusLabel,
  getBillingTierLabel,
  formatFestivalLocation,
  getLineupOrderLine,
  formatFestivalDateRange,
  formatFestivalDates,
  formatFestivalDaySpan,
  isOutsideFestivalDates,
} from './types'

describe('status constants', () => {
  it('keeps a label for every status in the filter list', () => {
    for (const status of FESTIVAL_STATUSES) {
      expect(FESTIVAL_STATUS_LABELS[status]).toBeTruthy()
    }
  })
})

describe('getFestivalStatusVariant', () => {
  it('maps known statuses to badge variants', () => {
    expect(getFestivalStatusVariant('confirmed')).toBe('default')
    expect(getFestivalStatusVariant('announced')).toBe('secondary')
    expect(getFestivalStatusVariant('cancelled')).toBe('destructive')
    expect(getFestivalStatusVariant('completed')).toBe('outline')
  })

  it('falls back to secondary for unknown statuses', () => {
    expect(getFestivalStatusVariant('something-else')).toBe('secondary')
  })
})

describe('getFestivalStatusLabel', () => {
  it('returns the curated label for known statuses', () => {
    expect(getFestivalStatusLabel('announced')).toBe('Announced')
    expect(getFestivalStatusLabel('completed')).toBe('Completed')
  })

  it('capitalizes the first letter for unknown statuses', () => {
    expect(getFestivalStatusLabel('postponed')).toBe('Postponed')
  })
})

describe('billing tier constants', () => {
  it('keeps a label for every billing tier', () => {
    for (const tier of BILLING_TIERS) {
      expect(BILLING_TIER_LABELS[tier]).toBeTruthy()
    }
  })

  it('aliases BILLING_TIER_ORDER to BILLING_TIERS', () => {
    expect(BILLING_TIER_ORDER).toBe(BILLING_TIERS)
  })

  it('offers only the levels a source can state', () => {
    expect(BILLING_TIERS).toEqual(['headliner', 'not_stated', 'dj', 'host'])
  })
})

describe('getBillingTierLabel', () => {
  it('returns the curated label for known tiers', () => {
    expect(getBillingTierLabel('headliner')).toBe('Headliner')
    expect(getBillingTierLabel('not_stated')).toBe('Not stated')
    expect(getBillingTierLabel('dj')).toBe('DJ')
    expect(getBillingTierLabel('host')).toBe('Host')
  })

  it('reads any value outside the vocabulary as not stated', () => {
    // An old guessed level or a value the API cannot rank must never be shown
    // as a level.
    for (const stored of ['mid_card', 'sub_headliner', 'special_guest', 'unknown', '']) {
      expect(getBillingTierLabel(stored)).toBe('Not stated')
    }
  })
})

describe('getLineupOrderLine', () => {
  it('names the order each stored value stands for', () => {
    expect(getLineupOrderLine('source', false)).toBe('Listed in poster order.')
    expect(getLineupOrderLine('set_time', false)).toBe('Listed by set time.')
    expect(getLineupOrderLine('unknown', false)).toBe(
      'Listed A to Z. The poster order is not known.'
    )
  })

  it('sets headliners apart only from an A to Z list', () => {
    expect(getLineupOrderLine('unknown', true)).toBe(
      'Headliners as stated; everyone else A to Z, because the poster order is not known.'
    )
    expect(getLineupOrderLine('source', true)).toBe('Listed in poster order.')
    expect(getLineupOrderLine('set_time', true)).toBe('Listed by set time.')
  })

  it.each(['some_new_order', '', null, undefined])(
    'says nothing for %s, which it cannot name',
    (value) => {
      expect(getLineupOrderLine(value, true)).toBeNull()
    }
  )
})

describe('formatFestivalLocation', () => {
  it('returns null when nothing is set', () => {
    expect(
      formatFestivalLocation({ location_name: null, city: null, state: null })
    ).toBeNull()
  })

  it('combines city and state', () => {
    expect(
      formatFestivalLocation({ city: 'Phoenix', state: 'AZ' })
    ).toBe('Phoenix, AZ')
  })

  it('uses city alone when state is missing', () => {
    expect(formatFestivalLocation({ city: 'Phoenix', state: null })).toBe(
      'Phoenix'
    )
  })

  it('uses state alone when city is missing', () => {
    expect(formatFestivalLocation({ city: null, state: 'AZ' })).toBe('AZ')
  })

  it('prepends a venue/location name with an em-dash separator', () => {
    expect(
      formatFestivalLocation({
        location_name: 'Hance Park',
        city: 'Phoenix',
        state: 'AZ',
      })
    ).toBe('Hance Park · Phoenix, AZ')
  })
})

describe('formatFestivalDaySpan', () => {
  it.each([
    ['2026-11-07', '2026-11-07', 'Nov 7'],
    ['2026-11-07', '2026-11-08', 'Nov 7-8'],
    ['2026-10-31', '2026-11-02', 'Oct 31 - Nov 2'],
  ])('writes %s to %s as %s', (start, end, span) => {
    expect(formatFestivalDaySpan(start, end)).toBe(span)
  })
})

describe('isOutsideFestivalDates', () => {
  const festival = { start_date: '2026-11-07', end_date: '2026-11-08' }
  it.each([
    ['2026-11-06', true],
    ['2026-11-07', false],
    ['2026-11-08', false],
    ['2026-11-09', true],
    ['2025-11-07', true],
  ])('%s: %s', (day, outside) => {
    expect(isOutsideFestivalDates(day, festival)).toBe(outside)
  })
})

describe('formatFestivalDateRange', () => {
  it('renders a single date when start equals end', () => {
    expect(formatFestivalDateRange('2025-05-09', '2025-05-09')).toBe(
      'May 9, 2025'
    )
  })

  it('collapses the month when start and end share one', () => {
    expect(formatFestivalDateRange('2025-05-09', '2025-05-11')).toBe(
      'May 9–11, 2025'
    )
  })

  it('spells out both months when they differ', () => {
    expect(formatFestivalDateRange('2025-05-30', '2025-06-01')).toBe(
      'May 30 – Jun 1, 2025'
    )
  })

  it('is aliased by formatFestivalDates', () => {
    expect(formatFestivalDates).toBe(formatFestivalDateRange)
  })
})

