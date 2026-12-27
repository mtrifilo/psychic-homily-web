import { describe, expect, it } from 'vitest'
import type { LabelRosterPage, LabelShowsPage } from './types'
import { withoutPassedNextShows, withoutPassedUpcoming } from './withoutPassedLabelShows'

const NOW = Date.parse('2026-12-23T12:00:00Z')

const show = (id: number, event_date: string) => ({ id, event_date })

describe('withoutPassedUpcoming', () => {
  it('drops passed rows from both groups and from every show total', () => {
    const page = {
      near: { shows: [show(1, '2026-12-10T03:00:00Z'), show(2, '2027-01-02T03:00:00Z')], total: 4 },
      everywhere: { shows: [show(3, '2026-12-11T03:00:00Z'), show(4, '2026-12-23T03:00:00Z')], total: 20 },
      total_shows: 24,
      total_cities: 9,
      limit: 10,
      offset: 0,
    } as unknown as LabelShowsPage
    const current = withoutPassedUpcoming(page, NOW)
    expect(current.near).toMatchObject({ shows: [{ id: 2 }], total: 3 })
    expect(current.everywhere).toMatchObject({ shows: [{ id: 4 }], total: 19 })
    expect(current.total_shows).toBe(22)
  })
})

describe('withoutPassedNextShows', () => {
  const next = (event_date: string) => ({ event_date }) as never
  const roster = (day: string) =>
    ({
      artists: [
        { id: 1, name: 'A', next_show: next(day) },
        { id: 2, name: 'B' },
      ],
      count: 2,
      total: 2,
      player_artist: { id: 1, name: 'A', next_show: next(day) },
    }) as unknown as LabelRosterPage

  it('removes a passed next show from the row and the player pick, keeping both artists', () => {
    const current = withoutPassedNextShows(roster('2026-12-20'), NOW)
    expect(current.artists?.map(artist => artist.id)).toEqual([1, 2])
    expect(current.artists?.[0].next_show).toBeUndefined()
    expect(current.player_artist).toMatchObject({ id: 1 })
    expect(current.player_artist?.next_show).toBeUndefined()
  })

  it('keeps a show whose local day may not be over', () => {
    const current = withoutPassedNextShows(roster('2026-12-22'), NOW)
    expect(current.artists?.[0].next_show).toBeDefined()
    expect(current.player_artist?.next_show).toBeDefined()
  })
})
