import { PASSED_SHOW_GRACE_MS } from '@/lib/ssr/withoutPassedShows'
import type { LabelRosterPage, LabelTouring } from './types'

/**
 * Whether a show's day is provably over in every zone. The date is the venue's
 * own calendar day, read as UTC midnight: that day ends at most 35 hours later
 * in any US zone, inside the grace.
 */
function hasPassed(eventDate: string, now: number): boolean {
  return Date.parse(eventDate) < now - PASSED_SHOW_GRACE_MS
}

/**
 * The cached no-city Upcoming body without the rows whose show has provably
 * passed since it was read, or null when none of its rows is current though
 * shows remain: a dropped artist's later shows are not in the body, so there
 * would be a count over an empty table, and the browser's own read fills the
 * section instead.
 *
 * The show total loses each passed show once, and `total_cities` stays as read:
 * the body does not say whether a dropped show was its city's last. Near is
 * empty in this body and passes through.
 */
export function withoutPassedUpcoming(page: LabelTouring, now: number = Date.now()): LabelTouring | null {
  const everywhere = page.everywhere.filter(artist => !hasPassed(artist.show.event_date, now))
  const dropped = page.everywhere.filter(artist => hasPassed(artist.show.event_date, now))
  const passedShows = new Set(dropped.map(artist => artist.show.id)).size
  const total_shows = Math.max(0, page.total_shows - passedShows)
  if (everywhere.length === 0 && total_shows > 0) return null
  return {
    ...page,
    everywhere,
    total_shows,
    total_artists: Math.max(0, page.total_artists - dropped.filter(artist => artist.other_show_count === 0).length),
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
