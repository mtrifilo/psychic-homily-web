import { describe, it, expect } from 'vitest'
import { showsDayHeadings, showsStageHeadings } from './lineupCoverage'
import type { FestivalArtist } from './types'

let nextId = 1
function row(overrides: Partial<FestivalArtist> = {}): FestivalArtist {
  const id = nextId++
  return {
    id,
    artist_id: id,
    artist_slug: `act-${id}`,
    artist_name: `Act ${id}`,
    text_only: false,
    act_kind: null,
    billing_tier: 'not_stated',
    position: id,
    day_date: null,
    stage: null,
    set_time: null,
    venue_id: null,
    ...overrides,
  }
}
const rows = (count: number, overrides: Partial<FestivalArtist> = {}) =>
  Array.from({ length: count }, () => row(overrides))

const friday = { day_date: '2026-09-18' }
const saturday = { day_date: '2026-09-19' }

describe('showsDayHeadings', () => {
  it('shows days when exactly half the acts have one', () => {
    expect(
      showsDayHeadings([...rows(1, friday), ...rows(1, saturday), ...rows(2)])
    ).toBe(true)
  })

  it('does not just under half', () => {
    expect(
      showsDayHeadings([...rows(1, friday), ...rows(1, saturday), ...rows(3)])
    ).toBe(false)
  })

  it('counts an act on two days once', () => {
    // Four of six rows have a day, but only two of five acts do.
    const twice = { artist_id: 9001 }
    expect(
      showsDayHeadings([
        row({ ...twice, ...friday }),
        row({ ...twice, ...saturday }),
        row(friday),
        ...rows(3),
      ])
    ).toBe(false)
    expect(
      showsDayHeadings([
        row({ ...twice, ...friday }),
        row({ ...twice, ...saturday }),
        row(friday),
        ...rows(2),
      ])
    ).toBe(true)
  })

  it('needs two different days', () => {
    expect(showsDayHeadings(rows(4, friday))).toBe(false)
    expect(showsDayHeadings([])).toBe(false)
  })

  it('counts text-only acts like any act, one per name', () => {
    const textRow = (artist_name: string, day = {}) =>
      row({ artist_id: null, artist_slug: '', text_only: true, artist_name, ...day })
    const known = [row(friday), row(saturday)]
    expect(
      showsDayHeadings([...known, textRow('Jane Doe'), textRow('John Roe')])
    ).toBe(true)
    expect(
      showsDayHeadings([...known, ...rows(1), textRow('Jane Doe'), textRow('John Roe')])
    ).toBe(false)
    expect(
      showsDayHeadings([
        ...rows(2),
        textRow('Jane Doe', friday),
        textRow('jane doe', saturday),
      ])
    ).toBe(false)
  })
})

describe('showsStageHeadings', () => {
  const main = { stage: 'Main stage' }
  const second = { stage: 'Second stage' }

  it('shows stages at exactly half, and not just under', () => {
    expect(showsStageHeadings([row(main), row(second), ...rows(2)])).toBe(true)
    expect(showsStageHeadings([row(main), row(second), ...rows(3)])).toBe(false)
  })

  it('needs two different stages', () => {
    expect(showsStageHeadings(rows(4, main))).toBe(false)
    expect(
      showsStageHeadings([row(main), row({ stage: ' Main stage ' }), row({ stage: ' ' })])
    ).toBe(false)
  })

  it('treats a blank stage as not known', () => {
    expect(
      showsStageHeadings([row(main), row(second), ...rows(3, { stage: ' ' })])
    ).toBe(false)
  })
})
