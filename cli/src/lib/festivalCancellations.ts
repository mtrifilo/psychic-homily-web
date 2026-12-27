import {
  cancellationSourceProblem,
  isCalendarDate,
  isRowOfAct,
  onDay,
  type FestivalArtistInput,
  type LineupEntry,
} from "./festivalLineup";

/**
 * What a festival's cancellation marks may be in the input, and where stored
 * ones go when a lineup is replaced. An act, a day and the whole edition are
 * marked apart, and each mark is the URL of the page that says so. Leaving a
 * mark out never removes a stored one: only `ph festival uncancel` does.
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
  const outside = cancelled.find((day) => day < startDate || day > endDate);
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

/** An act to list in place of the stored lineup, with the artist it was matched to. */
export interface NewEntry {
  input: FestivalArtistInput;
  resolved: { id: number } | null;
  /** The entry's mark is a stored one that the input does not state. */
  carriedMark?: boolean;
}

/**
 * Copies the marks of the stored rows onto the entries that replace them, and
 * returns the rows whose mark has nowhere to go. A mark goes to the act's entry
 * for the same day; one with no known day goes to every entry of the act. A
 * source the input states is kept.
 */
export function carryActMarks(stored: readonly LineupEntry[], entries: NewEntry[]): LineupEntry[] {
  return stored.filter((row) => {
    if (!row.cancelled_source_url) return false;
    const replacements = entries.filter(
      ({ input, resolved }) =>
        (input.text_only || resolved) &&
        isRowOfAct(row, resolved?.id, input.name) &&
        (!row.day_date || input.day_date === row.day_date),
    );
    for (const entry of replacements) {
      if (entry.input.cancelled_source_url) continue;
      entry.input = { ...entry.input, cancelled_source_url: row.cancelled_source_url };
      entry.carriedMark = true;
    }
    return replacements.length === 0;
  });
}

/** `"Act" on 2026-06-01: https://...` for messages about a marked lineup row. */
export function actMark(name: string, dayDate: string | null | undefined, source: string | null | undefined): string {
  return `"${name}"${onDay(dayDate)}: ${source}`;
}
