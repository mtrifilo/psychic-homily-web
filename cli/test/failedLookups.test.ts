import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import { mkdtemp, rm, writeFile } from "fs/promises";
import { tmpdir } from "os";
import { join } from "path";
import { APIClient, MAX_RETRIES } from "../src/lib/api";
import { checkDuplicate } from "../src/lib/duplicates";
import { linkArtistsToFestival, unlinkArtistFromFestival } from "../src/commands/festival";
import { addArtistsToShow, removeArtistFromShow } from "../src/commands/show";
import { processBatch } from "../src/commands/batch";
import { submitArtists } from "../src/commands/submit-artist";
import { submitFestivals } from "../src/commands/submit-festival";
import { submitLabels } from "../src/commands/submit-label";
import { submitReleases } from "../src/commands/submit-release";
import { submitShows } from "../src/commands/submit-show";
import { submitVenues } from "../src/commands/submit-venue";
import { placeholderCreator } from "../src/lib/placeholderArtists";

/**
 * A lookup that fails must never read as "not found". A fake API answers every
 * request here; a failing lookup answers 500, which the client does not retry.
 */
const ENV = { url: "http://api.test", token: "phk_test" };
const realFetch = globalThis.fetch;
const realWrite = process.stderr.write;

type Answer = (query: URLSearchParams) => unknown;

let stderr: string;
let writes: string[];
/** GET answers by path; anything else answers with no matches. */
let reads: Record<string, Answer>;

const broken = Symbol("broken");
const fail: Answer = () => broken;
const failFor =
  (name: string, otherwise: Answer = () => ({})): Answer =>
  (query) =>
    query.get("q") === name ? broken : otherwise(query);

function answer(method: string, url: URL): Response {
  if (method !== "GET") {
    writes.push(`${method} ${url.pathname}`);
    return Response.json({ id: 900 });
  }
  const body = (reads[url.pathname] ?? (() => ({})))(url.searchParams);
  return body === broken ? Response.json({ message: "database down" }, { status: 500 }) : Response.json(body);
}

beforeEach(() => {
  stderr = "";
  writes = [];
  reads = {};
  process.stderr.write = ((chunk: string | Uint8Array) => {
    stderr += String(chunk);
    return true;
  }) as typeof process.stderr.write;
  globalThis.fetch = (async (url: string, init?: RequestInit) =>
    answer(init?.method ?? "GET", new URL(url))) as unknown as typeof fetch;
});

afterEach(() => {
  process.stderr.write = realWrite;
  globalThis.fetch = realFetch;
});

const client = () => new APIClient(ENV);
const show = (artist: string, venue = "Good Room") => ({
  event_date: "2026-12-30",
  city: "Phoenix",
  state: "AZ",
  artists: [{ name: artist }],
  venues: [{ name: venue, city: "Phoenix", state: "AZ" }],
});
const festival = (extra: object = {}) => ({
  name: "Good Fest",
  series_slug: "good-fest",
  edition_year: 2026,
  start_date: "2026-03-06",
  end_date: "2026-03-08",
  ...extra,
});
const knownArtists: Answer = (query) => ({ artists: [{ id: 5, name: query.get("q"), slug: "x" }] });

const knownRoom: Answer = (query) => ({
  venues: [{ id: 8, name: query.get("q"), slug: "r", city: "Phoenix", state: "AZ" }],
});

describe("checkDuplicate", () => {
  test.each([
    ["artist", "/artists/search"],
    ["venue", "/venues/search"],
    ["label", "/labels"],
    ["festival", "/festivals"],
  ] as const)("a failed %s search throws and an empty one plans a create", async (type, path) => {
    const item = { name: "Some Name", title: "Some Name" };
    expect((await checkDuplicate(client(), type, item)).action).toBe("create");
    reads[path] = fail;
    await expect(checkDuplicate(client(), type, item)).rejects.toThrow(
      `${type} "Some Name" lookup failed: database down`,
    );
  });
});

describe("submit commands fail only the item whose lookup failed", () => {
  test("artist", async () => {
    reads["/artists/search"] = failFor("Bad");
    const items = [{ name: "Bad" }, { name: "Good" }];

    const dry = await submitArtists(client(), items, {});
    expect(dry.map((r) => [r.name, r.action])).toEqual([["Bad", "error"], ["Good", "created"]]);
    expect(stderr).not.toContain("CREATE: Bad");
    expect(stderr).toContain("[2] CREATE: Good");

    const results = await submitArtists(client(), items, { confirm: true });
    expect(results).toMatchObject([
      { name: "Bad", action: "error", error: 'artist "Bad" lookup failed: database down' },
      { name: "Good", action: "created" },
    ]);
    expect(writes).toEqual(["POST /admin/artists"]);
  });

  test("artist, when the label it names cannot be looked up", async () => {
    reads["/labels/search"] = failFor("Bad Label");
    const results = await submitArtists(
      client(),
      [{ name: "One", label: "Bad Label" }, { name: "Two", label: "Missing Label" }],
      { confirm: true },
    );
    expect(results).toMatchObject([
      { name: "One", action: "error", error: 'label "Bad Label" lookup failed: database down' },
      { name: "Two", action: "created" },
    ]);
    expect(writes).toEqual(["POST /admin/artists"]);
  });

  test("venue", async () => {
    reads["/venues/search"] = failFor("Bad");
    const items = [
      { name: "Bad", city: "Phoenix", state: "AZ", tags: ["a tag"] },
      { name: "Good", city: "Phoenix", state: "AZ" },
    ];
    expect(await submitVenues(client(), items, false)).toMatchObject({ creates: 1, errors: 1 });
    expect(stderr).not.toContain("CREATE: Bad");
    expect(await submitVenues(client(), items, true)).toMatchObject({ creates: 1, errors: 1 });
    expect(writes).toEqual(["POST /admin/venues"]);
  });

  test("label", async () => {
    reads["/labels"] = fail;
    expect(await submitLabels([{ name: "Bad" }], client(), false)).toMatchObject({ created: 0, errors: 1 });
    expect(await submitLabels([{ name: "Bad" }], client(), true)).toMatchObject({ created: 0, errors: 1 });
    expect(writes).toEqual([]);
  });

  test.each([
    ["its title", "/releases/search", "Bad Release"],
    ["one of its artists", "/artists/search", "Bad Artist"],
    ["its label", "/labels/search", "Bad Label"],
  ])("release, when %s cannot be looked up", async (_what, path, name) => {
    reads["/artists/search"] = knownArtists;
    reads[path] = failFor(name, reads[path]);
    const input = JSON.stringify([
      { title: "Bad Release", artists: ["Fine Artist", "Bad Artist"], labels: ["Bad Label"], tags: ["a tag"] },
      { title: "Good Release", artists: ["Fine Artist"] },
    ]);

    const dry = await submitReleases(input, ENV, false);
    expect(dry).toMatchObject({ skipped: 0, errors: 1 });
    expect(stderr).not.toContain("CREATE: Bad Release");
    expect(stderr).toContain("CREATE: Good Release");

    const result = await submitReleases(input, ENV, true);
    expect(result).toMatchObject({ created: 1, errors: 1 });
    expect(result.actions[0].lookupError).toContain(`"${name}" lookup failed: database down`);
    expect(writes).toEqual(["POST /releases"]);
  });

  test("festival acts and venues are not looked up again after the festival is written", async () => {
    const seen = new Set<string>();
    const onlyOnce =
      (found: Answer): Answer =>
      (query) => {
        const name = query.get("q")!;
        if (seen.has(name)) return broken;
        seen.add(name);
        return found(query);
      };
    reads["/artists/search"] = onlyOnce(knownArtists);
    reads["/venues/search"] = onlyOnce(knownRoom);
    const item = festival({ city: "Phoenix", state: "AZ", artists: [{ name: "Act" }], venues: [{ name: "Room" }] });
    const results = await submitFestivals([item] as Parameters<typeof submitFestivals>[0], ENV, true);
    expect(results).toMatchObject([{ action: "created" }]);
    expect(writes).toEqual(["POST /festivals", "POST /festivals/900/artists", "POST /festivals/900/venues"]);
  });

  const existing: [string, object, string[]][] = [
    ["skipped", {}, []],
    ["updated", { description: "New text" }, ["PUT /releases/12"]],
  ];
  test.each(existing)("a label of a release that is %s is read only while planning", async (_action, extra, first) => {
    reads["/artists/search"] = knownArtists;
    const known = { id: 12, title: "Known Release", slug: "k", artists: [{ id: 5, name: "A" }] };
    reads["/releases/search"] = () => ({ releases: [known] });
    reads["/releases/12"] = () => known;
    let labelReads = 0;
    reads["/labels/search"] = () =>
      labelReads++ === 0 ? { labels: [{ id: 3, name: "Good Label", slug: "g" }] } : broken;
    const item = { title: "Known Release", artists: ["A"], labels: [{ name: "Good Label", source_url: "https://label.test/r" }], ...extra };
    expect(await submitReleases(JSON.stringify(item), ENV, true)).toMatchObject({ errors: 0 });
    expect(writes).toEqual([...first, "POST /admin/labels/3/releases", "POST /admin/labels/3/artists"]);
  });

  test("a label lookup that failed for one artist is tried again for the next", async () => {
    let labelReads = 0;
    reads["/labels/search"] = () => (labelReads++ === 0 ? broken : { labels: [{ id: 3, name: "Lab", slug: "l" }] });
    const items = ["One", "Two", "Three"].map((name) => ({ name, label: "Lab" }));
    const results = await submitArtists(client(), items, { confirm: true });
    expect(results.map((r) => r.action)).toEqual(["error", "created", "created"]);
    expect(labelReads).toBe(2);
  });

  test("a tag that exists is applied even when its search fails", async () => {
    reads["/tags/search"] = fail;
    const respond = globalThis.fetch;
    globalThis.fetch = (async (url: string, init?: RequestInit) => {
      const response = await respond(url, init);
      return new URL(url).pathname === "/tags" ? Response.json({ message: "exists" }, { status: 409 }) : response;
    }) as unknown as typeof fetch;
    await submitArtists(client(), [{ name: "Act", tags: ["punk"] }], { confirm: true });
    expect(writes).toEqual(["POST /admin/artists", "POST /tags", "POST /entities/artist/900/tags"]);
  });

  test("a release label is not looked up again after the release is written", async () => {
    reads["/artists/search"] = knownArtists;
    let labelReads = 0;
    reads["/labels/search"] = () => {
      labelReads++;
      return labelReads === 1 ? { labels: [{ id: 3, name: "Good Label", slug: "g" }] } : broken;
    };
    const input = JSON.stringify({ title: "R", artists: ["A"], labels: ["Good Label"] });
    expect(await submitReleases(input, ENV, true)).toMatchObject({ created: 1, errors: 0 });
    expect(writes).toEqual(["POST /releases", "POST /admin/labels/3/releases", "POST /admin/labels/3/artists"]);
  });

  const festivalLookups: [string, string, string | undefined][] = [
    ["the festival", "/festivals", undefined],
    ["an act", "/artists/search", "Bad Act"],
    ["a venue", "/venues/search", "Bad Room"],
  ];
  test.each(festivalLookups)("festival, when %s cannot be looked up", async (_what, path, name) => {
    reads[path] = name ? failFor(name) : fail;
    const items = [
      festival({ artists: [{ name: "Fine Act" }, { name: "Bad Act" }], venues: [{ name: "Bad Room" }] }),
    ] as Parameters<typeof submitFestivals>[0];
    for (const confirm of [false, true]) {
      const results = await submitFestivals(items, ENV, confirm);
      expect(results).toHaveLength(1);
      expect(results[0]).toMatchObject({ action: "error" });
      expect(results[0].error).toContain("lookup failed: database down");
    }
    expect(stderr).not.toContain("CREATE");
    expect(writes).toEqual([]);
  });

  const showLookups: [string, string, Answer][] = [
    ["an artist", "/artists/search", failFor("Bad Act")],
    ["a venue", "/venues/search", failFor("Bad Room", knownRoom)],
    ["the shows already on its day", "/shows", ((q) => (q.get("from_date")?.startsWith("2027") ? broken : { shows: [] }))],
  ];
  test.each(showLookups)("show, when %s cannot be looked up", async (_what, path, read) => {
    reads["/venues/search"] = knownRoom;
    reads[path] = read;
    const input = JSON.stringify([
      { ...show("Bad Act", "Bad Room"), event_date: "2027-01-15" },
      show("Good Act"),
      { artists: [] },
    ]);

    expect(await submitShows(client(), input, false)).toMatchObject({ created: 1, failed: 2, skipped: 0 });
    expect(stderr).toContain("Show [1/3]: ERROR");
    expect(stderr).toContain("lookup failed: database down");
    expect(writes).toEqual([]);

    expect(await submitShows(client(), input, true)).toMatchObject({ created: 1, failed: 2, skipped: 0 });
    expect(writes).toEqual(["POST /shows"]);
  });

  // Each named thing fails its first read only, so the later items find the
  // API healthy and the name genuinely missing.
  const shakyItems: [string, string, object, string[]][] = [
    ["label", "/labels", { name: "Shaky" }, ["artist", "release"]],
    ["artist", "/artists/search", { name: "Shaky" }, ["release", "festival", "show"]],
    ["venue", "/venues/search", { name: "Shaky", city: "Phoenix", state: "AZ" }, ["festival", "show"]],
  ];
  test.each(shakyItems)("batch writes no later item that names a %s whose lookup failed", async (type, path, item, blocked) => {
    const dependents: Record<string, object> = {
      artist: { name: "Roster Act", label: "Shaky" },
      release: { title: "Split", artists: ["Known", type === "artist" ? "shaky" : "Known Two"], labels: type === "label" ? [{ name: "Shaky", source_url: "https://label.test/r" }] : [] },
      festival: festival({ artists: [{ name: type === "artist" ? "Shaky" : "Known" }], venues: [{ name: type === "venue" ? "Shaky" : "Room" }] }),
      show: show(type === "artist" ? "Shaky" : "Known", type === "venue" ? "Shaky" : "Room"),
    };
    const items = [
      { entity_type: type, ...item },
      ...blocked.map((t) => ({ entity_type: t, ...dependents[t] })),
      { entity_type: "show", ...show("Unrelated", "Elsewhere") },
    ] as Parameters<typeof processBatch>[0];
    let shaky = 0;
    reads[path] = (query) => ((type === "label" || query.get("q") === "Shaky") && shaky++ === 0 ? broken : {});

    const result = await processBatch(items, ENV, true);
    expect(result).toMatchObject({ totalErrors: 1 + blocked.length, totalCreated: 1, totalProcessed: items.length });
    expect(writes.filter((w) => !w.includes("/radio/"))).toEqual(["POST /shows"]);
  });

  test("batch still lists a text-only act whose name matches a failed artist", async () => {
    let artistReads = 0;
    reads["/artists/search"] = () => (artistReads++ === 0 ? broken : {});
    const items = [
      { entity_type: "artist", name: "Shaky" },
      { entity_type: "festival", ...festival({ artists: [{ name: "Shaky", text_only: true }] }) },
    ] as Parameters<typeof processBatch>[0];
    expect(await processBatch(items, ENV, false)).toMatchObject({ totalErrors: 1 });
  });

  test("batch counts a show whose lookup failed as an error", async () => {
    reads["/artists/search"] = failFor("Bad Act");
    const items = [{ entity_type: "show", ...show("Bad Act") }] as Parameters<typeof processBatch>[0];
    expect(await processBatch(items, ENV, false)).toMatchObject({ totalCreated: 0, totalErrors: 1, totalSkipped: 0 });
  });
});

test("an outage that ends while a batch is still planning leads to no unchecked write", async () => {
  // The first lookup uses up its attempts, then the API is back for the rest.
  let requests = 0;
  const posted: unknown[] = [];
  globalThis.fetch = (async (url: string, init?: RequestInit) => {
    if (init?.method === "POST") posted.push(JSON.parse(String(init.body)));
    if (requests++ <= MAX_RETRIES) return new Response("", { status: 503 });
    return answer(init?.method ?? "GET", new URL(url));
  }) as unknown as typeof fetch;

  const patient = new APIClient(ENV, { sleep: async () => {} });
  const result = await submitShows(patient, JSON.stringify([show("First Act"), show("Second Act")]), true);

  expect(result).toMatchObject({ created: 1, failed: 1 });
  expect(posted).toHaveLength(1);
  expect(posted[0]).toMatchObject({ artists: [{ name: "Second Act" }] });
});

describe("festival lineup commands", () => {
  const lineup = () => {
    reads["/festivals/42"] = () => ({ id: 42, name: "Good Fest", slug: "good-fest" });
    reads["/festivals/42/artists"] = () => ({
      artists: [{ id: 1, artist_id: 7, artist_name: "Old Act", text_only: false }],
    });
    reads["/artists/search"] = failFor("Bad Act", knownArtists);
  };

  test("a festival that cannot be read is an error, and a 404 is still not found", async () => {
    reads["/festivals/42"] = fail;
    const results = await linkArtistsToFestival("42", [{ name: "Act" }], ENV, { confirm: true, replace: false });
    expect(results).toMatchObject([{ action: "error", error: 'festival "42" lookup failed: database down' }]);
    expect(await unlinkArtistFromFestival("42", "Act", ENV, true)).toMatchObject({ action: "error" });

    globalThis.fetch = (async () => Response.json({ message: "no" }, { status: 404 })) as unknown as typeof fetch;
    expect(await linkArtistsToFestival("42", [{ name: "Act" }], ENV, { confirm: true, replace: false })).toMatchObject([
      { action: "error", error: 'Festival "42" not found.' },
    ]);
    expect(await unlinkArtistFromFestival("42", "Act", ENV, true)).toMatchObject({
      action: "error",
      error: 'Festival "42" not found.',
    });
    expect(writes).toEqual([]);
  });

  test.each([false, true])("--replace changes nothing when an act cannot be looked up (confirm %p)", async (confirm) => {
    lineup();
    const results = await linkArtistsToFestival("42", [{ name: "Fine Act" }, { name: "Bad Act" }], ENV, {
      confirm,
      replace: true,
    });
    expect(results).toMatchObject([{ name: "Bad Act", action: "error" }]);
    expect(writes).toEqual([]);
  });

  test("--replace changes nothing when the current lineup cannot be read", async () => {
    lineup();
    reads["/festivals/42/artists"] = fail;
    const results = await linkArtistsToFestival("42", [{ name: "Fine Act" }], ENV, { confirm: true, replace: true });
    expect(results).toMatchObject([{ action: "error", error: "database down" }]);
    expect(writes).toEqual([]);
  });

  test.each([false, true])("without --replace no act is linked out of order either (confirm %p)", async (confirm) => {
    lineup();
    const acts = [{ name: "Bad Act" }, { name: "Fine Act" }];
    expect(await linkArtistsToFestival("42", acts, ENV, { confirm, replace: false })).toMatchObject([
      { name: "Bad Act", action: "error" },
    ]);
    expect(writes).toEqual([]);
  });

  test("unlink removes nothing when the artist cannot be looked up", async () => {
    lineup();
    expect(await unlinkArtistFromFestival("42", "Bad Act", ENV, true)).toMatchObject({
      action: "error",
      error: 'artist "Bad Act" lookup failed: database down',
    });
    expect(writes).toEqual([]);
  });
});

describe("show bill commands", () => {
  beforeEach(() => {
    reads["/shows/9"] = () => ({
      id: 9,
      title: "T",
      slug: "t",
      artists: [{ id: 1, name: "Opener", slug: "o" }, { id: 2, name: "Closer", slug: "c" }],
    });
    reads["/artists/search"] = failFor("Bad Act", knownArtists);
  });

  test.each([false, true])("add-artist changes nothing (confirm %p)", async (confirm) => {
    const acts = [{ name: "Bad Act" }, { name: "Fine Act" }];
    expect(await addArtistsToShow("9", acts, ENV, confirm)).toMatchObject([{ name: "Bad Act", action: "error" }]);
    expect(writes).toEqual([]);
  });

  test("remove-artist removes nothing", async () => {
    expect(await removeArtistFromShow("9", "Bad Act", ENV, true)).toMatchObject({ action: "error" });
    expect(writes).toEqual([]);
  });
});

// Planning found no artist for the act, so the run creates it. It must not need
// the artist search again once it has started to write.
describe("a placeholder act is not lost when the artist search fails after planning", () => {
  /** Finds nothing for as many searches as planning makes, and then fails. */
  const failAfter = (planned: number) => {
    reads["/artists/search"] = () => (planned-- > 0 ? {} : broken);
  };
  const acts = [
    { name: "TBA", day_date: "2026-03-06" },
    { name: "tba", day_date: "2026-03-07" },
  ];

  test("link-artists --replace", async () => {
    failAfter(2);
    reads["/festivals/42"] = () => ({ id: 42, name: "Good Fest", slug: "good-fest" });
    reads["/festivals/42/artists"] = () => ({ artists: [{ id: 7, artist_id: 5, artist_name: "Old Act" }] });
    const results = await linkArtistsToFestival("42", acts, ENV, { confirm: true, replace: true });
    expect(results.map((r) => [r.action, r.artistId])).toEqual([["linked", 900], ["linked", 900]]);
    expect(writes.filter((w) => w === "POST /admin/artists")).toHaveLength(1);
  });

  test("submit festival, with the act on two festivals of the run", async () => {
    failAfter(1);
    const festivals = [festival({ artists: acts }), festival({ name: "Other Party", series_slug: "other", artists: acts })];
    const results = await submitFestivals(festivals as any[], ENV, true);
    expect(results.flatMap((r) => r.artistResults ?? []).map((r) => [r.action, r.artistId])).toEqual(
      Array(4).fill(["linked", 900]),
    );
    expect(writes.filter((w) => w === "POST /admin/artists")).toHaveLength(1);
  });

  test("add-artists on a show", async () => {
    failAfter(1);
    reads["/shows/9"] = () => ({ id: 9, title: "T", slug: "t", artists: [{ id: 1, name: "Opener", slug: "o" }] });
    expect(await addArtistsToShow("9", [{ name: "TBA" }], ENV, true)).toMatchObject([{ action: "added", artistId: 900 }]);
    expect(writes).toEqual(["POST /admin/artists", "PUT /shows/9"]);
  });

  test("a failed create searches again, and reports the create's error when that does not help", async () => {
    const api = { post: async () => { throw new Error("create refused"); } } as unknown as APIClient;
    const found = { id: 3, name: "TBA", confidence: 1 };
    expect(await placeholderCreator(api, async () => found)("TBA")).toEqual(found);
    await expect(placeholderCreator(api, async () => null)("TBA")).rejects.toThrow("create refused");
    const searchDown = async () => { throw new Error("search down"); };
    await expect(placeholderCreator(api, searchDown)("TBA")).rejects.toThrow("create refused");
  });
});

const commands: [string, string, ...string[]][] = [
  ["submit", "artist"],
  ["submit", "venue"],
  ["submit", "label"],
  ["submit", "release"],
  ["submit", "show"],
  ["submit", "festival"],
  ["batch", "show"],
  ["festival", "link-artists", "42", '[{"name":"Act"}]'],
  ["festival", "unlink-artist", "42", "Act"],
];
test.each(commands)(
  "a dry run of ph %s %s exits 1 when a lookup fails",
  async (command, type, ...rest) => {
    const server = Bun.serve({ port: 0, fetch: () => Response.json({ message: "database down" }, { status: 500 }) });
    const dir = await mkdtemp(join(tmpdir(), "ph-lookup-test-"));
    try {
      await writeFile(
        join(dir, "config.json"),
        JSON.stringify({
          environments: { local: { url: `http://localhost:${server.port}`, token: "phk_test" } },
          default_environment: "local",
        }),
      );
      const item =
        type === "show"
          ? show("Act")
          : type === "release"
            ? { title: "R", artists: ["A"] }
            : festival({ city: "Phoenix", state: "AZ" });
      const file = join(dir, "batch.json");
      await writeFile(file, JSON.stringify([{ entity_type: type, ...item }]));
      const args =
        command === "submit" ? [type, JSON.stringify(item)] : command === "batch" ? [file] : [type, ...rest];
      const proc = Bun.spawn(
        ["bun", "run", join(import.meta.dir, "..", "src", "entry.ts"), command, ...args],
        { stdout: "pipe", stderr: "pipe", env: { ...process.env, PH_CONFIG_PATH: dir } },
      );
      const output = await new Response(proc.stderr as ReadableStream).text();
      expect(output).toContain("lookup failed: database down");
      expect(await proc.exited).toBe(1);
    } finally {
      await server.stop(true);
      await rm(dir, { recursive: true, force: true });
    }
  },
);
