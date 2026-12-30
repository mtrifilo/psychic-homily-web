import type { FestivalArtist } from './types'

export type ActKey = number | string | null

/**
 * What makes two lineup rows the same act: the artist, or, for a text-only act,
 * which has no artist, its name whatever its case.
 */
export function actKey(row: FestivalArtist): ActKey {
  return row.text_only ? row.artist_name.toLowerCase() : row.artist_id
}

/** How many different acts are on the lineup, text-only ones included. */
export function countActs(rows: readonly FestivalArtist[]): number {
  return new Set(rows.map(actKey)).size
}

/**
 * How many artists are known to have played: those with a day that was not
 * cancelled. Null when some artist's day is not known, because that day may be
 * a cancelled one, and when there is none: that the lineup holds nobody who
 * played does not say that nobody did. Text-only acts are left out, as
 * `artist_count` leaves them.
 */
export function countPlayedArtists(
  rows: readonly FestivalArtist[]
): number | null {
  const standing = rows.filter((row) => !row.text_only && !row.cancelled)
  const played = new Set(standing.filter((row) => row.day_date).map(actKey))
  const allKnown = standing.every((row) => played.has(actKey(row)))
  return allKnown && played.size > 0 ? played.size : null
}

/**
 * Whether at least half the acts in `rows` have the fact on any of their rows,
 * each act counted once. Below that, headings built on the fact would put most
 * of the lineup under "not known".
 */
function isKnownForHalf(
  rows: readonly FestivalArtist[],
  hasFact: (row: FestivalArtist) => boolean
): boolean {
  const acts = new Set(rows.map(actKey))
  const known = new Set(rows.filter(hasFact).map(actKey))
  return known.size > 0 && known.size * 2 >= acts.size
}

/** Whether a lineup reads under day headings: two or more days, known for half. */
export function showsDayHeadings(rows: readonly FestivalArtist[]): boolean {
  const days = new Set(rows.map((row) => row.day_date).filter(Boolean))
  return days.size > 1 && isKnownForHalf(rows, (row) => Boolean(row.day_date))
}

/**
 * Whether acts listed together read under stage headings: two or more stages,
 * known for half.
 */
export function showsStageHeadings(rows: readonly FestivalArtist[]): boolean {
  const stages = new Set(rows.map((row) => row.stage?.trim()).filter(Boolean))
  return stages.size > 1 && isKnownForHalf(rows, (row) => Boolean(row.stage?.trim()))
}
