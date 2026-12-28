import { APIClient } from "../lib/api";
import type { EnvironmentConfig } from "../lib/types";
import * as display from "../lib/display";
import { lookupFailure } from "../lib/lookup";
import {
  cancellationSourceProblem,
  isCalendarDate,
  lineupEntryPath,
  lineupEntryRef,
  onDay,
  type LineupEntry,
} from "../lib/festivalLineup";
import { cancelledDaysProblem } from "../lib/festivalCancellations";
import { getFestivalArtists, resolveFestival, type ResolvedFestival } from "./festival";

/** What to mark: an act, on every day or on `day`; a day; or, with neither, the edition. */
export interface CancelTarget {
  act?: string;
  day?: string;
}

/** The statuses an edition can go back to, from `festivals.status`. */
const STANDING_STATUSES = ["announced", "confirmed", "completed"];

/** `unchanged`: what was asked for is already so. */
export interface CancelResult {
  action: "changed" | "unchanged" | "error";
  error?: string;
}

/** One write, with the line that says what it does. */
interface Change {
  summary: string;
  send: (client: APIClient) => Promise<unknown>;
}

/**
 * Mark an act, a day or an edition as cancelled, or replace the source of a
 * mark that is already there.
 */
export async function cancelFestival(
  festivalRef: string,
  source: string,
  target: CancelTarget,
  env: EnvironmentConfig,
  confirm: boolean,
): Promise<CancelResult> {
  return run(festivalRef, target, env, confirm, cancellationSourceProblem(source), async (client, festival) => {
    const url = source.trim();
    const says = (stored: string | null | undefined) => (stored ? `${url} (was ${stored})` : url);

    if (target.act !== undefined) {
      const rows = await rowsOfAct(client, festival, target.act, target.day);
      return rows
        .filter((row) => row.cancelled_source_url !== url)
        .map((row) => ({
          summary: `Mark "${row.artist_name}"${lineupEntryRef(row)}${onDay(row.day_date)} as cancelled: ${says(row.cancelled_source_url)}`,
          send: (c) => c.put(lineupEntryPath(festival.id, row.id), { cancelled_source_url: url }),
        }));
    }

    const { day } = target;
    if (day !== undefined) {
      const stored = festival.cancelled_days ?? [];
      const current = stored.find((d) => d.day_date === day)?.source_url;
      if (current === url) return [];
      const problem = cancelledDaysProblem(festival.start_date ?? day, festival.end_date ?? day, [
        ...stored.map((d) => d.day_date),
        day,
      ]);
      if (problem) throw new Error(problem);
      return [
        {
          summary: `Mark ${day} as cancelled: ${says(current)}`,
          send: (c) => c.put(`/festivals/${festival.id}/cancelled-days/${day}`, { source_url: url }),
        },
      ];
    }

    const current = festival.status === "cancelled" ? festival.cancelled_source_url : undefined;
    if (current === url) return [];
    return [
      {
        summary: `Mark the whole edition "${festival.name}" as cancelled: ${says(current)}`,
        send: (c) => c.put(`/festivals/${festival.id}`, { status: "cancelled", cancelled_source_url: url }),
      },
    ];
  });
}

/**
 * Remove the cancelled mark of an act, a day or an edition. The three are apart:
 * an act stays cancelled while its day or the edition is. An edition needs the
 * status it goes back to.
 */
export async function uncancelFestival(
  festivalRef: string,
  target: CancelTarget & { status?: string },
  env: EnvironmentConfig,
  confirm: boolean,
): Promise<CancelResult> {
  const { act, day, status } = target;
  const edition = act === undefined && day === undefined;
  let problem: string | null = null;
  if (edition && (status === undefined || !STANDING_STATUSES.includes(status))) {
    problem = `an edition needs --status with the status it goes back to: ${STANDING_STATUSES.join(", ")}`;
  } else if (!edition && status !== undefined) {
    problem = "--status is for the whole edition: use it without --act and --day";
  }

  return run(festivalRef, target, env, confirm, problem, async (client, festival) => {
    if (act !== undefined) {
      const rows = await rowsOfAct(client, festival, act, day);
      return rows
        .filter((row) => row.cancelled_source_url)
        .map((row) => ({
          summary: `Remove the cancelled mark of "${row.artist_name}"${lineupEntryRef(row)}${onDay(row.day_date)} (${row.cancelled_source_url})`,
          send: (c) => c.put(lineupEntryPath(festival.id, row.id), { cancelled_source_url: "" }),
        }));
    }
    if (day !== undefined) {
      const stored = festival.cancelled_days?.find((d) => d.day_date === day);
      if (!stored) return [];
      return [
        {
          summary: `Remove the cancelled mark of ${day} (${stored.source_url})`,
          send: (c) => c.delete(`/festivals/${festival.id}/cancelled-days/${day}`),
        },
      ];
    }
    if (festival.status !== "cancelled") return [];
    return [
      {
        summary: `Remove the cancelled mark of the edition "${festival.name}": its status becomes ${status}`,
        send: (c) => c.put(`/festivals/${festival.id}`, { status }),
      },
    ];
  });
}

/** Checks the request, plans the changes, prints them and, on `confirm`, sends them. */
async function run(
  festivalRef: string,
  target: CancelTarget,
  env: EnvironmentConfig,
  confirm: boolean,
  inputProblem: string | null,
  plan: (client: APIClient, festival: ResolvedFestival) => Promise<Change[]>,
): Promise<CancelResult> {
  const fail = (error: string): CancelResult => {
    display.error(error);
    return { action: "error", error };
  };
  // An empty --act or --day (an unset shell variable) must not read as the edition.
  if (target.act !== undefined && !target.act.trim()) return fail("--act is empty");
  if (target.day !== undefined && !isCalendarDate(target.day)) {
    return fail(`--day must be YYYY-MM-DD, got "${target.day}"`);
  }
  if (inputProblem) return fail(inputProblem);

  const client = new APIClient(env);
  let changes: Change[];
  try {
    const festival = await resolveFestival(client, festivalRef);
    if (!festival) return fail(`Festival "${festivalRef}" not found.`);
    display.success(`Found festival: "${festival.name}" (ID: ${festival.id}, slug: ${festival.slug})`);
    if (!festival.cancelled_days) return fail("this API does not support cancelled marks yet");
    changes = await plan(client, festival);
  } catch (err) {
    return fail(lookupFailure(err));
  }

  if (changes.length === 0) {
    display.info("Nothing to change.");
    return { action: "unchanged" };
  }
  display.header("Preview");
  for (const change of changes) display.info(change.summary);
  if (!confirm) {
    display.warn("Dry run. Pass --confirm to execute.");
    return { action: "changed" };
  }

  display.header("Submitting...");
  const errors: string[] = [];
  for (const change of changes) {
    try {
      await change.send(client);
      display.success(change.summary);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Unknown error";
      display.error(`${change.summary}: ${message}`);
      errors.push(message);
    }
  }
  return errors.length > 0 ? { action: "error", error: errors.join("; ") } : { action: "changed" };
}

/**
 * The lineup rows of one act, found by the exact name the lineup shows (whatever
 * the case) or by artist ID. A near match is refused rather than taken: a mark
 * on the wrong act says something false about them.
 */
async function rowsOfAct(
  client: APIClient,
  festival: ResolvedFestival,
  act: string,
  day: string | undefined,
): Promise<LineupEntry[]> {
  const wanted = act.trim().toLowerCase();
  const rows = (await getFestivalArtists(client, festival.id)).filter(
    (row) => row.artist_name.toLowerCase() === wanted || (row.artist_id !== null && String(row.artist_id) === wanted),
  );
  if (rows.length === 0) throw new Error(`"${act}" is not in the lineup of "${festival.name}": name the act as the lineup does`);
  if (new Set(rows.map((row) => row.artist_id)).size > 1) {
    const acts = [...new Set(rows.map((row) => `"${row.artist_name}"${lineupEntryRef(row)}`))].join(", ");
    throw new Error(`"${act}" is more than one act of the lineup: ${acts}. Give an artist ID, or use the admin form`);
  }
  const onThatDay = rows.filter((row) => day === undefined || row.day_date === day);
  if (onThatDay.length === 0) throw new Error(`"${act}" has no lineup entry${onDay(day)}`);
  return onThatDay;
}

/** Entry point for `ph festival cancel`. */
export async function runFestivalCancel(
  festivalRef: string,
  source: string,
  target: CancelTarget,
  env: EnvironmentConfig,
  confirm: boolean,
): Promise<void> {
  exitCode(await cancelFestival(festivalRef, source, target, env, confirm));
}

/** Entry point for `ph festival uncancel`. */
export async function runFestivalUncancel(
  festivalRef: string,
  target: CancelTarget & { status?: string },
  env: EnvironmentConfig,
  confirm: boolean,
): Promise<void> {
  exitCode(await uncancelFestival(festivalRef, target, env, confirm));
}

/** `process.exitCode`, not `process.exit()`: queued page revalidations are still to be sent. */
function exitCode(result: CancelResult): void {
  if (result.action === "error") process.exitCode = 1;
}
