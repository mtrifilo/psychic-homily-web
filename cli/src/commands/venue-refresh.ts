/**
 * `ph venue refresh`: read registered venues' calendars, or lists somebody made
 * of them (--listings), compare them with the stored shows, and write what to review. It never writes to the API: new
 * shows go in a `ph batch` file, edits to stored shows in a `ph venue apply`
 * file, and everything else in the report.
 */
import { mkdir } from "node:fs/promises";
import { join, resolve } from "node:path";
import { APIClient } from "../lib/api";
import * as display from "../lib/display";
import { createFeedFetcher } from "../lib/feeds/fetchFeed";
import { lookup } from "../lib/lookup";
import { printable } from "../lib/radio";
import { compareNights, type StoredShow } from "../lib/refresh/compare";
import { noDecisions, parseDecisions, type VenueDecisions } from "../lib/refresh/decisions";
import { parseListings, preparedList, type PreparedList } from "../lib/refresh/listings";
import { batchItem, changesFile, groupCounts, report } from "../lib/refresh/output";
import { planRefresh, type RefreshPlan } from "../lib/refresh/plan";
import type { EnvironmentConfig } from "../lib/types";
import { readCheckedSource, selectSources, sharedFetchPlan, type RunDeps } from "./sources-run";
import type { SourceDetail } from "./sources";

export interface VenueRefreshOptions {
  out: string;
  decisions?: string;
  /** A listings file: its events are compared, and no calendar is fetched. */
  listings?: string;
}

/** The most rows GET /venues/{id}/shows returns at once. */
const SHOWS_PAGE = 200;

/** Every upcoming show stored at a venue. Throws unless all of them were read: a show left out would read as new. */
async function storedShows(client: APIClient, venueId: number): Promise<StoredShow[]> {
  const byId = new Map<number, StoredShow>();
  let total = Infinity;
  for (let offset = 0; offset < total; offset += SHOWS_PAGE) {
    const page = await lookup(`the stored shows of venue ${venueId}`, () =>
      client.get<{ shows?: StoredShow[]; total?: number }>(`/venues/${venueId}/shows`, {
        time_filter: "upcoming",
        limit: String(SHOWS_PAGE),
        offset: String(offset),
      }),
    );
    if (!Array.isArray(page.shows) || typeof page.total !== "number") throw new Error(`GET /venues/${venueId}/shows gave no list of shows`);
    for (const show of page.shows) byId.set(show.id, { ...show, artists: show.artists ?? [], text_acts: show.text_acts ?? [] });
    total = page.total;
    if (page.shows.length === 0) break;
  }
  if (byId.size !== total) throw new Error(`read ${byId.size} of ${total} stored shows at venue ${venueId}; run it again`);
  return [...byId.values()];
}

/** The three files a venue's refresh writes. */
function outputPaths(dir: string, venueId: number) {
  return { batch: join(dir, `${venueId}.batch.json`), changes: join(dir, `${venueId}.changes.json`), report: join(dir, `${venueId}.report.md`) };
}

async function writeJSON(path: string, value: unknown): Promise<void> {
  await Bun.write(path, `${JSON.stringify(value, null, 2)}\n`);
}

/** Refresh one venue and write its files. Throws, having written none of them, when any read fails or a check does. */
async function refreshVenue(source: SourceDetail, deps: RunDeps, decisions: VenueDecisions, dir: string, prepared?: PreparedList): Promise<RefreshPlan> {
  const { report: check, read } = await readCheckedSource(source, deps, prepared?.events);
  if (!read || check.content_hash === null) throw new Error(check.reason ?? "the feed could not be checked");
  const { venue, zone, noZone, window, roomNames } = read;
  if (noZone) throw new Error(`no time zone is known for the venue: ${noZone}. Correct its city, state and country on the site`);
  const stored = await storedShows(deps.client, venue.id);

  const comparison = compareNights({ upcoming: read.upcoming, all: read.events, stored, zone, window, roomNames }, decisions.listings);
  const plan = await planRefresh({ client: deps.client, venue, zone, stored, comparison, decisions });

  const paths = outputPaths(dir, venue.id);
  await writeJSON(paths.batch, plan.newShows.map((show) => batchItem(show, venue)));
  await writeJSON(paths.changes, changesFile(plan, venue));
  await Bun.write(paths.report, report(plan, { venue, zone, readAt: deps.now, contentHash: check.content_hash, prepared, inFeed: read.upcoming.length, dropped: check.dropped, files: paths }));

  display.header(`${printable(venue.name)} (venue ${venue.id})`);
  if (prepared) display.info(`From a prepared list, read ${prepared.readAt.toISOString()}`);
  display.info(`${read.upcoming.length} in the feed: ${groupCounts(plan).filter(([, n]) => n > 0).map(([name, n]) => `${n} ${name}`).join(", ")}`);
  if (plan.unusedDecisions.length > 0) display.warn(`Decisions that matched nothing: ${plan.unusedDecisions.map(printable).join(", ")}`);
  if (plan.questions.length > 0) display.warn(`${plan.questions.length} need a decision and are left out of the files`);
  display.info(`Report: ${paths.report}`);
  return plan;
}

/** Empty the two files an earlier run may have left, so that nothing from it can be confirmed as this run's result. */
async function clearOutput(dir: string, venueId: number, reason: string): Promise<void> {
  const paths = outputPaths(dir, venueId);
  if (await Bun.file(paths.batch).exists()) await writeJSON(paths.batch, []);
  if (await Bun.file(paths.changes).exists()) await writeJSON(paths.changes, { venue: { id: venueId, name: "" }, shows: [] });
  await Bun.write(paths.report, `# Venue ${venueId}\n\nThe refresh stopped: ${printable(reason)}\n\nThere is nothing to apply. Run it again.\n`);
}

function liveDeps(env: EnvironmentConfig): RunDeps {
  return { client: new APIClient(env), fetchText: createFeedFetcher({ allowLoopback: false }), now: new Date() };
}

/**
 * The command. Each venue stands alone: one that fails is reported and stops
 * there, the others go on, and the exit code is 1. Questions for a person do
 * not fail the run.
 */
export async function runVenueRefresh(
  venueIds: string[],
  env: EnvironmentConfig,
  options: VenueRefreshOptions,
  makeDeps: (env: EnvironmentConfig) => RunDeps = liveDeps,
): Promise<void> {
  const badId = venueIds.find((id) => !/^[1-9]\d*$/.test(id));
  if (badId !== undefined) throw new Error(`"${badId}" is not a venue id`);
  const ids = [...new Set(venueIds.map(Number))];
  const decisions = options.decisions === undefined ? new Map<number, VenueDecisions>() : parseDecisions(await Bun.file(options.decisions).text());
  const deps = makeDeps(env);
  const dir = resolve(options.out);
  await mkdir(dir, { recursive: true });
  let prepared: Map<number, unknown> | undefined;
  if (options.listings !== undefined) {
    try {
      prepared = parseListings(await Bun.file(options.listings).text());
    } catch (err) {
      for (const id of ids) await clearOutput(dir, id, err instanceof Error ? err.message : String(err));
      throw err;
    }
  }

  const failures: number[] = [];
  const fail = async (id: number, err: unknown) => {
    const reason = err instanceof Error ? err.message : String(err);
    failures.push(id);
    display.error(`Venue ${id} stopped: ${printable(reason)}`);
    await clearOutput(dir, id, reason);
  };

  const sources: SourceDetail[] = [];
  for (const id of ids) {
    try {
      const { run, noAdapter } = await selectSources(deps.client, { entityType: "venue", entityId: String(id) });
      if (run.length === 0 && !prepared) throw new Error(`no script reads its calendar (kind: ${noAdapter[0]?.fetch_kind ?? "none"})`);
      sources.push(run[0] ?? noAdapter[0]);
    } catch (err) {
      await fail(id, err);
    }
  }
  const fetcherFor = sharedFetchPlan(sources, deps.fetchText);
  for (const [index, source] of sources.entries()) {
    const fetchText = fetcherFor(index);
    try {
      const list = prepared && preparedList(prepared, source.entity_id, source.source_url, deps.now);
      await refreshVenue(source, { ...deps, fetchText }, decisions.get(source.entity_id) ?? noDecisions(), dir, list);
    } catch (err) {
      await fail(source.entity_id, err);
    }
  }

  display.info(`${ids.length - failures.length} of ${ids.length} venue(s) read. Nothing was written to the site.`);
  if (failures.length > 0) {
    display.error(`Stopped: ${failures.join(", ")}`);
    process.exitCode = 1;
  }
}
