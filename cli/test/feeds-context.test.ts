import { describe, test, expect } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { aegJsonAdapter } from "../src/lib/feeds/aegJson";
import { prekindleJsonAdapter } from "../src/lib/feeds/prekindleJson";
import { tribeEventsRestAdapter } from "../src/lib/feeds/tribeEventsRest";
import { readFeed, MAX_FEED_PAGES } from "../src/lib/feeds";
import { shareFeedFetches } from "../src/lib/feeds/fetchFeed";
import { SHOW_EVENT_DATE_BOUND_MONTHS, showEventDateBound } from "../src/lib/dateBound";
import { dayInZone } from "../src/lib/showTimes";
import type { ContextFeedAdapter, FeedFetcher, FeedPage, FeedPageContext, FeedRun } from "../src/lib/feeds/types";

function fixture(name: string): string {
  return readFileSync(join(import.meta.dir, "fixtures", "feeds", name), "utf8");
}

/** The run the runner builds for a venue in `zone` at `now`. */
function runAt(now: string, zone: string): FeedRun {
  const at = new Date(now);
  return {
    window: { today: dayInZone(at.getTime(), zone), boundDay: dayInZone(showEventDateBound(at).getTime(), zone) },
    zone,
  };
}

/** A fetcher over fixed bodies keyed by URL, recording what it was asked for. */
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

describe("body-only adapters read through the runner exactly as alone", () => {
  const run = runAt("2026-12-20T18:00:00Z", "America/Chicago");

  test("aeg-json and prekindle-json: one page, the same events", async () => {
    for (const [adapter, name] of [
      [aegJsonAdapter, "aeg-json-venue-1486.json"],
      [prekindleJsonAdapter, "prekindle-json-venue-557.json"],
    ] as const) {
      const url = "https://feed.example/events.json";
      const body = fixture(name);
      const { events, pages } = await readFeed(adapter, { url }, run, recorded({ [url]: body }));
      expect(pages).toBe(1);
      expect(events.length).toBeGreaterThan(0);
      expect(events).toEqual(adapter.parsePage(body).events);
    }
  });

  test("tribe-events-rest: both pages, the same events in the same order", async () => {
    const recipe = { url: "https://www.birchmere.com/wp-json/tribe/events/v1/events?per_page=50&start_date=2026-12-20" };
    const page1 = fixture("tribe-events-rest-venue-1858-page1.json");
    const page2 = fixture("tribe-events-rest-venue-1858-page2.json");
    const first = tribeEventsRestAdapter.firstUrl(recipe, run.window.today);
    const fetcher = recorded({ [first]: page1, [JSON.parse(page1).next_rest_url]: page2 });
    const { events, pages } = await readFeed(tribeEventsRestAdapter, recipe, run, fetcher);
    expect(pages).toBe(2);
    expect(events).toEqual([...tribeEventsRestAdapter.parsePage(page1).events, ...tribeEventsRestAdapter.parsePage(page2).events]);
  });
});

// --- A month-paged calendar, shaped like first-avenue.com/shows/?start_date=YYYYMMDD ---

const CALENDAR_URL = "https://calendar.example/shows/";

/** "YYYYMMDD" -> the first day of the next month, "YYYY-MM-DD". */
function nextMonthStart(startDate: string): string {
  const year = Number(startDate.slice(0, 4));
  const month = Number(startDate.slice(4, 6));
  return month === 12 ? `${year + 1}-01-01` : `${year}-${String(month + 1).padStart(2, "0")}-01`;
}

/**
 * A test-only reader of a month-paged calendar whose every page links the
 * next month. It reads the month it was given from the URL that answered and
 * follows the page's next link only while that month starts before the run's
 * bound.
 */
const monthWalker: ContextFeedAdapter = {
  kind: "test-month-walk",
  firstUrl(recipe, runDate) {
    const url = new URL(recipe.url);
    url.searchParams.set("start_date", runDate.replaceAll("-", ""));
    return url.toString();
  },
  parsePage(body, context) {
    const doc = JSON.parse(body) as { month: string; next: string };
    const page: FeedPage = { events: [{ date: `${doc.month}-15`, acts: [{ name: `Act ${doc.month}` }] }] };
    const startDate = new URL(context.url).searchParams.get("start_date") ?? "";
    if (nextMonthStart(startDate) < context.window.boundDay) page.nextUrl = doc.next;
    return page;
  },
};

/** The calendar server: any start_date answers with that month and a link to the next one, forever. */
function calendarServer(): FeedFetcher & { calls: string[] } {
  const calls: string[] = [];
  const fn = (async (url: string) => {
    calls.push(url);
    const startDate = new URL(url).searchParams.get("start_date") ?? "";
    const month = `${startDate.slice(0, 4)}-${startDate.slice(4, 6)}`;
    const next = `?start_date=${nextMonthStart(startDate).replaceAll("-", "")}`;
    return { body: JSON.stringify({ month, next }), url };
  }) as FeedFetcher & { calls: string[] };
  fn.calls = calls;
  return fn;
}

describe("an adapter walking month pages", () => {
  test("stops at the run's date bound, not at MAX_FEED_PAGES", async () => {
    const run = runAt("2026-12-21T18:00:00Z", "America/Chicago");
    expect(run.window).toEqual({ today: "2026-12-21", boundDay: "2028-06-21" });
    const server = calendarServer();
    const { events, pages } = await readFeed(monthWalker, { url: CALENDAR_URL }, run, server);
    expect(pages).toBe(19);
    expect(server.calls[0]).toBe(`${CALENDAR_URL}?start_date=20261221`);
    expect(server.calls.at(-1)).toBe(`${CALENDAR_URL}?start_date=20280601`);
    expect(events.at(-1)?.date).toBe("2028-06-15");
  });

  test("MAX_FEED_PAGES covers a month a page over the longest window, so a change to the date bound fails here first", () => {
    // The run's month, the bound's months, and the month an overflowing bound reaches.
    expect(MAX_FEED_PAGES).toBeGreaterThanOrEqual(SHOW_EVENT_DATE_BOUND_MONTHS + 2);
  });

  test("the longest window (the bound overflowing a short month) still fits under MAX_FEED_PAGES", async () => {
    // Aug 31 plus 18 months is Feb 31, which overflows to Mar 2: Aug through Mar is 20 months.
    const run = runAt("2026-08-31T18:00:00Z", "America/Chicago");
    expect(run.window).toEqual({ today: "2026-08-31", boundDay: "2028-03-02" });
    const server = calendarServer();
    const { pages } = await readFeed(monthWalker, { url: CALENDAR_URL }, run, server);
    expect(pages).toBe(20);
    expect(pages).toBeLessThanOrEqual(MAX_FEED_PAGES);
    expect(server.calls.at(-1)).toBe(`${CALENDAR_URL}?start_date=20280301`);
  });

  test("sources sharing a fetcher send each month once, each walking to its own bound", async () => {
    const server = calendarServer();
    const shared = shareFeedFetches(server);
    const near = runAt("2026-12-21T18:00:00Z", "America/Chicago");
    const shorter: FeedRun = { ...near, window: { ...near.window, boundDay: "2027-03-10" } };
    const a = await readFeed(monthWalker, { url: CALENDAR_URL }, near, shared);
    const b = await readFeed(monthWalker, { url: CALENDAR_URL }, shorter, shared);
    expect(a.pages).toBe(19);
    expect(b.pages).toBe(4);
    expect(b.events).toEqual(a.events.slice(0, 4));
    expect(server.calls).toHaveLength(19);
    expect(new Set(server.calls).size).toBe(19);
  });
});

describe("an adapter reads the zone, the answered URL and the recipe", () => {
  let seen: FeedPageContext[] = [];
  /**
   * A test-only reader of a feed that states each start as epoch ms (as
   * Squarespace does): the venue-local day needs the venue's zone.
   */
  const epochReader: ContextFeedAdapter = {
    kind: "test-epoch",
    firstUrl: (recipe) => recipe.url,
    parsePage(body, context) {
      seen.push(context);
      const doc = JSON.parse(body) as { upcoming: Array<{ id: string; startDate: number }> };
      return { events: doc.upcoming.map((e) => ({ date: dayInZone(e.startDate, context.zone), acts: [], feedId: e.id })) };
    },
  };

  // 02:30 UTC on Dec 22 is the evening of Dec 21 in every US zone.
  const body = JSON.stringify({ upcoming: [{ id: "a1", startDate: Date.parse("2026-12-22T02:30:00Z") }] });
  const requested = "https://venue.example/events?format=json";
  const answered = "https://www.venue.example/events?format=json";
  // The bare domain redirects to www, so the URL that answered differs from the one asked for.
  const redirecting: FeedFetcher = async (url) => {
    if (url !== requested) throw new Error(`unexpected URL ${url}`);
    return { body, url: answered };
  };

  test("the day comes from the venue's zone; the context names the URL that answered and the recipe", async () => {
    seen = [];
    const recipe = { url: requested, roomNames: ["The Rabbit Box"] };
    const run = runAt("2026-12-21T18:00:00Z", "America/Los_Angeles");
    const { events } = await readFeed(epochReader, recipe, run, redirecting);
    expect(events).toEqual([{ date: "2026-12-21", acts: [], feedId: "a1" }]);
    expect(seen).toEqual([{ ...run, recipe, url: answered }]);

    const utc = await readFeed(epochReader, recipe, runAt("2026-12-21T18:00:00Z", "UTC"), redirecting);
    expect(utc.events[0].date).toBe("2026-12-22");
  });

  test("each page gets its own copy: an adapter that changes its context changes nothing the runner or a later page sees", async () => {
    const pages: FeedPageContext[] = [];
    const meddler: ContextFeedAdapter = {
      kind: "test-meddler",
      firstUrl(recipe) {
        recipe.roomNames?.push("From firstUrl");
        return recipe.url;
      },
      parsePage(page, context) {
        pages.push(structuredClone(context));
        context.window.boundDay = "2000-01-01";
        context.recipe.roomNames?.push("Another Room");
        return page === "1" ? { events: [], nextUrl: "?page=2" } : { events: [] };
      },
    };
    const run = runAt("2026-12-21T18:00:00Z", "America/Chicago");
    const recipe = { url: "https://venue.example/feed", roomNames: ["Main Room"] };
    const fetcher = recorded({ "https://venue.example/feed": "1", "https://venue.example/feed?page=2": "2" });
    await readFeed(meddler, recipe, run, fetcher);
    expect(run.window.boundDay).toBe("2028-06-21");
    expect(recipe.roomNames).toEqual(["Main Room"]);
    expect(pages[1].window.boundDay).toBe("2028-06-21");
    expect(pages[1].recipe.roomNames).toEqual(["Main Room"]);
  });

  test("an offset-paged feed takes its next offset from the URL that answered", async () => {
    /** A test-only reader of /events_ajax/<offset>, two events a page, shaped like the carbonhouse pages. */
    const offsetReader: ContextFeedAdapter = {
      kind: "test-offset",
      firstUrl: (recipe) => `${recipe.url}events_ajax/0`,
      parsePage(page, context) {
        const events = (JSON.parse(page) as string[]).map((date) => ({ date, acts: [] }));
        const offset = Number(/\/events_ajax\/(\d+)$/.exec(new URL(context.url).pathname)?.[1]);
        const last = events.at(-1)?.date;
        const more = events.length === 2 && last !== undefined && last < context.window.boundDay;
        return more ? { events, nextUrl: `/events_ajax/${offset + 2}` } : { events };
      },
    };
    const base = "https://hall.example/";
    const fetcher = recorded({
      [`${base}events_ajax/0`]: '["2026-12-22","2027-01-05"]',
      [`${base}events_ajax/2`]: '["2027-02-01","2028-07-01"]',
      [`${base}events_ajax/4`]: '["2028-08-01"]',
    });
    const { events, pages } = await readFeed(offsetReader, { url: base }, runAt("2026-12-21T18:00:00Z", "America/Chicago"), fetcher);
    expect(pages).toBe(2);
    expect(events.map((e) => e.date)).toEqual(["2026-12-22", "2027-01-05", "2027-02-01", "2028-07-01"]);
    expect(fetcher.calls).toEqual([`${base}events_ajax/0`, `${base}events_ajax/2`]);
  });
});
