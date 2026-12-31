/**
 * The changes file: edits to shows that are already stored, written by
 * `ph venue refresh`, reviewed by a person, applied by `ph venue apply`. New
 * shows are not here: they go in a `ph batch` file.
 */
import { isValidSetType } from "../setType";
import { settledActProblem, isSettled, type SettledAct } from "../settledAct";
import { TEXT_ACT_MAX_LENGTH } from "../festivalLineup";
import { parseClockTime } from "../showTimes";
import { textOnlyProblem, type TextOnlyMark } from "../textActs";
import { isId, isObject, parseJSON, unknownKey } from "./json";

/** An act to put on a bill: a settled artist, or a name marked text_only. */
export interface AddedAct extends SettledAct, TextOnlyMark {
  set_type?: string;
}

export interface ShowChange {
  show_id: number;
  /** The show's venue-local day; a show no longer on it is not changed. */
  date: string;
  /** The stored start when the file was made; a show that starts at any other time is not changed. */
  event_date: string;
  /** For the reader only: the feed's text and the stored bill. */
  listing?: string;
  bill?: string[];
  add_artists?: AddedAct[];
  /** Clocks. `from` is event_date's, for the reader only. */
  start?: { from?: string; to: string; doors_at?: string };
  /** Clocks for fields that are empty; a stored one is never replaced. */
  fill_times?: { music_at: string; doors_at?: string };
  /** The party night mark and the kind of night to store. */
  is_party_night?: boolean;
  night_kind?: string;
}

export interface ChangesFile {
  venue: { id: number; name: string };
  shows: ShowChange[];
}

const isClock = (value: unknown): boolean => parseClockTime(value) !== null;

const CHANGE_KEYS = ["show_id", "date", "event_date", "listing", "bill", "add_artists", "start", "fill_times", "is_party_night", "night_kind"];

function changeProblem(change: unknown): string | null {
  if (!isObject(change)) return "is not an object";
  const unknown = unknownKey(change, CHANGE_KEYS);
  if (unknown) return unknown;
  if (!isId(change.show_id)) return "show_id must be a show id";
  if (typeof change.date !== "string" || !/^\d{4}-\d{2}-\d{2}$/.test(change.date)) return "date must be YYYY-MM-DD";
  if (typeof change.event_date !== "string" || Number.isNaN(Date.parse(change.event_date))) return "event_date must be the stored start";
  if (change.is_party_night !== undefined && typeof change.is_party_night !== "boolean") return "is_party_night must be true or false";
  if (change.night_kind !== undefined && !(typeof change.night_kind === "string" && change.night_kind.trim() !== "" && [...change.night_kind].length <= TEXT_ACT_MAX_LENGTH)) {
    return `night_kind must be text of at most ${TEXT_ACT_MAX_LENGTH} characters`;
  }
  if (change.start !== undefined && change.fill_times !== undefined) return "start already sets the times; drop fill_times";
  if (change.start !== undefined) {
    const start = change.start;
    if (!isObject(start)) return "start must be an object";
    const unknownStart = unknownKey(start, ["from", "to", "doors_at"]);
    if (unknownStart) return `start: ${unknownStart}`;
    if (!isClock(start.to)) return `start.to must be a clock such as "7:30 PM"`;
    if (start.doors_at !== undefined && !isClock(start.doors_at)) return `start.doors_at must be a clock such as "7:30 PM"`;
  }
  if (change.fill_times !== undefined) {
    const fill = change.fill_times;
    if (!isObject(fill) || !isClock(fill.music_at)) return `fill_times.music_at must be a clock such as "7:30 PM"`;
    const unknownFill = unknownKey(fill, ["music_at", "doors_at"]);
    if (unknownFill) return `fill_times: ${unknownFill}`;
    if (fill.doors_at !== undefined && !isClock(fill.doors_at)) return `fill_times.doors_at must be a clock such as "7:30 PM"`;
  }
  if (change.add_artists !== undefined) {
    if (!Array.isArray(change.add_artists)) return "add_artists must be a list";
    for (const act of change.add_artists) {
      if (!isObject(act) || typeof act.name !== "string" || act.name.trim() === "") return "each added act needs a name";
      const unknownAct = unknownKey(act, ["name", "id", "new", "set_type", "text_only", "act_kind"]);
      if (unknownAct) return `"${act.name}": ${unknownAct}`;
      const problem = textOnlyProblem(act) ?? settledActProblem(act);
      if (problem) return `"${act.name}": ${problem}`;
      if (!act.text_only && !isSettled(act)) return `"${act.name}" needs the stored artist's id, "new": true or "text_only": true`;
      if (act.set_type !== undefined && !(typeof act.set_type === "string" && isValidSetType(act.set_type))) return `"${act.name}": set_type is not a bill role`;
    }
  }
  return null;
}

/** Parse a changes file. Throws on the first thing wrong, so nothing of a damaged file is written. */
export function parseChanges(text: string): ChangesFile {
  const parsed = parseJSON(text, "changes");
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
