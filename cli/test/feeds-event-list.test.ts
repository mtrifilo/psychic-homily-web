import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import {
  compareEvents,
  eventEntries,
  EVENT_HASH_VERSION,
  eventHash,
  storedEventsMovedTo,
  hasChanges,
  MAX_EVENT_KEY_LENGTH,
  MAX_EVENT_TITLE_LENGTH,
  type StoredEvent,
} from "../src/lib/feeds/eventList";
import { aegJsonAdapter } from "../src/lib/feeds/aegJson";
import { prekindleJsonAdapter } from "../src/lib/feeds/prekindleJson";
import { tribeEventsRestAdapter } from "../src/lib/feeds/tribeEventsRest";
import { roomMoveCheck } from "../src/lib/feeds/screen";
import type { FeedEvent } from "../src/lib/feeds/types";

function fixture(name: string): string {
  return readFileSync(join(import.meta.dir, "fixtures", "feeds", name), "utf8");
}

const KEY = /^[!-~]+$/;

function event(overrides: Partial<FeedEvent> = {}): FeedEvent {
  return { date: "2027-01-01", title: "A Show", acts: [{ name: "A" }], ...overrides };
}

describe("event keys per adapter", () => {
  test("aeg-json keys by eventId", () => {
    const events = aegJsonAdapter.parsePage(fixture("aeg-json-venue-1486.json")).events;
    expect(events.map((e) => e.feedId)).toEqual(["1518071", "1396781", "1704411", "1653822", "1566299", "1617107"]);
    expect(eventEntries(events.slice(0, 1))[0].key).toBe("id:1518071");
  });

  test("tribe-events-rest keys by id", () => {
    const events = [
      ...tribeEventsRestAdapter.parsePage(fixture("tribe-events-rest-venue-1858-page1.json")).events,
      ...tribeEventsRestAdapter.parsePage(fixture("tribe-events-rest-venue-1858-page2.json")).events,
    ];
    expect(events[0].feedId).toBe("8209");
    expect(new Set(events.map((e) => e.feedId)).size).toBe(events.length);
  });

  test("prekindle-json, which has no id field, keys by the event number in its page URL", () => {
    const body = fixture("prekindle-json-venue-557.json");
    const events = prekindleJsonAdapter.parsePage(body).events;
    expect(events.map((e) => e.feedId)).toEqual(["15185", "56913", "98141", "46753", "71253"]);
    for (const e of events) expect(e.feedId).toMatch(/^\d+$/);

    // A change of scheme, host or slug keeps the key.
    const doc = JSON.parse(body);
    const list = JSON.parse(doc.html);
    list[0].url = "https://prekindle.com/event/15185-kat-edmonson-houston-tx";
    const moved = prekindleJsonAdapter.parsePage(JSON.stringify({ html: JSON.stringify(list) })).events;
    expect(moved[0].feedId).toBe("15185");

    // A URL with no event number keys by the whole URL.
    list[0].url = "https://www.prekindle.com/listing/kat";
    expect(prekindleJsonAdapter.parsePage(JSON.stringify({ html: JSON.stringify(list) })).events[0].feedId).toBe(
      "https://www.prekindle.com/listing/kat",
    );
  });
});

describe("eventEntries", () => {
  test("an event with no usable feed id keys by its date and normalised title", () => {
    const plain = eventEntries([event({ title: "Árvore  &  Friends!" })])[0];
    expect(plain.key).toMatch(/^dt:2027-01-01:[0-9a-f]{24}$/);
    // Case, accents, punctuation and spacing do not move the key; the hash still moves.
    const respelled = eventEntries([event({ title: "arvore friends" })])[0];
    expect(respelled.key).toBe(plain.key);
    expect(respelled.hash).not.toBe(plain.hash);
    for (const id of ["has space", "é", "x".repeat(121)]) {
      expect(eventEntries([event({ feedId: id })])[0].key).toStartWith("dt:2027-01-01:");
    }
    // With no title, the acts stand in.
    const untitled = eventEntries([event({ title: undefined, acts: [{ name: "Act One" }, { name: "Act Two" }] })])[0];
    expect(untitled.title).toBe("Act One, Act Two");
  });

  test("events sharing a key get stable suffixes that never collide with another event's key", () => {
    const early = event({ feedId: "5", musicAt: "7:00 PM" });
    const late = event({ feedId: "5", musicAt: "10:00 PM" });
    const sneaky = event({ feedId: "5#2", title: "Another" });
    const a = eventEntries([early, late, sneaky]);
    const b = eventEntries([sneaky, late, early]);
    expect(a).toEqual(b);
    const keys = a.map((e) => e.key);
    expect(new Set(keys).size).toBe(3);
    expect(keys).toContain("id:5");
    expect(keys).toContain("id:5#2");
    expect(keys).toContain("id:5#3");
  });

  test("keys and titles stay inside the backend's bounds", () => {
    // The longest id kept as a key leaves room for "id:" and the longest "#n" suffix.
    const longestId = MAX_EVENT_KEY_LENGTH - "id:".length - "#1001".length;
    expect(eventEntries([event({ feedId: "k".repeat(longestId) })])[0].key).toBe(`id:${"k".repeat(longestId)}`);
    expect(eventEntries([event({ feedId: "k".repeat(longestId + 1) })])[0].key).toStartWith("dt:");
    const entries = eventEntries([
      event({ feedId: "k".repeat(longestId) }),
      event({ feedId: "k".repeat(longestId), musicAt: "9:00 PM" }),
      event({ title: "é".repeat(500) }),
    ]);
    for (const e of entries) {
      expect(e.key.length).toBeLessThanOrEqual(MAX_EVENT_KEY_LENGTH);
      expect(e.key).toMatch(KEY);
      expect([...e.title].length).toBeLessThanOrEqual(MAX_EVENT_TITLE_LENGTH);
    }
    expect(entries.find((e) => e.title.length > 100)!.title).toEndWith("...");
  });

  test("the documented event hash form", () => {
    expect(EVENT_HASH_VERSION).toBe("ph-feed-event/v1");
  });

  test("the hash moves with any hashed field and ignores the feed id and room", () => {
    const base = eventHash(event());
    expect(eventHash(event({ price: 20 }))).not.toBe(base);
    expect(eventHash(event({ date: "2027-01-02" }))).not.toBe(base);
    expect(eventHash(event({ feedId: "1", room: "Hall" }))).toBe(base);
  });
});

describe("compareEvents", () => {
  const stored: StoredEvent[] = [
    { key: "id:1", date: "2026-12-20", hash: "a".repeat(64), title: "Passed" },
    { key: "id:2", date: "2026-12-25", hash: "b".repeat(64), title: "Tonight" },
    { key: "id:3", date: "2027-01-10", hash: "c".repeat(64), title: "Later" },
  ];
  const today = "2026-12-25";

  test("the same upcoming events, with a passed one dropped, change nothing", () => {
    const changes = compareEvents(stored.slice(1), stored, today);
    expect(hasChanges(changes)).toBe(false);
  });

  test("names new, changed and gone events; a stored event today is still upcoming", () => {
    const current: StoredEvent[] = [
      { key: "id:3", date: "2027-01-10", hash: "d".repeat(64), title: "Later, moved doors" },
      { key: "id:4", date: "2027-02-01", hash: "e".repeat(64), title: "Brand new" },
    ];
    const changes = compareEvents(current, stored, today);
    expect(changes.new).toEqual({ count: 1, sample: [{ date: "2027-02-01", title: "Brand new" }] });
    expect(changes.changed).toEqual({ count: 1, sample: [{ date: "2027-01-10", title: "Later, moved doors" }] });
    expect(changes.gone).toEqual({ count: 1, sample: [{ date: "2026-12-25", title: "Tonight" }] });
    expect(hasChanges(changes)).toBe(true);
  });

  test("a stored event that passed and is listed again on a later day is changed, not new", () => {
    const current: StoredEvent[] = [...stored.slice(1), { key: "id:1", date: "2027-03-01", hash: "f".repeat(64), title: "Passed" }];
    const changes = compareEvents(current, stored, today);
    expect([changes.new.count, changes.changed.count, changes.gone.count]).toEqual([0, 1, 0]);
  });

  test("samples are the earliest few, with the full count", () => {
    const current: StoredEvent[] = ["2027-05-01", "2027-03-01", "2027-04-01", "2027-02-01"].map((date, i) => ({
      key: `id:n${i}`,
      date,
      hash: "0".repeat(64),
      title: `T${i}`,
    }));
    const changes = compareEvents(current, [], today);
    expect(changes.new.count).toBe(4);
    expect(changes.new.sample.map((e) => e.date)).toEqual(["2027-02-01", "2027-03-01", "2027-04-01"]);
  });
});

describe("storedEventsMovedTo", () => {
  const today = "2027-01-01";

  test("finds a stored event the current events lost and the moved ones hold: by key for a feed id, by key and hash for a date and title", () => {
    const kept = event({ feedId: "1", title: "Kept" });
    const movedById = event({ feedId: "2", title: "Moved", room: "Inside" });
    const movedByTitle = event({ title: "Untitled Move", room: "Inside" });
    const stored = eventEntries([kept, { ...movedById, room: "Outdoor" }, { ...movedByTitle, room: "Outdoor" }]);
    const moved = stored.filter((e) => e.title !== "Kept");
    // The id-keyed event changed price as it moved and is still found; the date-and-title one only while it hashes alike.
    expect(storedEventsMovedTo([kept], [{ ...movedById, price: 30 }, movedByTitle], stored, today)).toEqual(moved);
    expect(storedEventsMovedTo([kept], [{ ...movedByTitle, price: 30 }], stored, today)).toEqual([]);
    // A stored event the current events still hold, or one already passed, is never found.
    expect(storedEventsMovedTo([kept, { ...movedById, room: "Outdoor" }], [movedById], stored, today)).toEqual([]);
    expect(storedEventsMovedTo([kept], [movedById, movedByTitle], stored, "2027-01-02")).toEqual([]);
  });

  test("another room's same-titled event that night does not stand in for a cancelled one, whichever takes the \"#2\" suffix", () => {
    const first = event({ title: "Open Mic", price: 5 });
    const cancelled = event({ title: "Open Mic", price: 6 });
    const stored = eventEntries([first, cancelled]);
    for (const price of [1, 99]) {
      expect(storedEventsMovedTo([first], [event({ title: "Open Mic", price, room: "Elsewhere" })], stored, today)).toEqual([]);
    }
  });

  test("a renamed room's date-and-title event is found whichever \"#n\" suffix the stored list gave it", () => {
    // Two listed rooms list the same title that night; the stored list suffixes them in hash order.
    for (const [indoorPrice, outdoorPrice] of [
      [5, 6],
      [6, 5],
      [1, 99],
      [99, 1],
    ]) {
      const indoor = event({ title: "Fest Day 1", price: indoorPrice, room: "Indoor" });
      const outdoor = event({ title: "Fest Day 1", price: outdoorPrice, room: "Outdoor" });
      const stored = eventEntries([indoor, outdoor]);
      const found = storedEventsMovedTo([indoor], [{ ...outdoor, room: "Outside" }], stored, today);
      expect(found.map((e) => e.hash)).toEqual([eventHash(outdoor)]);
    }
  });
  test("identical date-and-title events in two listed rooms are matched by count when one room is renamed", () => {
    const indoor = event({ title: "Private Event", room: "Indoor" });
    const outdoor = event({ title: "Private Event", room: "Outdoor" });
    const stored = eventEntries([indoor, outdoor]);
    expect(stored.map((e) => e.key.replace(/^dt:[^:]+:[0-9a-f]+/, "K"))).toEqual(["K", "K#2"]);
    expect(storedEventsMovedTo([indoor], [{ ...outdoor, room: "Outside" }], stored, today)).toHaveLength(1);
    // Both rooms still listed: nothing moved, even when a third identical row sits elsewhere.
    expect(storedEventsMovedTo([indoor, outdoor], [{ ...outdoor, room: "Elsewhere" }], stored, today)).toEqual([]);
  });
  test("with three identical copies, a cancelled one is not counted as moved", () => {
    const copy = (room: string) => event({ title: "Private Event", room });
    const stored = eventEntries([copy("R1"), copy("R2"), copy("R3")]);
    // R3's copy was cancelled, R2 is renamed to P, R1 is still listed: one copy moved.
    expect(storedEventsMovedTo([copy("R1")], [copy("P")], stored, today)).toHaveLength(1);
  });

  test("the room check's total counts identical copies moved to two rooms once each", () => {
    const copy = (room: string) => event({ title: "Private Event", room });
    const stored = eventEntries([copy("R1"), copy("R2")]);
    const room = { name: "room", passed: true, measured: "0 of 2 events are in rooms" };
    const checked = roomMoveCheck(room, [], [copy("P"), copy("Q")], stored, today);
    expect(checked.passed).toBe(false);
    expect(checked.measured).toStartWith('2 stored events now file under rooms room_name does not list: "P" (1), "Q" (1); ');
  });
});
