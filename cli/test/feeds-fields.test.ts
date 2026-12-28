import { describe, test, expect } from "bun:test";
import {
  cleanHtmlText,
  cleanText,
  decodeEntities,
  positivePrice,
  splitLocalDateTime,
  twelveHourClock,
} from "../src/lib/feeds/fields";
import { readSupportLine, splitBill, textBeforeSubtitle } from "../src/lib/feeds/lineup";
import { canonicalRows, contentHash, CONTENT_HASH_VERSION } from "../src/lib/feeds/contentHash";
import { parseClockTime } from "../src/lib/showTimes";
import type { FeedEvent } from "../src/lib/feeds/types";

describe("field readers", () => {
  test("cleanText collapses Unicode spacing and drops controls", () => {
    expect(cleanText("  TAEMIN\u202f WORLD\u00a0TOUR \u001b[2J ")).toBe("TAEMIN WORLD TOUR [2J");
    expect(cleanText(42)).toBe("");
  });

  test("decodeEntities reads WordPress numeric and named entities", () => {
    expect(decodeEntities("RICKY SKAGGS &#038; KENTUCKY THUNDER")).toBe("RICKY SKAGGS & KENTUCKY THUNDER");
    expect(decodeEntities("WHO&#8217;S BAD &#8211; x &amp; &#x2014; &bogus;")).toBe("WHO\u2019S BAD \u2013 x & \u2014 &bogus;");
    expect(cleanHtmlText(" A &nbsp; B ")).toBe("A B");
  });

  test("decodeEntities reads accented letters in the case they are written in", () => {
    expect(decodeEntities("JOS&Eacute; Jos&eacute; &Agrave;&yuml;&szlig;")).toBe("JOS\u00c9 Jos\u00e9 \u00c0\u00ff\u00df");
  });

  test("splitLocalDateTime splits the day from the clock, and TBD has no day", () => {
    expect(splitLocalDateTime("2026-12-21T19:30:00")).toEqual({ day: "2026-12-21", clock: "7:30 PM" });
    expect(splitLocalDateTime("2027-01-23 13:00:00")).toEqual({ day: "2027-01-23", clock: "1:00 PM" });
    expect(splitLocalDateTime("2027-01-23")).toEqual({ day: "2027-01-23" });
    expect(splitLocalDateTime("TBD")).toEqual({ day: null });
    expect(splitLocalDateTime(null)).toEqual({ day: null });
    expect(splitLocalDateTime("Jan 23")).toEqual({ day: "Jan 23" });
  });

  test("every rendered clock is one the batch's reader accepts", () => {
    for (let hour = 0; hour < 24; hour++) {
      const clock = twelveHourClock(hour, 5)!;
      expect(parseClockTime(clock)).toEqual({ hour, minute: 5 });
    }
    expect(twelveHourClock(24, 0)).toBeUndefined();
  });

  test("positivePrice treats $0 as no price", () => {
    expect(positivePrice("$0")).toBeUndefined();
    expect(positivePrice("29.50")).toBe(29.5);
    expect(positivePrice(12)).toBe(12);
    expect(positivePrice("$20 to $30")).toBeUndefined();
  });
});

describe("lineup rule", () => {
  test("splits on w/, with, a spaced slash and //", () => {
    expect(splitBill("A w/ B")).toEqual([
      { name: "A", role: "lead" },
      { name: "B", role: "support" },
    ]);
    expect(splitBill("A with B with C").map((p) => p.name)).toEqual(["A", "B", "C"]);
    expect(splitBill("A / B // C").map((p) => [p.name, p.role])).toEqual([
      ["A", "lead"],
      ["B", "lead"],
      ["C", "lead"],
    ]);
  });

  test("never splits on and, &, a comma or an unspaced slash", () => {
    for (const name of ["Teen Jesus and the Jean Teasers", "AJ Lee & Blue Summit", "Oh Well, Ok", "AC/DC"]) {
      expect(splitBill(name)).toEqual([{ name, role: "lead" }]);
    }
  });

  test("reads special guests and the An Evening with idiom", () => {
    expect(splitBill("An Evening with TOM RUSH & special guest JOHN GORKA")).toEqual([
      { name: "TOM RUSH", role: "lead" },
      { name: "JOHN GORKA", role: "special_guest" },
    ]);
    expect(readSupportLine("WITH SPECIAL GUEST: Will Downing")).toEqual({ body: "Will Downing", specialGuest: true });
    expect(readSupportLine("with Brown Horse")).toEqual({ body: "Brown Horse", specialGuest: false });
  });

  test("a subtitle after a colon or a spaced dash is not part of the bill", () => {
    expect(textBeforeSubtitle("THE HIGH KINGS \u2013 The Power Of The People \u2013 Tour 2027")).toBe("THE HIGH KINGS");
    expect(textBeforeSubtitle("Fonseca - Antes Que El Tiempo Se Vaya Tour")).toBe("Fonseca");
    expect(textBeforeSubtitle("Keyshia Cole: The Love Like This Tour")).toBe("Keyshia Cole");
    expect(textBeforeSubtitle("Wreckx\u2010N\u2010Effect")).toBe("Wreckx\u2010N\u2010Effect");
    expect(textBeforeSubtitle("Sullivan King -Anthems")).toBe("Sullivan King -Anthems");
  });
});

describe("content hash", () => {
  const a: FeedEvent = { date: "2027-01-01", acts: [{ name: "A", setType: "headliner" }, { name: "B" }], musicAt: "8:00 PM" };
  const b: FeedEvent = { date: "2027-01-02", acts: [{ name: "C" }], title: "C: Tour", price: 20 };

  test("is 64 hex characters, the width of last_content_hash", () => {
    expect(contentHash([a, b])).toMatch(/^[0-9a-f]{64}$/);
  });

  test("ignores the order events are listed in, but not the order of a bill", () => {
    expect(contentHash([a, b])).toBe(contentHash([b, a]));
    expect(contentHash([{ ...a, acts: [...a.acts].reverse() }, b])).not.toBe(contentHash([a, b]));
  });

  test("changes with any hashed field", () => {
    const base = contentHash([a, b]);
    expect(contentHash([{ ...a, musicAt: "9:00 PM" }, b])).not.toBe(base);
    expect(contentHash([a, { ...b, price: 21 }])).not.toBe(base);
    expect(contentHash([a])).not.toBe(base);
  });

  test("every FeedEvent field but the room, the feed's marks and its event id is hashed", () => {
    // Typed as every field but the three left out of the hash, so a field
    // added to FeedEvent fails typecheck here until this test covers it.
    const full: Required<Omit<FeedEvent, "room" | "feedExcluded" | "feedId">> = {
      date: "2027-01-01",
      title: "T",
      acts: [{ name: "A", setType: "headliner" }],
      doorsAt: "7:00 PM",
      musicAt: "8:00 PM",
      price: 10,
      doorPrice: 12,
      ticketUrl: "https://tickets.example/1",
      ageRequirement: "21+",
    };
    const changed: Required<Omit<FeedEvent, "room" | "feedExcluded" | "feedId">> = {
      date: "2027-01-02",
      title: "U",
      acts: [{ name: "A", setType: "special_guest" }],
      doorsAt: "6:00 PM",
      musicAt: "9:00 PM",
      price: 11,
      doorPrice: 13,
      ticketUrl: "https://tickets.example/2",
      ageRequirement: "18+",
    };
    for (const key of Object.keys(full) as Array<keyof typeof full>) {
      const variant = { ...full, [key]: changed[key] };
      expect({ key, differs: contentHash([variant]) !== contentHash([full]) }).toEqual({ key, differs: true });
    }
  });

  test("ignores the room and feed marks, which are filtered before hashing", () => {
    expect(contentHash([{ ...a, room: "X" }, b])).toBe(contentHash([a, b]));
  });

  test("ignores the feed's event id, which keys the stored event list instead", () => {
    expect(contentHash([{ ...a, feedId: "123" }, b])).toBe(contentHash([a, b]));
  });

  test("the documented canonical form", () => {
    expect(CONTENT_HASH_VERSION).toBe("ph-feed-events/v1");
    expect(canonicalRows([a])).toEqual([
      '["2027-01-01",null,[["A","headliner"],["B",null]],null,"8:00 PM",null,null,null,null]',
    ]);
    // Pinned (independently checked with shasum over the documented text), so
    // any change to the canonical form is a visible test change.
    expect(contentHash([a, b])).toBe("4559e261a19d7a6736bb3b353d11d77be633162f3ab0f56b1c62b2853ca6e14e");
  });
});
