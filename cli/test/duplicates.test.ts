import { describe, test, expect, mock } from "bun:test";
import {
  normalizeForComparison,
  similarityScore,
  compareFields,
  classifyAction,
  classifyMatch,
  showDedupWindow,
  checkDuplicate,
  checkShowDuplicate,
  getFieldsForType,
  matchByName,
  releaseCandidate,
  type ReleaseRow,
} from "../src/lib/duplicates";
import { APIClient } from "../src/lib/api";
import type { EntityType } from "../src/lib/types";

describe("showDedupWindow", () => {
  // Regression guard: shows are stored at venue-local 20:00 → UTC, which for
  // every US timezone lands on the NEXT UTC day. The dedup window must follow
  // the same venue-local day so a re-run can see the row it already created
  // (otherwise the backend rejects the re-insert with a 422 SHOW_DUPLICATE).
  test("CA (PDT) window covers a show stored as 20:00 local → UTC", () => {
    const { fromDate, toDate } = showDedupWindow("2026-07-17", "CA");
    const from = new Date(fromDate).getTime();
    const to = new Date(toDate).getTime();
    // normalizeDate("2026-07-17","CA") = 2026-07-18T03:00:00Z — must be inside.
    const stored = new Date("2026-07-18T03:00:00Z").getTime();
    expect(stored).toBeGreaterThanOrEqual(from);
    expect(stored).toBeLessThanOrEqual(to);
  });

  test("window does not bleed into the adjacent local day", () => {
    const { toDate } = showDedupWindow("2026-07-17", "CA");
    // Next local day's evening show (2026-07-18 20:00 PDT = 2026-07-19T03:00Z).
    const nextDay = new Date("2026-07-19T03:00:00Z").getTime();
    expect(nextDay).toBeGreaterThan(new Date(toDate).getTime());
  });

  test("from_date stays on the input calendar day for US timezones", () => {
    // The mixed-batch dedup test keys its mock on from_date.includes(date),
    // so 00:00 local must not roll back past midnight UTC.
    expect(showDedupWindow("2026-04-15", "NY").fromDate).toContain("2026-04-15");
    expect(showDedupWindow("2026-04-15", "CA").fromDate).toContain("2026-04-15");
  });

  test("defaults to Arizona time when no state is given", () => {
    const { fromDate } = showDedupWindow("2026-07-17");
    // America/Phoenix is UTC-7 year-round → 00:00 local = 07:00Z.
    expect(new Date(fromDate).getTime()).toBe(
      new Date("2026-07-17T07:00:00Z").getTime(),
    );
  });

  // PSY-1873: the window and the writer must resolve the zone identically, or
  // a re-ingest of a non-US venue stops recognising the rows it just created.
  test("venue timezone window covers a Leeds show stored at 20:00 local", () => {
    const { fromDate, toDate } = showDedupWindow(
      "2026-10-23",
      "England",
      "Europe/London",
    );
    // normalizeDate("2026-10-23","England","Europe/London") = 2026-10-23T19:00Z
    const stored = new Date("2026-10-23T19:00:00Z").getTime();
    expect(stored).toBeGreaterThanOrEqual(new Date(fromDate).getTime());
    expect(stored).toBeLessThanOrEqual(new Date(toDate).getTime());
  });

  test("the venue timezone window is the venue-local calendar day", () => {
    // BST on 2026-10-23 is UTC+1, so the local day runs 23:00Z Oct 22 to
    // 22:59Z Oct 23. The state map's Phoenix window is a different eight-hour
    // slice of UTC, and a show early in the London day (say 01:00 local,
    // 00:00Z) falls outside it. That is the drift this parameter removes.
    const withZone = showDedupWindow("2026-10-23", "England", "Europe/London");
    expect(withZone.fromDate).toBe("2026-10-22T23:00:00Z");
    expect(withZone.toDate).toBe("2026-10-23T22:59:00Z");

    const stateOnly = showDedupWindow("2026-10-23", "England");
    expect(stateOnly.fromDate).not.toBe(withZone.fromDate);

    const earlyLondonShow = new Date("2026-10-23T00:00:00Z").getTime();
    expect(earlyLondonShow).toBeGreaterThanOrEqual(
      new Date(withZone.fromDate).getTime(),
    );
    expect(earlyLondonShow).toBeLessThan(
      new Date(stateOnly.fromDate).getTime(),
    );
  });

  test("a US venue's own timezone gives the same window as its state", () => {
    expect(showDedupWindow("2026-07-17", "CA", "America/Los_Angeles")).toEqual(
      showDedupWindow("2026-07-17", "CA"),
    );
  });

  test("an unloadable venue timezone falls back to the state map", () => {
    expect(showDedupWindow("2026-07-17", "CA", "Mars/Olympus")).toEqual(
      showDedupWindow("2026-07-17", "CA"),
    );
  });
});

describe("normalizeForComparison", () => {
  test("lowercases text", () => {
    expect(normalizeForComparison("Hello World")).toBe("hello world");
  });

  test("trims whitespace", () => {
    expect(normalizeForComparison("  hello  ")).toBe("hello");
  });

  test("collapses multiple spaces", () => {
    expect(normalizeForComparison("hello    world")).toBe("hello world");
  });

  test("collapses tabs and newlines into single space", () => {
    expect(normalizeForComparison("hello\t\n  world")).toBe("hello world");
  });

  test("strips accents/diacritics", () => {
    expect(normalizeForComparison("Motörhead")).toBe("motorhead");
    expect(normalizeForComparison("café")).toBe("cafe");
    expect(normalizeForComparison("naïve")).toBe("naive");
    expect(normalizeForComparison("résumé")).toBe("resume");
  });

  test("handles empty string", () => {
    expect(normalizeForComparison("")).toBe("");
  });

  test("handles already normalized string", () => {
    expect(normalizeForComparison("already clean")).toBe("already clean");
  });

  test("handles combined transformations", () => {
    expect(normalizeForComparison("  Beyoncé   Knowles  ")).toBe("beyonce knowles");
  });
});

describe("similarityScore", () => {
  test("exact match returns 1.0", () => {
    expect(similarityScore("Radiohead", "radiohead")).toBe(1.0);
  });

  test("exact match after normalization returns 1.0", () => {
    expect(similarityScore("  The  Beatles  ", "the beatles")).toBe(1.0);
  });

  test("exact match with accents returns 1.0", () => {
    expect(similarityScore("Motörhead", "Motorhead")).toBe(1.0);
  });

  test("substring match returns > 0.6", () => {
    const score = similarityScore("The National", "National");
    expect(score).toBeGreaterThan(0.6);
  });

  test("contained string returns > 0.8", () => {
    const score = similarityScore("National", "The National");
    expect(score).toBeGreaterThan(0.8);
  });

  test("completely different strings return < 0.3", () => {
    const score = similarityScore("Radiohead", "Beyonce");
    expect(score).toBeLessThan(0.3);
  });

  test("empty string against non-empty returns 0", () => {
    expect(similarityScore("", "something")).toBe(0);
    expect(similarityScore("something", "")).toBe(0);
  });

  test("both empty strings return 1.0", () => {
    expect(similarityScore("", "")).toBe(1.0);
  });

  test("common prefix boosts score", () => {
    const score = similarityScore("Radiohead", "Radiograph");
    // Shares "Radio" prefix (5/10)
    expect(score).toBeGreaterThan(0.3);
  });

  test("very similar names score high", () => {
    // "the shins" vs "the shin" — one character difference, common prefix + suffix
    const score = similarityScore("The Shins", "The Shin");
    expect(score).toBeGreaterThan(0.6);
  });

  // --- False positive prevention (PSY-174) ---

  test("DRAM does NOT match DREAM (substring trap)", () => {
    const score = similarityScore("DRAM", "DREAM");
    expect(score).toBeLessThan(0.6);
  });

  test("SAMNX does NOT match Sasami", () => {
    const score = similarityScore("SAMNX", "Sasami");
    expect(score).toBeLessThan(0.6);
  });

  test("Langhorne Slim does NOT match VIVA PHX: LANGHORNE SLIM (low coverage)", () => {
    const score = similarityScore("Langhorne Slim", "VIVA PHX: LANGHORNE SLIM");
    expect(score).toBeLessThan(0.6);
  });

  test("short names (<=3 chars) require exact match", () => {
    // "MIA" should not match "MIJA" or "Miami"
    expect(similarityScore("MIA", "MIJA")).toBe(0);
    expect(similarityScore("MIA", "Miami")).toBe(0);
    // But exact case-insensitive match should work
    expect(similarityScore("MIA", "mia")).toBe(1.0);
    expect(similarityScore("DJ", "dj")).toBe(1.0);
    // Non-exact 3-char names should score 0
    expect(similarityScore("DJ", "DJs")).toBe(0);
  });

  test("short names (4 chars) require very close match", () => {
    // "DRAM" should not match "DREAM" (substring trap)
    expect(similarityScore("DRAM", "DREAM")).toBeLessThan(0.6);
    // "DRAM" should not match "Drama" (different word)
    expect(similarityScore("DRAM", "Drama")).toBeLessThan(0.6);
    // But exact 4-char match works
    expect(similarityScore("DRAM", "dram")).toBe(1.0);
  });

  test("correct matches still work", () => {
    // Exact matches (case-insensitive)
    expect(similarityScore("Pavement", "Pavement")).toBe(1.0);
    expect(similarityScore("the national", "The National")).toBe(1.0);
    // "National" in "The National" — substring with good coverage
    const score = similarityScore("National", "The National");
    expect(score).toBeGreaterThan(0.8);
  });

  test("word-boundary substring matches work correctly", () => {
    // "Slim" in "Langhorne Slim" — word-boundary aligned but low coverage
    const score1 = similarityScore("Slim", "Langhorne Slim");
    // "Slim" is 4 chars, so short name guard applies — requires exact or substring in word boundary
    // "slim" in "langhorne slim" — at word boundary, coverage 4/14 = 0.29 < 0.6
    expect(score1).toBeLessThan(0.6);
  });

  test("plural/singular variations still match", () => {
    // "The Shin" vs "The Shins" — just a trailing 's', should still score high
    const score = similarityScore("The Shins", "The Shin");
    expect(score).toBeGreaterThan(0.6);
  });

  // --- Shared-prefix false positive prevention (PSY-235) ---

  test("Mannequin Pussy does NOT match Mannequins (shared prefix, different entity)", () => {
    const score = similarityScore("Mannequin Pussy", "Mannequins");
    expect(score).toBeLessThan(0.6);
  });

  test("Black Keys does NOT match Black Lips (shared first word, different second word)", () => {
    const score = similarityScore("Black Keys", "Black Lips");
    expect(score).toBeLessThan(0.6);
  });

  test("Black Flag does NOT match Black Sabbath", () => {
    const score = similarityScore("Black Flag", "Black Sabbath");
    expect(score).toBeLessThan(0.6);
  });

  test("Dead Can Dance does NOT match Dead Kennedys", () => {
    const score = similarityScore("Dead Can Dance", "Dead Kennedys");
    expect(score).toBeLessThan(0.6);
  });

  test("Iron Maiden does NOT match Iron and Wine", () => {
    const score = similarityScore("Iron Maiden", "Iron and Wine");
    expect(score).toBeLessThan(0.6);
  });
});

describe("compareFields", () => {
  test("detects new_info when existing is empty", () => {
    const result = compareFields(
      { name: "Test", city: "" },
      { name: "Test", city: "Phoenix" },
      ["name", "city"],
    );

    const cityField = result.find((f) => f.field === "city");
    expect(cityField).toBeDefined();
    expect(cityField!.status).toBe("new_info");
    expect(cityField!.existing).toBe("");
    expect(cityField!.proposed).toBe("Phoenix");
  });

  test("detects unchanged when values match", () => {
    const result = compareFields(
      { name: "Test" },
      { name: "Test" },
      ["name"],
    );

    expect(result[0].status).toBe("unchanged");
  });

  test("detects already_set when existing has different value", () => {
    const result = compareFields(
      { city: "Phoenix" },
      { city: "Tempe" },
      ["city"],
    );

    expect(result[0].status).toBe("already_set");
    expect(result[0].existing).toBe("Phoenix");
    expect(result[0].proposed).toBe("Tempe");
  });

  test("skips fields not in proposed data", () => {
    const result = compareFields(
      { name: "Test", city: "Phoenix" },
      { name: "Test" },
      ["name", "city"],
    );

    // Only name should be in results since city is missing from proposed
    expect(result.length).toBe(1);
    expect(result[0].field).toBe("name");
  });

  test("skips fields with null or undefined proposed values", () => {
    const result = compareFields(
      { name: "Test", city: "Phoenix" },
      { name: "Test", city: null },
      ["name", "city"],
    );

    expect(result.length).toBe(1);
    expect(result[0].field).toBe("name");
  });

  test("skips fields with empty string proposed values", () => {
    const result = compareFields(
      { name: "Test", city: "Phoenix" },
      { name: "Test", city: "" },
      ["name", "city"],
    );

    expect(result.length).toBe(1);
  });

  test("handles multiple fields with mixed statuses", () => {
    const result = compareFields(
      { name: "Test", city: "", state: "AZ", website: "https://old.com" },
      { name: "Test", city: "Phoenix", state: "AZ", website: "https://new.com" },
      ["name", "city", "state", "website"],
    );

    const statusMap = Object.fromEntries(result.map((f) => [f.field, f.status]));
    expect(statusMap.name).toBe("unchanged");
    expect(statusMap.city).toBe("new_info");
    expect(statusMap.state).toBe("unchanged");
    expect(statusMap.website).toBe("already_set");
  });

  test("converts non-string values to strings for comparison", () => {
    const result = compareFields(
      { capacity: 500 },
      { capacity: 500 },
      ["capacity"],
    );

    expect(result[0].status).toBe("unchanged");
    expect(result[0].existing).toBe("500");
    expect(result[0].proposed).toBe("500");
  });

  test("treats null existing as empty string for new_info detection", () => {
    const result = compareFields(
      { website: null },
      { website: "https://example.com" },
      ["website"],
    );

    expect(result[0].status).toBe("new_info");
    expect(result[0].existing).toBe("");
  });
});

describe("classifyAction", () => {
  test("returns create when confidence < 0.6", () => {
    expect(classifyAction(0.5, [])).toBe("create");
    expect(classifyAction(0.0, [])).toBe("create");
    expect(classifyAction(0.59, [])).toBe("create");
  });

  test("returns update when match found and has new_info", () => {
    const fields = [
      { field: "name", existing: "Test", proposed: "Test", status: "unchanged" as const },
      { field: "city", existing: "", proposed: "Phoenix", status: "new_info" as const },
    ];
    expect(classifyAction(0.8, fields)).toBe("update");
  });

  test("returns skip when match found and no new_info", () => {
    const fields = [
      { field: "name", existing: "Test", proposed: "Test", status: "unchanged" as const },
      { field: "city", existing: "Phoenix", proposed: "Tempe", status: "already_set" as const },
    ];
    expect(classifyAction(0.9, fields)).toBe("skip");
  });

  test("returns skip when match found and fields are empty", () => {
    expect(classifyAction(1.0, [])).toBe("skip");
  });

  test("returns update at exact 0.6 threshold with new_info", () => {
    const fields = [
      { field: "city", existing: "", proposed: "Phoenix", status: "new_info" as const },
    ];
    expect(classifyAction(0.6, fields)).toBe("update");
  });
});

describe("classifyMatch", () => {
  test("returns exact for confidence 1.0", () => {
    expect(classifyMatch(1.0)).toBe("exact");
  });

  test("returns fuzzy for confidence >= 0.6 and < 1.0", () => {
    expect(classifyMatch(0.6)).toBe("fuzzy");
    expect(classifyMatch(0.8)).toBe("fuzzy");
    expect(classifyMatch(0.99)).toBe("fuzzy");
  });

  test("returns none for confidence < 0.6", () => {
    expect(classifyMatch(0.5)).toBe("none");
    expect(classifyMatch(0.0)).toBe("none");
    expect(classifyMatch(0.59)).toBe("none");
  });
});

// -- checkDuplicate: link enrichment on re-ingest (PSY-1171) ------------------
//
// The artist/venue search endpoints return the full *DetailResponse, which nests
// the link fields (website + socials) under `social`. These guard that dedup
// reads them from there and aligns to the canonical field names the
// create/update path uses (`bandcamp`, not `bandcamp_url`). Without the fix, a
// re-ingest never enriches an existing entity's links: the comparison read empty
// top-level values and the proposed entity's `bandcamp` never matched the
// `bandcamp_url` the field list asked for, so no link ever surfaced as new_info.

/** Minimal APIClient mock that answers a single search path. */
function mockSearchClient(path: string, payload: unknown): APIClient {
  return {
    get: mock((p: string) =>
      p === path ? Promise.resolve(payload) : Promise.resolve({}),
    ),
  } as unknown as APIClient;
}

describe("checkDuplicate — link enrichment (PSY-1171)", () => {
  test("artist: a new bandcamp on an existing artist surfaces as new_info under the canonical key", async () => {
    const client = mockSearchClient("/artists/search", {
      artists: [
        { id: 10, name: "Nina Hagen", slug: "nina-hagen", city: "Berlin", social: {} },
      ],
    });

    const result = await checkDuplicate(client, "artist", {
      name: "Nina Hagen",
      bandcamp: "https://ninahagen.bandcamp.com",
    });

    expect(result.action).toBe("update");
    const bandcamp = result.fields.find((f) => f.field === "bandcamp");
    expect(bandcamp?.status).toBe("new_info");
    expect(bandcamp?.proposed).toBe("https://ninahagen.bandcamp.com");
    // The legacy *_url key must never appear — the proposed entity uses `bandcamp`.
    expect(result.fields.find((f) => f.field === "bandcamp_url")).toBeUndefined();
  });

  test("artist: re-ingesting the same nested-social bandcamp skips (no spurious update)", async () => {
    const client = mockSearchClient("/artists/search", {
      artists: [
        {
          id: 10,
          name: "Nina Hagen",
          slug: "nina-hagen",
          city: "Berlin",
          social: { bandcamp: "https://ninahagen.bandcamp.com" },
        },
      ],
    });

    const result = await checkDuplicate(client, "artist", {
      name: "Nina Hagen",
      city: "Berlin",
      bandcamp: "https://ninahagen.bandcamp.com",
    });

    expect(result.action).toBe("skip");
    expect(result.fields.find((f) => f.field === "bandcamp")?.status).toBe("unchanged");
  });

  test("artist: an existing different bandcamp is left alone (already_set → no update)", async () => {
    const client = mockSearchClient("/artists/search", {
      artists: [
        {
          id: 10,
          name: "Nina Hagen",
          slug: "nina-hagen",
          social: { bandcamp: "https://old.bandcamp.com" },
        },
      ],
    });

    const result = await checkDuplicate(client, "artist", {
      name: "Nina Hagen",
      bandcamp: "https://new.bandcamp.com",
    });

    expect(result.action).toBe("skip");
    expect(result.fields.find((f) => f.field === "bandcamp")?.status).toBe("already_set");
  });

  test("artist: every social flattens from nested `social`, not the top level", async () => {
    const client = mockSearchClient("/artists/search", {
      artists: [
        {
          id: 10,
          name: "Nina Hagen",
          slug: "nina-hagen",
          social: { instagram: "@nina", soundcloud: "https://soundcloud.com/nina" },
        },
      ],
    });

    const result = await checkDuplicate(client, "artist", {
      name: "Nina Hagen",
      instagram: "@nina", // unchanged
      youtube: "https://youtube.com/nina", // new
    });

    expect(result.fields.find((f) => f.field === "instagram")?.status).toBe("unchanged");
    expect(result.fields.find((f) => f.field === "youtube")?.status).toBe("new_info");
    expect(result.action).toBe("update");
  });

  test("venue: a new instagram on an existing venue is detected from nested `social`", async () => {
    const client = mockSearchClient("/venues/search", {
      venues: [
        {
          id: 42,
          name: "Crescent Ballroom",
          slug: "crescent-ballroom",
          city: "Phoenix",
          state: "AZ",
          social: {},
        },
      ],
    });

    const result = await checkDuplicate(client, "venue", {
      name: "Crescent Ballroom",
      city: "Phoenix",
      state: "AZ",
      instagram: "@crescentphx",
    });

    expect(result.action).toBe("update");
    expect(result.fields.find((f) => f.field === "instagram")?.status).toBe("new_info");
  });

  test("venue: re-ingesting the same nested-social website skips", async () => {
    const client = mockSearchClient("/venues/search", {
      venues: [
        {
          id: 42,
          name: "Crescent Ballroom",
          slug: "crescent-ballroom",
          city: "Phoenix",
          state: "AZ",
          social: { website: "https://crescentphx.com" },
        },
      ],
    });

    const result = await checkDuplicate(client, "venue", {
      name: "Crescent Ballroom",
      city: "Phoenix",
      state: "AZ",
      website: "https://crescentphx.com",
    });

    expect(result.action).toBe("skip");
    expect(result.fields.find((f) => f.field === "website")?.status).toBe("unchanged");
  });
});

// -- PSY-1179: venue address/zipcode/capacity + label socials dedup-enrichment

describe("checkDuplicate — venue address/zipcode/capacity (PSY-1179)", () => {
  test("verified venue: a new capacity enriches; matching address/zipcode stay unchanged", async () => {
    const client = mockSearchClient("/venues/search", {
      venues: [
        {
          id: 42,
          name: "Crescent Ballroom",
          slug: "crescent-ballroom",
          city: "Phoenix",
          state: "AZ",
          verified: true,
          address: "308 N 2nd Ave",
          zipcode: "85003",
          capacity: null, // not yet known
          social: {},
        },
      ],
    });

    const result = await checkDuplicate(client, "venue", {
      name: "Crescent Ballroom",
      city: "Phoenix",
      state: "AZ",
      address: "308 N 2nd Ave",
      zipcode: "85003",
      capacity: 550,
    });

    expect(result.action).toBe("update");
    expect(result.fields.find((f) => f.field === "capacity")?.status).toBe("new_info");
    expect(result.fields.find((f) => f.field === "capacity")?.proposed).toBe("550");
    expect(result.fields.find((f) => f.field === "address")?.status).toBe("unchanged");
    expect(result.fields.find((f) => f.field === "zipcode")?.status).toBe("unchanged");
  });

  test("verified venue: re-ingesting identical address/zipcode/capacity is a pure skip", async () => {
    const client = mockSearchClient("/venues/search", {
      venues: [
        {
          id: 42,
          name: "Crescent Ballroom",
          slug: "crescent-ballroom",
          city: "Phoenix",
          state: "AZ",
          verified: true,
          address: "308 N 2nd Ave",
          zipcode: "85003",
          capacity: 550,
          social: {},
        },
      ],
    });

    const result = await checkDuplicate(client, "venue", {
      name: "Crescent Ballroom",
      city: "Phoenix",
      state: "AZ",
      address: "308 N 2nd Ave",
      zipcode: "85003",
      capacity: 550,
    });

    expect(result.action).toBe("skip");
    expect(result.fields.filter((f) => f.status === "new_info")).toEqual([]);
  });

  test("UNVERIFIED venue: API-redacted address/zipcode are NOT falsely flagged new_info", async () => {
    // The backend redacts address/zipcode for unverified venues, so the search
    // response returns them empty even though the venue has them. The proposed
    // ingest carries an address/zipcode — without gating they'd look like new_info
    // and force a spurious UPDATE every re-ingest. They must be dropped instead.
    const client = mockSearchClient("/venues/search", {
      venues: [
        {
          id: 99,
          name: "DIY Space",
          slug: "diy-space",
          city: "Tucson",
          state: "AZ",
          verified: false,
          address: "", // redacted by the API
          zipcode: "", // redacted by the API
          capacity: 120,
          social: {},
        },
      ],
    });

    const result = await checkDuplicate(client, "venue", {
      name: "DIY Space",
      city: "Tucson",
      state: "AZ",
      address: "123 Underground St",
      zipcode: "85701",
      capacity: 120,
    });

    expect(result.action).toBe("skip");
    expect(result.fields.find((f) => f.field === "address")).toBeUndefined();
    expect(result.fields.find((f) => f.field === "zipcode")).toBeUndefined();
    // capacity is NOT redacted, so it is still compared (and here it matches).
    expect(result.fields.find((f) => f.field === "capacity")?.status).toBe("unchanged");
  });

  test("UNVERIFIED venue: a genuinely new capacity still enriches (capacity is not gated)", async () => {
    const client = mockSearchClient("/venues/search", {
      venues: [
        {
          id: 99,
          name: "DIY Space",
          slug: "diy-space",
          city: "Tucson",
          state: "AZ",
          verified: false,
          address: "",
          zipcode: "",
          capacity: null,
          social: {},
        },
      ],
    });

    const result = await checkDuplicate(client, "venue", {
      name: "DIY Space",
      city: "Tucson",
      state: "AZ",
      capacity: 120,
    });

    expect(result.action).toBe("update");
    expect(result.fields.find((f) => f.field === "capacity")?.status).toBe("new_info");
  });
});

describe("checkDuplicate — label socials + founded_year enrichment (PSY-1179)", () => {
  test("a new spotify on an existing label surfaces as new_info from the widened list response", async () => {
    const client = mockSearchClient("/labels", {
      labels: [
        {
          id: 7,
          name: "Sub Pop",
          slug: "sub-pop",
          city: "Seattle",
          state: "WA",
          website: "https://subpop.com",
          spotify: "", // not yet set in the widened list response
        },
      ],
    });

    const result = await checkDuplicate(client, "label", {
      name: "Sub Pop",
      spotify: "https://open.spotify.com/...subpop",
    });

    expect(result.action).toBe("update");
    expect(result.fields.find((f) => f.field === "spotify")?.status).toBe("new_info");
  });

  test("re-ingesting an identical founded_year + socials is a pure skip", async () => {
    const client = mockSearchClient("/labels", {
      labels: [
        {
          id: 7,
          name: "Sub Pop",
          slug: "sub-pop",
          city: "Seattle",
          state: "WA",
          founded_year: 1986,
          website: "https://subpop.com",
          instagram: "@subpop",
        },
      ],
    });

    const result = await checkDuplicate(client, "label", {
      name: "Sub Pop",
      founded_year: 1986,
      website: "https://subpop.com",
      instagram: "@subpop",
    });

    expect(result.action).toBe("skip");
    expect(result.fields.find((f) => f.field === "founded_year")?.status).toBe("unchanged");
    expect(result.fields.find((f) => f.field === "instagram")?.status).toBe("unchanged");
  });
});

// -- Symmetry guard: every compared field must be populated by the search mapper
//
// The whole bug class PSY-1171 addresses is a field that's in the comparison
// list (*_FIELDS) but NOT mapped by the search function — it then reads empty
// for every existing entity, so any proposed value looks like new_info and
// forces a spurious UPDATE on every re-ingest. This asserts the invariant
// behaviorally: a fully-populated re-ingest whose proposed values exactly match
// the existing entity must be a PURE SKIP (zero new_info). If a *_FIELDS entry
// isn't mapped by its searchX, its existing value reads empty → new_info → the
// test fails.
//
// Crucially, both sides are DERIVED from getFieldsForType() rather than
// hardcoded — so adding a field to a *_FIELDS list without mapping it in searchX
// makes this fail automatically. The existing entity sets each value at BOTH the
// top level and under nested `social`, so whichever location the mapper reads
// (links are nested; the rest are flat), it finds the value. Covers every
// type checkDuplicate matches.

const ENTITY_SEARCH: Record<
  Exclude<EntityType, "show" | "release">,
  { path: string; key: string }
> = {
  artist: { path: "/artists/search", key: "artists" },
  venue: { path: "/venues/search", key: "venues" },
  label: { path: "/labels", key: "labels" },
  festival: { path: "/festivals", key: "festivals" },
};

describe("checkDuplicate — fully-populated re-ingest is a pure skip (field-list ⊆ search mapping)", () => {
  for (const [type, cfg] of Object.entries(ENTITY_SEARCH)) {
    test(`${type}: identical values across every compared field → skip, no phantom new_info`, async () => {
      const fields = getFieldsForType(type as EntityType);
      const valueFor = (f: string) => `val-${f}`;

      // Existing entity exactly as the search response returns it: every field
      // set both top-level and under nested `social` so any mapper finds it.
      const social: Record<string, string> = {};
      const existing: Record<string, unknown> = { id: 1, slug: "fixture" };
      for (const f of fields) {
        existing[f] = valueFor(f);
        social[f] = valueFor(f);
      }
      existing.social = social;
      // A verified venue so address/zipcode — which the API redacts (and the
      // dedup gates out) for unverified venues — are actually compared here;
      // otherwise this guard wouldn't catch a missing address/zipcode mapping.
      // Harmless for non-venue types (their mappers don't read `verified`). PSY-1179.
      existing.verified = true;

      // Proposed entity carries the identical values, derived from the same list.
      const proposed: Record<string, unknown> = {};
      for (const f of fields) proposed[f] = valueFor(f);

      const client = mockSearchClient(cfg.path, { [cfg.key]: [existing] });
      const result = await checkDuplicate(client, type as keyof typeof ENTITY_SEARCH, proposed);

      expect(result.action).toBe("skip");
      expect(result.fields.filter((f) => f.status === "new_info")).toEqual([]);
    });
  }
});

test("a listed release with identical values in every compared field is a pure skip", () => {
  const row = Object.fromEntries(getFieldsForType("release").map((field) => [field, `val-${field}`]));
  const stored = releaseCandidate({ id: 1, slug: "fixture", ...row } as unknown as ReleaseRow);
  const result = matchByName("release", row, [stored]);

  expect(result).toMatchObject({ action: "skip", existingId: 1 });
  expect(result.fields.filter((f) => f.status === "new_info")).toEqual([]);
});

describe("checkDuplicate: a festival is matched by its edition", () => {
  const stored = [
    { id: 1, name: "Desert Daze", slug: "desert-daze", series_slug: "desert-daze", edition_year: 2026, start_date: "2026-10-01", end_date: "2026-10-04" },
    { id: 2, name: "Desert Daze", slug: "desert-daze-2", series_slug: "desert-daze", edition_year: 2025, start_date: "2025-10-02", end_date: "2025-10-05" },
    { id: 3, name: "Riot Fest 2026", slug: "riot-fest-2026", series_slug: "riot-fest", edition_year: 2026, start_date: "2026-09-18", end_date: "2026-09-20" },
  ];
  const match = async (overrides: Record<string, unknown>) =>
    (
      await checkDuplicate(mockSearchClient("/festivals", { festivals: stored }), "festival", {
        name: "Desert Daze", series_slug: "desert-daze", edition_year: 2026, start_date: "2026-10-01", end_date: "2026-10-04", ...overrides,
      })
    ).existingId;

  test.each([
    ["series and year pick the edition", { edition_year: 2025 }, 2],
    ["series and year match whatever the name and dates", { name: "Moon Block Party", start_date: "2026-10-02" }, 1],
    ["series and year win over the dates", { edition_year: 2025, start_date: "2026-10-01", end_date: "2026-10-04" }, 2],
    ["the same dates and a longer name match another series slug", { name: "Desert Daze Music & Arts Festival 2026", series_slug: "desert-daze-festival" }, 1],
    ["the same dates and a shorter name match another series slug", { name: "Riot Fest", series_slug: "riot", start_date: "2026-09-18", end_date: "2026-09-20" }, 3],
    ["the same dates and a longer name match another year", { name: "Desert Daze!", edition_year: 2027 }, 1],
  ] as [string, Record<string, unknown>, number][])("%s", async (_what: string, overrides: Record<string, unknown>, id: number) => {
    expect(await match(overrides)).toBe(id);
  });

  test.each([[0, 1], [1, 0]])("on the same dates the festival of that very name wins, in any stored order: %p %p", async (first: number, second: number) => {
    const dates = { start_date: "2026-06-04", end_date: "2026-06-06" };
    const twins = [
      { id: 7, name: "Primavera Sound", slug: "ps", series_slug: "ps", edition_year: 2026, ...dates },
      { id: 8, name: "Primavera Sound a la Ciutat", slug: "ps-c", series_slug: "ps-ciutat", edition_year: 2026, ...dates },
    ];
    for (const { id, name } of twins) {
      const client = mockSearchClient("/festivals", { festivals: [twins[first], twins[second]] });
      const result = await checkDuplicate(client, "festival", { name, series_slug: "other", edition_year: 2026, ...dates });
      expect(result.existingId).toBe(id);
    }
  });

  test.each([
    ["another year with the same name", { edition_year: 2024, start_date: "2024-10-10", end_date: "2024-10-13" }],
    ["another festival on the same dates", { name: "Shaky Knees", series_slug: "shaky-knees" }],
    ["a close name on other dates that year", { series_slug: "desert-daze-festival", start_date: "2026-05-01", end_date: "2026-05-03" }],
    ["a close name with only the start the same", { series_slug: "desert-daze-festival", end_date: "2026-10-03" }],
    ["a close name with only the end the same", { series_slug: "desert-daze-festival", start_date: "2026-10-02" }],
    ["another festival with the same kind of name", { name: "Punk Fest 2026", series_slug: "punk-fest", start_date: "2026-09-18", end_date: "2026-09-20" }],
    ["a name that only starts a word of the other", { name: "Desert Da", series_slug: "desert-da" }],
  ] as [string, Record<string, unknown>][])("%s is a new edition", async (_what: string, overrides: Record<string, unknown>) => {
    expect(await match(overrides)).toBeUndefined();
  });
});

// -- checkShowDuplicate reads what the API actually returns -------------------

describe("checkShowDuplicate response shape", () => {
  function client(handler: (params?: Record<string, string>) => unknown): APIClient {
    const c = Object.create(APIClient.prototype) as APIClient;
    (c as unknown as Record<string, unknown>).get = async (
      _path: string,
      params?: Record<string, string>,
    ) => handler(params);
    return c;
  }

  const existing = {
    id: 500,
    slug: "existing-show",
    event_date: "2026-09-05T01:30:00Z",
    venues: [{ id: 10, name: "Lincoln Hall" }],
    artists: [{ id: 42, name: "Wolves of Glendale" }],
  };

  test("finds the duplicate in the ENVELOPE the endpoint answers with", async () => {
    // `/shows` returns { shows, total, limit, offset }. Reading it as a bare
    // array yielded [] on every call, so this check reported "not a duplicate"
    // for every show ever put through it.
    const result = await checkShowDuplicate(
      client(() => ({ shows: [existing], total: 1, limit: 200, offset: 0 })),
      "2026-09-04",
      [10],
      [42],
      ["Wolves of Glendale"],
      "IL",
      "America/Chicago",
    );
    expect(result.isDuplicate).toBe(true);
    expect(result.existingShowId).toBe(500);
  });

  test("still reads a bare array, which is what the code always claimed", async () => {
    const result = await checkShowDuplicate(
      client(() => [existing]),
      "2026-09-04",
      [10],
      [42],
      ["Wolves of Glendale"],
      "IL",
      "America/Chicago",
    );
    expect(result.isDuplicate).toBe(true);
  });

  test("pages past a full first page to find a duplicate on the second", async () => {
    const filler = Array.from({ length: 200 }, (_, i) => ({
      id: 1000 + i,
      slug: `filler-${i}`,
      event_date: "2026-09-05T01:30:00Z",
      venues: [{ id: 99, name: "Somewhere Else" }],
      artists: [{ id: 900 + i, name: `Filler ${i}` }],
    }));

    const seen: string[] = [];
    const result = await checkShowDuplicate(
      client((params) => {
        seen.push(params?.offset ?? "none");
        return params?.offset === "0"
          ? { shows: filler }
          : { shows: [existing] };
      }),
      "2026-09-04",
      [10],
      [42],
      ["Wolves of Glendale"],
      "IL",
      "America/Chicago",
    );

    expect(result.isDuplicate).toBe(true);
    expect(seen.length).toBeGreaterThan(1);
  });
});
