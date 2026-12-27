import { describe, test, expect } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { ticketwebListAdapter, TICKETWEB_DATE_FORMATS } from "../src/lib/feeds/ticketwebList";
import { adapterFor, parseRecipe, readFeed, FeedError } from "../src/lib/feeds";
import { screenEvents } from "../src/lib/feeds/screen";
import type { ContextFeedAdapter, FeedAdapter, FeedFetcher, FeedPageContext, FeedRun, Recipe } from "../src/lib/feeds/types";

/** Synthetic pages shaped like the TicketWeb Event Discovery list. */
function fixture(name: string): string {
  return readFileSync(join(import.meta.dir, "fixtures", "feeds", name), "utf8");
}

const RUN_DATE = "2026-12-21";
const PUB_URL = "https://pub.example/";
const PUB_PAGE_2 = "https://pub.example/page/2/";

const ZONE = "America/New_York";
const BOUND_DAY = "2028-06-21";

/** The run as the runner states it on the pinned run date. */
function run(today = RUN_DATE): FeedRun {
  return { window: { today, boundDay: BOUND_DAY }, zone: ZONE };
}

function context(dateFormat: string, runDate = RUN_DATE): FeedPageContext {
  return { ...run(runDate), url: PUB_URL, recipe: { url: PUB_URL, dateFormat } };
}

/** One card in the plugin's list markup, with the given date text. */
function card(date: string, name = "Some Band", extra = ""): string {
  return `<div class="tw-section"><div class="tw-name"><a href="/tm-event/some-band/">${name}</a></div>
    <span class="tw-event-date-complete"><span class="tw-event-date">${date}</span></span>${extra}</div>`;
}

function page(...cards: string[]): string {
  return `<div class="tw-plugin-upcoming-event-list"><div class="container">${cards.join("")}</div></div>`;
}

/** The day each date text reads as, in one format. */
function days(dateFormat: string, texts: string[], runDate = RUN_DATE): (string | null)[] {
  return texts.map((t) => ticketwebListAdapter.parsePage(page(card(t)), context(dateFormat, runDate)).events[0].date);
}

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

describe("ticketweb-list: registration and recipe", () => {
  test("registers as its own kind; the recipes' ticketmaster-wordpress stays unscripted", () => {
    expect(adapterFor("ticketweb-list")).toBe(ticketwebListAdapter);
    expect(adapterFor("ticketmaster-wordpress")).toBeUndefined();
  });

  test("parseRecipe reads date_format, trimmed, and refuses one that is not a non-empty string", () => {
    expect(parseRecipe({ fetch: [{ url: PUB_URL }], date_format: " month-day " })).toEqual({ url: PUB_URL, dateFormat: "month-day" });
    expect(() => parseRecipe({ fetch: [{ url: PUB_URL }], date_format: "" })).toThrow(/date_format is not a non-empty string/);
    expect(() => parseRecipe({ fetch: [{ url: PUB_URL }], date_format: 3 })).toThrow(FeedError);
  });

  test("the first request needs a date_format this reader knows", () => {
    expect(ticketwebListAdapter.firstUrl({ url: PUB_URL, dateFormat: "numeric-month-day" }, RUN_DATE)).toBe(PUB_URL);
    expect(() => ticketwebListAdapter.firstUrl({ url: PUB_URL }, RUN_DATE)).toThrow(/has no date_format; name one of month-day-year/);
    expect(() => ticketwebListAdapter.firstUrl({ url: PUB_URL, dateFormat: "MM/DD" }, RUN_DATE)).toThrow(/"MM\/DD" is not one of/);
    expect(TICKETWEB_DATE_FORMATS).toEqual(["month-day-year", "month-comma-day-year", "month-day", "numeric-month-day"]);
  });
});

describe("ticketweb-list: date formats", () => {
  test("month-day-year: a month name, the day and the year, with or without a weekday", () => {
    expect(days("month-day-year", ["Dec 23, 2026", "Tue Dec 29, 2026", "January 13, 2027", "Sat, Jan 2, 2027 @"])).toEqual([
      "2026-12-23",
      "2026-12-29",
      "2027-01-13",
      "2027-01-02",
    ]);
  });

  test("month-comma-day-year: the comma after the month", () => {
    expect(days("month-comma-day-year", ["Mon Dec, 21 2026", "Sat Jan, 9 2027"])).toEqual(["2026-12-21", "2027-01-09"]);
  });

  test("month-day: no year, so a day before the run date's month and day is next year's", () => {
    expect(days("month-day", ["Thu, December 31", "Mon, Dec 21", "Sun, Dec 20", "Jan 15", "Sept 3", "Sun, Dec 27 @"])).toEqual([
      "2026-12-31",
      "2026-12-21",
      "2027-12-20",
      "2027-01-15",
      "2027-09-03",
      "2026-12-27",
    ]);
    expect(days("month-day", ["Mar 1", "Feb 28"], "2027-03-01")).toEqual(["2027-03-01", "2028-02-28"]);
  });

  test("numeric-month-day: month.day with no year rolls forward the same way", () => {
    expect(days("numeric-month-day", ["12.20", "12.21", "12.31", "1.5", "5.12"])).toEqual([
      "2027-12-20",
      "2026-12-21",
      "2026-12-31",
      "2027-01-05",
      "2027-05-12",
    ]);
  });

  test("a date in another format comes back as printed for the date check; no date is undated", () => {
    expect(days("numeric-month-day", ["Dec 20", ""])).toEqual(["Dec 20", null]);
    expect(days("month-day", ["12.20", "Dec 20, 2026", "Foo 3"])).toEqual(["12.20", "Dec 20, 2026", "Foo 3"]);
    expect(days("month-day-year", ["Mon Dec, 21 2026"])).toEqual(["Mon Dec, 21 2026"]);
    const screened = screenEvents(
      ticketwebListAdapter.parsePage(page(card("Dec 20")), context("numeric-month-day")).events,
      undefined,
      ZONE,
      run().window,
    );
    expect(screened.checks[1]).toMatchObject({ name: "dates", passed: false });
  });
});

describe("ticketweb-list: acts and labelled clocks", () => {
  const read = (name: string, extra = "") => ticketwebListAdapter.parsePage(page(card("Jan 15", name, extra)), context("month-day")).events[0];
  const attractions = (inner: string) => `<div class="tw-attractions">${inner}</div>`;

  test("each span in the attractions is one act, whatever is inside its name", () => {
    expect(read("Space Kid", attractions("with <span>Quickstep</span>, <span>Earth, Wind</span> and <span>Fruitfly</span>")).acts.map((a) => a.name)).toEqual([
      "Space Kid",
      "Quickstep",
      "Earth, Wind",
      "Fruitfly",
    ]);
  });

  test("words outside the spans keep the whole line readable as before", () => {
    expect(read("Band A", attractions("with <span>Band B</span> &amp; more: Band C")).acts.map((a) => a.name)).toEqual(["Band A", "Band B & more: Band C"]);
  });

  test("a name that repeats the listed acts is split on its commas; any other comma stays", () => {
    const spans = attractions("<span>Quickstep</span> <span>Fruitfly</span>");
    expect(read("Space Kid, Quickstep, Fruitfly", spans).acts.map((a) => a.name)).toEqual(["Space Kid", "Quickstep", "Fruitfly"]);
    expect(read("Tyler, The Creator", spans).acts.map((a) => a.name)).toEqual(["Tyler, The Creator", "Quickstep", "Fruitfly"]);
  });

  test("a joining word in its own span is no act, and a comma in the headliner's name stays", () => {
    expect(read("Band A", attractions("<span>with</span> <span>Quickstep</span><span>,</span> <span>!!!</span>")).acts.map((a) => a.name)).toEqual(["Band A", "Quickstep", "!!!"]);
    expect(read("Tyler, The Creator, Quickstep", attractions("<span>Quickstep</span>")).acts.map((a) => a.name)).toEqual(["Tyler, The Creator", "Quickstep"]);
  });

  test("an act may be called @", () => {
    expect(read("@").acts).toEqual([{ name: "@" }]);
  });

  test("a clock labelled Doors is a doors time, inside the field or before it", () => {
    const times = (html: string) => {
      const { doorsAt, musicAt } = read("Band A", html);
      return [doorsAt, musicAt];
    };
    expect(times(`<span class="tw-event-time">Show: 8:00 pm</span>`)).toEqual([undefined, "8:00 PM"]);
    expect(times(`<span class="tw-event-time">Doors: 7:00 pm</span>`)).toEqual(["7:00 PM", undefined]);
    for (const label of ["Doors:", "Doors Open:", "Doors open at", "Doors/Show:"]) {
      expect(times(`<span class="tw-event-time-complete">${label} <span class="tw-event-time">7:00 pm</span></span>`)).toEqual(["7:00 PM", undefined]);
    }
    expect(times(`<span class="tw-event-door-time">Doors: 7:00 pm</span><span class="tw-event-time-complete">Show: <span class="tw-event-time">8:00 pm</span></span>`)).toEqual([
      "7:00 PM",
      "8:00 PM",
    ]);
    expect(
      times(`<span class="tw-event-time-complete">Doors: <span class="tw-event-door-time">7:00 pm</span> Show: <span class="tw-event-time">8:00 pm</span></span>`),
    ).toEqual(["7:00 PM", "8:00 PM"]);
  });
});

describe("ticketweb-list: cards", () => {
  test("reads each field from its first occurrence when a theme renders the card twice", () => {
    const events = ticketwebListAdapter.parsePage(fixture("ticketweb-list-double.html"), context("month-day-year")).events;
    expect(events).toEqual([
      {
        date: "2026-12-23",
        acts: [{ name: "Harbor Lights Holiday Revue" }],
        doorsAt: "7:00 PM",
        musicAt: "8:00 PM",
        ticketUrl: "https://www.ticketweb.com/event/harbor-lights-holiday-the-hall-tickets/20000001?pl=hall&REFID=website",
        ageRequirement: "Ages 18 and Up",
        feedId: "ticketweb:20000001",
      },
      {
        date: "2027-01-15",
        acts: [{ name: "Marsh Hen Brass Band" }, { name: "Ninth Ward Strings", setType: "special_guest" }],
        musicAt: "9:30 PM",
        ticketUrl: "https://www.ticketweb.com/event/marsh-hen-brass-band-the-hall-tickets/20000002?pl=hall",
        feedId: "ticketweb:20000002",
      },
    ]);
  });

  test("reads the room, the opening acts, a price above $0 and the /tm-event/ slug as the key", () => {
    const parsed = ticketwebListAdapter.parsePage(fixture("ticketweb-list-page1.html"), context("month-comma-day-year"));
    expect(parsed.nextUrl).toBe(PUB_PAGE_2);
    expect(parsed.events.map((e) => [e.date, e.room, e.feedId, e.price])).toEqual([
      ["2026-12-20", "The Pub", "tm-event:paper-lanterns", 12],
      ["2026-12-21", "Little Room", "tm-event:morning-run-club-4", undefined],
      ["2026-12-22", "The Pub", "tm-event:the-glass-orchard", 15.5],
    ]);
    expect(parsed.events[2].title).toBeUndefined();
    expect(parsed.events[2]).toMatchObject({
      acts: [{ name: "The Glass Orchard & Friends" }, { name: "Velvet Static" }, { name: "Low Tide Choir" }],
      doorsAt: "8:00 PM",
      ageRequirement: "18 and up",
      ticketUrl: "https://www.ticketweb.com/event/the-glass-orchard-the-pub-tickets/10000003",
    });
    expect(parsed.events[0].musicAt).toBeUndefined();
  });

  test("a page with no Next link that still links a later page fails; a lone or last page does not", () => {
    const withPager = (pager: string) => page(card("Jan 15")) + pager;
    const read = (pager: string) => ticketwebListAdapter.parsePage(withPager(pager), context("month-day"));
    const refused = /links to a later page but has no Next link/;
    expect(() => read(`<div class="tw-paginate"><a href="?tw-page=2">2</a></div>`)).toThrow(refused);
    expect(() => read(`<div class="tm-paginate"><a href="?tw-page=2">2</a></div>`)).toThrow(refused);
    expect(() =>
      read(`<span class="page-numbers current">1</span><a class="page-numbers" href="/page/2/">2</a><a class="page-numbers" href="/page/3/">3</a>`),
    ).toThrow(refused);
    expect(read(`<div class="tw-paginate"><span class="tw-paginate-text">Page 1</span><span class="next">Next</span></div>`).events).toHaveLength(1);
    expect(read(`<a class="prev page-numbers" href="/page/2/">Prev</a><a class="page-numbers" href="/page/2/">2</a><span class="page-numbers current">3</span>`).nextUrl).toBeUndefined();
    expect(read(`<div class="tw-paginate"><a class="next page-numbers" href="/page/2/">Next</a><a href="?x">2</a></div>`).nextUrl).toBe("/page/2/");
    // A Previous label with a numeric entity is not a page number; a lone link to page 1 with no marker is an earlier page.
    expect(read(`<a class="prev page-numbers" href="/page/2/">&#8592; Previous</a><a class="page-numbers" href="/page/2/">2</a><span class="page-numbers current">3</span>`).events).toHaveLength(1);
    expect(read(`<a class="page-numbers" href="/">1</a>`).events).toHaveLength(1);
    // The list's own pager comes first: a later pager's current page does not replace it.
    expect(
      read(
        `<a class="page-numbers" href="/page/2/">2</a><span class="page-numbers current"><span class="screen-reader-text">Page</span> 3</span>` +
          `<nav><a class="page-numbers" href="/blog/page/2/">2</a><span class="page-numbers current">1</span></nav>`,
      ).nextUrl,
    ).toBeUndefined();
  });

  test("a page with no list is not this shape; an empty list is a page with no events; cards outside the list are read", () => {
    expect(() => ticketwebListAdapter.parsePage("<html><body>Attention Required</body></html>", context("month-day"))).toThrow(
      /no TicketWeb event list/,
    );
    expect(ticketwebListAdapter.parsePage(page(), context("month-day"))).toEqual({ events: [] });
    expect(ticketwebListAdapter.parsePage(card("Jan 15"), context("month-day")).events).toHaveLength(1);
  });

  test("an unreadable clock is left unset, and a card with no name keeps an empty bill", () => {
    const events = ticketwebListAdapter.parsePage(
      page(
        `<div class="tw-section"><span class="tw-event-date">Jan 15</span><span class="tw-event-time">TBA</span><span class="tw-event-door-time">8 PM</span></div>`,
        `<div class="tw-section"><span class="tw-event-date">Jan 16</span><span class="tw-event-time">19:30</span><span class="tw-event-door-time">13:00 pm</span></div>`,
      ),
      context("month-day"),
    ).events;
    expect(events).toEqual([
      { date: "2027-01-15", acts: [] },
      { date: "2027-01-16", acts: [], musicAt: "7:30 PM" },
    ]);
  });

  test("a void tag carrying a card or field class opens nothing", () => {
    const events = ticketwebListAdapter.parsePage(
      page(`<img class="tw-section">`, `<div class="tw-section"><img class="tw-name"><div class="tw-name">Real Name</div><span class="tw-event-date">Jan 15</span></div>`),
      context("month-day"),
    ).events;
    expect(events.map((e) => [e.date, e.acts])).toEqual([["2027-01-15", [{ name: "Real Name" }]]]);
  });

  test("a blank first copy of a field gives way to a later one", () => {
    const [event] = ticketwebListAdapter.parsePage(
      page(`<div class="tw-section">
        <div class="phone"><div class="tw-name"> </div><span class="tw-event-date"></span><span class="tw-venue-name"></span><span class="tw-event-time"> </span></div>
        <div class="desk"><div class="tw-name">Band A</div><span class="tw-event-date">Dec 23, 2026</span><span class="tw-venue-name">Main Room</span><span class="tw-event-time">8:00 pm</span></div>
      </div>`),
      context("month-day-year"),
    ).events;
    expect(event).toEqual({ date: "2026-12-23", acts: [{ name: "Band A" }], musicAt: "8:00 PM", room: "Main Room" });
  });

  test("a field's child elements separate words, and script or style text is not read", () => {
    const [event] = ticketwebListAdapter.parsePage(
      page(`<div class="tw-section">
        <div class="tw-name"><a href="/tm-event/a/">Band A</a><br>with Band B<script>var x = "<b>";</script></div>
        <div class="tw-attractions"><span>Band C</span><span>w/ Band D</span><style>.x{}</style></div>
        <span class="tw-event-date">Jan 15</span>
      </div>`),
      context("month-day"),
    ).events;
    expect(event.acts).toEqual([{ name: "Band A" }, { name: "Band B" }, { name: "Band C" }, { name: "Band D" }]);
    expect(event.title).toBe("Band A with Band B");
  });

  test("a field nested in another field closes, and later cards still read both", () => {
    const events = ticketwebListAdapter.parsePage(
      page(
        `<div class="tw-section"><div class="tw-name">Head 1</div><span class="tw-event-date">Jan 15</span>
          <div class="tw-attractions"><span class="tw-opening-act">Opener 1</span></div>
          <span class="tw-event-time">9:00 pm <span class="tw-event-door-time">8:00 pm</span></span></div>`,
        `<div class="tw-section"><div class="tw-name">Head 2</div><span class="tw-event-date">Jan 16</span>
          <div class="tw-opening-act">Opener 2</div><span class="tw-event-door-time">7:00 pm</span></div>`,
      ),
      context("month-day"),
    ).events;
    expect(events.map((e) => [e.acts.map((a) => a.name), e.doorsAt])).toEqual([
      [["Head 1", "Opener 1"], "8:00 PM"],
      [["Head 2", "Opener 2"], "7:00 PM"],
    ]);
  });

  test("a child element's edge adds no space before punctuation", () => {
    const [event] = ticketwebListAdapter.parsePage(
      page(`<div class="tw-section">
        <div class="tw-name"><a href="/tm-event/a/">Band A</a>: Album Release Show</div>
        <div class="tw-opening-act"><a>Band B</a>'s Trio</div>
        <span class="tw-event-date">Jan 15</span>
        <span class="tw-age-restriction">21<sup>+</sup></span>
        <span class="tw-price">$25<sup>.50</sup></span>
      </div>`),
      context("month-day"),
    ).events;
    expect(event).toMatchObject({
      title: "Band A: Album Release Show",
      acts: [{ name: "Band A" }, { name: "Band B's Trio" }],
      ageRequirement: "21+",
      price: 25.5,
    });
  });

  test("a bare \"@\" copy of the date gives way to a later one", () => {
    const [event] = ticketwebListAdapter.parsePage(
      page(`<div class="tw-section"><span class="tw-event-date">@</span><span class="tw-event-date">Jan 15 @</span></div>`),
      context("month-day"),
    ).events;
    expect(event.date).toBe("2027-01-15");
  });

  test("an edge after punctuation, or before a word, is still a space; entities count as their characters", () => {
    const [event] = ticketwebListAdapter.parsePage(
      page(`<div class="tw-section">
        <div class="tw-name"><a href="/tm-event/a/">Band A (Album Release)</a><br>with Band B</div>
        <div class="tw-opening-act">Band C,<br>Band D<br>Caf&#233;<br>Tacuba</div>
        <div class="tw-attractions">Simon &amp;<br>Garfunkel<span>Band E</span>F</div>
        <span class="tw-event-date">Jan 15</span>
      </div>`),
      context("month-day"),
    ).events;
    expect(event.acts.map((a) => a.name)).toEqual(["Band A (Album Release)", "Band B", "Band C, Band D Café Tacuba", "Simon & Garfunkel Band E F"]);
  });

  test("parentheses and entities beside an edge are judged as the characters they are", () => {
    const names = [
      `Band A<br>(Live)`,
      `Band A (<span>Live</span>)`,
      `<a>Band A</a>&#8217;s Night`,
      `Tickets &#163;<span>10</span>`,
    ].map(
      (name) =>
        ticketwebListAdapter.parsePage(page(`<div class="tw-section"><div class="tw-name">${name}</div><span class="tw-event-date">Jan 15</span></div>`), context("month-day"))
          .events[0].acts[0].name,
    );
    expect(names).toEqual(["Band A (Live)", "Band A (Live)", "Band A\u2019s Night", "Tickets \u00a310"]);
  });

  test("the first TicketWeb id on a card wins, and nothing inside a template is followed", () => {
    const parsed = ticketwebListAdapter.parsePage(
      page(`<div class="tw-section"><div class="tw-name">X</div><span class="tw-event-date">Jan 15</span>
        <a href="https://www.ticketweb.com/event/x/40000001">Buy</a><a href="https://www.ticketweb.com/event/x/40000002">Buy</a></div>`) +
        `<template><a class="next page-numbers" href="/page/2/">Next</a></template>`,
      context("month-day"),
    );
    expect([parsed.events[0].feedId, parsed.nextUrl]).toEqual(["ticketweb:40000001", undefined]);
  });

  test("the first copy of a card's links wins", () => {
    const [event] = ticketwebListAdapter.parsePage(
      page(`<div class="tw-section">
        <div class="tw-name"><a href="/tm-event/first/">X</a></div><div class="tw-info-price-buy-tix"><a href="https://tickets.example/1">Buy</a></div>
        <div class="tw-name"><a href="/tm-event/second/">X</a></div><div class="tw-info-price-buy-tix"><a href="https://tickets.example/2">Buy</a></div>
        <span class="tw-event-date">Jan 15</span></div>`),
      context("month-day"),
    ).events;
    expect([event.feedId, event.ticketUrl]).toEqual(["tm-event:first", "https://tickets.example/1"]);
  });

  test("a card that opens inside another card fails the page", () => {
    expect(() =>
      ticketwebListAdapter.parsePage(page(`<div class="tw-section"><div>unclosed ${card("Jan 15")}</div>`), context("month-day")),
    ).toThrow(/a card opens inside another card/);
  });

  test("fields inside a template are not read", () => {
    const [event] = ticketwebListAdapter.parsePage(
      page(`<div class="tw-section"><template><div class="tw-name">Hidden</div></template><div class="tw-name">Real</div>
        <span class="tw-event-date">Jan 15</span></div>`),
      context("month-day"),
    ).events;
    expect(event.acts).toEqual([{ name: "Real" }]);
  });

  test("noscript and template text in a field is not read", () => {
    const [event] = ticketwebListAdapter.parsePage(
      page(`<div class="tw-section"><div class="tw-name">Band X<noscript><img src="x"></noscript><template>Hidden</template></div>
        <span class="tw-event-date">Jan 15</span></div>`),
      context("month-day"),
    ).events;
    expect(event.acts).toEqual([{ name: "Band X" }]);
  });

  test("TBA and the like are undated, not unreadable", () => {
    expect(days("month-day", ["TBA", "To Be Announced", "tbd"])).toEqual([null, null, null]);
  });

  test("a numbered /event/ link off ticketweb.com is no key; a month shorter than three letters is not a month", () => {
    const [event] = ticketwebListAdapter.parsePage(
      page(`<div class="tw-section"><div class="tw-name"><a href="https://hall.example/event/30000001">X</a></div>
        <span class="tw-event-date">Jan 15</span></div>`),
      context("month-day"),
    ).events;
    expect(event.feedId).toBeUndefined();
    expect(days("month-day", ["Ma 3", "Mar 3"])).toEqual(["Ma 3", "2027-03-03"]);
  });
});

describe("ticketweb-list: rooms, pages and repeats", () => {
  const recipe: Recipe = parseRecipe({ fetch: [{ url: PUB_URL }], date_format: "month-comma-day-year", room_name: "The Pub" });

  test("follows the Next link, keeps the first of an event repeated by id, and the room filter drops the second room", async () => {
    const fetchText = recorded({ [PUB_URL]: fixture("ticketweb-list-page1.html"), [PUB_PAGE_2]: fixture("ticketweb-list-page2.html") });
    const { events, pages } = await readFeed(ticketwebListAdapter, recipe, run(), fetchText);
    expect(fetchText.calls).toEqual([PUB_URL, PUB_PAGE_2]);
    expect(pages).toBe(2);
    expect(events.map((e) => e.feedId)).toEqual([
      "tm-event:paper-lanterns",
      "tm-event:morning-run-club-4",
      "tm-event:the-glass-orchard",
      "tm-event:northbound-signals",
      "tm-event:quiet-hours-trio",
    ]);
    // The repeat on page 2 carries no price; the first, from page 1, is kept.
    expect(events[2].price).toBe(15.5);

    const screened = screenEvents(events, recipe.roomNames, ZONE, run().window);
    expect(screened.upcoming.map((e) => e.feedId)).toEqual(["tm-event:the-glass-orchard", "tm-event:northbound-signals"]);
    expect(screened.dropped).toMatchObject({ other_room: 2, past: 1 });
    expect(screened.checks[0]).toMatchObject({ name: "room", passed: true, measured: '3 of 5 events are in room "The Pub"' });
  });

  test("with no room_name the second room fails the room check", async () => {
    const fetchText = recorded({ [PUB_URL]: fixture("ticketweb-list-page1.html"), [PUB_PAGE_2]: fixture("ticketweb-list-page2.html") });
    const { events } = await readFeed(ticketwebListAdapter, { url: PUB_URL, dateFormat: "month-comma-day-year" }, run(), fetchText);
    const screened = screenEvents(events, undefined, ZONE, run().window);
    expect(screened.checks[0]).toMatchObject({ name: "room", passed: false });
    expect(screened.checks[0].measured).toContain("the pub, little room");
  });

  test("one id on two dates is two events", async () => {
    const twoNights = page(card("Jan 15", "Night One"), card("Jan 16", "Night Two"));
    const read = await readFeed(ticketwebListAdapter, { url: PUB_URL, dateFormat: "month-day" }, run(), recorded({ [PUB_URL]: twoNights }));
    expect(read.events.map((e) => [e.feedId, e.date])).toEqual([
      ["tm-event:some-band", "2027-01-15"],
      ["tm-event:some-band", "2027-01-16"],
    ]);
  });

  test("one id twice on a page is kept once", async () => {
    const twice = page(card("Jan 15", "First"), card("Jan 15", "Again"));
    const read = await readFeed(ticketwebListAdapter, { url: PUB_URL, dateFormat: "month-day" }, run(), recorded({ [PUB_URL]: twice }));
    expect(read.events.map((e) => [e.feedId, e.acts[0].name])).toEqual([["tm-event:some-band", "First"]]);
  });

  test("events without an id are all kept, and an adapter that does not repeat events keeps every one", async () => {
    const noIds = page(
      `<div class="tw-section"><div class="tw-name">Twin Show</div><span class="tw-event-date">Jan 15</span></div>`,
      `<div class="tw-section"><div class="tw-name">Twin Show</div><span class="tw-event-date">Jan 15</span></div>`,
    );
    const read = await readFeed(ticketwebListAdapter, { url: PUB_URL, dateFormat: "month-day" }, run(), recorded({ [PUB_URL]: noIds }));
    expect(read.events).toHaveLength(2);

    const plain: FeedAdapter = {
      kind: "test-plain",
      firstUrl: () => PUB_URL,
      parsePage: () => ({ events: [{ date: RUN_DATE, acts: [], feedId: "1" }, { date: RUN_DATE, acts: [], feedId: "1" }] }),
    };
    expect((await readFeed(plain, { url: PUB_URL }, run(), recorded({ [PUB_URL]: "" }))).events).toHaveLength(2);
  });

  test("the recipe's date_format reaches every page", async () => {
    const seen: FeedPageContext[] = [];
    const spy: ContextFeedAdapter = {
      kind: "test-spy",
      firstUrl: () => PUB_URL,
      parsePage: (_body, ctx) => {
        seen.push(ctx);
        return { events: [] };
      },
    };
    await readFeed(spy, recipe, run(), recorded({ [PUB_URL]: "" }));
    expect(seen.map((ctx) => [ctx.recipe.dateFormat, ctx.window.today])).toEqual([["month-comma-day-year", RUN_DATE]]);
  });
});
