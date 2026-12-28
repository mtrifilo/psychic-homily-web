import { describe, test, expect } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { squarespaceEventsAdapter } from "../src/lib/feeds/squarespaceEvents";
import { adapterFor, readFeed, FeedError } from "../src/lib/feeds";
import { screenEvents } from "../src/lib/feeds/screen";
import { compareEvents, eventEntries } from "../src/lib/feeds/eventList";
import type { FeedFetcher, FeedPageContext, FeedRun } from "../src/lib/feeds/types";

/** A synthetic events collection shaped like <page>?format=json. */
const BODY = readFileSync(join(import.meta.dir, "fixtures", "feeds", "squarespace-events-synthetic.json"), "utf8");
const URL_JSON = "https://www.hall.example/events?format=json";

function context(zone: string, today = "2026-12-21"): FeedPageContext {
  return { window: { today, boundDay: "2028-06-21" }, zone, url: URL_JSON, recipe: { url: URL_JSON } };
}

function parse(zone: string, body = BODY) {
  return squarespaceEventsAdapter.parsePage(body, context(zone)).events;
}

function withUpcoming(upcoming: unknown[]): string {
  return JSON.stringify({ ...JSON.parse(BODY), upcoming });
}

describe("squarespace-events: registration and first URL", () => {
  test("adapterFor finds it", () => {
    expect(adapterFor("squarespace-events")).toBe(squarespaceEventsAdapter);
  });

  test("format=json is set, kept once when present, and other parameters stay", () => {
    expect(squarespaceEventsAdapter.firstUrl({ url: "https://www.hall.example/events" }, "2026-12-21")).toBe(URL_JSON);
    expect(squarespaceEventsAdapter.firstUrl({ url: URL_JSON }, "2026-12-21")).toBe(URL_JSON);
    expect(squarespaceEventsAdapter.firstUrl({ url: "https://www.hall.example/events?view=list&format=html" }, "2026-12-21")).toBe(
      "https://www.hall.example/events?view=list&format=json",
    );
  });

  test("a recipe URL that is not a URL is the source's fault", () => {
    expect(() => squarespaceEventsAdapter.firstUrl({ url: "not a url" }, "2026-12-21")).toThrow(FeedError);
  });
});

describe("squarespace-events: startDate (epoch ms) to the venue-local day and clock", () => {
  test("02:30 UTC on Dec 22 is Dec 21 on the Pacific coast and on the East coast", () => {
    const [owls] = parse("America/Los_Angeles");
    expect(owls).toMatchObject({ date: "2026-12-21", musicAt: "6:30 PM" });
    const [owlsEast] = parse("America/New_York");
    expect(owlsEast).toMatchObject({ date: "2026-12-21", musicAt: "9:30 PM" });
  });

  test("05:30 UTC on Dec 22 falls on either side of midnight depending on the zone", () => {
    const west = parse("America/Los_Angeles")[1];
    const east = parse("America/New_York")[1];
    expect(west).toMatchObject({ date: "2026-12-21", musicAt: "9:30 PM" });
    expect(east).toMatchObject({ date: "2026-12-22", musicAt: "12:30 AM" });
  });

  test("a missing start has no day; a start that is not a number in the Date range reaches the date check as written", () => {
    const events = parse("America/Los_Angeles", withUpcoming([{ id: "x1", title: "A" }, { id: "x2", title: "B", startDate: "soon" }, { id: "x3", title: "C", startDate: 1e17 }]));
    expect(events[0].date).toBeNull();
    expect(events[0].musicAt).toBeUndefined();
    expect(events[1].date).toBe("soon");
    expect(events[2].date).toBe("100000000000000000");
    const screened = screenEvents(events, undefined, "America/Los_Angeles", context("America/Los_Angeles").window);
    expect(screened.dropped.undated).toBe(1);
    expect(screened.checks.find((c) => c.name === "dates")?.measured).toContain("2 of 2 dates");
    expect(screened.checks.find((c) => c.name === "dates")?.passed).toBe(false);
  });
});

describe("squarespace-events: only upcoming[] is read", () => {
  test("past[] events never appear, and the past list's next-page link is not followed", async () => {
    const page = squarespaceEventsAdapter.parsePage(BODY, context("America/Los_Angeles"));
    expect(page.nextUrl).toBeUndefined();
    expect(page.events.map((e) => e.feedId)).toEqual([
      "aaaaaaaaaaaaaaaaaaaaaaa1",
      "aaaaaaaaaaaaaaaaaaaaaaa2",
      "aaaaaaaaaaaaaaaaaaaaaaa3",
      "aaaaaaaaaaaaaaaaaaaaaaa4",
    ]);

    const calls: string[] = [];
    const fetcher: FeedFetcher = async (url) => {
      calls.push(url);
      if (url !== URL_JSON) throw new Error(`unrecorded URL ${url}`);
      return { body: BODY, url };
    };
    const run: FeedRun = { window: { today: "2026-12-21", boundDay: "2028-06-21" }, zone: "America/Los_Angeles" };
    const { events, pages } = await readFeed(squarespaceEventsAdapter, { url: "https://www.hall.example/events" }, run, fetcher);
    expect(pages).toBe(1);
    expect(calls).toEqual([URL_JSON]);
    expect(events.some((e) => e.feedId === "bbbbbbbbbbbbbbbbbbbbbbb1")).toBe(false);
  });

  test("an upcoming event already past on the venue's day is dropped as past by the runner's screen", () => {
    const events = parse("America/New_York");
    // On Dec 22 in New York, the 9:30 PM Dec 21 show is past; the 12:30 AM Dec 22 one is today.
    const screened = screenEvents(events, undefined, "America/New_York", { today: "2026-12-22", boundDay: "2028-06-22" });
    expect(screened.dropped.past).toBe(1);
    expect(screened.upcoming.map((e) => e.feedId)).not.toContain("aaaaaaaaaaaaaaaaaaaaaaa1");
  });

  test("a body that is not an events collection fails as the source's fault", () => {
    const ctx = context("America/Los_Angeles");
    expect(() => squarespaceEventsAdapter.parsePage("<html></html>", ctx)).toThrow(FeedError);
    expect(() => squarespaceEventsAdapter.parsePage(JSON.stringify({ items: [] }), ctx)).toThrow(/no upcoming array/);
    expect(() => squarespaceEventsAdapter.parsePage(JSON.stringify({ upcoming: [1] }), ctx)).toThrow(/event 1 is not an object/);
  });

  test("an empty upcoming list is a page with no events", () => {
    expect(parse("America/Los_Angeles", withUpcoming([]))).toEqual([]);
  });
});

describe("squarespace-events: rooms, titles and acts", () => {
  test("location.addressTitle is the room; an empty or missing one names no room", () => {
    const rooms = parse("America/Los_Angeles").map((e) => e.room);
    expect(rooms).toEqual(["The Back Room", "The Main Room", undefined, undefined]);
  });

  test("room_name keeps the named room through the runner's screen", () => {
    const events = parse("America/Los_Angeles");
    const screened = screenEvents(events, ["the main room"], "America/Los_Angeles", context("America/Los_Angeles").window);
    expect(screened.upcoming.map((e) => e.feedId)).toEqual(["aaaaaaaaaaaaaaaaaaaaaaa2"]);
    expect(screened.dropped.other_room).toBe(3);
  });

  test("the title is HTML-decoded and read by the shared bill rule", () => {
    const [owls, rivets, , fair] = parse("America/Los_Angeles");
    expect(owls.acts).toEqual([{ name: "The Night Owls" }, { name: "The Larks" }]);
    expect(owls.title).toBe("The Night Owls w/ The Larks");
    expect(rivets.acts).toEqual([{ name: "Rivets & Rust" }]);
    expect(rivets.title).toBeUndefined();
    expect(fair.acts).toEqual([{ name: "Winter Fair" }]);
    expect(fair.title).toBe("Winter Fair: Local Makers Night");
  });

  test("a title that is only a date names no act; its excerpt, as plain text, is its title; the event is still counted", () => {
    const events = parse("America/Los_Angeles");
    const dated = events[2];
    expect(dated).toEqual({
      date: "2026-12-26",
      musicAt: "8:00 PM",
      acts: [],
      title: "Band One, Band Two, Band Three",
      feedId: "aaaaaaaaaaaaaaaaaaaaaaa3",
    });
    const screened = screenEvents(events, undefined, "America/Los_Angeles", context("America/Los_Angeles").window);
    expect(screened.upcoming.map((e) => e.feedId)).toContain("aaaaaaaaaaaaaaaaaaaaaaa3");
  });

  test("under a date-only title, the excerpt lines above a clock line are the acts", () => {
    const acts = (excerpt: string) =>
      parse("America/Los_Angeles", withUpcoming([{ ...JSON.parse(BODY).upcoming[2], excerpt }]))[0].acts.map((act) => act.name);
    const bill = "<p><em>Noise Etc presents</em></p><p>The Bead Eels</p><p>Ellie Shannon <em>(NYC)</em></p><p>1 more TBA</p>";
    expect(acts(`${bill}<p>8:00 pm</p><p>$10</p>`)).toEqual(["The Bead Eels", "Ellie Shannon"]);
    expect(acts("<p>The Bead Eels</p><p>$NOT</p><p>2AM Club</p><p>Doors Tribute</p><p>$10 all ages</p><p>ADV $15 / DOS $18</p><p>8 PM / All Ages</p><p>8pm start</p><p>Doors @ 7:30</p><p>Doors 7:30 pm</p><p>8:00 pm</p>")).toEqual(["The Bead Eels", "$NOT", "2AM Club", "Doors Tribute"]);
    const kept = [
      "9 PM - Ellie Shannon", "8pm \u2013 Show Me Owls", "9:00 pm | Larks", "9 PM -- Ellie Shannon", "7 PM - Doors / 8 PM - Ellie Shannon",
      "8 PM / Show / Ellie Shannon", "8 PM Show - Ellie Shannon", "Ellie Shannon - 9 PM", "Ellie Shannon 9pm", "8 PM - Ellie Shannon - 9 PM", "$10 Ellie",
    ];
    expect(acts(`${kept.map((line) => `<p>${line}</p>`).join("")}<p>8:00 pm</p>`)).toEqual(kept);
    const notes = ["7 PM - Doors", "8 PM / 21+", "8pm - 11pm", "Doors", "Doors: 7", "Doors open at 7:30", "Doors 7 / Show 8", "7PM doors, 8PM show", "8 p.m. sharp", "$10 adv, $12 at the door"];
    expect(acts(`<p>The Bead Eels</p>${notes.map((line) => `<p>${line}</p>`).join("")}<p>8:00 pm</p>`)).toEqual(["The Bead Eels"]);
    expect(acts(`${bill}<p>$10</p>`)).toEqual([]);
    expect(acts(`<p>${"A long sentence about the night. ".repeat(4)}</p><p>8:00 pm</p>`)).toEqual([]);
  });

  test("a lineup edit in a date-only excerpt reads as changed against the stored event list", () => {
    const today = "2026-12-21";
    const window = { today, boundDay: "2028-06-21" };
    const read = (excerpt: string) => {
      const doc = JSON.parse(BODY);
      doc.upcoming[2].excerpt = excerpt;
      return screenEvents(parse("America/Los_Angeles", JSON.stringify(doc)), undefined, "America/Los_Angeles", window).upcoming;
    };
    const stored = eventEntries(read("<p>Band One, Band Two, Band Three</p>"));
    const changes = compareEvents(eventEntries(read("<p>Band One, Band Four</p>")), stored, today);
    expect(changes.changed.count).toBe(1);
    expect(changes.changed.sample).toEqual([{ date: "2026-12-26", title: "Band One, Band Four" }]);
    expect(changes.new.count + changes.gone.count).toBe(0);
    expect(compareEvents(eventEntries(read("<p>Band One, Band Two, Band Three</p>")), stored, today).changed.count).toBe(0);
  });

  test("a date-only excerpt loses its tags and entities, is capped at 200 characters, and an empty one gives no title", () => {
    const date = "Saturday, December 26, 2026";
    const events = parse(
      "America/Los_Angeles",
      withUpcoming([
        { id: "e1", title: date, startDate: 1798344000000, excerpt: "<p>Rivets &amp; Rust</p><p>The&nbsp;Larks</p>" },
        { id: "e2", title: date, startDate: 1798344000000, excerpt: `<p>${"Band ".repeat(60)}</p>` },
        { id: "e3", title: date, startDate: 1798344000000, excerpt: `<p>${"x".repeat(250)}</p>` },
        { id: "e4", title: date, startDate: 1798344000000, excerpt: "<p> </p>" },
        { id: "e5", title: date, startDate: 1798344000000 },
      ]),
    );
    expect(events[0].title).toBe("Rivets & Rust The Larks");
    // The 200th character is a space, which the cut trims.
    expect(events[1].title).toBe("Band ".repeat(40).trimEnd());
    expect(events[2].title).toBe("x".repeat(200));
    expect(events[3].title).toBeUndefined();
    expect(events[4].title).toBeUndefined();
    expect(events.every((e) => e.acts.length === 0)).toBe(true);
  });

  test("date-only titles in other spellings are recognised; a title with anything more is not", () => {
    // The first spelling is The Smell's, as its live feed titles every night.
    const onlyDates = [
      "Saturday, December 26, 2026",
      "Saturday - December 26, 2026",
      "Saturday: December 26",
      "Saturday \u2014 December 26, 2026",
      "Sat,Dec 26",
      "Sat, Dec 26",
      "Sat. Dec. 26th, 2026",
      "Weds, Dec 30",
      "December 26",
      "December 26, 2026.",
      "Thurs Jan 7",
      "Saturday 26 December 2026",
      "12/26",
      "12/26/2026",
      "12-26-2026",
      "SATURDAY 12.26",
      "2026-12-26",
    ];
    const notOnlyDates = ["December 26 with The Larks", "Friday Night Live", "Sat Dec 26 8pm", "June", "The Mays", "Band 1999", "13.5", "50/50", "24/7", "Dec 99", "June 44"];
    const events = parse(
      "America/Los_Angeles",
      withUpcoming([...onlyDates, ...notOnlyDates].map((title, i) => ({ id: `t${i}`, title, startDate: 1798344000000 }))),
    );
    onlyDates.forEach((title, i) => expect({ title, acts: events[i].acts }).toEqual({ title, acts: [] }));
    notOnlyDates.forEach((title, i) => expect({ title, read: events[onlyDates.length + i].acts.length > 0 }).toEqual({ title, read: true }));
  });

  test("a date before a subtitle names no act; its whole title, then the excerpt, is its title", () => {
    const event = (title: string, excerpt?: string) =>
      parse("America/Los_Angeles", withUpcoming([{ id: "s1", title, startDate: 1798344000000, excerpt }]))[0];
    expect(event("Saturday, December 26, 2026 - SOLD OUT")).toMatchObject({ acts: [], title: "Saturday, December 26, 2026 - SOLD OUT" });
    expect(event("Fri 12/26 - The Larks w/ The Owls")).toMatchObject({ acts: [], title: "Fri 12/26 - The Larks w/ The Owls" });
    expect(event("Fri 12/26 - The Larks w/ The Owls", "<p>Doors at 6</p>")).toMatchObject({
      acts: [],
      title: "Fri 12/26 - The Larks w/ The Owls / Doors at 6",
    });
    expect(event("Dec 26: Holiday Show \u2013 All Ages")).toMatchObject({ acts: [], title: "Dec 26: Holiday Show \u2013 All Ages" });
    for (const title of [
      "Saturday - December 26, 2026 - SOLD OUT",
      "Saturday \u2014 December 26, 2026 - The Larks w/ The Owls",
      "Sat - 12/26 - Band A w/ Band B",
      "Saturday: December 26 - Band A",
    ]) {
      expect({ title, ...event(title, "<p>Band One</p>") }).toMatchObject({ title: `${title} / Band One`, acts: [] });
    }
    expect(event("Saturday Night Live - The Larks").acts).toEqual([{ name: "Saturday Night Live" }]);
    expect([...event(`Dec 26: ${"Band ".repeat(30)}`, `<p>${"x".repeat(100)}</p>`).title!].length).toBe(200);
  });

  test("a bill edit in a date-before-subtitle title or in its excerpt reads as changed", () => {
    const today = "2026-12-21";
    const entries = (title: string, excerpt?: string) =>
      eventEntries(parse("America/Los_Angeles", withUpcoming([{ id: "s1", title, startDate: 1798344000000, excerpt }])));
    const stored = entries("Fri 12/26 - The Larks w/ The Owls", "<p>Doors at 6</p>");
    for (const [title, excerpt] of [
      ["Fri 12/26 - The Larks w/ The Wrens", "<p>Doors at 6</p>"],
      ["Fri 12/26 - The Larks w/ The Owls - CANCELLED", "<p>Doors at 6</p>"],
      ["Fri 12/26 - The Larks w/ The Owls", "<p>Doors at 7</p>"],
    ]) {
      expect({ title, excerpt, changed: compareEvents(entries(title, excerpt), stored, today).changed.count }).toEqual({ title, excerpt, changed: 1 });
    }
    expect(compareEvents(entries("Fri 12/26 - The Larks w/ The Owls", "<p>Doors at 6</p>"), stored, today).changed.count).toBe(0);
  });
});
