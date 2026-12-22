import { describe, test, expect } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { carbonhouseEventsAdapter } from "../src/lib/feeds/carbonhouseEvents";
import { adapterFor, readFeed, FeedError, MAX_FEED_PAGES } from "../src/lib/feeds";
import { screenEvents } from "../src/lib/feeds/screen";
import type { FeedFetcher, FeedPageContext, FeedRun } from "../src/lib/feeds/types";

/** Recorded Carbonhouse responses (2026-12-22), trimmed to a few cards each. */
function fixture(name: string): string {
  return readFileSync(join(import.meta.dir, "fixtures", "feeds", name), "utf8");
}

const RUN_DATE = "2026-12-22";
const BOUND_DAY = "2028-06-22";
const ZONE = "America/Los_Angeles";

const NEUMOS_AJAX =
  "https://www.neumos.com/events/events_ajax/0?category=0&venue=0&team=0&exclude=&per_page=12&came_from_page=event-list-page";
const PABST_AJAX =
  "https://www.pabsttheatergroup.com/events/events_ajax/0?category=0&venue=1&team=0&exclude=&per_page=100&came_from_page=event-list-page";
const SINCLAIR_AJAX = "https://www.sinclaircambridge.com/events/events_ajax/0?category=0&venue=0&team=0&exclude=&per_page=20";
const TROUBADOUR = "https://www.troubadour.com/events";
const SHOWBOX_ALL = "https://www.showboxpresents.com/events/all";
const TROUBADOUR_AJAX = (offset: number) =>
  `https://www.troubadour.com/events/events_ajax/${offset}?category=0&venue=0&team=0&exclude=&per_page=12&came_from_page=event-list-page`;

function run(today = RUN_DATE, boundDay = BOUND_DAY): FeedRun {
  return { window: { today, boundDay }, zone: ZONE };
}

function context(url: string, today = RUN_DATE, boundDay = BOUND_DAY): FeedPageContext {
  return { ...run(today, boundDay), url, recipe: { url } };
}

const parse = (body: string, url: string, today = RUN_DATE, boundDay = BOUND_DAY) =>
  carbonhouseEventsAdapter.parsePage(body, context(url, today, boundDay));

/** One newer-theme card with the given date block and extra markup. */
function card(slug: string, date: string, extra = ""): string {
  return `<div class="eventItem entry clearfix"><div class="info"><h3 class="title"><a href="/events/detail/${slug}">${slug}</a></h3>${date}${extra}</div></div>`;
}

const labelled = (label: string) => `<div class="date" aria-label="${label}"><span class="m-date__month">x</span></div>`;
const printed = (text: string) => `<div class="date">${text}</div>`;

/** An events_ajax body: the cards' markup as a JSON string. */
const ajax = (...cards: string[]) => JSON.stringify(cards.join("\n"));

/** An events_ajax body of `count` cards, one a day from January 1 2027, slugs from `first`. */
const ajaxOf = (count: number, first = 0) =>
  ajax(...Array.from({ length: count }, (_, i) => card(`show-${first + i}`, labelled(`January ${1 + ((first + i) % 28)} 2027`))));

/** An events_ajax URL at an offset with a per_page. */
const ajaxAt = (offset: number, perPage: number) => `https://x.test/events/events_ajax/${offset}?venue=0&per_page=${perPage}`;

/** The day one date block reads as. */
function readDateBlock(dateBlock: string, today = RUN_DATE, boundDay = BOUND_DAY): string | null {
  return parse(ajax(card("x", dateBlock)), NEUMOS_AJAX, today, boundDay).events[0].date;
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

describe("carbonhouse-events: registration and first request", () => {
  test("registers under its kind and repeats events by key", () => {
    expect(adapterFor("carbonhouse-events")).toBe(carbonhouseEventsAdapter);
    expect(carbonhouseEventsAdapter.repeatsEvents).toBe(true);
  });

  test("{offset} in the events_ajax segment starts at 0; any other URL is asked as written", () => {
    expect(carbonhouseEventsAdapter.firstUrl({ url: "https://www.neumos.com/events/events_ajax/{offset}?per_page=12" }, RUN_DATE)).toBe(
      "https://www.neumos.com/events/events_ajax/0?per_page=12",
    );
    expect(carbonhouseEventsAdapter.firstUrl({ url: PABST_AJAX }, RUN_DATE)).toBe(PABST_AJAX);
    expect(carbonhouseEventsAdapter.firstUrl({ url: SHOWBOX_ALL }, RUN_DATE)).toBe(SHOWBOX_ALL);
  });

  test("{offset} anywhere else, or twice, is refused", () => {
    expect(() => carbonhouseEventsAdapter.firstUrl({ url: "https://x.test/events?offset={offset}" }, RUN_DATE)).toThrow(
      /only once, as the events_ajax path segment/,
    );
    expect(() =>
      carbonhouseEventsAdapter.firstUrl({ url: "https://x.test/events/events_ajax/{offset}?o={offset}" }, RUN_DATE),
    ).toThrow(FeedError);
  });
});

describe("carbonhouse-events: events_ajax answers", () => {
  test("Neumos: aria-label dates, doors, age, ticket link and detail slug; a support line read only when marked", () => {
    const page = parse(fixture("carbonhouse-events-neumos-ajax-0.json"), NEUMOS_AJAX);
    expect(page.events).toEqual([
      {
        date: "2026-12-31",
        acts: [{ name: "The Official Neumos & Barboza NYE Party!" }],
        doorsAt: "9:00 PM",
        ticketUrl: "https://www.axs.com/events/1735830/the-official-neumos-barboza-nye-party-tickets?skin=neumos",
        ageRequirement: "21 & Over",
        feedId: "the-official-neumos-barboza-nye-party-tickets-1735830",
      },
      {
        date: "2027-01-07",
        acts: [{ name: "R E P O S A D O" }, { name: "Wasabi Samba + The Pazific" }],
        doorsAt: "7:00 PM",
        ticketUrl: "https://www.axs.com/events/1708186/r-e-p-o-s-a-d-o-tickets?skin=neumos",
        ageRequirement: "21 & Over",
        feedId: "r-e-p-o-s-a-d-o-tickets-1708186",
      },
      {
        date: "2027-01-09",
        acts: [{ name: "The Body Dance Night" }],
        doorsAt: "10:00 PM",
        ticketUrl: "https://www.axs.com/events/1749273/the-body-dance-night-tickets?skin=neumos",
        ageRequirement: "21 & Over",
        feedId: "the-body-dance-night-tickets-1749273",
      },
    ]);
  });

  test("a page of per_page cards or more asks for this offset plus per_page; a shorter page is the end of the list", () => {
    expect(parse(ajaxOf(12), NEUMOS_AJAX).nextUrl).toBe(NEUMOS_AJAX.replace("/events_ajax/0?", "/events_ajax/12?"));
    expect(parse(ajaxOf(3), ajaxAt(24, 2)).nextUrl).toBe(ajaxAt(26, 2));
    expect(parse(fixture("carbonhouse-events-neumos-ajax-0.json"), NEUMOS_AJAX).nextUrl).toBeUndefined();
    expect(parse(ajaxOf(11), NEUMOS_AJAX).nextUrl).toBeUndefined();
  });

  test("an offset that is not a multiple of per_page fails: such an offset can be answered with the first page again", () => {
    expect(() => parse(ajaxOf(12), ajaxAt(7, 12))).toThrow(/offset 7 is not a multiple of per_page 12/);
    expect(parse(ajaxOf(12), ajaxAt(24, 12)).nextUrl).toBe(ajaxAt(36, 12));
  });

  test("an events_ajax URL with no usable per_page fails: the step is unknown", () => {
    for (const url of ["https://x.test/events/events_ajax/0?venue=1", "https://x.test/events/events_ajax/0?per_page=0", "https://x.test/events/events_ajax/0?per_page=all"]) {
      expect(() => parse('""', url)).toThrow(/has no per_page/);
    }
  });

  test("a promotion segment after the offset is kept", () => {
    const url = "https://x.test/events/events_ajax/0/featured?per_page=2";
    expect(parse(ajax(card("a", labelled("January 7 2027")), card("b", labelled("January 8 2027"))), url).nextUrl).toBe(
      "https://x.test/events/events_ajax/2/featured?per_page=2",
    );
  });

  test("Pabst: a range gives its first day, rooms, a special guest, and an unmarked tagline is not an act", () => {
    const page = parse(fixture("carbonhouse-events-pabst-ajax-0.json"), PABST_AJAX);
    expect(page.events.map((e) => [e.date, e.acts, e.title, e.room, e.feedId])).toEqual([
      ["2026-12-22", [{ name: "A Christmas Carol" }], undefined, "The Pabst Theater", "christmas-carol-2026"],
      [
        "2027-01-22",
        [{ name: "Colin Hay" }, { name: "Chris Trapper", setType: "special_guest" }],
        undefined,
        "The Pabst Theater",
        "colin-hay-2027",
      ],
      [
        "2027-01-23",
        [{ name: "All Things Equal" }],
        "All Things Equal – The Life & Trials of Ruth Bader Ginsburg",
        "The Pabst Theater",
        "all-things-equal-2027",
      ],
      ["2027-05-16", [{ name: "Yo La Tengo" }], "An Evening with Yo La Tengo", "The Pabst Theater", "yo-la-tengo-2027"],
    ]);
    expect(page.events[0].ticketUrl).toBe("https://www.milwaukeerep.com/events/a-christmas-carol-2026");
  });

  test("Sinclair (older theme): weekday dates with a year, a supporting line with no marker, a Cancelled button", () => {
    const page = parse(fixture("carbonhouse-events-sinclair-ajax-0.json"), SINCLAIR_AJAX);
    expect(page.events).toEqual([
      {
        date: "2026-12-31",
        acts: [{ name: "The Glitter Boys NYE" }, { name: "LAZARUS" }],
        doorsAt: "9:00 PM",
        ticketUrl: "https://www.axs.com/events/1696411/the-glitter-boys-nye-tickets?skin=sinclair",
        ageRequirement: "21 & Over",
        feedId: "1696411",
      },
      {
        date: "2027-01-08",
        acts: [{ name: "Jill McCracken Album Release Show" }, { name: "Zola Simone, Ashy Finn" }],
        doorsAt: "7:00 PM",
        ticketUrl: "https://www.axs.com/events/1542177/jill-mccracken-album-release-show-tickets?skin=sinclair",
        ageRequirement: "All Ages",
        feedId: "1542177",
      },
      {
        date: "2027-01-16",
        acts: [{ name: "Neighbor" }],
        doorsAt: "7:00 PM",
        ticketUrl: "https://www.axs.com/events/1669136/neighbor-tickets?skin=sinclair",
        ageRequirement: "All Ages",
        feedExcluded: "cancelled",
        feedId: "1669136",
      },
    ]);
    expect(page.nextUrl).toBeUndefined();
  });

  test("the empty string past the end, or blank markup, ends the walk", () => {
    expect(parse('""', NEUMOS_AJAX)).toEqual({ events: [] });
    expect(parse(JSON.stringify("\n\t "), NEUMOS_AJAX)).toEqual({ events: [] });
  });

  test("an answer that is not a JSON string of cards is not this shape", () => {
    expect(() => parse("<html><body>Blocked</body></html>", NEUMOS_AJAX)).toThrow(/events_ajax answer is not JSON/);
    expect(() => parse('{"html":""}', NEUMOS_AJAX)).toThrow(/not a JSON string of card markup/);
    expect(() => parse(JSON.stringify("<p>Referrer header is missing</p>"), NEUMOS_AJAX)).toThrow(/holds no event card/);
  });

  test("data-canceled on a ticket link marks the event off", () => {
    const off = card("a", labelled("January 7 2027"), '<a class="tickets" href="https://t.test/1" data-canceled="true">Buy</a>');
    const on = card("b", labelled("January 7 2027"), '<a class="tickets" href="https://t.test/2" data-canceled="false">Buy</a>');
    const late = card("c", labelled("January 7 2027"), '<a class="tickets" href="https://t.test/3">Postponed</a>');
    expect(parse(ajax(off, on, late), NEUMOS_AJAX).events.map((e) => e.feedExcluded)).toEqual(["cancelled", undefined, "postponed"]);
  });

  test("a deep stack of nested field elements is read", () => {
    const deep = (n: number, open: string, close: string) => open.repeat(n) + "x".repeat(200_000) + close.repeat(n);
    const stacked = card(
      "a",
      `<div class="date" aria-label="January 7 2027">${deep(2000, '<span class="date">', "</span>")}</div>`,
      `<a class="tickets" href="https://t.test/1">${deep(2000, '<span class="time">', "</span>")}</a>`,
    );
    const page = parse(ajax(stacked), NEUMOS_AJAX);
    expect(page.events[0].date).toBe("2027-01-07");
    expect(page.events[0].ticketUrl).toBe("https://t.test/1");
  });

  test("a same-field element inside another before any text is read in its place; a sibling the parser never closed keeps its own text", () => {
    const nestedDate = card("a", '<div class="date"><span class="date">Fri, Jan 1, 2027</span> <span class="time">Doors 7 PM</span></div>');
    const unclosedAge = card("b", labelled("January 7 2027"), '<p class="age">All Ages<p class="age">21+</p>');
    const unclosedTicket = card(
      "c",
      labelled("January 7 2027"),
      '<a class="tickets" href="https://t.test/1">Buy<a class="tickets" href="https://t.test/2">Cancelled</a>',
    );
    const cancelledFirst = card(
      "d",
      labelled("January 7 2027"),
      '<a class="tickets" href="https://t.test/1">Cancelled<a class="tickets" href="https://t.test/2">Buy</a>',
    );
    const unclosedTimes = card("e", labelled("January 7 2027"), '<p class="time">Doors 7:00 PM<p class="time">Show 8:00 PM</p>');
    const emptyInner = card("f", '<div class="date"><span class="date"></span>Fri, Jan 1, 2027</div>');
    const [date, age, ticket, cancelled, times, outer] = parse(
      ajax(nestedDate, unclosedAge, unclosedTicket, cancelledFirst, unclosedTimes, emptyInner),
      NEUMOS_AJAX,
    ).events;
    expect([date.date, date.doorsAt]).toEqual(["2027-01-01", "7:00 PM"]);
    expect(age.ageRequirement).toBe("All Ages");
    expect([ticket.ticketUrl, ticket.feedExcluded]).toEqual(["https://t.test/1", "cancelled"]);
    expect(cancelled.feedExcluded).toBe("cancelled");
    expect(times.doorsAt).toBe("7:00 PM");
    expect(outer.date).toBe("2027-01-01");
  });

  test("one capture per field: the first element to hold text is read, an empty one inside it or after it skipped", () => {
    const outerFirst = card("a", labelled("January 7 2027"), '<p class="age">All Ages<span class="age">21+</span> show</p>');
    const emptyInnerLast = card("b", '<div class="date">Jan 7 2027<span class="date"></span></div>');
    const emptyThenText = card("c", '<div class="date"><span class="date"></span>Jan 7 2027<span class="date">x</span></div>');
    const timeThenEmpty = card("d", labelled("January 7 2027"), '<div class="time">Doors 7:00 PM<span class="time"></span></div>');
    const [first, last, between, time] = parse(ajax(outerFirst, emptyInnerLast, emptyThenText, timeThenEmpty), NEUMOS_AJAX).events;
    expect(first.ageRequirement).toBe("All Ages");
    expect(last.date).toBe("2027-01-07");
    expect(between.date).toBe("2027-01-07");
    expect(time.doorsAt).toBe("7:00 PM");
  });

  test("field rules the header states: <br> is a space, unread tags, first non-empty element and label, .location before .venue, first detail link", () => {
    const raw = (inner: string) => `<div class="eventItem entry">${inner}</div>`;
    const [br, unread, picks] = parse(
      ajax(
        raw('<h3 class="title"><a href="/events/detail/br">Band<br>Other</a></h3><div class="date" aria-label="January 7 2027"></div>'),
        card(
          "unread",
          labelled("January 7 2027"),
          '<p class="age"><script>s</script><style>t</style><noscript>n</noscript>All Ages</p>',
        ),
        card(
          "picks",
          '<div class="date" aria-label=" ">Jan 7 2027</div>',
          '<p class="age"> </p><p class="age">21+</p><span class="venue">@ Hall</span><div class="location">Room</div><a href="/events/detail/other">More</a>',
        ),
      ),
      NEUMOS_AJAX,
    ).events;
    expect(br.acts).toEqual([{ name: "Band Other" }]);
    expect(unread.ageRequirement).toBe("All Ages");
    expect([picks.date, picks.ageRequirement, picks.room, picks.feedId]).toEqual(["2027-01-07", "21+", "Room", "picks"]);
    const labels = card("labels", '<div class="date" aria-label="January 7 2027"></div><div class="date" aria-label="January 9 2027"></div>');
    expect(parse(ajax(labels), NEUMOS_AJAX).events[0].date).toBe("2027-01-07");
  });

  test("only the card's first h4 is read: the recorded support classes always, any other only when it opens as a support line", () => {
    const h4 = (slug: string, markup: string) => card(slug, labelled("January 7 2027"), markup);
    const events = parse(
      ajax(
        h4("animated", '<h4 class="animated">Searows, Post Animal</h4>'),
        h4("bare", "<h4>The Farewell Tour</h4>"),
        h4("bare-with", "<h4>with Other Band</h4>"),
        h4("supported", '<h4 class="tagline">Supported by Kyle Dion</h4>'),
        h4("empty-first", '<h4 class="supporting"></h4><div class="promo"><h4 class="supporting">Sold Out</h4></div>'),
      ),
      NEUMOS_AJAX,
    ).events;
    expect(events.map((e) => e.acts.slice(1).map((a) => a.name))).toEqual([["Searows, Post Animal"], [], ["Other Band"], ["Kyle Dion"], []]);
  });

  test("a card that opens inside another fails the page", () => {
    const nested = `<div class="eventItem entry"><h3>A</h3>${card("b", labelled("January 7 2027"))}</div>`;
    expect(() => parse(ajax(nested), NEUMOS_AJAX)).toThrow(/opens inside another card/);
  });
});

describe("carbonhouse-events: full pages", () => {
  test("Troubadour: cards in a template are not read; weekday dates with no year; the More Events button gives the next request", () => {
    const page = parse(fixture("carbonhouse-events-troubadour.html"), TROUBADOUR);
    expect(page.events).toEqual([
      { date: "2026-12-22", acts: [{ name: "CLOSED FOR THE HOLIDAYS" }], feedId: "closed-for-the-holidays-2" },
      {
        date: "2027-01-08",
        acts: [{ name: "Leroy from the North" }],
        ticketUrl: "https://www.axs.com/events/1666258/leroy-from-the-north-tickets?skin=troubadour",
        feedId: "leroy-from-the-north-1666258",
      },
      {
        date: "2027-01-09",
        acts: [{ name: "Emo Kids" }],
        title: "Emo Kids: The Nation's Top Emo Party Band",
        ticketUrl: "https://www.axs.com/events/1633926/emo-kids-tickets?skin=troubadour",
        feedId: "emo-kids-1633926",
      },
    ]);
    expect(page.nextUrl).toBe(TROUBADOUR_AJAX(12));
  });

  test("Showbox /events/all (older theme): show times, rooms from the venue line, every h4 a support line, and no button means one page", () => {
    const page = parse(fixture("carbonhouse-events-showbox-all.html"), SHOWBOX_ALL);
    expect(page.nextUrl).toBeUndefined();
    expect(page.events.map((e) => [e.date, e.acts.map((a) => a.name), e.musicAt, e.room, e.feedId])).toEqual([
      ["2027-01-01", ["High On Fire", "ZEKE"], "8:00 PM", "The Showbox", "1612168"],
      ["2027-01-02", ["Jkyl & Hyde", "Klo and Nghtrunr"], "9:00 PM", "The Showbox", "1601658"],
      ["2027-01-05", ["Ninajirachi", "iKeda"], "8:00 PM", "Crystal Ballroom", "1616996"],
      ["2027-01-06", ["Ninajirachi", "iKeda"], "8:00 PM", "Showbox SoDo", "1619476"],
      ["2027-02-15", ["La Roux", "Kyle Dion"], "7:00 PM", "The Showbox", "1600934"],
      ["2027-07-15", ["Lizzy McAlpine", "Searows, Post Animal"], "7:00 PM", "Theater of the Clouds", "1627082"],
    ]);
  });

  test("a shared page needs room_name: several rooms fail the room check, one listed room keeps its events", () => {
    const events = parse(fixture("carbonhouse-events-showbox-all.html"), SHOWBOX_ALL).events;
    const window = { today: RUN_DATE, boundDay: BOUND_DAY };
    expect(screenEvents(events, undefined, ZONE, window).checks[0]).toMatchObject({ name: "room", passed: false });
    const kept = screenEvents(events, ["The Showbox"], ZONE, window);
    expect(kept.upcoming.map((e) => e.feedId)).toEqual(["1612168", "1601658", "1600934"]);
    expect(kept.dropped.other_room).toBe(3);
  });

  test("the button's filters and promotion go into the request, with the site script's defaults", () => {
    const button =
      '<button id="loadMoreEvents" data-offset="6" data-increment="6" data-venue="8" data-promotion="feat ured" data-exclude="3"></button>';
    const page = parse(`<div class="eventList event_list">${card("a", labelled("January 7 2027"))}</div>${button}`, "https://x.test/venues/one");
    expect(page.nextUrl).toBe(
      "https://x.test/events/events_ajax/6/feat%20ured?category=0&venue=8&team=0&exclude=3&per_page=6&came_from_page=event-list-page",
    );
    const two =
      '<button id="loadMoreEvents" data-offset="4" data-increment="4" data-camefrom="venue-page"></button><button id="loadMoreEvents" data-offset="9" data-increment="9"></button>';
    expect(parse(`<div class="eventList event_list">${card("a", labelled("January 7 2027"))}</div>${two}`, "https://x.test/venues/one").nextUrl).toBe(
      "https://x.test/events/events_ajax/4?category=0&venue=0&team=0&exclude=&per_page=4&came_from_page=venue-page",
    );
  });

  test("a button with no data-increment, or no numeric offset, fails rather than guess the step", () => {
    const list = `<div id="eventsList" class="event_list">${card("a", labelled("January 7 2027"))}</div>`;
    expect(() => parse(`${list}<button id="loadMoreEvents" disabled="true" data-offset="40"></button>`, SHOWBOX_ALL)).toThrow(
      /no data-increment/,
    );
    expect(() => parse(`${list}<button id="loadMoreEvents" data-increment="12"></button>`, SHOWBOX_ALL)).toThrow(/no numeric data-offset/);
  });

  test("an empty list is a page with no events; a page with no list and no card is not this shape", () => {
    expect(parse('<div class="eventList__wrapper list" id="list"></div>', TROUBADOUR)).toEqual({ events: [] });
    expect(() => parse("<html><body><h1>Access denied</h1></body></html>", TROUBADOUR)).toThrow(/no Carbonhouse event list/);
  });
});

describe("carbonhouse-events: dates", () => {
  test("aria-labels, ranges and printed dates with a year", () => {
    expect(readDateBlock(labelled("January  2 2027"))).toBe("2027-01-02");
    expect(readDateBlock(labelled("December 22 to December 24 2026"))).toBe("2026-12-22");
    expect(readDateBlock(labelled("December 30 to January 2 2027"))).toBe("2026-12-30");
    expect(readDateBlock(printed('<span class="m-date__month">Dec.</span><span class="m-date__day"> 22</span> - <span class="m-date__day"> 24</span><span class="m-date__year"> / 2026</span>'))).toBe(
      "2026-12-22",
    );
    expect(readDateBlock(printed("Jan. 15 \u2013 Jan. 16, 2027"))).toBe("2027-01-15");
    expect(readDateBlock(printed("Fri, Jan 15 - Sat, Jan 16, 2027"))).toBe("2027-01-15");
    expect(readDateBlock(printed("Dec. 21 , 2026 / 6:30 PM"))).toBe("2026-12-21");
    expect(readDateBlock(printed("Jan. 17 | 2027"))).toBe("2027-01-17");
    expect(readDateBlock(printed("Fri, Jan 1, 2027"))).toBe("2027-01-01");
    expect(readDateBlock(printed('<span class="m-date__month">Jan</span><span class="m-date__day">7</span><span class="m-date__year">2027</span>'))).toBe(
      "2027-01-07",
    );
    expect(readDateBlock(printed("Fri, Jan 1<sup>st</sup>, 2027"))).toBe("2027-01-01");
    expect(readDateBlock(printed("<span>Dec</span>. 22, 2026"))).toBe("2026-12-22");
    expect(readDateBlock(printed("<span>Jan</span> <b>Late</b>"))).toBe("Jan Late");
    expect(readDateBlock(printed("Jan<span>7</span>2027"))).toBe("2027-01-07");
  });

  test("no year: a weekday picks the one year it fits, a stale card from last year included", () => {
    expect(readDateBlock(printed("Tue. Dec 22"))).toBe("2026-12-22");
    expect(readDateBlock(printed("Fri. Jan 08"))).toBe("2027-01-08");
    expect(readDateBlock(printed("Thu. Dec 31"), "2027-01-02")).toBe("2026-12-31");
    expect(readDateBlock(printed("Mon. Dec 21"))).toBe("2026-12-21");
    expect(readDateBlock(printed("Sat. Jan 15"))).toBe("2028-01-15");
    expect(readDateBlock(printed("Sat. Jan 15"), "2026-06-01", "2027-12-01")).toBe("2028-01-15");
  });

  test("a range with no year is settled on its last night, so a run still on is this year's", () => {
    expect(readDateBlock(printed("Dec. 20 - 24"))).toBe("2026-12-20");
    expect(readDateBlock(printed("Dec. 30 - Jan. 2"))).toBe("2026-12-30");
    expect(readDateBlock(printed("Dec. 18 - 21"))).toBe("2027-12-18");
    expect(readDateBlock(printed("Sun. Dec 20 - Thu. Dec 24"))).toBe("2026-12-20");
    expect(readDateBlock(printed("Thu. Dec 31 - Sat. Jan 2"), "2027-01-01")).toBe("2026-12-31");
    expect(readDateBlock(printed("Thu. Dec 31 - Sat. Jan 2"), "2027-01-03")).toBe("2026-12-31");
    expect(readDateBlock(printed("Mon. Dec 20 - Thu. Dec 24"))).toBe("Mon. Dec 20 - Thu. Dec 24");
  });

  test("no year and no weekday: this year, or next year once the day has passed", () => {
    expect(readDateBlock(printed("Dec 23"))).toBe("2026-12-23");
    expect(readDateBlock(printed("Dec 21"))).toBe("2027-12-21");
    expect(readDateBlock(printed("Jan 5"))).toBe("2027-01-05");
  });

  test("a day that cannot be read is passed on as printed; none, or TBA, is undated", () => {
    expect(readDateBlock(printed("Wed, Jan 1, 2027"))).toBe("Wed, Jan 1, 2027");
    expect(readDateBlock(printed("Thu. Dec 22"))).toBe("Thu. Dec 22");
    expect(readDateBlock(printed("Feb 30, 2027"))).toBe("Feb 30, 2027");
    expect(readDateBlock(printed("Spring 2027"))).toBe("Spring 2027");
    expect(readDateBlock(printed("Dec 22 - Late show"))).toBe("Dec 22 - Late show");
    expect(readDateBlock(printed("TBA"))).toBeNull();
    expect(readDateBlock("")).toBeNull();
  });
});

describe("carbonhouse-events: walking the pages", () => {
  test("a full page goes on to events_ajax by offset until an empty answer, keeping the first of a repeated event", async () => {
    const fetcher = recorded({
      [TROUBADOUR]: fixture("carbonhouse-events-troubadour.html"),
      [TROUBADOUR_AJAX(12)]: ajax(card("emo-kids-1633926", printed("Sat. Jan 09")), ...JSON.parse(ajaxOf(11)).split("\n")),
      [TROUBADOUR_AJAX(24)]: '""',
    });
    const { events, pages } = await readFeed(carbonhouseEventsAdapter, { url: TROUBADOUR }, run(), fetcher);
    expect(fetcher.calls).toEqual([TROUBADOUR, TROUBADOUR_AJAX(12), TROUBADOUR_AJAX(24)]);
    expect(pages).toBe(3);
    expect(events.map((e) => e.feedId)).toEqual([
      "closed-for-the-holidays-2",
      "leroy-from-the-north-1666258",
      "emo-kids-1633926",
      ...Array.from({ length: 11 }, (_, i) => `show-${i}`),
    ]);
  });

  test("an {offset} recipe walks events_ajax from 0 and stops at a short page", async () => {
    const recipeUrl = NEUMOS_AJAX.replace("/events_ajax/0?", "/events_ajax/{offset}?");
    const at = (n: number) => NEUMOS_AJAX.replace("/events_ajax/0?", `/events_ajax/${n}?`);
    const fetcher = recorded({
      [at(0)]: ajaxOf(12),
      [at(12)]: fixture("carbonhouse-events-neumos-ajax-0.json"),
    });
    const { events, pages } = await readFeed(carbonhouseEventsAdapter, { url: recipeUrl }, run(), fetcher);
    expect(fetcher.calls).toEqual([at(0), at(12)]);
    expect(pages).toBe(2);
    expect(events).toHaveLength(15);
  });

  test("the walk stops once a card on the page reaches the date bound, an undated last card included", () => {
    const at = (...dates: string[]) => parse(ajax(...dates.map((d, i) => card(`s${i}`, labelled(d)))), ajaxAt(0, dates.length));
    expect(at("May 1 2028", "June 22 2028").nextUrl).toBeUndefined();
    expect(at("June 22 2028", "TBA").nextUrl).toBeUndefined();
    expect(at("May 1 2028", "June 21 2028").nextUrl).toBe(ajaxAt(2, 2));
    const weekdayOnly = parse(ajax(card("w", printed("Sat. Jun 24"))), ajaxAt(0, 1));
    expect([weekdayOnly.events[0].date, weekdayOnly.nextUrl]).toEqual(["2028-06-24", undefined]);
    const full = `<div class="eventList event_list">${card("a", labelled("June 22 2028"))}</div><button id="loadMoreEvents" data-offset="1" data-increment="1"></button>`;
    expect(parse(full, TROUBADOUR).nextUrl).toBeUndefined();
  });

  test("a feed whose pages never empty fails at the page cap", async () => {
    let n = 0;
    const endless: FeedFetcher = async (url) => ({ body: ajax(card(`show-${n++}`, labelled("January 7 2027"))), url });
    await expect(readFeed(carbonhouseEventsAdapter, { url: ajaxAt(0, 1) }, run(), endless)).rejects.toThrow(
      `the feed runs past ${MAX_FEED_PAGES} pages`,
    );
    expect(n).toBe(MAX_FEED_PAGES);
  });
});
