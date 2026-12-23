import { describe, test, expect } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { aegJsonAdapter } from "../src/lib/feeds/aegJson";
import { carbonhouseEventsAdapter } from "../src/lib/feeds/carbonhouseEvents";
import { firstAvenueShowsAdapter } from "../src/lib/feeds/firstAvenueShows";
import { prekindleJsonAdapter } from "../src/lib/feeds/prekindleJson";
import { rhpEventsAdapter } from "../src/lib/feeds/rhpEvents";
import { squarespaceEventsAdapter } from "../src/lib/feeds/squarespaceEvents";
import { ticketwebListAdapter } from "../src/lib/feeds/ticketwebList";
import { tribeEventsRestAdapter } from "../src/lib/feeds/tribeEventsRest";
import { adapterFor, parseRecipe, readFeed, FeedError, MAX_FEED_PAGES } from "../src/lib/feeds";
import type { FeedAdapter, FeedFetcher, FeedRun } from "../src/lib/feeds/types";

/** Recorded public feed responses, trimmed to a handful of events. */
function fixture(name: string): string {
  return readFileSync(join(import.meta.dir, "fixtures", "feeds", name), "utf8");
}

const TRIBE_URL = "https://www.birchmere.com/wp-json/tribe/events/v1/events?per_page=50&start_date=2026-12-20";
/** A run on 2026-12-20 (the date these recorded pages were requested on), venue-local. */
const RUN: FeedRun = { window: { today: "2026-12-20", boundDay: "2028-06-20" }, zone: "America/New_York" };

/** A fetcher over recorded bodies keyed by URL; any other URL is a test bug. */
function recorded(bodies: Record<string, string>): FeedFetcher & { calls: string[] } {
  const calls: string[] = [];
  const fn = (async (url: string) => {
    calls.push(url);
    const body = bodies[url];
    if (body === undefined) throw new Error(`unrecorded URL ${url}`);
    return { body, url };
  }) as FeedFetcher & { calls: string[] };
  fn.calls = calls;
  return fn;
}

describe("adapterFor", () => {
  test("knows the scripted kinds and nothing else", () => {
    expect(adapterFor("aeg-json")).toBe(aegJsonAdapter);
    expect(adapterFor("carbonhouse-events")).toBe(carbonhouseEventsAdapter);
    expect(adapterFor("first-avenue-shows")).toBe(firstAvenueShowsAdapter);
    expect(adapterFor("prekindle-json")).toBe(prekindleJsonAdapter);
    expect(adapterFor("rhp-events")).toBe(rhpEventsAdapter);
    expect(adapterFor("squarespace-events")).toBe(squarespaceEventsAdapter);
    expect(adapterFor("ticketweb-list")).toBe(ticketwebListAdapter);
    expect(adapterFor("tribe-events-rest")).toBe(tribeEventsRestAdapter);
    expect(adapterFor("ticketmaster-wordpress")).toBeUndefined();
    expect(adapterFor(null)).toBeUndefined();
  });
});

describe("parseRecipe", () => {
  test("reads fetch[0].url and room_name, ignores prose fields", () => {
    expect(
      parseRecipe({
        fetch: [{ url: " https://x.test/a.json ", method: "GET", notes: "prose" }],
        parse: { acts: "prose" },
        room_name: " The Room ",
      }),
    ).toEqual({ url: "https://x.test/a.json", roomNames: ["The Room"] });
  });

  test("room_name may list several rooms, each trimmed", () => {
    expect(parseRecipe({ fetch: [{ url: "https://x.test/a.json" }], room_name: [" Room A ", "Room B"] })).toEqual({
      url: "https://x.test/a.json",
      roomNames: ["Room A", "Room B"],
    });
    expect(parseRecipe({ fetch: [{ url: "https://x.test/a.json" }] })).toEqual({ url: "https://x.test/a.json" });
  });

  test("refuses a recipe the script cannot read whole", () => {
    expect(() => parseRecipe(null)).toThrow(FeedError);
    expect(() => parseRecipe({})).toThrow(/no fetch\[\] entry/);
    expect(() => parseRecipe({ fetch: [{ url: "https://a" }, { url: "https://b" }] })).toThrow(/2 fetches/);
    expect(() => parseRecipe({ fetch: [{ notes: "x" }] })).toThrow(/url is missing/);
    expect(() => parseRecipe({ fetch: [{ url: "https://a", method: "POST" }] })).toThrow(/not GET/);
    expect(() => parseRecipe({ fetch: [{ url: "https://a" }], room_name: "" })).toThrow(/room_name/);
    for (const bad of [[], ["Room A", ""], ["Room A", 3], [["Room A"]], 7, null, { name: "Room A" }]) {
      expect(() => parseRecipe({ fetch: [{ url: "https://a" }], room_name: bad })).toThrow(/room_name/);
    }
    expect(() => parseRecipe({ fetch: [{ url: "https://a" }], room_name: ["Room A", "room  a"] })).toThrow(
      /room_name lists "room  a" twice/,
    );
  });
});

describe("aeg-json", () => {
  const page = aegJsonAdapter.parsePage(fixture("aeg-json-venue-1486.json"));

  test("reads every recorded event", () => {
    expect(page.events).toHaveLength(6);
    expect(page.nextUrl).toBeUndefined();
  });

  test("day and clocks are the feed's venue-local start and doors", () => {
    const [mannheim] = page.events;
    expect(mannheim).toMatchObject({
      date: "2026-12-21",
      musicAt: "7:30 PM",
      doorsAt: "6:30 PM",
      room: "Texas Trust CU Theatre",
      ticketUrl: "https://www.axs.com/events/1518071/mannheim-steamroller-tickets",
      acts: [{ name: "Mannheim Steamroller", setType: "headliner" }],
    });
    expect(mannheim.title).toBeUndefined();
    // "$0" is AEG's placeholder for no price.
    expect(mannheim.price).toBeUndefined();
  });

  test("a headline subtitle becomes the title, not an act", () => {
    const gary = page.events[1];
    expect(gary.acts).toEqual([{ name: "Gary Owen", setType: "headliner" }]);
    expect(gary.title).toBe("Gary Owen: No Hard Feelings Tour");
    expect(gary.ageRequirement).toBe("12 & Over");
  });

  test("a WITH SPECIAL GUEST supporting line makes its acts guests", () => {
    expect(page.events[2].acts).toEqual([
      { name: "Kenny G", setType: "headliner" },
      { name: "Will Downing", setType: "special_guest" },
    ]);
  });

  test("the supporting line splits on the feed's commas and on with", () => {
    expect(page.events[3].acts).toEqual([
      { name: "R and B Winter Groove", setType: "headliner" },
      { name: "Leela James" },
      { name: "Raheem DeVaughn" },
      { name: "Anthony David", setType: "special_guest" },
    ]);
  });

  test("the headline splits on with but never on its commas", () => {
    expect(page.events[4].acts).toEqual([
      { name: "TOBYMAC", setType: "headliner" },
      { name: "Jeremy Camp, Seph Schlueter, Katy Nichole" },
    ]);
    expect(page.events[5].acts).toEqual([
      { name: "A Perfect Circle", setType: "headliner" },
      { name: "THE CULT", setType: "special_guest" },
    ]);
  });

  test("an inactive or TBD event is marked, not dropped by the adapter", () => {
    const doc = JSON.parse(fixture("aeg-json-venue-1486.json"));
    doc.events[0].active = false;
    doc.events[1].eventDateTime = "TBD";
    const [inactive, tbd] = aegJsonAdapter.parsePage(JSON.stringify(doc)).events;
    expect(inactive.feedExcluded).toBe("inactive");
    expect(tbd.date).toBeNull();
    expect(tbd.musicAt).toBeUndefined();
  });

  test("a price above $0 is read", () => {
    const doc = JSON.parse(fixture("aeg-json-venue-1486.json"));
    doc.events[0].ticketPriceLow = "$45.50";
    expect(aegJsonAdapter.parsePage(JSON.stringify(doc)).events[0].price).toBe(45.5);
  });

  test("a truncated or foreign document is the feed's failure", () => {
    const doc = JSON.parse(fixture("aeg-json-venue-1486.json"));
    doc.meta.total = 99;
    expect(() => aegJsonAdapter.parsePage(JSON.stringify(doc))).toThrow(/lists 99 events but carries 6/);
    expect(() => aegJsonAdapter.parsePage("<html>")).toThrow(/not valid JSON/);
    expect(() => aegJsonAdapter.parsePage('{"items":[]}')).toThrow(/no events array/);
  });
});

describe("prekindle-json", () => {
  const page = prekindleJsonAdapter.parsePage(fixture("prekindle-json-venue-557.json"));

  test("reads the JSON list inside the html string", () => {
    expect(page.events).toHaveLength(5);
  });

  test("the performer list is the bill, in order, with no slot stated", () => {
    const [kat, kt, headhunters, butts, destroy] = page.events;
    expect(kat).toMatchObject({
      date: "2026-12-21",
      acts: [{ name: "Kat Edmonson" }],
      title: "Kat Edmonson Have Your Merry Christmas With Me",
      price: 29.5,
      ticketUrl: "http://www.prekindle.com/event/15185-kat-edmonson-houston",
      room: "The Heights Theater",
    });
    expect(kat.musicAt).toBeUndefined();
    expect(kt.acts).toEqual([{ name: "KT Tunstall" }, { name: "Noah Vonne" }]);
    expect(headhunters.acts.map((a) => a.name)).toEqual(["Texas Headhunters", "Ian Moore", "Jesse Dayton", "Johnny Moeller"]);
    expect(butts.acts.map((a) => a.name)).toEqual(["Kaitlin Butts", "Angel White"]);
    expect(destroy.acts.map((a) => a.name)).toEqual(["Destroy Boys", "Illuminati Hotties", "The Rat Utopia Experiment"]);
    expect(destroy.title).toBeUndefined();
    for (const e of page.events) expect(e.feedExcluded).toBeUndefined();
  });

  test("an event that is not EventScheduled is marked", () => {
    const doc = JSON.parse(fixture("prekindle-json-venue-557.json"));
    const events = JSON.parse(doc.html);
    events[0].eventStatus = "http://schema.org/EventCancelled";
    delete events[1].eventStatus;
    doc.html = JSON.stringify(events);
    const parsed = prekindleJsonAdapter.parsePage(JSON.stringify(doc)).events;
    expect(parsed[0].feedExcluded).toBe("status EventCancelled");
    expect(parsed[1].feedExcluded).toBe("no event status");
  });

  test("a body without the html list is the feed's failure", () => {
    expect(() => prekindleJsonAdapter.parsePage('{"events":[]}')).toThrow(/no html string/);
    expect(() => prekindleJsonAdapter.parsePage('{"html":"<div>"}')).toThrow(/not a JSON event list/);
  });
});

describe("tribe-events-rest", () => {
  test("the first URL carries the run date as start_date, whatever the recipe wrote", () => {
    expect(tribeEventsRestAdapter.firstUrl({ url: TRIBE_URL }, "2027-01-05")).toBe(
      "https://www.birchmere.com/wp-json/tribe/events/v1/events?per_page=50&start_date=2027-01-05",
    );
    expect(
      tribeEventsRestAdapter.firstUrl(
        { url: "https://scottishriteauditorium.com/wp-json/tribe/events/v1/events?per_page=50&start_date=<today>" },
        "2027-01-05",
      ),
    ).toBe("https://scottishriteauditorium.com/wp-json/tribe/events/v1/events?per_page=50&start_date=2027-01-05");
  });

  test("decodes titles, reads the start as music_at, and keeps the subtitle off the bill", () => {
    const page = tribeEventsRestAdapter.parsePage(fixture("tribe-events-rest-venue-1858-page1.json"));
    const [dolenz, rush, skaggs] = page.events;
    expect(dolenz).toMatchObject({
      date: "2027-02-25",
      musicAt: "7:30 PM",
      title: "MICKY DOLENZ \u2013 60 Years Of The Monkees",
      acts: [{ name: "MICKY DOLENZ" }],
      room: "The Birchmere Music Hall",
    });
    expect(dolenz.doorsAt).toBeUndefined();
    expect(dolenz.ticketUrl).toBeUndefined();
    expect(dolenz.price).toBeUndefined();
    expect(rush.acts).toEqual([{ name: "TOM RUSH" }, { name: "JOHN GORKA", setType: "special_guest" }]);
    expect(skaggs.acts).toEqual([{ name: "RICKY SKAGGS & KENTUCKY THUNDER" }]);
    expect(skaggs.title).toBeUndefined();
    expect(page.nextUrl).toContain("page=2");
  });

  test("an all-day event states no music time", () => {
    const doc = JSON.parse(fixture("tribe-events-rest-venue-1858-page1.json"));
    doc.events[0].all_day = true;
    expect(tribeEventsRestAdapter.parsePage(JSON.stringify(doc)).events[0].musicAt).toBeUndefined();
  });
});

describe("readFeed", () => {
  test("follows next_rest_url across pages", async () => {
    const page1 = fixture("tribe-events-rest-venue-1858-page1.json");
    const page2 = fixture("tribe-events-rest-venue-1858-page2.json");
    const first = tribeEventsRestAdapter.firstUrl({ url: TRIBE_URL }, "2026-12-20");
    const next = JSON.parse(page1).next_rest_url;
    const fetcher = recorded({ [first]: page1, [next]: page2 });
    const { events, pages } = await readFeed(tribeEventsRestAdapter, { url: TRIBE_URL }, RUN, fetcher);
    expect(pages).toBe(2);
    expect(events).toHaveLength(5);
    expect(events[4].room).toBe("Warner Theatre");
    expect(fetcher.calls).toEqual([first, next]);
  });

  test("a next link to another host is the feed's failure", async () => {
    const page1 = JSON.parse(fixture("tribe-events-rest-venue-1858-page1.json"));
    page1.next_rest_url = "https://169.254.169.254/latest/meta-data/";
    const first = tribeEventsRestAdapter.firstUrl({ url: TRIBE_URL }, "2026-12-20");
    const fetcher = recorded({ [first]: JSON.stringify(page1) });
    await expect(readFeed(tribeEventsRestAdapter, { url: TRIBE_URL }, RUN, fetcher)).rejects.toThrow(
      /leaves the feed's host/,
    );
  });

  test("next links are held to the origin that answered after redirects, and resolve against it", async () => {
    const pager: FeedAdapter = {
      kind: "pager",
      firstUrl: () => "https://venue.example/feed",
      parsePage: (body) => (body === "1" ? { events: [], nextUrl: "/feed?page=2" } : { events: [] }),
    };
    const calls: string[] = [];
    // The bare domain redirects to www, which serves page 1 and links page 2 relatively.
    const fetcher = async (url: string) => {
      calls.push(url);
      return url === "https://venue.example/feed"
        ? { body: "1", url: "https://www.venue.example/feed" }
        : { body: "2", url };
    };
    const { pages } = await readFeed(pager, { url: "" }, RUN, fetcher);
    expect(pages).toBe(2);
    expect(calls).toEqual(["https://venue.example/feed", "https://www.venue.example/feed?page=2"]);
  });

  test("a repeating or endless next link stops", async () => {
    const loop: FeedAdapter = {
      kind: "loop",
      firstUrl: () => "https://x.test/p",
      parsePage: () => ({ events: [], nextUrl: "https://x.test/p" }),
    };
    const empty = async (url: string) => ({ body: "{}", url });
    await expect(readFeed(loop, { url: "" }, RUN, empty)).rejects.toThrow(/repeats a page/);
    let n = 0;
    const endless: FeedAdapter = {
      kind: "endless",
      firstUrl: () => "https://x.test/p0",
      parsePage: () => ({ events: [], nextUrl: `https://x.test/p${++n}` }),
    };
    await expect(readFeed(endless, { url: "" }, RUN, empty)).rejects.toThrow(
      new RegExp(`past ${MAX_FEED_PAGES} pages`),
    );
  });
});
