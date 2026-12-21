import { describe, test, expect, mock } from "bun:test";
import {
  parseEntity,
  listStale,
  registerSource,
  recordRefresh,
  getSource,
  setRecipe,
  recordFailure,
  validateFetchKind,
  parseFetchConfig,
  normalizeFailureReason,
  staleRows,
  keepExactNumbers,
  readFetchConfigFile,
  MAX_FETCH_CONFIG_BYTES,
  MAX_FETCH_KIND_LENGTH,
  MAX_FAILURE_REASON_LENGTH,
  type SourceConfigInfo,
} from "../src/commands/sources";
import { APIClient } from "../src/lib/api";

function sample(overrides: Partial<SourceConfigInfo> = {}): SourceConfigInfo {
  return {
    id: 1,
    entity_type: "label",
    entity_id: 5,
    source_url: "https://x.com",
    last_refreshed_at: null,
    last_content_hash: null,
    consecutive_failures: 0,
    fetch_kind: null,
    fetch_config: null,
    recipe_checked_at: null,
    last_failure_reason: null,
    created_at: "2026-06-21T00:00:00Z",
    updated_at: "2026-06-21T00:00:00Z",
    ...overrides,
  };
}

function createMockClient(overrides: {
  get?: (path: string, params?: Record<string, string>) => Promise<unknown>;
  put?: (path: string, body?: unknown) => Promise<unknown>;
  post?: (path: string, body?: unknown) => Promise<unknown>;
} = {}): APIClient {
  return {
    get: overrides.get ?? mock(() => Promise.resolve({ sources: [], count: 0 })),
    put: overrides.put ?? mock(() => Promise.resolve(sample())),
    post: overrides.post ?? mock(() => Promise.resolve(sample())),
  } as unknown as APIClient;
}

describe("parseEntity", () => {
  test("accepts valid venue/label", () => {
    expect(parseEntity("venue", "7")).toEqual({ entityType: "venue", entityId: 7 });
    expect(parseEntity("label", "5")).toEqual({ entityType: "label", entityId: 5 });
  });

  test("rejects unknown entity type", () => {
    expect(() => parseEntity("artist", "1")).toThrow(/Invalid entity type/);
  });

  test("rejects non-positive / non-integer id", () => {
    expect(() => parseEntity("label", "0")).toThrow(/positive integer/);
    expect(() => parseEntity("label", "-3")).toThrow(/positive integer/);
    expect(() => parseEntity("label", "abc")).toThrow(/positive integer/);
  });
});

describe("listStale", () => {
  test("passes limit + max_failures query params", async () => {
    const getFn = mock(() => Promise.resolve({ sources: [sample()], count: 1 }));
    const client = createMockClient({ get: getFn });

    const out = await listStale(client, { limit: "10", maxFailures: "5" });

    expect(getFn).toHaveBeenCalledWith("/admin/sources", { limit: "10", max_failures: "5" });
    expect(out).toHaveLength(1);
  });

  test("omits empty params", async () => {
    const getFn = mock(() => Promise.resolve({ sources: [], count: 0 }));
    const client = createMockClient({ get: getFn });

    await listStale(client, {});

    expect(getFn).toHaveBeenCalledWith("/admin/sources", {});
  });

  test("tolerates a missing sources field", async () => {
    const client = createMockClient({ get: mock(() => Promise.resolve({})) });
    const out = await listStale(client, {});
    expect(out).toEqual([]);
  });
});

describe("registerSource", () => {
  test("PUTs entity + source_url", async () => {
    const putFn = mock(() => Promise.resolve(sample()));
    const client = createMockClient({ put: putFn });

    await registerSource(client, "label", "5", "https://sacredbonesrecords.com/pages/artists");

    expect(putFn).toHaveBeenCalledWith("/admin/sources", {
      entity_type: "label",
      entity_id: 5,
      source_url: "https://sacredbonesrecords.com/pages/artists",
    });
  });

  test("omits source_url when not provided", async () => {
    const putFn = mock(() => Promise.resolve(sample({ source_url: null })));
    const client = createMockClient({ put: putFn });

    await registerSource(client, "venue", "9");

    expect(putFn).toHaveBeenCalledWith("/admin/sources", { entity_type: "venue", entity_id: 9 });
  });

  test("rejects invalid entity type before calling the API", async () => {
    const putFn = mock(() => Promise.resolve(sample()));
    const client = createMockClient({ put: putFn });

    await expect(registerSource(client, "artist", "1")).rejects.toThrow(/Invalid entity type/);
    expect(putFn).not.toHaveBeenCalled();
  });
});

describe("recordRefresh", () => {
  test("POSTs entity + content_hash", async () => {
    const postFn = mock(() => Promise.resolve(sample()));
    const client = createMockClient({ post: postFn });

    await recordRefresh(client, "venue", "7", "deadbeef");

    expect(postFn).toHaveBeenCalledWith("/admin/sources/refresh", {
      entity_type: "venue",
      entity_id: 7,
      content_hash: "deadbeef",
    });
  });

  test("omits content_hash when not provided", async () => {
    const postFn = mock(() => Promise.resolve(sample()));
    const client = createMockClient({ post: postFn });

    await recordRefresh(client, "label", "5");

    expect(postFn).toHaveBeenCalledWith("/admin/sources/refresh", { entity_type: "label", entity_id: 5 });
  });

  test("sends the event list when given, an empty one included", async () => {
    const postFn = mock(() => Promise.resolve(sample()));
    const client = createMockClient({ post: postFn });
    const events = [{ key: "id:1", date: "2027-01-01", hash: "a".repeat(64), title: "T" }];

    await recordRefresh(client, "venue", "7", "deadbeef", events);
    await recordRefresh(client, "venue", "7", "deadbeef", []);

    expect(postFn.mock.calls).toEqual([
      ["/admin/sources/refresh", { entity_type: "venue", entity_id: 7, content_hash: "deadbeef", events }],
      ["/admin/sources/refresh", { entity_type: "venue", entity_id: 7, content_hash: "deadbeef", events: [] }],
    ] as unknown as typeof postFn.mock.calls);
  });
});

describe("validateFetchKind", () => {
  test("accepts any lower-case kind of a-z, 0-9, _ and -", () => {
    expect(validateFetchKind("some_kind-2")).toBe("some_kind-2");
    expect(validateFetchKind("a".repeat(MAX_FETCH_KIND_LENGTH))).toBe("a".repeat(MAX_FETCH_KIND_LENGTH));
  });

  test("rejects empty, upper-case, spaced, dotted and overlong kinds", () => {
    for (const kind of ["", "Upper", "has space", "a.b", "a".repeat(MAX_FETCH_KIND_LENGTH + 1)]) {
      expect(() => validateFetchKind(kind)).toThrow(/--kind/);
    }
  });
});

describe("parseFetchConfig", () => {
  test("returns the object", () => {
    expect(parseFetchConfig('{"venue_id": "abc", "rooms": {"main": 1}}')).toEqual({
      venue_id: "abc",
      rooms: { main: 1 },
    });
  });

  test("rejects JSON that is not an object", () => {
    for (const text of ["[1]", '"x"', "1", "null", "true"]) {
      expect(() => parseFetchConfig(text)).toThrow(/must hold a JSON object/);
    }
  });

  test("rejects invalid JSON without quoting it", () => {
    let message = "";
    try {
      parseFetchConfig('{"key": "secret-looking"');
    } catch (err) {
      message = (err as Error).message;
    }
    expect(message).toMatch(/not valid JSON/);
    expect(message).not.toContain("secret-looking");
  });

  test("bounds the serialized size", () => {
    const framing = JSON.stringify({ k: "" }).length;
    const atBound = JSON.stringify({ k: "x".repeat(MAX_FETCH_CONFIG_BYTES - framing) });
    expect(Buffer.byteLength(atBound)).toBe(MAX_FETCH_CONFIG_BYTES);
    expect(() => parseFetchConfig(atBound)).not.toThrow();

    const overBound = JSON.stringify({ k: "x".repeat(MAX_FETCH_CONFIG_BYTES - framing + 1) });
    expect(() => parseFetchConfig(overBound)).toThrow(/limit is 16384/);
  });

  test("measures the compact form, not the file's whitespace", () => {
    const padded = `{\n${" ".repeat(MAX_FETCH_CONFIG_BYTES)}"k": 1\n}`;
    expect(parseFetchConfig(padded)).toEqual({ k: 1 });
  });
});

describe("normalizeFailureReason", () => {
  test("trims, and treats blank as no reason", () => {
    expect(normalizeFailureReason("  HTTP 403  ")).toBe("HTTP 403");
    expect(normalizeFailureReason("   ")).toBeUndefined();
    expect(normalizeFailureReason(undefined)).toBeUndefined();
  });

  test("counts characters, not bytes", () => {
    expect(normalizeFailureReason("é".repeat(MAX_FAILURE_REASON_LENGTH))).toHaveLength(MAX_FAILURE_REASON_LENGTH);
    expect(() => normalizeFailureReason("é".repeat(MAX_FAILURE_REASON_LENGTH + 1))).toThrow(/--reason/);
  });
});

describe("getSource", () => {
  test("GETs the one source by type and id", async () => {
    const recipe = sample({ fetch_kind: "some_kind", fetch_config: { a: 1 }, recipe_checked_at: "2026-12-19T00:00:00Z" });
    const getFn = mock(() => Promise.resolve(recipe));
    const client = createMockClient({ get: getFn });

    const out = await getSource(client, "venue", "7");

    expect(getFn).toHaveBeenCalledWith("/admin/sources/venue/7", undefined, keepExactNumbers);
    expect(out.fetch_kind).toBe("some_kind");
    expect(out.fetch_config).toEqual({ a: 1 });
    // A server that does not store lists sends no last_events key, and the CLI keeps that visible.
    expect("last_events" in out).toBe(false);
  });

  test("returns the stored event list", async () => {
    const events = [{ key: "id:1", date: "2027-01-01", hash: "a".repeat(64), title: "T" }];
    const client = createMockClient({ get: mock(() => Promise.resolve({ ...sample(), last_events: events })) });
    expect((await getSource(client, "venue", "7")).last_events).toEqual(events);
  });

  test("rejects a bad entity before calling the API", async () => {
    const getFn = mock(() => Promise.resolve(sample()));
    const client = createMockClient({ get: getFn });
    await expect(getSource(client, "venue", "0")).rejects.toThrow(/positive integer/);
    expect(getFn).not.toHaveBeenCalled();
  });
});

describe("setRecipe", () => {
  test("PUTs kind and config to the recipe route", async () => {
    const putFn = mock(() => Promise.resolve(sample()));
    const client = createMockClient({ put: putFn });

    await setRecipe(client, "venue", "7", "some_kind", { venue_id: "abc" });

    expect(putFn).toHaveBeenCalledWith("/admin/sources/recipe", {
      entity_type: "venue",
      entity_id: 7,
      fetch_kind: "some_kind",
      fetch_config: { venue_id: "abc" },
    });
  });

  test("omits fetch_config when there is none", async () => {
    const putFn = mock(() => Promise.resolve(sample()));
    const client = createMockClient({ put: putFn });

    await setRecipe(client, "label", "5", "other-kind");

    expect(putFn).toHaveBeenCalledWith("/admin/sources/recipe", {
      entity_type: "label",
      entity_id: 5,
      fetch_kind: "other-kind",
    });
  });

  test("rejects a malformed kind before calling the API", async () => {
    const putFn = mock(() => Promise.resolve(sample()));
    const client = createMockClient({ put: putFn });

    await expect(setRecipe(client, "venue", "7", "Bad Kind")).rejects.toThrow(/--kind/);
    expect(putFn).not.toHaveBeenCalled();
  });
});

describe("recordFailure", () => {
  test("POSTs the trimmed reason", async () => {
    const postFn = mock(() => Promise.resolve(sample({ consecutive_failures: 1, last_failure_reason: "HTTP 403" })));
    const client = createMockClient({ post: postFn });

    const out = await recordFailure(client, "venue", "7", " HTTP 403 ");

    expect(postFn).toHaveBeenCalledWith("/admin/sources/failure", {
      entity_type: "venue",
      entity_id: 7,
      reason: "HTTP 403",
    });
    expect(out.consecutive_failures).toBe(1);
  });

  test("omits a missing or blank reason", async () => {
    const postFn = mock(() => Promise.resolve(sample()));
    const client = createMockClient({ post: postFn });

    await recordFailure(client, "label", "5");
    await recordFailure(client, "label", "5", "  ");

    expect(postFn).toHaveBeenNthCalledWith(1, "/admin/sources/failure", { entity_type: "label", entity_id: 5 });
    expect(postFn).toHaveBeenNthCalledWith(2, "/admin/sources/failure", { entity_type: "label", entity_id: 5 });
  });

  test("rejects an overlong reason before calling the API", async () => {
    const postFn = mock(() => Promise.resolve(sample()));
    const client = createMockClient({ post: postFn });

    await expect(recordFailure(client, "venue", "7", "x".repeat(MAX_FAILURE_REASON_LENGTH + 1))).rejects.toThrow(
      /--reason/,
    );
    expect(postFn).not.toHaveBeenCalled();
  });
});

describe("staleRows", () => {
  test("prints the kind and the last failure reason", () => {
    const rows = staleRows([
      sample({
        entity_type: "venue",
        entity_id: 7,
        consecutive_failures: 2,
        fetch_kind: "some_kind",
        last_failure_reason: "HTTP 403 from the calendar",
      }),
      sample({ entity_id: 8 }),
    ]);

    expect(rows[0]).toEqual(["TYPE", "ID", "LAST REFRESHED", "FAILS", "KIND", "SOURCE URL", "LAST FAILURE"]);
    expect(rows[1]).toEqual(["venue", "7", "never", "2", "some_kind", "https://x.com", "HTTP 403 from the calendar"]);
    expect(rows[2]).toEqual(["label", "8", "never", "0", "-", "https://x.com", ""]);
  });

  test("keeps terminal control characters in server text off the terminal", () => {
    const rows = staleRows([sample({ last_failure_reason: "bad\u001b[2Jreason", fetch_kind: "k\u202e" })]);
    expect(rows[1][6]).not.toContain("\u001b");
    expect(rows[1][4]).not.toContain("\u202e");
  });
});

describe("exact numbers in a fetch config", () => {
  const big = "12345678901234567890";

  test("parseFetchConfig keeps digits a double cannot hold", () => {
    const config = parseFetchConfig(`{"id": ${big}, "f": 0.1000000000000000000001, "n": 7, "e": 1e5}`);
    expect(JSON.stringify(config)).toBe(`{"id":${big},"f":0.1000000000000000000001,"n":7,"e":1e5}`);
    expect(config.n).toBe(7);
  });

  test("setRecipe sends the original digits", async () => {
    const putFn = mock(() => Promise.resolve(sample()));
    const client = createMockClient({ put: putFn });

    await setRecipe(client, "venue", "7", "some_kind", parseFetchConfig(`{"id": ${big}}`));

    const [, body] = (putFn.mock.calls[0] as unknown as [string, unknown]);
    expect(JSON.stringify(body)).toContain(`"fetch_config":{"id":${big}}`);
  });

  test("keepExactNumbers leaves ordinary numbers as numbers", () => {
    const row = JSON.parse(`{"consecutive_failures": 2, "fetch_config": {"id": ${big}}}`, keepExactNumbers as never);
    expect(row.consecutive_failures).toBe(2);
    expect(JSON.stringify(row.fetch_config)).toBe(`{"id":${big}}`);
  });
});

describe("readFetchConfigFile", () => {
  test("refuses an empty path instead of storing no config", async () => {
    await expect(readFetchConfigFile("")).rejects.toThrow(/--config-file is empty/);
    await expect(readFetchConfigFile("  ")).rejects.toThrow(/--config-file is empty/);
  });

  test("refuses a missing file", async () => {
    await expect(readFetchConfigFile("/nonexistent/dir/recipe.json")).rejects.toThrow(/not found/);
  });

  test("reads and parses an existing file", async () => {
    const path = `${process.env.TMPDIR ?? "/tmp"}/ph-sources-recipe-${process.pid}.json`;
    await Bun.write(path, '{"a": 1}');
    try {
      expect(await readFetchConfigFile(path)).toEqual({ a: 1 });
    } finally {
      await Bun.file(path).delete();
    }
  });
});

describe("getSource through a real APIClient", () => {
  test("ph sources show keeps a config id's digits end to end", async () => {
    const big = "12345678901234567890";
    const body = `{"id":1,"entity_type":"venue","entity_id":7,"source_url":null,"last_refreshed_at":null,"last_content_hash":null,"consecutive_failures":2,"fetch_kind":"k","fetch_config":{"id":${big}},"recipe_checked_at":null,"last_failure_reason":null,"created_at":"2026-12-20T00:00:00Z","updated_at":"2026-12-20T00:00:00Z"}`;
    const realFetch = globalThis.fetch;
    const seen: string[] = [];
    globalThis.fetch = (async (url: string | URL) => {
      seen.push(String(url));
      return new Response(body, { status: 200, headers: { "Content-Type": "application/json" } });
    }) as typeof fetch;
    try {
      const client = new APIClient({ url: "http://localhost:1", token: "test-token" });
      const out = await getSource(client, "venue", "7");
      expect(seen).toEqual(["http://localhost:1/admin/sources/venue/7"]);
      expect(JSON.stringify(out.fetch_config)).toBe(`{"id":${big}}`);
      expect(out.consecutive_failures).toBe(2);
    } finally {
      globalThis.fetch = realFetch;
    }
  });
});
