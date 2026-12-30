import { describe, test, expect, mock, spyOn, beforeEach, afterEach } from "bun:test";
import * as display from "../src/lib/display";
import { processBatch } from "../src/commands/batch";
import {
  submitFestivals,
  runSubmitFestival,
  parseFestivalInput,
  type FestivalResult,
} from "../src/commands/submit-festival";

// --- Mock fetch for API calls ---

type MockRoute = {
  method: string;
  pattern: RegExp;
  handler: (url: string, body?: unknown) => unknown;
};

let mockRoutes: MockRoute[] = [];
let fetchCalls: { method: string; url: string; body?: unknown }[] = [];

function addMockRoute(
  method: string,
  pattern: RegExp,
  handler: (url: string, body?: unknown) => unknown,
): void {
  mockRoutes.push({ method, pattern, handler });
}

function resetMocks(): void {
  mockRoutes = [];
  fetchCalls = [];
}

// Install global fetch mock. Globals are shared across test files, so restore
// the real fetch after every test.
const originalFetch = globalThis.fetch;

afterEach(() => {
  globalThis.fetch = originalFetch;
});

beforeEach(() => {
  resetMocks();

  globalThis.fetch = (async (
    input: string | URL | Request,
    init?: RequestInit,
  ) => {
    const url = typeof input === "string" ? input : input.toString();
    const method = init?.method || "GET";
    const body = init?.body ? JSON.parse(init.body as string) : undefined;

    fetchCalls.push({ method, url, body });

    for (const route of mockRoutes) {
      if (route.method === method && route.pattern.test(url)) {
        const responseBody = route.handler(url, body);
        return new Response(JSON.stringify(responseBody), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
    }

    // Default: 404
    return new Response(
      JSON.stringify({ message: "Not found" }),
      { status: 404 },
    );
  }) as typeof fetch;
});

const TEST_ENV = { url: "http://localhost:8080", token: "phk_test_token" };

// Helper to make a valid festival input
function validFestival(overrides: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    name: "M3F Fest 2026",
    series_slug: "m3f",
    edition_year: 2026,
    start_date: "2026-03-06",
    end_date: "2026-03-08",
    city: "Phoenix",
    state: "AZ",
    ...overrides,
  };
}

// Setup mock that returns no festival matches (for create scenarios)
function setupNoMatchMocks(): void {
  // Festival search returns empty (for duplicate check)
  addMockRoute("GET", /\/festivals(\?|$)/, () => ({
    festivals: [],
    count: 0,
  }));
}

// Setup mock that returns an existing festival (for update/skip scenarios)
function setupExistingFestivalMock(
  festival: Record<string, unknown> = {},
): void {
  const existing = {
    id: 42,
    name: "M3F Fest 2026",
    slug: "m3f-fest-2026",
    series_slug: "m3f",
    edition_year: 2026,
    start_date: "2026-03-06",
    end_date: "2026-03-08",
    city: "Phoenix",
    state: "AZ",
    ...festival,
  };

  addMockRoute("GET", /\/festivals(\?|$)/, () => ({
    festivals: [existing],
    count: 1,
  }));
}

describe("parseFestivalInput", () => {
  test("parses single festival object", () => {
    const input = JSON.stringify(validFestival());
    const result = parseFestivalInput(input);
    expect(result).toHaveLength(1);
    expect(result[0].name).toBe("M3F Fest 2026");
  });

  test("parses array of festivals", () => {
    const input = JSON.stringify([
      validFestival(),
      validFestival({ name: "Innings Festival 2026", series_slug: "innings" }),
    ]);
    const result = parseFestivalInput(input);
    expect(result).toHaveLength(2);
    expect(result[0].name).toBe("M3F Fest 2026");
    expect(result[1].name).toBe("Innings Festival 2026");
  });

  test("throws on invalid JSON", () => {
    expect(() => parseFestivalInput("not json")).toThrow();
  });
});

describe("submitFestivals", () => {
  // The batch runs artists before festivals and creates no artist for a
  // placeholder, so the lineup is what has to create the act.
  test("a lineup act named TBD with no artist yet is created and linked, once", async () => {
    let created = 0;
    addMockRoute("POST", /\/admin\/artists$/, (_url, body) => {
      created++;
      return { id: 77, name: (body as { name: string }).name };
    });
    addMockRoute("GET", /\/artists\/search/, () => ({
      artists: created ? [{ id: 77, name: "TBD", slug: "tbd" }] : [],
    }));
    setupNoMatchMocks();
    addMockRoute("POST", /\/festivals$/, () => ({ id: 100, name: "M3F Fest 2026", slug: "m3f-fest-2026" }));
    addMockRoute("POST", /\/festivals\/100\/artists$/, () => ({}));

    await processBatch(
      [
        { entity_type: "artist", name: "TBD" },
        {
          entity_type: "festival",
          ...validFestival(),
          artists: [
            { name: "TBD", day_date: "2026-03-06" },
            { name: "TBD", day_date: "2026-03-07" },
            { name: "Nobody Known Here" },
          ],
        },
      ] as any[],
      TEST_ENV,
      true,
    );

    const creates = fetchCalls.filter((c) => c.method === "POST" && /\/admin\/artists$/.test(c.url));
    expect(creates.map((c) => c.body)).toEqual([{ name: "TBD", bill_act: true }]);
    const links = fetchCalls.filter((c) => c.method === "POST" && /\/festivals\/100\/artists$/.test(c.url));
    expect(links.map((c) => (c.body as { artist_id: number }).artist_id)).toEqual([77, 77]);
  });

  test("a lineup act that cannot be created counts as a lineup error", async () => {
    setupNoMatchMocks();
    addMockRoute("GET", /\/artists\/search/, () => ({ artists: [] }));
    addMockRoute("POST", /\/festivals$/, () => ({ id: 100, name: "M3F Fest 2026", slug: "m3f-fest-2026" }));
    addMockRoute("POST", /\/admin\/artists$/, () => {
      throw new Error("refused");
    });
    const [result] = await submitFestivals(
      [{ ...validFestival(), artists: [{ name: "Unknown" }] }] as any[],
      TEST_ENV,
      true,
    );
    expect(result.artistResults?.map((r) => r.action)).toEqual(["error"]);
  });

  test("creates a single festival in dry-run mode", async () => {
    setupNoMatchMocks();

    const festivals = [validFestival()] as any[];
    const results = await submitFestivals(festivals, TEST_ENV, false);

    expect(results).toHaveLength(0);

    // Should not have called POST /festivals
    const postCalls = fetchCalls.filter(
      (c) => c.method === "POST" && /\/festivals$/.test(c.url),
    );
    expect(postCalls).toHaveLength(0);
  });

  test("creates a single festival with --confirm", async () => {
    setupNoMatchMocks();

    addMockRoute("POST", /\/festivals$/, (_url, body) => ({
      id: 99,
      name: (body as Record<string, unknown>).name,
      slug: "m3f-fest-2026",
    }));

    const festivals = [validFestival()] as any[];
    const results = await submitFestivals(festivals, TEST_ENV, true);

    expect(results).toHaveLength(1);
    expect(results[0].action).toBe("created");
    expect(results[0].id).toBe(99);
    expect(results[0].name).toBe("M3F Fest 2026");

    // Verify POST was called
    const postCalls = fetchCalls.filter(
      (c) => c.method === "POST" && /\/festivals$/.test(c.url),
    );
    expect(postCalls).toHaveLength(1);
    expect(postCalls[0].body).toMatchObject({
      name: "M3F Fest 2026",
      series_slug: "m3f",
      edition_year: 2026,
    });
  });

  test("creates a festival with artist lineup resolved by search", async () => {
    setupNoMatchMocks();

    // POST /festivals creates the festival
    addMockRoute("POST", /\/festivals$/, () => ({
      id: 100,
      name: "M3F Fest 2026",
      slug: "m3f-fest-2026",
    }));

    // GET /artists/search resolves artist names to IDs
    addMockRoute("GET", /\/artists\/search/, (url) => {
      const urlObj = new URL(url);
      const q = urlObj.searchParams.get("q") || "";
      if (q.toLowerCase().includes("khruangbin")) {
        return {
          artists: [{ id: 10, name: "Khruangbin", slug: "khruangbin" }],
        };
      }
      if (q.toLowerCase().includes("japanese breakfast")) {
        return {
          artists: [
            {
              id: 20,
              name: "Japanese Breakfast",
              slug: "japanese-breakfast",
            },
          ],
        };
      }
      return { artists: [] };
    });

    // POST /festivals/{id}/artists links artists
    addMockRoute("POST", /\/festivals\/\d+\/artists$/, () => ({
      id: 1,
    }));

    const festivals = [
      validFestival({
        lineup_order: "source",
        artists: [
          { name: "Khruangbin", billing_tier: "headliner" },
          { name: "Japanese Breakfast" },
        ],
      }),
    ] as any[];

    const results = await submitFestivals(festivals, TEST_ENV, true);

    expect(results).toHaveLength(1);
    expect(results[0].action).toBe("created");
    const createCall = fetchCalls.find(
      (c) => c.method === "POST" && /\/festivals$/.test(c.url),
    );
    expect(createCall?.body).toMatchObject({ lineup_order: "source" });
    expect(results[0].artistResults).toHaveLength(2);
    expect(results[0].artistResults![0]).toMatchObject({
      name: "Khruangbin",
      action: "linked",
      artistId: 10,
    });
    expect(results[0].artistResults![1]).toMatchObject({
      name: "Japanese Breakfast",
      action: "linked",
      artistId: 20,
    });

    // Verify artist link calls
    const artistLinkCalls = fetchCalls.filter(
      (c) => c.method === "POST" && /\/festivals\/\d+\/artists$/.test(c.url),
    );
    expect(artistLinkCalls).toHaveLength(2);
    // lineup_order "source": each act's index in the array is its position,
    // and an act with no stated level sends no billing_tier (the API stores
    // not_stated).
    expect(artistLinkCalls[0].body).toEqual({
      artist_id: 10,
      billing_tier: "headliner",
      position: 0,
    });
    expect(artistLinkCalls[1].body).toEqual({
      artist_id: 20,
      position: 1,
    });
  });

  test("an act on two days is linked once per day", async () => {
    setupNoMatchMocks();
    addMockRoute("POST", /\/festivals$/, () => ({ id: 100, name: "M3F Fest 2026", slug: "m3f-fest-2026" }));
    addMockRoute("GET", /\/artists\/search/, () => ({
      artists: [{ id: 10, name: "Khruangbin", slug: "khruangbin" }],
    }));
    addMockRoute("POST", /\/festivals\/\d+\/artists$/, () => ({ id: 1 }));

    const results = await submitFestivals(
      [
        validFestival({
          lineup_order: "source",
          artists: [
            { name: "Khruangbin", day_date: "2026-03-06" },
            { name: "Khruangbin", day_date: "2026-03-08" },
          ],
        }),
      ] as any[],
      TEST_ENV,
      true,
    );

    expect(results[0].artistResults!.map((r) => r.action)).toEqual(["linked", "linked"]);
    const bodies = fetchCalls
      .filter((c) => c.method === "POST" && /\/festivals\/\d+\/artists$/.test(c.url))
      .map((c) => c.body);
    expect(bodies).toEqual([
      { artist_id: 10, day_date: "2026-03-06", position: 0 },
      { artist_id: 10, day_date: "2026-03-08", position: 1 },
    ]);
  });

  test("a text-only act is sent by name in its place, with no artist search", async () => {
    setupNoMatchMocks();
    addMockRoute("POST", /\/festivals$/, () => ({ id: 100, name: "M3F Fest 2026", slug: "m3f-fest-2026" }));
    addMockRoute("GET", /\/artists\/search/, () => ({
      artists: [{ id: 10, name: "Khruangbin", slug: "khruangbin" }],
    }));
    addMockRoute("POST", /\/festivals\/\d+\/artists$/, () => ({ id: 1 }));

    const results = await submitFestivals(
      [
        validFestival({
          lineup_order: "source",
          artists: [
            { name: "Khruangbin" },
            { name: "Jane Doe", text_only: true, act_kind: "Comedy" },
            { name: "John Roe", text_only: true },
          ],
        }),
      ] as any[],
      TEST_ENV,
      true,
    );

    expect(results[0].artistResults!.map((r) => r.action)).toEqual(["linked", "linked", "linked"]);
    const bodies = fetchCalls
      .filter((c) => c.method === "POST" && /\/festivals\/\d+\/artists$/.test(c.url))
      .map((c) => c.body);
    expect(bodies).toEqual([
      { artist_id: 10, position: 0 },
      { act_name: "Jane Doe", act_kind: "Comedy", position: 1 },
      { act_name: "John Roe", position: 2 },
    ]);
    const searched = fetchCalls
      .filter((c) => /\/artists\/search/.test(c.url))
      .map((c) => new URL(c.url).searchParams.get("q"));
    expect(new Set(searched)).toEqual(new Set(["Khruangbin"]));
  });

  test("set-time order is sent, with each act's index as its position", async () => {
    setupNoMatchMocks();
    addMockRoute("POST", /\/festivals$/, () => ({ id: 100, name: "M3F Fest 2026", slug: "m3f-fest-2026" }));
    addMockRoute("GET", /\/artists\/search/, () => ({
      artists: [{ id: 10, name: "Khruangbin", slug: "khruangbin" }],
    }));
    addMockRoute("POST", /\/festivals\/\d+\/artists$/, () => ({ id: 1 }));

    const results = await submitFestivals(
      [
        validFestival({
          lineup_order: "set_time",
          artists: [
            { name: "Khruangbin", day_date: "2026-03-06", set_time: "18:00" },
            { name: "Khruangbin", day_date: "2026-03-08", set_time: "14:00" },
          ],
        }),
      ] as any[],
      TEST_ENV,
      true,
    );

    expect(results[0].action).toBe("created");
    const createCall = fetchCalls.find((c) => c.method === "POST" && /\/festivals$/.test(c.url));
    expect(createCall?.body).toMatchObject({ lineup_order: "set_time" });
    const bodies = fetchCalls
      .filter((c) => c.method === "POST" && /\/festivals\/\d+\/artists$/.test(c.url))
      .map((c) => c.body);
    expect(bodies).toEqual([
      { artist_id: 10, day_date: "2026-03-06", set_time: "18:00", position: 0 },
      { artist_id: 10, day_date: "2026-03-08", set_time: "14:00", position: 1 },
    ]);
  });

  test("a bad day_date stops the festival before any request", async () => {
    for (const artists of [
      [{ name: "Khruangbin", day_date: "2026-02-30" }],
      [{ name: "Khruangbin" }, { name: "khruangbin", day_date: "2026-03-06" }],
      [{ artist: "Khruangbin" }],
      [null],
    ]) {
      const results = await submitFestivals([validFestival({ artists })] as any[], TEST_ENV, true);
      expect(results[0].action).toBe("error");
      expect(results[0].error).toMatch(/day_date|needs a name/);
    }
    expect(fetchCalls.some((c) => c.method === "POST")).toBe(false);
  });

  test("without lineup_order, only explicit positions are sent", async () => {
    setupNoMatchMocks();
    addMockRoute("POST", /\/festivals$/, () => ({ id: 100, name: "M3F Fest 2026" }));
    addMockRoute("GET", /\/artists\/search/, (url) => {
      const q = new URL(url).searchParams.get("q") || "";
      return { artists: [{ id: q.length, name: q, slug: q.toLowerCase() }] };
    });
    addMockRoute("POST", /\/festivals\/\d+\/artists$/, () => ({ id: 1 }));

    const festivals = [
      validFestival({
        artists: [{ name: "Alpha" }, { name: "Bravo", position: 7 }],
      }),
    ] as any[];

    const results = await submitFestivals(festivals, TEST_ENV, true);

    expect(results[0].action).toBe("created");
    const createCall = fetchCalls.find(
      (c) => c.method === "POST" && /\/festivals$/.test(c.url),
    );
    expect(createCall?.body).not.toHaveProperty("lineup_order");
    const artistLinkCalls = fetchCalls.filter(
      (c) => c.method === "POST" && /\/festivals\/\d+\/artists$/.test(c.url),
    );
    expect(artistLinkCalls.map((c) => c.body)).toEqual([
      { artist_id: 5 },
      { artist_id: 5, position: 7 },
    ]);
  });

  test("a new edition is created beside another year's with the same name, which is left alone", async () => {
    setupExistingFestivalMock({ name: "Levitation", slug: "levitation", series_slug: "levitation" });
    addMockRoute("POST", /\/festivals$/, () => ({ id: 99, name: "Levitation", slug: "levitation-2" }));
    addMockRoute("GET", /\/artists\/search/, () => ({ artists: [{ id: 7, name: "Acid King", slug: "acid-king" }] }));
    addMockRoute("POST", /\/festivals\/\d+\/artists$/, () => ({}));

    const results = await submitFestivals(
      [
        validFestival({
          name: "Levitation", series_slug: "levitation", edition_year: 2024,
          start_date: "2024-10-31", end_date: "2024-11-03",
          website: "https://example.com/2024", artists: [{ name: "Acid King" }],
        }),
      ] as never,
      TEST_ENV,
      true,
    );

    expect(results[0].action).toBe("created");
    const writes = fetchCalls.filter((call) => call.method !== "GET").map((call) => `${call.method} ${new URL(call.url).pathname}`);
    expect(writes).toEqual(["POST /festivals", "POST /festivals/99/artists"]);
  });

  test("the preview says which edition was matched, why, and what differs", async () => {
    setupExistingFestivalMock();
    const lines: string[] = [];
    const spies = (["kv", "warn"] as const).map((name) =>
      spyOn(display, name).mockImplementation((...args: string[]) => void lines.push(args.join(": "))),
    );
    try {
      await submitFestivals([validFestival({ start_date: "2026-03-05" })] as never, TEST_ENV, false);
      await submitFestivals([validFestival({ series_slug: "m3f-fest", website: "https://example.com" })] as never, TEST_ENV, false);
    } finally {
      spies.forEach((spy) => spy.mockRestore());
    }
    expect(lines.filter((line) => !line.startsWith("Dry run"))).toEqual([
      "Stored edition: m3f 2026, 2026-03-06 to 2026-03-08 (matched by series and year)",
      'Is it the same edition? The stored one keeps start_date "2026-03-06", not "2026-03-05"',
      "Stored edition: m3f 2026, 2026-03-06 to 2026-03-08 (matched by name and dates)",
      'Is it the same edition? The stored one keeps series_slug "m3f", not "m3f-fest"',
    ]);
  });

  test("a padded series_slug is matched and stored without the spaces", async () => {
    setupExistingFestivalMock();
    const [stored] = await submitFestivals([validFestival({ series_slug: " m3f " })] as never, TEST_ENV, true);
    expect(stored.action).toBe("skipped");
    addMockRoute("POST", /\/festivals$/, () => ({ id: 99, name: "Other", slug: "other" }));
    await submitFestivals([validFestival({ name: "Other", series_slug: " other " })] as never, TEST_ENV, true);
    expect(fetchCalls.find((call) => call.method === "POST")?.body).toMatchObject({ series_slug: "other" });
  });

  test("an existing festival keeps its lineup_order and gets no index positions", async () => {
    setupExistingFestivalMock();
    addMockRoute("GET", /\/artists\/search/, () => ({
      artists: [{ id: 10, name: "Khruangbin", slug: "khruangbin" }],
    }));
    addMockRoute("POST", /\/festivals\/\d+\/artists$/, () => ({ id: 1 }));

    const festivals = [
      validFestival({ lineup_order: "source", artists: [{ name: "Khruangbin" }] }),
    ] as any[];

    const results = await submitFestivals(festivals, TEST_ENV, true);

    expect(results[0].action).toBe("skipped");
    expect(fetchCalls.filter((c) => c.method === "PUT")).toHaveLength(0);
    const artistLinkCalls = fetchCalls.filter(
      (c) => c.method === "POST" && /\/festivals\/\d+\/artists$/.test(c.url),
    );
    expect(artistLinkCalls.map((c) => c.body)).toEqual([{ artist_id: 10 }]);
  });

  test("the dry run says an existing festival's lineup_order is not applied", async () => {
    setupExistingFestivalMock();
    addMockRoute("GET", /\/artists\/search/, () => ({
      artists: [{ id: 10, name: "Khruangbin", slug: "khruangbin" }],
    }));
    const warnings: string[] = [];
    const warn = spyOn(display, "warn").mockImplementation((t: string) => {
      warnings.push(t);
    });
    try {
      const festivals = [
        validFestival({ lineup_order: "source", artists: [{ name: "Khruangbin" }] }),
      ] as any[];
      await submitFestivals(festivals, TEST_ENV, false);
    } finally {
      warn.mockRestore();
    }
    expect(warnings.some((w) => w.includes('lineup_order "source" is not applied'))).toBe(true);
    expect(fetchCalls.filter((c) => c.method === "POST")).toHaveLength(0);
  });

  describe("a lineup day outside the dates", () => {
    // The festival is 2026-03-06 to 2026-03-08, submitted and stored.
    const acts = (...days: (string | undefined)[]) =>
      days.map((day_date, i) => ({ name: `Act ${i}`, text_only: true, day_date }));
    const ALL = acts("2026-03-05", "2026-03-06", "2026-03-08", "2026-03-09", undefined);
    const warningFor = (outside: string, dates = "2026-03-06 to 2026-03-08") =>
      `  Outside the dates of "M3F Fest 2026" (${dates}), check for a typo (allowed): ${outside}`;
    const BOTH = warningFor('"Act 0" on 2026-03-05, "Act 3" on 2026-03-09');

    const dayWarnings = async (run: () => Promise<unknown>) => {
      const warn = spyOn(display, "warn").mockImplementation(() => {});
      try {
        await run();
        return warn.mock.calls.map(([t]) => t).filter((t) => t.includes("Outside the dates"));
      } finally {
        warn.mockRestore();
      }
    };
    const linkRoutes = () => {
      addMockRoute("POST", /\/festivals$/, () => ({ id: 42 }));
      addMockRoute("PUT", /\/festivals\/42$/, () => ({ id: 42 }));
      addMockRoute("POST", /\/festivals\/42\/artists$/, () => ({}));
    };
    const linkedDays = () =>
      fetchCalls
        .filter((c) => c.method === "POST" && /\/artists$/.test(c.url))
        .map((c) => (c.body as { day_date?: string }).day_date);

    const cases: [string, () => void, Record<string, unknown>][] = [
      ["new", setupNoMatchMocks, {}],
      ["stored, unchanged", setupExistingFestivalMock, {}],
      ["stored, updated", setupExistingFestivalMock, { website: "https://example.com" }],
    ];
    for (const [name, setup, extra] of cases) {
      test(`submit warns and still saves it, dry and confirmed (${name} festival)`, async () => {
        setup();
        linkRoutes();
        const json = JSON.stringify(validFestival({ ...extra, artists: ALL }));
        const exitCodeBefore = process.exitCode;
        process.exitCode = 0;
        try {
          expect(await dayWarnings(() => runSubmitFestival(json, TEST_ENV, false))).toEqual([BOTH]);
          expect(await dayWarnings(() => runSubmitFestival(json, TEST_ENV, true))).toEqual([BOTH]);
          expect(process.exitCode).toBe(0);
        } finally {
          process.exitCode = exitCodeBefore ?? 0;
        }
        expect(linkedDays()).toEqual(ALL.map((a) => a.day_date));
      });
    }

    test("batch warns, dry and confirmed, and counts no error", async () => {
      setupNoMatchMocks();
      linkRoutes();
      const items = [{ entity_type: "festival", ...validFestival({ artists: ALL }) }] as any[];
      for (const confirm of [false, true]) {
        let errors = -1;
        const warnings = await dayWarnings(async () => {
          errors = (await processBatch(items, TEST_ENV, confirm)).totalErrors;
        });
        expect(warnings).toEqual([BOTH]);
        expect(errors).toBe(0);
      }
    });

    test("does not warn for the first day, the last day or no day", async () => {
      setupNoMatchMocks();
      const festival = validFestival({ artists: acts("2026-03-06", "2026-03-08", undefined) });
      expect(await dayWarnings(() => submitFestivals([festival] as any[], TEST_ENV, false))).toEqual([]);
    });

    test("compares with the stored dates, which the submitted ones do not replace", async () => {
      setupExistingFestivalMock();
      const festival = validFestival({ start_date: "2026-03-05", end_date: "2026-03-07", artists: acts("2026-03-05", "2026-03-08") });
      expect(await dayWarnings(() => submitFestivals([festival] as any[], TEST_ENV, false))).toEqual([
        warningFor('"Act 0" on 2026-03-05'),
      ]);
    });
  });

  test("updates a festival when new info is available", async () => {
    // Existing festival has no website
    setupExistingFestivalMock({ website: "" });

    // PUT /festivals/{id} updates the festival
    addMockRoute("PUT", /\/festivals\/\d+$/, () => ({
      id: 42,
      name: "M3F Fest 2026",
    }));

    const festivals = [
      validFestival({ website: "https://m3ffest.com" }),
    ] as any[];

    const results = await submitFestivals(festivals, TEST_ENV, true);

    expect(results).toHaveLength(1);
    expect(results[0].action).toBe("updated");
    expect(results[0].id).toBe(42);

    // Verify PUT was called with only the new field
    const putCalls = fetchCalls.filter(
      (c) => c.method === "PUT" && /\/festivals\/42$/.test(c.url),
    );
    expect(putCalls).toHaveLength(1);
    expect(putCalls[0].body).toMatchObject({ website: "https://m3ffest.com" });
  });

  test("skips a festival when no new info (no artists)", async () => {
    setupExistingFestivalMock();

    const festivals = [validFestival()] as any[];
    const results = await submitFestivals(festivals, TEST_ENV, true);

    expect(results).toHaveLength(1);
    expect(results[0].action).toBe("skipped");
    expect(results[0].id).toBe(42);
    expect(results[0].artistResults).toEqual([]);
    expect(results[0].venueResults).toEqual([]);

    // Verify no PUT or POST was called (no artists/venues to link)
    const mutationCalls = fetchCalls.filter(
      (c) => c.method === "PUT" || (c.method === "POST" && /\/festivals/.test(c.url)),
    );
    expect(mutationCalls).toHaveLength(0);
  });

  test("reports validation error for missing required fields", async () => {
    const festivals = [
      { name: "Bad Festival" }, // Missing series_slug, edition_year, start_date, end_date
    ] as any[];

    const results = await submitFestivals(festivals, TEST_ENV, true);

    expect(results).toHaveLength(1);
    expect(results[0].action).toBe("error");
    expect(results[0].error).toContain("series_slug");
    expect(results[0].error).toContain("edition_year");
  });

  test("reports validation error for invalid billing tier", async () => {
    const festivals = [
      validFestival({
        artists: [{ name: "SomeArtist", billing_tier: "mega_star" }],
      }),
    ] as any[];

    const results = await submitFestivals(festivals, TEST_ENV, true);

    expect(results).toHaveLength(1);
    expect(results[0].action).toBe("error");
    expect(results[0].error).toContain("Invalid billing tier");
  });

  test("rejects the old guessed levels", async () => {
    for (const tier of ["sub_headliner", "mid_card", "undercard", "local"]) {
      const results = await submitFestivals(
        [validFestival({ artists: [{ name: "SomeArtist", billing_tier: tier }] })] as any[],
        TEST_ENV,
        true,
      );
      expect(results[0].action).toBe("error");
      expect(results[0].error).toContain("Invalid billing tier");
    }
    expect(fetchCalls).toHaveLength(0);
  });

  test("accepts not_stated, dj and host", async () => {
    setupNoMatchMocks();
    addMockRoute("GET", /\/artists\/search/, () => ({ artists: [] }));
    addMockRoute("POST", /\/festivals$/, () => ({ id: 100, name: "M3F Fest 2026" }));
    const results = await submitFestivals(
      [
        validFestival({
          artists: [
            { name: "A", billing_tier: "not_stated" },
            { name: "B", billing_tier: "dj" },
            { name: "C", billing_tier: "host" },
          ],
        }),
      ] as any[],
      TEST_ENV,
      true,
    );
    expect(results[0].action).toBe("created");
  });

  test("reports validation error for an invalid lineup_order", async () => {
    const results = await submitFestivals(
      [validFestival({ lineup_order: "poster" })] as any[],
      TEST_ENV,
      true,
    );

    expect(results).toHaveLength(1);
    expect(results[0].action).toBe("error");
    expect(results[0].error).toContain('invalid lineup_order "poster"');
    expect(fetchCalls).toHaveLength(0);
  });

  test("handles artist not found gracefully", async () => {
    setupNoMatchMocks();

    addMockRoute("POST", /\/festivals$/, () => ({
      id: 101,
      name: "Test Fest",
    }));

    // Artist search returns empty
    addMockRoute("GET", /\/artists\/search/, () => ({
      artists: [],
    }));

    const festivals = [
      validFestival({
        name: "Test Fest",
        artists: [{ name: "Unknown Band" }],
      }),
    ] as any[];

    const results = await submitFestivals(festivals, TEST_ENV, true);

    expect(results).toHaveLength(1);
    expect(results[0].action).toBe("created");
    expect(results[0].artistResults).toHaveLength(1);
    expect(results[0].artistResults![0]).toMatchObject({
      name: "Unknown Band",
      action: "not_found",
    });
  });

  test("creates festival with venues resolved by search", async () => {
    setupNoMatchMocks();

    addMockRoute("POST", /\/festivals$/, () => ({
      id: 102,
      name: "Multi Venue Fest",
    }));

    addMockRoute("GET", /\/venues\/search/, (url) => {
      const urlObj = new URL(url);
      const q = urlObj.searchParams.get("q") || "";
      if (q.toLowerCase().includes("hance park")) {
        return {
          venues: [{ id: 5, name: "Hance Park", slug: "hance-park", city: "Phoenix", state: "AZ" }],
        };
      }
      return { venues: [] };
    });

    addMockRoute("POST", /\/festivals\/\d+\/venues$/, () => ({
      id: 1,
    }));

    const festivals = [
      validFestival({
        name: "Multi Venue Fest",
        venues: [{ name: "Hance Park", is_primary: true }],
      }),
    ] as any[];

    const results = await submitFestivals(festivals, TEST_ENV, true);

    expect(results).toHaveLength(1);
    expect(results[0].action).toBe("created");
    expect(results[0].venueResults).toHaveLength(1);
    expect(results[0].venueResults![0]).toMatchObject({
      name: "Hance Park",
      action: "linked",
      venueId: 5,
    });

    const venueLinkCalls = fetchCalls.filter(
      (c) => c.method === "POST" && /\/festivals\/\d+\/venues$/.test(c.url),
    );
    expect(venueLinkCalls).toHaveLength(1);
    expect(venueLinkCalls[0].body).toMatchObject({
      venue_id: 5,
      is_primary: true,
    });
  });

  test("dry-run does not make mutation API calls", async () => {
    setupNoMatchMocks();
    addMockRoute("GET", /\/artists\/search/, () => ({ artists: [] }));

    const festivals = [
      validFestival({
        artists: [{ name: "SomeArtist", billing_tier: "headliner" }],
      }),
    ] as any[];

    const results = await submitFestivals(festivals, TEST_ENV, false);

    // Dry-run should produce no results (only skips are added in dry-run)
    // Creates/updates only happen with --confirm
    expect(results).toHaveLength(0);

    // No POST or PUT calls (only GET for duplicate check)
    const mutationCalls = fetchCalls.filter(
      (c) => c.method === "POST" || c.method === "PUT",
    );
    expect(mutationCalls).toHaveLength(0);
  });

  test("skipped festival still links artists and venues", async () => {
    setupExistingFestivalMock();

    // GET /artists/search resolves artist names
    addMockRoute("GET", /\/artists\/search/, (url) => {
      const urlObj = new URL(url);
      const q = urlObj.searchParams.get("q") || "";
      if (q.toLowerCase().includes("khruangbin")) {
        return {
          artists: [{ id: 10, name: "Khruangbin", slug: "khruangbin" }],
        };
      }
      if (q.toLowerCase().includes("japanese breakfast")) {
        return {
          artists: [
            { id: 20, name: "Japanese Breakfast", slug: "japanese-breakfast" },
          ],
        };
      }
      return { artists: [] };
    });

    // GET /venues/search resolves venue names
    addMockRoute("GET", /\/venues\/search/, (url) => {
      const urlObj = new URL(url);
      const q = urlObj.searchParams.get("q") || "";
      if (q.toLowerCase().includes("hance park")) {
        return {
          venues: [{ id: 5, name: "Hance Park", slug: "hance-park", city: "Phoenix", state: "AZ" }],
        };
      }
      return { venues: [] };
    });

    // POST /festivals/{id}/artists links artists
    addMockRoute("POST", /\/festivals\/\d+\/artists$/, () => ({ id: 1 }));

    // POST /festivals/{id}/venues links venues
    addMockRoute("POST", /\/festivals\/\d+\/venues$/, () => ({ id: 1 }));

    const festivals = [
      validFestival({
        artists: [
          { name: "Khruangbin", billing_tier: "headliner" },
          { name: "Japanese Breakfast" },
          { name: "Unknown Band", billing_tier: "not_stated" },
        ],
        venues: [{ name: "Hance Park", is_primary: true }],
      }),
    ] as any[];

    const results = await submitFestivals(festivals, TEST_ENV, true);

    expect(results).toHaveLength(1);
    expect(results[0].action).toBe("skipped");
    expect(results[0].id).toBe(42);

    // Artists should be processed
    expect(results[0].artistResults).toHaveLength(3);
    expect(results[0].artistResults![0]).toMatchObject({
      name: "Khruangbin",
      action: "linked",
      artistId: 10,
    });
    expect(results[0].artistResults![1]).toMatchObject({
      name: "Japanese Breakfast",
      action: "linked",
      artistId: 20,
    });
    expect(results[0].artistResults![2]).toMatchObject({
      name: "Unknown Band",
      action: "not_found",
    });

    // Venues should be processed
    expect(results[0].venueResults).toHaveLength(1);
    expect(results[0].venueResults![0]).toMatchObject({
      name: "Hance Park",
      action: "linked",
      venueId: 5,
    });

    // Verify artist link API calls were made
    const artistLinkCalls = fetchCalls.filter(
      (c) => c.method === "POST" && /\/festivals\/42\/artists$/.test(c.url),
    );
    expect(artistLinkCalls).toHaveLength(2); // Only 2 — Unknown Band was not found

    // Verify venue link API calls were made
    const venueLinkCalls = fetchCalls.filter(
      (c) => c.method === "POST" && /\/festivals\/42\/venues$/.test(c.url),
    );
    expect(venueLinkCalls).toHaveLength(1);
  });

  test("already-linked artists are handled gracefully (409)", async () => {
    setupExistingFestivalMock();

    // Artist search resolves the artist
    addMockRoute("GET", /\/artists\/search/, () => ({
      artists: [{ id: 10, name: "Khruangbin", slug: "khruangbin" }],
    }));

    // POST /festivals/{id}/artists returns 409 Conflict (already linked)
    mockRoutes.push({
      method: "POST",
      pattern: /\/festivals\/\d+\/artists$/,
      handler: () => {
        // This handler won't be used because we override fetch for 409
        return {};
      },
    });

    // Override: we need the POST to /festivals/{id}/artists to return 409
    // Remove the generic mock we just added and handle it in fetch directly
    mockRoutes.pop();

    globalThis.fetch = (async (
      input: string | URL | Request,
      init?: RequestInit,
    ) => {
      const url = typeof input === "string" ? input : input.toString();
      const method = init?.method || "GET";
      const body = init?.body ? JSON.parse(init.body as string) : undefined;

      fetchCalls.push({ method, url, body });

      // Return 409 for artist linking
      if (method === "POST" && /\/festivals\/\d+\/artists$/.test(url)) {
        return new Response(
          JSON.stringify({ message: "Artist already linked to festival" }),
          { status: 409, headers: { "Content-Type": "application/json" } },
        );
      }

      // Fall through to normal mock routes
      for (const route of mockRoutes) {
        if (route.method === method && route.pattern.test(url)) {
          const responseBody = route.handler(url, body);
          return new Response(JSON.stringify(responseBody), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          });
        }
      }

      return new Response(
        JSON.stringify({ message: "Not found" }),
        { status: 404 },
      );
    }) as typeof fetch;

    const festivals = [
      validFestival({
        artists: [{ name: "Khruangbin", billing_tier: "headliner" }],
      }),
    ] as any[];

    const results = await submitFestivals(festivals, TEST_ENV, true);

    expect(results).toHaveLength(1);
    expect(results[0].action).toBe("skipped");
    expect(results[0].artistResults).toHaveLength(1);
    expect(results[0].artistResults![0]).toMatchObject({
      name: "Khruangbin",
      action: "already_linked",
      artistId: 10,
    });
  });

  // The festival itself is "skipped", so only the lineup errors can fail the run.
  test("a refused lineup entry fails the submit and the batch", async () => {
    setupExistingFestivalMock();
    addMockRoute("GET", /\/artists\/search/, () => ({
      artists: [{ id: 10, name: "Khruangbin", slug: "khruangbin" }],
    }));
    // No route for the POST: the API answers it with an error.
    const festival = validFestival({ artists: [{ name: "Khruangbin", day_date: "2026-03-06" }] });

    const exitCodeBefore = process.exitCode;
    try {
      await runSubmitFestival(JSON.stringify(festival), TEST_ENV, true);
      expect(process.exitCode).toBe(1);
    } finally {
      process.exitCode = exitCodeBefore ?? 0;
    }

    const batch = await processBatch(
      [{ entity_type: "festival", ...festival }] as any[], TEST_ENV, true,
    );
    expect(batch.totalSkipped).toBe(1);
    expect(batch.totalErrors).toBe(1);
  });

  test("batch sends a text-only act by name, with no artist search", async () => {
    setupExistingFestivalMock();
    addMockRoute("GET", /\/artists\/search/, () => ({
      artists: [{ id: 10, name: "Jane Doe", slug: "jane-doe" }],
    }));
    addMockRoute("POST", /\/festivals\/\d+\/artists$/, () => ({ id: 1 }));
    const festival = validFestival({
      artists: [{ name: "Jane Doe", text_only: true, act_kind: "Comedy" }],
    });

    const batch = await processBatch(
      [{ entity_type: "festival", ...festival }] as any[], TEST_ENV, true,
    );
    expect(batch.totalErrors).toBe(0);
    expect(fetchCalls.filter((c) => /\/artists\/search/.test(c.url))).toHaveLength(0);
    expect(fetchCalls.filter((c) => c.method === "POST").map((c) => c.body)).toEqual([
      { act_name: "Jane Doe", act_kind: "Comedy" },
    ]);
  });

  test("skipped festival without artists/venues makes no mutation calls", async () => {
    setupExistingFestivalMock();

    const festivals = [validFestival()] as any[];
    const results = await submitFestivals(festivals, TEST_ENV, true);

    expect(results).toHaveLength(1);
    expect(results[0].action).toBe("skipped");
    expect(results[0].id).toBe(42);
    expect(results[0].artistResults).toEqual([]);
    expect(results[0].venueResults).toEqual([]);

    // No POST or PUT calls (only GET for duplicate check)
    const mutationCalls = fetchCalls.filter(
      (c) => c.method === "POST" || c.method === "PUT",
    );
    expect(mutationCalls).toHaveLength(0);
  });

  test("processes multiple festivals in one batch", async () => {
    setupNoMatchMocks();

    addMockRoute("POST", /\/festivals$/, (_url, body) => {
      const name = (body as Record<string, unknown>).name;
      return {
        id: name === "Fest A" ? 200 : 201,
        name,
      };
    });

    const festivals = [
      validFestival({ name: "Fest A", series_slug: "fest-a" }),
      validFestival({ name: "Fest B", series_slug: "fest-b" }),
    ] as any[];

    const results = await submitFestivals(festivals, TEST_ENV, true);

    expect(results).toHaveLength(2);
    expect(results[0].action).toBe("created");
    expect(results[0].name).toBe("Fest A");
    expect(results[1].action).toBe("created");
    expect(results[1].name).toBe("Fest B");
  });
});
