import { describe, expect, it } from 'vitest'
import type { LabelRosterPage, LabelTouring } from './types'
import { withoutPassedNextShows, withoutPassedUpcoming } from './withoutPassedLabelShows'

const NOW = Date.parse('2026-12-23T12:00:00Z')

describe('withoutPassedUpcoming', () => {
  const artist = (id: number, showId: number, event_date: string, other_show_count = 0) => ({
    id,
    show: { id: showId, event_date },
    other_show_count,
  })

  it('drops artists whose show has passed, and counts a shared passed show once', () => {
    const page = {
      near: { artists: [artist(1, 70, '2026-12-10', 3), artist(2, 71, '2027-01-02')], total_artists: 2, total_shows: 5 },
      // Artist 3 is on the same passed show as artist 1 and has nothing else.
      everywhere: [artist(3, 70, '2026-12-10'), artist(4, 72, '2026-12-22')],
      total_artists: 20,
      total_shows: 24,
      total_cities: 9,
    } as unknown as LabelTouring
    const current = withoutPassedUpcoming(page, NOW)
    expect(current.near.artists.map(row => row.id)).toEqual([2])
    // Its local day may not be over.
    expect(current.everywhere.map(row => row.id)).toEqual([4])
    expect(current).toMatchObject({ total_shows: 23, total_artists: 19, total_cities: 9 })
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
