import { PASSED_SHOW_GRACE_MS, withoutPassedShows } from '@/lib/ssr/withoutPassedShows'
import type { LabelRosterPage, LabelShowsPage } from './types'

type ShowGroup = LabelShowsPage['near']

/**
 * The label page's cached Upcoming body without the shows that have provably
 * passed since it was read, by the rule of `withoutPassedShows`. The label-wide
 * total loses the same rows. `total_cities` stays as read: the body does not
 * say whether a dropped show was its city's last.
 */
export function withoutPassedUpcoming(page: LabelShowsPage, now: number = Date.now()): LabelShowsPage {
  const current = (group: ShowGroup): ShowGroup =>
    withoutPassedShows({ ...group, shows: group.shows ?? [] }, now)
  const near = current(page.near)
  const everywhere = current(page.everywhere)
  const dropped =
    page.near.total - near.total + (page.everywhere.total - everywhere.total)
  return { ...page, near, everywhere, total_shows: Math.max(0, page.total_shows - dropped) }
}

/**
 * The cached roster body with any next show that has provably passed removed,
 * from its rows and from the player pick. `event_date` here is the venue's own
 * calendar day, read as UTC midnight: that day ends at most 35 hours later in
 * any US zone, inside the same grace. The rows keep the order they were read in.
 */
export function withoutPassedNextShows(page: LabelRosterPage, now: number = Date.now()): LabelRosterPage {
  const cutoff = now - PASSED_SHOW_GRACE_MS
  const current = <T extends { next_show?: { event_date: string } }>(artist: T): T =>
    artist.next_show && Date.parse(artist.next_show.event_date) < cutoff
      ? { ...artist, next_show: undefined }
      : artist
  return {
    ...page,
    artists: (page.artists ?? []).map(current),
    ...(page.player_artist && { player_artist: current(page.player_artist) }),
  }
}
