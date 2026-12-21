import { describe, test, expect } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { firstAvenueShowsAdapter } from "../src/lib/feeds/firstAvenueShows";
import { adapterFor, readFeed, scriptedKinds, FeedError, MAX_FEED_PAGES } from "../src/lib/feeds";
import { shareFeedFetches } from "../src/lib/feeds/fetchFeed";
import { screenEvents } from "../src/lib/feeds/screen";
import { showEventDateBound } from "../src/lib/dateBound";
import { dayInZone } from "../src/lib/showTimes";
import type { FeedFetcher, FeedPageContext, FeedRun } from "../src/lib/feeds/types";

const ZONE = "America/Chicago";
const SHOWS_URL = "https://first-avenue.com/shows/";
const DECEMBER_URL = `${SHOWS_URL}?start_date=20261201`;

function fixture(name: string): string {
  return readFileSync(join(import.meta.dir, "fixtures", "feeds", name), "utf8");
}

/** The run the runner builds for a venue in ZONE at `now`. */
function runAt(now: string): FeedRun {
  const at = new Date(now);
  return { window: { today: dayInZone(at.getTime(), ZONE), boundDay: dayInZone(showEventDateBound(at).getTime(), ZONE) }, zone: ZONE };
}

const RUN = runAt("2026-12-21T18:00:00Z");

function contextFor(url: string, run: FeedRun = RUN): FeedPageContext {
  return { ...run, url, recipe: { url: SHOWS_URL } };
}

// --- Synthetic month pages, built in the shape of the fixture ---

const MONTHS = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];

interface CardSpec {
  id: number;
  /** As the card prints it: "Dec". */
  month: string;
  day: number | string;
  room: string;
  headline: string;
  /** The h5 support line's markup. */
  support?: string;
}

/** One card, its date and venue label printed twice as the phone and desktop markup do. */
function cardHtml(card: CardSpec): string {
  const lines = `
    <div class="lines_content border_bottom">
      <div class="date d-flex align-items-center">
        <div class="month">
          ${card.month}	</div>
        <div class="day">${card.day}</div>
      </div>
      <div class="venue_label d-flex align-items-center">
        <div class="venue_name">
          ${card.room}	</div>
      </div>
    </div>`;
  return `
<div class="show_list_item" id="post-${card.id}">${lines}${lines}
  <div class="show_name content flex-fill">
    <h4 class=" lg "><a href="https://first-avenue.com/event/x-${card.id}/">${card.headline}</a></h4>${card.support === undefined ? "" : `
    <h5>${card.support}</h5>`}
  </div>
</div>`;
}

/** A month page: the stated month and count (the count defaults to the cards given), the cards, and the month links. */
function monthPage(stated: string, cards: CardSpec[], count = cards.length): string {
  const pagination = `
<div class="month_pagination">
  <a href="https://first-avenue.com/shows?post_type=event&#038;start_date=20000101" class="link">Next Month</a>
  <h4 class="sm"><em>Viewing</em> ${count} <em>shows in</em> ${stated}</h4>
</div>`;
  const list = cards.length === 0 ? "<p>Sorry, there are no shows to display</p>" : cards.map(cardHtml).join("");
  return `<html><body><div class="shows">${pagination}${list}${cards.length === 0 ? "" : pagination}</div></body></html>`;
}

/** "YYYYMMDD" -> "<Month> <YYYY>" and the card's month abbreviation. */
function monthOf(startDate: string): { stated: string; short: string; year: number; month: number } {
  const year = Number(startDate.slice(0, 4));
  const month = Number(startDate.slice(4, 6));
  const name = MONTHS[month - 1];
  return { stated: `${name} ${year}`, short: name.slice(0, 3), year, month };
}

/**
 * A calendar server: any start_date answers with that month's page, one show
 * on the 15th alternating between two rooms, and always a next-month link.
 */
function calendarServer(): FeedFetcher & { calls: string[] } {
  const calls: string[] = [];
  const fn = (async (url: string) => {
    calls.push(url);
    const m = monthOf(new URL(url).searchParams.get("start_date") ?? "");
    const room = m.month % 2 === 0 ? "Turf Club" : "Fine Line";
    const body = monthPage(m.stated, [{ id: m.year * 100 + m.month, month: m.short, day: 15, room, headline: `Act ${m.year}-${m.month}` }]);
    return { body, url };
  }) as FeedFetcher & { calls: string[] };
  fn.calls = calls;
  return fn;
}

describe("first-avenue-shows: registration and first request", () => {
  test("the kind is scripted", () => {
    expect(adapterFor("first-avenue-shows")).toBe(firstAvenueShowsAdapter);
    expect(scriptedKinds()).toContain("first-avenue-shows");
  });

  test("the first request asks for the run date's month from its first day, whatever start_date the recipe wrote", () => {
    expect(firstAvenueShowsAdapter.firstUrl({ url: "https://first-avenue.com/shows/?start_date=<YYYYMM01>" }, "2026-12-21")).toBe(DECEMBER_URL);
    expect(firstAvenueShowsAdapter.firstUrl({ url: SHOWS_URL }, "2027-01-01")).toBe(`${SHOWS_URL}?start_date=20270101`);
  });

  test("a recipe URL that is not a URL is the source's failure", () => {
    expect(() => firstAvenueShowsAdapter.firstUrl({ url: "not a url" }, "2026-12-21")).toThrow(FeedError);
  });
});

describe("first-avenue-shows: one month page", () => {
  const page = firstAvenueShowsAdapter.parsePage(fixture("first-avenue-shows-2026-12.html"), contextFor(DECEMBER_URL));

  test("each card is one event although it prints its venue label twice; labels outside the cards are not events", () => {
    expect(page.events.map((e) => e.feedId)).toEqual(["900101", "900102", "900103", "900104", "900105", "900106"]);
    expect(page.events).toHaveLength(6);
    expect(page.events.map((e) => e.room)).toEqual([
      "Turf Club",
      "7th St Entry",
      "The Fitzgerald Theater",
      "Turf Club",
      "The Depot Tavern",
      "Amsterdam Bar & Hall",
    ]);
  });

  test("reads every field the card prints", () => {
    expect(page.events).toEqual([
      {
        date: "2026-12-04",
        acts: [{ name: "The Paper Lanterns" }, { name: "Glass Orchard" }, { name: "Low Tide Choir" }, { name: "Marrow & Pine" }],
        room: "Turf Club",
        ticketUrl: "https://www.axs.com/events/100001/the-paper-lanterns-tickets?skin=turfclub&src=list",
        feedId: "900101",
      },
      {
        date: "2026-12-05",
        title: "Quiet Harbor, Bell Tower, and North Loop",
        acts: [{ name: "Quiet Harbor" }, { name: "Bell Tower" }, { name: "North Loop" }, { name: "Static Pines" }],
        room: "7th St Entry",
        feedId: "900102",
      },
      {
        date: "2026-12-05",
        title: "Harbor Lights Revue \u23e4 A Winter Evening",
        acts: [{ name: "Harbor Lights Revue" }],
        room: "The Fitzgerald Theater",
        feedExcluded: "cancelled",
        feedId: "900103",
      },
      {
        date: "2026-12-11",
        acts: [{ name: "Copper Wires" }, { name: "Tin Roof Echo (Tribute)" }],
        room: "Turf Club",
        feedExcluded: "postponed",
        feedId: "900104",
      },
      { date: "2026-12-19", acts: [{ name: "Example Merch Pop Up" }], room: "The Depot Tavern", feedId: "900105" },
      { date: "2026-12-31", acts: [{ name: "New Year\u2019s Eve Brunch" }], room: "Amsterdam Bar & Hall", feedId: "900106" },
    ]);
  });

  test("the next month is asked for while it starts before the run's bound", () => {
    expect(page.nextUrl).toBe(`${SHOWS_URL}?start_date=20270101`);
  });

  test("a card printing another month is left to that month's own page (the fixture's Jan 1 card, post-900107)", () => {
    expect(page.events.some((e) => e.feedId === "900107")).toBe(false);
    const january = monthPage("January 2027", [
      { id: 1, month: "Dec", day: 31, room: "Turf Club", headline: "Last Year" },
      { id: 2, month: "Jan", day: 2, room: "Turf Club", headline: "This Month" },
    ]);
    const events = firstAvenueShowsAdapter.parsePage(january, contextFor(`${SHOWS_URL}?start_date=20270101`)).events;
    expect(events.map((e) => [e.feedId, e.date])).toEqual([["2", "2027-01-02"]]);
  });

  test("a line with no marked \"and\" is never split at a comma", () => {
    const body = monthPage("December 2026", [
      { id: 1, month: "Dec", day: 4, room: "Turf Club", headline: "Black Country, New Road", support: "<em>with</em> Earth, Wind &amp; Fire" },
    ]);
    expect(firstAvenueShowsAdapter.parsePage(body, contextFor(DECEMBER_URL)).events[0].acts).toEqual([
      { name: "Black Country, New Road" },
      { name: "Earth, Wind & Fire" },
    ]);
  });

  test("a marked special guest label keeps its act as a special guest; another marked label credits a non-act", () => {
    const body = monthPage("December 2026", [
      { id: 1, month: "Dec", day: 4, room: "Turf Club", headline: "Lead", support: "<em>with special guest</em> Jane Example" },
      {
        id: 2,
        month: "Dec",
        day: 5,
        room: "Turf Club",
        headline: "Lead",
        support: "<em>with</em> Opener <em>and</em> <em>special guest</em> Guest Example <em>and</em> <em>visuals by</em> Example Lights",
      },
    ]);
    const [first, second] = firstAvenueShowsAdapter.parsePage(body, contextFor(DECEMBER_URL)).events;
    expect(first.acts).toEqual([{ name: "Lead" }, { name: "Jane Example", setType: "special_guest" }]);
    expect(second.acts).toEqual([{ name: "Lead" }, { name: "Opener" }, { name: "Guest Example", setType: "special_guest" }]);
  });

  test("a date that does not read as a day comes through as printed, so the runner's date check fails it; no date block is undated", () => {
    const body = monthPage("December 2026", [{ id: 1, month: "Smarch", day: 4, room: "Turf Club", headline: "A" }]);
    expect(firstAvenueShowsAdapter.parsePage(body, contextFor(DECEMBER_URL)).events[0].date).toBe("Smarch 4");
    const undated = body.replace(/<div class="month">[\s\S]*?<div class="day">4<\/div>/g, "");
    expect(firstAvenueShowsAdapter.parsePage(undated, contextFor(DECEMBER_URL)).events[0].date).toBeNull();
  });

  test("an empty month is no events, and the walk goes on", () => {
    const empty = firstAvenueShowsAdapter.parsePage(monthPage("May 2028", []), contextFor(`${SHOWS_URL}?start_date=20280501`));
    expect(empty).toEqual({ events: [], nextUrl: `${SHOWS_URL}?start_date=20280601` });
  });
});

describe("first-avenue-shows: a page that is not the month asked for fails", () => {
  const one: CardSpec[] = [{ id: 1, month: "Dec", day: 4, room: "Turf Club", headline: "A" }];

  test("the page states another month (start_date ignored)", () => {
    expect(() => firstAvenueShowsAdapter.parsePage(monthPage("November 2026", []), contextFor(DECEMBER_URL))).toThrow(
      /shows november 2026, not the requested december 2026/,
    );
  });

  test("the page states no month", () => {
    expect(() => firstAvenueShowsAdapter.parsePage("<html><body>Not found</body></html>", contextFor(DECEMBER_URL))).toThrow(
      /no "Viewing N shows in <Month> <YYYY>" heading/,
    );
  });

  test("the page carries a different number of cards than it states", () => {
    expect(() => firstAvenueShowsAdapter.parsePage(monthPage("December 2026", one, 2), contextFor(DECEMBER_URL))).toThrow(
      /says it shows 2 shows but carries 1 show cards/,
    );
  });

  test("the show list has no closing month links, so the last card's end is unknown", () => {
    const body = monthPage("December 2026", one);
    const unclosed = body.slice(0, body.lastIndexOf('<div class="month_pagination">')) + '<aside><div class="status badge"><span>Cancelled</span></div></aside>';
    expect(() => firstAvenueShowsAdapter.parsePage(unclosed, contextFor(DECEMBER_URL))).toThrow(/no closing month links/);
  });

  test("the URL that answered names no month", () => {
    expect(() => firstAvenueShowsAdapter.parsePage(monthPage("December 2026", one), contextFor(SHOWS_URL))).toThrow(/no YYYYMMDD start_date/);
  });
});

describe("first-avenue-shows: the month walk", () => {
  test("walks from the run's month and stops at the run's date bound", async () => {
    expect(RUN.window).toEqual({ today: "2026-12-21", boundDay: "2028-06-21" });
    const server = calendarServer();
    const { events, pages } = await readFeed(firstAvenueShowsAdapter, { url: SHOWS_URL }, RUN, server);
    expect(pages).toBe(19);
    expect(server.calls[0]).toBe(DECEMBER_URL);
    expect(server.calls[1]).toBe(`${SHOWS_URL}?start_date=20270101`);
    expect(server.calls.at(-1)).toBe(`${SHOWS_URL}?start_date=20280601`);
    expect(events.slice(0, 2).map((e) => e.date)).toEqual(["2026-12-15", "2027-01-15"]);
    expect(events.at(-1)?.date).toBe("2028-06-15");
  });

  test("a near bound stops the walk at the bound's month", async () => {
    const run: FeedRun = { ...RUN, window: { ...RUN.window, boundDay: "2027-03-10" } };
    const server = calendarServer();
    const { pages } = await readFeed(firstAvenueShowsAdapter, { url: SHOWS_URL }, run, server);
    expect(pages).toBe(4);
    expect(server.calls.at(-1)).toBe(`${SHOWS_URL}?start_date=20270301`);
  });

  test("a bound on the first of a month does not ask for that month", async () => {
    const run: FeedRun = { ...RUN, window: { ...RUN.window, boundDay: "2027-03-01" } };
    const { pages } = await readFeed(firstAvenueShowsAdapter, { url: SHOWS_URL }, run, calendarServer());
    expect(pages).toBe(3);
  });

  test("the longest window (the bound overflowing a short month) fits under MAX_FEED_PAGES", async () => {
    const run = runAt("2026-08-31T18:00:00Z");
    expect(run.window).toEqual({ today: "2026-08-31", boundDay: "2028-03-02" });
    const { pages } = await readFeed(firstAvenueShowsAdapter, { url: SHOWS_URL }, run, calendarServer());
    expect(pages).toBe(20);
    expect(pages).toBeLessThanOrEqual(MAX_FEED_PAGES);
  });

  test("venues sharing the calendar fetch each month once, and each keeps only its own room", async () => {
    const server = calendarServer();
    const shared = shareFeedFetches(server);
    const turf = { url: SHOWS_URL, roomNames: ["Turf Club"] };
    const fineLine = { url: SHOWS_URL, roomNames: ["fine line"] };
    const a = await readFeed(firstAvenueShowsAdapter, turf, RUN, shared);
    const b = await readFeed(firstAvenueShowsAdapter, fineLine, RUN, shared);
    expect(server.calls).toHaveLength(19);
    expect(new Set(server.calls).size).toBe(19);

    const turfKept = screenEvents(a.events, turf.roomNames, ZONE, RUN.window);
    const fineKept = screenEvents(b.events, fineLine.roomNames, ZONE, RUN.window);
    expect(turfKept.upcoming.every((e) => e.room === "Turf Club")).toBe(true);
    expect(fineKept.upcoming.every((e) => e.room === "Fine Line")).toBe(true);
    // December's show (the 15th, a Turf Club month) is before the run date.
    expect(turfKept.dropped.past).toBe(1);
    expect(turfKept.upcoming.length + fineKept.upcoming.length).toBe(18);
    expect(turfKept.dropped.other_room).toBe(fineKept.upcoming.length);
  });
});
