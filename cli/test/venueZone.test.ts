import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import { processBatch } from "../src/commands/batch";
import { submitShows } from "../src/commands/submit-show";
import { applyChanges } from "../src/commands/venue-apply";
import { APIClient } from "../src/lib/api";
import { venueZones } from "../src/lib/venueZone";

/** A show is written in its venue's own zone or left out, never on a default. */
const ENV = { url: "http://api.test", token: "phk_test" };
const realFetch = globalThis.fetch;
const realWrite = process.stderr.write;

interface Venue {
  id: number;
  name: string;
  city: string;
  state: string;
  country?: string;
  timezone?: string | null;
}
interface Stored {
  id: number;
  event_date: string;
  title: string;
  artists: { id: number; name: string }[];
  venues: Partial<Venue>[];
}

let stderr: string;
let writes: { path: string; body: Record<string, any> }[];
let lookups: string[];
let windows: string[];
let venues: Venue[];
let shows: Stored[];
/** What the zone lookup answers by "city/state/country"; a status answers that error. */
let zones: Record<string, string | null | number>;

beforeEach(() => {
  [stderr, writes, lookups, windows, venues, shows] = ["", [], [], [], [], []];
  zones = { "London/England/": "Europe/London", "London//England": "Europe/London", "El Paso/TX/": "America/Denver" };
  process.stderr.write = ((chunk: string | Uint8Array) => {
    stderr += String(chunk);
    return true;
  }) as typeof process.stderr.write;
  globalThis.fetch = (async (raw: string, init?: RequestInit) => {
    const url = new URL(raw);
    const path = url.pathname;
    const query = (key: string) => url.searchParams.get(key) ?? "";
    if ((init?.method ?? "GET") !== "GET") {
      const body = JSON.parse(String(init?.body ?? "{}"));
      if (path.includes("/radio/")) return Response.json({});
      writes.push({ path, body });
      if (path !== "/admin/venues") return Response.json({ id: 900 });
      const zone = zones[[body.city, body.state, body.country ?? ""].join("/")];
      const venue = { ...body, id: 50 + venues.length, timezone: typeof zone === "string" ? zone : null };
      venues.push(venue);
      return Response.json(venue);
    }
    if (path === "/admin/venues/timezone") {
      const place = [query("city"), query("state"), query("country")].join("/");
      lookups.push(place);
      const zone = zones[place] ?? null;
      return typeof zone === "number" ? Response.json({ detail: "no" }, { status: zone }) : Response.json({ timezone: zone });
    }
    if (path === "/venues/search") return Response.json({ venues });
    if (path === "/shows") {
      const [from, to] = [query("from_date"), query("to_date")];
      windows.push(`${from}..${to}`);
      return Response.json({ shows: shows.filter((s) => s.event_date >= from && s.event_date <= to) });
    }
    const [, kind, id] = path.split("/");
    if (kind === "shows") return Response.json(shows.find((s) => s.id === Number(id)));
    if (kind === "venues") return Response.json(venues.find((v) => v.id === Number(id)));
    return Response.json({});
  }) as unknown as typeof fetch;
});

afterEach(() => {
  process.stderr.write = realWrite;
  globalThis.fetch = realFetch;
});

const show = (city: string, state: string, extra: object = {}) => ({
  event_date: "2026-10-23",
  city,
  state,
  artists: [{ name: `Act of ${city}` }],
  venues: [{ name: `${city} Room`, city, state }],
  ...extra,
});
const submit = (items: object[], confirm = true) =>
  submitShows(new APIClient(ENV), JSON.stringify(items), confirm, { now: new Date("2026-10-01T00:00:00Z") });
type Items = Parameters<typeof processBatch>[0];
const batch = (items: object[], confirm = true) => processBatch(items as Items, ENV, confirm, { now: new Date("2026-10-01T00:00:00Z") });
const sentShows = () => writes.filter((w) => w.path === "/shows").map((w) => w.body);

describe("ph submit show at a new venue", () => {
  test("stores a date-only London show at 20:00 London, and its venue only with it", async () => {
    expect(await submit([show("London", "England")])).toMatchObject({ created: 1, failed: 0 });
    expect(writes.map((w) => w.path)).toEqual(["/shows"]);
    expect(sentShows()[0].event_date).toBe("2026-10-23T19:00:00Z");
  });

  test("converts stated doors and music in the same zone", async () => {
    await submit([show("London", "England", { doors_at: "7:00 PM", music_at: "8:30 PM" })]);
    expect(sentShows()[0]).toMatchObject({ event_date: "2026-10-23T19:30:00Z", doors_at: "2026-10-23T18:00:00Z", music_at: "2026-10-23T19:30:00Z" });
  });

  test("leaves the show out, venue and all, when no zone is found, and stores the others", async () => {
    expect(await submit([show("Atlantis", "Ocean"), show("Phoenix", "AZ")])).toMatchObject({ created: 1, failed: 1 });
    expect(sentShows().map((s) => s.city)).toEqual(["Phoenix"]);
    expect(stderr).toContain('left out, because no time zone is known for "Atlantis Room" in Atlantis, Ocean: the API does not find the city');
  });

  test.each([
    ["London", "England", "2026-10-23T19:00:00Z (Europe/London, looked up from the city, venue not created yet)", 0],
    ["Atlantis", "Ocean", "this show is left out", 1],
  ])("the dry run says so for %s and writes nothing", async (city, state, said, failed) => {
    expect(await submit([show(city, state)], false)).toMatchObject({ created: 1 - failed, failed });
    expect(stderr.replace(/\x1b\[\d+m/g, "")).toContain(said);
    expect(writes).toEqual([]);
  });

  test("a start with its own offset needs no zone, and its local doors and music are not stored", async () => {
    await submit([show("Atlantis", "Ocean", { event_date: "2026-10-23T20:00:00+01:00", music_at: "8:00 PM" })]);
    expect(sentShows()[0].event_date).toBe("2026-10-23T20:00:00+01:00");
    expect(sentShows()[0].music_at).toBeUndefined();
  });

  test("a US venue is placed by its state code, without a lookup", async () => {
    await submit([show("Seattle", "WA"), show("El Paso", "TX")]);
    expect(sentShows().map((s) => s.event_date)).toEqual(["2026-10-24T03:00:00Z", "2026-10-24T01:00:00Z"]);
    expect(lookups).toEqual([]);
  });

  test("one place is looked up once", async () => {
    await submit([show("London", "England"), show("London", "England", { event_date: "2026-10-24" })]);
    expect(lookups).toEqual(["London/England/"]);
  });

  test("a failed lookup is an error to run again, and an API without the lookup leaves the show out", async () => {
    zones = { "London/England/": 500, "Paris/IDF/": 404 };
    const result = await submit([show("London", "England"), show("Paris", "IDF")]);
    expect(result).toMatchObject({ created: 0, failed: 2 });
    expect(result.plans.map((p) => !!p.lookupFailed)).toEqual([true, false]);
    expect(stderr).toContain("this API cannot look up a time zone");
    expect(writes).toEqual([]);
  });
});

describe("a stored venue without a zone", () => {
  const perth = { id: 7, name: "Perth Room", city: "Perth", state: "WA" };

  test("is Washington's only when its country is unset or the US", async () => {
    for (const country of [undefined, "USA", "Australia"]) {
      venues = [{ ...perth, country }];
      await submit([show("Perth", "WA")]);
    }
    expect(sentShows().map((s) => s.event_date)).toEqual(["2026-10-24T03:00:00Z", "2026-10-24T03:00:00Z"]);
    expect(lookups).toEqual([]);
    expect(stderr).toContain('"Perth Room" in Perth, WA (ID 7, stored without one)');
  });

  test("is looked up by its own row, and duplicates are sought on that zone's day", async () => {
    venues = [{ ...perth, state: "", country: "Australia" }];
    zones["Perth//Australia"] = "Australia/Perth";
    await submit([show("Perth", "")]);
    expect(sentShows()[0].event_date).toBe("2026-10-23T12:00:00Z");
    expect(windows[0]).toBe("2026-10-22T16:00:00Z..2026-10-23T15:59:00Z");
  });

  test("recognises a show an earlier run stored in the default zone", async () => {
    venues = [{ id: 8, name: "London Room", city: "London", state: "England" }];
    shows = [{ id: 1, title: "", event_date: "2026-10-24T03:00:00Z", artists: [{ id: 2, name: "Act of London" }], venues }];
    expect(await submit([show("London", "England")])).toMatchObject({ created: 0, failed: 0, skipped: 1 });
  });

  test("still recognises the show it already has when no zone is known", async () => {
    venues = [{ id: 8, name: "Atlantis Room", city: "Atlantis", state: "Ocean" }];
    shows = [{ id: 1, title: "", event_date: "2026-10-24T03:00:00Z", artists: [{ id: 2, name: "Act of Atlantis" }], venues }];
    expect(await submit([show("Atlantis", "Ocean")])).toMatchObject({ created: 0, failed: 0, skipped: 1 });
    expect(writes).toEqual([]);
  });
});

describe("ph batch with a venue item", () => {
  const item = (city: string, country: string) => ({ entity_type: "venue", name: `${city} Room`, city, state: "", country });
  const night = (city: string) => ({ entity_type: "show", ...show(city, "") });

  test("the dry run reads the zone the confirmed run writes in", async () => {
    const items = [item("London", "England"), night("London")];
    expect(await batch(items, false)).toMatchObject({ totalCreated: 2, totalErrors: 0 });
    expect(stderr).toContain("2026-10-23T19:00:00Z");
    expect(writes).toEqual([]);
    expect(await batch(items)).toMatchObject({ totalCreated: 2, totalErrors: 0 });
    expect(sentShows()[0].event_date).toBe("2026-10-23T19:00:00Z");
  });

  test("a US venue item is previewed in the zone it will be stored with", async () => {
    const items = [{ entity_type: "venue", name: "El Paso Room", city: "El Paso", state: "TX" }, { entity_type: "show", ...show("El Paso", "TX") }];
    await batch(items, false);
    expect(stderr).toContain("2026-10-24T02:00:00Z");
    await batch(items);
    expect(sentShows()[0].event_date).toBe("2026-10-24T02:00:00Z");
  });

  test.each([false, true])("a show is left out and its venue item explained when no zone is found (confirm %p)", async (confirm) => {
    const items = [item("Atlantis", "Ocean"), night("Atlantis"), item("London", "England"), night("London")];
    expect(await batch(items, confirm)).toMatchObject({ totalCreated: 3, totalErrors: 1 });
    expect(stderr).toContain(confirm ? "(ID 50, stored without one)" : "(its venue item is still created)");
    expect(sentShows().map((s) => s.city)).toEqual(confirm ? ["London"] : []);
  });
});

describe("ph venue apply", () => {
  const room = { id: 7, name: "Room", city: "London", state: "England", timezone: null };
  const change = (extra: object) => ({ venue: { id: 7, name: "Room" }, shows: [{ show_id: 1, date: "2026-10-23", event_date: "2026-10-23T19:00:00Z", ...extra }] });

  beforeEach(() => {
    shows = [{ id: 1, title: "", event_date: "2026-10-23T19:00:00Z", artists: [], venues: [room] }];
  });

  test("corrects a start in the looked-up zone of a venue stored without one", async () => {
    venues = [room];
    expect(await applyChanges(change({ start: { to: "9:00 PM", doors_at: "8:00 PM" } }), ENV, true)).toMatchObject({ changed: 1, failed: 0 });
    expect(writes[0].body).toEqual({ event_date: "2026-10-23T20:00:00Z", music_at: "2026-10-23T20:00:00Z", doors_at: "2026-10-23T19:00:00Z" });
    expect(stderr).toContain("(Europe/London)");
  });

  test.each([{ start: { to: "9:00 PM" } }, { fill_times: { music_at: "12:00 PM" } }])("writes no time when no zone is known: %p", async (times) => {
    venues = [{ ...room, city: "Perth", state: "WA", country: "Australia" }];
    expect(await applyChanges(change(times), ENV, true)).toMatchObject({ changed: 0, failed: 1 });
    expect(stderr).toContain('no time zone is known for the venue: its state "WA" is a US state code');
    expect(writes).toEqual([]);
  });

  test("still sets a mark, which needs no zone", async () => {
    venues = [{ ...room, city: "Atlantis" }];
    expect(await applyChanges(change({ night_kind: "disco" }), ENV, true)).toMatchObject({ changed: 1, failed: 0 });
  });
});

test("an answer that is no zone counts as none", async () => {
  zones["Olympus/Mars/"] = "Mars/Olympus";
  expect(await venueZones(new APIClient(ENV))({ city: "Olympus", state: "Mars" })).toMatchObject({ why: expect.any(String) });
});
