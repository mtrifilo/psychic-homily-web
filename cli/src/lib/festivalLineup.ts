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
   * A non-music act (a comedian, a speaker), a superjam, a talk or a film, listed as text: `name` is sent as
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
  /** The page that says this act was cancelled; the act stays listed, marked. */
  cancelled_source_url?: string;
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
  /** The act's own mark; null when only its day or the edition was cancelled. */
  cancelled_source_url?: string | null;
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
  if (input.cancelled_source_url) body.cancelled_source_url = input.cancelled_source_url.trim();
  return body;
}

/** "text only" or "text only, comedy", for messages about a text-only act. */
export function textOnlyLabel(input: { act_kind?: string }): string {
  return input.act_kind ? `text only, ${input.act_kind}` : "text only";
}

/** " (ID: 7)" for a linked row, " (text only)" for one with no artist. */
export function lineupEntryRef(entry: LineupEntry): string {
  return entry.artist_id === null ? " (text only)" : ` (ID: ${entry.artist_id})`;
}

/** Whether a lineup row is for the act: `artistId`, or the text-only act `name` when it is undefined. */
export function isRowOfAct(entry: LineupEntry, artistId: number | undefined, name: string): boolean {
  if (artistId !== undefined) return entry.artist_id === artistId;
  return entry.artist_id === null && entry.artist_name.toLowerCase() === name.trim().toLowerCase();
}

/** The most characters the API takes for a text-only act's name or kind, and for a show's kind of night. */
export const TEXT_ACT_MAX_LENGTH = 255;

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

/** Whether a day is before or after a festival's dates. All are YYYY-MM-DD, whose text order is date order. */
export function isOutsideDates(day: string, startDate: string, endDate: string): boolean {
  return day < startDate || day > endDate;
}

/**
 * The warning that names the acts whose day is outside the festival's dates, or
 * null. Such a day is allowed: it may be a pre-party. Null too when either date
 * is not known.
 */
export function outsideDatesWarning(
  festival: { name: string; start_date?: string; end_date?: string },
  artists: ReadonlyArray<Pick<FestivalArtistInput, "name" | "day_date">>,
): string | null {
  const { name, start_date: start, end_date: end } = festival;
  if (!start || !end || !isCalendarDate(start) || !isCalendarDate(end)) return null;
  const outside = artists.filter((a) => a.day_date && isOutsideDates(a.day_date, start, end));
  if (outside.length === 0) return null;
  return (
    `Outside the dates of "${name}" (${start} to ${end}), check for a typo (allowed): ` +
    outside.map((a) => `"${a.name}"${onDay(a.day_date)}`).join(", ")
  );
}

/** The most characters the API takes for a source URL. */
const SOURCE_MAX_LENGTH = 2048;

/**
 * What keeps `value` from being a cancellation's source, or null. Refuses at
 * least what the API's ValidateHTTPURL (backend/internal/utils/url.go) does,
 * which reads URLs more strictly than `URL`: a source refused only by the API
 * fails after a replace has removed the stored lineup.
 */
export function cancellationSourceProblem(value: unknown): string | null {
  if (typeof value !== "string" || !value.trim()) {
    return "a cancellation needs the URL of the page that says so";
  }
  const source = value.trim();
  if (source.length > SOURCE_MAX_LENGTH) {
    return `a cancellation source can have ${SOURCE_MAX_LENGTH} characters at most`;
  }
  const beforeFragment = source.split("#", 1)[0];
  const path = beforeFragment.split("?", 1)[0];
  const fragment = source.slice(beforeFragment.length);
  if (
    // As written, because URL would also read "https:example.com". A name and a
    // port at most: no user or password, which can dress up another site.
    !/^https?:\/\/[\p{L}\p{M}\p{N}._-]+(:\d+)?([/?#]|$)/iu.test(source) ||
    /[\s\\\u0000-\u001f\u007f-\u009f]/.test(source) ||
    /%(?![0-9a-f]{2})/i.test(path + fragment) ||
    !URL.canParse(source)
  ) {
    return `a cancellation source must be a full http or https URL, got ${JSON.stringify(source)}`;
  }
  return null;
}

/** What is wrong with the text-only marks of an act, on a festival or a show, or null. The act is unchecked JSON. */
export function textMarkProblem(act: { name?: unknown; text_only?: unknown; act_kind?: unknown }): string | null {
  // A mark that is not a real boolean would silently pick artist or text.
  if (act.text_only !== undefined && typeof act.text_only !== "boolean") {
    return `invalid text_only ${JSON.stringify(act.text_only)}. Must be true or false`;
  }
  if (act.act_kind !== undefined && typeof act.act_kind !== "string") return "act_kind must be text";
  if (!act.text_only) return act.act_kind ? 'act_kind needs "text_only": true. Only a text-only name has a kind' : null;
  for (const text of [act.name, act.act_kind]) {
    if ([...String(text ?? "")].length > TEXT_ACT_MAX_LENGTH) return `the name or act_kind of a text-only act is over ${TEXT_ACT_MAX_LENGTH} characters`;
  }
  return null;
}

/**
 * What is wrong with the names, text-only marks, days or cancelled marks in an
 * input lineup, or null. Checked before any request, because the API refuses such an entry only
 * after the entries before it (and, on a replace, the removal of the old
 * lineup) have gone through.
 */
export function lineupInputProblem(
  artists: ReadonlyArray<Pick<FestivalArtistInput, "name" | "text_only" | "act_kind" | "day_date" | "cancelled_source_url">>,
): string | null {
  const dated = new Map<string, boolean>();
  for (const artist of artists) {
    // The input is unchecked JSON, whatever its type says.
    if (typeof artist?.name !== "string" || !artist.name.trim()) {
      return "every entry in artists needs a name";
    }
    const marks = textMarkProblem(artist);
    if (marks) return `artist "${artist.name.slice(0, 60)}": ${marks}`;
    if (artist.day_date && !isCalendarDate(artist.day_date)) {
      return `artist "${artist.name}" has invalid day_date "${artist.day_date}". Must be a date as YYYY-MM-DD`;
    }
    if (artist.cancelled_source_url !== undefined && artist.cancelled_source_url !== null) {
      const problem = cancellationSourceProblem(artist.cancelled_source_url);
      if (problem) return `artist "${artist.name}": ${problem}, as cancelled_source_url`;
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
