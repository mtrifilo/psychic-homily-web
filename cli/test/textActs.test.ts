/** Party nights and text-only names, from the file to the request. */
import { afterEach, beforeEach, describe, expect, spyOn, test } from "bun:test";
import { processBatch, textOnlyNamesWithArtistItem } from "../src/commands/batch";
import { addArtistsToShow } from "../src/commands/show";
import { submitShows } from "../src/commands/submit-show";
import { APIClient } from "../src/lib/api";
import { validateShow } from "../src/lib/schemas";
import { billOf, sameTitledNight, textActsBody } from "../src/lib/textActs";

const ENV = { url: "http://localhost:8080", token: "phk_test_token" };
const HALL = { id: 7, name: "The Hall", city: "Phoenix", state: "AZ", timezone: "America/Phoenix" };

const show = (more: object) => ({
  entity_type: "show",
  event_date: "2027-01-15",
  city: "Phoenix",
  state: "AZ",
  venues: [{ name: "The Hall", city: "Phoenix", state: "AZ" }],
  ...more,
});

interface Request {
  method: string;
  path: string;
  body?: Record<string, unknown>;
}

/** Stored shows and artists, every request made, and everything printed. */
let stored: Record<string, unknown>[];
let artists: { id: number; name: string }[];
let requests: Request[];
let printed: string;
const realFetch = globalThis.fetch;
let stderr: ReturnType<typeof spyOn>;

beforeEach(() => {
  stored = [];
  artists = [{ id: 1, name: "Moon Owls" }];
  requests = [];
  printed = "";
  const keep = (chunk: unknown) => {
    printed += String(chunk);
    return true;
  };
  stderr = spyOn(process.stderr, "write").mockImplementation(keep as typeof process.stderr.write);
  globalThis.fetch = (async (input: unknown, init?: RequestInit) => {
    const url = new URL(String(input));
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    requests.push({ method, path: url.pathname, ...(body ? { body } : {}) });
    const json = (value: unknown) => new Response(JSON.stringify(value), { headers: { "Content-Type": "application/json" } });
    if (method === "POST" && url.pathname === "/shows") {
      const id = 100 + stored.length;
      stored.push({ ...body, id, venues: [HALL], artists: (body.artists as { id?: number; name?: string }[]).map((a) => artists.find((x) => x.id === a.id) ?? { id: 900, name: a.name }) });
      return json({ id });
    }
    if (url.pathname === "/shows") return json({ shows: stored, total: stored.length });
    if (url.pathname === "/venues/search") return json({ venues: [HALL] });
    if (url.pathname === "/venues/7") return json(HALL);
    if (url.pathname === "/artists/search") {
      const query = url.searchParams.get("q")!.toLowerCase();
      return json({ artists: artists.filter((a) => a.name.toLowerCase().includes(query)) });
    }
    return json({ shows: [], total: 0 });
  }) as typeof fetch;
});
afterEach(() => {
  globalThis.fetch = realFetch;
  stderr.mockRestore();
  process.exitCode = 0;
});

const writes = () => requests.filter((r) => r.method !== "GET");
const created = () => writes().filter((r) => r.path === "/shows").map((r) => r.body!);
const batch = (items: object[], confirm = true) => processBatch(items as Parameters<typeof processBatch>[0], ENV, confirm);

describe("a batch file with a party night", () => {
  const party = show({ title: "Emo Karaoke", is_party_night: true, night_kind: "karaoke", artists: [] });

  test("that names nobody is created with no artist, and found again by title", async () => {
    await batch([party], false);
    expect(writes()).toEqual([]);
    expect(printed).toContain("Party night");
    expect(printed).toContain("Kind of night");

    expect(await batch([party])).toMatchObject({ totalCreated: 1, totalErrors: 0 });
    expect(created()).toEqual([
      expect.objectContaining({ title: "Emo Karaoke", artists: [], is_party_night: true, night_kind: "karaoke" }),
    ]);
    expect(created()[0]).not.toHaveProperty("text_acts");

    expect(await batch([{ ...party, title: "EMO  karaoke!" }])).toMatchObject({ totalCreated: 0, totalSkipped: 1 });
    expect(created()).toHaveLength(1);
  });

  test("that names a DJ sends the name as text, and the dry run says that no page is made", async () => {
    const night = show({ title: "Emo Night", is_party_night: true, artists: [{ name: "DJ Example", text_only: true, act_kind: "DJ set" }] });
    await batch([night], false);
    expect(printed).toContain("Text only (no artist page is made or linked)");
    expect(printed).toMatch(/DJ Example .*TEXT ONLY.* \(DJ set\)/);
    await batch([night]);
    expect(created()[0]).toMatchObject({ artists: [], text_acts: [{ name: "DJ Example", kind: "DJ set" }] });
    expect(writes().map((r) => r.path)).not.toContain("/admin/artists");
  });

  test("the mark is never worked out: without it the show is a concert, and the dry run says so", async () => {
    const concert = show({ title: "A Film With Its Score", night_kind: "film concert", artists: [] });
    await batch([concert]);
    expect(created()[0]).not.toHaveProperty("is_party_night");
    expect(printed).toContain("no: a concert with no artist page");
  });
});

describe("a text-only name", () => {
  test("keeps its place before an artist, and never becomes one of a similar name", async () => {
    artists.push({ id: 2, name: "DJ Example" });
    const bill = [{ name: "DJ Example", text_only: true }, { name: "Moon Owls" }, { name: "MC Sample", text_only: true }];
    await batch([show({ artists: bill })]);
    expect(created()[0]).toMatchObject({ artists: [{ id: 1 }], text_acts: [{ name: "DJ Example", position: 0 }, { name: "MC Sample" }] });
    expect(printed).toContain('there is an artist page: "DJ Example" (ID: 2)');
    expect(printed).not.toContain('"MC Sample" is text only in this file, and');
  });

  test("on many shows is looked up once", async () => {
    const nights = ["2027-01-15", "2027-01-16"].map((event_date) => show({ event_date, title: "Emo Night", artists: [{ name: "DJ Example", text_only: true }] }));
    await batch(nights, false);
    expect(requests.filter((r) => r.path === "/artists/search")).toHaveLength(1);
  });

  test("with an artist item of the same name in the file gets a warning", async () => {
    const items = [{ entity_type: "artist", name: "dj example" }, show({ title: "Emo Night", artists: [{ name: "DJ Example", text_only: true }] })];
    expect(textOnlyNamesWithArtistItem(items)).toEqual(["dj example"]);
    await batch(items, false);
    expect(printed).toContain("the file also has an artist item for it");
  });

  test("is refused by show add-artist, which only adds artists", async () => {
    const [result] = await addArtistsToShow("5", [{ name: "DJ Example", text_only: true }], ENV, true);
    expect(result.action).toBe("error");
    expect(requests).toEqual([]);
  });
});

describe("what a file is refused for, before any request", () => {
  test.each([
    ["neither an artist nor a title", { artists: [] }, "Add an artist or a show title."],
    ["a text-only name and no title", { artists: [{ name: "DJ Example", text_only: true }] }, "Add an artist or a show title."],
    ["a title and no artists key", { title: "Emo Night" }, '"artists": []'],
    ["the API's own key", { title: "Emo Night", artists: [], text_acts: [] }, "in artists, in bill order"],
    ["a mark that is not true or false", { artists: [{ name: "DJ Example", text_only: "yes" }] }, "invalid text_only"],
    ["a party mark that is not true or false", { title: "Emo Night", artists: [], is_party_night: "yes" }, "is_party_night must be true or false"],
    ["a kind on an artist", { artists: [{ name: "DJ Example", act_kind: "DJ" }] }, "Only a text-only name has a kind"],
    ["a text-only name with an id", { title: "Emo Night", artists: [{ name: "DJ Example", text_only: true, id: 4 }] }, "leave out one of the two"],
    ["a text-only name with a role", { title: "Emo Night", artists: [{ name: "DJ Example", text_only: true, set_type: "dj" }] }, "leave out one of the two"],
    ["a name on the bill as both", { artists: [{ name: "Moon Owls" }, { name: "MOON OWLS", text_only: true }] }, "is on the bill twice"],
    ["a blank kind of night", { title: "Emo Night", artists: [], night_kind: " " }, "leave it out when it states none"],
    ["a kind of night over the limit", { title: "Emo Night", artists: [], night_kind: "x".repeat(256) }, "at most 255 characters"],
  ])("%s", async (_what: string, more: object, message: string) => {
    expect(await batch([show(more)])).toMatchObject({ totalCreated: 0, totalErrors: 1 });
    expect(printed).toContain(message);
    expect(requests).toEqual([]);
  });
});

describe("an artist-less show and the shows stored that night", () => {
  const run = async (more: object) => {
    const result = await submitShows(new APIClient(ENV), JSON.stringify([show(more)]), false);
    return result.plans[0].duplicate;
  };

  test("a party stored with its own name as an artist is the same night", async () => {
    stored = [{ id: 50, title: "", venues: [HALL], artists: [{ id: 3, name: "Emo Night" }] }];
    expect(await run({ title: "Emo Night", artists: [] })).toMatchObject({ isDuplicate: true, existingShowId: 50 });
  });

  test("an act added to a stored party of the same title does not make it a second show", async () => {
    stored = [{ id: 50, title: "Emo Night", venues: [HALL], artists: [] }];
    expect(await run({ title: "Emo Night", artists: [{ name: "Moon Owls" }] })).toMatchObject({ isDuplicate: true, existingShowId: 50 });
  });

  test("a similar title, or a shared text-only name, is only pointed out", async () => {
    stored = [
      { id: 50, title: "Emo Night Phoenix", venues: [HALL], artists: [] },
      { id: 51, title: "Late Disco", venues: [HALL], artists: [], text_acts: [{ name: "DJ Example", position: 0 }] },
      { id: 52, title: "Emo Night", venues: [{ id: 8, name: "Other Hall" }], artists: [] },
    ];
    const found = await run({ title: "Emo Night", artists: [{ name: "DJ Example", text_only: true }] });
    expect(found).toEqual({ isDuplicate: false, possible: ["show 50 (Emo Night Phoenix)", "show 51 (Late Disco, DJ Example)"] });
    expect(printed).toContain("may be this night");
  });

  test("an act stored as text only on that night is pointed out when the file bills it as an artist", async () => {
    stored = [{ id: 50, title: "A Night of Songs", venues: [HALL], artists: [], text_acts: [{ name: "Moon Owls", position: 0 }] }];
    expect(await run({ artists: [{ name: "Moon Owls" }] })).toEqual({ isDuplicate: false, possible: ["show 50 (A Night of Songs, Moon Owls)"] });
  });

  test("the preview of a stored night says what is not written, and that the title matched", async () => {
    stored = [{ id: 50, title: "Emo Night", venues: [HALL], artists: [] }];
    await run({ title: "Emo Night", is_party_night: true, night_kind: "dance party", artists: [{ name: "Moon Owls" }, { name: "DJ Example", text_only: true }] });
    expect(printed).toContain("Show 50 is taken for this one by its title");
    expect(printed).toContain("Not added to it: Moon Owls");
    expect(printed).toContain('Not written to show 50, which is already stored: is_party_night: true, night_kind, "DJ Example"');
    expect(printed).not.toContain("Party night");
    expect(printed).not.toContain("TEXT ONLY");
  });

  test("control characters in a title or a refused name do not reach the terminal", async () => {
    await run({ title: "A\u001b[2KB", artists: [] });
    await run({ title: "T", artists: [{ name: "DJ\u001b[2K" }, { name: "DJ\u001b[2K", text_only: true }] }).catch(() => {});
    expect(printed).toContain("is on the bill twice");
    expect(printed).not.toContain("\u001b[2K");
  });

  test("two bills with artists are never one show by their title", () => {
    expect(sameTitledNight({ title: "Matinee", artists: ["A"] }, { title: "Matinee", artists: ["B"] })).toBe(false);
  });
});

test("a file without the new fields gives the requests it always gave", async () => {
  const items = [
    show({
      title: "Album Release",
      price: 20,
      music_at: "8:00 PM",
      doors_at: "7:00 PM",
      artists: [{ name: "Moon Owls", is_headliner: true, set_type: "headliner" }, { name: "Brand New Band", new: true }, { name: "Other Band" }],
    }),
  ];
  await batch(items);
  expect(requests.map((r) => `${r.method} ${r.path}`)).toEqual([
    "GET /artists/search",
    "GET /artists/search",
    "GET /artists/search",
    "GET /venues/search",
    "GET /shows",
    "POST /shows",
  ]);
  expect(created()).toEqual([
    {
      event_date: "2027-01-16T03:00:00Z",
      city: "Phoenix",
      state: "AZ",
      artists: [{ id: 1, set_type: "headliner", is_headliner: true }, { name: "Brand New Band" }, { name: "Other Band" }],
      venues: [{ id: 7 }],
      title: "Album Release",
      price: 20,
      doors_at: "2027-01-16T02:00:00Z",
      music_at: "2027-01-16T03:00:00Z",
    },
  ]);
  expect(validateShow(items[0]).valid).toBe(true);
});

describe("a bill of artists and text-only names", () => {
  test("a stored bill sent back with a name added pins only what stands before an artist", () => {
    const bill = billOf({
      artists: [{ id: 1, name: "A" }, { id: 2, name: "B" }],
      text_acts: [{ name: "Host", kind: "host", position: 0 }, { name: "Closer", kind: null, position: 3 }],
    });
    expect(bill.map((act) => act.name)).toEqual(["Host", "A", "B", "Closer"]);
    expect(textActsBody([...bill, { name: "Late DJ", text_only: true }])).toEqual([{ name: "Host", kind: "host", position: 0 }, { name: "Closer" }, { name: "Late DJ" }]);
  });

  test("with no artist, the place the API gives an unplaced name is not sent back", () => {
    expect(textActsBody(billOf({ artists: [], text_acts: [{ name: "DJ Example", position: 0 }] }))).toEqual([{ name: "DJ Example" }]);
  });
});
