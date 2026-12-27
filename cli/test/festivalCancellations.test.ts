import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import Ajv from "ajv";
import batchSchema from "../eval/batch-schema.json";
import { submitFestivals, linkErrorCount } from "../src/commands/submit-festival";
import { linkArtistsToFestival } from "../src/commands/festival";
import { cancelFestival, uncancelFestival } from "../src/commands/festival-cancel";

const ENV = { url: "http://localhost:8080", token: "phk_test_token" };
const SOURCE = "https://example.com/news/cancelled";
const OTHER = "https://example.com/news/other";

const ARTISTS: Record<number, string> = { 10: "Khruangbin", 20: "Japanese Breakfast", 30: "Pavement" };

interface Row {
  id: number;
  artist_id: number | null;
  artist_name: string;
  text_only: boolean;
  day_date: string | null;
  cancelled_source_url: string | null;
}

/** One stored festival, answering as the API does for the calls these commands make. */
interface Stored {
  status: string;
  cancelled_source_url: string | null;
  cancelled_days?: { day_date: string; source_url: string }[];
  edition_year: number;
  rows: Row[];
}

let stored: Stored | null;
let writes: { method: string; path: string; body?: any }[];
/** Answers a write with an error instead of doing it. */
let refuse: (method: string, path: string, body?: any) => boolean;
let nextRow: number;

const originalFetch = globalThis.fetch;
afterEach(() => {
  globalThis.fetch = originalFetch;
});

function row(artistId: number | null, day: string | null, source: string | null = null, name = ""): Row {
  return {
    id: nextRow++,
    artist_id: artistId,
    artist_name: artistId === null ? name : ARTISTS[artistId],
    text_only: artistId === null,
    day_date: day,
    cancelled_source_url: source,
  };
}

function store(overrides: Partial<Stored> = {}): Stored {
  stored = { status: "confirmed", cancelled_source_url: null, cancelled_days: [], edition_year: 2026, rows: [], ...overrides };
  return stored;
}

function answer(method: string, path: string, query: URLSearchParams, body: any): [number, unknown] {
  if (path === "/artists/search") {
    const q = query.get("q")!.toLowerCase();
    const artists = Object.entries(ARTISTS).filter(([, name]) => name.toLowerCase() === q);
    return [200, { artists: artists.map(([id, name]) => ({ id: Number(id), name, slug: name })) }];
  }
  const detail = stored && {
    id: 42, name: "M3F Fest 2026", slug: "m3f-2026", series_slug: "m3f",
    start_date: "2026-03-06", end_date: "2026-03-08", city: "Phoenix", state: "AZ", ...stored,
  };
  if (method === "GET" && path === "/festivals") return [200, { festivals: detail ? [detail] : [] }];
  if (method === "POST" && path === "/festivals") {
    store(body);
    return [200, { id: 42, slug: "m3f-2026" }];
  }
  if (!stored) return [404, { detail: "not found" }];
  if (path === "/festivals/42" || path === "/festivals/m3f-2026") {
    if (method === "PUT") Object.assign(stored, body);
    return [200, detail];
  }
  if (path === "/festivals/42/artists") {
    if (method === "GET") return [200, { artists: stored.rows }];
    const ofAct = stored.rows.filter(
      (r) => r.artist_id === (body.artist_id ?? null) && (body.artist_id || r.artist_name === body.act_name),
    );
    if (ofAct.some((r) => !body.day_date || r.day_date === body.day_date)) {
      return [409, { detail: "artist already in festival lineup" }];
    }
    if (ofAct.some((r) => !r.day_date)) return [422, { detail: "set the day on that entry first" }];
    stored.rows.push(row(body.artist_id ?? null, body.day_date ?? null, body.cancelled_source_url ?? null, body.act_name));
    return [200, {}];
  }
  const entry = /^\/festivals\/42\/lineup\/(\d+)$/.exec(path);
  if (entry) {
    const found = stored.rows.find((r) => r.id === Number(entry[1]))!;
    if (method === "DELETE") stored.rows = stored.rows.filter((r) => r !== found);
    else found.cancelled_source_url = body.cancelled_source_url || null;
    return [200, {}];
  }
  const day = /^\/festivals\/42\/cancelled-days\/(.+)$/.exec(path)?.[1];
  if (day) {
    stored.cancelled_days = stored.cancelled_days!.filter((d) => d.day_date !== day);
    if (method === "PUT") stored.cancelled_days.push({ day_date: day, source_url: body.source_url });
    return [200, {}];
  }
  return [404, { detail: `no route ${method} ${path}` }];
}

beforeEach(() => {
  stored = null;
  writes = [];
  refuse = () => false;
  nextRow = 1;
  globalThis.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(init.body as string) : undefined;
    if (method !== "GET") writes.push({ method, path: url.pathname, body });
    const refused = method !== "GET" && refuse(method, url.pathname, body);
    const [status, reply] = refused ? [422, { detail: "refused" }] : answer(method, url.pathname, url.searchParams, body);
    return new Response(JSON.stringify(reply), { status });
  }) as typeof fetch;
});

function festival(overrides: Record<string, unknown> = {}): any {
  return {
    name: "M3F Fest 2026", series_slug: "m3f", edition_year: 2026,
    start_date: "2026-03-06", end_date: "2026-03-08", city: "Phoenix", state: "AZ", ...overrides,
  };
}

const submit = (input: any, confirm = true) => submitFestivals([input], ENV, confirm);
const marksOf = (rows: Row[]) => rows.map((r) => [r.artist_name, r.day_date, r.cancelled_source_url]);

describe("ph submit festival", () => {
  const refused: [string, Record<string, unknown>][] = [
    ["a cancelled edition with no source", { status: "cancelled" }],
    ["a source with another status", { status: "confirmed", cancelled_source_url: SOURCE }],
    ["a source that is not http", { status: "cancelled", cancelled_source_url: "ftp://example.com/x" }],
    ["a source that is only words", { status: "cancelled", cancelled_source_url: "the festival's Instagram" }],
    ["a day with no source", { cancelled_days: [{ day_date: "2026-03-07" }] }],
    ["a day as a bare date", { cancelled_days: ["2026-03-07"] }],
    ["a day outside the dates", { cancelled_days: [{ day_date: "2026-03-09", source_url: SOURCE }] }],
    [
      "every day",
      { cancelled_days: ["2026-03-06", "2026-03-07", "2026-03-08"].map((day_date) => ({ day_date, source_url: SOURCE })) },
    ],
    ["an act with a blank source", { artists: [{ name: "Khruangbin", cancelled_source_url: "" }] }],
    ["an act with true for a source", { artists: [{ name: "Khruangbin", cancelled_source_url: true }] }],
  ];
  test.each(refused)("refuses %s and writes nothing", async (_what: string, overrides: Record<string, unknown>) => {
    const [result] = await submit(festival(overrides));
    expect(result.action).toBe("error");
    expect(writes).toEqual([]);
  });

  // What the schema cannot say: how the days relate to the festival's dates.
  const onlyByCli = ["a day outside the dates", "every day"];
  test("the batch schema refuses the same marks, and takes good ones", () => {
    const valid = new Ajv({ strict: false }).compile(batchSchema);
    const item = (overrides: Record<string, unknown>) => [{ entity_type: "festival", ...festival(overrides) }];
    for (const [what, overrides] of refused) {
      expect([what, valid(item(overrides))]).toEqual([what, onlyByCli.includes(what)]);
    }
    for (const overrides of [
      { status: "confirmed" },
      { status: "cancelled", cancelled_source_url: SOURCE },
      { cancelled_days: [{ day_date: "2026-03-07", source_url: SOURCE }] },
      { artists: [{ name: "Khruangbin", cancelled_source_url: SOURCE }] },
    ]) {
      expect(valid(item(overrides))).toBe(true);
    }
  });

  test("creates a festival with every kind of mark", async () => {
    await submit(
      festival({
        cancelled_days: [{ day_date: "2026-03-07", source_url: SOURCE }],
        artists: [{ name: "Khruangbin", cancelled_source_url: SOURCE }, { name: "Pavement" }],
      }),
    );
    expect(stored!.cancelled_days).toEqual([{ day_date: "2026-03-07", source_url: SOURCE }]);
    expect(marksOf(stored!.rows)).toEqual([["Khruangbin", null, SOURCE], ["Pavement", null, null]]);
  });

  test("creates a cancelled edition with its source", async () => {
    await submit(festival({ status: "cancelled", cancelled_source_url: SOURCE }));
    expect(stored).toMatchObject({ status: "cancelled", cancelled_source_url: SOURCE });
  });

  test("the same lineup again with no marks keeps every stored mark", async () => {
    store({
      status: "cancelled",
      cancelled_source_url: SOURCE,
      cancelled_days: [{ day_date: "2026-03-07", source_url: SOURCE }],
      rows: [row(10, "2026-03-06", SOURCE), row(null, "2026-03-06", SOURCE, "Jane Doe")],
    });
    const before = structuredClone(stored);
    await submit(
      festival({
        status: "confirmed",
        artists: [
          { name: "Khruangbin", day_date: "2026-03-06" },
          { name: "Jane Doe", text_only: true, day_date: "2026-03-06" },
        ],
      }),
    );
    expect(stored).toEqual(before);
  });

  test("adds the marks an existing festival does not have, once", async () => {
    store({ rows: [row(10, "2026-03-06"), row(10, "2026-03-08")] });
    const input = festival({
      status: "cancelled",
      cancelled_source_url: SOURCE,
      cancelled_days: [{ day_date: "2026-03-07", source_url: SOURCE }],
      artists: [{ name: "Khruangbin", day_date: "2026-03-08", cancelled_source_url: SOURCE }],
    });

    await submit(input, false);
    expect(writes).toEqual([]);

    const [result] = await submit(input);
    expect(result.action).toBe("updated");
    expect(stored).toMatchObject({ status: "cancelled", cancelled_source_url: SOURCE });
    expect(stored!.cancelled_days).toHaveLength(1);
    expect(marksOf(stored!.rows)).toEqual([["Khruangbin", "2026-03-06", null], ["Khruangbin", "2026-03-08", SOURCE]]);

    writes = [];
    const [again] = await submit(input);
    expect(again.action).toBe("skipped");
    expect(writes.map((w) => w.method)).toEqual(["POST"]); // the link, answered 409
  });

  test("a stored mark keeps its source", async () => {
    store({
      status: "cancelled",
      cancelled_source_url: SOURCE,
      cancelled_days: [{ day_date: "2026-03-07", source_url: SOURCE }],
      rows: [row(10, null, SOURCE)],
    });
    const before = structuredClone(stored);
    await submit(
      festival({
        status: "cancelled",
        cancelled_source_url: OTHER,
        cancelled_days: [{ day_date: "2026-03-07", source_url: OTHER }],
        artists: [{ name: "Khruangbin", cancelled_source_url: OTHER }],
      }),
    );
    expect(stored).toEqual(before);
  });

  test("marks never land on another edition matched by name", async () => {
    store({ edition_year: 2025 });
    const [result] = await submit(festival({ status: "cancelled", cancelled_source_url: SOURCE }));
    expect(result).toMatchObject({ action: "error", error: expect.stringContaining("another edition") });
    expect(writes).toEqual([]);
  });

  test("a mark that cannot be stored is an error of the run", async () => {
    store({ rows: [row(10, "2026-03-06")] });
    refuse = (_method, path) => path.includes("cancelled-days");
    const [result] = await submit(
      festival({
        cancelled_days: [{ day_date: "2026-03-07", source_url: SOURCE }],
        // Listed by day, so an entry with no day does not say which row.
        artists: [{ name: "Khruangbin", cancelled_source_url: SOURCE }],
      }),
    );
    expect(result.dayResults).toMatchObject([{ day: "2026-03-07", action: "error" }]);
    expect(result.artistResults).toMatchObject([{ name: "Khruangbin", action: "error" }]);
    expect(linkErrorCount(result)).toBe(2);
  });
});

describe("ph festival link-artists", () => {
  const link = (artists: any[], replace = true, confirm = true) =>
    linkArtistsToFestival("m3f-2026", artists, ENV, { replace, confirm });

  test("--replace keeps the marks of the acts it lists again", async () => {
    store({
      rows: [
        row(10, "2026-03-06", SOURCE),
        row(10, "2026-03-07"),
        row(20, null, SOURCE),
        row(null, null, SOURCE, "Jane Doe"),
      ],
    });
    await link([
      { name: "Khruangbin", day_date: "2026-03-06" },
      { name: "Khruangbin", day_date: "2026-03-07" },
      // Its cancelled day was not known before.
      { name: "Japanese Breakfast", day_date: "2026-03-08" },
      { name: "jane doe", text_only: true },
      { name: "Pavement" },
    ]);
    expect(marksOf(stored!.rows)).toEqual([
      ["Khruangbin", "2026-03-06", SOURCE],
      ["Khruangbin", "2026-03-07", null],
      ["Japanese Breakfast", "2026-03-08", SOURCE],
      ["jane doe", null, SOURCE],
      ["Pavement", null, null],
    ]);
  });

  test("--replace takes the source the input states over the stored one", async () => {
    store({ rows: [row(10, null, SOURCE)] });
    await link([{ name: "Khruangbin", cancelled_source_url: OTHER }]);
    expect(marksOf(stored!.rows)).toEqual([["Khruangbin", null, OTHER]]);
  });

  const homeless: [string, any[]][] = [
    ["an act that is left out", [{ name: "Pavement" }]],
    ["an act now listed with no day", [{ name: "Khruangbin" }]],
    ["an act now listed on another day", [{ name: "Khruangbin", day_date: "2026-03-07" }]],
    ["a text-only act of the same name", [{ name: "Khruangbin", text_only: true, day_date: "2026-03-06" }]],
  ];
  test.each(homeless)("--replace refuses to drop the mark of %s", async (_what: string, artists: any[]) => {
    store({ rows: [row(10, "2026-03-06", SOURCE)] });
    for (const confirm of [false, true]) {
      const [result] = await link(artists, true, confirm);
      expect(result).toMatchObject({ action: "error", error: expect.stringContaining(SOURCE) });
    }
    expect(writes).toEqual([]);
  });

  test("--replace refuses marks when the API does not know them", async () => {
    store({ rows: [row(10, null)] });
    delete (stored!.rows[0] as Partial<Row>).cancelled_source_url;
    const [result] = await link([{ name: "Khruangbin", cancelled_source_url: SOURCE }]);
    expect(result.error).toContain("does not support cancelled marks");
    expect(writes).toEqual([]);
  });

  test("without --replace, marks an act that is already listed", async () => {
    store({ rows: [row(10, null)] });
    const [result] = await link([{ name: "Khruangbin", cancelled_source_url: SOURCE }], false);
    expect(result.action).toBe("already_linked");
    expect(marksOf(stored!.rows)).toEqual([["Khruangbin", null, SOURCE]]);
  });

  test("a mark the API refuses on a listed act is an error", async () => {
    store({ rows: [row(10, null)] });
    refuse = (method) => method === "PUT";
    const [result] = await link([{ name: "Khruangbin", cancelled_source_url: SOURCE }], false);
    expect(result.action).toBe("error");
  });
});

describe("ph festival cancel and uncancel", () => {
  const cancel = (target: any, source = SOURCE, confirm = true) => cancelFestival("m3f-2026", source, target, ENV, confirm);
  const uncancel = (target: any, confirm = true) => uncancelFestival("m3f-2026", target, ENV, confirm);

  test("an act, on every day or on one", async () => {
    store({ rows: [row(10, "2026-03-06"), row(10, "2026-03-07"), row(20, null)] });
    await cancel({ act: "khruangbin", day: "2026-03-07" });
    expect(stored!.rows.map((r) => r.cancelled_source_url)).toEqual([null, SOURCE, null]);
    await cancel({ act: "10" }, OTHER);
    expect(stored!.rows.map((r) => r.cancelled_source_url)).toEqual([OTHER, OTHER, null]);
    await uncancel({ act: "Khruangbin", day: "2026-03-06" });
    expect(stored!.rows.map((r) => r.cancelled_source_url)).toEqual([null, OTHER, null]);
  });

  test("a day", async () => {
    store();
    await cancel({ day: "2026-03-07" });
    expect(stored!.cancelled_days).toEqual([{ day_date: "2026-03-07", source_url: SOURCE }]);
    expect(await cancel({ day: "2026-03-07" })).toEqual({ action: "unchanged" });
    await uncancel({ day: "2026-03-07" });
    expect(stored!.cancelled_days).toEqual([]);
    expect(await uncancel({ day: "2026-03-07" })).toEqual({ action: "unchanged" });
  });

  test("the edition, which goes back to the status given", async () => {
    store();
    await cancel({});
    expect(stored).toMatchObject({ status: "cancelled", cancelled_source_url: SOURCE });
    expect((await uncancel({})).action).toBe("error");
    expect((await uncancel({ status: "cancelled" })).action).toBe("error");
    await uncancel({ status: "completed" });
    expect(stored!.status).toBe("completed");
    writes = [];
    expect(await uncancel({ status: "announced" })).toEqual({ action: "unchanged" });
    expect(writes).toEqual([]);
  });

  test("a dry run writes nothing", async () => {
    store({ rows: [row(10, null)], cancelled_days: [{ day_date: "2026-03-06", source_url: SOURCE }] });
    for (const target of [{}, { act: "Khruangbin" }, { day: "2026-03-07" }]) {
      expect(await cancel(target, SOURCE, false)).toEqual({ action: "changed" });
    }
    expect(await uncancel({ day: "2026-03-06" }, false)).toEqual({ action: "changed" });
    expect(writes).toEqual([]);
  });

  test("refuses a request that is not clear", async () => {
    store({ rows: [row(10, null), row(null, null, null, "Khruangbin")], cancelled_days: [
      { day_date: "2026-03-06", source_url: SOURCE },
      { day_date: "2026-03-08", source_url: SOURCE },
    ] });
    const results = [
      await cancel({}, "example.com/news"),
      await cancel({ act: "" }),
      await cancel({ day: "" }),
      await cancel({ day: "2026-03-07" }), // the last day left
      await cancel({ day: "2026-03-09" }),
      await cancel({ act: "Khruangbin" }), // an artist and a text-only act
      await cancel({ act: "Khruang" }),
      await cancel({ act: "10", day: "2026-03-07" }),
      await uncancel({ day: "2026-03-06", status: "confirmed" }),
    ];
    expect(results.map((r) => r.action)).toEqual(results.map(() => "error"));
    expect(writes).toEqual([]);
  });
});
