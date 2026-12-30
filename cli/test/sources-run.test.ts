import { afterEach, beforeEach, describe, test, expect, mock, spyOn } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import {
  changeLines,
  checkSource,
  runSourcesRun,
  selectSources,
  sharedFetchPlan,
  summarize,
  summaryLine,
  writeMode,
  type RunDeps,
  type RunOptions,
  type WriteMode,
} from "../src/commands/sources-run";
import type { EnvironmentConfig } from "../src/lib/types";
import { MIN_FEED_TO_STORED_RATIO } from "../src/lib/feeds/screen";
import type { SourceConfigInfo, SourceDetail } from "../src/commands/sources";
import { APIClient, APIError } from "../src/lib/api";
import { FeedError, type ContextFeedAdapter, type FeedFetcher } from "../src/lib/feeds/types";
import { tribeEventsRestAdapter } from "../src/lib/feeds/tribeEventsRest";
import { prekindleJsonAdapter } from "../src/lib/feeds/prekindleJson";
import { contentHash } from "../src/lib/feeds/contentHash";
import { MAX_STORED_EVENTS, type StoredEvent } from "../src/lib/feeds/eventList";

const DRY_RUN: WriteMode = { kind: "dry-run" };
const CONFIRM: WriteMode = { kind: "confirm" };
const markAgainst = (expectedHash: string): WriteMode => ({ kind: "mark-refreshed", expectedHash });
/** A well-formed content hash no fixture feed hashes to. */
const OTHER_HASH = "0".repeat(64);

function fixture(name: string): string {
  return readFileSync(join(import.meta.dir, "fixtures", "feeds", name), "utf8");
}

const AEG_URL = "https://aegwebprod.blob.core.windows.net/json/events/10/events.json";
const TRIBE_URL = "https://www.birchmere.com/wp-json/tribe/events/v1/events?per_page=50&start_date=2026-12-20";

interface Venue {
  id: number;
  name: string;
  city: string;
  state: string;
  timezone: string;
}
const AEG_VENUE: Venue = { id: 1486, name: "Texas Trust CU Theatre", city: "Grand Prairie", state: "TX", timezone: "America/Chicago" };
const TRIBE_VENUE: Venue = { id: 1858, name: "The Birchmere", city: "Alexandria", state: "VA", timezone: "America/New_York" };

/** The only writes a run may make: to the source's own row. */
const SOURCE_WRITES = new Set(["/admin/sources/refresh", "/admin/sources/failure"]);

/**
 * Every request the fake client was not built to answer, and every global
 * fetch. Any entry fails the test in afterEach: a show, artist or venue write,
 * a batch's search, or a socket.
 */
let forbidden: string[] = [];
const realFetch = globalThis.fetch;
beforeEach(() => {
  forbidden = [];
  globalThis.fetch = (async (input: unknown) => {
    forbidden.push(`fetch ${String(input)}`);
    throw new Error("no test may open a socket");
  }) as unknown as typeof fetch;
});
afterEach(() => {
  globalThis.fetch = realFetch;
  expect(forbidden).toEqual([]);
});

function source(overrides: Partial<SourceDetail> = {}): SourceDetail {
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
    last_events: null,
    ...overrides,
  };
}

interface World {
  venue?: Venue | "missing" | "broken";
  /** Venues the name search returns; defaults to the venue itself. */
  searchHits?: Array<{ id: number; name: string; city: string; state: string }>;
  storedUpcoming?: number;
  /** Replaces the stored-count response body. */
  storedBody?: unknown;
  /** The venue search answers 500. */
  searchBroken?: boolean;
  /** POST /admin/sources/refresh answers 500. */
  refreshBroken?: boolean;
  /** POST /admin/sources/failure answers 500. */
  failureBroken?: boolean;
  /** The source row GET /admin/sources/venue/{id} returns; a refresh stamp updates its hash and event list. */
  row?: SourceDetail;
  /** The rows GET /admin/sources (the stale list) returns. */
  stale?: SourceDetail[];
}

function mockClient(world: World) {
  const venue = world.venue ?? AEG_VENUE;
  const writes: Array<{ method: string; path: string; body: unknown }> = [];
  const refuse = (what: string) => {
    forbidden.push(what);
    return new Error(`unexpected ${what}`);
  };
  const client = {
    get: mock(async (path: string) => {
      if (path === "/venues/search") {
        if (world.searchBroken) throw new APIError(500, undefined, "search failed");
        const hits = world.searchHits ?? (typeof venue === "object" ? [venue] : []);
        return { venues: hits };
      }
      if (/^\/venues\/\d+\/shows$/.test(path)) return world.storedBody ?? { total: world.storedUpcoming ?? 0 };
      if (path === "/admin/sources" && world.stale) return { sources: world.stale, count: world.stale.length };
      if (path === `/admin/sources/venue/${world.row?.entity_id ?? AEG_VENUE.id}`) return world.row ?? source();
      if (/^\/venues\/\d+$/.test(path)) {
        if (venue === "missing") throw new APIError(404, undefined, "Venue not found");
        if (venue === "broken") throw new APIError(500, undefined, "Failed to fetch venue");
        return venue;
      }
      throw refuse(`GET ${path}`);
    }),
    post: mock(async (path: string, body: unknown) => {
      if (!SOURCE_WRITES.has(path)) throw refuse(`POST ${path}`);
      if (world.refreshBroken && path === "/admin/sources/refresh") throw new APIError(500, undefined, "stamp failed");
      if (world.failureBroken && path === "/admin/sources/failure") throw new APIError(500, undefined, "record failed");
      writes.push({ method: "POST", path, body });
      if (path === "/admin/sources/refresh" && world.row) {
        const stamp = body as { content_hash?: string; events?: StoredEvent[] };
        world.row = { ...world.row, last_content_hash: stamp.content_hash ?? world.row.last_content_hash, last_events: stamp.events ?? null };
      }
      return world.row ?? source();
    }),
    put: mock(async (path: string) => {
      throw refuse(`PUT ${path}`);
    }),
    patch: mock(async (path: string) => {
      throw refuse(`PATCH ${path}`);
    }),
    delete: mock(async (path: string) => {
      throw refuse(`DELETE ${path}`);
    }),
  } as unknown as APIClient;
  return { client, writes };
}

function deps(world: World, options: { bodies?: Record<string, string>; fetchError?: string; now?: string } = {}) {
  const { client, writes } = mockClient(world);
  const fetchText: FeedFetcher = async (url) => {
    if (options.fetchError) throw new FeedError(options.fetchError);
    const body = (options.bodies ?? { [AEG_URL]: fixture("aeg-json-venue-1486.json") })[url];
    if (body === undefined) throw new Error(`unrecorded URL ${url}`);
    return { body, url };
  };
  const d: RunDeps = { client, fetchText, now: new Date(options.now ?? "2026-12-25T18:00:00Z") };
  return { deps: d, writes };
}

/** The hash the fixture's upcoming events have on the pinned run date. */
async function fixtureHash(): Promise<string> {
  const r = await checkSource(source(), deps({}).deps, DRY_RUN);
  return r.content_hash!;
}

function aegBody(mutate: (doc: { events: Array<Record<string, unknown>>; meta: Record<string, unknown> }) => void): Record<string, string> {
  const doc = JSON.parse(fixture("aeg-json-venue-1486.json"));
  mutate(doc);
  return { [AEG_URL]: JSON.stringify(doc) };
}

/** Take one event out of a fixture document, keeping its stated total in step. */
function dropEvent(doc: { events: Array<Record<string, unknown>>; meta: Record<string, unknown> }, index: number): void {
  doc.events.splice(index, 1);
  doc.meta.total = doc.events.length;
}

/** A refresh stamp's write: the hash, and the event list (any list unless named). */
const stampOf = (hash: string | null, events: unknown = expect.any(Array)) => ({
  method: "POST",
  path: "/admin/sources/refresh",
  body: { entity_type: "venue", entity_id: 1486, content_hash: hash, events },
});

describe("checkSource: never imports", () => {
  test("no mode and no outcome makes a request beyond the source's own row and the read-only lookups", async () => {
    const hash = await fixtureHash();
    const modes: WriteMode[] = [DRY_RUN, CONFIRM, markAgainst(hash), markAgainst(OTHER_HASH)];
    const cases: Array<[World, Parameters<typeof deps>[1], Partial<SourceConfigInfo>]> = [
      [{}, {}, {}],
      [{}, {}, { last_content_hash: hash }],
      [{}, { fetchError: "the feed at x.test answered HTTP 500" }, {}],
      [{ storedUpcoming: 20 }, {}, {}],
      [{ venue: "broken" }, {}, {}],
    ];
    const outcomes = new Set<string>();
    for (const mode of modes) {
      for (const [world, options, row] of cases) {
        const r = await checkSource(source(row), deps(world, options).deps, mode);
        outcomes.add(r.outcome);
      }
    }
    expect([...outcomes].sort()).toEqual(["changed", "error", "failed", "unchanged"]);
    expect(forbidden).toEqual([]);
  });

  test("the report carries no import fields", async () => {
    const r = await checkSource(source(), deps({}).deps, CONFIRM);
    expect(Object.keys(r).sort()).toEqual(
      [
        "checks",
        "compared_with",
        "content_hash",
        "dropped",
        "entity_id",
        "entity_type",
        "event_changes",
        "events_kept",
        "events_seen",
        "failure_recorded",
        "kind",
        "outcome",
        "previous_content_hash",
        "stamped",
        "venue_name",
      ].sort(),
    );
  });
});

describe("checkSource: dry run writes nothing", () => {
  test("a changed source is reported, with every check, and nothing is written", async () => {
    const { deps: d, writes } = deps({ storedUpcoming: 4 });
    const r = await checkSource(source(), d, DRY_RUN);

    expect(writes).toEqual([]);
    expect(r.outcome).toBe("changed");
    expect(r.venue_name).toBe("Texas Trust CU Theatre");
    expect(r.events_seen).toBe(6);
    // 2026-12-21 is before the pinned 2026-12-25 run date.
    expect(r.dropped.past).toBe(1);
    expect(r.events_kept).toBe(5);
    expect(r.stamped).toBe(false);
    expect(r.failure_recorded).toBe(false);
    expect(r.content_hash).toMatch(/^[0-9a-f]{64}$/);
    expect(r.checks.map((c) => [c.name, c.passed])).toEqual([
      ["fetch", true],
      ["room", true],
      ["dates", true],
      ["upcoming", true],
      ["venue", true],
      ["count", true],
    ]);
    // Every check prints what it measured.
    for (const c of r.checks) expect(c.measured.length).toBeGreaterThan(0);
  });

  test("an unchanged source writes nothing", async () => {
    const { deps: d, writes } = deps({});
    const r = await checkSource(source({ last_content_hash: await fixtureHash() }), d, DRY_RUN);
    expect(r.outcome).toBe("unchanged");
    expect(writes).toEqual([]);
    expect(r.stamped).toBe(false);
  });

  test("a broken feed is only reported", async () => {
    const { deps: d, writes } = deps({}, { fetchError: "the feed at x.test answered HTTP 500" });
    const r = await checkSource(source(), d, DRY_RUN);
    expect(r.outcome).toBe("failed");
    expect(r.reason).toBe("scripted check (aeg-json): the feed at x.test answered HTTP 500");
    expect(r.failure_recorded).toBe(false);
    expect(writes).toEqual([]);
  });
});

describe("checkSource: --confirm", () => {
  test("a changed source writes nothing, so it stays stale for an agent's refresh", async () => {
    const { deps: d, writes } = deps({});
    const r = await checkSource(source({ last_content_hash: "an older hash" }), d, CONFIRM);
    expect(r.outcome).toBe("changed");
    expect(r.stamped).toBe(false);
    expect(r.failure_recorded).toBe(false);
    expect(writes).toEqual([]);
  });

  test("an unchanged feed writes nothing but the stamp, with its hash", async () => {
    const hash = await fixtureHash();
    const { deps: d, writes } = deps({});
    const r = await checkSource(source({ last_content_hash: hash }), d, CONFIRM);
    expect(r.outcome).toBe("unchanged");
    expect(r.stamped).toBe(true);
    expect(writes).toEqual([stampOf(hash)]);
  });

  test("a broken feed writes nothing but the failure, with its reason", async () => {
    const { deps: d, writes } = deps({}, { fetchError: "the feed at x.test answered HTTP 500" });
    const r = await checkSource(source(), d, CONFIRM);
    expect(r.outcome).toBe("failed");
    expect(r.failure_recorded).toBe(true);
    expect(writes).toEqual([
      {
        method: "POST",
        path: "/admin/sources/failure",
        body: { entity_type: "venue", entity_id: 1486, reason: "scripted check (aeg-json): the feed at x.test answered HTTP 500" },
      },
    ]);
  });

  test("malformed JSON is a recorded failure", async () => {
    const { deps: d, writes } = deps({}, { bodies: { [AEG_URL]: "<html>not json" } });
    const r = await checkSource(source(), d, CONFIRM);
    expect(r.outcome).toBe("failed");
    expect(writes.map((w) => w.path)).toEqual(["/admin/sources/failure"]);
    expect((writes[0].body as { reason: string }).reason).toContain("not valid JSON");
  });

  test("a failure of our own API records nothing", async () => {
    const { deps: d, writes } = deps({ venue: "broken" });
    const r = await checkSource(source(), d, CONFIRM);
    expect(r.outcome).toBe("error");
    expect(writes).toEqual([]);
  });

  test("a stamp that fails is an error, and nothing is recorded", async () => {
    const { deps: d, writes } = deps({ refreshBroken: true });
    const r = await checkSource(source({ last_content_hash: await fixtureHash() }), d, CONFIRM);
    expect(r.outcome).toBe("error");
    expect(r.stamped).toBe(false);
    expect(r.reason).toContain("stamp failed");
    expect(writes).toEqual([]);
  });

  test("a failure record that fails is an error that keeps the reason", async () => {
    const { deps: d, writes } = deps({ failureBroken: true }, { fetchError: "HTTP 500" });
    const r = await checkSource(source(), d, CONFIRM);
    expect(r.outcome).toBe("error");
    expect(r.failure_recorded).toBe(false);
    expect(r.reason).toContain("HTTP 500; recording the failure failed: record failed");
    expect(writes).toEqual([]);
  });
});

describe("checkSource: mark-refreshed", () => {
  test("stamps a changed source when the feed still hashes to the expected hash", async () => {
    const hash = await fixtureHash();
    const { deps: d, writes } = deps({});
    const r = await checkSource(source({ last_content_hash: "an older hash" }), d, markAgainst(hash));
    expect(r.outcome).toBe("changed");
    expect(r.stamped).toBe(true);
    expect(writes).toEqual([stampOf(hash)]);
  });

  test("a feed that changed after the refresh read it is not marked, and says so", async () => {
    const hash = await fixtureHash();
    const body = aegBody((doc) => {
      (doc.events[3].title as Record<string, unknown>).headlinersText = "Added After The Refresh";
    });
    const { deps: d, writes } = deps({}, { bodies: body });
    const r = await checkSource(source({ last_content_hash: "an older hash" }), d, markAgainst(hash));
    expect(r.outcome).toBe("changed");
    expect(r.stamped).toBe(false);
    expect(r.content_hash).not.toBe(hash);
    expect(r.reason).toContain(`not ${hash}: the feed changed, or the venue's day (now 2026-12-25) moved on`);
    expect(writes).toEqual([]);
  });

  test("a failing feed is not marked, and no failure is recorded", async () => {
    const { deps: d, writes } = deps({ storedUpcoming: 20 });
    const r = await checkSource(source(), d, markAgainst(OTHER_HASH));
    expect(r.outcome).toBe("failed");
    expect(r.stamped).toBe(false);
    expect(r.failure_recorded).toBe(false);
    expect(writes).toEqual([]);
  });
});

describe("checkSource: an empty feed", () => {
  const emptyBody = aegBody((doc) => {
    doc.events = [];
    doc.meta.total = 0;
  });

  test("with nothing upcoming stored is unchanged, and --confirm stamps it", async () => {
    const { deps: d, writes } = deps({ storedUpcoming: 0 }, { bodies: emptyBody });
    const r = await checkSource(source({ last_content_hash: "an older hash" }), d, CONFIRM);
    expect(r.checks.find((c) => c.name === "upcoming")).toMatchObject({
      passed: true,
      measured: "0 of 0 feed events are upcoming at this venue, and none are stored",
    });
    expect(r.outcome).toBe("unchanged");
    expect(writes).toEqual([stampOf(contentHash([]), [])]);
  });

  test("with upcoming shows stored fails, naming the stored count", async () => {
    const { deps: d, writes } = deps({ storedUpcoming: 4 }, { bodies: emptyBody });
    const r = await checkSource(source(), d, CONFIRM);
    expect(r.checks.find((c) => c.name === "upcoming")).toMatchObject({
      passed: false,
      measured: "0 of 0 feed events are upcoming at this venue, but 4 upcoming shows are stored",
    });
    expect(r.outcome).toBe("failed");
    expect(r.reason).toContain("4 upcoming shows are stored");
    expect(writes.map((w) => w.path)).toEqual(["/admin/sources/failure"]);
  });

  test("an all-undated or all-past feed follows the same rule", async () => {
    const undated = aegBody((doc) => {
      doc.events = doc.events.map((e) => ({ ...e, eventDateTime: undefined }));
    });
    for (const [opts, kept] of [
      [{ bodies: undated }, "undated"],
      [{ now: "2028-01-01T18:00:00Z" }, "past"],
    ] as const) {
      const none = await checkSource(source(), deps({ storedUpcoming: 0 }, opts).deps, DRY_RUN);
      expect(none.dropped[kept]).toBe(6);
      expect(none.outcome).toBe("unchanged");
      const some = await checkSource(source(), deps({ storedUpcoming: 2 }, opts).deps, DRY_RUN);
      expect(some.outcome).toBe("failed");
      expect(some.reason).toContain("2 upcoming shows are stored");
    }
  });
});

describe("checkSource: checks", () => {
  test("the count check fails a feed far below the stored upcoming count, and prints both", async () => {
    const { deps: d, writes } = deps({ storedUpcoming: 20 });
    const r = await checkSource(source(), d, CONFIRM);
    const count = r.checks.find((c) => c.name === "count")!;
    expect(count.passed).toBe(false);
    expect(count.provisional).toBe(true);
    expect(count.measured).toBe("5 upcoming in the feed; 20 upcoming stored (proxy for the last run)");
    expect(count.limit).toBe(`at least ${MIN_FEED_TO_STORED_RATIO} x stored = 10`);
    expect(r.outcome).toBe("failed");
    expect(writes.map((w) => w.path)).toEqual(["/admin/sources/failure"]);
    // The other checks still ran and were reported.
    expect(r.checks).toHaveLength(6);
  });

  test("an event with no act passes: there is no lineup check", async () => {
    const body = aegBody((doc) => {
      const title = doc.events[2].title as Record<string, unknown>;
      title.headlinersText = "";
      title.supportingText = null;
    });
    const r = await checkSource(source(), deps({}, { bodies: body }).deps, DRY_RUN);
    expect(r.checks.map((c) => c.name)).not.toContain("lineup");
    expect(r.outcome).toBe("changed");
  });

  test("the venue check fails when the venue name resolves to another venue", async () => {
    const { deps: d } = deps({ searchHits: [{ ...AEG_VENUE, id: 999 }] });
    const r = await checkSource(source(), d, DRY_RUN);
    const venue = r.checks.find((c) => c.name === "venue")!;
    expect(venue.passed).toBe(false);
    expect(venue.measured).toContain("resolves to venue 999");
    expect(r.outcome).toBe("failed");
  });

  test("the venue check fails when only another city has a venue of this name", async () => {
    const { deps: d } = deps({ searchHits: [{ ...AEG_VENUE, city: "Dallas" }] });
    const venue = (await checkSource(source(), d, DRY_RUN)).checks.find((c) => c.name === "venue")!;
    expect(venue).toMatchObject({ passed: false, measured: '"Texas Trust CU Theatre" does not resolve to any venue' });
  });

  test("a missing venue is the source's failure", async () => {
    const { deps: d, writes } = deps({ venue: "missing" });
    const r = await checkSource(source(), d, CONFIRM);
    expect(r.outcome).toBe("failed");
    expect(r.reason).toContain("venue 1486 does not exist");
    expect(writes.map((w) => w.path)).toEqual(["/admin/sources/failure"]);
  });

  test("an unreadable date fails; TBD and inactive events are dropped and counted", async () => {
    const doc = JSON.parse(fixture("aeg-json-venue-1486.json"));
    doc.events[2].active = false;
    doc.events[3].eventDateTime = "TBD";
    const ok = await checkSource(source(), deps({}, { bodies: { [AEG_URL]: JSON.stringify(doc) } }).deps, DRY_RUN);
    expect(ok.dropped).toEqual({ feed_excluded: 1, other_room: 0, undated: 1, past: 1, far_future: 0 });
    expect(ok.outcome).toBe("changed");

    doc.events[4].eventDateTime = "Feb 13";
    const bad = await checkSource(source(), deps({}, { bodies: { [AEG_URL]: JSON.stringify(doc) } }).deps, DRY_RUN);
    const dates = bad.checks.find((c) => c.name === "dates")!;
    expect(dates.passed).toBe(false);
    expect(dates.measured).toContain('"Feb 13"');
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

    const mixed = await checkSource(tribe({ fetch: [{ url: TRIBE_URL }] }), deps(world, opts).deps, DRY_RUN);
    const room = mixed.checks.find((c) => c.name === "room")!;
    expect(room.passed).toBe(false);
    expect(room.measured).toContain("set fetch_config.room_name");
    expect(mixed.outcome).toBe("failed");

    const kept = await checkSource(
      tribe({ fetch: [{ url: TRIBE_URL }], room_name: "the birchmere  music hall" }),
      deps(world, opts).deps,
      DRY_RUN,
    );
    expect(kept.outcome).toBe("changed");
    expect(kept.dropped.other_room).toBe(1);
    expect(kept.events_kept).toBe(4);
    expect(kept.checks.find((c) => c.name === "room")).toEqual({
      name: "room",
      passed: true,
      measured: '4 of 5 events are in room "the birchmere  music hall"',
    });
  });

  test("an rhp-events list page is read once though page 2 repeats it, and filtered by room", async () => {
    const pages = ["https://examplehall.test/events/", "https://examplehall.test/events/page/2/"];
    const bodies = Object.fromEntries(pages.map((url, i) => [url, fixture(`rhp-events-page${i + 1}.html`)]));
    const rhp = source({
      entity_id: AEG_VENUE.id,
      fetch_kind: "rhp-events",
      fetch_config: { fetch: [{ url: pages[0], method: "GET" }], room_name: "Example Hall" },
    });
    const r = await checkSource(rhp, deps({ storedUpcoming: 4 }, { bodies }).deps, DRY_RUN);
    expect(r.checks.find((c) => c.name === "fetch")?.measured).toBe("5 events on 2 page(s)");
    expect(r.dropped).toMatchObject({ feed_excluded: 1, other_room: 1, past: 0, undated: 0 });
    expect(r.events_kept).toBe(3);
    expect(r.checks.every((c) => c.passed)).toBe(true);
    expect(r.outcome).toBe("changed");
  });

  test("the hash covers only the upcoming events", async () => {
    const r = await checkSource(source(), deps({}).deps, DRY_RUN);
    // A change to an event already past does not change the hash.
    const body = aegBody((doc) => {
      (doc.events[0].title as Record<string, unknown>).headlinersText = "Someone Else";
    });
    const r2 = await checkSource(source(), deps({}, { bodies: body }).deps, DRY_RUN);
    expect(r2.content_hash).toBe(r.content_hash);
    expect(r.content_hash).not.toBe(contentHash([]));
  });

  test("events on or past the API's date bound are dropped, counted, and left out of the hash", async () => {
    const base = await checkSource(source(), deps({}).deps, DRY_RUN);
    const body = aegBody((doc) => {
      doc.events.push({ ...doc.events[5], eventId: "far", eventDateTime: "2028-07-01T20:00:00" });
      doc.meta.total = 7;
    });
    const r = await checkSource(source(), deps({}, { bodies: body }).deps, DRY_RUN);
    expect(r.dropped.far_future).toBe(1);
    expect(r.events_kept).toBe(base.events_kept);
    expect(r.content_hash).toBe(base.content_hash);
  });

  test("with no stored event list, an event passing reads as changed on a later run of the same feed", async () => {
    // One stored digest cannot tell an event that passed from one the feed removed.
    const stamped = await fixtureHash();
    const later = await checkSource(source({ last_content_hash: stamped }), deps({}, { now: "2027-01-20T18:00:00Z" }).deps, DRY_RUN);
    expect(later.dropped.past).toBeGreaterThan(1);
    expect(later.outcome).toBe("changed");
  });

  test("the report carries the stored hash it compared with", async () => {
    const r = await checkSource(source({ last_content_hash: "abc" }), deps({}).deps, DRY_RUN);
    expect(r.previous_content_hash).toBe("abc");
    expect(r.outcome).toBe("changed");
  });
});

// A synthetic feed shaped like Prekindle's organizer-markup response, for a
// venue whose two rooms (Indoor, Outdoor) share one organizer feed.
const PREKINDLE_URL = "https://www.prekindle.com/api/events/organizer-markup/1000000000000000001";
const MOHAWK_VENUE: Venue = { id: 166, name: "Mohawk", city: "Austin", state: "TX", timezone: "America/Chicago" };
const MOHAWK_ROOMS = ["Mohawk Indoor", "Mohawk Outdoor"];

function prekindleEvent(n: number, date: string, room: string): Record<string, unknown> {
  const page = `https://www.prekindle.com/event/${n}-synthetic-act-${n}`;
  return {
    name: `Synthetic Act ${n}`,
    startDate: date,
    url: page,
    performer: [{ name: `Synthetic Act ${n}`, "@type": "MusicGroup" }],
    eventStatus: "http://schema.org/EventScheduled",
    location: { name: room },
    offers: { url: page, lowPrice: "20.00" },
  };
}

/** Outdoor and Indoor upcoming events, and one Indoor event already past on the pinned run date (2026-12-25). */
const MOHAWK_EVENTS = [
  prekindleEvent(1, "2027-01-10", "Mohawk Outdoor"),
  prekindleEvent(2, "2027-01-15", "Mohawk Indoor"),
  prekindleEvent(3, "2027-01-20", "Mohawk Outdoor"),
  prekindleEvent(4, "2026-12-01", "Mohawk Indoor"),
];
const OTHER_ROOM_EVENT = prekindleEvent(5, "2027-01-12", "Side Stage");

function prekindleBody(events: Array<Record<string, unknown>>): string {
  return JSON.stringify({ html: JSON.stringify(events) });
}

function mohawk(roomName: unknown, overrides: Partial<SourceDetail> = {}): SourceDetail {
  const config: Record<string, unknown> = { fetch: [{ url: PREKINDLE_URL, method: "GET" }] };
  if (roomName !== undefined) config.room_name = roomName;
  return source({ entity_id: MOHAWK_VENUE.id, source_url: PREKINDLE_URL, fetch_kind: "prekindle-json", fetch_config: config, ...overrides });
}

function mohawkDeps(events: Array<Record<string, unknown>>, world: World = {}) {
  return deps({ venue: MOHAWK_VENUE, ...world }, { bodies: { [PREKINDLE_URL]: prekindleBody(events) } });
}

describe("checkSource: a room list", () => {
  test("listing both rooms passes the room check and keeps and hashes both rooms' events", async () => {
    const r = await checkSource(mohawk(MOHAWK_ROOMS), mohawkDeps(MOHAWK_EVENTS).deps, DRY_RUN);
    expect(r.checks.find((c) => c.name === "room")).toEqual({
      name: "room",
      passed: true,
      measured: '4 of 4 events are in rooms "Mohawk Indoor" (2), "Mohawk Outdoor" (2)',
    });
    expect(r.checks.every((c) => c.passed)).toBe(true);
    expect(r.dropped).toEqual({ feed_excluded: 0, other_room: 0, undated: 0, past: 1, far_future: 0 });
    expect(r.events_kept).toBe(3);
    expect(r.outcome).toBe("changed");
    const upcoming = prekindleJsonAdapter.parsePage(prekindleBody(MOHAWK_EVENTS)).events.filter((e) => e.date! >= "2026-12-25");
    expect(upcoming.map((e) => e.room)).toEqual(["Mohawk Outdoor", "Mohawk Indoor", "Mohawk Outdoor"]);
    expect(r.content_hash).toBe(contentHash(upcoming));

    // The stamped event list holds both rooms' upcoming events.
    const row = mohawk(MOHAWK_ROOMS);
    const marking = mohawkDeps(MOHAWK_EVENTS, { row });
    const marked = await checkSource(row, marking.deps, markAgainst(r.content_hash!));
    expect(marked.stamped).toBe(true);
    const stamped = (marking.writes[0].body as { events: StoredEvent[] }).events;
    expect(stamped.map((e) => e.date).sort()).toEqual(["2027-01-10", "2027-01-15", "2027-01-20"]);
  });

  test("events in an unlisted room are dropped as other_room, and the room check passes", async () => {
    const both = await checkSource(mohawk(MOHAWK_ROOMS), mohawkDeps(MOHAWK_EVENTS).deps, DRY_RUN);
    const r = await checkSource(mohawk(MOHAWK_ROOMS), mohawkDeps([...MOHAWK_EVENTS, OTHER_ROOM_EVENT]).deps, DRY_RUN);
    const room = r.checks.find((c) => c.name === "room")!;
    expect(room.passed).toBe(true);
    expect(room.measured).toBe('4 of 5 events are in rooms "Mohawk Indoor" (2), "Mohawk Outdoor" (2); dropped rooms: side stage (1)');
    expect(r.dropped.other_room).toBe(1);
    expect(r.events_kept).toBe(3);
    expect(r.content_hash).toBe(both.content_hash!);
    // Room names match with case and spacing ignored, as a single room_name does.
    const loose = await checkSource(mohawk(["mohawk  indoor", " MOHAWK OUTDOOR "]), mohawkDeps(MOHAWK_EVENTS).deps, DRY_RUN);
    expect(loose.events_kept).toBe(3);
    expect(loose.content_hash).toBe(both.content_hash!);
  });

  test("a listed room the feed renamed still passes the room check; its count shows 0 and the new name is printed", async () => {
    const renamed = MOHAWK_EVENTS.map((e) =>
      (e.location as { name: string }).name === "Mohawk Outdoor" ? { ...e, location: { name: "Mohawk Outside" } } : e,
    );
    const r = await checkSource(mohawk(MOHAWK_ROOMS), mohawkDeps(renamed).deps, DRY_RUN);
    expect(r.checks.find((c) => c.name === "room")).toEqual({
      name: "room",
      passed: true,
      measured: '2 of 4 events are in rooms "Mohawk Indoor" (2), "Mohawk Outdoor" (0); dropped rooms: mohawk outside (2)',
    });
    expect(r.dropped.other_room).toBe(2);
  });

  test("the room check lists every dropped room by count, most first, and counts dropped events naming no room", async () => {
    const unnamed = MOHAWK_EVENTS.map((e) =>
      (e.location as { name: string }).name === "Mohawk Outdoor" ? { ...e, location: {} } : e,
    );
    const feed = [...unnamed, OTHER_ROOM_EVENT, prekindleEvent(6, "2027-01-13", "Patio"), prekindleEvent(7, "2027-01-14", "Patio")];
    const r = await checkSource(mohawk(MOHAWK_ROOMS), mohawkDeps(feed).deps, DRY_RUN);
    expect(r.checks.find((c) => c.name === "room")).toEqual({
      name: "room",
      passed: true,
      measured:
        '2 of 7 events are in rooms "Mohawk Indoor" (2), "Mohawk Outdoor" (0); dropped rooms: patio (2), side stage (1); 2 dropped events name no room',
    });
    expect(r.dropped.other_room).toBe(5);
  });

  test("with no room named, the two-room feed still fails the room check, naming the rooms", async () => {
    const r = await checkSource(mohawk(undefined), mohawkDeps(MOHAWK_EVENTS).deps, DRY_RUN);
    const room = r.checks.find((c) => c.name === "room")!;
    expect(room.passed).toBe(false);
    expect(room.measured).toContain("the feed names 2 rooms (mohawk outdoor, mohawk indoor)");
    expect(room.measured).toContain("set fetch_config.room_name");
    expect(r.outcome).toBe("failed");
    expect(r.content_hash).toBeNull();
  });

  test("a single room_name keeps one room, and a one-name list reads exactly like it", async () => {
    const single = await checkSource(mohawk("Mohawk Indoor"), mohawkDeps(MOHAWK_EVENTS).deps, DRY_RUN);
    expect(single.checks.find((c) => c.name === "room")).toEqual({
      name: "room",
      passed: true,
      measured: '2 of 4 events are in room "Mohawk Indoor"',
    });
    expect(single.dropped).toEqual({ feed_excluded: 0, other_room: 2, undated: 0, past: 1, far_future: 0 });
    expect(single.events_kept).toBe(1);
    const listOfOne = await checkSource(mohawk(["Mohawk Indoor"]), mohawkDeps(MOHAWK_EVENTS).deps, DRY_RUN);
    expect(listOfOne).toEqual(single);
  });
});

describe("checkSource: stored events in a room the recipe does not list", () => {
  /** The event list an agent's refresh stamps for this recipe and feed on the pinned run date. */
  async function stampMohawk(roomName: unknown, events: Array<Record<string, unknown>>): Promise<StoredEvent[]> {
    const dry = await checkSource(mohawk(roomName), mohawkDeps(events).deps, DRY_RUN);
    const marking = mohawkDeps(events);
    await checkSource(mohawk(roomName), marking.deps, markAgainst(dry.content_hash!));
    return (marking.writes[0].body as { events: StoredEvent[] }).events;
  }

  /** The feed with one room's events filed under another name, or under none when `to` is undefined. */
  function moveRoom(events: Array<Record<string, unknown>>, from: string, to: string | undefined) {
    return events.map((e) => ((e.location as { name?: string }).name === from ? { ...e, location: to === undefined ? {} : { name: to } } : e));
  }

  const RENAMED = moveRoom(MOHAWK_EVENTS, "Mohawk Outdoor", "Mohawk Outside");

  test("a listed room renamed fails the room check, naming the room and the count, and nothing reads as gone", async () => {
    const stored = await stampMohawk(MOHAWK_ROOMS, MOHAWK_EVENTS);
    const { deps: d, writes } = mohawkDeps(RENAMED);
    const r = await checkSource(mohawk(MOHAWK_ROOMS, { last_events: stored }), d, CONFIRM);
    expect(r.checks.find((c) => c.name === "room")).toEqual({
      name: "room",
      passed: false,
      measured:
        '2 stored events now file under "Mohawk Outside", which room_name does not list; ' +
        '2 of 4 events are in rooms "Mohawk Indoor" (2), "Mohawk Outdoor" (0); dropped rooms: mohawk outside (2)',
    });
    expect(r.checks.filter((c) => !c.passed).map((c) => c.name)).toEqual(["room"]);
    expect(r.outcome).toBe("failed");
    expect(r.event_changes).toBeNull();
    expect(r.stamped).toBe(false);
    expect(r.failure_recorded).toBe(true);
    expect(r.reason).toContain('room: 2 stored events now file under "Mohawk Outside", which room_name does not list');
    expect(writes.map((w) => w.path)).toEqual(["/admin/sources/failure"]);
  });

  test("the room is named even when the events it took away fail another check too", async () => {
    const stored = await stampMohawk(MOHAWK_ROOMS, MOHAWK_EVENTS);
    const r = await checkSource(mohawk(MOHAWK_ROOMS, { last_events: stored }), mohawkDeps(RENAMED, { storedUpcoming: 3 }).deps, DRY_RUN);
    expect(r.checks.filter((c) => !c.passed).map((c) => c.name)).toEqual(["room", "count"]);
    expect(r.reason).toContain('2 stored events now file under "Mohawk Outside"');
  });

  test("a single room_name gets the same check", async () => {
    const stored = await stampMohawk("Mohawk Outdoor", MOHAWK_EVENTS);
    const r = await checkSource(mohawk("Mohawk Outdoor", { last_events: stored }), mohawkDeps(RENAMED, { storedUpcoming: 2 }).deps, DRY_RUN);
    expect(r.checks.find((c) => c.name === "room")).toEqual({
      name: "room",
      passed: false,
      measured: '2 stored events now file under "Mohawk Outside", which room_name does not list; 0 of 4 events are in room "Mohawk Outdoor"',
    });
    expect(r.outcome).toBe("failed");
  });

  test("stored events split across unlisted rooms, or naming no room, are each counted", async () => {
    const stored = await stampMohawk(MOHAWK_ROOMS, MOHAWK_EVENTS);
    const split = MOHAWK_EVENTS.map((e, i) => (i === 0 ? { ...e, location: { name: "Mohawk Outside" } } : i === 2 ? { ...e, location: { name: "Patio" } } : e));
    const splitRoom = (await checkSource(mohawk(MOHAWK_ROOMS, { last_events: stored }), mohawkDeps(split).deps, DRY_RUN)).checks.find(
      (c) => c.name === "room",
    )!;
    expect(splitRoom.passed).toBe(false);
    expect(splitRoom.measured).toStartWith('2 stored events now file under rooms room_name does not list: "Mohawk Outside" (1), "Patio" (1); ');

    // One stored show listed under two unlisted rooms counts once in the total.
    const twice = [MOHAWK_EVENTS[1], MOHAWK_EVENTS[2], { ...MOHAWK_EVENTS[0], location: { name: "Alt A" } }, { ...MOHAWK_EVENTS[0], location: { name: "Alt B" } }];
    const twiceRoom = (await checkSource(mohawk(MOHAWK_ROOMS, { last_events: stored }), mohawkDeps(twice).deps, DRY_RUN)).checks.find(
      (c) => c.name === "room",
    )!;
    expect(twiceRoom.measured).toStartWith('1 stored event now files under rooms room_name does not list: "Alt A" (1), "Alt B" (1); ');

    const unnamed = moveRoom(MOHAWK_EVENTS, "Mohawk Outdoor", undefined);
    const unnamedRoom = (await checkSource(mohawk(MOHAWK_ROOMS, { last_events: stored }), mohawkDeps(unnamed).deps, DRY_RUN)).checks.find(
      (c) => c.name === "room",
    )!;
    expect(unnamedRoom.passed).toBe(false);
    expect(unnamedRoom.measured).toStartWith("2 stored events now name no room; ");
  });

  test("a listed room with no events this run still passes when no dropped event is stored (a seasonal room)", async () => {
    const stored = await stampMohawk(MOHAWK_ROOMS, MOHAWK_EVENTS);
    const offSeason = [...MOHAWK_EVENTS.filter((e) => (e.location as { name: string }).name !== "Mohawk Outdoor"), OTHER_ROOM_EVENT];
    const r = await checkSource(mohawk(MOHAWK_ROOMS, { last_events: stored }), mohawkDeps(offSeason).deps, DRY_RUN);
    const room = r.checks.find((c) => c.name === "room")!;
    expect(room.passed).toBe(true);
    expect(room.measured).toBe('2 of 3 events are in rooms "Mohawk Indoor" (2), "Mohawk Outdoor" (0); dropped rooms: side stage (1)');
    expect(r.outcome).toBe("changed");
    expect(r.event_changes!.gone.count).toBe(2);
  });

  test("new events in an unlisted room whose keys are not stored pass (another venue's room on a shared feed)", async () => {
    const stored = await stampMohawk(MOHAWK_ROOMS, MOHAWK_EVENTS);
    const shared = [...MOHAWK_EVENTS, OTHER_ROOM_EVENT, prekindleEvent(6, "2027-01-15", "Another Venue")];
    const { deps: d, writes } = mohawkDeps(shared);
    const r = await checkSource(mohawk(MOHAWK_ROOMS, { last_events: stored }), d, CONFIRM);
    expect(r.checks.every((c) => c.passed)).toBe(true);
    expect(r.outcome).toBe("unchanged");
    expect(r.stamped).toBe(true);
    expect(writes.map((w) => w.path)).toEqual(["/admin/sources/refresh"]);
  });

  test("an event the listed rooms still hold is not matched by a same-keyed event in another room", async () => {
    // With no page URL, events key by date and normalised title, so another
    // venue's same-titled show that night shares the key.
    const noUrl = (e: Record<string, unknown>) => {
      const { url: _url, ...rest } = e;
      return rest;
    };
    const feed = MOHAWK_EVENTS.map(noUrl);
    const stored = await stampMohawk(MOHAWK_ROOMS, feed);
    expect(stored.every((e) => e.key.startsWith("dt:"))).toBe(true);
    const twin = noUrl({ ...prekindleEvent(2, "2027-01-15", "Another Venue") });
    const r = await checkSource(mohawk(MOHAWK_ROOMS, { last_events: stored }), mohawkDeps([...feed, twin]).deps, DRY_RUN);
    expect(r.checks.find((c) => c.name === "room")!.passed).toBe(true);
    expect(r.outcome).toBe("unchanged");

    // A date-and-title keyed room renamed still fails.
    const renamed = await checkSource(
      mohawk(MOHAWK_ROOMS, { last_events: stored }),
      mohawkDeps(moveRoom(feed, "Mohawk Outdoor", "Mohawk Outside")).deps,
      DRY_RUN,
    );
    expect(renamed.checks.find((c) => c.name === "room")!.measured).toStartWith('2 stored events now file under "Mohawk Outside"');

    // A cancelled show is still gone when another venue's different show that
    // night shares its title, and so its date-and-title key: the hashes differ.
    const cancelled = feed.filter((e) => e.name !== "Synthetic Act 2");
    const otherShow = { ...twin, offers: { lowPrice: "35.00" } };
    const gone = await checkSource(mohawk(MOHAWK_ROOMS, { last_events: stored }), mohawkDeps([...cancelled, otherShow]).deps, DRY_RUN);
    expect(gone.checks.find((c) => c.name === "room")!.passed).toBe(true);
    expect(gone.event_changes!.gone).toEqual({ count: 1, sample: [{ date: "2027-01-15", title: "Synthetic Act 2" }] });
  });

  test("a recipe written after the list was stamped still fails the check: the rename is judged whatever the recipe's age", async () => {
    const stored = await stampMohawk(MOHAWK_ROOMS, MOHAWK_EVENTS);
    for (const [refreshed, recipe] of [
      ["2026-12-20T00:00:00Z", "2026-12-21T00:00:00Z"],
      ["2026-12-21T00:00:00Z", "2026-12-20T00:00:00Z"],
    ]) {
      const row = mohawk(MOHAWK_ROOMS, { last_events: stored, last_refreshed_at: refreshed, recipe_checked_at: recipe });
      const r = await checkSource(row, mohawkDeps(RENAMED).deps, DRY_RUN);
      expect(r.checks.find((c) => c.name === "room")!.passed).toBe(false);
      expect(r.event_changes).toBeNull();
    }
  });

  /** A list-route row whose source read fails the first `failures` times it is asked for. */
  function flakyRead(stored: StoredEvent[], failures: number, world: World = {}) {
    const { last_events: _omitted, ...listRow } = mohawk(MOHAWK_ROOMS);
    const { deps: d, writes } = mohawkDeps(RENAMED, { row: mohawk(MOHAWK_ROOMS, { last_events: stored }), ...world });
    const get = d.client.get as ReturnType<typeof mock>;
    const answer = get.getMockImplementation()!;
    let reads = 0;
    get.mockImplementation(async (path: string, ...rest: unknown[]) => {
      if (path === "/admin/sources/venue/166" && reads++ < failures) throw new APIError(500, undefined, "read failed");
      return answer(path, ...rest);
    });
    return { listRow, deps: d, writes };
  }

  test("a failed early read of the stored list leaves a failing source failed and recorded, as before", async () => {
    const stored = await stampMohawk(MOHAWK_ROOMS, MOHAWK_EVENTS);
    const { listRow, deps: d, writes } = flakyRead(stored, Infinity, { storedUpcoming: 3 });
    const r = await checkSource(listRow, d, CONFIRM);
    expect(r.outcome).toBe("failed");
    expect(r.failure_recorded).toBe(true);
    expect(r.checks.filter((c) => !c.passed).map((c) => c.name)).toEqual(["count"]);
    expect(writes.map((w) => w.path)).toEqual(["/admin/sources/failure"]);
  });

  test("when the early read fails and the later one succeeds, the room move is still judged before comparing", async () => {
    const stored = await stampMohawk(MOHAWK_ROOMS, MOHAWK_EVENTS);
    const { listRow, deps: d, writes } = flakyRead(stored, 1);
    const r = await checkSource(listRow, d, CONFIRM);
    expect(r.outcome).toBe("failed");
    expect(r.event_changes).toBeNull();
    expect(r.reason).toContain('room: 2 stored events now file under "Mohawk Outside"');
    expect(writes.map((w) => w.path)).toEqual(["/admin/sources/failure"]);
  });

  test("a source with no stored list behaves as before: the room check passes and the hash is compared", async () => {
    const before = await checkSource(mohawk(MOHAWK_ROOMS), mohawkDeps(RENAMED).deps, DRY_RUN);
    expect(before.checks.find((c) => c.name === "room")!.passed).toBe(true);
    expect(before.compared_with).toBe("content hash");
    expect(before.outcome).toBe("changed");

    // A server that stores no lists answers with no last_events key at all.
    const { last_events: _omitted, ...oldServerRow } = mohawk(MOHAWK_ROOMS);
    const old = await checkSource(oldServerRow, mohawkDeps(RENAMED, { row: oldServerRow as SourceDetail }).deps, DRY_RUN);
    expect(old.checks).toEqual(before.checks);
    expect(old.compared_with).toBe("content hash");
  });

  test("a row from the list route is read for its stored list before the checks are judged", async () => {
    const stored = await stampMohawk(MOHAWK_ROOMS, MOHAWK_EVENTS);
    const { last_events: _omitted, ...listRow } = mohawk(MOHAWK_ROOMS);
    const { deps: d } = mohawkDeps(RENAMED, { row: mohawk(MOHAWK_ROOMS, { last_events: stored }) });
    const r = await checkSource(listRow, d, DRY_RUN);
    expect(r.outcome).toBe("failed");
    expect(r.reason).toContain('2 stored events now file under "Mohawk Outside"');
    const reads = (d.client.get as ReturnType<typeof mock>).mock.calls.map((c) => c[0]).filter((p) => p === "/admin/sources/venue/166");
    expect(reads).toHaveLength(1);
  });

  test("--mark-refreshed does not mark a source whose stored events moved room, and records nothing", async () => {
    const stored = await stampMohawk(MOHAWK_ROOMS, MOHAWK_EVENTS);
    const dry = await checkSource(mohawk(MOHAWK_ROOMS), mohawkDeps(RENAMED).deps, DRY_RUN);
    const { deps: d, writes } = mohawkDeps(RENAMED);
    const r = await checkSource(mohawk(MOHAWK_ROOMS, { last_events: stored }), d, markAgainst(dry.content_hash!));
    expect(r.outcome).toBe("failed");
    expect(r.stamped).toBe(false);
    expect(writes).toEqual([]);
  });
});

describe("sharedFetchPlan", () => {
  const direct: FeedFetcher = async (url) => ({ body: "", url });
  const at = (url: string) => mohawk(MOHAWK_ROOMS, { fetch_config: { fetch: [{ url }] } });

  test("sources naming one recipe URL get one shared fetcher; a URL named once, or a recipe that does not parse, fetches directly", () => {
    const sources = [at(PREKINDLE_URL), at("https://feed.example/alone"), mohawk(undefined, { fetch_config: {} }), at(PREKINDLE_URL)];
    const fetcherFor = sharedFetchPlan(sources, direct);
    const first = fetcherFor(0);
    expect(first).not.toBe(direct);
    expect(fetcherFor(1)).toBe(direct);
    expect(fetcherFor(2)).toBe(direct);
    expect(fetcherFor(3)).toBe(first);
  });

  test("tribe recipes whose recorded start_date differs share one fetcher: the run date replaces it", () => {
    const tribeAt = (url: string) =>
      source({ entity_id: TRIBE_VENUE.id, fetch_kind: "tribe-events-rest", fetch_config: { fetch: [{ url }] } });
    const base = "https://www.birchmere.com/wp-json/tribe/events/v1/events?per_page=50";
    const fetcherFor = sharedFetchPlan([tribeAt(`${base}&start_date=2026-06-01`), tribeAt(`${base}&start_date=<today>`)], direct);
    const first = fetcherFor(0);
    expect(first).not.toBe(direct);
    expect(fetcherFor(1)).toBe(first);
  });

  test("interleaved groups each share their own fetcher", async () => {
    const sent: string[] = [];
    const counting: FeedFetcher = async (url) => {
      sent.push(url);
      return { body: "", url };
    };
    const OTHER = "https://www.prekindle.com/api/events/organizer-markup/1000000000000000003";
    const fetcherFor = sharedFetchPlan([at(PREKINDLE_URL), at(OTHER), at(PREKINDLE_URL), at(OTHER)], counting);
    const fetchers = [0, 1, 2, 3].map(fetcherFor);
    expect(fetchers[2]).toBe(fetchers[0]);
    expect(fetchers[3]).toBe(fetchers[1]);
    expect(fetchers[1]).not.toBe(fetchers[0]);
    for (const [i, f] of fetchers.entries()) await f(i % 2 === 0 ? PREKINDLE_URL : OTHER);
    expect(sent).toEqual([PREKINDLE_URL, OTHER]);
  });

  test("asking out of order, twice or past the end throws instead of losing the sharing", () => {
    const sources = [at(PREKINDLE_URL), at(PREKINDLE_URL)];
    expect(() => sharedFetchPlan(sources, direct)(1)).toThrow(/asked for source 1, expected 0 of 2/);
    const fetcherFor = sharedFetchPlan(sources, direct);
    fetcherFor(0);
    expect(() => fetcherFor(0)).toThrow(/asked for source 0, expected 1 of 2/);
    fetcherFor(1);
    expect(() => fetcherFor(2)).toThrow(/asked for source 2, expected 2 of 2/);
  });
});

describe("checkSource: what an adapter is handed", () => {
  test("each page comes with the URL that answered, the venue's zone and window, and the parsed recipe", async () => {
    const config = { fetch: [{ url: TRIBE_URL }], room_name: "The Birchmere Music Hall", notes: "prose" };
    const page1 = fixture("tribe-events-rest-venue-1858-page1.json");
    const page2 = fixture("tribe-events-rest-venue-1858-page2.json");
    const first = tribeEventsRestAdapter.firstUrl({ url: TRIBE_URL }, "2026-12-20");
    const next = JSON.parse(page1).next_rest_url;
    const world = deps({ venue: TRIBE_VENUE }, { bodies: { [first]: page1, [next]: page2 }, now: "2026-12-21T03:00:00Z" });
    // Widened so the spy records the context the runner passes beside the body.
    const parse = spyOn(tribeEventsRestAdapter as ContextFeedAdapter, "parsePage");
    try {
      await checkSource(source({ entity_id: TRIBE_VENUE.id, fetch_kind: "tribe-events-rest", fetch_config: config }), world.deps, DRY_RUN);
      // 03:00 UTC on Dec 21 is still Dec 20 in New York.
      const run = {
        window: { today: "2026-12-20", boundDay: "2028-06-20" },
        zone: "America/New_York",
        recipe: { url: TRIBE_URL, roomNames: ["The Birchmere Music Hall"] },
      };
      expect(parse.mock.calls).toEqual([
        [page1, { ...run, url: first }],
        [page2, { ...run, url: next }],
      ]);
    } finally {
      parse.mockRestore();
    }
  });
});

describe("checkSource: failures of our own API record nothing", () => {
  test("a failed venue search is an error, not a venue that does not resolve", async () => {
    const { deps: d, writes } = deps({ searchBroken: true });
    const r = await checkSource(source(), d, CONFIRM);
    expect(r.outcome).toBe("error");
    expect(r.reason).toContain("search failed");
    expect(writes).toEqual([]);
  });

  test("a stored-count response without a usable total is an error, not zero", async () => {
    for (const storedBody of [{}, { total: "4" }, { total: -1 }]) {
      const { deps: d, writes } = deps({ storedBody });
      const r = await checkSource(source(), d, CONFIRM);
      expect(r.outcome).toBe("error");
      expect(r.reason).toContain("no usable total");
      expect(writes).toEqual([]);
    }
  });
});

describe("checkSource: the stored event list", () => {
  /** The fixture's event list as --confirm stamps it on the pinned run date. */
  async function stampedList(): Promise<{ hash: string; events: StoredEvent[] }> {
    // A source with nothing stored reads as changed, which --confirm leaves
    // unstamped, so stamp it the way an agent does after its refresh.
    const hash = await fixtureHash();
    const marked = deps({});
    await checkSource(source(), marked.deps, markAgainst(hash));
    const body = marked.writes[0].body as { content_hash: string; events: StoredEvent[] };
    return { hash: body.content_hash, events: body.events };
  }

  test("a source with no stored list reads as changed on its first run, compared by its hash", async () => {
    const { deps: d, writes } = deps({});
    const r = await checkSource(source({ last_events: null, last_content_hash: null }), d, CONFIRM);
    expect(r.outcome).toBe("changed");
    expect(r.compared_with).toBe("content hash");
    expect(r.event_changes).toBeNull();
    expect(writes).toEqual([]);
  });

  test("a source with no stored list whose stored hash still matches reads unchanged, and --confirm stamps its first list", async () => {
    const { hash, events } = await stampedList();
    const { deps: d, writes } = deps({});
    const r = await checkSource(source({ last_events: null, last_content_hash: hash }), d, CONFIRM);
    expect(r.outcome).toBe("unchanged");
    expect(r.compared_with).toBe("content hash");
    expect(writes).toEqual([stampOf(hash, events)]);
  });

  test("the stamped list holds every upcoming event with its feed id as key", async () => {
    const { events } = await stampedList();
    expect(events.map((e) => [e.key, e.date])).toEqual([
      ["id:1396781", "2026-12-31"],
      ["id:1704411", "2027-01-15"],
      ["id:1653822", "2027-01-16"],
      ["id:1566299", "2027-02-13"],
      ["id:1617107", "2027-05-08"],
    ]);
    for (const e of events) expect(e.hash).toMatch(/^[0-9a-f]{64}$/);
    expect(events[1].title).toBe("Kenny G, Will Downing");
  });

  test("a show whose date passed since the stamp does not by itself make the source changed", async () => {
    const { hash, events } = await stampedList();
    // 2026-12-31 has passed on this run date; the feed still lists it, or has dropped it.
    for (const body of [undefined, aegBody((doc) => dropEvent(doc, 1))]) {
      const { deps: d, writes } = deps({}, { now: "2027-01-02T18:00:00Z", ...(body ? { bodies: body } : {}) });
      const r = await checkSource(source({ last_content_hash: hash, last_events: events }), d, CONFIRM);
      expect(r.outcome).toBe("unchanged");
      expect(r.compared_with).toBe("event list");
      expect(r.event_changes).toEqual({
        new: { count: 0, sample: [] },
        changed: { count: 0, sample: [] },
        gone: { count: 0, sample: [] },
      });
      // The fingerprint moved with the passed event; --confirm stamps it and the list without it.
      expect(r.content_hash).not.toBe(hash);
      expect(writes).toEqual([stampOf(r.content_hash, events.slice(1))]);
    }
  });

  test("a new, a changed and a gone event each read as changed, and the report names which", async () => {
    const { hash, events } = await stampedList();
    const run = async (body: Record<string, string>) => {
      const { deps: d, writes } = deps({}, { bodies: body });
      const r = await checkSource(source({ last_content_hash: hash, last_events: events }), d, CONFIRM);
      expect(r.outcome).toBe("changed");
      expect(writes).toEqual([]);
      return r.event_changes!;
    };

    const added = await run(
      aegBody((doc) => {
        doc.events.push({ ...doc.events[2], eventId: "2000001", eventDateTime: "2027-03-03T20:00:00", title: { headlinersText: "Someone New" } });
        doc.meta.total = 7;
      }),
    );
    expect(added.new).toEqual({ count: 1, sample: [{ date: "2027-03-03", title: "Someone New" }] });
    expect([added.changed.count, added.gone.count]).toEqual([0, 0]);

    const edited = await run(aegBody((doc) => (doc.events[2].doorPriceLow = "$99.00")));
    expect(edited.changed).toEqual({ count: 1, sample: [{ date: "2027-01-15", title: "Kenny G, Will Downing" }] });
    expect([edited.new.count, edited.gone.count]).toEqual([0, 0]);

    const removed = await run(aegBody((doc) => dropEvent(doc, 3)));
    expect(removed.gone).toEqual({ count: 1, sample: [{ date: "2027-01-16", title: events[2].title }] });
    expect([removed.new.count, removed.changed.count]).toEqual([0, 0]);

    // A late cancellation: the feed keeps the event but marks it off.
    const cancelled = await run(aegBody((doc) => (doc.events[5].active = false)));
    expect(cancelled.gone).toEqual({ count: 1, sample: [{ date: "2027-05-08", title: events[4].title }] });
  });

  test("an event moved to another day under the same id reads as changed, not gone and new", async () => {
    const { hash, events } = await stampedList();
    const body = aegBody((doc) => (doc.events[2].eventDateTime = "2027-01-22T19:00:00"));
    const r = await checkSource(source({ last_content_hash: hash, last_events: events }), deps({}, { bodies: body }).deps, DRY_RUN);
    expect(r.event_changes!.changed).toEqual({ count: 1, sample: [{ date: "2027-01-22", title: "Kenny G, Will Downing" }] });
    expect([r.event_changes!.new.count, r.event_changes!.gone.count]).toEqual([0, 0]);
  });

  test("--confirm on an unchanged source stamps the hash and the list, and the next run reads unchanged", async () => {
    const { hash, events } = await stampedList();
    const row = source({ last_content_hash: hash, last_events: events });
    const world = deps({ row });
    const r = await checkSource(row, world.deps, CONFIRM);
    expect(r.outcome).toBe("unchanged");
    expect(r.stamped).toBe(true);
    expect(world.writes).toEqual([stampOf(hash, events)]);

    const reread = (await selectSources(world.deps.client, { entityType: "venue", entityId: "1486" })).run[0];
    expect((reread as SourceDetail).last_events).toEqual(events);
    const next = await checkSource(reread, world.deps, DRY_RUN);
    expect(next.outcome).toBe("unchanged");
    expect(next.compared_with).toBe("event list");
  });

  test("--mark-refreshed stamps the list with the hash, and refuses both when the fingerprint moved", async () => {
    const { hash, events } = await stampedList();
    const marked = deps({});
    const r = await checkSource(source({ last_content_hash: "an older hash", last_events: events.slice(1) }), marked.deps, markAgainst(hash));
    expect(r.outcome).toBe("changed");
    expect(r.event_changes!.new.count).toBe(1);
    expect(marked.writes).toEqual([stampOf(hash, events)]);

    const refused = deps({});
    const r2 = await checkSource(source({ last_events: events.slice(1) }), refused.deps, markAgainst(OTHER_HASH));
    expect(r2.stamped).toBe(false);
    expect(refused.writes).toEqual([]);
  });

  test("a row from the list route is read again for its stored list, and a failed read is only that source's error", async () => {
    const { hash, events } = await stampedList();
    const { last_events: _omitted, ...listRow } = source({ last_content_hash: hash, last_events: events });
    const world = deps({ row: source({ last_content_hash: hash, last_events: events }) });
    const r = await checkSource(listRow, world.deps, DRY_RUN);
    expect(r.outcome).toBe("unchanged");
    expect(r.compared_with).toBe("event list");
    expect((world.deps.client.get as ReturnType<typeof mock>).mock.calls.map((c) => c[0])).toContain("/admin/sources/venue/1486");

    const gone = deps({});
    (gone.deps.client.get as ReturnType<typeof mock>).mockImplementation(async (path: string) => {
      if (path === "/admin/sources/venue/1486") throw new APIError(404, undefined, "Source config not registered for this entity");
      if (path === "/venues/search") return { venues: [AEG_VENUE] };
      if (/^\/venues\/\d+\/shows$/.test(path)) return { total: 0 };
      if (/^\/venues\/\d+$/.test(path)) return AEG_VENUE;
      throw new Error(`unexpected GET ${path}`);
    });
    const failed = await checkSource(listRow, gone.deps, CONFIRM);
    expect(failed.outcome).toBe("error");
    expect(failed.reason).toContain("Source config not registered");
    expect(gone.writes).toEqual([]);
  });

  test("a server that does not store lists is compared by hash and stamped without a list", async () => {
    const hash = await fixtureHash();
    const { last_events: _omitted, ...oldServerRow } = source({ last_content_hash: hash });
    for (const mode of [CONFIRM, markAgainst(hash)]) {
      const world = deps({ row: oldServerRow as SourceDetail });
      const r = await checkSource(oldServerRow, world.deps, mode);
      expect(r.outcome).toBe("unchanged");
      expect(r.compared_with).toBe("content hash");
      expect(r.stamped).toBe(true);
      expect(world.writes).toEqual([
        { method: "POST", path: "/admin/sources/refresh", body: { entity_type: "venue", entity_id: 1486, content_hash: hash } },
      ]);
    }
  });

  test("a feed with more upcoming events than a stored list holds fails before anything is stamped", async () => {
    const body = aegBody((doc) => {
      const template = doc.events[2];
      doc.events = Array.from({ length: MAX_STORED_EVENTS + 1 }, (_, i) => ({
        ...template,
        eventId: String(3000000 + i),
        title: { headlinersText: `Act ${i}` },
      }));
      doc.meta.total = doc.events.length;
    });
    const { deps: d, writes } = deps({}, { bodies: body });
    const r = await checkSource(source({ last_events: [] }), d, CONFIRM);
    expect(r.outcome).toBe("failed");
    expect(r.reason).toContain(`holds at most ${MAX_STORED_EVENTS}`);
    expect(writes.map((w) => w.path)).toEqual(["/admin/sources/failure"]);
  });

  test("the text lines name the counts and a sample, with titles made printable", () => {
    const report = {
      compared_with: "event list",
      event_changes: {
        new: { count: 5, sample: [{ date: "2027-01-01", title: "A\u001b[31m" }, { date: "2027-01-02", title: "" }] },
        changed: { count: 0, sample: [] },
        gone: { count: 1, sample: [{ date: "2027-02-01", title: "C" }] },
      },
    } as unknown as Parameters<typeof changeLines>[0];
    const lines = changeLines(report);
    expect(lines[0]).toBe("5 new, 0 changed, 1 gone since the last stamp");
    expect(lines[1]).toStartWith("  new: 2027-01-01 A");
    expect(lines[1]).not.toContain("\u001b");
    expect(lines[1]).toContain("2027-01-02 (no title); and 3 more");
    expect(lines[2]).toBe("  gone: 2027-02-01 C");
    expect(changeLines({ ...report, compared_with: "content hash", event_changes: null })).toEqual([
      "no stored event list; compared by content hash",
    ]);
  });
});

describe("writeMode", () => {
  test("maps the flags, and --mark-refreshed stands alone for one source", () => {
    expect(writeMode({})).toEqual(DRY_RUN);
    expect(writeMode({ confirm: true })).toEqual(CONFIRM);
    expect(writeMode({ markRefreshed: ` ${"AB".repeat(32)} ` })).toEqual(markAgainst("ab".repeat(32)));
    expect(() => writeMode({ markRefreshed: OTHER_HASH, stale: "5" })).toThrow(/one named source, not --stale/);
    expect(() => writeMode({ markRefreshed: OTHER_HASH, confirm: true })).toThrow(/drop --confirm/);
    for (const bad of ["", "abc", "g".repeat(64), "0".repeat(65)]) {
      expect(() => writeMode({ markRefreshed: bad })).toThrow(/64-character content hash/);
    }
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
    source({ entity_id: 1, fetch_kind: "dice-widget" }),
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
    // Selection reads only the list; each source's stored event list is read when it is checked.
    expect(get.mock.calls.map((c) => c[0])).toEqual(["/admin/sources"]);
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
    const changed = await checkSource(source(), deps({}).deps, DRY_RUN);
    const failed = await checkSource(source(), deps({}, { fetchError: "x" }).deps, DRY_RUN);
    const summary = summarize([changed, failed], [source({ entity_id: 9, fetch_kind: "dice-widget" })]);
    expect(summary).toEqual({ sources: 2, unchanged: 0, changed: 1, failed: 1, errors: 0, no_adapter: 1 });
    expect(summaryLine(summary, DRY_RUN)).toBe(
      "2 source(s) run: 0 unchanged, 1 changed (needs an agent refresh), 1 failed, 0 errors; 1 registered source(s) with no adapter. Dry run: nothing was written",
    );
    expect(summaryLine(summary, CONFIRM)).not.toContain("Dry run");
    expect(summaryLine(summary, markAgainst(OTHER_HASH))).toContain("1 changed, 1 failed");
  });
});

describe("runSourcesRun", () => {
  const env = { name: "test", url: "http://unused.invalid", token: "unused" } as unknown as EnvironmentConfig;
  let out: string[];
  let writeSpy: ReturnType<typeof spyOn>;
  let err: string[];
  let errSpy: ReturnType<typeof spyOn>;
  beforeEach(() => {
    out = [];
    writeSpy = spyOn(process.stdout, "write").mockImplementation(((chunk: string) => {
      out.push(String(chunk));
      return true;
    }) as typeof process.stdout.write);
    err = [];
    errSpy = spyOn(process.stderr, "write").mockImplementation(((chunk: string) => {
      err.push(String(chunk));
      return true;
    }) as typeof process.stderr.write);
    process.exitCode = 0;
  });
  afterEach(() => {
    writeSpy.mockRestore();
    errSpy.mockRestore();
    process.exitCode = 0;
  });

  async function run(world: { deps: RunDeps }, opts: RunOptions) {
    out = [];
    await runSourcesRun(env, opts, () => world.deps);
    return JSON.parse(out.join(""));
  }

  test("--json prints one JSON document with the reports and summary, and exit code 0 for a changed source", async () => {
    const world = deps({});
    const doc = await run(world, { entityType: "venue", entityId: "1486", json: true });
    expect(doc.confirm).toBe(false);
    expect(doc.mark_refreshed_against).toBeNull();
    expect(doc.sources).toHaveLength(1);
    expect(doc.sources[0]).toMatchObject({ entity_type: "venue", entity_id: 1486, outcome: "changed", stamped: false });
    for (const gone of ["shows_created", "shows_skipped", "show_errors", "backfill_errors", "imported"]) {
      expect(doc.sources[0]).not.toHaveProperty(gone);
      expect(doc.summary).not.toHaveProperty(gone);
    }
    expect(doc.no_adapter).toEqual([]);
    expect(doc.summary).toEqual({ sources: 1, unchanged: 0, changed: 1, failed: 0, errors: 0, no_adapter: 0 });
    expect(process.exitCode).toBe(0);
    expect(world.writes).toEqual([]);
  });

  test("--json and the text report carry what the event list comparison found", async () => {
    const hash = await fixtureHash();
    const stamp = deps({ row: source() });
    await run(stamp, { entityType: "venue", entityId: "1486", markRefreshed: hash, json: true });
    const events = (stamp.writes[0].body as { events: StoredEvent[] }).events;

    const body = aegBody((doc) => dropEvent(doc, 3));
    const world = deps({ row: source({ last_content_hash: hash, last_events: events }) }, { bodies: body });
    const doc = await run(world, { entityType: "venue", entityId: "1486", json: true });
    expect(doc.sources[0]).toMatchObject({
      outcome: "changed",
      compared_with: "event list",
      event_changes: { new: { count: 0 }, changed: { count: 0 }, gone: { count: 1, sample: [{ date: "2027-01-16" }] } },
    });

    err.length = 0;
    await runSourcesRun(env, { entityType: "venue", entityId: "1486" }, () => world.deps);
    expect(err.join("")).toContain("0 new, 0 changed, 1 gone since the last stamp");
    expect(err.join("")).toContain("gone: 2027-01-16 ");
  });

  test("--mark-refreshed stamps the current hash, and a re-run then reads unchanged", async () => {
    const world = deps({ row: source({ last_content_hash: "an older hash" }) });
    const before = await run(world, { entityType: "venue", entityId: "1486", json: true });
    expect(before.sources[0].outcome).toBe("changed");

    const marked = await run(world, { entityType: "venue", entityId: "1486", markRefreshed: before.sources[0].content_hash, json: true });
    expect(marked.mark_refreshed_against).toBe(before.sources[0].content_hash);
    expect(marked.sources[0]).toMatchObject({ outcome: "changed", stamped: true });
    expect(world.writes).toEqual([stampOf(marked.sources[0].content_hash)]);
    expect(process.exitCode).toBe(0);

    const after = await run(world, { entityType: "venue", entityId: "1486", json: true });
    expect(after.sources[0]).toMatchObject({ outcome: "unchanged", previous_content_hash: marked.sources[0].content_hash });
    expect(world.writes).toHaveLength(1);
  });

  test("--mark-refreshed that stamps nothing exits 1: a failing feed, a hash that moved on, or a source with no adapter", async () => {
    const failing = deps({ storedUpcoming: 20 });
    await run(failing, { entityType: "venue", entityId: "1486", markRefreshed: await fixtureHash(), json: true });
    expect(failing.writes).toEqual([]);
    expect(process.exitCode).toBe(1);

    process.exitCode = 0;
    const moved = deps({});
    await run(moved, { entityType: "venue", entityId: "1486", markRefreshed: OTHER_HASH, json: true });
    expect(moved.writes).toEqual([]);
    expect(process.exitCode).toBe(1);

    process.exitCode = 0;
    const noAdapter = deps({ row: source({ fetch_kind: "dice-widget" }) });
    const doc = await run(noAdapter, { entityType: "venue", entityId: "1486", markRefreshed: OTHER_HASH, json: true });
    expect(doc.sources).toEqual([]);
    expect(doc.no_adapter).toHaveLength(1);
    expect(doc.error).toContain("no adapter; stamp it with ph sources refresh");
    expect(noAdapter.writes).toEqual([]);
    expect(process.exitCode).toBe(1);
  });

  test("--mark-refreshed with --stale, with --confirm or without a hash is refused before anything is read", async () => {
    for (const extra of [{ stale: "3", entityType: undefined, entityId: undefined }, { confirm: true }, { markRefreshed: "not-a-hash" }]) {
      const world = deps({});
      const doc = await run(world, { entityType: "venue", entityId: "1486", markRefreshed: OTHER_HASH, json: true, ...extra });
      expect(doc.error).toMatch(/--mark-refreshed/);
      expect(process.exitCode).toBe(1);
      expect((world.deps.client.get as ReturnType<typeof mock>).mock.calls).toEqual([]);
      process.exitCode = 0;
    }
  });

  /** Count every feed request the run sends through its injected fetcher. */
  function countFetches(world: { deps: RunDeps }): string[] {
    const sent: string[] = [];
    const inner = world.deps.fetchText;
    world.deps.fetchText = async (url) => {
      sent.push(url);
      return inner(url);
    };
    return sent;
  }

  // Every stale row resolves to MOHAWK_VENUE through the fake venue lookup;
  // what these tests watch is the feed requests and each source's own filter.
  const OTHER_ORGANIZER_URL = "https://www.prekindle.com/api/events/organizer-markup/1000000000000000002";
  const sharedFeedRows = () => [
    mohawk(MOHAWK_ROOMS),
    mohawk("Side Stage", { entity_id: 167 }),
    mohawk(MOHAWK_ROOMS, { entity_id: 168, fetch_config: { fetch: [{ url: OTHER_ORGANIZER_URL }], room_name: MOHAWK_ROOMS } }),
  ];

  test("--stale sends one request per feed URL, and each source filters, hashes and checks it on its own", async () => {
    const body = prekindleBody([...MOHAWK_EVENTS, OTHER_ROOM_EVENT]);
    const world = deps({ venue: MOHAWK_VENUE, stale: sharedFeedRows() }, { bodies: { [PREKINDLE_URL]: body, [OTHER_ORGANIZER_URL]: body } });
    const sent = countFetches(world);
    const doc = await run(world, { stale: "5", json: true });
    expect(sent).toEqual([PREKINDLE_URL, OTHER_ORGANIZER_URL]);
    expect(doc.sources.map((s: { entity_id: number }) => s.entity_id)).toEqual([166, 167, 168]);
    expect(doc.sources.map((s: { outcome: string }) => s.outcome)).toEqual(["changed", "changed", "changed"]);
    expect(doc.sources.map((s: { events_kept: number }) => s.events_kept)).toEqual([3, 1, 3]);
    expect(doc.sources.map((s: { dropped: { other_room: number } }) => s.dropped.other_room)).toEqual([1, 4, 1]);
    expect(doc.sources[1].content_hash).not.toBe(doc.sources[0].content_hash);
    expect(doc.sources[2].content_hash).toBe(doc.sources[0].content_hash);
  });

  test("a failed shared fetch fails every source that uses it, each with the same reason", async () => {
    const world = deps({ venue: MOHAWK_VENUE, stale: sharedFeedRows().slice(0, 2) }, { fetchError: "the feed at www.prekindle.com answered HTTP 503" });
    const sent = countFetches(world);
    const doc = await run(world, { stale: "5", confirm: true, json: true });
    expect(sent).toEqual([PREKINDLE_URL]);
    const reason = "scripted check (prekindle-json): the feed at www.prekindle.com answered HTTP 503";
    expect(doc.sources).toMatchObject([
      { entity_id: 166, outcome: "failed", reason, failure_recorded: true },
      { entity_id: 167, outcome: "failed", reason, failure_recorded: true },
    ]);
    expect(world.writes.map((w) => [w.path, (w.body as { entity_id: number }).entity_id])).toEqual([
      ["/admin/sources/failure", 166],
      ["/admin/sources/failure", 167],
    ]);
    expect(process.exitCode).toBe(1);
  });

  test("a failed source sets exit code 1", async () => {
    const world = deps({}, { fetchError: "the feed at x.test answered HTTP 500" });
    const doc = await run(world, { entityType: "venue", entityId: "1486", json: true });
    expect(doc.summary.failed).toBe(1);
    expect(process.exitCode).toBe(1);
  });

  test("a selection error under --json is the JSON document, with exit code 1", async () => {
    const world = deps({});
    const doc = await run(world, { stale: "2", entityType: "venue", entityId: "1486", json: true });
    expect(doc.error).toMatch(/either/);
    expect(process.exitCode).toBe(1);
  });

  test("the text report says a changed source needs an agent refresh", async () => {
    await runSourcesRun(env, { entityType: "venue", entityId: "1486", confirm: true }, () => deps({}).deps);
    expect(err.join("")).toContain("changed: needs an agent refresh (nothing stamped)");
  });

  test("the text report says whether --mark-refreshed marked the source, and why not", async () => {
    const hash = await fixtureHash();
    const opts = { entityType: "venue", entityId: "1486" };
    await runSourcesRun(env, { ...opts, markRefreshed: hash }, () => deps({}).deps);
    expect(err.join("")).toContain("result: changed since the last stamp; refresh marked");

    err.length = 0;
    await runSourcesRun(env, { ...opts, markRefreshed: OTHER_HASH }, () => deps({}).deps);
    expect(err.join("")).toContain(`result: changed: not marked refreshed: the upcoming events now hash to ${hash}, not ${OTHER_HASH}`);

    err.length = 0;
    await runSourcesRun(env, { ...opts, markRefreshed: hash }, () => deps({ storedUpcoming: 20 }).deps);
    expect(err.join("")).toContain("result: failed: not marked refreshed: scripted check (aeg-json): count:");
  });
});

describe("checkSource: a squarespace-events source through the dry path", () => {
  const HALL: Venue = { id: 9001, name: "Example Hall", city: "Los Angeles", state: "CA", timezone: "America/Los_Angeles" };
  const PAGE = "https://www.hall.example/events";
  const JSON_URL = `${PAGE}?format=json`;
  const squarespace = (config: Record<string, unknown>) =>
    source({ entity_id: HALL.id, source_url: PAGE, fetch_kind: "squarespace-events", fetch_config: config, last_events: [] });
  /** The synthetic collection with every event in one room, plus one at 05:00 UTC Dec 21 (Dec 20 in Los Angeles). */
  function oneRoomBody(): string {
    const doc = JSON.parse(fixture("squarespace-events-synthetic.json"));
    for (const e of doc.upcoming) e.location = { addressTitle: "Example Hall" };
    doc.upcoming.push({ id: "aaaaaaaaaaaaaaaaaaaaaaa5", title: "Late Set", startDate: Date.parse("2026-12-21T05:00:00Z"), location: { addressTitle: "Example Hall" } });
    return JSON.stringify(doc);
  }

  test("reads upcoming[] in the venue's zone, keeps a date-only night under its excerpt, and writes nothing", async () => {
    const world = deps({ venue: HALL }, { bodies: { [JSON_URL]: oneRoomBody() }, now: "2026-12-21T20:00:00Z" });
    const r = await checkSource(squarespace({ fetch: [{ url: PAGE, method: "GET" }] }), world.deps, DRY_RUN);
    expect(r.kind).toBe("squarespace-events");
    expect(r.events_seen).toBe(5);
    // 05:00 UTC Dec 21 is Dec 20 in Los Angeles: past there, though Dec 21 in UTC.
    expect(r.dropped).toEqual({ feed_excluded: 0, other_room: 0, undated: 0, past: 1, far_future: 0 });
    expect(r.events_kept).toBe(4);
    expect(r.compared_with).toBe("event list");
    expect(r.event_changes?.new.count).toBe(4);
    expect(r.event_changes?.new.sample).toContainEqual({ date: "2026-12-26", title: "Band One, Band Two, Band Three" });
    expect(r.outcome).toBe("changed");
    expect(world.writes).toEqual([]);
  });

  test("the fixture's two named rooms fail the room check without room_name, and room_name keeps them", async () => {
    const world = deps({ venue: HALL }, { bodies: { [JSON_URL]: fixture("squarespace-events-synthetic.json") }, now: "2026-12-21T20:00:00Z" });
    const all = await checkSource(squarespace({ fetch: [{ url: JSON_URL }] }), world.deps, DRY_RUN);
    expect(all.checks.find((c) => c.name === "room")?.passed).toBe(false);
    const kept = await checkSource(squarespace({ fetch: [{ url: PAGE }], room_name: ["The Back Room", "The Main Room"] }), world.deps, DRY_RUN);
    expect(kept.events_kept).toBe(2);
    expect(kept.dropped.other_room).toBe(2);
    expect(world.writes).toEqual([]);
  });
});
