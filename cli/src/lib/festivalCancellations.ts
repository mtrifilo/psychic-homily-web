import {
  cancellationSourceProblem,
  isCalendarDate,
  isOutsideDates,
  isRowOfAct,
  onDay,
  type FestivalArtistInput,
  type LineupEntry,
} from "./festivalLineup";
import { isPlaceholderArtistName } from "./placeholderArtists";

/**
 * What a festival's cancellation marks may be in the input, and where stored
 * ones go when a lineup is replaced. An act, a day and the whole edition are
 * marked apart, and each mark is the URL of the page that says so. Input only
 * adds marks: a stored one keeps its source, and leaving it out never removes
 * it. `ph festival cancel` and `uncancel` change stored marks. Two other writes
 * remove one, and print it: `ph festival unlink-artist` with the act's row, and
 * a replace whose input says which days of the act an undated mark is about.
 */

/** One cancelled day of a festival. */
export interface CancelledDay {
  day_date: string;
  source_url: string;
}

/** The marks a festival in the input JSON may carry. */
export interface CancellationInput {
  start_date: string;
  end_date: string;
  status?: string;
  cancelled_source_url?: string;
  cancelled_days?: CancelledDay[];
  artists?: Pick<FestivalArtistInput, "name" | "cancelled_source_url">[];
}

/**
 * What is wrong with `cancelled` as the cancelled days of a festival with these
 * dates, or null. The API refuses a day outside them, and refuses to cancel
 * every day: that is a cancelled edition.
 */
export function cancelledDaysProblem(startDate: string, endDate: string, cancelled: readonly string[]): string | null {
  if (cancelled.length === 0) return null;
  const outside = cancelled.find((day) => isOutsideDates(day, startDate, endDate));
  if (outside) return `cancelled day ${outside} is outside the festival's dates, ${startDate} to ${endDate}`;
  const length = Math.round((Date.parse(endDate) - Date.parse(startDate)) / 86_400_000) + 1;
  return new Set(cancelled).size >= length
    ? "that would cancel every day of the festival: cancel the whole edition instead"
    : null;
}

/**
 * What is wrong with a festival's cancellation marks, or null. The marks on its
 * acts are checked with the lineup. Checked before any request, so that a
 * festival is not written without a mark the API would refuse.
 */
export function cancellationProblem(festival: CancellationInput): string | null {
  const { status, cancelled_source_url: source, cancelled_days: days } = festival;
  const hasSource = source !== undefined && source !== null;
  if (status === "cancelled") {
    const problem = cancellationSourceProblem(source);
    if (problem) return `status is cancelled: ${problem}, as cancelled_source_url`;
  } else if (hasSource) {
    return 'cancelled_source_url goes only with "status": "cancelled"';
  }

  if (days === undefined || days === null) return null;
  if (!Array.isArray(days)) return "cancelled_days must be an array";
  const seen = new Set<string>();
  for (const day of days) {
    if (typeof day?.day_date !== "string" || !isCalendarDate(day.day_date)) {
      return "every entry in cancelled_days needs a day_date as YYYY-MM-DD";
    }
    const problem = cancellationSourceProblem(day.source_url);
    if (problem) return `cancelled day ${day.day_date}: ${problem}, as source_url`;
    if (seen.has(day.day_date)) return `cancelled day ${day.day_date} is listed twice`;
    seen.add(day.day_date);
  }
  return cancelledDaysProblem(festival.start_date, festival.end_date, [...seen]);
}

/** Whether the input marks anything as cancelled: the edition, a day or an act. */
export function hasCancellation(festival: CancellationInput): boolean {
  return (
    festival.status === "cancelled" ||
    Boolean(festival.cancelled_days?.length) ||
    Boolean(festival.artists?.some((artist) => artist.cancelled_source_url))
  );
}

/** An act of the input, with the artist it was matched to. */
export interface ActEntry {
  input: FestivalArtistInput;
  resolved: { id: number; name: string; confidence: number } | null;
  /** The entry's mark is a stored one, which the replace removes with its row. */
  carriedMark?: boolean;
}

/** What a run does with the act marks in the input. */
export interface ActMarkPlan {
  /** Marks the run stores, as `actMark` lines. */
  add: string[];
  /** Notes about marks that stay as stored. */
  kept: string[];
  /** Marks that cannot be stored; nothing may be written while there are any. */
  problems: string[];
  /** Marked acts no artist was found for: a problem, unless this run is a dry one and the batch creates them. */
  notFound: string[];
}

/** Whether two names differ at most in case. A match score also passes over accents, which can tell two acts apart. */
function isSameName(a: string, b: string): boolean {
  const [x, y] = [a, b].map((name) => name.normalize("NFC").trim().toLowerCase());
  return x === y;
}

/**
 * Plans the act marks in the input against the rows that are in the lineup
 * already. A mark goes only to an act whose name matches exactly: on a near
 * match it would say something false about someone else.
 */
export function planActMarks(entries: readonly ActEntry[], stored: readonly LineupEntry[]): ActMarkPlan {
  const plan: ActMarkPlan = { add: [], kept: [], problems: [], notFound: [] };
  for (const { input, resolved, carriedMark } of entries) {
    const source = input.cancelled_source_url;
    if (!source) continue;
    if (carriedMark) {
      plan.add.push(actMark(resolved?.name ?? input.name, input.day_date, source));
      continue;
    }
    const mark = actMark(input.name, input.day_date, source);
    if (!input.text_only && !resolved) {
      (isPlaceholderArtistName(input.name) ? plan.add : plan.notFound).push(mark);
      continue;
    }
    if (resolved && !isSameName(resolved.name, input.name)) {
      plan.problems.push(
        `${mark}: the closest artist is "${resolved.name}". If that is the act, use that name. ` +
          'If not, create the artist first with "ph submit artist --force"',
      );
      continue;
    }
    const rows = stored.filter((row) => isRowOfAct(row, resolved?.id, input.name));
    const row = rows.find((r) => (r.day_date ?? "") === (input.day_date ?? ""));
    if (rows.length > 0 && !row && !input.day_date) {
      plan.problems.push(`${mark}: the lineup lists this act by day, so its entry needs a day_date`);
    } else if (!row && rows.some((r) => !r.day_date)) {
      plan.problems.push(`${mark}: the lineup lists this act with no day. Set the day on that entry in the admin form first`);
    } else if (!row?.cancelled_source_url) {
      plan.add.push(mark);
    } else if (row.cancelled_source_url !== source.trim()) {
      plan.kept.push(storedSourceKept(actMark(input.name, input.day_date, row.cancelled_source_url)));
    }
  }
  return plan;
}

/**
 * Puts the marks of the stored rows onto the entries that replace them, changing
 * `entries`. A mark goes to the act's entry for the same day, where it keeps its
 * source. One with no known day goes to every entry of the act, unless the input
 * marks some of them: it then says itself which days were cancelled, and the
 * stored mark is `superseded`. A row whose mark has nowhere to go is `homeless`.
 */
export function carryActMarks(
  stored: readonly LineupEntry[],
  entries: ActEntry[],
): { homeless: LineupEntry[]; superseded: LineupEntry[] } {
  const homeless: LineupEntry[] = [];
  const superseded: LineupEntry[] = [];
  for (const row of stored) {
    if (!row.cancelled_source_url) continue;
    const ofAct = entries.filter(
      ({ input, resolved }) => (input.text_only || resolved) && isRowOfAct(row, resolved?.id, input.name),
    );
    const daysStated = !row.day_date && ofAct.some((e) => e.input.day_date && e.input.cancelled_source_url && !e.carriedMark);
    if (daysStated) {
      superseded.push(row);
      continue;
    }
    const replacements = ofAct.filter(({ input }) => !row.day_date || input.day_date === row.day_date);
    for (const entry of replacements) {
      entry.input = { ...entry.input, cancelled_source_url: row.cancelled_source_url };
      entry.carriedMark = true;
    }
    if (replacements.length === 0) homeless.push(row);
  }
  return { homeless, superseded };
}

/** The note for a mark in the input whose stored one has another source. */
export function storedSourceKept(mark: string): string {
  return `Already marked cancelled, stored source kept: ${mark}`;
}

/** `"Act" on 2026-06-01: https://...` for messages about a marked lineup row. */
export function actMark(name: string, dayDate: string | null | undefined, source: string | null | undefined): string {
  return `"${name}"${onDay(dayDate)}: ${source}`;
}
