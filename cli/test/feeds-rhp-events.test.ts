import { describe, test, expect } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { rhpEventsAdapter } from "../src/lib/feeds/rhpEvents";
import { adapterFor, readFeed, FeedError } from "../src/lib/feeds";
import type { FeedAdapter, FeedEvent, FeedFetcher } from "../src/lib/feeds/types";

/** Synthetic pages shaped like the plugin's list page; every name, link and id is invented. */
function fixture(name: string): string {
  return readFileSync(join(import.meta.dir, "fixtures", "feeds", name), "utf8");
}

const PAGE_1 = "https://examplehall.test/events/";
const PAGE_2 = "https://examplehall.test/events/page/2/";
const PAGE_3 = "https://examplehall.test/events/page/3/";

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

/** A list page of the given headings and cards, in document order. */
function listPage(...parts: string[]): string {
  return `<html><head><style>.rhp-events-list-separator-month span{}</style></head><body>${parts.join("\n")}</body></html>`;
}
const heading = (text: string) => `<span class='rhp-events-list-separator-month d-flex'><span>${text}</span></span>`;
const card = (date: string, title = "Some Band") =>
  `<div class = "eventWrapper rhp-event__single-event--list"><div id="eventDate">${date}</div><h2 class="rhp-event__title--list">${title}</h2></div>`;
const dates = (body: string) => rhpEventsAdapter.parsePage(body).events.map((e) => e.date);

describe("rhp-events: registration", () => {
  test("the adapter is registered for kind rhp-events and reads the recipe URL as written", () => {
    expect(adapterFor("rhp-events")).toBe(rhpEventsAdapter);
    expect(rhpEventsAdapter.firstUrl({ url: PAGE_1 }, "2026-12-20")).toBe(PAGE_1);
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
    // No heading above the card.
    expect(dates(listPage(card("Sat, Jan 09")))).toEqual(["Sat, Jan 09"]);
    // A heading for another month.
    expect(dates(listPage(heading("December 2026"), card("Sat, Jan 09")))).toEqual(["Sat, Jan 09"]);
    // A weekday that does not fall on the inferred day.
    expect(dates(listPage(heading("January 2028"), card("Sat, Jan 09")))).toEqual(["Sat, Jan 09"]);
    // No such day, and no readable shape.
    expect(dates(listPage(heading("February 2027"), card("Tue, Feb 30")))).toEqual(["Tue, Feb 30"]);
    expect(dates(listPage(heading("January 2027"), card("Jan 9 - Jan 10")))).toEqual(["Jan 9 - Jan 10"]);
  });

  test("a card above the page's first heading (a page starting mid-month) is dated from that heading", () => {
    expect(dates(listPage(card("Wed, Dec 30"), heading("January 2027"), card("Fri, Jan 01")))).toEqual(["2026-12-30", "2027-01-01"]);
    expect(dates(listPage(card("Sat, Jan 23"), heading("February 2027"), card("Fri, Feb 05")))).toEqual(["2027-01-23", "2027-02-05"]);
    // The weekday still has to fall on the inferred day.
    expect(dates(listPage(card("Thu, Dec 30"), heading("January 2027")))).toEqual(["Thu, Dec 30"]);
  });

  test("a stated year wins over the heading; no weekday is fine; no date is undated", () => {
    expect(dates(listPage(heading("December 2026"), card("Sat, Jan 09, 2027")))).toEqual(["2027-01-09"]);
    expect(dates(listPage(heading("September 2027"), card("Sept 3")))).toEqual(["2027-09-03"]);
    expect(dates(listPage(heading("January 2027"), card("")))).toEqual([null]);
  });
});

describe("rhp-events: the event key", () => {
  const keyed = (links: string) =>
    rhpEventsAdapter.parsePage(listPage(heading("January 2027"), `<div class="rhp-event__single-event--list"><div id="eventDate">Sat, Jan 09</div>${links}</div>`))
      .events[0].feedId;

  test("is the detail slug from an absolute or site-relative link, else the Etix id, else none", () => {
    expect(keyed(`<a id="eventTitle" href="https://examplehall.test/event/band-four/example-hall/">x</a>`)).toBe("band-four");
    expect(keyed(`<a id="eventTitle" href="/event/band-four/example-hall/">x</a>`)).toBe("band-four");
    expect(
      keyed(`<a id="eventTitle" href="javascript:void(0)">x</a><span class="rhp-event-cta on-sale"><a href="https://www.etix.com/ticket/p/123/x">T</a></span>`),
    ).toBe("etix:123");
    expect(keyed(`<span class="rhp-event-cta free"><a href="javascript:void(0)">Free</a></span>`)).toBeUndefined();
  });
});

describe("rhp-events: pages it refuses or reads as empty", () => {
  test("a grid layout page is refused: its days state no year", () => {
    const grid = `<html><body><div class="eventWrapper rhp-event__single-event--grid"><div id="eventDate">Tue, Dec 22</div></div></body></html>`;
    expect(() => rhpEventsAdapter.parsePage(grid)).toThrow(/grid layout/);
  });

  test("a page with no plugin markup (a block page, say) is refused", () => {
    expect(() => rhpEventsAdapter.parsePage("<html><body>Attention Required</body></html>")).toThrow(FeedError);
    expect(() => rhpEventsAdapter.parsePage("<html><body>Attention Required</body></html>")).toThrow(/no Rockhouse events markup/);
  });

  test("a plugin page with no cards has no events", () => {
    expect(rhpEventsAdapter.parsePage(listPage())).toEqual({ events: [] });
  });
});

describe("rhp-events: pages", () => {
  test("follows rel=next, keeps an event repeated on a later page once, and stops at a page of only repeats", async () => {
    const fetcher = recorded({
      [PAGE_1]: fixture("rhp-events-page1.html"),
      [PAGE_2]: fixture("rhp-events-page2.html"),
      [PAGE_3]: fixture("rhp-events-page3.html"),
    });
    const { events, pages } = await readFeed(rhpEventsAdapter, { url: PAGE_1 }, "2026-12-20", fetcher);
    // Page 3 repeats only band-four and links page 4, which is never fetched.
    expect(fetcher.calls).toEqual([PAGE_1, PAGE_2, PAGE_3]);
    expect(pages).toBe(3);
    expect(events.map((e) => e.feedId)).toEqual([
      "the-holiday-dance-party",
      "band-one-new-years-eve",
      "band-four",
      "cancelled-act",
      "etix:55556666",
      "band-seven",
    ]);
  });
});

describe("readFeed: events repeated across pages", () => {
  const event = (feedId?: string): FeedEvent => ({ date: "2027-01-09", acts: [{ name: "A" }], ...(feedId ? { feedId } : {}) });
  /** Serves the listed pages in order, each linking the next. */
  function paged(pageEvents: FeedEvent[][]): FeedAdapter {
    return {
      kind: "paged",
      firstUrl: () => "https://x.test/p0",
      parsePage: (body) => {
        const n = Number(body);
        return n + 1 < pageEvents.length ? { events: pageEvents[n], nextUrl: `https://x.test/p${n + 1}` } : { events: pageEvents[n] };
      },
    };
  }
  const byPage = async (url: string) => ({ body: url.slice("https://x.test/p".length), url });

  test("an id an earlier page gave is left out; repeats within one page and events with no id are kept", async () => {
    const adapter = paged([[event("a"), event("a"), event()], [event("a"), event("b"), event()]]);
    const { events, pages } = await readFeed(adapter, { url: "" }, "2026-12-20", byPage);
    expect(pages).toBe(2);
    expect(events.map((e) => e.feedId ?? "-")).toEqual(["a", "a", "-", "b", "-"]);
  });

  test("events with no id do not keep a page of repeated ids going, and are not taken from it", async () => {
    const adapter = paged([[event("a"), event()], [event("a"), event()], [event("c")]]);
    const { events, pages } = await readFeed(adapter, { url: "" }, "2026-12-20", byPage);
    expect(pages).toBe(2);
    expect(events.map((e) => e.feedId ?? "-")).toEqual(["a", "-"]);
  });

  test("an id an earlier page gave on another date is a different event and is kept", async () => {
    const adapter = paged([[event("a")], [{ ...event("a"), date: "2027-01-10" }]]);
    const { events } = await readFeed(adapter, { url: "" }, "2026-12-20", byPage);
    expect(events.map((e) => e.date)).toEqual(["2027-01-09", "2027-01-10"]);
  });

  test("a page of only repeated ids ends the feed; an empty page does not", async () => {
    const repeats = paged([[event("a")], [event("a")], [event("c")]]);
    const read = await readFeed(repeats, { url: "" }, "2026-12-20", byPage);
    expect(read.pages).toBe(2);
    expect(read.events.map((e) => e.feedId)).toEqual(["a"]);

    const gap = paged([[event("a")], [], [event("c")]]);
    const throughGap = await readFeed(gap, { url: "" }, "2026-12-20", byPage);
    expect(throughGap.pages).toBe(3);
    expect(throughGap.events.map((e) => e.feedId)).toEqual(["a", "c"]);
  });
});
