import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import { mkdtemp, rm, writeFile } from "fs/promises";
import { tmpdir } from "os";
import { join } from "path";
import { APIClient } from "../src/lib/api";
import { processBatch } from "../src/commands/batch";
import { submitArtists } from "../src/commands/submit-artist";
import { submitFestivals, linkErrorCount } from "../src/commands/submit-festival";
import { submitReleases } from "../src/commands/submit-release";
import { submitShows } from "../src/commands/submit-show";

/** One bad item is an error of its own; the others go on, and the run exits 1. */
const ENV = { url: "http://api.test", token: "phk_test" };
const realFetch = globalThis.fetch;
const realWrite = process.stderr.write;

let stderr: string;
let writes: string[];
/** GET bodies by path; anything else answers with no matches. */
let reads: Record<string, unknown>;
/** Requests answered 500, as "METHOD /path name", where name is the body's or the query's. */
let refused: (request: string) => boolean;

beforeEach(() => {
  stderr = "";
  writes = [];
  reads = {};
  refused = () => false;
  process.stderr.write = ((chunk: string | Uint8Array) => {
    stderr += String(chunk);
    return true;
  }) as typeof process.stderr.write;
  globalThis.fetch = (async (raw: string, init?: RequestInit) => {
    const url = new URL(raw);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : {};
    const name = body.name ?? body.title ?? url.searchParams.get("q") ?? "";
    if (method !== "GET" && !url.pathname.includes("/radio/")) writes.push(`${method} ${url.pathname} ${name}`.trim());
    if (refused(`${method} ${url.pathname} ${name}`.trim())) {
      return Response.json({ message: "database down" }, { status: 500 });
    }
    return Response.json(method === "GET" ? (reads[url.pathname] ?? {}) : { id: 900 });
  }) as unknown as typeof fetch;
});

afterEach(() => {
  process.stderr.write = realWrite;
  globalThis.fetch = realFetch;
});

const client = () => new APIClient(ENV);
const show = (artist: string, extra: object = {}) => ({
  event_date: "2026-12-30",
  city: "Phoenix",
  state: "AZ",
  artists: [{ name: artist }],
  venues: [{ name: "Good Room", city: "Phoenix", state: "AZ" }],
  ...extra,
});
const festival = (extra: object = {}) => ({
  name: "Good Fest",
  series_slug: "good-fest",
  edition_year: 2026,
  start_date: "2026-03-06",
  end_date: "2026-03-08",
  ...extra,
});
type Items = Parameters<typeof processBatch>[0];

describe("one invalid item", () => {
  test.each([false, true])("does not stop the other artists (confirm %p)", async (confirm) => {
    const artists = [{ name: "One" }, { city: "Phoenix" }, null, { name: "Two" }] as Record<string, unknown>[];
    const results = await submitArtists(client(), artists, { confirm });
    expect(results.map((r) => [r.name, r.action])).toEqual([
      ["(item 2)", "error"],
      ["(item 3)", "error"],
      ["One", "created"],
      ["Two", "created"],
    ]);
    expect(stderr).toContain("[4] CREATE: Two");
    expect(writes).toEqual(confirm ? ["POST /admin/artists One", "POST /admin/artists Two"] : []);
  });

  test.each([false, true])("does not stop the other releases (confirm %p)", async (confirm) => {
    reads["/artists/search"] = { artists: [{ id: 5, name: "Known", slug: "known" }] };
    const releases = [{ title: "Fine", artists: ["Known"] }, { artists: ["Known"] }, null];
    expect(await submitReleases(JSON.stringify(releases), ENV, confirm)).toMatchObject({ errors: 2, skipped: 0 });
    expect(writes).toEqual(confirm ? ["POST /releases Fine"] : []);
  });

  test("does not stop the other shows or festivals, even when it is not an object", async () => {
    expect(await submitShows(client(), JSON.stringify([null, show("Act")]), true)).toMatchObject({ created: 1, failed: 1 });
    const festivals = [null, festival()] as unknown as Parameters<typeof submitFestivals>[0];
    expect((await submitFestivals(festivals, ENV, true)).map((r) => r.action)).toEqual(["error", "created"]);
  });

  test("is an error in a batch, not a skip", async () => {
    const items = [
      { entity_type: "show", ...show("Act") },
      { entity_type: "show", artists: [] },
      { entity_type: "release", artists: [] },
    ] as Items;
    expect(await processBatch(items, ENV, false)).toMatchObject({ totalCreated: 1, totalErrors: 2, totalSkipped: 0 });
    expect(stderr).toContain("2 error(s)");
  });
});

describe("an item with a malformed field", () => {
  const good: Record<string, object> = {
    label: { name: "Good Label" },
    artist: { name: "Good Artist" },
    venue: { name: "Good Hall", city: "Phoenix", state: "AZ" },
    release: { title: "Good Release", artists: ["Known"] },
    festival: festival(),
    show: show("Act"),
  };
  const bad: [string, object][] = [
    ...Object.keys(good).flatMap((type): [string, object][] => [
      [type, { tags: "rock" }],
      [type, { tags: [null] }],
      [type, { tags: [{ category: "genre" }] }],
    ]),
    ["show", { artists: ["Act"] }],
    ["show", { venues: [{ city: "Phoenix" }] }],
    ["festival", { artists: { a: 1 } }],
    ["festival", { venues: "Good Hall" }],
    ["release", { external_links: "https://x.example" }],
    ["release", { external_links: [null] }],
    ["release", { artists: [null] }],
    ["release", { artists: ["Known", { name: null }] }],
    ["release", { artists: [" "] }],
    ["release", { artists: "Known" }],
    ["label", { artists: "Anika, Dunes" }],
  ];
  test.each(bad)("%s %j does not stop the others", async (type, field) => {
    reads["/artists/search"] = { artists: [{ id: 5, name: "Known", slug: "known" }] };
    const items = [
      { entity_type: type, ...good[type], ...field },
      ...Object.entries(good).map(([entity_type, item]) => ({ entity_type, ...item })),
    ] as Items;
    expect(await processBatch(items, ENV, true)).toMatchObject({ totalErrors: 1, totalCreated: 6 });
    await processBatch(items, ENV, false);
  });
});

// "null" would match any artist whose name contains it.
test("a release artist with no name is never looked up as text", async () => {
  reads["/artists/search"] = { artists: [{ id: 6, name: "Nullsleep", slug: "nullsleep" }] };
  const releases = [null, { name: null }, {}, 5].map((artist) => ({ title: "R", artists: [artist] }));
  expect(await submitReleases(JSON.stringify(releases), ENV, true)).toMatchObject({ created: 0, errors: 4 });
  expect(writes).toEqual([]);
});

test("an empty string in place of a list is no list", async () => {
  reads["/artists/search"] = { artists: [{ id: 5, name: "Known", slug: "known" }] };
  const release = { title: "R", artists: ["Known"], tags: "", external_links: "" };
  expect(await submitReleases(JSON.stringify(release), ENV, true)).toMatchObject({ created: 1, errors: 0 });
});

describe("a batch item that names an artist missing after an error", () => {
  const dependents: Items = [
    { entity_type: "release", title: "Split", artists: ["Known", "Bee Band"] },
    { entity_type: "festival", ...festival({ artists: [{ name: "Bee Band" }] }) },
    { entity_type: "show", ...show("Bee Band") },
  ];
  beforeEach(() => {
    reads["/artists/search"] = { artists: [{ id: 5, name: "Known", slug: "known" }] };
  });

  test.each([
    ["was refused by the API", { name: "The Bee Band" }, ["POST /admin/artists The Bee Band"]],
    ["failed validation", { name: "The Bee Band", tags: "rock" }, []],
    ["has an unknown entity_type", { entity_type: "artists", name: "The Bee Band" }, []],
    ["is in the roster of an unknown entity_type", { entity_type: "labels", name: "L", artists: [{ name: "The Bee Band" }] }, []],
    ["is a longer spelling", { name: "Bee Band with The Orchestra of Phoenix", tags: "rock" }, []],
  ])("release and festival are errors when its item %s, and the show goes on", async (_why, artist, tried) => {
    refused = (request) => request === "POST /admin/artists The Bee Band";
    const result = await processBatch([{ entity_type: "artist", ...artist }, ...dependents], ENV, true);
    expect(result).toMatchObject({ totalErrors: 3, totalCreated: 1 });
    expect(writes).toEqual([...tried, "POST /shows"]);
    expect(stderr).toContain('release "Split" not submitted: the artist "Bee Band" it names may be "');
  });

  test("everything goes on when only an update of the artist failed", async () => {
    reads["/artists/search"] = { artists: [{ id: 7, name: "Bee Band", slug: "bee-band" }] };
    refused = (request) => request.startsWith("PATCH");
    const artist = { entity_type: "artist", name: "Bee Band", website: "https://bee.example" };
    const result = await processBatch([artist, ...dependents], ENV, true);
    expect(writes[0]).toBe("PATCH /admin/artists/7");
    expect(result).toMatchObject({ totalErrors: 1, totalCreated: 3 });
  });

  test("a similar name that another item of the run has is not blocked", async () => {
    refused = (request) => request === "POST /admin/artists The Bee Band";
    const artists = [{ entity_type: "artist", name: "The Bee Band" }, { entity_type: "artist", name: "Bee Band" }];
    expect(await processBatch([...artists, ...dependents], ENV, true)).toMatchObject({ totalErrors: 1, totalCreated: 4 });
  });

  test("a name that only starts alike is not blocked", async () => {
    refused = (request) => request === "POST /admin/artists Bee Gees";
    const items = [{ entity_type: "artist", name: "Bee Gees" }, ...dependents];
    expect(await processBatch(items, ENV, true)).toMatchObject({ totalErrors: 1, totalCreated: 3 });
  });

  test("a failed lookup blocks another spelling of the name, and not a different name", async () => {
    refused = (request) => request === "GET /artists/search The Bee Band";
    const items = [
      { entity_type: "artist", name: "The Bee Band" },
      { entity_type: "show", ...show("Bee Band") },
      { entity_type: "show", ...show("Bee Keepers", { event_date: "2026-12-29" }) },
    ] as Items;
    expect(await processBatch(items, ENV, true)).toMatchObject({ totalErrors: 2, totalCreated: 1 });
  });
});

describe("a fill on an existing show", () => {
  const venue = { id: 7, name: "Good Room", city: "Phoenix", state: "AZ", address: "", verified: true, timezone: "America/Phoenix" };
  beforeEach(() => {
    reads["/artists/search"] = { artists: [{ id: 42, name: "Act", slug: "act" }] };
    reads["/venues/search"] = { venues: [venue] };
    reads["/shows"] = {
      shows: [{ id: 55, event_date: "2026-12-31T03:00:00Z", venues: [venue], artists: [{ id: 42, name: "Act" }] }],
    };
    reads["/shows/55"] = { doors_at: null, music_at: null, event_date: "2026-12-31T03:00:00Z" };
    reads["/venues/7"] = venue;
  });
  const run = (extra: object) => submitShows(client(), JSON.stringify([show("Act", extra)]), true);

  test("a duplicate with nothing to fill is a skip", async () => {
    expect(await run({})).toMatchObject({ created: 0, failed: 0, skipped: 1 });
    expect(await run({ music_at: "8:00 PM" })).toMatchObject({ created: 0, failed: 0, skipped: 1 });
    expect(writes).toEqual(["PUT /shows/55"]);
  });

  test("a failed read of its times is an error", async () => {
    refused = (request) => request === "GET /shows/55";
    expect(await run({ music_at: "8:00 PM" })).toMatchObject({ created: 0, failed: 1, skipped: 0 });
    expect(writes).toEqual([]);
  });

  test("a failed read of its venue's address is an error", async () => {
    refused = (request) => request === "GET /venues/7";
    const venues = [{ name: "Good Room", city: "Phoenix", state: "AZ", address: "12 Main St" }];
    expect(await run({ venues })).toMatchObject({ created: 0, failed: 1 });
    expect(writes).toEqual([]);
  });
});

test("a venue a festival could not be linked to is counted", async () => {
  reads["/venues/search"] = { venues: [{ id: 7, name: "Good Room", slug: "good-room", city: "Phoenix", state: "AZ" }] };
  refused = (request) => request.startsWith("POST /festivals/900/venues");
  const input = [festival({ city: "Phoenix", state: "AZ", venues: [{ name: "Good Room" }] })] as Parameters<typeof submitFestivals>[0];
  const [result] = await submitFestivals(input, ENV, true);
  expect([result.action, linkErrorCount(result)]).toEqual(["created", 1]);
});

const VALID = { artist: { name: "Act" }, show: show("Act"), release: { title: "R", artists: ["Act"] } };
const runs: [string, number, string[], object[] | null][] = [
  ["submit artist with one invalid item", 1, ["submit", "artist", JSON.stringify([VALID.artist, {}])], null],
  ["submit artist with valid items", 0, ["submit", "artist", JSON.stringify([VALID.artist])], null],
  ["submit show with only an invalid item", 1, ["submit", "show", "{}"], null],
  ["submit show with one invalid item", 1, ["submit", "show", JSON.stringify([VALID.show, {}])], null],
  ["submit show with valid items", 0, ["submit", "show", JSON.stringify([VALID.show])], null],
  ["submit release with invalid JSON", 1, ["submit", "release", "{nope"], null],
  ["submit release with one invalid item", 1, ["submit", "release", JSON.stringify([VALID.release, {}])], null],
  ["submit release with valid items", 0, ["submit", "release", JSON.stringify([VALID.release])], null],
  ["submit release the API refuses", 1, ["submit", "release", JSON.stringify([VALID.release]), "--confirm"], null],
  ["batch with one invalid show", 1, ["batch"], [{ entity_type: "show", ...VALID.show }, { entity_type: "show" }]],
  ["batch with one unknown entity_type", 1, ["batch"], [{ entity_type: "widget" }, { entity_type: "artist", ...VALID.artist }]],
  ["submit label with one bad roster entry", 1, ["submit", "label", JSON.stringify({ name: "L", artists: ["Act", null] })], null],
  ["batch with valid items", 0, ["batch"], [{ entity_type: "artist", ...VALID.artist }]],
];
test.each(runs)("ph %s exits %i", async (_name, expected, args, items) => {
  const server = Bun.serve({
    port: 0,
    fetch: (req) =>
      req.method === "GET" ? Response.json({ artists: [{ id: 5, name: "Act", slug: "act" }] }) : Response.json({ message: "refused" }, { status: 422 }),
  });
  const dir = await mkdtemp(join(tmpdir(), "ph-item-errors-"));
  try {
    const environments = { local: { url: `http://localhost:${server.port}`, token: "phk_test" } };
    await writeFile(join(dir, "config.json"), JSON.stringify({ environments, default_environment: "local" }));
    const file = join(dir, "batch.json");
    if (items) await writeFile(file, JSON.stringify(items));
    const proc = Bun.spawn(
      ["bun", "run", join(import.meta.dir, "..", "src", "entry.ts"), ...args, ...(items ? [file] : [])],
      { stdout: "pipe", stderr: "pipe", env: { ...process.env, PH_CONFIG_PATH: dir } },
    );
    const output = await new Response(proc.stderr as ReadableStream).text();
    // The valid item of a mixed run is still previewed.
    if (JSON.stringify([args, items ?? ""]).includes("Act")) expect(output).toMatch(/Summary: |1 show would be created|SKIP: Act/);
    if (args.includes("--confirm")) expect(output).toContain('Failed to create "R": refused');
    expect(await proc.exited).toBe(expected);
  } finally {
    await server.stop(true);
    await rm(dir, { recursive: true, force: true });
  }
});

describe("a venue with an empty state", () => {
  const room = { name: "Village Underground", city: "London", state: "" };
  const londonShow = show("Act", { city: "London", state: "", venues: [room] });
  beforeEach(() => {
    reads["/admin/venues/timezone"] = { timezone: "Europe/London" };
  });

  test.each([false, true])("cannot be created by a show (confirm %p)", async (confirm) => {
    expect(await submitShows(client(), JSON.stringify([londonShow, show("Act")]), confirm)).toMatchObject({ created: 1, failed: 1 });
    expect(stderr).toContain('venues[0].state: "Village Underground" is not in the catalogue');
    expect(writes).toEqual(confirm ? ["POST /shows"] : []);
  });

  test("is fine on a show when the catalogue has the venue", async () => {
    reads["/venues/search"] = { venues: [{ id: 7, ...room }] };
    expect(await submitShows(client(), JSON.stringify(londonShow), true)).toMatchObject({ created: 1, failed: 0 });
  });

  test("a batch dry run counts a venue item of the same file, unless that item failed", async () => {
    const batch = (venue: object) =>
      [{ entity_type: "venue", ...venue }, { entity_type: "show", ...londonShow }] as Items;
    expect(await processBatch(batch({ ...room, country: "England" }), ENV, false)).toMatchObject({ totalCreated: 2, totalErrors: 0 });
    expect(await processBatch(batch(room), ENV, false)).toMatchObject({ totalCreated: 0, totalErrors: 2 });
    expect(await processBatch(batch({ ...room, city: "Leeds", country: "England" }), ENV, false)).toMatchObject({ totalErrors: 1 });
  });

  test.each([false, true])("is created by its venue item, though another room there has a similar name (confirm %p)", async (confirm) => {
    reads["/venues/search"] = { venues: [{ id: 7, name: "O2 Academy Islington", city: "London", state: "", country: "England" }] };
    const brixton = { name: "O2 Academy Brixton", city: "London", state: "" };
    const items = [
      { entity_type: "venue", ...brixton, country: "England" },
      { entity_type: "show", ...show("Act", { city: "London", state: "", venues: [brixton] }) },
    ] as Items;
    // The confirmed show still finds no Brixton: this mock's search never returns the new row.
    expect(await processBatch(items, ENV, confirm)).toMatchObject(confirm ? { totalCreated: 1, totalErrors: 1 } : { totalCreated: 2, totalErrors: 0 });
    expect(writes).toEqual(confirm ? ["POST /admin/venues O2 Academy Brixton"] : []);
  });

  test("a dry run reads every clock in the timezone the venue will be created with", async () => {
    const items = [
      { entity_type: "venue", ...room, country: "England" },
      { entity_type: "show", ...londonShow, doors_at: "7:00 PM", music_at: "8:00 PM" },
    ] as Items;
    await processBatch(items, ENV, false);
    expect(stderr).toContain("2026-12-30T20:00:00Z");
    expect(stderr).toContain("2026-12-30T19:00:00Z");
    expect(stderr).toContain("Europe/London, looked up from the city, venue not created yet");
    expect(stderr).not.toContain("America/Phoenix");
  });
});
