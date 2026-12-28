import { describe, test, expect } from "bun:test";
import {
  BILLING_TIER_VOCABULARY,
  LINEUP_ORDER_VOCABULARY,
  isValidBillingTier,
  isValidLineupOrder,
  lineupInputProblem,
  lineupPosition,
  outsideDatesWarning,
} from "../src/lib/festivalLineup";

async function festivalSchema() {
  const schema = await Bun.file(
    new URL("../eval/batch-schema.json", import.meta.url).pathname,
  ).json();
  return schema.definitions.festival.properties;
}

describe("billing tier vocabulary", () => {
  test("accepts only the stated levels", () => {
    for (const tier of ["headliner", "not_stated", "dj", "host"]) {
      expect(isValidBillingTier(tier)).toBe(true);
    }
    for (const tier of ["sub_headliner", "mid_card", "undercard", "local", "Headliner", ""]) {
      expect(isValidBillingTier(tier)).toBe(false);
    }
  });

  test("matches the batch schema's festival-artist enum", async () => {
    const props = await festivalSchema();
    expect(props.artists.items.properties.billing_tier.enum).toEqual([
      ...BILLING_TIER_VOCABULARY,
    ]);
  });
});

describe("lineup order vocabulary", () => {
  test("accepts source, set_time and unknown only", () => {
    expect(isValidLineupOrder("source")).toBe(true);
    expect(isValidLineupOrder("set_time")).toBe(true);
    expect(isValidLineupOrder("unknown")).toBe(true);
    expect(isValidLineupOrder("poster")).toBe(false);
    expect(isValidLineupOrder("")).toBe(false);
  });

  test("matches the batch schema's lineup_order enum", async () => {
    const props = await festivalSchema();
    expect(props.lineup_order.enum).toEqual([...LINEUP_ORDER_VOCABULARY]);
  });
});

describe("lineupPosition", () => {
  test("source order: an act without a position takes its index", () => {
    expect(lineupPosition("source", undefined, 0)).toBe(0);
    expect(lineupPosition("source", undefined, 4)).toBe(4);
  });

  test("set-time order: an act without a position takes its index", () => {
    expect(lineupPosition("set_time", undefined, 0)).toBe(0);
    expect(lineupPosition("set_time", undefined, 4)).toBe(4);
    expect(lineupPosition("set_time", 9, 2)).toBe(9);
  });

  test("an explicit position always wins", () => {
    expect(lineupPosition("source", 9, 2)).toBe(9);
    expect(lineupPosition("unknown", 3, 2)).toBe(3);
    expect(lineupPosition(undefined, 0, 2)).toBe(0);
  });

  test("no known order: nothing is sent, so the lineup reads A to Z", () => {
    expect(lineupPosition("unknown", undefined, 2)).toBeUndefined();
    expect(lineupPosition(undefined, undefined, 2)).toBeUndefined();
  });
});

describe("lineupInputProblem", () => {
  test("accepts text-only acts, and an artist and a text-only act of one name", () => {
    expect(
      lineupInputProblem([
        { name: "Jane Doe", text_only: true, act_kind: "Comedy", day_date: "2026-06-12" },
        { name: "Jane Doe" },
      ]),
    ).toBeNull();
  });

  test("refuses a kind on an artist, a mark that is not a boolean, and a day mix", () => {
    expect(lineupInputProblem([{ name: "Band", act_kind: "Comedy" }])).toContain("text_only");
    expect(
      lineupInputProblem([{ name: "Jane Doe", text_only: true, act_kind: "k".repeat(256) }]),
    ).toContain("over 255");
    expect(lineupInputProblem([{ name: "Jane Doe", text_only: "true" as any }])).toContain("invalid text_only");
    expect(
      lineupInputProblem([
        { name: "Jane Doe", text_only: true },
        { name: "jane doe", text_only: true, day_date: "2026-06-12" },
      ]),
    ).toContain("both with and without");
  });
});

describe("outsideDatesWarning", () => {
  const fest = { name: "Fest", start_date: "2026-11-07", end_date: "2026-11-08" };
  const act = (day_date?: string) => [{ name: "Devo", day_date }];

  test("names the act, the day and the dates for a day before or after them", () => {
    for (const day of ["2026-11-06", "2026-11-09", "2025-11-07"]) {
      expect(outsideDatesWarning(fest, act(day))).toBe(
        `Outside the dates of "Fest" (2026-11-07 to 2026-11-08), check for a typo (allowed): "Devo" on ${day}`,
      );
    }
  });

  test("says nothing for the first day, the last day or no day", () => {
    for (const day of ["2026-11-07", "2026-11-08", undefined, ""]) {
      expect(outsideDatesWarning(fest, act(day))).toBeNull();
    }
  });

  test("says nothing when a date of the festival is not known", () => {
    for (const dates of [{ start_date: undefined }, { end_date: "" }, { start_date: "Nov 7" }]) {
      expect(outsideDatesWarning({ ...fest, ...dates }, act("2026-12-25"))).toBeNull();
    }
  });
});
