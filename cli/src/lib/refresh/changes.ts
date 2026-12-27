/**
 * The changes file: edits to shows that are already stored, written by
 * `ph venue refresh`, reviewed by a person, applied by `ph venue apply`. New
 * shows are not here: they go in a `ph batch` file.
 */
import { isValidSetType } from "../setType";
import { settledActProblem, isSettled, type SettledAct } from "../settledAct";
import { parseClockTime } from "../showTimes";

export interface AddedAct extends SettledAct {
  set_type?: string;
}

export interface ShowChange {
  show_id: number;
  /** The show's venue-local day; a show no longer on it is not changed. */
  date: string;
  /** For the reader only: the feed's text and the stored bill. */
  listing?: string;
  bill?: string[];
  add_artists?: AddedAct[];
  /** `from` is the stored event_date when the file was made; a show that starts at any other time is not changed. */
  start?: { from: string; from_clock?: string; to: string; doors_at?: string };
  /** Clocks for fields that are empty; a stored one is never replaced. */
  fill_times?: { music_at: string; doors_at?: string };
}

export interface ChangesFile {
  venue: { id: number; name: string };
  shows: ShowChange[];
}

type Json = Record<string, unknown>;

const isObject = (value: unknown): value is Json => value !== null && typeof value === "object" && !Array.isArray(value);
const isId = (value: unknown): value is number => Number.isSafeInteger(value) && (value as number) > 0;
const isClock = (value: unknown): boolean => parseClockTime(value) !== null;

const CHANGE_KEYS = ["show_id", "date", "listing", "bill", "add_artists", "start", "fill_times"];

function changeProblem(change: unknown): string | null {
  if (!isObject(change)) return "is not an object";
  const unknown = Object.keys(change).find((key) => !CHANGE_KEYS.includes(key));
  if (unknown !== undefined) return `"${unknown}" is not one of ${CHANGE_KEYS.join(", ")}`;
  if (!isId(change.show_id)) return "show_id must be a show id";
  if (typeof change.date !== "string" || !/^\d{4}-\d{2}-\d{2}$/.test(change.date)) return "date must be YYYY-MM-DD";
  if (change.start !== undefined && change.fill_times !== undefined) return "start already sets the times; drop fill_times";
  if (change.start !== undefined) {
    const start = change.start;
    if (!isObject(start) || typeof start.from !== "string" || Number.isNaN(Date.parse(start.from))) return "start.from must be the stored event_date";
    if (!isClock(start.to)) return `start.to must be a clock such as "7:30 PM"`;
    if (start.doors_at !== undefined && !isClock(start.doors_at)) return `start.doors_at must be a clock such as "7:30 PM"`;
  }
  if (change.fill_times !== undefined) {
    const fill = change.fill_times;
    if (!isObject(fill) || !isClock(fill.music_at)) return `fill_times.music_at must be a clock such as "7:30 PM"`;
    if (fill.doors_at !== undefined && !isClock(fill.doors_at)) return `fill_times.doors_at must be a clock such as "7:30 PM"`;
  }
  if (change.add_artists !== undefined) {
    if (!Array.isArray(change.add_artists)) return "add_artists must be a list";
    for (const act of change.add_artists) {
      if (!isObject(act) || typeof act.name !== "string" || act.name.trim() === "") return "each added act needs a name";
      const problem = settledActProblem(act);
      if (problem) return `"${act.name}": ${problem}`;
      if (!isSettled(act)) return `"${act.name}" needs the stored artist's id, or "new": true`;
      if (act.set_type !== undefined && !(typeof act.set_type === "string" && isValidSetType(act.set_type))) return `"${act.name}": set_type is not a bill role`;
    }
  }
  return null;
}

/** Parse a changes file. Throws on the first thing wrong, so nothing of a damaged file is written. */
export function parseChanges(text: string): ChangesFile {
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch (err) {
    throw new Error(`the changes file is not JSON: ${err instanceof Error ? err.message : String(err)}`);
  }
  if (!isObject(parsed) || !isObject(parsed.venue) || !isId(parsed.venue.id) || typeof parsed.venue.name !== "string" || !Array.isArray(parsed.shows)) {
    throw new Error(`this is not a changes file: it needs a "venue" with an id and a name, and a list of "shows"`);
  }
  const seen = new Set<number>();
  parsed.shows.forEach((change: unknown, index) => {
    const problem = changeProblem(change);
    if (problem) throw new Error(`shows[${index}]: ${problem}`);
    const id = (change as ShowChange).show_id;
    if (seen.has(id)) throw new Error(`shows[${index}]: show ${id} is in the file twice`);
    seen.add(id);
  });
  return parsed as unknown as ChangesFile;
}
