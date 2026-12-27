import { describe, it, expect } from 'vitest'
import { cancelledDaysNotice, cancelledEditionNotice, hasFestivalEnded } from './cancellations'

const fourDays = { start_date: '2025-06-12', end_date: '2025-06-15' }
const day = (day_date: string, source_url = 'https://example.com/a') => ({
  day_date,
  source_url,
})

describe('cancelledDaysNotice', () => {
  it('counts the days and names them by weekday', () => {
    expect(
      cancelledDaysNotice(
        fourDays,
        [day('2025-06-13'), day('2025-06-14'), day('2025-06-15')],
        true
      )
    ).toEqual({
      title: 'Three of the four days were cancelled',
      body: 'Friday, Saturday and Sunday did not take place. The acts announced for those days are kept below and marked.',
      sourceUrl: 'https://example.com/a',
    })
  })

  it('speaks of one day in the singular', () => {
    const notice = cancelledDaysNotice(fourDays, [day('2025-06-13')], true)
    expect(notice.title).toBe('One of the four days was cancelled')
    expect(notice.body).toBe(
      'Friday did not take place. The acts announced for that day are kept below and marked.'
    )
  })

  it('claims no acts for days that have none', () => {
    expect(cancelledDaysNotice(fourDays, [day('2025-06-13')], false).body).toBe(
      'Friday did not take place.'
    )
  })

  it('leaves the source to each day when they differ', () => {
    expect(
      cancelledDaysNotice(
        fourDays,
        [day('2025-06-13'), day('2025-06-14', 'https://example.com/b')],
        true
      ).sourceUrl
    ).toBeNull()
  })

  it.each([
    ['the span is longer than a week', '2025-06-22', '2025-06-14'],
    ['a day is outside the dates', '2025-06-13', '2025-06-14'],
  ])('states no total and uses dates when %s', (_, end_date, cancelled) => {
    const notice = cancelledDaysNotice(
      { ...fourDays, end_date },
      [day('2025-06-12'), day(cancelled)],
      false
    )
    expect(notice.title).toBe('Two days were cancelled')
    expect(notice.body).toBe('June 12 and June 14 did not take place.')
  })
})

describe('cancelledEditionNotice', () => {
  it.each([
    [0, null],
    [1, 'One act had been announced before it was called off. It is kept below as announced.'],
    [9, 'Nine acts had been announced before it was called off. They are kept below as announced.'],
    [42, '42 acts had been announced before it was called off. They are kept below as announced.'],
  ])('with %i acts announced', (count, body) => {
    expect(cancelledEditionNotice(null, count, true).body).toBe(body)
  })
})

describe('hasFestivalEnded', () => {
  // The last day ends at midnight where the festival is, not in UTC.
  it.each([
    ['IL', '2026-09-21T04:59:00Z', false],
    ['IL', '2026-09-21T05:00:00Z', true],
    ['AZ', '2026-09-21T05:00:00Z', false],
    [null, '2026-09-21T06:59:00Z', false],
    [null, '2026-09-21T07:00:00Z', true],
  ])('in %s at %s: %s', (state, now, ended) => {
    expect(hasFestivalEnded({ end_date: '2026-09-20', state }, new Date(now))).toBe(ended)
  })
})
