/**
 * The billing levels the API accepts on `festival_artists.billing_tier`.
 *
 * A client-side mirror of the backend's `catalog.BillingTiers` (headliner
 * first). The backend is the enforcement point and answers anything else with
 * 422; validating here names the vocabulary before a request goes out.
 *
 * `headliner` is stated only by the official poster's top line, the separate
 * top line on the festival's own lineup page, or the festival or press saying
 * "headlined by" / "headlining". `dj` and `host` only when the source names
 * the act as one. Every other act is `not_stated`, which is also what an
 * absent key means: the API defaults to it.
 */
export const BILLING_TIER_VOCABULARY = ["headliner", "not_stated", "dj", "host"] as const;

/** Whether `value` is exactly one of the accepted billing levels. */
export function isValidBillingTier(value: string): boolean {
  return (BILLING_TIER_VOCABULARY as readonly string[]).includes(value);
}

/**
 * What a festival's lineup positions mean, mirroring the backend's
 * `festivals.lineup_order`: `source` when the artists are listed in the order
 * of the poster or the festival's own lineup page, `set_time` when they are
 * listed by published set time, earliest to latest within each day, `unknown`
 * when no order is known (the lineup then reads A to Z). The API defaults to
 * `unknown`.
 */
export const LINEUP_ORDER_VOCABULARY = ["source", "set_time", "unknown"] as const;

/** Whether `value` is exactly one of the accepted lineup orders. */
export function isValidLineupOrder(value: string): boolean {
  return (LINEUP_ORDER_VOCABULARY as readonly string[]).includes(value);
}

/**
 * The position to send for the act at `index` in the input's artists array.
 *
 * With `lineup_order` "source" or "set_time" the array IS that order, so an act
 * with no explicit position takes its index. Otherwise only an explicit
 * position is sent; without one the API puts the act at 0 when the festival's
 * stored order is "unknown", and after the current last act otherwise.
 */
export function lineupPosition(
  lineupOrder: string | undefined,
  explicitPosition: number | undefined,
  index: number,
): number | undefined {
  if (explicitPosition !== undefined) return explicitPosition;
  return lineupOrder === "source" || lineupOrder === "set_time" ? index : undefined;
}

/**
 * One lineup row as the API lists it. An act that played several days has one
 * row per day, so `artist_id` can repeat; `id` identifies the row.
 */
export interface LineupEntry {
  id: number;
  artist_id: number;
  artist_name: string;
  day_date?: string | null;
}

/** The API path that updates or removes one lineup row. */
export function lineupEntryPath(festivalId: number, entryId: number): string {
  return `/festivals/${festivalId}/lineup/${entryId}`;
}

/** " on 2019-06-14" for messages about a lineup row, or "" with no known day. */
export function onDay(dayDate: string | null | undefined): string {
  return dayDate ? ` on ${dayDate}` : "";
}

/** Whether `value` is a real calendar date written YYYY-MM-DD. */
export function isCalendarDate(value: string): boolean {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(value)) return false;
  const parsed = new Date(`${value}T00:00:00Z`);
  return !Number.isNaN(parsed.getTime()) && parsed.toISOString().slice(0, 10) === value;
}

/**
 * What is wrong with the days in an input lineup, or null. Checked before any
 * request, because the API refuses such an entry only after the entries before
 * it (and, on a replace, the removal of the old lineup) have gone through.
 */
export function lineupDayProblem(
  artists: ReadonlyArray<{ name: string; day_date?: string }>,
): string | null {
  const dated = new Map<string, boolean>();
  for (const artist of artists) {
    // The input is unchecked JSON, whatever its type says.
    if (typeof artist?.name !== "string" || !artist.name.trim()) {
      return "every entry in artists needs a name";
    }
    if (artist.day_date && !isCalendarDate(artist.day_date)) {
      return `artist "${artist.name}" has invalid day_date "${artist.day_date}". Must be a date as YYYY-MM-DD`;
    }
    const key = artist.name.trim().toLowerCase();
    const hasDay = Boolean(artist.day_date);
    if (dated.has(key) && dated.get(key) !== hasDay) {
      return `artist "${artist.name}" is listed both with and without a day_date`;
    }
    dated.set(key, hasDay);
  }
  return null;
}
