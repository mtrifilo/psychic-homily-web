import { describe, test, expect } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { rhpEventsAdapter } from "../src/lib/feeds/rhpEvents";
import { adapterFor, readFeed, FeedError } from "../src/lib/feeds";
import type { FeedAdapter, FeedEvent, FeedFetcher, FeedRun } from "../src/lib/feeds/types";

/** Synthetic pages shaped like the plugin's list page; every name, link and id is invented. */
function fixture(name: string): string {
  return readFileSync(join(import.meta.dir, "fixtures", "feeds", name), "utf8");
}

const PAGE_1 = "https://examplehall.test/events/";
const PAGE_2 = "https://examplehall.test/events/page/2/";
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

/** A list-layout page holding the given headings and cards, in document order. */
function listPage(...parts: string[]): string {
  return `<html><body><div class="generalView rhp-desktop-list rhp-mobile-list">${parts.join("\n")}</div></body></html>`;
}
const heading = (text: string) => `<span class='rhp-events-list-separator-month d-flex'><span>${text}</span></span>`;
const card = (date: string, inner = `<h2 class="rhp-event__title--list">Some Band</h2>`) =>
  `<div class = "eventWrapper rhp-event__single-event--list"><div id="eventDate">${date}</div>${inner}</div>`;
const dates = (body: string) => rhpEventsAdapter.parsePage(body).events.map((e) => e.date);

describe("rhp-events: registration", () => {
  test("the adapter is registered for kind rhp-events and reads the recipe URL as written", () => {
    expect(adapterFor("rhp-events")).toBe(rhpEventsAdapter);
    expect(rhpEventsAdapter.firstUrl({ url: PAGE_1 }, "2026-12-20")).toBe(PAGE_1);
    expect(rhpEventsAdapter.repeatsPages).toBe(true);
  });
});

describe("rhp-events: card fields", () => {
  const page = rhpEventsAdapter.parsePage(fixture("rhp-events-page1.html"));
  const [party, bandOne, bandFour, cancelled, bandEight] = page.events;

  test("reads every list card and none of the sidebar widget", () => {
    expect(page.events).toHaveLength(5);
    expect(page.events.map((e) => e.acts[0]?.name)).not.toContain("Sidebar Widget Event");
    expect(page.nextUrl).toBe(PAGE_2);
  });

  test("title, support line, clocks, price, age, ticket link, room and key", () => {
    expect(bandOne).toEqual({
      date: "2026-12-31",
      title: "Band One – New Year’s Eve Tour",
      // The subheader is free text: a comma does not split it.
      acts: [{ name: "Band One" }, { name: "Band Two, Band Three" }],
      doorsAt: "7:00 PM",
      musicAt: "8:00 PM",
      price: 16.65,
      ticketUrl: "https://www.etix.com/ticket/p/11112222/band-one-exampleville-example-hall?partner_id=100&cobrand=example",
      ageRequirement: "All Ages",
      room: "Example Hall",
      feedId: "band-one-new-years-eve",
    });
  });

  test("a bare show time, a free show with no ticket link, and an encoded room title", () => {
    expect(party).toMatchObject({ date: "2026-12-26", musicAt: "9:00 PM", room: "Example Hall’s Back Room" });
    expect(party.acts).toEqual([{ name: "The Holiday Dance Party" }, { name: "DJ Example" }]);
    expect(party.title).toBeUndefined();
    expect(party.doorsAt).toBeUndefined();
    expect(party.ticketUrl).toBeUndefined();
  });

  test("a title split by the shared rule, and a price range left unread", () => {
    expect(bandFour.acts).toEqual([{ name: "Band Four" }, { name: "Band Five" }]);
    expect(bandFour).toMatchObject({ doorsAt: "6:30 PM", musicAt: "7:30 PM", feedId: "band-four" });
    expect(bandFour.price).toBeUndefined();
  });

  test("a Canceled call to action marks the event off; a card with no venue names no room", () => {
    expect(cancelled.feedExcluded).toBe("cancelled");
    expect(cancelled.room).toBeUndefined();
    expect(bandFour.feedExcluded).toBeUndefined();
  });

  test("a stated year, a special guest line, venue text with no link, and the Etix id as the key", () => {
    expect(bandEight).toMatchObject({
      date: "2027-01-17",
      acts: [{ name: "Band Eight" }, { name: "Band Six", setType: "special_guest" }],
      room: "Example Hall",
      feedId: "etix:55556666",
    });
  });
});

describe("rhp-events: the year", () => {
  test("comes from the month heading above each card, across December to January", () => {
    expect(
      dates(listPage(heading("December 2026"), card("Thu, Dec 31"), heading("January 2027"), card("Fri, Jan 01"), card("Sat, Jan 09"))),
    ).toEqual(["2026-12-31", "2027-01-01", "2027-01-09"]);
    expect(dates(listPage(heading("December 2027"), card("Fri, Dec 31"), heading("January 2028"), card("Sat, Jan 01")))).toEqual([
      "2027-12-31",
      "2028-01-01",
    ]);
  });

  test("a day that cannot be dated is passed on as written for the date check", () => {
    // No heading above the card on its page.
    expect(dates(listPage(card("Sat, Jan 09"), heading("February 2027")))).toEqual(["Sat, Jan 09"]);
    // A heading for another month.
    expect(dates(listPage(heading("December 2026"), card("Sat, Jan 09")))).toEqual(["Sat, Jan 09"]);
    // A weekday that does not fall on the inferred day.
    expect(dates(listPage(heading("January 2028"), card("Sat, Jan 09")))).toEqual(["Sat, Jan 09"]);
    // No such day, and no readable shape.
    expect(dates(listPage(heading("February 2027"), card("Tue, Feb 30")))).toEqual(["Tue, Feb 30"]);
    expect(dates(listPage(heading("January 2027"), card("Jan 9 - Jan 10")))).toEqual(["Jan 9 - Jan 10"]);
  });

  test("a stated year wins over the heading; no weekday, spacing around commas and parts in tags are fine; no date is undated", () => {
    expect(dates(listPage(heading("December 2026"), card("Sat, Jan 09, 2027")))).toEqual(["2027-01-09"]);
    expect(dates(listPage(heading("September 2027"), card("Sept 3")))).toEqual(["2027-09-03"]);
    expect(dates(listPage(heading("<b>January</b>, 2027"), card("<span>Sat</span>, <span>Jan</span> <span>09</span>")))).toEqual([
      "2027-01-09",
    ]);
    expect(dates(listPage(heading("January 2027"), card("")))).toEqual([null]);
  });
});

describe("rhp-events: the event key", () => {
  const keyed = (links: string) => rhpEventsAdapter.parsePage(listPage(heading("January 2027"), card("Sat, Jan 09", links))).events[0].feedId;

  test("is the detail slug from an absolute or site-relative link, else an Etix performance id, else none", () => {
    expect(keyed(`<a id="eventTitle" href="https://examplehall.test/event/band-four/example-hall/">x</a>`)).toBe("band-four");
    expect(keyed(`<a id="eventTitle" href="/event/band-four/example-hall/">x</a>`)).toBe("band-four");
    // A title link with no detail page does not hide the thumbnail's.
    expect(keyed(`<a class="url" href="/event/band-four/"><img /></a><a id="eventTitle" class="url" href="javascript:void(0)">x</a>`)).toBe("band-four");
    const cta = (href: string) => `<a id="eventTitle" href="javascript:void(0)">x</a><span class="rhp-event-cta on-sale"><a href="${href}">T</a></span>`;
    expect(keyed(cta("https://www.etix.com/ticket/p/123/x"))).toBe("etix:123");
    // A package link spans nights, so it keys no single event.
    expect(keyed(cta("https://www.etix.com/ticket/k/456/two-night-combo"))).toBeUndefined();
    expect(keyed(`<span class="rhp-event-cta free"><a href="javascript:void(0)">Free</a></span>`)).toBeUndefined();
  });
});

describe("rhp-events: pages it refuses or reads as empty", () => {
  test("a grid layout page is refused: its days state no year", () => {
    const grid = `<html><body><div class="rhp-desktop-grid"><div class="eventWrapper rhp-event__single-event--grid"><div id="eventDate">Tue, Dec 22</div></div></div></body></html>`;
    expect(() => rhpEventsAdapter.parsePage(grid)).toThrow(/grid layout/);
  });

  test("a page with no event list is refused: a block page, or only the plugin's sidebar widget", () => {
    expect(() => rhpEventsAdapter.parsePage("<html><body>Attention Required</body></html>")).toThrow(FeedError);
    const widgetOnly = `<html><head><style>.rhp-events-list-separator-month span{}</style></head><body><aside class="widget rhp-events-list-widget"><div id="eventDate">Mon, Jan 04</div></aside></body></html>`;
    expect(() => rhpEventsAdapter.parsePage(widgetOnly)).toThrow(/no Rockhouse event list/);
  });

  test("a list with no cards has no events", () => {
    expect(rhpEventsAdapter.parsePage(listPage())).toEqual({ events: [] });
  });
});

describe("rhp-events: pages", () => {
  test("follows rel=next once, keeps each event once, and stops at the page that repeats page 1", async () => {
    const fetcher = recorded({ [PAGE_1]: fixture("rhp-events-page1.html"), [PAGE_2]: fixture("rhp-events-page2.html") });
    const { events, pages } = await readFeed(rhpEventsAdapter, { url: PAGE_1 }, RUN, fetcher);
    // Page 2 repeats page 1 and links page 3, which is never fetched.
    expect(fetcher.calls).toEqual([PAGE_1, PAGE_2]);
    expect(pages).toBe(2);
    expect(events.map((e) => e.feedId)).toEqual(["the-holiday-dance-party", "band-one-new-years-eve", "band-four", "cancelled-act", "etix:55556666"]);
  });

  test("a list with no cards that still links a next page is read in one request", async () => {
    const empty = listPage().replace("<html>", `<html><head><link rel="next" href="${PAGE_2}" /></head>`);
    const fetcher = recorded({ [PAGE_1]: empty });
    const { events, pages } = await readFeed(rhpEventsAdapter, { url: PAGE_1 }, RUN, fetcher);
    expect({ events, pages, calls: fetcher.calls }).toEqual({ events: [], pages: 1, calls: [PAGE_1] });
  });
});

describe("readFeed: an adapter whose pages repeat events (repeatsPages)", () => {
  const event = (feedId?: string, title = "A"): FeedEvent => ({ date: "2027-01-09", acts: [{ name: title }], ...(feedId ? { feedId } : {}) });
  /** Serves the listed pages in order, each linking the next. */
  function paged(pageEvents: FeedEvent[][], repeatsPages = true): FeedAdapter {
    return {
      kind: "paged",
      ...(repeatsPages ? { repeatsPages: true as const } : {}),
      firstUrl: () => "https://x.test/p0",
      parsePage: (body) => {
        const n = Number(body);
        return n + 1 < pageEvents.length ? { events: pageEvents[n], nextUrl: `https://x.test/p${n + 1}` } : { events: pageEvents[n] };
      },
    };
  }
  const byPage = async (url: string) => ({ body: url.slice("https://x.test/p".length), url });
  const ids = (events: FeedEvent[]) => events.map((e) => e.feedId ?? e.acts[0].name);

  test("a page repeating any earlier event ends the walk and none of it is kept; repeats within one page are kept", async () => {
    const read = await readFeed(paged([[event("a"), event("a"), event(undefined, "B")], [event("c"), event(undefined, "B")], [event("d")]]), { url: "" }, RUN, byPage);
    expect(read.pages).toBe(2);
    expect(ids(read.events)).toEqual(["a", "a", "B"]);
  });

  test("a stale repeat page cannot bring back an event page 1 moved or dropped", async () => {
    const moved = { ...event("x"), date: "2027-01-16" };
    const read = await readFeed(paged([[moved, event("z")], [event("x"), event("y"), event("z")]]), { url: "" }, RUN, byPage);
    expect(read.pages).toBe(2);
    expect(read.events).toEqual([moved, event("z")]);
  });

  test("pages that share no event are all read", async () => {
    const read = await readFeed(paged([[event("a")], [event("b")], [event("c")]]), { url: "" }, RUN, byPage);
    expect(read.pages).toBe(3);
    expect(ids(read.events)).toEqual(["a", "b", "c"]);
  });

  test("a page that adds nothing new ends the walk, whether its events have ids or not, or it is empty", async () => {
    for (const repeat of [[event("a")], [event(undefined, "B")], []]) {
      const first = repeat.length > 0 ? repeat : [event("a")];
      const read = await readFeed(paged([first, repeat, [event("z")]]), { url: "" }, RUN, byPage);
      expect(read.pages).toBe(2);
      expect(ids(read.events)).toEqual(ids(first));
    }
  });

  test("an id an earlier page gave on another date is a different event and is kept", async () => {
    const read = await readFeed(paged([[event("a")], [{ ...event("a"), date: "2027-01-10" }]]), { url: "" }, RUN, byPage);
    expect(read.events.map((e) => e.date)).toEqual(["2027-01-09", "2027-01-10"]);
  });

  test("without the flag every page's events are kept, repeats included", async () => {
    const read = await readFeed(paged([[event("a")], [event("a")], [event("a")]], false), { url: "" }, RUN, byPage);
    expect(read.pages).toBe(3);
    expect(ids(read.events)).toEqual(["a", "a", "a"]);
  });
});
