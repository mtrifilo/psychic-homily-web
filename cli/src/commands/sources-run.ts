/**
 * `ph sources run`: refresh venue sources from their stored recipe by script.
 *
 * Without --confirm it writes NOTHING: no import, no refresh stamp, no failure
 * record. It fetches, checks, hashes and dry-runs the batch through the same
 * path as `ph batch`, and reports. With --confirm a passing, changed source is
 * imported through that path and stamped with its content hash; an unchanged
 * one is only stamped; a failing one only has its failure recorded.
 *
 * It only creates shows and lets `ph batch` backfill empty fields. It never
 * edits or hides an existing show.
 */
import { APIClient, APIError } from "../lib/api";
import type { EnvironmentConfig } from "../lib/types";
import * as display from "../lib/display";
import { showEventDateBound } from "../lib/dateBound";
import { searchVenuesByName } from "../lib/duplicates";
import { printable, printableJSON } from "../lib/radio";
import { dayInZone } from "../lib/showTimes";
import { resolveVenueTimezone } from "../lib/timezone";
import { adapterFor, parseRecipe, readFeed, scriptedKinds, FeedError, type FeedAdapter, type FeedFetcher } from "../lib/feeds";
import { batchShowItems, type BatchShowItem, type VenueRow } from "../lib/feeds/batchItems";
import { contentHash } from "../lib/feeds/contentHash";
import { createFeedFetcher } from "../lib/feeds/fetchFeed";
import { countCheck, screenEvents, type CheckResult, type DroppedCounts } from "../lib/feeds/screen";
import { processBatch, type BatchResult } from "./batch";
import { bestVenueMatch } from "./submit-show";
import {
  getSource,
  listStale,
  parseEntity,
  recordFailure,
  recordRefresh,
  truncateFailureReason,
  type SourceConfigInfo,
} from "./sources";

export type Outcome = "unchanged" | "changed" | "failed" | "error";

export interface SourceReport {
  entity_type: string;
  entity_id: number;
  venue_name: string | null;
  kind: string | null;
  events_seen: number;
  events_kept: number;
  dropped: DroppedCounts;
  checks: CheckResult[];
  outcome: Outcome;
  /** Shows the batch would create (dry run) or created (--confirm). */
  shows_created: number;
  /** Shows the batch skipped: already stored, or refused by its own checks. */
  shows_skipped: number;
  /** Shows whose create request failed (--confirm only). */
  show_errors: number;
  /** Existing shows whose time backfill failed (--confirm only). */
  backfill_errors: number;
  /** A confirmed import ran, so shows may have been created or backfilled whatever the outcome. */
  imported: boolean;
  /** The hash stored by the last stamped refresh, which content_hash is compared with. */
  previous_content_hash: string | null;
  content_hash: string | null;
  stamped: boolean;
  failure_recorded: boolean;
  reason?: string;
}

export interface RunDeps {
  client: APIClient;
  fetchText: FeedFetcher;
  /** The `ph batch` import path. */
  importBatch: (items: BatchShowItem[], confirm: boolean) => Promise<BatchResult>;
  now: Date;
}

// --- Selection ---

export interface Selection {
  entityType?: string;
  entityId?: string;
  stale?: string;
  maxFailures?: string;
  allowLoopbackFeeds?: boolean;
}

export interface SelectedSources {
  run: SourceConfigInfo[];
  /** Sources the script cannot refresh: their kind has no adapter, or they are not venues. */
  noAdapter: SourceConfigInfo[];
}

/** The adapter that refreshes this source, or undefined: only venue sources are scripted. */
function adapterForSource(source: SourceConfigInfo): FeedAdapter | undefined {
  return source.entity_type === "venue" ? adapterFor(source.fetch_kind) : undefined;
}

/**
 * One source by type and id, or the N stalest venue sources whose kind has an
 * adapter. With --stale, noAdapter is every registered source the script
 * cannot refresh, whatever N is.
 */
export async function selectSources(client: APIClient, selection: Selection): Promise<SelectedSources> {
  const single = selection.entityType !== undefined || selection.entityId !== undefined;
  if (single === (selection.stale !== undefined)) {
    throw new Error("Give either <entity-type> <entity-id> or --stale <n>, not both and not neither");
  }
  // Loopback feeds are for trying one recipe against a feed on this machine,
  // never for a sweep that would fetch whatever loopback URL a stored recipe names.
  if (selection.allowLoopbackFeeds && !single) throw new Error("--allow-loopback-feeds needs one named source, not --stale");
  if (single) {
    if (selection.maxFailures !== undefined) throw new Error("--max-failures applies only with --stale");
    if (selection.entityType === undefined || selection.entityId === undefined) {
      throw new Error("Give both <entity-type> and <entity-id>");
    }
    const { entityType, entityId } = parseEntity(selection.entityType, selection.entityId);
    if (entityType !== "venue") throw new Error("Only venue sources are refreshed by script");
    const source = await getSource(client, entityType, String(entityId));
    return adapterForSource(source) ? { run: [source], noAdapter: [] } : { run: [], noAdapter: [source] };
  }

  const n = Number(selection.stale);
  if (!Number.isInteger(n) || n <= 0) throw new Error(`--stale must be a positive integer, got "${selection.stale}"`);
  const all = await listStale(client, { maxFailures: selection.maxFailures });
  const run: SourceConfigInfo[] = [];
  const noAdapter: SourceConfigInfo[] = [];
  for (const source of all) {
    if (!adapterForSource(source)) noAdapter.push(source);
    else if (run.length < n) run.push(source);
  }
  return { run, noAdapter };
}

// --- One source ---

function blankReport(source: SourceConfigInfo): SourceReport {
  return {
    entity_type: source.entity_type,
    entity_id: source.entity_id,
    venue_name: null,
    kind: source.fetch_kind,
    events_seen: 0,
    events_kept: 0,
    dropped: { feed_excluded: 0, other_room: 0, undated: 0, past: 0, far_future: 0 },
    checks: [],
    outcome: "failed",
    shows_created: 0,
    shows_skipped: 0,
    show_errors: 0,
    backfill_errors: 0,
    imported: false,
    previous_content_hash: source.last_content_hash,
    content_hash: null,
    stamped: false,
    failure_recorded: false,
  };
}

async function getVenue(client: APIClient, id: number): Promise<VenueRow> {
  try {
    return await client.get<VenueRow>(`/venues/${id}`);
  } catch (err) {
    if (err instanceof APIError && err.status === 404) throw new FeedError(`venue ${id} does not exist`);
    throw err;
  }
}

/**
 * The count check's proxy. A response without a usable total is our API's
 * error, not a zero: reading it as zero would pass every count check.
 */
async function storedUpcomingCount(client: APIClient, id: number): Promise<number> {
  const res = await client.get<{ total?: unknown }>(`/venues/${id}/shows`, { time_filter: "upcoming", limit: "1" });
  if (typeof res.total !== "number" || !Number.isInteger(res.total) || res.total < 0) {
    throw new Error(`GET /venues/${id}/shows gave no usable total, so the count check cannot run`);
  }
  return res.total;
}

/**
 * The batch finds its venue by name, so the source's venue must resolve, by
 * that same match, to itself rather than to a similarly named venue. A failed
 * search throws (our API's error) instead of reading as "no such venue".
 */
async function venueCheck(client: APIClient, venue: VenueRow): Promise<CheckResult> {
  const resolved = bestVenueMatch(venue.name, await searchVenuesByName(client, venue.name));
  let measured: string;
  if (resolved?.id === venue.id) measured = `"${venue.name}" resolves to venue ${venue.id}`;
  else if (resolved?.id !== undefined) measured = `"${venue.name}" resolves to venue ${resolved.id} ("${resolved.name}"), not ${venue.id}`;
  else measured = `"${venue.name}" does not resolve to any venue`;
  return { name: "venue", passed: resolved?.id === venue.id, measured };
}

function failedChecksReason(checks: CheckResult[]): string {
  return checks
    .filter((c) => !c.passed)
    .map((c) => `${c.name}: ${c.measured}${c.limit ? ` (needs ${c.limit})` : ""}`)
    .join("; ");
}

/**
 * Refresh one source. Outcome "failed", recorded against the source with
 * --confirm only:
 *  - a FeedError: the recipe, the feed, or the path to it, including this
 *    machine's own DNS or network failing to reach the feed, and the
 *    source's venue no longer existing (a 404 from our API);
 *  - a failed check;
 *  - a confirmed import in which some show could not be created or some
 *    existing show's times could not be backfilled (the batch cannot tell a
 *    bad feed row from our API refusing it, and either way the source needs a
 *    look before it is stamped).
 * Outcome "error", recorded nowhere: any other failure of our own API (the
 * venue lookup other than a 404, the venue search, the stored count, or the
 * stamp itself).
 */
export async function refreshSource(source: SourceConfigInfo, deps: RunDeps, confirm: boolean): Promise<SourceReport> {
  const report = blankReport(source);
  const label = `scripted refresh (${source.fetch_kind ?? "no kind"})`;
  const fail = async (reason: string): Promise<SourceReport> => {
    report.outcome = "failed";
    report.reason = truncateFailureReason(`${label}: ${reason}`);
    if (confirm) {
      try {
        await recordFailure(deps.client, source.entity_type, String(source.entity_id), report.reason);
        report.failure_recorded = true;
      } catch (err) {
        report.outcome = "error";
        report.reason = `${report.reason}; recording the failure failed: ${err instanceof Error ? err.message : String(err)}`;
      }
    }
    return report;
  };

  try {
    const adapter = adapterForSource(source);
    if (!adapter) throw new FeedError("no adapter for this source");
    const recipe = parseRecipe(source.fetch_config);
    const venue = await getVenue(deps.client, source.entity_id);
    report.venue_name = venue.name;
    const zone = resolveVenueTimezone(venue.state, venue.timezone ?? undefined);
    const today = dayInZone(deps.now.getTime(), zone);
    const boundDay = dayInZone(showEventDateBound(deps.now).getTime(), zone);

    const { events, pages } = await readFeed(adapter, recipe, today, deps.fetchText);
    report.events_seen = events.length;
    report.checks.push({ name: "fetch", passed: true, measured: `${events.length} events on ${pages} page(s)` });

    const { upcoming, dropped, checks } = screenEvents(events, recipe.roomName, zone, { today, boundDay });
    report.dropped = dropped;
    report.events_kept = upcoming.length;
    report.checks.push(...checks);
    report.checks.push(await venueCheck(deps.client, venue));
    report.checks.push(countCheck(upcoming.length, await storedUpcomingCount(deps.client, venue.id)));

    if (report.checks.some((c) => !c.passed)) return await fail(failedChecksReason(report.checks));

    const hash = contentHash(upcoming);
    report.content_hash = hash;
    if (hash === source.last_content_hash) {
      report.outcome = "unchanged";
      if (confirm) {
        await recordRefresh(deps.client, source.entity_type, String(source.entity_id), hash);
        report.stamped = true;
      }
      return report;
    }

    report.outcome = "changed";
    const items = batchShowItems(upcoming, venue);
    if (items.length > 0) {
      report.imported = confirm;
      const result = await deps.importBatch(items, confirm);
      report.shows_created = result.totalCreated;
      report.shows_skipped = result.totalSkipped;
      report.show_errors = result.totalErrors;
      report.backfill_errors = result.totalBackfillErrors;
    }
    if (confirm) {
      // A write that failed leaves the source unstamped, so the next run
      // retries it instead of reading the feed as unchanged.
      if (report.show_errors > 0 || report.backfill_errors > 0) {
        return await fail(
          `import: ${report.show_errors} of ${items.length} shows failed to create, ${report.backfill_errors} time backfills failed (${report.shows_created} created); not stamped`,
        );
      }
      try {
        await recordRefresh(deps.client, source.entity_type, String(source.entity_id), hash);
        report.stamped = true;
      } catch (err) {
        // The import is done; only the stamp is missing, so the next run
        // re-imports as "changed" and the batch skips what this run created.
        report.outcome = "error";
        report.reason = `the import ran (${report.shows_created} shows created), but stamping the refresh failed: ${err instanceof Error ? err.message : String(err)}`;
      }
    }
    return report;
  } catch (err) {
    if (err instanceof FeedError) return await fail(err.message);
    report.outcome = "error";
    report.reason = err instanceof Error ? err.message : String(err);
    return report;
  }
}

// --- Reporting ---

export interface RunSummary {
  sources: number;
  unchanged: number;
  changed: number;
  failed: number;
  errors: number;
  no_adapter: number;
  shows_created: number;
}

export function summarize(reports: SourceReport[], noAdapter: SourceConfigInfo[]): RunSummary {
  const count = (o: Outcome) => reports.filter((r) => r.outcome === o).length;
  return {
    sources: reports.length,
    unchanged: count("unchanged"),
    changed: count("changed"),
    failed: count("failed"),
    errors: count("error"),
    no_adapter: noAdapter.length,
    shows_created: reports.reduce((n, r) => n + r.shows_created, 0),
  };
}

/** One line for the whole run. Shows created are counted over every source, a failed import's included. */
export function summaryLine(summary: RunSummary, confirm: boolean): string {
  const shows = confirm ? `${summary.shows_created} shows created` : `${summary.shows_created} shows would be created`;
  return (
    `${summary.sources} source(s) run: ${summary.unchanged} unchanged, ${summary.changed} changed, ` +
    `${summary.failed} failed, ${summary.errors} errors; ${shows}; ${summary.no_adapter} registered source(s) with no adapter` +
    (confirm ? "" : ". Dry run: nothing was written")
  );
}

function resultLine(r: SourceReport, confirm: boolean): string {
  const reason = printable(r.reason ?? "");
  switch (r.outcome) {
    case "unchanged":
      return confirm ? "unchanged; refresh stamped" : "unchanged (--confirm would stamp the refresh)";
    case "changed":
      return confirm
        ? `created ${r.shows_created}, skipped ${r.shows_skipped}; refresh stamped`
        : `would create ${r.shows_created}, skip ${r.shows_skipped} (already stored or refused by ph batch)`;
    case "failed":
      return `failed: ${reason}${r.failure_recorded ? " (failure recorded)" : confirm ? "" : " (--confirm would record it)"}`;
    case "error":
      return r.imported ? `error after the import ran: ${reason}` : `error, nothing recorded: ${reason}`;
  }
}

function printReport(r: SourceReport, confirm: boolean): void {
  const name = r.venue_name ? ` ${printable(r.venue_name)}` : "";
  display.header(`${r.entity_type} ${r.entity_id}${name} (${printable(r.kind ?? "no kind")})`);
  const d = r.dropped;
  display.kv(
    "events",
    `seen ${r.events_seen}, kept ${r.events_kept} (dropped: ${d.feed_excluded} off in the feed, ${d.other_room} other room, ${d.undated} undated, ${d.past} past, ${d.far_future} past the API's date bound)`,
  );
  for (const c of r.checks) {
    const limit = c.limit ? ` [needs ${c.limit}${c.provisional ? ", provisional" : ""}]` : "";
    const line = `${c.name}: ${printable(c.measured)}${limit}`;
    if (c.passed) display.success(line);
    else display.error(line);
  }
  if (r.content_hash) display.kv("content hash", `${r.content_hash} (stored: ${printable(r.previous_content_hash ?? "none")})`);
  display.kv("result", resultLine(r, confirm));
}

function printNoAdapter(noAdapter: SourceConfigInfo[]): void {
  if (noAdapter.length === 0) return;
  const byKind = new Map<string, number>();
  for (const s of noAdapter) {
    const key = s.entity_type === "venue" ? printable(s.fetch_kind ?? "no kind") : `${s.entity_type} source`;
    byKind.set(key, (byKind.get(key) ?? 0) + 1);
  }
  const parts = [...byKind.entries()].map(([k, n]) => `${k} x${n}`).join(", ");
  display.warn(`no adapter: ${noAdapter.length} source(s) (${parts}). Scripted kinds: ${scriptedKinds().join(", ")}`);
}

// --- CLI wrapper ---

export interface RunOptions extends Selection {
  confirm?: boolean;
  json?: boolean;
}

function liveDeps(env: EnvironmentConfig, opts: RunOptions): RunDeps {
  return {
    client: new APIClient(env),
    fetchText: createFeedFetcher({ allowLoopback: !!opts.allowLoopbackFeeds }),
    importBatch: (items, doConfirm) => processBatch(items, env, doConfirm),
    now: new Date(),
  };
}

/**
 * The command. With --json, stdout carries exactly one JSON document (the
 * batch's own output goes to stderr), and a selection error is that document.
 * Exit code 1 whenever a source failed or errored, or the selection is
 * refused. A selection that only finds sources with no adapter exits 0: it
 * reports them, and nothing failed.
 */
export async function runSourcesRun(
  env: EnvironmentConfig,
  opts: RunOptions,
  makeDeps: (env: EnvironmentConfig, opts: RunOptions) => RunDeps = liveDeps,
): Promise<void> {
  const deps = makeDeps(env, opts);
  const confirm = !!opts.confirm;
  let selected: SelectedSources;
  try {
    selected = await selectSources(deps.client, opts);
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    if (opts.json) process.stdout.write(`${printableJSON({ confirm, error: message })}\n`);
    else display.error(message);
    process.exitCode = 1;
    return;
  }

  const reports: SourceReport[] = [];
  for (const source of selected.run) {
    const report = await refreshSource(source, deps, confirm);
    reports.push(report);
    if (!opts.json) printReport(report, confirm);
  }

  const summary = summarize(reports, selected.noAdapter);
  if (opts.json) {
    const payload = {
      confirm,
      sources: reports,
      no_adapter: selected.noAdapter.map((s) => ({ entity_type: s.entity_type, entity_id: s.entity_id, kind: s.fetch_kind })),
      summary,
    };
    process.stdout.write(`${printableJSON(payload)}\n`);
  } else {
    printNoAdapter(selected.noAdapter);
    display.info(summaryLine(summary, confirm));
  }
  // A failed or errored source needs a person or an agent, so the run says so.
  if (summary.failed > 0 || summary.errors > 0) process.exitCode = 1;
}
