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
import { printable, printableJSON } from "../lib/radio";
import { dayInZone, readEventDate } from "../lib/showTimes";
import { resolveVenueTimezone } from "../lib/timezone";
import { adapterFor, parseRecipe, readFeed, scriptedKinds, FeedError, type FeedEvent, type FeedFetcher } from "../lib/feeds";
import { contentHash } from "../lib/feeds/contentHash";
import { createFeedFetcher } from "../lib/feeds/fetchFeed";
import { processBatch, type BatchResult } from "./batch";
import { resolveVenues } from "./submit-show";
import {
  getSource,
  listStale,
  parseEntity,
  recordFailure,
  recordRefresh,
  MAX_FAILURE_REASON_LENGTH,
  type SourceConfigInfo,
} from "./sources";

/**
 * PROVISIONAL, to be set from the shadow runs: the feed's upcoming events must
 * number at least this share of the venue's stored upcoming shows. The stored
 * count stands in for "the last run's count", which nothing records.
 */
export const MIN_FEED_TO_STORED_RATIO = 0.5;

/** PROVISIONAL, to be set from the shadow runs: upcoming events allowed with no act. */
export const MAX_EVENTS_WITHOUT_LINEUP = 0;

/** The venue fields the runner reads (GET /venues/{id}). */
export interface VenueRow {
  id: number;
  name: string;
  city: string;
  state: string;
  timezone?: string | null;
}

export interface CheckResult {
  name: string;
  passed: boolean;
  /** What was measured, always printed. */
  measured: string;
  /** The bar it was held to, when there is one. */
  limit?: string;
  provisional?: boolean;
}

export type Outcome = "unchanged" | "changed" | "failed" | "error";

export interface SourceReport {
  entity_type: string;
  entity_id: number;
  venue_name: string | null;
  kind: string | null;
  events_seen: number;
  events_kept: number;
  dropped: { feed_excluded: number; other_room: number; undated: number; past: number };
  checks: CheckResult[];
  outcome: Outcome;
  /** Shows the batch would create (dry run) or created (--confirm). */
  shows_created: number;
  /** Shows the batch skipped: already stored, or refused by its own checks. */
  shows_skipped: number;
  /** Shows whose create request failed (--confirm only). */
  show_errors: number;
  content_hash: string | null;
  stamped: boolean;
  failure_recorded: boolean;
  reason?: string;
}

/** A show item in the shape `ph batch` reads. */
export type BatchShowItem = { entity_type: "show" } & Record<string, unknown>;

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
}

export interface SelectedSources {
  run: SourceConfigInfo[];
  /** Sources passed over because their kind has no adapter (or they are not venues). */
  noAdapter: SourceConfigInfo[];
}

function hasAdapter(source: SourceConfigInfo): boolean {
  return source.entity_type === "venue" && adapterFor(source.fetch_kind) !== undefined;
}

/**
 * One source by type and id, or the N stalest venue sources whose kind has an
 * adapter. With --stale, every source passed over on the way to N is returned
 * as noAdapter.
 */
export async function selectSources(client: APIClient, selection: Selection): Promise<SelectedSources> {
  const single = selection.entityType !== undefined || selection.entityId !== undefined;
  if (single === (selection.stale !== undefined)) {
    throw new Error("Give either <entity-type> <entity-id> or --stale <n>, not both and not neither");
  }
  if (single) {
    if (selection.maxFailures !== undefined) throw new Error("--max-failures applies only with --stale");
    if (selection.entityType === undefined || selection.entityId === undefined) {
      throw new Error("Give both <entity-type> and <entity-id>");
    }
    const { entityType, entityId } = parseEntity(selection.entityType, selection.entityId);
    if (entityType !== "venue") throw new Error("Only venue sources are refreshed by script");
    const source = await getSource(client, entityType, String(entityId));
    return hasAdapter(source) ? { run: [source], noAdapter: [] } : { run: [], noAdapter: [source] };
  }

  const n = Number(selection.stale);
  if (!Number.isInteger(n) || n <= 0) throw new Error(`--stale must be a positive integer, got "${selection.stale}"`);
  const all = await listStale(client, { maxFailures: selection.maxFailures });
  const run: SourceConfigInfo[] = [];
  const noAdapter: SourceConfigInfo[] = [];
  for (const source of all) {
    if (run.length >= n) break;
    (hasAdapter(source) ? run : noAdapter).push(source);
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
    dropped: { feed_excluded: 0, other_room: 0, undated: 0, past: 0 },
    checks: [],
    outcome: "failed",
    shows_created: 0,
    shows_skipped: 0,
    show_errors: 0,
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

async function storedUpcomingCount(client: APIClient, id: number): Promise<number> {
  const res = await client.get<{ total?: number }>(`/venues/${id}/shows`, { time_filter: "upcoming", limit: "1" });
  return typeof res.total === "number" ? res.total : 0;
}

/** Room names compared with case and spacing ignored. */
function roomKey(room: string | undefined): string {
  return (room ?? "").trim().replace(/\s+/g, " ").toLowerCase();
}

/**
 * Keep the recipe's room. With no room_name, a feed that files events under
 * more than one room fails: the script cannot tell which room is this venue.
 */
function filterRoom(events: FeedEvent[], roomName: string | undefined): { kept: FeedEvent[]; check: CheckResult } {
  if (roomName !== undefined) {
    const kept = events.filter((e) => roomKey(e.room) === roomKey(roomName));
    return {
      kept,
      check: {
        name: "room",
        passed: true,
        measured: `${kept.length} of ${events.length} events are in room "${roomName}"`,
      },
    };
  }
  const rooms = [...new Set(events.map((e) => e.room).filter((r): r is string => !!r).map(roomKey))];
  return {
    kept: events,
    check: {
      name: "room",
      passed: rooms.length <= 1,
      measured:
        rooms.length <= 1
          ? `${rooms.length === 0 ? "no room named" : "one room"} in the feed`
          : `the feed names ${rooms.length} rooms (${rooms.slice(0, 5).join(", ")}); set fetch_config.room_name`,
    },
  };
}

/** Build the show items `ph batch` reads, at the source's own venue. */
export function batchShowItems(events: FeedEvent[], venue: VenueRow): BatchShowItem[] {
  return events.map((e) => {
    const item: BatchShowItem = {
      entity_type: "show",
      event_date: e.date,
      city: venue.city,
      state: venue.state,
      venues: [{ name: venue.name, city: venue.city, state: venue.state }],
      artists: e.acts.map((a) => (a.setType ? { name: a.name, set_type: a.setType } : { name: a.name })),
    };
    if (e.title) item.title = e.title;
    if (e.doorsAt) item.doors_at = e.doorsAt;
    if (e.musicAt) item.music_at = e.musicAt;
    if (e.price !== undefined) item.price = e.price;
    if (e.doorPrice !== undefined) item.door_price = e.doorPrice;
    if (e.ticketUrl) item.ticket_url = e.ticketUrl;
    if (e.ageRequirement) item.age_requirement = e.ageRequirement;
    return item;
  });
}

function truncateReason(reason: string): string {
  const chars = [...reason];
  return chars.length <= MAX_FAILURE_REASON_LENGTH ? reason : `${chars.slice(0, MAX_FAILURE_REASON_LENGTH - 3).join("")}...`;
}

function failedChecksReason(checks: CheckResult[]): string {
  return checks
    .filter((c) => !c.passed)
    .map((c) => `${c.name}: ${c.measured}${c.limit ? ` (needs ${c.limit})` : ""}`)
    .join("; ");
}

/**
 * Refresh one source. Feed and recipe failures (FeedError, failed checks) are
 * the source's and, with --confirm, are recorded against it. A failure of our
 * own API is reported as "error" and records nothing.
 */
export async function refreshSource(source: SourceConfigInfo, deps: RunDeps, confirm: boolean): Promise<SourceReport> {
  const report = blankReport(source);
  const label = `scripted refresh (${source.fetch_kind ?? "no kind"})`;
  const fail = async (reason: string): Promise<SourceReport> => {
    report.outcome = "failed";
    report.reason = truncateReason(`${label}: ${reason}`);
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
    const adapter = adapterFor(source.fetch_kind);
    if (!adapter || source.entity_type !== "venue") throw new FeedError("no adapter for this source");
    const recipe = parseRecipe(source.fetch_config);
    const venue = await getVenue(deps.client, source.entity_id);
    report.venue_name = venue.name;
    const zone = resolveVenueTimezone(venue.state, venue.timezone ?? undefined);
    const today = dayInZone(deps.now.getTime(), zone);

    const { events, pages } = await readFeed(adapter, recipe, today, deps.fetchText);
    report.events_seen = events.length;
    report.checks.push({ name: "fetch", passed: true, measured: `${events.length} events on ${pages} page(s)` });

    const listed = events.filter((e) => !e.feedExcluded);
    report.dropped.feed_excluded = events.length - listed.length;

    const room = filterRoom(listed, recipe.roomName);
    report.dropped.other_room = listed.length - room.kept.length;
    report.checks.push(room.check);

    const dated = room.kept.filter((e) => e.date !== null);
    report.dropped.undated = room.kept.length - dated.length;
    const unreadable = dated.filter((e) => readEventDate(e.date, zone)?.kind !== "day");
    report.checks.push({
      name: "dates",
      passed: unreadable.length === 0,
      measured:
        unreadable.length === 0
          ? `every date of ${dated.length} reads as a day`
          : `${unreadable.length} of ${dated.length} dates do not read as a day (first: "${printable(String(unreadable[0].date)).slice(0, 40)}")`,
    });
    // Past events are dropped, not failed: feeds commonly keep tonight's and
    // recent events listed, and those are not a broken feed. Today counts.
    const upcoming = dated.filter((e) => !unreadable.includes(e) && (e.date as string) >= today);
    report.dropped.past = dated.length - unreadable.length - upcoming.length;
    report.events_kept = upcoming.length;

    const noLineup = upcoming.filter((e) => e.acts.length === 0).length;
    report.checks.push({
      name: "lineup",
      passed: noLineup <= MAX_EVENTS_WITHOUT_LINEUP,
      measured: `${noLineup} of ${upcoming.length} upcoming events have no act`,
      limit: `at most ${MAX_EVENTS_WITHOUT_LINEUP}`,
      provisional: true,
    });

    const [resolved] = await resolveVenues(deps.client, [{ name: venue.name, city: venue.city, state: venue.state }]);
    const resolvesHere = resolved?.id === venue.id;
    report.checks.push({
      name: "venue",
      passed: resolvesHere,
      measured: resolvesHere
        ? `"${venue.name}" resolves to venue ${venue.id}`
        : resolved?.id !== undefined
          ? `"${venue.name}" resolves to venue ${resolved.id} ("${resolved.name}"), not ${venue.id}`
          : `"${venue.name}" does not resolve to any venue`,
    });

    const stored = await storedUpcomingCount(deps.client, venue.id);
    const needed = stored * MIN_FEED_TO_STORED_RATIO;
    report.checks.push({
      name: "count",
      passed: upcoming.length >= needed,
      measured: `${upcoming.length} upcoming in the feed; ${stored} upcoming stored (proxy for the last run)`,
      limit: `at least ${MIN_FEED_TO_STORED_RATIO} x stored = ${needed}`,
      provisional: true,
    });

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
      const result = await deps.importBatch(items, confirm);
      report.shows_created = result.totalCreated;
      report.shows_skipped = result.totalSkipped;
      report.show_errors = result.totalErrors;
    }
    if (confirm) {
      if (report.show_errors > 0) {
        return await fail(
          `import: ${report.show_errors} of ${items.length} shows failed to create (${report.shows_created} created); not stamped`,
        );
      }
      await recordRefresh(deps.client, source.entity_type, String(source.entity_id), hash);
      report.stamped = true;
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

export function summaryLine(summary: RunSummary, confirm: boolean): string {
  const shows = confirm ? `${summary.shows_created} shows created` : `${summary.shows_created} shows would be created`;
  return (
    `${summary.sources} source(s) run: ${summary.unchanged} unchanged, ${summary.changed} changed (${shows}), ` +
    `${summary.failed} failed, ${summary.errors} errors; ${summary.no_adapter} skipped with no adapter` +
    (confirm ? "" : ". Dry run: nothing was written")
  );
}

function resultLine(r: SourceReport, confirm: boolean): string {
  switch (r.outcome) {
    case "unchanged":
      return confirm ? "unchanged; refresh stamped" : "unchanged (--confirm would stamp the refresh)";
    case "changed":
      return confirm
        ? `created ${r.shows_created}, skipped ${r.shows_skipped}; refresh stamped`
        : `would create ${r.shows_created}, skip ${r.shows_skipped} (already stored or refused by ph batch)`;
    case "failed":
      return `failed: ${printable(r.reason ?? "")}${r.failure_recorded ? " (failure recorded)" : confirm ? "" : " (--confirm would record it)"}`;
    case "error":
      return `error, nothing recorded: ${printable(r.reason ?? "")}`;
  }
}

function printReport(r: SourceReport, confirm: boolean): void {
  const name = r.venue_name ? ` ${printable(r.venue_name)}` : "";
  display.header(`${r.entity_type} ${r.entity_id}${name} (${printable(r.kind ?? "no kind")})`);
  const d = r.dropped;
  display.kv(
    "events",
    `seen ${r.events_seen}, kept ${r.events_kept} (dropped: ${d.feed_excluded} off in the feed, ${d.other_room} other room, ${d.undated} undated, ${d.past} past)`,
  );
  for (const c of r.checks) {
    const limit = c.limit ? ` [needs ${c.limit}${c.provisional ? ", provisional" : ""}]` : "";
    const line = `${c.name}: ${printable(c.measured)}${limit}`;
    if (c.passed) display.success(line);
    else display.error(line);
  }
  if (r.content_hash) display.kv("content hash", r.content_hash);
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
  display.warn(`no adapter, skipped: ${noAdapter.length} source(s) (${parts}). Scripted kinds: ${scriptedKinds().join(", ")}`);
}

// --- CLI wrapper ---

export interface RunOptions extends Selection {
  confirm?: boolean;
  json?: boolean;
  allowLoopbackFeeds?: boolean;
}

export async function runSourcesRun(env: EnvironmentConfig, opts: RunOptions): Promise<void> {
  const client = new APIClient(env);
  const confirm = !!opts.confirm;
  let selected: SelectedSources;
  try {
    selected = await selectSources(client, opts);
  } catch (err) {
    display.error(err instanceof Error ? err.message : String(err));
    process.exitCode = 1;
    return;
  }

  const deps: RunDeps = {
    client,
    fetchText: createFeedFetcher({ allowLoopback: !!opts.allowLoopbackFeeds }),
    importBatch: (items, doConfirm) => processBatch(items, env, doConfirm),
    now: new Date(),
  };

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
