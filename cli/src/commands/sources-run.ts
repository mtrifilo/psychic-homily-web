/**
 * `ph sources run`: check venue sources against their stored recipe by script.
 *
 * It detects change and never imports: it never creates, edits or hides a
 * show, artist or venue. It fetches each feed, checks it, and compares its
 * upcoming events with the event list the source's last stamp recorded,
 * naming the events that are new, changed or gone. The only writes it can
 * make are to the source's own row: a refresh stamp (the content hash and the
 * event list) or a failure record.
 *
 * Without --confirm or --mark-refreshed it writes nothing. With --confirm an
 * unchanged source is stamped with its hash and event list and a failing one
 * has its failure recorded; a changed source is left unstamped, so it stays
 * stale for an agent's refresh. After that refresh, --mark-refreshed <hash>
 * stamps one source, with its event list, when its feed passes the checks and
 * still hashes to the hash the agent refreshed against.
 */
import { APIClient, APIError } from "../lib/api";
import type { EnvironmentConfig } from "../lib/types";
import * as display from "../lib/display";
import { showEventDateBound } from "../lib/dateBound";
import { findVenue } from "../lib/venueMatch";
import { printable, printableJSON } from "../lib/radio";
import { dayInZone } from "../lib/showTimes";
import { resolveVenueTimezone } from "../lib/timezone";
import { venueZones } from "../lib/venueZone";
import { adapterFor, parseRecipe, readFeed, recipeRoomNames, scriptedKinds, FeedError, type ContextFeedAdapter, type FeedEvent, type FeedFetcher, type FeedRun } from "../lib/feeds";
import { contentHash } from "../lib/feeds/contentHash";
import { compareEvents, eventEntries, hasChanges, MAX_STORED_EVENTS, type EventChanges } from "../lib/feeds/eventList";
import { createFeedFetcher, shareFeedFetches } from "../lib/feeds/fetchFeed";
import { countCheck, roomMoveCheck, screenEvents, upcomingCheck, type CheckResult, type DateWindow, type DroppedCounts } from "../lib/feeds/screen";
import {
  getSource,
  listStale,
  parseEntity,
  recordFailure,
  recordRefresh,
  truncateFailureReason,
  type SourceConfigInfo,
  type SourceDetail,
} from "./sources";

export type Outcome = "unchanged" | "changed" | "failed" | "error";

/**
 * What a run may write. "dry-run": nothing. "confirm": an unchanged source's
 * stamp or a failing source's failure record. "mark-refreshed": one source's
 * stamp after an agent has refreshed it, only while the feed's upcoming
 * events still hash to expectedHash, so events the agent never read are not
 * stamped as reviewed. The hash does not name the source: every empty feed
 * hashes alike.
 */
export type WriteMode =
  | { kind: "dry-run" }
  | { kind: "confirm" }
  | { kind: "mark-refreshed"; expectedHash: string };

const CONTENT_HASH_FORMAT = /^[0-9a-f]{64}$/;

export interface SourceReport {
  entity_type: string;
  entity_id: number;
  venue_name: string | null;
  kind: string | null;
  events_seen: number;
  events_kept: number;
  dropped: DroppedCounts;
  checks: CheckResult[];
  /** "changed": events are new, changed or gone since the last stamp; unless stamped, the source needs an agent refresh. */
  outcome: Outcome;
  /**
   * What the upcoming events were compared with: the stored event list, or,
   * for a source whose last stamp recorded none, the stored content hash.
   * Null when the run ended before comparing.
   */
  compared_with: "event list" | "content hash" | null;
  /** The comparison with the stored event list; null unless compared_with is "event list". */
  event_changes: EventChanges | null;
  /** The hash stored by the last stamped refresh. */
  previous_content_hash: string | null;
  /** The fingerprint --mark-refreshed matches: the hash of the upcoming events. */
  content_hash: string | null;
  stamped: boolean;
  failure_recorded: boolean;
  reason?: string;
}

export interface RunDeps {
  client: APIClient;
  fetchText: FeedFetcher;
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

export interface WriteFlags {
  confirm?: boolean;
  /** The content hash the agent refreshed against. */
  markRefreshed?: string;
  stale?: string;
}

/** The write mode the flags ask for. --mark-refreshed names one source and stands alone. */
export function writeMode(flags: WriteFlags): WriteMode {
  if (flags.markRefreshed === undefined) return { kind: flags.confirm ? "confirm" : "dry-run" };
  if (flags.stale !== undefined) throw new Error("--mark-refreshed needs one named source, not --stale");
  if (flags.confirm) throw new Error("--mark-refreshed writes on its own; drop --confirm");
  const expectedHash = flags.markRefreshed.trim().toLowerCase();
  if (!CONTENT_HASH_FORMAT.test(expectedHash)) {
    throw new Error("--mark-refreshed takes the 64-character content hash the refresh was made against (content_hash in the run report)");
  }
  return { kind: "mark-refreshed", expectedHash };
}

export interface SelectedSources {
  /**
   * One named source is read by the source read route and carries its stored
   * event list; --stale rows come from the list route, and checkSource reads
   * each one's list when it checks it.
   */
  run: SourceConfigInfo[];
  /** Sources the script cannot check: their kind has no adapter, or they are not venues. */
  noAdapter: SourceConfigInfo[];
}

/** The adapter that reads this source's feed, or undefined: only venue sources are scripted. */
function adapterForSource(source: SourceConfigInfo): ContextFeedAdapter | undefined {
  return source.entity_type === "venue" ? adapterFor(source.fetch_kind) : undefined;
}

/**
 * One source by type and id, or the N stalest venue sources whose kind has an
 * adapter. With --stale, noAdapter is every registered source the script
 * cannot check, whatever N is.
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
    if (entityType !== "venue") throw new Error("Only venue sources are checked by script");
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
    compared_with: null,
    event_changes: null,
    previous_content_hash: source.last_content_hash,
    content_hash: null,
    stamped: false,
    failure_recorded: false,
  };
}

/** The venue fields a run reads (from GET /venues/{id}). */
export interface VenueRow {
  id: number;
  name: string;
  city: string;
  state: string;
  country?: string;
  timezone?: string | null;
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
 * The upcoming and count checks' measure of what is stored. A response
 * without a usable total is our API's error, not a zero: reading it as zero
 * would pass every count check and let an empty feed through.
 */
async function storedUpcomingCount(client: APIClient, id: number): Promise<number> {
  const res = await client.get<{ total?: unknown }>(`/venues/${id}/shows`, { time_filter: "upcoming", limit: "1" });
  if (typeof res.total !== "number" || !Number.isInteger(res.total) || res.total < 0) {
    throw new Error(`GET /venues/${id}/shows gave no usable total, so the count check cannot run`);
  }
  return res.total;
}

/**
 * `ph batch`, which an agent's refresh imports through, finds a venue by name
 * and place, so the source's venue must resolve, by that same match, to itself
 * rather than to a twin of it. A failed search throws (our API's error)
 * instead of reading as "no such venue".
 */
async function venueCheck(client: APIClient, venue: VenueRow): Promise<CheckResult> {
  const { venue: resolved } = await findVenue(client, venue);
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
 * Check one source. A row with no last_events key (from the list route) is
 * read again by the read route once its checks pass, or before they are
 * judged when the room filter dropped upcoming events; that read failing
 * once its checks pass is this source's "error", not the run's. A stored
 * event that would read as gone but turns up in a room the recipe does not
 * list fails the room check (roomMoveCheck), so it is never reported gone.
 * A read route that still answers with
 * no last_events key is a server that does not store lists: the source is
 * compared by its content hash and stamped without a list, which that
 * server's refresh route would refuse. With a stored event list,
 * the feed's upcoming events are compared with it (see compareEvents): an
 * event that has passed since the stamp changes nothing. With none stored
 * (the source was last stamped without one), the content hash is compared.
 * Outcomes:
 *  - "unchanged": the checks pass, and no event is new, changed or gone; or,
 *    with no stored list, the upcoming events hash to the stored hash or the
 *    feed has no upcoming event and none is stored. "confirm" stamps the
 *    refresh with the hash and the event list.
 *  - "changed": the checks pass and the comparison differs. Nothing is
 *    stamped, so the source stays stale until an agent refreshes it.
 *  - "failed": a FeedError (the recipe, the feed, or the path to it,
 *    including this machine's own DNS or network, the source's venue no
 *    longer existing, a 404 from our API, and a feed with more upcoming
 *    events than a stored list holds) or a failed check. "confirm" records
 *    the failure.
 *  - "error", recorded nowhere: any other failure of our own API (the venue
 *    lookup other than a 404, the venue search, the stored count, the
 *    source's read, or a write).
 * "mark-refreshed" stamps an unchanged or changed source with its current
 * hash and event list only when that hash is the expected one, and never
 * records a failure. Writes go only to the source's own row.
 */
export async function checkSource(source: SourceDetail, deps: RunDeps, mode: WriteMode): Promise<SourceReport> {
  return checkAndRead(source, scriptedFeed(source, deps.fetchText), deps, mode, () => {});
}

/** Where a check gets a source's events. Everything after that is the same for each. */
interface EventOrigin {
  /** How a failure names the check. */
  label: string;
  /** What the check needs of the source's recipe, read before anything else. Throws FeedError when the recipe does not give it. */
  open(): { roomNames?: string[]; read(run: FeedRun): Promise<{ events: FeedEvent[]; measured: string }> };
}

/** The source's own feed, read by the adapter of its kind. */
function scriptedFeed(source: SourceConfigInfo, fetchText: FeedFetcher): EventOrigin {
  return {
    label: `scripted check (${source.fetch_kind ?? "no kind"})`,
    open() {
      const adapter = adapterForSource(source);
      if (!adapter) throw new FeedError("no adapter for this source");
      const recipe = parseRecipe(source.fetch_config);
      return {
        roomNames: recipe.roomNames,
        async read(run) {
          const { events, pages } = await readFeed(adapter, recipe, run, fetchText);
          return { events, measured: `${events.length} events on ${pages} page(s)` };
        },
      };
    },
  };
}

/** Events read beforehand. Of the recipe only room_name counts: the rest says how to fetch, and may be a shape no script reads. */
function preparedEvents(source: SourceConfigInfo, events: FeedEvent[]): EventOrigin {
  return {
    label: "prepared list",
    open() {
      return {
        roomNames: recipeRoomNames(source.fetch_config),
        read: async () => ({ events, measured: `${events.length} events in the prepared list` }),
      };
    },
  };
}

/** The events a check read, and what it read them for. */
export interface SourceRead {
  venue: VenueRow;
  /** The zone the events were read in: the America/Phoenix default when `noZone` is set. */
  zone: string;
  /** Why no zone is known for the venue. A clock read from an instant is then no clock of the venue's. */
  noZone?: string;
  window: DateWindow;
  roomNames?: string[];
  /** Every event the feed gave. */
  events: FeedEvent[];
  /** The ones the content hash covers. */
  upcoming: FeedEvent[];
}

/**
 * Check a source as checkSource's dry run does and hand back the events it
 * read, so an import works from exactly the events that passed. `read` is
 * absent when any check failed. With `prepared` it checks those events and
 * fetches no feed, so the source's kind needs no adapter.
 */
export async function readCheckedSource(source: SourceDetail, deps: RunDeps, prepared?: FeedEvent[]): Promise<{ report: SourceReport; read?: SourceRead }> {
  let read: SourceRead | undefined;
  const origin = prepared ? preparedEvents(source, prepared) : scriptedFeed(source, deps.fetchText);
  const report = await checkAndRead(source, origin, deps, { kind: "dry-run" }, (r) => void (read = r));
  const passed = report.outcome === "changed" || report.outcome === "unchanged";
  return passed && read ? { report, read } : { report };
}

async function checkAndRead(
  source: SourceDetail,
  origin: EventOrigin,
  deps: RunDeps,
  mode: WriteMode,
  onRead: (read: SourceRead) => void,
): Promise<SourceReport> {
  const report = blankReport(source);
  const fail = async (reason: string): Promise<SourceReport> => {
    report.outcome = "failed";
    report.reason = truncateFailureReason(`${origin.label}: ${reason}`);
    if (mode.kind === "confirm") {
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
    const { roomNames, read } = origin.open();
    const row = await getVenue(deps.client, source.entity_id);
    report.venue_name = row.name;
    // The feed is read in the zone `ph batch` and `ph venue apply` write its
    // shows in. Without a known one the default dates the events for the checks,
    // and no import is made of them (noZone).
    const known = await venueZones(deps.client)(row);
    const venue = { ...row, timezone: known.timezone };
    const zone = known.timezone ?? resolveVenueTimezone();
    const today = dayInZone(deps.now.getTime(), zone);
    const boundDay = dayInZone(showEventDateBound(deps.now).getTime(), zone);
    const window = { today, boundDay };

    const { events, measured } = await read({ window, zone });
    report.events_seen = events.length;
    report.checks.push({ name: "fetch", passed: true, measured });

    const { upcoming, otherRoomUpcoming, dropped, checks } = screenEvents(events, roomNames, zone, window);
    onRead({ venue, zone, ...(known.timezone === undefined ? { noZone: known.why } : {}), window, roomNames, events, upcoming });
    report.dropped = dropped;
    report.events_kept = upcoming.length;
    report.checks.push(...checks);
    const stored = await storedUpcomingCount(deps.client, venue.id);
    report.checks.push(upcomingCheck(upcoming.length, events.length, stored));
    report.checks.push(await venueCheck(deps.client, venue));
    report.checks.push(countCheck(upcoming.length, stored));

    let sourceRow: SourceDetail | undefined;
    const readLastStamp = async (): Promise<SourceDetail> =>
      (sourceRow ??= "last_events" in source ? source : await getSource(deps.client, source.entity_type, String(source.entity_id)));
    const entries = eventEntries(upcoming);
    let roomMoveJudged = false;
    const judgeRoomMove = (row: SourceDetail): void => {
      roomMoveJudged = true;
      const storedList = row.last_events ?? null;
      if (storedList === null || otherRoomUpcoming.length === 0) return;
      report.checks = report.checks.map((c) => (c.name === "room" ? roomMoveCheck(c, upcoming, otherRoomUpcoming, storedList, today) : c));
    };
    // The room move is judged on the first stored list read. That read is
    // tried before the checks are judged, so the room check can name a
    // renamed room even when the events it took away fail another check too;
    // if it fails, the checks are judged without the room move, and the room
    // move is judged on the read made once they pass.
    if (otherRoomUpcoming.length > 0) {
      const row = await readLastStamp().catch(() => undefined);
      if (row !== undefined) judgeRoomMove(row);
    }

    if (report.checks.some((c) => !c.passed)) return await fail(failedChecksReason(report.checks));
    if (upcoming.length > MAX_STORED_EVENTS) {
      throw new FeedError(`the feed has ${upcoming.length} upcoming events; a source's stored event list holds at most ${MAX_STORED_EVENTS}`);
    }

    const lastStamp = await readLastStamp();
    if (!roomMoveJudged) {
      judgeRoomMove(lastStamp);
      if (report.checks.some((c) => !c.passed)) return await fail(failedChecksReason(report.checks));
    }
    const serverStoresLists = "last_events" in lastStamp;
    const storedList = lastStamp.last_events ?? null;
    report.previous_content_hash = lastStamp.last_content_hash;
    const hash = contentHash(upcoming);
    report.content_hash = hash;
    if (storedList !== null) {
      report.compared_with = "event list";
      report.event_changes = compareEvents(entries, storedList, today);
      report.outcome = hasChanges(report.event_changes) ? "changed" : "unchanged";
    } else {
      report.compared_with = "content hash";
      // The checks passed, so an empty feed here means nothing upcoming is stored either.
      report.outcome = upcoming.length === 0 || hash === lastStamp.last_content_hash ? "unchanged" : "changed";
    }
    if (mode.kind === "mark-refreshed" && hash !== mode.expectedHash) {
      report.reason =
        `the upcoming events now hash to ${hash}, not ${mode.expectedHash}: the feed changed, or the venue's day (now ${today}) ` +
        "moved on since that hash was taken; re-read the feed with its recipe, import anything new, then rerun this source " +
        "without --mark-refreshed and mark it with the content_hash it reports";
    }
    const stamp = mode.kind === "confirm" ? report.outcome === "unchanged" : mode.kind === "mark-refreshed" && hash === mode.expectedHash;
    if (stamp) {
      await recordRefresh(deps.client, source.entity_type, String(source.entity_id), hash, serverStoresLists ? entries : undefined);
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

// --- Shared feeds ---

/** One fixed run date for grouping: an adapter that dates its first request then dates every source's alike. */
const PLAN_RUN_DATE = "2000-01-01";

/**
 * The fetcher each selected source (by index) is checked with. Sources on one
 * operator's calendar share a feed: those whose first requests match, the run
 * date aside, share one shareFeedFetches cache, so each request URL is sent
 * once, and each source still filters, hashes and checks the answer on its
 * own. The cache is keyed by the real request URL, so group members whose
 * dated requests differ (venues whose local dates differ, as across time
 * zones near midnight) fetch separately. A group's cache is released once its
 * last source has been handed it, so a run holds only the bodies of groups
 * still in progress. A source whose request no other selected source shares,
 * or whose recipe does not parse (its check fails on that), fetches directly,
 * exactly as a single-source run does.
 *
 * The returned function hands out fetchers and releases caches as it goes:
 * call it exactly once per index, in ascending order, checking one source at a
 * time. Any other call throws rather than silently losing the sharing.
 */
export function sharedFetchPlan(sources: SourceConfigInfo[], fetchText: FeedFetcher): (index: number) => FeedFetcher {
  const keys = sources.map((s) => {
    const adapter = adapterForSource(s);
    if (!adapter) return undefined;
    try {
      return adapter.firstUrl(parseRecipe(s.fetch_config), PLAN_RUN_DATE);
    } catch {
      return undefined;
    }
  });
  const uses = new Map<string, number>();
  const lastUse = new Map<string, number>();
  keys.forEach((key, i) => {
    if (key === undefined) return;
    uses.set(key, (uses.get(key) ?? 0) + 1);
    lastUse.set(key, i);
  });
  const open = new Map<string, FeedFetcher>();
  let next = 0;
  return (index) => {
    if (index !== next || index >= sources.length) {
      throw new Error(`sharedFetchPlan: asked for source ${index}, expected ${next} of ${sources.length}`);
    }
    next++;
    const key = keys[index];
    if (key === undefined || (uses.get(key) ?? 0) < 2) return fetchText;
    let shared = open.get(key);
    if (shared === undefined) {
      shared = shareFeedFetches(fetchText);
      open.set(key, shared);
    }
    if (lastUse.get(key) === index) open.delete(key);
    return shared;
  };
}

// --- Reporting ---

export interface RunSummary {
  sources: number;
  unchanged: number;
  changed: number;
  failed: number;
  errors: number;
  no_adapter: number;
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
  };
}

/** One line for the whole run. */
export function summaryLine(summary: RunSummary, mode: WriteMode): string {
  // A marked source has had its agent refresh already.
  const changed = mode.kind === "mark-refreshed" ? "changed" : "changed (needs an agent refresh)";
  return (
    `${summary.sources} source(s) run: ${summary.unchanged} unchanged, ${summary.changed} ${changed}, ` +
    `${summary.failed} failed, ${summary.errors} errors; ${summary.no_adapter} registered source(s) with no adapter` +
    (mode.kind === "dry-run" ? ". Dry run: nothing was written" : "")
  );
}

function resultLine(r: SourceReport, mode: WriteMode): string {
  const reason = printable(r.reason ?? "");
  if (mode.kind === "mark-refreshed" && r.outcome !== "error") {
    if (r.stamped) return `${r.outcome === "changed" ? "changed since the last stamp" : "unchanged"}; refresh marked`;
    return `${r.outcome}: not marked refreshed: ${reason}`;
  }
  switch (r.outcome) {
    case "unchanged":
      return mode.kind === "confirm" ? "unchanged; refresh stamped" : "unchanged (--confirm would stamp the refresh)";
    case "changed":
      return "changed: needs an agent refresh (nothing stamped)";
    case "failed":
      return `failed: ${reason}${r.failure_recorded ? " (failure recorded)" : mode.kind === "confirm" ? "" : " (--confirm would record it)"}`;
    case "error":
      return `error, nothing recorded: ${reason}`;
  }
}

function printReport(r: SourceReport, mode: WriteMode): void {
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
  for (const line of changeLines(r)) display.kv("changes", line);
  display.kv("result", resultLine(r, mode));
}

/** What the comparison found, for the text report; empty when the run ended before comparing. */
export function changeLines(r: SourceReport): string[] {
  if (r.compared_with === "content hash") return ["no stored event list; compared by content hash"];
  const c = r.event_changes;
  if (c === null) return [];
  const lines = [`${c.new.count} new, ${c.changed.count} changed, ${c.gone.count} gone since the last stamp`];
  for (const [label, group] of [["new", c.new], ["changed", c.changed], ["gone", c.gone]] as const) {
    if (group.count === 0) continue;
    const sample = group.sample.map((e) => `${printable(e.date)} ${printable(e.title || "(no title)")}`).join("; ");
    const more = group.count > group.sample.length ? `; and ${group.count - group.sample.length} more` : "";
    lines.push(`  ${label}: ${sample}${more}`);
  }
  return lines;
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
  /** The content hash the agent refreshed against. */
  markRefreshed?: string;
  json?: boolean;
}

function liveDeps(env: EnvironmentConfig, opts: RunOptions): RunDeps {
  return {
    client: new APIClient(env),
    fetchText: createFeedFetcher({ allowLoopback: !!opts.allowLoopbackFeeds }),
    now: new Date(),
  };
}

/**
 * The command. With --json, stdout carries exactly one JSON document, and a
 * refused selection or flag combination is that document. Exit code 1
 * whenever a source failed or errored, the selection is refused, or
 * --mark-refreshed stamped nothing. A changed source exits 0: it needs an
 * agent refresh, not a repair. Otherwise a selection that only finds sources
 * with no adapter exits 0: it reports them, and nothing failed.
 */
export async function runSourcesRun(
  env: EnvironmentConfig,
  opts: RunOptions,
  makeDeps: (env: EnvironmentConfig, opts: RunOptions) => RunDeps = liveDeps,
): Promise<void> {
  const deps = makeDeps(env, opts);
  const confirm = !!opts.confirm;
  /** The hash a --mark-refreshed run was asked to match, or null; each report's `stamped` says whether it was marked. */
  const markRefreshedAgainst = opts.markRefreshed ?? null;
  let mode: WriteMode;
  let selected: SelectedSources;
  try {
    mode = writeMode(opts);
    selected = await selectSources(deps.client, opts);
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    if (opts.json) process.stdout.write(`${printableJSON({ confirm, mark_refreshed_against: markRefreshedAgainst, error: message })}\n`);
    else display.error(message);
    process.exitCode = 1;
    return;
  }

  const fetcherFor = sharedFetchPlan(selected.run, deps.fetchText);
  const reports: SourceReport[] = [];
  for (const [i, source] of selected.run.entries()) {
    const report = await checkSource(source, { ...deps, fetchText: fetcherFor(i) }, mode);
    reports.push(report);
    if (!opts.json) printReport(report, mode);
  }

  const summary = summarize(reports, selected.noAdapter);
  const notMarkable =
    mode.kind === "mark-refreshed" && selected.run.length === 0
      ? "not marked: this source's kind has no adapter; stamp it with ph sources refresh"
      : undefined;
  if (opts.json) {
    const payload = {
      confirm,
      mark_refreshed_against: markRefreshedAgainst,
      sources: reports,
      no_adapter: selected.noAdapter.map((s) => ({ entity_type: s.entity_type, entity_id: s.entity_id, kind: s.fetch_kind })),
      summary,
      ...(notMarkable ? { error: notMarkable } : {}),
    };
    process.stdout.write(`${printableJSON(payload)}\n`);
  } else {
    printNoAdapter(selected.noAdapter);
    display.info(summaryLine(summary, mode));
    if (notMarkable) display.error(notMarkable);
  }
  // A failed or errored source needs a person or an agent, so the run says so.
  if (summary.failed > 0 || summary.errors > 0) process.exitCode = 1;
  if (mode.kind === "mark-refreshed" && !reports.some((r) => r.stamped)) process.exitCode = 1;
}
