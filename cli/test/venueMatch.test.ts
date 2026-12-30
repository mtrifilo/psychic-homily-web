import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { processBatch } from "../src/commands/batch";
import { submitFestivals } from "../src/commands/submit-festival";
import { submitShows } from "../src/commands/submit-show";
import { submitVenues } from "../src/commands/submit-venue";
import { APIClient } from "../src/lib/api";
import { FailedItems } from "../src/lib/failedItems";
import { findVenue, matchVenue } from "../src/lib/venueMatch";

interface Room {
  name: string;
  city: string;
  state: string;
  country?: string;
}
const corpus = JSON.parse(
  readFileSync(join(import.meta.dir, "../../backend/internal/utils/testdata/venue_match_corpus.json"), "utf8"),
) as Record<"same" | "different", { why: string; a: Room; b: Room }[]>;
const stored = (room: Room, id = 7, extra: object = {}) => ({ id, slug: `v${id}`, ...room, ...extra });
const both = (pairs: { why: string; a: Room; b: Room }[]) =>
  pairs.flatMap(({ why, a, b }): [string, Room, Room][] => [[why, a, b], [`${why}, the other way`, b, a]]);

describe("matchVenue", () => {
  test.each(both(corpus.same))("same room: %s", (_why, wanted, room) => {
    expect(matchVenue(wanted, [stored(room)]).venue?.id).toBe(7);
  });

  test.each(both(corpus.different))("not the same room: %s", (_why, wanted, room) => {
    expect(matchVenue(wanted, [stored(room)]).venue).toBeUndefined();
  });

  test("between twins the stated name wins, then the oldest row", () => {
    const at = { city: "Dallas", state: "TX" };
    const twins = [stored({ name: "TX Tea Room Dallas", ...at }, 885), stored({ name: "TX Tea Room", ...at }, 259)];
    expect(matchVenue({ name: "tx tea room dallas", ...at }, twins)).toMatchObject({ venue: { id: 885 }, sameName: true });
    expect(matchVenue({ name: "TX Tea Room", ...at }, twins)).toMatchObject({ venue: { id: 259 }, sameName: true });
    expect(matchVenue({ name: "The TX Tea Room", ...at }, twins)).toMatchObject({ venue: { id: 259 }, sameName: false });
    expect(matchVenue({ name: "TX Tea-Room Dallas", ...at }, [...twins].reverse())).toMatchObject({ venue: { id: 885 } });
  });

  test("a venue with no city matches nothing", () => {
    expect(matchVenue({ name: "Casbah" }, [stored({ name: "Casbah", city: "", state: "" })]).venue).toBeUndefined();
  });

  test("an equal address is a possible twin, never a match", () => {
    const at = { city: "Charlotte", state: "NC" };
    const fillmore = stored({ name: "The Fillmore Charlotte", ...at }, 8, { address: "820 Hamilton Street" });
    const result = matchVenue({ name: "The Underground", ...at, address: "820 Hamilton St." }, [fillmore]);
    expect(result.venue).toBeUndefined();
    expect(result.possible.map((p) => [p.venue.id, p.why])).toEqual([[8, "is at this address"]]);
  });

  test("names what a person should look at, and leaves out other states and unrelated names", () => {
    const wanted = { name: "The Fonda Theatre", city: "Los Angeles", state: "CA" };
    const result = matchVenue(wanted, [
      stored({ name: "Fonda Theatre", city: "Hollywood", state: "CA" }, 1),
      stored({ name: "Fonda Theatre", city: "Hollywood", state: "FL" }, 2),
      stored({ name: "Rooftop at the Fonda Theatre", city: "Los Angeles", state: "CA" }, 3),
      stored({ name: "The Echo", city: "Los Angeles", state: "CA" }, 4),
      stored({ name: "Fonda Theatre", city: "Los Angeles", state: "TX" }, 5),
    ]);
    expect(result.possible.map((p) => [p.venue.id, p.why])).toEqual([
      [1, "has this name in Hollywood, CA"],
      [3, "has a similar name in this city"],
      [5, "has this name in Los Angeles, TX"],
    ]);
  });
});

const ENV = { url: "http://api.test", token: "phk_test" };
const realFetch = globalThis.fetch;
const realWrite = process.stderr.write;
let catalogue: object[];
let searched: string[];
let writes: { request: string; body: Record<string, unknown> }[];
let stderr: string;

beforeEach(() => {
  [catalogue, searched, writes, stderr] = [[], [], [], ""];
  process.stderr.write = ((chunk: string | Uint8Array) => {
    stderr += String(chunk);
    return true;
  }) as typeof process.stderr.write;
  globalThis.fetch = (async (input: string, init?: RequestInit) => {
    const url = new URL(input);
    const method = init?.method ?? "GET";
    if (method !== "GET") {
      writes.push({ request: `${method} ${url.pathname}`, body: JSON.parse(String(init?.body)) });
      return Response.json({ id: 900 });
    }
    if (url.pathname !== "/venues/search") return Response.json({});
    searched.push(url.searchParams.get("q")!);
    return Response.json({ venues: catalogue });
  }) as unknown as typeof fetch;
});
afterEach(() => {
  globalThis.fetch = realFetch;
  process.stderr.write = realWrite;
});

/** Makes the search answer as given, by query. */
const answer = (rows: Record<string, object[]>) => {
  globalThis.fetch = (async (input: string) => {
    const query = new URL(input).searchParams.get("q")!;
    searched.push(query);
    return Response.json({ venues: rows[query] ?? [] });
  }) as unknown as typeof fetch;
};

test.each([
  ["the bare name", { name: "The Tulips Fort Worth" }, "tulips", { name: "Tulips" }],
  ["the bare name with its city", { name: "House of Blues" }, "house of blues fort worth", { name: "House of Blues Fort Worth" }],
])("a room the search returns only for %s is found", async (_what, wanted, query, room) => {
  const at = { city: "Fort Worth", state: "TX" };
  answer({ [query]: [stored({ ...room, ...at })] });
  expect((await findVenue(new APIClient(ENV), { ...wanted, ...at })).venue?.id).toBe(7);
});

test("a venue stored under the stated name takes one search", async () => {
  answer({ Tulips: [stored({ name: "Tulips", city: "Fort Worth", state: "TX" })] });
  await findVenue(new APIClient(ENV), { name: "Tulips", city: "Fort Worth", state: "TX" });
  expect(searched).toEqual(["Tulips"]);
});

test("a row returned by two searches is one possible twin", async () => {
  const lawn = stored({ name: "Tulips Lawn", city: "Fort Worth", state: "TX" });
  answer({ "The Tulips": [lawn], tulips: [lawn] });
  const match = await findVenue(new APIClient(ENV), { name: "The Tulips", city: "Fort Worth", state: "TX" });
  expect(match.possible).toHaveLength(1);
});

/** What each path does with a venue: the stored id it uses, or null when it takes the venue for a new one. */
const paths: [string, (room: Room) => Promise<number | null>][] = [
  ["show", async (room) => {
    const show = { event_date: "2027-03-06", city: room.city, state: room.state, artists: [{ name: "Act" }], venues: [room] };
    await submitShows(new APIClient(ENV), JSON.stringify(show), true);
    const [venue] = writes.find((w) => w.request === "POST /shows")!.body.venues as { id?: number }[];
    return venue.id ?? null;
  }],
  ["festival", async (room) => {
    const festival = {
      name: "Fest", series_slug: "fest", edition_year: 2027, start_date: "2027-03-06", end_date: "2027-03-08",
      city: room.city, state: room.state, venues: [{ name: room.name }],
    };
    await submitFestivals([festival], ENV, true);
    return (writes.find((w) => w.request === "POST /festivals/900/venues")?.body.venue_id as number) ?? null;
  }],
  ["venue item", async (room) => {
    const result = await submitVenues(new APIClient(ENV), [{ ...room, website: "https://room.example" }], true);
    expect(writes).toHaveLength(1);
    if (result.creates === 1) return null;
    return Number(writes[0].request.replace("PUT /venues/", ""));
  }],
];
const texas = corpus.same.filter(({ a }) => a.state === "TX");

describe.each(paths)("the %s path", (_path, use) => {
  test.each(texas.map(({ a, b }): [string, Room, Room][][number] => [b.name, a, b]))("takes %s for the stored room", async (_name, a, b) => {
    catalogue = [stored(a)];
    expect(await use(b)).toBe(7);
  });

  test.each([
    ["House of Blues", "Dallas", "TX", { name: "House of Blues", city: "Chicago", state: "IL" }],
    ["Richmond Music Hall", "Richmond", "VA", { name: "Rose Music Hall", city: "Columbia", state: "MO" }],
    ["White Oak Music Hall Lawn", "Houston", "TX", { name: "White Oak Music Hall", city: "Houston", state: "TX" }],
  ] as [string, string, string, Room][])("does not take %s for another room", async (name, city, state, other) => {
    catalogue = [stored(other)];
    expect(await use({ name, city, state })).toBeNull();
  });

  test("says which stored venue may be the room it calls new", async () => {
    catalogue = [stored({ name: "White Oak Music Hall", city: "Houston", state: "TX" })];
    await use({ name: "White Oak Music Hall Lawn", city: "Houston", state: "TX" });
    expect(stderr).toContain('Possible twin: "White Oak Music Hall" (ID 7) has a similar name in this city');
  });
});

describe("a festival's venue", () => {
  const festival = (extra: object) => ({
    name: "Fest", series_slug: "fest", edition_year: 2027, start_date: "2027-03-06", end_date: "2027-03-08", ...extra,
  });

  test("may state its own city, and one name in two cities is two lookups", async () => {
    catalogue = [stored({ name: "House of Blues", city: "Dallas", state: "TX" }, 1), stored({ name: "House of Blues", city: "Houston", state: "TX" }, 2)];
    const venues = [{ name: "House of Blues" }, { name: "House of Blues", city: "Houston", state: "TX" }];
    const [result] = await submitFestivals([festival({ city: "Dallas", state: "TX", venues })], ENV, true);
    expect(result.venueResults?.map((v) => v.venueId)).toEqual([1, 2]);
  });

  test("is not linked when nothing states a city, and the run says so", async () => {
    catalogue = [stored({ name: "House of Blues", city: "Dallas", state: "TX" })];
    const [result] = await submitFestivals([festival({ venues: [{ name: "House of Blues" }] })], ENV, true);
    expect(result.venueResults?.map((v) => v.action)).toEqual(["not_found"]);
    expect(stderr).toContain("neither it nor the festival states a city");
  });
});

test("a festival's dry run names every venue it will not link", async () => {
  catalogue = [stored({ name: "Southgate House", city: "Newport", state: "KY" })];
  const festival = {
    name: "River Fest", series_slug: "river-fest", edition_year: 2027, start_date: "2027-07-01", end_date: "2027-07-02",
    city: "Cincinnati", state: "OH", venues: [{ name: "Southgate House" }],
  };
  await submitFestivals([festival], ENV, false);
  expect(stderr).toContain('"Southgate House" will not be linked: no stored venue matches it in Cincinnati, OH');
  expect(writes).toEqual([]);
});

describe("a name stored in a same-named city elsewhere", () => {
  const maine = { name: "Crystal Ballroom", city: "Portland", state: "ME" };
  beforeEach(() => {
    catalogue = [stored({ name: "Crystal Ballroom", city: "Portland", state: "OR" })];
  });

  test("is an error on a show and on a venue item, and nothing is written", async () => {
    const show = { event_date: "2027-03-06", city: "Portland", state: "ME", artists: [{ name: "Act" }], venues: [maine] };
    expect(await submitShows(new APIClient(ENV), JSON.stringify(show), true)).toMatchObject({ created: 0, failed: 1 });
    expect(await submitVenues(new APIClient(ENV), [maine], true)).toMatchObject({ creates: 0, updates: 0, errors: 1 });
    expect(stderr).toContain('"Crystal Ballroom" is stored in Portland, OR (ID 7)');
    expect(writes).toEqual([]);
  });

  const showAt = (venue: Room) =>
    ({ event_date: "2027-03-06", city: venue.city, state: venue.state, artists: [{ name: "Act" }], venues: [venue] });

  test("under another spelling, only a venue item can create the room", async () => {
    const the = { ...maine, name: "The Crystal Ballroom" };
    expect(await submitShows(new APIClient(ENV), JSON.stringify(showAt(the)), true)).toMatchObject({ created: 0, failed: 1 });
    expect(stderr).toContain('the API may take it for "Crystal Ballroom" (ID 7) in Portland, OR');
    expect(writes).toEqual([]);
    const batch = [{ entity_type: "venue", ...the }, { entity_type: "show", ...showAt(the) }] as Parameters<typeof processBatch>[0];
    expect(await processBatch(batch, ENV, false)).toMatchObject({ totalCreated: 2, totalErrors: 0 });
  });

  test("does not stop an update of the stored room, whichever item comes first", async () => {
    catalogue = [stored({ ...maine, name: "The Crystal Ballroom" }, 5)];
    const items = [{ ...maine, state: "OR" }, { ...maine, website: "https://room.example" }];
    for (const order of [items, [...items].reverse()]) {
      expect(await submitVenues(new APIClient(ENV), order, false)).toMatchObject({ creates: 1, updates: 1, errors: 0 });
    }
  });

  test("is an error between two new venues of one run too", async () => {
    catalogue = [];
    const oregon = { ...maine, state: "OR" };
    const shows = JSON.stringify([showAt(oregon), { ...showAt(maine), event_date: "2027-03-07" }]);
    expect(await submitShows(new APIClient(ENV), shows, false)).toMatchObject({ created: 1, failed: 1 });
    expect(stderr).toContain('"Crystal Ballroom" cannot be created beside "Crystal Ballroom" in Portland, OR, which this run creates');
    const respelled = JSON.stringify([showAt(oregon), { ...showAt({ ...maine, name: "The Crystal Ballroom" }), event_date: "2027-03-07" }]);
    expect(await submitShows(new APIClient(ENV), respelled, false)).toMatchObject({ created: 1, failed: 1 });
    expect(stderr).toContain('the API may take it for "Crystal Ballroom" in Portland, OR, which this run creates');
    expect(await submitVenues(new APIClient(ENV), [oregon, maine], false)).toMatchObject({ creates: 1, errors: 1 });
  });
});

test("two spellings of one new room in a file are not both created", async () => {
  const at = { city: "Fort Worth", state: "TX" };
  const result = await submitVenues(new APIClient(ENV), [{ name: "Tulips", ...at }, { name: "Tulips Fort Worth", ...at }], true);
  expect(result).toMatchObject({ creates: 1, errors: 1 });
  expect(stderr).toContain('it is the same room as venue 1, "Tulips"');
});

test("a batch dry run does not warn about a festival's venue that the batch creates", async () => {
  const at = { city: "Phoenix", state: "AZ" };
  const fest = { name: "Fest", series_slug: "fest", edition_year: 2027, start_date: "2027-03-06", end_date: "2027-03-08", ...at };
  const items = [
    { entity_type: "venue", name: "New Park", ...at },
    { entity_type: "festival", ...fest, venues: [{ name: "The New Park" }, { name: "Old Park" }] },
  ] as Parameters<typeof processBatch>[0];
  await processBatch(items, ENV, false);
  expect(stderr).not.toContain('"The New Park" will not be linked');
  expect(stderr).toContain('"Old Park" will not be linked');
});

test("a failed venue blocks the items at its room under any spelling, and no other room", () => {
  const failed = new FailedItems();
  failed.addFailedVenue({ name: "House of Blues", city: "Dallas", state: "TX" });
  const show = (name: string, city: string, state: string) => ({ event_date: "2027-03-06", venues: [{ name, city, state }] });
  const kept = failed.clear("show", [
    show("House of Blues Dallas", "Dallas", "TX"),
    show("House of Blues", "Chicago", "IL"),
    show("House of Blues Lawn", "Dallas", "TX"),
  ]);
  expect(kept.map((s) => (s.venues as { name: string }[])[0].name)).toEqual(["House of Blues", "House of Blues Lawn"]);
  const at = { city: "Dallas", state: "TX" };
  expect(failed.clear("festival", [{ name: "Fest", ...at, venues: [{ name: "The House of Blues" }] }])).toEqual([]);
});
