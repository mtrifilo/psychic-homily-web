import { PASSED_SHOW_GRACE_MS } from '@/lib/ssr/withoutPassedShows'
import type { LabelRosterPage, LabelTouring, LabelTouringArtist } from './types'

/**
 * Whether a show's day is provably over in every zone. The date is the venue's
 * own calendar day, read as UTC midnight: that day ends at most 35 hours later
 * in any US zone, inside the grace.
 */
function hasPassed(eventDate: string, now: number): boolean {
  return Date.parse(eventDate) < now - PASSED_SHOW_GRACE_MS
}

/**
 * The cached Upcoming body without the rows whose show has provably passed since
 * it was read. A dropped artist may have later shows, which the body does not
 * hold; the browser's own read brings them back. The show total loses each
 * passed show once, and `total_cities` stays as read: the body does not say
 * whether a dropped show was its city's last.
 */
export function withoutPassedUpcoming(page: LabelTouring, now: number = Date.now()): LabelTouring {
  const passed = new Set<number>()
  let droppedArtists = 0
  const current = (artists: LabelTouringArtist[]) =>
    artists.filter(artist => {
      if (!hasPassed(artist.show.event_date, now)) return true
      passed.add(artist.show.id)
      if (artist.other_show_count === 0) droppedArtists += 1
      return false
    })
  return {
    ...page,
    near: { ...page.near, artists: current(page.near.artists) },
    everywhere: current(page.everywhere),
    total_shows: Math.max(0, page.total_shows - passed.size),
    total_artists: Math.max(0, page.total_artists - droppedArtists),
  }
}

/**
 * The cached roster body with any next show that has provably passed removed,
 * from its rows and from the player pick. The rows keep the order they were read
 * in.
 */
export function withoutPassedNextShows(page: LabelRosterPage, now: number = Date.now()): LabelRosterPage {
  const current = <T extends { next_show?: { event_date: string } }>(artist: T): T =>
    artist.next_show && hasPassed(artist.next_show.event_date, now)
      ? { ...artist, next_show: undefined }
      : artist
  return {
    ...page,
    artists: (page.artists ?? []).map(current),
    ...(page.player_artist && { player_artist: current(page.player_artist) }),
  }
}
