import type { FestivalArtist } from './types'

export type ActKey = number | string | null

/**
 * What makes two lineup rows the same act: the artist, or, for a text-only act,
 * which has no artist, its name whatever its case.
 */
export function actKey(row: FestivalArtist): ActKey {
  return row.text_only ? row.artist_name.toLowerCase() : row.artist_id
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
