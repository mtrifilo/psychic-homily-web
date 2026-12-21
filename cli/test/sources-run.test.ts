import { afterEach, beforeEach, describe, test, expect, mock, spyOn } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import {
  refreshSource,
  runSourcesRun,
  selectSources,
  summarize,
  summaryLine,
  type RunDeps,
} from "../src/commands/sources-run";
import type { EnvironmentConfig } from "../src/lib/types";
import { batchShowItems, type BatchShowItem, type VenueRow } from "../src/lib/feeds/batchItems";
import { MIN_FEED_TO_STORED_RATIO } from "../src/lib/feeds/screen";
import type { SourceConfigInfo } from "../src/commands/sources";
import type { BatchResult } from "../src/commands/batch";
import { APIClient, APIError } from "../src/lib/api";
import { FeedError, type FeedFetcher } from "../src/lib/feeds/types";
import { tribeEventsRestAdapter } from "../src/lib/feeds/tribeEventsRest";
import { contentHash } from "../src/lib/feeds/contentHash";

function fixture(name: string): string {
  return readFileSync(join(import.meta.dir, "fixtures", "feeds", name), "utf8");
}

const AEG_URL = "https://aegwebprod.blob.core.windows.net/json/events/10/events.json";
const TRIBE_URL = "https://www.birchmere.com/wp-json/tribe/events/v1/events?per_page=50&start_date=2026-12-20";

const AEG_VENUE: VenueRow = { id: 1486, name: "Texas Trust CU Theatre", city: "Grand Prairie", state: "TX", timezone: "America/Chicago" };
const TRIBE_VENUE: VenueRow = { id: 1858, name: "The Birchmere", city: "Alexandria", state: "VA", timezone: "America/New_York" };

function source(overrides: Partial<SourceConfigInfo> = {}): SourceConfigInfo {
  return {
    id: 1,
    entity_type: "venue",
    entity_id: AEG_VENUE.id,
    source_url: AEG_URL,
    last_refreshed_at: null,
    last_content_hash: null,
    consecutive_failures: 0,
    fetch_kind: "aeg-json",
    fetch_config: { fetch: [{ url: AEG_URL, method: "GET", notes: "prose the script ignores" }], parse: { acts: "prose" } },
    recipe_checked_at: null,
    last_failure_reason: null,
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-01T00:00:00Z",
    ...overrides,
  };
}

interface World {
  venue?: VenueRow | "missing" | "broken";
  /** Venues the name search returns; defaults to the venue itself. */
  searchHits?: Array<{ id: number; name: string }>;
  storedUpcoming?: number;
  /** Replaces the stored-count response body. */
  storedBody?: unknown;
  /** The venue search answers 500. */
  searchBroken?: boolean;
  /** POST /admin/sources/refresh answers 500. */
  refreshBroken?: boolean;
}

function mockClient(world: World) {
  const venue = world.venue ?? AEG_VENUE;
  const writes: Array<{ method: string; path: string; body: unknown }> = [];
  const client = {
    get: mock(async (path: string) => {
      if (path === "/venues/search") {
        if (world.searchBroken) throw new APIError(500, undefined, "search failed");
        const hits = world.searchHits ?? (typeof venue === "object" ? [{ id: venue.id, name: venue.name }] : []);
        return { venues: hits };
      }
      if (/^\/venues\/\d+\/shows$/.test(path)) return world.storedBody ?? { total: world.storedUpcoming ?? 0 };
      if (path === "/admin/sources/venue/1486") return source();
      if (/^\/venues\/\d+$/.test(path)) {
        if (venue === "missing") throw new APIError(404, undefined, "Venue not found");
        if (venue === "broken") throw new APIError(500, undefined, "Failed to fetch venue");
        return venue;
      }
      throw new Error(`unexpected GET ${path}`);
    }),
    post: mock(async (path: string, body: unknown) => {
      if (world.refreshBroken && path === "/admin/sources/refresh") throw new APIError(500, undefined, "stamp failed");
      writes.push({ method: "POST", path, body });
      return { ...source(), consecutive_failures: 1 };
    }),
    put: mock(async (path: string, body: unknown) => {
      writes.push({ method: "PUT", path, body });
      return source();
    }),
  } as unknown as APIClient;
  return { client, writes };
}

function batchResult(created: number, skipped = 0, errors = 0): BatchResult {
  return {
    groups: [],
    totalProcessed: created + skipped + errors,
    totalCreated: created,
    totalUpdated: 0,
    totalSkipped: skipped,
    totalErrors: errors,
    totalBackfillErrors: 0,
  };
}

function deps(
  world: World,
  options: { bodies?: Record<string, string>; fetchError?: string; result?: BatchResult; now?: string } = {},
) {
  const { client, writes } = mockClient(world);
  const imports: Array<{ items: BatchShowItem[]; confirm: boolean }> = [];
  const fetchText: FeedFetcher = async (url) => {
    if (options.fetchError) throw new FeedError(options.fetchError);
    const body = (options.bodies ?? { [AEG_URL]: fixture("aeg-json-venue-1486.json") })[url];
    if (body === undefined) throw new Error(`unrecorded URL ${url}`);
    return { body, url };
  };
  const d: RunDeps = {
    client,
    fetchText,
    importBatch: async (items, confirm) => {
      imports.push({ items, confirm });
      return options.result ?? batchResult(items.length);
    },
    now: new Date(options.now ?? "2026-12-25T18:00:00Z"),
  };
  return { deps: d, writes, imports };
}

describe("refreshSource: dry run writes nothing", () => {
  test("a changed source dry-runs its batch through the ph batch path and writes nothing", async () => {
    const { deps: d, writes, imports } = deps({ storedUpcoming: 4 }, { result: batchResult(3, 2) });
    const r = await refreshSource(source(), d, false);

    expect(writes).toEqual([]);
    expect(imports).toHaveLength(1);
    expect(imports[0].confirm).toBe(false);
    expect(r.outcome).toBe("changed");
    expect(r.venue_name).toBe("Texas Trust CU Theatre");
    expect(r.events_seen).toBe(6);
    // 2026-12-21 is before the pinned 2026-12-25 run date.
    expect(r.dropped.past).toBe(1);
    expect(r.events_kept).toBe(5);
    expect(r.shows_created).toBe(3);
    expect(r.shows_skipped).toBe(2);
    expect(r.stamped).toBe(false);
    expect(r.failure_recorded).toBe(false);
    expect(r.content_hash).toMatch(/^[0-9a-f]{64}$/);
    expect(r.checks.map((c) => [c.name, c.passed])).toEqual([
      ["fetch", true],
      ["room", true],
      ["dates", true],
      ["upcoming", true],
      ["lineup", true],
      ["venue", true],
      ["count", true],
    ]);
    // Every check prints what it measured.
    for (const c of r.checks) expect(c.measured.length).toBeGreaterThan(0);
  });

  test("the batch items are at the source's own venue, by name, with the feed's fields", () => {
    const items = batchShowItems(
      [
        {
          date: "2027-01-15",
          acts: [{ name: "Kenny G", setType: "headliner" }, { name: "Will Downing", setType: "special_guest" }, { name: "X" }],
          musicAt: "7:00 PM",
          doorsAt: "6:00 PM",
          ticketUrl: "https://www.axs.com/events/1",
          price: 30,
          room: "ignored",
        },
      ],
      AEG_VENUE,
    );
    expect(items).toEqual([
      {
        entity_type: "show",
        event_date: "2027-01-15",
        city: "Grand Prairie",
        state: "TX",
        venues: [{ name: "Texas Trust CU Theatre", city: "Grand Prairie", state: "TX" }],
        artists: [{ name: "Kenny G", set_type: "headliner" }, { name: "Will Downing", set_type: "special_guest" }, { name: "X" }],
        music_at: "7:00 PM",
        doors_at: "6:00 PM",
        ticket_url: "https://www.axs.com/events/1",
        price: 30,
      },
    ]);
  });

  test("an unchanged source dry-runs nothing and writes nothing", async () => {
    const first = deps({});
    const { content_hash } = await refreshSource(source(), first.deps, false);
    const { deps: d, writes, imports } = deps({});
    const r = await refreshSource(source({ last_content_hash: content_hash }), d, false);
    expect(r.outcome).toBe("unchanged");
    expect(imports).toEqual([]);
    expect(writes).toEqual([]);
    expect(r.stamped).toBe(false);
  });

  test("a broken feed is only reported", async () => {
    const { deps: d, writes, imports } = deps({}, { fetchError: "the feed at x.test answered HTTP 500" });
    const r = await refreshSource(source(), d, false);
    expect(r.outcome).toBe("failed");
    expect(r.reason).toBe("scripted refresh (aeg-json): the feed at x.test answered HTTP 500");
    expect(r.failure_recorded).toBe(false);
    expect(writes).toEqual([]);
    expect(imports).toEqual([]);
  });
});

describe("refreshSource: --confirm", () => {
  test("a changed source imports, then stamps the refresh with its content hash", async () => {
    const { deps: d, writes, imports } = deps({});
    const r = await refreshSource(source(), d, true);
    expect(imports.map((i) => i.confirm)).toEqual([true]);
    expect(r.outcome).toBe("changed");
    expect(r.stamped).toBe(true);
    expect(writes).toEqual([
      {
        method: "POST",
        path: "/admin/sources/refresh",
        body: { entity_type: "venue", entity_id: 1486, content_hash: r.content_hash },
      },
    ]);
  });

  test("an unchanged feed writes nothing but the stamp", async () => {
    const probe = await refreshSource(source(), deps({}).deps, false);
    const { deps: d, writes, imports } = deps({});
    const r = await refreshSource(source({ last_content_hash: probe.content_hash }), d, true);
    expect(r.outcome).toBe("unchanged");
    expect(imports).toEqual([]);
    expect(writes).toEqual([
      {
        method: "POST",
        path: "/admin/sources/refresh",
        body: { entity_type: "venue", entity_id: 1486, content_hash: probe.content_hash },
      },
    ]);
  });

  test("a broken feed writes nothing but the failure, with its reason", async () => {
    const { deps: d, writes, imports } = deps({}, { fetchError: "the feed at x.test answered HTTP 500" });
    const r = await refreshSource(source(), d, true);
    expect(r.outcome).toBe("failed");
    expect(r.failure_recorded).toBe(true);
    expect(imports).toEqual([]);
    expect(writes).toEqual([
      {
        method: "POST",
        path: "/admin/sources/failure",
        body: {
          entity_type: "venue",
          entity_id: 1486,
          reason: "scripted refresh (aeg-json): the feed at x.test answered HTTP 500",
        },
      },
    ]);
  });

  test("malformed JSON is a recorded failure", async () => {
    const { deps: d, writes } = deps({}, { bodies: { [AEG_URL]: "<html>not json" } });
    const r = await refreshSource(source(), d, true);
    expect(r.outcome).toBe("failed");
    expect(writes.map((w) => w.path)).toEqual(["/admin/sources/failure"]);
    expect((writes[0].body as { reason: string }).reason).toContain("not valid JSON");
  });

  test("an import with failed creates records a failure and does not stamp", async () => {
    const { deps: d, writes } = deps({}, { result: batchResult(3, 0, 2) });
    const r = await refreshSource(source(), d, true);
    expect(r.outcome).toBe("failed");
    expect(r.stamped).toBe(false);
    expect(writes.map((w) => w.path)).toEqual(["/admin/sources/failure"]);
    expect(r.reason).toContain("2 of 5 shows failed to create");
  });

  test("a failed time backfill records a failure and does not stamp", async () => {
    const { deps: d, writes } = deps({}, { result: { ...batchResult(0, 5), totalBackfillErrors: 1 } });
    const r = await refreshSource(source(), d, true);
    expect(r.outcome).toBe("failed");
    expect(r.backfill_errors).toBe(1);
    expect(r.stamped).toBe(false);
    expect(writes.map((w) => w.path)).toEqual(["/admin/sources/failure"]);
    expect(r.reason).toContain("1 time backfills failed");
  });

  test("a failure of our own API records nothing, even with --confirm", async () => {
    const { deps: d, writes, imports } = deps({ venue: "broken" });
    const r = await refreshSource(source(), d, true);
    expect(r.outcome).toBe("error");
    expect(writes).toEqual([]);
    expect(imports).toEqual([]);
  });
});

describe("refreshSource: checks", () => {
  test("the count check fails a feed far below the stored upcoming count, and prints both", async () => {
    const { deps: d, writes, imports } = deps({ storedUpcoming: 20 });
    const r = await refreshSource(source(), d, true);
    const count = r.checks.find((c) => c.name === "count")!;
    expect(count.passed).toBe(false);
    expect(count.provisional).toBe(true);
    expect(count.measured).toBe("5 upcoming in the feed; 20 upcoming stored (proxy for the last run)");
    expect(count.limit).toBe(`at least ${MIN_FEED_TO_STORED_RATIO} x stored = 10`);
    expect(r.outcome).toBe("failed");
    expect(imports).toEqual([]);
    expect(writes.map((w) => w.path)).toEqual(["/admin/sources/failure"]);
    // The other checks still ran and were reported.
    expect(r.checks).toHaveLength(7);
  });

  test("the venue check fails when the venue name resolves to another venue", async () => {
    const { deps: d } = deps({ searchHits: [{ id: 999, name: "Texas Trust CU Theatre" }] });
    const r = await refreshSource(source(), d, false);
    const venue = r.checks.find((c) => c.name === "venue")!;
    expect(venue.passed).toBe(false);
    expect(venue.measured).toContain("resolves to venue 999");
    expect(r.outcome).toBe("failed");
  });

  test("a missing venue is the source's failure", async () => {
    const { deps: d, writes } = deps({ venue: "missing" });
    const r = await refreshSource(source(), d, true);
    expect(r.outcome).toBe("failed");
    expect(r.reason).toContain("venue 1486 does not exist");
    expect(writes.map((w) => w.path)).toEqual(["/admin/sources/failure"]);
  });

  test("an unreadable date fails; TBD and inactive events are dropped and counted", async () => {
    const doc = JSON.parse(fixture("aeg-json-venue-1486.json"));
    doc.events[2].active = false;
    doc.events[3].eventDateTime = "TBD";
    const ok = await refreshSource(source(), deps({}, { bodies: { [AEG_URL]: JSON.stringify(doc) } }).deps, false);
    expect(ok.dropped).toEqual({ feed_excluded: 1, other_room: 0, undated: 1, past: 1, far_future: 0 });
    expect(ok.outcome).toBe("changed");

    doc.events[4].eventDateTime = "Feb 13";
    const bad = await refreshSource(source(), deps({}, { bodies: { [AEG_URL]: JSON.stringify(doc) } }).deps, false);
    const dates = bad.checks.find((c) => c.name === "dates")!;
    expect(dates.passed).toBe(false);
    expect(dates.measured).toContain('"Feb 13"');
  });

  test("an event with no act fails the provisional lineup check", async () => {
    const doc = JSON.parse(fixture("aeg-json-venue-1486.json"));
    doc.events[2].title.headlinersText = "";
    doc.events[2].title.supportingText = null;
    const r = await refreshSource(source(), deps({}, { bodies: { [AEG_URL]: JSON.stringify(doc) } }).deps, false);
    const lineup = r.checks.find((c) => c.name === "lineup")!;
    expect(lineup).toMatchObject({ passed: false, provisional: true, measured: "1 of 5 upcoming events have no act" });
  });

  test("a feed naming several rooms fails without room_name, and room_name keeps one", async () => {
    const page1 = fixture("tribe-events-rest-venue-1858-page1.json");
    const page2 = fixture("tribe-events-rest-venue-1858-page2.json");
    const first = tribeEventsRestAdapter.firstUrl({ url: TRIBE_URL }, "2026-12-20");
    const bodies = { [first]: page1, [JSON.parse(page1).next_rest_url]: page2 };
    const tribe = (config: Record<string, unknown>) =>
      source({ entity_id: TRIBE_VENUE.id, fetch_kind: "tribe-events-rest", fetch_config: config });
    const world = { venue: TRIBE_VENUE };
    const opts = { bodies, now: "2026-12-20T18:00:00Z" };

    const mixed = await refreshSource(tribe({ fetch: [{ url: TRIBE_URL }] }), deps(world, opts).deps, false);
    const room = mixed.checks.find((c) => c.name === "room")!;
    expect(room.passed).toBe(false);
    expect(room.measured).toContain("set fetch_config.room_name");
    expect(mixed.outcome).toBe("failed");

    const { deps: d, imports } = deps(world, opts);
    const kept = await refreshSource(
      tribe({ fetch: [{ url: TRIBE_URL }], room_name: "the birchmere  music hall" }),
      d,
      false,
    );
    expect(kept.outcome).toBe("changed");
    expect(kept.dropped.other_room).toBe(1);
    expect(kept.events_kept).toBe(4);
    expect(imports[0].items.every((i) => (i.venues as Array<{ name: string }>)[0].name === "The Birchmere")).toBe(true);
  });

  test("the hash covers only the events that would be imported", async () => {
    const r = await refreshSource(source(), deps({}).deps, false);
    const doc = JSON.parse(fixture("aeg-json-venue-1486.json"));
    // A change to an event already past does not change the hash.
    doc.events[0].title.headlinersText = "Someone Else";
    const r2 = await refreshSource(source(), deps({}, { bodies: { [AEG_URL]: JSON.stringify(doc) } }).deps, false);
    expect(r2.content_hash).toBe(r.content_hash);
    expect(r.content_hash).not.toBe(contentHash([]));
  });
});

describe("selectSources", () => {
  function listing(rows: SourceConfigInfo[]) {
    const get = mock(async (path: string, params?: Record<string, string>) => {
      if (path === "/admin/sources") return { sources: rows, count: rows.length, params };
      const m = /^\/admin\/sources\/(venue|label)\/(\d+)$/.exec(path);
      if (m) return rows.find((r) => r.entity_type === m[1] && r.entity_id === Number(m[2]));
      throw new Error(`unexpected GET ${path}`);
    });
    return { client: { get } as unknown as APIClient, get };
  }
  const rows = [
    source({ entity_id: 1, fetch_kind: "rhp-events" }),
    source({ entity_type: "label", entity_id: 2, fetch_kind: null }),
    source({ entity_id: 3, fetch_kind: "aeg-json" }),
    source({ entity_id: 4, fetch_kind: null }),
    source({ entity_id: 5, fetch_kind: "prekindle-json" }),
    source({ entity_id: 6, fetch_kind: "tribe-events-rest" }),
  ];

  test("--stale N takes the N stalest venues with an adapter and reports what it passed over", async () => {
    const { client, get } = listing(rows);
    const out = await selectSources(client, { stale: "2", maxFailures: "5" });
    expect(out.run.map((s) => s.entity_id)).toEqual([3, 5]);
    expect(out.noAdapter.map((s) => s.entity_id)).toEqual([1, 2, 4]);
    expect(get).toHaveBeenCalledWith("/admin/sources", { max_failures: "5" });
  });

  test("one venue source by id; a kind with no adapter is reported, not run", async () => {
    const { client } = listing(rows);
    expect((await selectSources(client, { entityType: "venue", entityId: "3" })).run.map((s) => s.entity_id)).toEqual([3]);
    const skipped = await selectSources(client, { entityType: "venue", entityId: "1" });
    expect(skipped.run).toEqual([]);
    expect(skipped.noAdapter.map((s) => s.entity_id)).toEqual([1]);
  });

  test("--stale reports every source with no adapter, whatever N is", async () => {
    const { client } = listing(rows);
    const out = await selectSources(client, { stale: "1" });
    expect(out.run.map((s) => s.entity_id)).toEqual([3]);
    expect(out.noAdapter.map((s) => s.entity_id)).toEqual([1, 2, 4]);
  });

  test("loopback feeds are only for one named source", async () => {
    const { client } = listing(rows);
    await expect(selectSources(client, { stale: "2", allowLoopbackFeeds: true })).rejects.toThrow(/one named source/);
    expect((await selectSources(client, { entityType: "venue", entityId: "3", allowLoopbackFeeds: true })).run).toHaveLength(1);
  });

  test("refuses an ambiguous or unsupported selection", async () => {
    const { client } = listing(rows);
    await expect(selectSources(client, {})).rejects.toThrow(/either/);
    await expect(selectSources(client, { entityType: "venue", entityId: "3", stale: "2" })).rejects.toThrow(/either/);
    await expect(selectSources(client, { entityType: "label", entityId: "2" })).rejects.toThrow(/Only venue/);
    await expect(selectSources(client, { stale: "0" })).rejects.toThrow(/positive integer/);
    await expect(selectSources(client, { entityType: "venue", entityId: "3", maxFailures: "2" })).rejects.toThrow(
      /only with --stale/,
    );
  });
});

describe("summary", () => {
  test("counts every outcome and says a dry run wrote nothing", async () => {
    const changed = await refreshSource(source(), deps({}).deps, false);
    const failed = await refreshSource(source(), deps({}, { fetchError: "x" }).deps, false);
    const summary = summarize([changed, failed], [source({ entity_id: 9, fetch_kind: "rhp-events" })]);
    expect(summary).toEqual({ sources: 2, unchanged: 0, changed: 1, failed: 1, errors: 0, no_adapter: 1, shows_created: 5 });
    expect(summaryLine(summary, false)).toBe(
      "2 source(s) run: 0 unchanged, 1 changed, 1 failed, 0 errors; 5 shows would be created; 1 registered source(s) with no adapter. Dry run: nothing was written",
    );
  });
});

describe("refreshSource: failures of our own API record nothing", () => {
  test("a failed venue search is an error, not a venue that does not resolve", async () => {
    const { deps: d, writes, imports } = deps({ searchBroken: true });
    const r = await refreshSource(source(), d, true);
    expect(r.outcome).toBe("error");
    expect(r.reason).toContain("search failed");
    expect(writes).toEqual([]);
    expect(imports).toEqual([]);
  });

  test("a stored-count response without a usable total is an error, not zero", async () => {
    for (const storedBody of [{}, { total: "4" }, { total: -1 }]) {
      const { deps: d, writes, imports } = deps({ storedBody });
      const r = await refreshSource(source(), d, true);
      expect(r.outcome).toBe("error");
      expect(r.reason).toContain("no usable total");
      expect(writes).toEqual([]);
      expect(imports).toEqual([]);
    }
  });

  test("a stamp that fails after a confirmed import says the shows were created", async () => {
    const { deps: d, writes, imports } = deps({ refreshBroken: true });
    const r = await refreshSource(source(), d, true);
    expect(imports.map((i) => i.confirm)).toEqual([true]);
    expect(r.outcome).toBe("error");
    expect(r.stamped).toBe(false);
    expect(r.shows_created).toBe(5);
    expect(r.reason).toContain("the import ran (5 shows created), but stamping the refresh failed");
    expect(r.imported).toBe(true);
    expect(writes).toEqual([]);
  });
});

describe("refreshSource: a feed with nothing to import fails rather than stamping", () => {
  test("an empty feed, an all-undated feed and an all-past feed each fail the upcoming check", async () => {
    const doc = JSON.parse(fixture("aeg-json-venue-1486.json"));
    const empty = { ...doc, events: [], meta: { ...doc.meta, total: 0 } };
    const undated = { ...doc, events: doc.events.map((e: Record<string, unknown>) => ({ ...e, eventDateTime: undefined })) };
    for (const body of [empty, undated]) {
      const { deps: d, writes, imports } = deps({ storedUpcoming: 0 }, { bodies: { [AEG_URL]: JSON.stringify(body) } });
      const r = await refreshSource(source(), d, true);
      expect(r.checks.find((c) => c.name === "upcoming")).toMatchObject({ passed: false, limit: "at least 1" });
      expect(r.outcome).toBe("failed");
      expect(imports).toEqual([]);
      expect(writes.map((w) => w.path)).toEqual(["/admin/sources/failure"]);
    }
    const { deps: d } = deps({ storedUpcoming: 0 }, { now: "2028-01-01T18:00:00Z" });
    const allPast = await refreshSource(source(), d, false);
    expect(allPast.dropped.past).toBe(6);
    expect(allPast.checks.find((c) => c.name === "upcoming")?.passed).toBe(false);
    expect(allPast.outcome).toBe("failed");
  });

  test("events on or past the API's date bound are dropped, counted, and left out of the hash", async () => {
    const doc = JSON.parse(fixture("aeg-json-venue-1486.json"));
    const base = await refreshSource(source(), deps({}).deps, false);
    doc.events.push({ ...doc.events[5], eventId: "far", eventDateTime: "2028-07-01T20:00:00" });
    const { deps: d, imports } = deps({}, { bodies: { [AEG_URL]: JSON.stringify({ ...doc, meta: { ...doc.meta, total: 7 } }) } });
    const r = await refreshSource(source(), d, false);
    expect(r.dropped.far_future).toBe(1);
    expect(r.events_kept).toBe(base.events_kept);
    expect(r.content_hash).toBe(base.content_hash);
    expect(imports[0].items.every((i) => i.event_date !== "2028-07-01")).toBe(true);
  });

  test("the report carries the stored hash it compared with", async () => {
    const r = await refreshSource(source({ last_content_hash: "abc" }), deps({}).deps, false);
    expect(r.previous_content_hash).toBe("abc");
    expect(r.outcome).toBe("changed");
  });
});

describe("runSourcesRun", () => {
  const env = { name: "test", url: "http://unused.invalid", token: "unused" } as unknown as EnvironmentConfig;
  let out: string[];
  let writeSpy: ReturnType<typeof spyOn>;
  beforeEach(() => {
    out = [];
    writeSpy = spyOn(process.stdout, "write").mockImplementation(((chunk: string) => {
      out.push(String(chunk));
      return true;
    }) as typeof process.stdout.write);
    process.exitCode = 0;
  });
  afterEach(() => {
    writeSpy.mockRestore();
    process.exitCode = 0;
  });

  test("--json prints one JSON document with the reports and summary, and exit code 0 when all pass", async () => {
    const world = deps({});
    await runSourcesRun(env, { entityType: "venue", entityId: "1486", json: true }, () => world.deps);
    const doc = JSON.parse(out.join(""));
    expect(doc.confirm).toBe(false);
    expect(doc.sources).toHaveLength(1);
    expect(doc.sources[0]).toMatchObject({ entity_type: "venue", entity_id: 1486, outcome: "changed", stamped: false });
    expect(doc.no_adapter).toEqual([]);
    expect(doc.summary).toEqual({ sources: 1, unchanged: 0, changed: 1, failed: 0, errors: 0, no_adapter: 0, shows_created: 5 });
    expect(process.exitCode).toBe(0);
    expect(world.writes).toEqual([]);
  });

  test("a failed source sets exit code 1", async () => {
    const world = deps({}, { fetchError: "the feed at x.test answered HTTP 500" });
    await runSourcesRun(env, { entityType: "venue", entityId: "1486", json: true }, () => world.deps);
    expect(JSON.parse(out.join("")).summary.failed).toBe(1);
    expect(process.exitCode).toBe(1);
  });

  test("a selection error under --json is the JSON document, with exit code 1", async () => {
    const world = deps({});
    await runSourcesRun(env, { stale: "2", entityType: "venue", entityId: "1486", json: true }, () => world.deps);
    const doc = JSON.parse(out.join(""));
    expect(doc.error).toMatch(/either/);
    expect(process.exitCode).toBe(1);
  });
});
