import { describe, test, expect, beforeEach, afterEach, spyOn } from "bun:test";
import * as display from "../src/lib/display";
import {
  linkArtistsToFestival,
  unlinkArtistFromFestival,
  parseArtistInput,
  resolveFestival,
  resolveArtistId,
  getFestivalArtists,
  type ArtistLinkResult,
  type ArtistUnlinkResult,
} from "../src/commands/festival";

// --- Mock fetch for API calls ---

type MockRoute = {
  method: string;
  pattern: RegExp;
  handler: (url: string, body?: unknown) => { status?: number; body: unknown };
};

let mockRoutes: MockRoute[] = [];
let fetchCalls: { method: string; url: string; body?: unknown }[] = [];

function addMockRoute(
  method: string,
  pattern: RegExp,
  handler: (url: string, body?: unknown) => unknown,
): void {
  mockRoutes.push({
    method,
    pattern,
    handler: (url, body) => ({ status: 200, body: handler(url, body) }),
  });
}

function addMockRouteWithStatus(
  method: string,
  pattern: RegExp,
  status: number,
  handler: (url: string, body?: unknown) => unknown,
): void {
  mockRoutes.push({
    method,
    pattern,
    handler: (url, body) => ({ status, body: handler(url, body) }),
  });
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
        const response = route.handler(url, body);
        return new Response(JSON.stringify(response.body), {
          status: response.status ?? 200,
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

// --- Helper to set up a festival that can be resolved ---
function setupFestivalMock(festival?: Record<string, unknown>): void {
  const defaultFestival = {
    id: 42,
    name: "Viva PHX 2026",
    slug: "viva-phx-2026",
    series_slug: "viva-phx",
    edition_year: 2026,
    ...festival,
  };

  addMockRoute("GET", /\/festivals\/[^/]+$/, () => defaultFestival);
}

// --- Helper to set up artist search ---
function setupArtistSearchMock(
  artists: Record<string, { id: number; name: string; slug: string }>,
): void {
  addMockRoute("GET", /\/artists\/search/, (url) => {
    const urlObj = new URL(url);
    const q = (urlObj.searchParams.get("q") || "").toLowerCase();
    for (const [key, artist] of Object.entries(artists)) {
      if (q.includes(key.toLowerCase()) || key.toLowerCase().includes(q)) {
        return { artists: [artist] };
      }
    }
    return { artists: [] };
  });
}

// --- Helper to set up festival artist listing ---
function setupFestivalArtistsMock(
  artists: Array<{ id: number; artist_id: number | null; artist_name: string; text_only?: boolean; day_date?: string | null }>,
): void {
  addMockRoute("GET", /\/festivals\/\d+\/artists$/, () => ({
    artists,
    count: artists.length,
  }));
}

/** Paths of the DELETE requests made so far, in order. */
function deletedPaths(): string[] {
  return fetchCalls
    .filter((c) => c.method === "DELETE")
    .map((c) => new URL(c.url).pathname);
}

describe("parseArtistInput", () => {
  test("parses array of artist objects", () => {
    const input = JSON.stringify([
      { name: "Pavement", billing_tier: "headliner" },
      { name: "Yo La Tengo" },
    ]);
    const result = parseArtistInput(input);
    expect(result).toHaveLength(2);
    expect(result[0].name).toBe("Pavement");
    expect(result[0].billing_tier).toBe("headliner");
    expect(result[1].name).toBe("Yo La Tengo");
  });

  test("wraps a single object in array", () => {
    const input = JSON.stringify({ name: "Pavement" });
    const result = parseArtistInput(input);
    expect(result).toHaveLength(1);
    expect(result[0].name).toBe("Pavement");
  });

  test("throws on invalid JSON", () => {
    expect(() => parseArtistInput("not json")).toThrow();
  });

  test("handles all optional fields", () => {
    const input = JSON.stringify([{
      name: "Khruangbin",
      billing_tier: "headliner",
      position: 0,
      day_date: "2026-03-07",
      stage: "Main Stage",
      set_time: "21:00:00",
    }]);
    const result = parseArtistInput(input);
    expect(result[0]).toMatchObject({
      name: "Khruangbin",
      billing_tier: "headliner",
      position: 0,
      day_date: "2026-03-07",
      stage: "Main Stage",
      set_time: "21:00:00",
    });
  });
});

describe("resolveFestival", () => {
  test("resolves festival by slug", async () => {
    setupFestivalMock();
    const { APIClient } = await import("../src/lib/api");
    const client = new APIClient(TEST_ENV);
    const result = await resolveFestival(client, "viva-phx-2026");
    expect(result).toMatchObject({ id: 42, name: "Viva PHX 2026", slug: "viva-phx-2026" });
  });

  test("returns null for unknown festival", async () => {
    // No mock set up — will get 404
    const { APIClient } = await import("../src/lib/api");
    const client = new APIClient(TEST_ENV);
    const result = await resolveFestival(client, "unknown-fest");
    expect(result).toBeNull();
  });
});

describe("resolveArtistId", () => {
  test("resolves exact match", async () => {
    setupArtistSearchMock({
      "Pavement": { id: 10, name: "Pavement", slug: "pavement" },
    });
    const { APIClient } = await import("../src/lib/api");
    const client = new APIClient(TEST_ENV);
    const result = await resolveArtistId(client, "Pavement");
    expect(result).toEqual({ id: 10, name: "Pavement", confidence: 1.0 });
  });

  test("returns null for no match", async () => {
    addMockRoute("GET", /\/artists\/search/, () => ({ artists: [] }));
    const { APIClient } = await import("../src/lib/api");
    const client = new APIClient(TEST_ENV);
    const result = await resolveArtistId(client, "Nonexistent Band");
    expect(result).toBeNull();
  });
});

describe("linkArtistsToFestival", () => {
  test("links artists in dry-run mode (no mutations)", async () => {
    setupFestivalMock();
    setupArtistSearchMock({
      "Pavement": { id: 10, name: "Pavement", slug: "pavement" },
    });

    const artists = [{ name: "Pavement", billing_tier: "headliner" }];
    const results = await linkArtistsToFestival("viva-phx-2026", artists, TEST_ENV, {
      confirm: false,
      replace: false,
    });

    // Dry-run returns empty results
    expect(results).toHaveLength(0);

    // No POST or DELETE calls should have been made
    const mutationCalls = fetchCalls.filter(
      (c) => c.method === "POST" || c.method === "DELETE",
    );
    expect(mutationCalls).toHaveLength(0);
  });

  test("warns only about acts with no set time and no position in a set-time lineup", async () => {
    setupArtistSearchMock({
      "Pavement": { id: 10, name: "Pavement", slug: "pavement" },
    });
    setupFestivalArtistsMock([]);
    let order = "set_time";
    addMockRoute("GET", /\/festivals\/[^/]+$/, () => ({
      id: 42, name: "Viva PHX 2026", slug: "viva-phx-2026", lineup_order: order,
    }));
    const warned = async (
      artist: { name: string; position?: number; set_time?: string },
      { replace = false, others = [] as { name: string; set_time?: string }[] } = {},
    ) => {
      const warnings: string[] = [];
      const warn = spyOn(display, "warn").mockImplementation((t: string) => {
        warnings.push(t);
      });
      try {
        await linkArtistsToFestival("viva-phx-2026", [artist, ...others], TEST_ENV, { confirm: false, replace });
      } finally {
        warn.mockRestore();
      }
      return warnings.some((w) => /is ordered by set time.*listed last: Pavement$/.test(w));
    };

    expect(await warned({ name: "Pavement" })).toBe(true);
    expect(await warned({ name: "Pavement", position: 0 })).toBe(false);
    expect(await warned({ name: "Pavement", set_time: "19:00" })).toBe(false);
    expect(await warned({ name: "Pavement" }, { replace: true })).toBe(false);
    const timed = [{ name: "Jane Doe", text_only: true, set_time: "19:00" }];
    expect(await warned({ name: "Pavement" }, { others: timed })).toBe(true);
    expect(await warned({ name: "Pavement" }, { replace: true, others: timed })).toBe(true);
    order = "source";
    expect(await warned({ name: "Pavement" })).toBe(false);
  });

  test("warns about a set time with no day in a festival of several days", async () => {
    setupArtistSearchMock({});
    setupFestivalArtistsMock([]);
    let end = "2026-03-08";
    addMockRoute("GET", /\/festivals\/[^/]+$/, () => ({
      id: 42, name: "Viva PHX 2026", slug: "viva-phx-2026", lineup_order: "set_time",
      start_date: "2026-03-07", end_date: end,
    }));
    const warned = async (day_date?: string) => {
      const warn = spyOn(display, "warn").mockImplementation(() => {});
      try {
        const act = { name: "Jane Doe", text_only: true, set_time: "19:00", day_date };
        await linkArtistsToFestival("viva-phx-2026", [act], TEST_ENV, { confirm: false, replace: true });
        return warn.mock.calls.some(([t]) => /no day_date.*: Jane Doe$/.test(t));
      } finally {
        warn.mockRestore();
      }
    };
    expect(await warned()).toBe(true);
    expect(await warned("2026-03-07")).toBe(false);
    end = "2026-03-07";
    expect(await warned()).toBe(false);
  });

  describe("a day outside the stored dates", () => {
    const DATES = { start_date: "2026-03-07", end_date: "2026-03-08" };
    const run = async (
      dates: Record<string, string>,
      days: (string | undefined)[],
      { confirm = false, replace = false } = {},
    ) => {
      setupFestivalMock(dates);
      setupFestivalArtistsMock([]);
      addMockRoute("POST", /\/festivals\/42\/artists$/, () => ({}));
      const acts = days.map((day_date, i) => ({ name: `Act ${i}`, text_only: true, day_date }));
      const warn = spyOn(display, "warn").mockImplementation(() => {});
      try {
        const results = await linkArtistsToFestival("viva-phx-2026", acts, TEST_ENV, { confirm, replace });
        return { results, warnings: warn.mock.calls.map(([t]) => t).filter((t) => t.startsWith("Outside the dates")) };
      } finally {
        warn.mockRestore();
      }
    };

    test("warns in the dry run and the confirmed run, and is still linked", async () => {
      const expected = [
        'Outside the dates of "Viva PHX 2026" (2026-03-07 to 2026-03-08), check for a typo (allowed): ' +
          '"Act 0" on 2026-03-06, "Act 3" on 2026-03-09',
      ];
      const days = ["2026-03-06", "2026-03-07", "2026-03-08", "2026-03-09", undefined];
      const dry = await run(DATES, days);
      expect(dry.warnings).toEqual(expected);
      expect(dry.results).toEqual([]);
      for (const replace of [false, true]) {
        const confirmed = await run(DATES, days, { confirm: true, replace });
        expect(confirmed.warnings).toEqual(expected);
        expect(confirmed.results.map((r) => r.action)).toEqual(days.map(() => "linked"));
      }
    });

    test("does not warn for the edge days, for no day, or when the dates are not known", async () => {
      expect((await run(DATES, ["2026-03-07", "2026-03-08", undefined])).warnings).toEqual([]);
      resetMocks();
      expect((await run({}, ["2026-03-06"])).warnings).toEqual([]);
    });
  });

  test("links artists with --confirm", async () => {
    setupFestivalMock();
    setupArtistSearchMock({
      "Pavement": { id: 10, name: "Pavement", slug: "pavement" },
      "Yo La Tengo": { id: 20, name: "Yo La Tengo", slug: "yo-la-tengo" },
    });

    // POST to link artists
    addMockRoute("POST", /\/festivals\/42\/artists$/, () => ({ id: 1 }));

    const artists = [
      { name: "Pavement", billing_tier: "headliner" },
      { name: "Yo La Tengo", billing_tier: "not_stated" },
    ];
    const results = await linkArtistsToFestival("viva-phx-2026", artists, TEST_ENV, {
      confirm: true,
      replace: false,
    });

    expect(results).toHaveLength(2);
    expect(results[0]).toMatchObject({
      name: "Pavement",
      action: "linked",
      artistId: 10,
    });
    expect(results[1]).toMatchObject({
      name: "Yo La Tengo",
      action: "linked",
      artistId: 20,
    });

    // Verify POST calls
    const postCalls = fetchCalls.filter(
      (c) => c.method === "POST" && /\/festivals\/42\/artists$/.test(c.url),
    );
    expect(postCalls).toHaveLength(2);
    expect(postCalls[0].body).toMatchObject({
      artist_id: 10,
      billing_tier: "headliner",
    });
    expect(postCalls[1].body).toMatchObject({
      artist_id: 20,
      billing_tier: "not_stated",
    });
  });

  test("lists a text-only act by name without looking up an artist", async () => {
    setupFestivalMock();
    setupArtistSearchMock({ "Jane Doe": { id: 10, name: "Jane Doe", slug: "jane-doe" } });
    setupFestivalArtistsMock([
      { id: 901, artist_id: 10, artist_name: "Jane Doe", text_only: false },
      { id: 950, artist_id: null, artist_name: "John Roe", text_only: true },
    ]);
    addMockRoute("DELETE", /\/festivals\/42\/lineup\/\d+$/, () => ({}));
    addMockRoute("POST", /\/festivals\/42\/artists$/, () => ({ id: 1 }));

    const results = await linkArtistsToFestival(
      "viva-phx-2026",
      [{ name: "Jane Doe", text_only: true, act_kind: "Comedy", day_date: "2026-04-10" }],
      TEST_ENV,
      { confirm: true, replace: true },
    );

    expect(results).toEqual([{ name: "Jane Doe", action: "linked", artistId: undefined }]);
    expect(deletedPaths()).toEqual(["/festivals/42/lineup/901", "/festivals/42/lineup/950"]);
    expect(fetchCalls.filter((c) => /\/artists\/search/.test(c.url))).toHaveLength(0);
    expect(fetchCalls.find((c) => c.method === "POST")!.body).toEqual({
      act_name: "Jane Doe",
      act_kind: "Comedy",
      day_date: "2026-04-10",
    });
  });

  test("replace removes nothing when the API does not know text-only acts", async () => {
    setupFestivalMock();
    setupFestivalArtistsMock([{ id: 901, artist_id: 10, artist_name: "Jane Doe" }]);
    addMockRoute("DELETE", /\/festivals\/42\/lineup\/\d+$/, () => ({}));

    const results = await linkArtistsToFestival(
      "viva-phx-2026",
      [{ name: "Jane Doe", text_only: true }],
      TEST_ENV,
      { confirm: true, replace: true },
    );
    expect(results[0].action).toBe("error");
    expect(fetchCalls.filter((c) => c.method !== "GET")).toHaveLength(0);
  });

  test("lists a text-only act with a placeholder name without creating an artist", async () => {
    setupFestivalMock();
    addMockRoute("POST", /\/festivals\/42\/artists$/, () => ({ id: 1 }));

    const results = await linkArtistsToFestival(
      "viva-phx-2026",
      [{ name: "TBA", text_only: true }],
      TEST_ENV,
      { confirm: true, replace: false },
    );

    expect(results[0].action).toBe("linked");
    const posts = fetchCalls.filter((c) => c.method === "POST");
    expect(posts.map((c) => c.body)).toEqual([{ act_name: "TBA" }]);
  });

  test("creates a placeholder act once, links it on each day, and previews the create", async () => {
    setupFestivalMock();
    let created = false;
    addMockRoute("GET", /\/artists\/search/, () => ({
      artists: created ? [{ id: 77, name: "TBD", slug: "tbd" }] : [],
    }));
    addMockRoute("POST", /\/admin\/artists$/, () => {
      created = true;
      return { id: 77, name: "TBD" };
    });
    addMockRoute("POST", /\/festivals\/42\/artists$/, () => ({ id: 1 }));
    const posts = (path: RegExp) => fetchCalls.filter((c) => c.method === "POST" && path.test(c.url));
    const lineup = [
      { name: "TBD", day_date: "2026-03-06" },
      { name: "TBD", day_date: "2026-03-07" },
    ];

    await linkArtistsToFestival("viva-phx-2026", lineup, TEST_ENV, { confirm: false, replace: false });
    expect(posts(/./)).toHaveLength(0);

    const results = await linkArtistsToFestival("viva-phx-2026", lineup, TEST_ENV, {
      confirm: true,
      replace: false,
    });
    expect(results.map((r) => [r.action, r.artistId])).toEqual([
      ["linked", 77],
      ["linked", 77],
    ]);
    expect(posts(/\/admin\/artists$/).map((c) => c.body)).toEqual([{ name: "TBD", bill_act: true }]);
  });

  test("handles artist not found gracefully", async () => {
    setupFestivalMock();
    addMockRoute("GET", /\/artists\/search/, () => ({ artists: [] }));

    const artists = [{ name: "Unknown Band" }];
    const results = await linkArtistsToFestival("viva-phx-2026", artists, TEST_ENV, {
      confirm: true,
      replace: false,
    });

    expect(results).toHaveLength(1);
    expect(results[0]).toMatchObject({
      name: "Unknown Band",
      action: "not_found",
    });
  });

  test("handles 409 already linked gracefully", async () => {
    setupFestivalMock();
    setupArtistSearchMock({
      "Pavement": { id: 10, name: "Pavement", slug: "pavement" },
    });

    // POST returns 409
    addMockRouteWithStatus("POST", /\/festivals\/42\/artists$/, 409, () => ({
      message: "Artist already linked to festival",
    }));

    const artists = [{ name: "Pavement" }];
    const results = await linkArtistsToFestival("viva-phx-2026", artists, TEST_ENV, {
      confirm: true,
      replace: false,
    });

    expect(results).toHaveLength(1);
    expect(results[0]).toMatchObject({
      name: "Pavement",
      action: "already_linked",
      artistId: 10,
    });
  });

  test("an unknown festival is an error", async () => {
    // No festival mock — will get 404
    const artists = [{ name: "Pavement" }];
    const results = await linkArtistsToFestival("unknown-fest", artists, TEST_ENV, {
      confirm: true,
      replace: false,
    });

    expect(results).toMatchObject([{ action: "error", error: expect.stringContaining("not found") }]);
  });

  test("an invalid billing tier is an error", async () => {
    setupFestivalMock();

    const artists = [{ name: "Pavement", billing_tier: "mega_star" }];
    const results = await linkArtistsToFestival("viva-phx-2026", artists, TEST_ENV, {
      confirm: true,
      replace: false,
    });

    expect(results).toMatchObject([{ action: "error", error: expect.stringContaining("invalid billing_tier") }]);
  });

  test("an old guessed level is an error", async () => {
    setupFestivalMock();

    const artists = [{ name: "Pavement", billing_tier: "sub_headliner" }];
    const results = await linkArtistsToFestival("viva-phx-2026", artists, TEST_ENV, {
      confirm: true,
      replace: false,
    });

    expect(results).toMatchObject([{ action: "error", error: expect.stringContaining("invalid billing_tier") }]);
    expect(fetchCalls.filter((c) => c.method === "POST")).toHaveLength(0);
  });

  test("replace mode removes existing artists first", async () => {
    setupFestivalMock();

    // Existing artists on the festival
    setupFestivalArtistsMock([
      { id: 901, artist_id: 5, artist_name: "Old Artist", day_date: "2026-04-10" },
      { id: 902, artist_id: 5, artist_name: "Old Artist", day_date: "2026-04-12" },
      { id: 903, artist_id: 6, artist_name: "Another Old" },
    ]);

    setupArtistSearchMock({
      "Pavement": { id: 10, name: "Pavement", slug: "pavement" },
    });

    // DELETE to remove existing artists
    addMockRoute("DELETE", /\/festivals\/42\/lineup\/\d+$/, () => ({}));

    // POST to link new artists
    addMockRoute("POST", /\/festivals\/42\/artists$/, () => ({ id: 1 }));

    const artists = [{ name: "Pavement", billing_tier: "headliner" }];
    const results = await linkArtistsToFestival("viva-phx-2026", artists, TEST_ENV, {
      confirm: true,
      replace: true,
    });

    expect(results).toHaveLength(1);
    expect(results[0]).toMatchObject({
      name: "Pavement",
      action: "linked",
      artistId: 10,
    });

    // Every existing entry goes, by its own id: both of Old Artist's days.
    expect(deletedPaths()).toEqual([
      "/festivals/42/lineup/901",
      "/festivals/42/lineup/902",
      "/festivals/42/lineup/903",
    ]);

    // Verify POST call was made for new artist
    const postCalls = fetchCalls.filter(
      (c) => c.method === "POST" && /\/festivals\/42\/artists$/.test(c.url),
    );
    expect(postCalls).toHaveLength(1);
  });

  test("replace mode removes nothing when a day is not a date", async () => {
    setupFestivalMock();
    setupFestivalArtistsMock([
      { id: 901, artist_id: 10, artist_name: "Pavement", day_date: "2026-04-10" },
    ]);

    const results = await linkArtistsToFestival(
      "viva-phx-2026", [{ name: "Pavement", day_date: "2026-04-31" }], TEST_ENV,
      { confirm: true, replace: true },
    );
    expect(results.map((r) => r.action)).toEqual(["error"]);
    expect(fetchCalls.some((c) => c.method === "DELETE")).toBe(false);
  });

  test("replace mode removes nothing when two spellings are one act with and without a day", async () => {
    setupFestivalMock();
    setupFestivalArtistsMock([
      { id: 901, artist_id: 10, artist_name: "Pavement", day_date: "2026-04-10" },
    ]);
    setupArtistSearchMock({
      "Pavement": { id: 10, name: "Pavement", slug: "pavement" },
    });

    const results = await linkArtistsToFestival(
      "viva-phx-2026", [{ name: "Pavement", day_date: "2026-04-10" }, { name: "Pavements" }],
      TEST_ENV, { confirm: true, replace: true },
    );
    expect(results.map((r) => r.action)).toEqual(["error"]);
    expect(fetchCalls.some((c) => c.method === "DELETE")).toBe(false);
  });

  test("a refused day is an error, not already linked", async () => {
    setupFestivalMock();
    setupArtistSearchMock({
      "Pavement": { id: 10, name: "Pavement", slug: "pavement" },
    });
    addMockRouteWithStatus("POST", /\/festivals\/42\/artists$/, 422, () => ({
      message: "artist already in festival lineup with no day: set the day on that entry first",
    }));

    const results = await linkArtistsToFestival(
      "viva-phx-2026", [{ name: "Pavement", day_date: "2026-04-10" }], TEST_ENV,
      { confirm: true, replace: false },
    );
    expect(results).toHaveLength(1);
    expect(results[0].action).toBe("error");
    expect(results[0].error).toContain("set the day on that entry first");
  });

  test("replace mode links nothing when the lineup cannot be read", async () => {
    setupFestivalMock();
    addMockRouteWithStatus("GET", /\/festivals\/42\/artists$/, 500, () => ({
      message: "Internal server error",
    }));
    setupArtistSearchMock({
      "Pavement": { id: 10, name: "Pavement", slug: "pavement" },
    });

    const results = await linkArtistsToFestival(
      "viva-phx-2026", [{ name: "Pavement" }], TEST_ENV, { confirm: true, replace: true },
    );
    expect(results.map((r) => r.action)).toEqual(["error"]);
    expect(fetchCalls.some((c) => c.method === "POST")).toBe(false);
  });

  test("replace mode links nothing when a removal fails", async () => {
    setupFestivalMock();
    setupFestivalArtistsMock([
      { id: 901, artist_id: 10, artist_name: "Pavement", day_date: "2026-04-10" },
    ]);
    setupArtistSearchMock({
      "Pavement": { id: 10, name: "Pavement", slug: "pavement" },
    });
    addMockRouteWithStatus("DELETE", /\/lineup\/901$/, 500, () => ({
      message: "Internal server error",
    }));

    const results = await linkArtistsToFestival(
      "viva-phx-2026", [{ name: "Pavement", day_date: "2026-04-12" }], TEST_ENV,
      { confirm: true, replace: true },
    );
    expect(results.map((r) => r.action)).toEqual(["error"]);
    expect(fetchCalls.some((c) => c.method === "POST")).toBe(false);
  });

  test("replace mode with no existing artists still links new ones", async () => {
    setupFestivalMock();

    // No existing artists
    setupFestivalArtistsMock([]);

    setupArtistSearchMock({
      "Pavement": { id: 10, name: "Pavement", slug: "pavement" },
    });

    addMockRoute("POST", /\/festivals\/42\/artists$/, () => ({ id: 1 }));

    const artists = [{ name: "Pavement" }];
    const results = await linkArtistsToFestival("viva-phx-2026", artists, TEST_ENV, {
      confirm: true,
      replace: true,
    });

    expect(results).toHaveLength(1);
    expect(results[0]).toMatchObject({
      name: "Pavement",
      action: "linked",
    });

    // No DELETE calls (no existing artists)
    const deleteCalls = fetchCalls.filter((c) => c.method === "DELETE");
    expect(deleteCalls).toHaveLength(0);
  });

  test("links an artist once per day it played", async () => {
    setupFestivalMock();
    setupArtistSearchMock({
      "Phish": { id: 10, name: "Phish", slug: "phish" },
    });
    addMockRoute("POST", /\/festivals\/42\/artists$/, () => ({ id: 1 }));

    const results = await linkArtistsToFestival(
      "viva-phx-2026",
      [
        { name: "Phish", day_date: "2026-04-10" },
        { name: "Phish", day_date: "2026-04-12" },
      ],
      TEST_ENV,
      { confirm: true, replace: false },
    );

    expect(results.map((r) => r.action)).toEqual(["linked", "linked"]);
    expect(
      fetchCalls.filter((c) => c.method === "POST").map((c) => c.body),
    ).toEqual([
      { artist_id: 10, day_date: "2026-04-10" },
      { artist_id: 10, day_date: "2026-04-12" },
    ]);
  });

  test("passes all optional fields to POST body", async () => {
    setupFestivalMock();
    setupArtistSearchMock({
      "Khruangbin": { id: 10, name: "Khruangbin", slug: "khruangbin" },
    });
    addMockRoute("POST", /\/festivals\/42\/artists$/, () => ({ id: 1 }));

    const artists = [{
      name: "Khruangbin",
      billing_tier: "headliner",
      position: 0,
      day_date: "2026-03-07",
      stage: "Main Stage",
      set_time: "21:00:00",
    }];
    await linkArtistsToFestival("viva-phx-2026", artists, TEST_ENV, {
      confirm: true,
      replace: false,
    });

    const postCalls = fetchCalls.filter(
      (c) => c.method === "POST" && /\/festivals\/42\/artists$/.test(c.url),
    );
    expect(postCalls).toHaveLength(1);
    expect(postCalls[0].body).toMatchObject({
      artist_id: 10,
      billing_tier: "headliner",
      position: 0,
      day_date: "2026-03-07",
      stage: "Main Stage",
      set_time: "21:00:00",
    });
  });
});

describe("unlinkArtistFromFestival", () => {
  const PAVEMENT_TWO_DAYS = [
    { id: 901, artist_id: 10, artist_name: "Pavement", day_date: "2026-04-10" },
    { id: 902, artist_id: 10, artist_name: "Pavement", day_date: "2026-04-12" },
    { id: 10, artist_id: 77, artist_name: "Entry id equal to Pavement's artist id" },
  ];

  test("unlinks artist by name in dry-run mode (no mutations)", async () => {
    setupFestivalMock();
    setupArtistSearchMock({
      "Pavement": { id: 10, name: "Pavement", slug: "pavement" },
    });
    setupFestivalArtistsMock(PAVEMENT_TWO_DAYS);

    const result = await unlinkArtistFromFestival("viva-phx-2026", "Pavement", TEST_ENV, false);

    // Dry-run still returns the planned action
    expect(result.action).toBe("unlinked");
    expect(result.artistId).toBe(10);

    // No DELETE calls should have been made
    const deleteCalls = fetchCalls.filter((c) => c.method === "DELETE");
    expect(deleteCalls).toHaveLength(0);
  });

  test("unlinks artist by name with --confirm", async () => {
    setupFestivalMock();
    setupArtistSearchMock({
      "Pavement": { id: 10, name: "Pavement", slug: "pavement" },
    });
    setupFestivalArtistsMock(PAVEMENT_TWO_DAYS);
    addMockRoute("DELETE", /\/festivals\/42\/lineup\/\d+$/, () => ({}));

    const result = await unlinkArtistFromFestival("viva-phx-2026", "Pavement", TEST_ENV, true);

    expect(result).toMatchObject({
      name: "Pavement",
      action: "unlinked",
      artistId: 10,
    });

    expect(deletedPaths()).toEqual([
      "/festivals/42/lineup/901",
      "/festivals/42/lineup/902",
    ]);
  });

  test("--day unlinks only that day", async () => {
    setupFestivalMock();
    setupFestivalArtistsMock(PAVEMENT_TWO_DAYS);
    addMockRoute("DELETE", /\/festivals\/42\/lineup\/\d+$/, () => ({}));

    const result = await unlinkArtistFromFestival("viva-phx-2026", "10", TEST_ENV, true, "2026-04-12");
    expect(result.action).toBe("unlinked");
    expect(deletedPaths()).toEqual(["/festivals/42/lineup/902"]);

    const missed = await unlinkArtistFromFestival("viva-phx-2026", "10", TEST_ENV, true, "2026-04-11");
    expect(missed.action).toBe("not_found");
    expect(deletedPaths()).toHaveLength(1);
  });

  test("an empty or malformed --day removes nothing", async () => {
    setupFestivalMock();
    setupFestivalArtistsMock(PAVEMENT_TWO_DAYS);
    addMockRoute("DELETE", /\/festivals\/42\/lineup\/\d+$/, () => ({}));

    for (const day of ["", "April 12"]) {
      const result = await unlinkArtistFromFestival("viva-phx-2026", "10", TEST_ENV, true, day);
      expect(result.action).toBe("error");
    }
    expect(deletedPaths()).toHaveLength(0);
  });

  test("reports an error when the lineup cannot be read", async () => {
    setupFestivalMock();
    addMockRouteWithStatus("GET", /\/festivals\/42\/artists$/, 500, () => ({
      message: "Internal server error",
    }));

    const result = await unlinkArtistFromFestival("viva-phx-2026", "10", TEST_ENV, true);
    expect(result.action).toBe("error");
    expect(deletedPaths()).toHaveLength(0);
  });

  test("unlinks artist by numeric ID", async () => {
    setupFestivalMock();
    setupFestivalArtistsMock([{ id: 500, artist_id: 99, artist_name: "Numeric" }]);
    addMockRoute("DELETE", /\/festivals\/42\/lineup\/500$/, () => ({}));

    const result = await unlinkArtistFromFestival("viva-phx-2026", "99", TEST_ENV, true);

    expect(result).toMatchObject({
      name: "99",
      action: "unlinked",
      artistId: 99,
    });
  });

  test("an unknown festival is an error", async () => {
    // No festival mock — 404
    const result = await unlinkArtistFromFestival("unknown-fest", "Pavement", TEST_ENV, true);
    expect(result).toMatchObject({ action: "error", error: expect.stringContaining("not found") });
  });

  test("an unknown artist is an error", async () => {
    setupFestivalMock();
    addMockRoute("GET", /\/artists\/search/, () => ({ artists: [] }));
    setupFestivalArtistsMock(PAVEMENT_TWO_DAYS);

    const result = await unlinkArtistFromFestival("viva-phx-2026", "Unknown Band", TEST_ENV, true);
    expect(result).toMatchObject({ action: "error", error: expect.stringContaining("not found") });
    expect(deletedPaths()).toHaveLength(0);
  });

  test("a text-only act's exact name wins over a near match in the artist search", async () => {
    setupFestivalMock();
    setupArtistSearchMock({ "Pavements": { id: 10, name: "Pavement", slug: "pavement" } });
    setupFestivalArtistsMock([
      ...PAVEMENT_TWO_DAYS,
      { id: 950, artist_id: null, artist_name: "Pavements", text_only: true, day_date: "2026-04-10" },
    ]);
    addMockRoute("DELETE", /\/festivals\/42\/lineup\/\d+$/, () => ({}));

    const result = await unlinkArtistFromFestival("viva-phx-2026", "pavements", TEST_ENV, true);
    expect(result).toEqual({ name: "pavements", action: "unlinked", artistId: undefined });
    expect(deletedPaths()).toEqual(["/festivals/42/lineup/950"]);

    // Pavement plays this day and the text-only act does not: nothing goes.
    const missed = await unlinkArtistFromFestival("viva-phx-2026", "pavements", TEST_ENV, true, "2026-04-12");
    expect(missed.action).toBe("not_found");
    expect(deletedPaths()).toHaveLength(1);
  });

  test("a name both a linked artist and a text-only act have removes the artist", async () => {
    setupFestivalMock();
    setupArtistSearchMock({ "Pavement": { id: 10, name: "Pavement", slug: "pavement" } });
    setupFestivalArtistsMock([
      { id: 901, artist_id: 10, artist_name: "Pavement" },
      { id: 950, artist_id: null, artist_name: "Pavement", text_only: true },
    ]);
    addMockRoute("DELETE", /\/festivals\/42\/lineup\/\d+$/, () => ({}));

    await unlinkArtistFromFestival("viva-phx-2026", "Pavement", TEST_ENV, true);
    expect(deletedPaths()).toEqual(["/festivals/42/lineup/901"]);
  });

  test("--day picks the text-only act when the linked artist of that name plays another day", async () => {
    setupFestivalMock();
    setupArtistSearchMock({ "Pavement": { id: 10, name: "Pavement", slug: "pavement" } });
    setupFestivalArtistsMock([
      { id: 901, artist_id: 10, artist_name: "Pavement", day_date: "2026-04-10" },
      { id: 950, artist_id: null, artist_name: "Pavement", text_only: true, day_date: "2026-04-12" },
    ]);
    addMockRoute("DELETE", /\/festivals\/42\/lineup\/\d+$/, () => ({}));

    await unlinkArtistFromFestival("viva-phx-2026", "Pavement", TEST_ENV, true, "2026-04-12");
    expect(deletedPaths()).toEqual(["/festivals/42/lineup/950"]);
  });

  test("returns not_found when the artist is not linked to the festival", async () => {
    setupFestivalMock();
    setupArtistSearchMock({
      "Pavement": { id: 10, name: "Pavement", slug: "pavement" },
    });
    setupFestivalArtistsMock([]);

    const result = await unlinkArtistFromFestival("viva-phx-2026", "Pavement", TEST_ENV, true);

    expect(result).toMatchObject({
      name: "Pavement",
      action: "not_found",
      artistId: 10,
    });
  });

  test("handles API error gracefully", async () => {
    setupFestivalMock();
    setupArtistSearchMock({
      "Pavement": { id: 10, name: "Pavement", slug: "pavement" },
    });
    setupFestivalArtistsMock(PAVEMENT_TWO_DAYS);
    addMockRouteWithStatus("DELETE", /\/festivals\/42\/lineup\/901$/, 500, () => ({
      message: "Internal server error",
    }));

    const result = await unlinkArtistFromFestival("viva-phx-2026", "Pavement", TEST_ENV, true);

    expect(result.action).toBe("error");
    expect(result.error).toBeDefined();
  });
});
