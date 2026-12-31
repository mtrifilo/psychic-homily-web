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

  const body = (everywhere: ReturnType<typeof artist>[], totals: { artists: number; shows: number }) =>
    ({
      near: { artists: [], total_artists: 0, total_shows: 0 },
      everywhere,
      total_artists: totals.artists,
      total_shows: totals.shows,
      total_cities: 9,
    }) as unknown as LabelTouring

  it('drops artists whose show has passed, and counts a shared passed show once', () => {
    const current = withoutPassedUpcoming(
      body(
        [
          artist(1, 70, '2026-12-10', 3),
          // On the same passed show, with nothing else.
          artist(2, 70, '2026-12-10'),
          // Its local day may not be over.
          artist(3, 72, '2026-12-22'),
        ],
        { artists: 20, shows: 24 }
      ),
      NOW
    )
    expect(current?.everywhere.map(row => row.id)).toEqual([3])
    expect(current).toMatchObject({ total_shows: 23, total_artists: 19, total_cities: 9 })
  })

  it('is null when shows remain but no row does', () => {
    expect(withoutPassedUpcoming(body([artist(1, 70, '2026-12-10', 2)], { artists: 1, shows: 3 }), NOW)).toBeNull()
  })

  it('is an empty body when nothing remains, or nothing was booked', () => {
    const passed = withoutPassedUpcoming(body([artist(1, 70, '2026-12-10')], { artists: 1, shows: 1 }), NOW)
    expect(passed).toMatchObject({ everywhere: [], total_shows: 0, total_artists: 0 })
    expect(withoutPassedUpcoming(body([], { artists: 0, shows: 0 }), NOW)).toMatchObject({ total_shows: 0 })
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
