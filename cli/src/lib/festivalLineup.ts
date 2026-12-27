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
 * stored order is "unknown", among the acts of its day by set time when it is
 * "set_time" and the act has one, and after the current last act otherwise.
 */
export function lineupPosition(
  lineupOrder: string | undefined,
  explicitPosition: number | undefined,
  index: number,
): number | undefined {
  if (explicitPosition !== undefined) return explicitPosition;
  return lineupOrder === "source" || lineupOrder === "set_time" ? index : undefined;
}

/** One act of a festival lineup in the input JSON. */
export interface FestivalArtistInput {
  name: string;
  /**
   * A non-music act (a comedian, a speaker), listed as text: `name` is sent as
   * written, is never looked up, and gets no artist page.
   */
  text_only?: boolean;
  /** What the source calls a text-only act, in its own words. */
  act_kind?: string;
  billing_tier?: string;
  position?: number;
  day_date?: string;
  stage?: string;
  set_time?: string;
}

/**
 * One lineup row as the API lists it. An act that played several days has one
 * row per day, so `artist_id` can repeat; `id` identifies the row. A text-only
 * act has no `artist_id`.
 */
export interface LineupEntry {
  id: number;
  artist_id: number | null;
  artist_name: string;
  text_only?: boolean;
  day_date?: string | null;
}

/**
 * The request body that adds `input` to a lineup: under `artistId`, or by name
 * when it is a text-only act.
 */
export function lineupEntryBody(
  input: FestivalArtistInput,
  artistId: number | undefined,
  position: number | undefined,
): Record<string, unknown> {
  const body: Record<string, unknown> = {};
  if (input.text_only) {
    body.act_name = input.name;
    if (input.act_kind) body.act_kind = input.act_kind;
  } else {
    body.artist_id = artistId;
  }
  if (input.billing_tier) body.billing_tier = input.billing_tier;
  if (position !== undefined) body.position = position;
  if (input.day_date) body.day_date = input.day_date;
  if (input.stage) body.stage = input.stage;
  if (input.set_time) body.set_time = input.set_time;
  return body;
}

/** "text only" or "text only, comedy", for messages about a text-only act. */
export function textOnlyLabel(input: FestivalArtistInput): string {
  return input.act_kind ? `text only, ${input.act_kind}` : "text only";
}

/** " (ID: 7)" for a linked row, " (text only)" for one with no artist. */
export function lineupEntryRef(entry: LineupEntry): string {
  return entry.artist_id === null ? " (text only)" : ` (ID: ${entry.artist_id})`;
}

/** The most characters the API takes for a text-only act's name or kind. */
const TEXT_ACT_MAX_LENGTH = 255;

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
 * What is wrong with the names, text-only marks or days in an input lineup, or
 * null. Checked before any request, because the API refuses such an entry only
 * after the entries before it (and, on a replace, the removal of the old
 * lineup) have gone through.
 */
export function lineupInputProblem(
  artists: ReadonlyArray<Pick<FestivalArtistInput, "name" | "text_only" | "act_kind" | "day_date">>,
): string | null {
  const dated = new Map<string, boolean>();
  for (const artist of artists) {
    // The input is unchecked JSON, whatever its type says.
    if (typeof artist?.name !== "string" || !artist.name.trim()) {
      return "every entry in artists needs a name";
    }
    // A mark that is not a real boolean would silently pick artist or text.
    if (artist.text_only !== undefined && typeof artist.text_only !== "boolean") {
      return `artist "${artist.name}" has invalid text_only ${JSON.stringify(artist.text_only)}. Must be true or false`;
    }
    if (artist.act_kind !== undefined && typeof artist.act_kind !== "string") {
      return `artist "${artist.name}" has an act_kind that is not text`;
    }
    if (artist.act_kind && !artist.text_only) {
      return `artist "${artist.name}" has an act_kind but not "text_only": true. Only a text-only act has a kind`;
    }
    if (artist.text_only) {
      for (const text of [artist.name, artist.act_kind ?? ""]) {
        if ([...text].length > TEXT_ACT_MAX_LENGTH) {
          return `text-only act "${artist.name.slice(0, 60)}" has a name or act_kind over ${TEXT_ACT_MAX_LENGTH} characters`;
        }
      }
    }
    if (artist.day_date && !isCalendarDate(artist.day_date)) {
      return `artist "${artist.name}" has invalid day_date "${artist.day_date}". Must be a date as YYYY-MM-DD`;
    }
    const key = `${artist.text_only ? "text" : "artist"}:${artist.name.trim().toLowerCase()}`;
    const hasDay = Boolean(artist.day_date);
    if (dated.has(key) && dated.get(key) !== hasDay) {
      return `artist "${artist.name}" is listed both with and without a day_date`;
    }
    dated.set(key, hasDay);
  }
  return null;
}
