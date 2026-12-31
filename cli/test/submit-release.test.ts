import { describe, test, expect, mock, beforeEach, afterEach } from "bun:test";
import {
  parseReleaseInput,
  planReleases,
  submitReleases,
  displayPreview,
  linkReleaseLabels,
  type SubmitResult,
} from "../src/commands/submit-release";
import { APIClient } from "../src/lib/api";
import { LabelRules } from "../src/lib/labels";

// -- Helpers --

/** Run `fn` and return what it wrote to stderr (display.* writes there). */
async function captureStderr<T>(
  fn: () => Promise<T>,
): Promise<{ result: T; output: string }> {
  const orig = process.stderr.write;
  const chunks: string[] = [];
  process.stderr.write = ((s: string) => {
    chunks.push(s);
    return true;
  }) as typeof process.stderr.write;
  try {
    const result = await fn();
    return { result, output: chunks.join("") };
  } finally {
    process.stderr.write = orig;
  }
}

/** Create a mock APIClient that returns controlled responses. */
function createMockClient(
  responses: Record<string, unknown>,
): APIClient {
  const client = new APIClient({ url: "http://test.local", token: "phk_test" });

  // Override get/post/put with mock implementations
  client.get = mock(async (path: string, params?: Record<string, string>) => {
    // Artist search
    if (path === "/artists/search" && params?.q) {
      const key = `artist:${params.q}`;
      if (responses[key]) return responses[key];
      return { artists: [] };
    }
    // Release search 
    if (path === "/releases/search") {
      if (responses["releases:search"]) return responses["releases:search"];
      return { releases: [] };
    }
    const detail = /^\/releases\/(\d+)$/.exec(path);
    if (detail) {
      const { releases } = responses["releases:search"] as { releases: Array<{ id: number }> };
      return releases.find((release) => release.id === Number(detail[1]));
    }
    return {};
  }) as typeof client.get;

  client.post = mock(async (path: string, body?: unknown) => {
    if (responses["post:error"]) throw new Error(responses["post:error"] as string);
    return responses["post:result"] || { id: 1, title: "created" };
  }) as typeof client.post;

  client.put = mock(async (path: string, body?: unknown) => {
    if (responses["put:error"]) throw new Error(responses["put:error"] as string);
    return responses["put:result"] || { id: 1, title: "updated" };
  }) as typeof client.put;

  return client;
}

// -- Tests --

describe("parseReleaseInput", () => {
  test("parses a single release object", () => {
    const input = JSON.stringify({
      title: "Nunsexmonkrock",
      artists: [{ name: "Nina Hagen Band" }],
    });
    const releases = parseReleaseInput(input);
    expect(releases).toHaveLength(1);
    expect(releases[0].title).toBe("Nunsexmonkrock");
  });

  test("parses an array of releases", () => {
    const input = JSON.stringify([
      { title: "Album A", artists: [{ name: "Artist A" }] },
      { title: "Album B", artists: [{ name: "Artist B" }] },
    ]);
    const releases = parseReleaseInput(input);
    expect(releases).toHaveLength(2);
    expect(releases[0].title).toBe("Album A");
    expect(releases[1].title).toBe("Album B");
  });

  test("throws on invalid JSON", () => {
    expect(() => parseReleaseInput("not json")).toThrow();
  });
});

describe("planReleases", () => {
  test("a placeholder credit resolves to no artist, exact or by the first search result", async () => {
    const client = createMockClient({
      "artist:Various Artists": {
        artists: [{ id: 2727, name: "Various Artists", slug: "various-artists" }],
      },
      "artist:Unknown": {
        artists: [{ id: 5, name: "Unknown Mortal Orchestra", slug: "unknown-mortal-orchestra" }],
      },
      "artist:Untitled Band": {
        artists: [
          { id: 8598, name: "Untitled", slug: "untitled" },
          { id: 6, name: "Untitled Band", slug: "untitled-band" },
        ],
      },
      "artist:Untitled Ensemble": {
        artists: [{ id: 8598, name: "Untitled", slug: "untitled" }],
      },
    });

    const [action] = await planReleases(client, [
      {
        title: "A Compilation",
        artists: [
          { name: "Various Artists" },
          { name: "Unknown" },
          { name: "Untitled Band" },
          { name: "Untitled Ensemble" },
        ],
      },
    ]);

    expect(action.resolvedArtists.map((a) => a.artist_id)).toEqual([6]);
    expect(action.unresolvedArtists).toEqual(["Various Artists", "Unknown", "Untitled Ensemble"]);
  });

  test("plans a create when no duplicate found", async () => {
    const client = createMockClient({
      "artist:Nina Hagen Band": {
        artists: [{ id: 42, name: "Nina Hagen Band", slug: "nina-hagen-band" }],
      },
      "releases:search": { releases: [] },
    });

    const actions = await planReleases(client, [
      {
        title: "Nunsexmonkrock",
        release_type: "lp",
        release_year: 1982,
        artists: [{ name: "Nina Hagen Band" }],
        external_links: [{ platform: "bandcamp", url: "https://example.com" }],
      },
    ]);

    expect(actions).toHaveLength(1);
    expect(actions[0].action).toBe("create");
    expect(actions[0].resolvedArtists).toHaveLength(1);
    expect(actions[0].resolvedArtists[0].artist_id).toBe(42);
    expect(actions[0].resolvedArtists[0].name).toBe("Nina Hagen Band");
    expect(actions[0].unresolvedArtists).toHaveLength(0);
  });

  test("plans an update when duplicate exists with new info", async () => {
    const client = createMockClient({
      "artist:Radiohead": {
        artists: [{ id: 1, name: "Radiohead", slug: "radiohead" }],
      },
      "releases:search": {
        releases: [
          {
            id: 10,
            title: "OK Computer",
            slug: "ok-computer",
            artists: [{ id: 1, name: "Radiohead" }],
            release_type: "lp",
            release_year: null,
            description: "",
          },
        ],
      },
    });

    const actions = await planReleases(client, [
      {
        title: "OK Computer",
        release_type: "lp",
        release_year: 1997,
        artists: [{ name: "Radiohead" }],
      },
    ]);

    expect(actions).toHaveLength(1);
    expect(actions[0].action).toBe("update");
    expect(actions[0].dupCheck.existingId).toBe(10);
    expect(actions[0].dupCheck.existingName).toBe("OK Computer");
    // release_year should be identified as new_info
    const yearField = actions[0].dupCheck.fields.find(
      (f) => f.field === "release_year",
    );
    expect(yearField?.status).toBe("new_info");
  });

  test("plans a skip when duplicate is already complete", async () => {
    const client = createMockClient({
      "artist:Radiohead": {
        artists: [{ id: 1, name: "Radiohead", slug: "radiohead" }],
      },
      "releases:search": {
        releases: [
          {
            id: 10,
            title: "OK Computer",
            slug: "ok-computer",
            artists: [{ id: 1, name: "Radiohead" }],
            release_type: "lp",
            release_year: 1997,
            release_date: "1997-05-21",
            description: "",
          },
        ],
      },
    });

    const actions = await planReleases(client, [
      {
        title: "OK Computer",
        release_type: "lp",
        release_year: 1997,
        artists: [{ name: "Radiohead" }],
      },
    ]);

    expect(actions).toHaveLength(1);
    expect(actions[0].action).toBe("skip");
    expect(actions[0].dupCheck.existingId).toBe(10);
  });

  test("validation error skips the release", async () => {
    const client = createMockClient({});

    const actions = await planReleases(client, [
      {
        title: "",
        artists: [],
      } as any,
    ]);

    expect(actions).toHaveLength(1);
    expect(actions[0].action).toBe("skip");
    expect(actions[0].validationErrors).toBeDefined();
    expect(actions[0].validationErrors!.length).toBeGreaterThan(0);
    expect(
      actions[0].validationErrors!.some((e) => e.includes("title")),
    ).toBe(true);
  });

  test("resolves artists by name", async () => {
    const client = createMockClient({
      "artist:Deerhunter": {
        artists: [{ id: 5, name: "Deerhunter", slug: "deerhunter" }],
      },
      "artist:Atlas Sound": {
        artists: [{ id: 6, name: "Atlas Sound", slug: "atlas-sound" }],
      },
      "releases:search": { releases: [] },
    });

    const actions = await planReleases(client, [
      {
        title: "Halcyon Digest",
        release_type: "lp",
        release_year: 2010,
        artists: [
          { name: "Deerhunter" },
          { name: "Atlas Sound", role: "featured" },
        ],
      },
    ]);

    expect(actions).toHaveLength(1);
    expect(actions[0].resolvedArtists).toHaveLength(2);
    expect(actions[0].resolvedArtists[0].artist_id).toBe(5);
    expect(actions[0].resolvedArtists[0].role).toBe("main");
    expect(actions[0].resolvedArtists[1].artist_id).toBe(6);
    expect(actions[0].resolvedArtists[1].role).toBe("featured");
  });

  test("warns on unresolved artists", async () => {
    const client = createMockClient({
      "releases:search": { releases: [] },
    });

    const actions = await planReleases(client, [
      {
        title: "Unknown Album",
        artists: [{ name: "Nonexistent Band" }],
      },
    ]);

    expect(actions).toHaveLength(1);
    expect(actions[0].action).toBe("create");
    expect(actions[0].unresolvedArtists).toEqual(["Nonexistent Band"]);
    expect(actions[0].resolvedArtists).toHaveLength(0);
  });

  test("normalizes string artist array to objects", async () => {
    const client = createMockClient({
      "artist:Sonic Youth": {
        artists: [{ id: 3, name: "Sonic Youth", slug: "sonic-youth" }],
      },
      "releases:search": { releases: [] },
    });

    const actions = await planReleases(client, [
      {
        title: "Daydream Nation",
        artists: ["Sonic Youth"] as any,
      },
    ]);

    expect(actions).toHaveLength(1);
    expect(actions[0].resolvedArtists).toHaveLength(1);
    expect(actions[0].resolvedArtists[0].artist_id).toBe(3);
    expect(actions[0].resolvedArtists[0].role).toBe("main");
  });

  describe("labels that are not labels", () => {
    const plan = (release: object, rules?: LabelRules) =>
      planReleases(
        createMockClient({ "artist:The Pixel Grip": { artists: [{ id: 9, name: "Pixel Grip", slug: "pg" }] } }),
        [{ title: "Some Release", artists: [{ name: "Some Artist" }], ...release }],
        undefined,
        rules,
      );

    test.each([
      ["a placeholder", { labels: ["3245973 Records DK"] }, "distributor placeholder"],
      ["the credited name", { labels: ["some artist"] }, "name of an artist on this entry"],
    ])("leaves off a label that is %s and still plans the release", async (_what: string, release: object, reason: string) => {
      const { result } = await captureStderr(() => plan(release));
      expect(result[0]).toMatchObject({ action: "create", release: { labels: [] } });
      expect(result[0].labelNotes).toEqual([expect.stringContaining(reason)]);
    });

    test("keeps the other labels, and leaves the catalog number off", async () => {
      const { result } = await captureStderr(() =>
        plan({ labels: ["Some Artist", "Sub Pop"], catalog_number: "SP1" }),
      );
      expect(result[0].release.labels).toEqual([{ name: "Sub Pop", source_url: "" }]);
      expect(result[0].release.catalog_number).toBeUndefined();
      expect(result[0].labelNotes?.[1]).toContain('Catalog number "SP1" left off');
    });

    test("keeps a label named after an artist the credit only loosely matched", async () => {
      const { result } = await captureStderr(() =>
        plan({ labels: ["Pixel Grip"], artists: [{ name: "The Pixel Grip" }] }),
      );
      expect(result[0].resolvedArtists[0].name).toBe("Pixel Grip");
      expect(result[0].release.labels).toEqual(["Pixel Grip"]);
    });

    test("keeps an allowed label and a real label, catalog number included", async () => {
      const { result } = await captureStderr(() =>
        plan({ labels: ["Some Artist"], catalog_number: "SA1" }, new LabelRules(["Some Artist"])),
      );
      expect(result[0].release).toMatchObject({ labels: ["Some Artist"], catalog_number: "SA1" });
      expect(result[0].labelNotes).toEqual([]);
    });
  });
});

describe("submitReleases", () => {
  let origFetch: typeof globalThis.fetch;

  beforeEach(() => {
    origFetch = globalThis.fetch;
  });

  function mockFetch(responses: Record<string, unknown>) {
    globalThis.fetch = (async (url: string | URL | Request) => {
      const urlStr = typeof url === "string" ? url : url instanceof URL ? url.toString() : url.url;

      // Release search/list for duplicate checking
      if (urlStr.includes("/releases")) {
        return new Response(JSON.stringify(responses["releases"] || { releases: [] }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      // Artist search for resolution
      if (urlStr.includes("/artists/search")) {
        return new Response(JSON.stringify(responses["artists"] || { artists: [] }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      return new Response("{}", { status: 200 });
    }) as typeof globalThis.fetch;
  }

  function restoreFetch() {
    globalThis.fetch = origFetch;
  }

  test("dry-run does not make API calls for create/update", async () => {
    const origWrite = process.stderr.write;
    process.stderr.write = (() => true) as typeof process.stderr.write;
    mockFetch({});

    try {
      const result = await submitReleases(
        JSON.stringify({
          title: "Nunsexmonkrock",
          release_type: "lp",
          release_year: 1982,
          artists: [{ name: "Nina Hagen Band" }],
        }),
        { url: "http://test.local", token: "phk_test" },
        false,
      );

      // In dry-run, created/updated should be 0
      expect(result.created).toBe(0);
      expect(result.updated).toBe(0);
    } finally {
      process.stderr.write = origWrite;
      restoreFetch();
    }
  });

  test("create path threads catalog_number through to the label-link POST", async () => {
    const origWrite = process.stderr.write;
    process.stderr.write = (() => true) as typeof process.stderr.write;

    const calls: Array<{ method: string; url: string; body: unknown }> = [];
    const json = (data: unknown) =>
      new Response(JSON.stringify(data), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });

    globalThis.fetch = (async (url: string | URL | Request, init?: RequestInit) => {
      const urlStr =
        typeof url === "string" ? url : url instanceof URL ? url.toString() : url.url;
      const method = (init?.method || "GET").toUpperCase();
      const body = init?.body ? JSON.parse(init.body as string) : undefined;
      calls.push({ method, url: urlStr, body });

      if (urlStr.includes("/artists/search")) {
        return json({ artists: [{ id: 42, name: "Nina Hagen Band", slug: "nina-hagen-band" }] });
      }
      if (urlStr.includes("/labels/search")) {
        return json({ labels: [{ id: 4, name: "Creation Records", slug: "creation-records" }] });
      }
      if (urlStr.includes("/admin/labels/")) {
        return json({ success: true });
      }
      // Release dup-check (GET) → no match; release create (POST) → new id
      if (urlStr.includes("/releases")) {
        return method === "POST" ? json({ release: { id: 555 } }) : json({ releases: [] });
      }
      return json({});
    }) as typeof globalThis.fetch;

    try {
      const result = await submitReleases(
        JSON.stringify({
          title: "Nunsexmonkrock",
          release_type: "lp",
          artists: [{ name: "Nina Hagen Band" }],
          labels: ["Creation Records"],
          catalog_number: "CRE001",
        }),
        { url: "http://test.local", token: "phk_test" },
        true,
      );

      expect(result.created).toBe(1);
      const link = calls.find(
        (c) => c.method === "POST" && /\/admin\/labels\/4\/releases$/.test(c.url),
      );
      expect(link).toBeDefined();
      expect(link!.body).toMatchObject({ release_id: 555, catalog_number: "CRE001" });
    } finally {
      process.stderr.write = origWrite;
      restoreFetch();
    }
  });

  test("skip path (backfill) threads catalog_number to the label-link POST", async () => {
    // The literal AC: re-ingesting an existing discography to backfill numbers.
    // Every release already exists → routes to SKIP, where the link still runs.
    const origWrite = process.stderr.write;
    process.stderr.write = (() => true) as typeof process.stderr.write;

    const calls: Array<{ method: string; url: string; body: unknown }> = [];
    const json = (data: unknown) =>
      new Response(JSON.stringify(data), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });

    globalThis.fetch = (async (url: string | URL | Request, init?: RequestInit) => {
      const urlStr =
        typeof url === "string" ? url : url instanceof URL ? url.toString() : url.url;
      const method = (init?.method || "GET").toUpperCase();
      const body = init?.body ? JSON.parse(init.body as string) : undefined;
      calls.push({ method, url: urlStr, body });

      if (urlStr.includes("/artists/search")) {
        return json({ artists: [{ id: 42, name: "Radiohead", slug: "radiohead" }] });
      }
      if (urlStr.includes("/labels/search")) {
        return json({ labels: [{ id: 4, name: "Creation Records", slug: "creation-records" }] });
      }
      if (urlStr.includes("/admin/labels/")) {
        return json({ success: true });
      }
      // Dup-check finds an already-complete release → action = skip
      if (urlStr.includes("/releases")) {
        const stored = {
          id: 10,
          title: "OK Computer",
          slug: "ok-computer",
          artists: [{ id: 42, name: "Radiohead" }],
          release_type: "lp",
          release_year: 1997,
          release_date: "1997-05-21",
          description: "",
        };
        return json(/\/releases\/10$/.test(urlStr) ? stored : { releases: [stored] });
      }
      return json({});
    }) as typeof globalThis.fetch;

    try {
      const result = await submitReleases(
        JSON.stringify({
          title: "OK Computer",
          release_type: "lp",
          release_year: 1997,
          release_date: "1997-05-21",
          artists: [{ name: "Radiohead" }],
          labels: [{ name: "Creation Records", source_url: "https://creation-records.com/discography/" }],
          catalog_number: "CRE001",
        }),
        { url: "http://test.local", token: "phk_test" },
        true,
      );

      expect(result.skipped).toBe(1);
      const link = calls.find(
        (c) => c.method === "POST" && /\/admin\/labels\/4\/releases$/.test(c.url),
      );
      expect(link).toBeDefined();
      expect(link!.body).toMatchObject({ release_id: 10, catalog_number: "CRE001" });
    } finally {
      process.stderr.write = origWrite;
      restoreFetch();
    }
  });

  test("batch --overwrite-catalog sends overwrite_catalog_number on the skip-path link POST", async () => {
    const origWrite = process.stderr.write;
    process.stderr.write = (() => true) as typeof process.stderr.write;

    const calls: Array<{ method: string; url: string; body: unknown }> = [];
    const json = (data: unknown) =>
      new Response(JSON.stringify(data), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });

    globalThis.fetch = (async (url: string | URL | Request, init?: RequestInit) => {
      const urlStr =
        typeof url === "string" ? url : url instanceof URL ? url.toString() : url.url;
      const method = (init?.method || "GET").toUpperCase();
      const body = init?.body ? JSON.parse(init.body as string) : undefined;
      calls.push({ method, url: urlStr, body });

      if (urlStr.includes("/artists/search")) {
        return json({ artists: [{ id: 42, name: "Radiohead", slug: "radiohead" }] });
      }
      if (urlStr.includes("/labels/search")) {
        return json({ labels: [{ id: 4, name: "Creation Records", slug: "creation-records" }] });
      }
      if (urlStr.includes("/admin/labels/")) {
        return json({ success: true });
      }
      if (urlStr.includes("/releases")) {
        const stored = {
          id: 10,
          title: "OK Computer",
          slug: "ok-computer",
          artists: [{ id: 42, name: "Radiohead" }],
          release_type: "lp",
          release_year: 1997,
          release_date: "1997-05-21",
        };
        return json(/\/releases\/10$/.test(urlStr) ? stored : { releases: [stored] });
      }
      return json({});
    }) as typeof globalThis.fetch;

    try {
      const result = await submitReleases(
        JSON.stringify({
          title: "OK Computer",
          release_type: "lp",
          release_year: 1997,
          release_date: "1997-05-21",
          artists: [{ name: "Radiohead" }],
          labels: [{ name: "Creation Records", source_url: "https://creation-records.com/discography/" }],
          catalog_number: "CRE042",
        }),
        { url: "http://test.local", token: "phk_test" },
        true, // confirm
        true, // overwriteCatalog (batch-wide flag)
      );

      expect(result.skipped).toBe(1);
      const link = calls.find(
        (c) => c.method === "POST" && /\/admin\/labels\/4\/releases$/.test(c.url),
      );
      expect(link).toBeDefined();
      expect(link!.body).toMatchObject({
        release_id: 10,
        catalog_number: "CRE042",
        overwrite_catalog_number: true,
      });
    } finally {
      process.stderr.write = origWrite;
      restoreFetch();
    }
  });

  test("per-item overwrite_catalog_number field sets overwrite without the batch flag", async () => {
    const origWrite = process.stderr.write;
    process.stderr.write = (() => true) as typeof process.stderr.write;

    const calls: Array<{ method: string; url: string; body: unknown }> = [];
    const json = (data: unknown) =>
      new Response(JSON.stringify(data), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });

    globalThis.fetch = (async (url: string | URL | Request, init?: RequestInit) => {
      const urlStr =
        typeof url === "string" ? url : url instanceof URL ? url.toString() : url.url;
      const method = (init?.method || "GET").toUpperCase();
      const body = init?.body ? JSON.parse(init.body as string) : undefined;
      calls.push({ method, url: urlStr, body });

      if (urlStr.includes("/artists/search")) {
        return json({ artists: [{ id: 42, name: "Radiohead", slug: "radiohead" }] });
      }
      if (urlStr.includes("/labels/search")) {
        return json({ labels: [{ id: 4, name: "Creation Records", slug: "creation-records" }] });
      }
      if (urlStr.includes("/admin/labels/")) {
        return json({ success: true });
      }
      if (urlStr.includes("/releases")) {
        const stored = {
          id: 10,
          title: "OK Computer",
          slug: "ok-computer",
          artists: [{ id: 42, name: "Radiohead" }],
          release_type: "lp",
          release_year: 1997,
          release_date: "1997-05-21",
        };
        return json(/\/releases\/10$/.test(urlStr) ? stored : { releases: [stored] });
      }
      return json({});
    }) as typeof globalThis.fetch;

    try {
      const result = await submitReleases(
        JSON.stringify({
          title: "OK Computer",
          release_type: "lp",
          release_year: 1997,
          release_date: "1997-05-21",
          artists: [{ name: "Radiohead" }],
          labels: [{ name: "Creation Records", source_url: "https://creation-records.com/discography/" }],
          catalog_number: "CRE042",
          overwrite_catalog_number: true,
        }),
        { url: "http://test.local", token: "phk_test" },
        true, // confirm; NO batch flag — per-item field alone opts in
      );

      expect(result.skipped).toBe(1);
      const link = calls.find(
        (c) => c.method === "POST" && /\/admin\/labels\/4\/releases$/.test(c.url),
      );
      expect(link).toBeDefined();
      expect(link!.body).toMatchObject({
        release_id: 10,
        catalog_number: "CRE042",
        overwrite_catalog_number: true,
      });
    } finally {
      process.stderr.write = origWrite;
      restoreFetch();
    }
  });

  test("returns error count for invalid JSON", async () => {
    const origWrite = process.stderr.write;
    process.stderr.write = (() => true) as typeof process.stderr.write;

    try {
      const result = await submitReleases(
        "not valid json",
        { url: "http://test.local", token: "phk_test" },
        false,
      );

      expect(result.errors).toBe(1);
      expect(result.created).toBe(0);
    } finally {
      process.stderr.write = origWrite;
    }
  });

  test("returns empty result for empty array", async () => {
    const origWrite = process.stderr.write;
    process.stderr.write = (() => true) as typeof process.stderr.write;

    try {
      const result = await submitReleases(
        "[]",
        { url: "http://test.local", token: "phk_test" },
        false,
      );

      expect(result.created).toBe(0);
      expect(result.updated).toBe(0);
      expect(result.skipped).toBe(0);
      expect(result.errors).toBe(0);
    } finally {
      process.stderr.write = origWrite;
    }
  });
});

describe("a release credited only to placeholders", () => {
  interface StoredRelease {
    id: number;
    title: string;
    slug: string;
    release_type?: string;
    release_year?: number;
    release_date?: string;
    description?: string;
    artists: Array<{ id: number; name: string }>;
    labels: Array<{ name: string; catalog_number?: string }>;
  }

  const env = { url: "http://test.local", token: "phk_test" };
  const LABELS = ["Sub Pop", "K Records"];
  const SAMPLER = {
    title: "Label Sampler",
    release_year: 1995,
    artists: ["Various Artists"],
    labels: ["Sub Pop"],
  };

  let origFetch: typeof globalThis.fetch;
  let stored: StoredRelease[];
  let writes: Array<{ method: string; path: string; body: Record<string, unknown> }>;
  let listFails: boolean;

  /** A catalog that keeps what is written to it, so a second run sees the first. */
  beforeEach(() => {
    origFetch = globalThis.fetch;
    stored = [];
    writes = [];
    listFails = false;
    const json = (body: unknown, status = 200) =>
      new Response(JSON.stringify(body), {
        status,
        headers: { "Content-Type": "application/json" },
      });

    globalThis.fetch = (async (input: string | URL | Request, init?: RequestInit) => {
      const url = new URL(input instanceof Request ? input.url : input);
      const method = init?.method ?? "GET";
      const param = (name: string) => url.searchParams.get(name) ?? "";
      const byTitle = (q: string) =>
        stored.filter((r) => r.title.toLowerCase().includes(q.toLowerCase()));

      if (method !== "GET") {
        const body = JSON.parse(String(init?.body));
        writes.push({ method, path: url.pathname, body });
        if (url.pathname === "/releases") {
          const release = { ...body, id: 100 + stored.length, slug: "s", artists: [], labels: [] };
          stored.push(release);
          return json(release);
        }
        const link = /^\/admin\/labels\/(\d+)\/releases$/.exec(url.pathname);
        if (link) {
          const release = stored.find((r) => r.id === body.release_id);
          const name = LABELS[Number(link[1])];
          if (release && !release.labels.some((l) => l.name === name)) {
            release.labels.push({ name });
          }
        }
        return json({});
      }
      if (url.pathname === "/releases/search") {
        const releases = byTitle(param("q")).slice(0, 20);
        return json({
          // As the server answers: one label at most, no description and no date.
          releases: releases.map(({ labels, description, release_date, ...r }) => ({
            ...r,
            label_name: labels[0]?.name ?? null,
          })),
        });
      }
      if (url.pathname === "/releases") {
        if (listFails) return json({ title: "down" }, 500);
        if (param("search").length > 200) return json({ title: "too long" }, 422);
        const label = LABELS[Number(param("label_id"))];
        const matches = url.searchParams.has("label_id")
          ? stored.filter((r) => r.labels.some((l) => l.name === label))
          : url.searchParams.has("artist_id")
            ? stored.filter((r) => r.artists.some((a) => a.id === Number(param("artist_id"))))
            : byTitle(param("search"));
        const offset = Number(param("offset"));
        const releases = matches.slice(offset, offset + Number(param("limit")));
        return json({ releases, total: matches.length });
      }
      const detail = /^\/releases\/(\d+)$/.exec(url.pathname);
      if (detail) {
        const release = stored.find((r) => r.id === Number(detail[1]));
        return json(release && { ...release, labels: release.labels.map((l) => ({ id: LABELS.indexOf(l.name), ...l })) });
      }
      if (url.pathname === "/labels/search") {
        return json({ labels: LABELS.map((name, id) => ({ id, name, slug: name })) });
      }
      if (url.pathname === "/artists/search") {
        const artists = [
          { id: 2727, name: "Various Artists", slug: "various-artists" },
          { id: 7, name: "Beat Happening", slug: "beat-happening" },
          { id: 8, name: "Bad Religion", slug: "bad-religion" },
        ];
        const loose: Record<string, string> = {
          Religion: "Bad Religion",
          "The Beat Happening": "Beat Happening",
          "Beat Happening & Screaming Trees": "Beat Happening",
        };
        const wanted = loose[param("q")] ?? param("q");
        return json({ artists: artists.filter((a) => a.name === wanted) });
      }
      return json({});
    }) as typeof globalThis.fetch;
  });

  afterEach(() => {
    globalThis.fetch = origFetch;
  });

  const submit = (input: unknown, confirm = true) =>
    captureStderr(() => submitReleases(JSON.stringify(input), env, confirm));
  const creates = () => writes.filter((w) => w.method === "POST" && w.path === "/releases");
  const store = (release: Partial<StoredRelease>) =>
    stored.push({
      id: 50 + stored.length,
      title: SAMPLER.title,
      slug: "label-sampler",
      artists: [],
      labels: [],
      ...release,
    });

  test("is created with no artist and linked to its label", async () => {
    const { result } = await submit(SAMPLER);

    expect(result).toMatchObject({ created: 1, errors: 0 });
    expect(creates()[0].body.artists).toEqual([]);
    expect(stored[0].labels).toEqual([{ name: "Sub Pop" }]);
  });

  test("the dry run says it will have no artist and writes nothing", async () => {
    const { output } = await submit(SAMPLER, false);

    expect(output).toContain("Will be created with no artist: credited only to Various Artists");
    expect(writes).toEqual([]);
  });

  test("a mixed credit keeps the named artist", async () => {
    await submit({ ...SAMPLER, artists: ["Various Artists", "Beat Happening"] });

    expect(creates()[0].body.artists).toEqual([{ artist_id: 7, role: "main" }]);
  });

  test("an unresolved real artist still refuses, alone or beside a placeholder", async () => {
    for (const artists of [["Nobody Known"], ["Various Artists", "Nobody Known"]]) {
      const { result } = await submit({ ...SAMPLER, artists });
      expect(result).toMatchObject({ created: 0, errors: 1 });
    }
    expect(creates()).toEqual([]);
  });

  test("a second run finds the first by title, label and year", async () => {
    await submit(SAMPLER);
    const { result } = await submit(SAMPLER);

    expect(result).toMatchObject({ created: 0, skipped: 1, errors: 0 });
    expect(stored).toHaveLength(1);
  });

  test("a second run fills in a field the first left empty", async () => {
    await submit(SAMPLER);
    const { result } = await submit({ ...SAMPLER, description: "Mail-order only" });

    expect(result).toMatchObject({ created: 0, updated: 1 });
    expect(writes.find((w) => w.method === "PUT")).toMatchObject({
      path: "/releases/100",
      body: { description: "Mail-order only" },
    });
  });

  test("a second run stops when label or year was never stated", async () => {
    const bare = { title: "Tour Tape", artists: ["V/A"] };
    await submit(bare);
    const { result, output } = await submit(bare);

    expect(result).toMatchObject({ created: 0, errors: 1 });
    expect(output).toContain(
      'possible duplicate of "Tour Tape" (ID: 100; no artist; no label; no year)',
    );
    expect(stored).toHaveLength(1);
  });

  test("another label or another year is another release", async () => {
    store({ release_year: 1995, labels: [{ name: "K Records" }] });
    store({ release_year: 1996, labels: [{ name: "Sub Pop" }] });

    expect((await submit(SAMPLER)).result).toMatchObject({ created: 1, errors: 0 });
  });

  test("never touches a named artist's release of the same title", async () => {
    store({ release_year: 1995, artists: [{ id: 7, name: "Beat Happening" }] });
    const { result, output } = await submit(SAMPLER);

    expect(result).toMatchObject({ created: 0, updated: 0, errors: 1 });
    expect(output).toContain("by Beat Happening; no label; year 1995");
    expect(writes).toEqual([]);
  });

  test("reads the year from release_date when release_year is absent", async () => {
    store({ release_year: 1994 });
    const { result } = await submit({
      ...SAMPLER,
      release_year: undefined,
      release_date: "1995-06-01",
    });

    expect(result).toMatchObject({ created: 1, errors: 0 });
  });

  test("finds a duplicate past the first page of titles", async () => {
    for (let i = 0; i < 200; i++) store({ title: `${SAMPLER.title} ${i}` });
    store({ release_year: 1995 });

    expect((await submit(SAMPLER)).result).toMatchObject({ created: 0, errors: 1 });
  });

  test("the same release twice in one input is created once", async () => {
    const { result } = await submit([SAMPLER, SAMPLER, { ...SAMPLER, release_year: 1996 }]);

    expect(result).toMatchObject({ created: 2, errors: 1 });
    expect(stored.map((r) => r.release_year)).toEqual([1995, 1996]);
  });

  test("matches a release credited to a placeholder artist row", async () => {
    store({
      release_year: 1995,
      labels: [{ name: "Sub Pop" }],
      artists: [{ id: 2727, name: "Various Artists" }],
    });

    expect((await submit(SAMPLER)).result).toMatchObject({ skipped: 1, errors: 0 });
  });

  test("finds a stored title that differs in accents and spacing", async () => {
    store({ title: "Café  Sampler", release_year: 1995, labels: [{ name: "Sub Pop" }] });

    expect((await submit({ ...SAMPLER, title: "Cafe Sampler" })).result).toMatchObject({
      skipped: 1,
      errors: 0,
    });
  });

  test("a title longer than the server's search limit can be submitted", async () => {
    for (const title of ["x".repeat(220), "Ω ".repeat(110)]) {
      expect((await submit({ ...SAMPLER, title })).result).toMatchObject({ created: 1, errors: 0 });
    }
  });

  test("a label the catalog does not know proves no difference", async () => {
    store({ release_year: 1995, labels: [{ name: "Sub Pop" }] });
    const { result } = await submit({ ...SAMPLER, labels: ["Sub Pop Records"] });

    expect(result).toMatchObject({ created: 0, errors: 1 });
  });

  test("is refused beside a named artist's release of that title, in either order", async () => {
    const credited = { title: "Split Tape", release_year: 1995, artists: ["Beat Happening"] };
    const uncredited = { ...credited, artists: ["V/A"], labels: ["Sub Pop"] };
    const unknownLabel = { ...credited, labels: ["Sub Pop Records"] };

    for (const input of [
      [credited, uncredited],
      [uncredited, credited],
      [unknownLabel, uncredited],
    ]) {
      stored = [];
      expect((await submit(input)).result).toMatchObject({ created: 1, errors: 1 });
    }
  });

  test("finds a stored title accented in the searched word through its label", async () => {
    store({ title: "Éxitos", release_year: 1995, labels: [{ name: "Sub Pop" }] });

    expect((await submit({ ...SAMPLER, title: "Exitos" })).result).toMatchObject({
      skipped: 1,
      errors: 0,
    });
  });

  test("a refusal names the labels it could not compare", async () => {
    store({ release_year: 1995, labels: [{ name: "Sub Pop" }] });
    const { output } = await submit({ ...SAMPLER, labels: ["Brand New Label"] }, false);

    expect(output).toContain("the catalog does not have them yet: label Brand New Label");
  });

  test("labels that are not a list of names fail that release alone", async () => {
    const { result } = await submit([{ ...SAMPLER, labels: "Sub Pop" }, SAMPLER]);

    expect(result).toMatchObject({ created: 1, skipped: 0, errors: 1 });
  });

  describe("against a named artist's release of the same title", () => {
    const CREDITED = { ...SAMPLER, artists: ["Beat Happening"] };
    const both = [{ name: "K Records" }, { name: "Sub Pop" }];

    test("another year or label is another release", async () => {
      store({ release_year: 1995, labels: [{ name: "Sub Pop" }] });

      const { result } = await submit({ ...CREDITED, release_year: 2001, labels: ["K Records"] });
      expect(result).toMatchObject({ created: 1, errors: 0 });
    });

    test("the same year and one label in common is the same release", async () => {
      store({ release_year: 1995, labels: both });

      expect((await submit(CREDITED)).result).toMatchObject({ created: 0, skipped: 1, errors: 0 });
    });

    test("an unknown label or year is refused and writes nothing", async () => {
      store({ release_year: 1995, labels: both });
      store({ title: "Greatest Hits" });

      for (const input of [
        { ...CREDITED, labels: ["Sub Pop Records"] },
        { ...CREDITED, title: "Greatest Hits" },
      ]) {
        expect((await submit(input)).result).toMatchObject({ created: 0, errors: 1 });
      }
      expect(writes).toEqual([]);
    });

    test("prefers the credited release when both exist", async () => {
      store({});
      store({ release_year: 1995, artists: [{ id: 7, name: "Beat Happening" }] });

      const { output } = await submit(CREDITED, false);
      expect(output).toContain("ID: 51");
    });
  });

  describe("a release by a named artist, matched by title", () => {
    const BAD_RELIGION = [{ id: 8, name: "Bad Religion" }];
    const BEAT_HAPPENING = [{ id: 7, name: "Beat Happening" }];
    const SOURCE = "https://www.subpop.com/releases/suffer";
    const SUFFER = {
      title: "Suffer",
      release_year: 2001,
      artists: ["Beat Happening"],
      labels: [{ name: "Sub Pop", source_url: SOURCE }],
      catalog_number: "SP1",
      description: "New text",
      tags: ["post-punk"],
    };
    const LABELS_HEADING = "Labels to add to releases we already have";
    const writesTo = (id: number) =>
      writes.filter((w) => w.body.release_id === id || w.path.split("/").includes(String(id)));

    test("another band's release is left alone and this one is created", async () => {
      store({ title: "Suffer", artists: BAD_RELIGION });

      const dry = await submit(SUFFER, false);
      expect(dry.output).toContain("CREATE: Suffer");
      expect(dry.output).toContain('Left alone, by another artist or one who is not certain: "Suffer" by Bad Religion (ID: 50)');

      const { result } = await submit(SUFFER);
      expect(result).toMatchObject({ created: 1, updated: 0, skipped: 0, errors: 0 });
      expect(writesTo(50)).toEqual([]);
      expect(stored[0]).toMatchObject({ labels: [], artists: BAD_RELIGION });
      expect(creates()[0].body.artists).toEqual([{ artist_id: 7, role: "main" }]);
    });

    test("the artist's own release is matched beside another band's, tags and label included", async () => {
      store({ title: "Suffer", artists: BAD_RELIGION });
      store({ title: "Suffer", artists: BEAT_HAPPENING, release_year: 2001 });

      const { result } = await submit(SUFFER);
      expect(result).toMatchObject({ created: 0, updated: 1, errors: 0 });
      expect(writesTo(50)).toEqual([]);
      expect(writesTo(51).map((w) => w.path)).toEqual(
        expect.arrayContaining(["/releases/51", "/entities/release/51/tags", "/admin/labels/0/releases"]),
      );
    });

    test("one artist in common is enough", async () => {
      store({ title: "Suffer", artists: [...BAD_RELIGION, ...BEAT_HAPPENING] });

      expect((await submit(SUFFER)).result).toMatchObject({ created: 0, updated: 1, errors: 0 });
    });

    test("an unknown artist never matches another band's release", async () => {
      store({ title: "Suffer", artists: BAD_RELIGION });

      expect((await submit({ ...SUFFER, artists: ["Nobody Known"] })).result).toMatchObject({ skipped: 0, errors: 1 });
      expect(writes).toEqual([]);
    });

    test("a leading The does not make another artist", async () => {
      store({ title: "Suffer", artists: BEAT_HAPPENING });

      expect((await submit({ ...SUFFER, artists: ["The Beat Happening"] })).result).toMatchObject({ updated: 1, errors: 0 });
    });

    test.each([
      ["a credit that only loosely found the artist", ["Religion"], BAD_RELIGION],
      ["a joint name and one of its members", ["Beat Happening & Screaming Trees"], BEAT_HAPPENING],
      ["a member and a stored joint name", ["Beat Happening"], [{ id: 9, name: "Beat Happening & Screaming Trees" }]],
      ["two artists of one name", ["Beat Happening"], [{ id: 70, name: "Beat Happening" }]],
    ])("is held for a person: %s", async (_what: string, artists: string[], credited: StoredRelease["artists"]) => {
      store({ title: "Suffer", artists: credited });

      const { result, output } = await submit({ ...SUFFER, artists });
      expect(result).toMatchObject({ created: 0, updated: 0, skipped: 0, errors: 1 });
      expect(output).toContain("it is not certain that");
      expect(writes).toEqual([]);
    });

    test("a stored release credited to a placeholder artist is compared by label and year", async () => {
      store({ title: "Suffer", artists: [{ id: 2727, name: "Various Artists" }] });

      expect((await submit(SUFFER)).result).toMatchObject({ created: 0, errors: 1 });
      expect(writes).toEqual([]);
    });

    test("finds the artist's release that a full search left out", async () => {
      for (let i = 0; i < 20; i++) store({ title: "Suffer", artists: BAD_RELIGION });
      store({ title: "Suffer", artists: BEAT_HAPPENING });
      store({ title: "Suffering", artists: BEAT_HAPPENING });

      const { result } = await submit(SUFFER);
      expect(result).toMatchObject({ created: 0, updated: 1, errors: 0 });
      expect(result.actions[0].dupCheck.existingId).toBe(70);
    });

    test("of two splits, the one with the most artists in common is matched", async () => {
      store({ title: "Suffer", artists: BEAT_HAPPENING });
      store({ title: "Suffer", artists: [...BEAT_HAPPENING, ...BAD_RELIGION] });

      const { result } = await submit({ ...SUFFER, artists: ["Beat Happening", "Bad Religion"] });
      expect(result.actions[0].dupCheck.existingId).toBe(51);
      expect(writesTo(50)).toEqual([]);
    });

    test("a split with another partner is held, also beside a similar title by the artist", async () => {
      store({ title: "Suffer", artists: [...BEAT_HAPPENING, { id: 9, name: "Screaming Trees" }] });
      store({ title: "Suffer II", artists: BEAT_HAPPENING });

      const { result } = await submit({ ...SUFFER, artists: ["Beat Happening", "Bad Religion"] });
      expect(result).toMatchObject({ created: 0, updated: 0, errors: 1 });
      expect(writes).toEqual([]);
    });

    test("a full search still compares with a release that has no artist", async () => {
      for (let i = 0; i < 20; i++) store({ title: "Suffer", artists: BAD_RELIGION });
      store({ title: "Suffer", release_year: 2001, labels: [{ name: "Sub Pop" }] });

      expect((await submit(SUFFER)).result.actions[0].dupCheck.existingId).toBe(70);
    });

    test("a similar title by an uncertain artist is named on the new release", async () => {
      store({ title: "Suffer EP", artists: [{ id: 9, name: "Beat Happening & Screaming Trees" }] });

      const { result, output } = await submit(SUFFER);
      expect(result).toMatchObject({ created: 1, errors: 0 });
      expect(output).toContain('Left alone, by another artist or one who is not certain: "Suffer EP" by Beat Happening & Screaming Trees (ID: 50)');
      expect(writesTo(50)).toEqual([]);
    });

    test("a stored date and description are never overwritten", async () => {
      store({ title: "Suffer", artists: BEAT_HAPPENING, release_date: "1988-09-08", description: "Old text" });

      const { result } = await submit({ ...SUFFER, release_date: "2015-03-01" });
      expect(result).toMatchObject({ updated: 1, errors: 0 });
      expect(writes.find((w) => w.method === "PUT")?.body).toEqual({ release_year: 2001 });
    });

    test("of several with the title, the one of the same year and type is matched", async () => {
      store({ title: "Suffer", artists: BEAT_HAPPENING, release_year: 1999 });
      store({ title: "Suffer", artists: BEAT_HAPPENING, release_year: 2001, release_type: "single" });
      store({ title: "Suffer", artists: BEAT_HAPPENING, release_year: 2001, release_type: "lp" });

      const matched = await submit({ ...SUFFER, release_type: "lp" }, false);
      expect(matched.result.actions[0].dupCheck.existingId).toBe(52);

      const { result, output } = await submit(SUFFER);
      expect(result).toMatchObject({ created: 0, updated: 0, errors: 1 });
      expect(output).toContain('it fits several stored releases: "Suffer" by Beat Happening (ID: 51, single, 2001), "Suffer" by Beat Happening (ID: 52, lp, 2001)');
      expect(writes).toEqual([]);
    });

    test("the same title without an artist goes before a similar title by the artist", async () => {
      store({ title: "Suffer EP", artists: BEAT_HAPPENING });
      store({ title: "Suffer", release_year: 2001, labels: [{ name: "Sub Pop" }] });

      expect((await submit(SUFFER)).result.actions[0].dupCheck.existingId).toBe(51);
      expect(writesTo(50)).toEqual([]);
    });

    test("a similar title by the artist is matched when the release without an artist is another one", async () => {
      store({ title: "Suffer EP", artists: BEAT_HAPPENING });
      store({ title: "Suffer", release_year: 1970, labels: [{ name: "K Records" }] });

      expect((await submit(SUFFER, false)).result.actions[0].dupCheck.existingId).toBe(50);
    });

    test("a full search does not let a similar title win over a release without an artist", async () => {
      store({ title: "A Suffer", artists: BEAT_HAPPENING });
      for (let i = 0; i < 19; i++) store({ title: "Suffer", artists: BAD_RELIGION });
      store({ title: "Suffer", release_year: 2001, labels: [{ name: "Sub Pop" }] });

      expect((await submit(SUFFER, false)).result.actions[0].dupCheck.existingId).toBe(70);
    });

    test("a match with another year or type asks whether it is the same release", async () => {
      store({ title: "Suffer", artists: BEAT_HAPPENING, release_year: 1994, release_type: "lp", description: "Old text" });

      const { output } = await submit({ ...SUFFER, release_type: "single" }, false);
      expect(output).toContain("Is this the same release? The input has release_year 2001, the stored release 1994");
      expect(output).toContain("Is this the same release? The input has release_type single, the stored release lp");
    });

    test("only an artist of the stored release joins the label", async () => {
      store({ title: "Suffer", artists: BEAT_HAPPENING });

      await submit({ ...SUFFER, artists: ["Beat Happening", "Religion"] });
      expect(writes.filter((w) => w.path === "/admin/labels/0/artists").map((w) => w.body)).toEqual([{ artist_id: 7 }]);
    });

    test("a match shows the credit of both sides", async () => {
      store({ title: "Suffer", artists: BEAT_HAPPENING, release_year: 2001, description: "Old text" });

      const { output } = await submit({ ...SUFFER, artists: ["The Beat Happening"] }, false);
      expect(output).toContain("Suffer by The Beat Happening");
      expect(output).toContain('matches "Suffer" (ID: 50; by Beat Happening; no label; year 2001)');
    });

    test("a new release shows its labels, and which the catalog does not have", async () => {
      const { output } = await submit({ ...SUFFER, labels: ["Sub Pop", "Brand New Label"] }, false);
      expect(output).toMatch(/Labels:.* Sub Pop, Brand New Label \(not in the catalog yet\)/);
    });

    test("the dry run lists a label a stored release would get, with the labels it has", async () => {
      store({ title: "Suffer", artists: BEAT_HAPPENING, labels: [{ name: "K Records" }] });

      const { output } = await submit(SUFFER, false);
      expect(output).toContain(LABELS_HEADING);
      expect(output).toContain('Label Sub Pop: on "Suffer" (ID: 50; by Beat Happening; label K Records; no year), source https://www.subpop.com/releases/suffer');
      expect(writes).toEqual([]);
    });

    test("the dry run does not list a label the release has, or one for a new release", async () => {
      store({ title: "Suffer", artists: BEAT_HAPPENING, labels: [{ name: "K Records" }, { name: "Sub Pop" }] });

      const { output } = await submit([SUFFER, { ...SUFFER, title: "Brand New" }], false);
      expect(output).toContain("CREATE: Brand New");
      expect(output).not.toContain(LABELS_HEADING);
    });

    describe("when a label has no source", () => {
      const UNSOURCED_HEADING = "Left off releases we already have";
      const NOT_ADDED = "1 stored release(s) did not get a label or catalog number";
      const labelWrites = () => writes.filter((w) => w.path.startsWith("/admin/labels/"));

      test.each([
        ["a name alone", "Sub Pop"],
        ["an empty address", { name: "Sub Pop", source_url: " " }],
        ["a null address", { name: "Sub Pop", source_url: null }],
      ])("%s: label and number stay off a stored release, and the rest goes ahead", async (_what: string, label: unknown) => {
        store({ title: "Suffer", artists: BEAT_HAPPENING });
        const item = { ...SUFFER, labels: [label] };

        const dry = await submit(item, false);
        expect(dry.output).toContain(UNSOURCED_HEADING);
        const on = 'on "Suffer" (ID: 50; by Beat Happening; no label; no year)';
        expect(dry.output).toContain(`Label "Sub Pop": it has no source_url; ${on}`);
        expect(dry.output).toContain(`Catalog number "SP1": it needs a source_url on its label; ${on}`);
        expect(dry.output).not.toContain(LABELS_HEADING);
        expect(dry.output).not.toContain("Catalog:");
        expect(dry.result.errors).toBe(0);

        const { result, output } = await submit(item);
        expect(result).toMatchObject({ created: 0, updated: 1, skipped: 0, errors: 0 });
        expect(output).toContain(NOT_ADDED);
        expect(labelWrites()).toEqual([]);
        const sent = writes.map((w) => `${w.method} ${w.path}`);
        expect(sent).toContain("PUT /releases/50");
        expect(sent).toContain("POST /entities/release/50/tags");
      });

      test("a skipped release gets no label either, and is not an error", async () => {
        store({ title: "Suffer", artists: BEAT_HAPPENING, release_year: 2001, description: "Old text" });

        const { result, output } = await submit({ ...SUFFER, labels: ["Sub Pop"] });
        expect(result).toMatchObject({ skipped: 1, errors: 0 });
        expect(output).toContain(NOT_ADDED);
        expect(labelWrites()).toEqual([]);
      });

      test("a new release gets the label and the number all the same", async () => {
        const { output } = await submit({ ...SUFFER, labels: ["Sub Pop"] });
        expect(output).not.toContain(UNSOURCED_HEADING);
        expect(labelWrites()[0]).toMatchObject({ path: "/admin/labels/0/releases", body: { catalog_number: "SP1" } });
      });

      test("each label needs its own, and the number goes to neither", async () => {
        store({ title: "Suffer", artists: BEAT_HAPPENING });

        const { output } = await submit({ ...SUFFER, labels: [{ name: "Sub Pop", source_url: SOURCE }, "K Records"] });
        expect(output).toContain('Label "K Records": it has no source_url');
        expect(output).toContain('Catalog number "SP1": it needs exactly one label, and the input names 2');
        expect(labelWrites()).toEqual([
          { method: "POST", path: "/admin/labels/0/releases", body: { release_id: 50 } },
          { method: "POST", path: "/admin/labels/0/artists", body: { artist_id: 7 } },
        ]);
      });

      test("of two entries for one label, the one with the source counts", async () => {
        store({ title: "Suffer", artists: BEAT_HAPPENING });

        const { output } = await submit({ ...SUFFER, labels: ["sub pop", { name: "Sub Pop", source_url: SOURCE }] });
        expect(output).not.toContain(UNSOURCED_HEADING);
        expect(labelWrites()[0].body).toEqual({ release_id: 50, catalog_number: "SP1" });
      });

      test("a label the release has is not reported and not written again", async () => {
        store({ title: "Suffer", artists: BEAT_HAPPENING, labels: [{ name: "Sub Pop", catalog_number: "SP1" }] });

        const { output } = await submit({ ...SUFFER, labels: ["Sub Pop"] });
        expect(output).not.toContain(UNSOURCED_HEADING);
        expect(labelWrites()).toEqual([]);
      });

      const linked = (number?: string) =>
        store({ title: "Suffer", artists: BEAT_HAPPENING, labels: [{ name: "Sub Pop", catalog_number: number }] });
      const SOURCED = [{ name: "Sub Pop", source_url: SOURCE }];
      const OVERWRITE = { overwrite_catalog_number: true };

      test.each([
        ["no source", "SP9", { labels: ["Sub Pop"], ...OVERWRITE }, 'the release has "SP9" at Sub Pop, and it needs a source_url on its label;'],
        ["no overwrite", "SP9", { labels: SOURCED }, 'the release has "SP9" at Sub Pop, and it needs "overwrite_catalog_number": true;'],
        ["neither, over an empty number", undefined, { labels: ["Sub Pop"] }, 'the release has no number at Sub Pop, and it needs a source_url on its label and "overwrite_catalog_number": true;'],
      ])("another number for a label the release has is left off with %s", async (_what: string, number: string | undefined, extra: object, reason: string) => {
        linked(number);
        const { output } = await submit({ ...SUFFER, ...extra });
        expect(output).toContain(`Catalog number "SP1": ${reason}`);
        expect(output).not.toContain("Catalog:");
        expect(output).toContain(NOT_ADDED);
        for (const { body } of labelWrites()) expect(body).not.toHaveProperty("catalog_number");
      });

      test("a sourced overwrite is listed with both numbers and written", async () => {
        linked("SP9");
        const { output } = await submit({ ...SUFFER, labels: SOURCED, ...OVERWRITE });
        expect(output).toContain('Catalog number "SP1" instead of "SP9" at Sub Pop: on "Suffer"');
        expect(output).toContain(`source ${SOURCE}`);
        expect(output).not.toContain(UNSOURCED_HEADING);
        expect(labelWrites()[0].body).toEqual({ release_id: 50, catalog_number: "SP1", overwrite_catalog_number: true });
      });

      test("the batch-wide overwrite flag counts as the item's own", async () => {
        linked("SP9");
        const item = JSON.stringify({ ...SUFFER, labels: SOURCED });
        const { output } = await captureStderr(() => submitReleases(item, env, true, true));
        expect(output).toContain('Catalog number "SP1" instead of "SP9"');
        expect(labelWrites()[0].body).toMatchObject({ overwrite_catalog_number: true });
      });

      test("a number without any label is reported, not previewed", async () => {
        store({ title: "Suffer", artists: BEAT_HAPPENING });
        const { output } = await submit({ ...SUFFER, labels: [] }, false);
        expect(output).toContain('Catalog number "SP1": it needs exactly one label, and the input names none');
        expect(output).not.toContain("Catalog:");
      });

      test("a label the release has under another accent or spacing is not reported", async () => {
        store({ title: "Suffer", artists: BEAT_HAPPENING, labels: [{ name: "Björk Recs" }] });
        const { output } = await submit({ ...SUFFER, labels: [" Bjork  Recs "], catalog_number: undefined }, false);
        expect(output).not.toContain(UNSOURCED_HEADING);
      });

      test("a label spelled another way is written under its stored name", async () => {
        LABELS.push("Björk Recs");
        try {
          store({ title: "Suffer", artists: BEAT_HAPPENING, labels: [{ name: "Björk Recs", catalog_number: "SP9" }] });
          const { output } = await submit({ ...SUFFER, labels: [{ name: "Bjork Recs", source_url: SOURCE }], ...OVERWRITE });
          expect(output).toContain('Catalog number "SP1" instead of "SP9" at Björk Recs');
          expect(labelWrites()[0]).toMatchObject({ path: "/admin/labels/2/releases", body: { catalog_number: "SP1" } });
        } finally {
          LABELS.pop();
        }
      });

      test("a second item for the same release is compared with what the first writes", async () => {
        store({ title: "Suffer", artists: BEAT_HAPPENING });
        const item = { ...SUFFER, labels: SOURCED };
        const { output } = await submit([item, { ...item, catalog_number: "SP2" }], false);
        expect(output.split("Label Sub Pop: on")).toHaveLength(2);
        expect(output).toContain('Catalog number "SP1" at Sub Pop: on "Suffer"');
        expect(output).toContain('Catalog number "SP2": the release has "SP1" at Sub Pop, and it needs "overwrite_catalog_number": true;');
        expect(output).not.toMatch(/Catalog:\s+SP2/);
      });

      test("an item whose lookup fails does not count for the next one", async () => {
        store({ title: "Suffer", artists: BEAT_HAPPENING, labels: [{ name: "Björk Recs" }] });
        const serve = globalThis.fetch;
        globalThis.fetch = ((input: string, init?: RequestInit) =>
          new URL(input).searchParams.get("q") === "Björk Recs"
            ? Promise.resolve(Response.json({ title: "bad" }, { status: 400 }))
            : serve(input, init)) as unknown as typeof fetch;
        const failing = { ...SUFFER, labels: [...SOURCED, { name: "Bjork Recs", source_url: SOURCE }] };

        const { result, output } = await submit([failing, { ...SUFFER, labels: SOURCED }], false);
        expect(result.errors).toBe(1);
        expect(output).toContain('Catalog number "SP1" at Sub Pop: on "Suffer"');
      });

      test("a label name cannot rewrite the lists", async () => {
        store({ title: "Suffer", artists: BEAT_HAPPENING });
        const name = "Nope\u001b[1A\u202e";
        const { output } = await submit({ ...SUFFER, labels: [name, { name: `${name}2`, source_url: SOURCE }] }, false);
        const lists = output.slice(output.indexOf(LABELS_HEADING));
        expect(lists).toContain("Nope\ufffd[1A\ufffd");
        expect(lists).not.toContain("\u001b[1A");
        expect(lists).not.toContain("\u202e");
      });

      test("a number does not move to a sourced label from one the release has", async () => {
        store({ title: "Suffer", artists: BEAT_HAPPENING, labels: [{ name: "K Records" }] });

        await submit({ ...SUFFER, labels: ["K Records", { name: "Sub Pop", source_url: SOURCE }] });
        expect(labelWrites()[0]).toEqual({ method: "POST", path: "/admin/labels/0/releases", body: { release_id: 50 } });
      });
    });
  });

  describe("with a label that is not a label", () => {
    const PLACEHOLDER = "3245973 Records DK";
    const SELF = { ...SAMPLER, artists: ["Beat Happening"] };
    const LEFT_OFF = /Label "[^"]+" left off/;

    /** The dry-run plan of a release, and what it printed, against the same catalog. */
    const planned = async (release: object) => {
      const { result, output } = await submit(release, false);
      const { action, refusal, dupCheck } = result.actions[0];
      return { plan: { action, refusal, dupCheck }, output };
    };

    const catalogs: Array<[string, Partial<StoredRelease>[]]> = [
      ["an empty catalog", []],
      ["a release with no artist", [{ release_year: 1995 }]],
      ["a release with no artist on another label", [{ release_year: 1995, labels: [{ name: "K Records" }] }]],
      ["a release with no artist and another year", [{ release_year: 1996 }]],
      ["a named artist's release", [{ release_year: 1995, artists: [{ id: 7, name: "Beat Happening" }] }]],
    ];
    test.each(catalogs)("plans as if no label were given, against %s", async (_what: string, releases: Partial<StoredRelease>[]) => {
      releases.forEach(store);
      for (const [labeled, labels] of [
        [SELF, ["Beat Happening"]],
        [{ ...SAMPLER, artists: ["V/A"] }, [PLACEHOLDER]],
      ] as const) {
        const { labels: _none, ...bare } = labeled;
        const dropped = await planned({ ...labeled, labels });
        expect(dropped.plan).toEqual((await planned(bare)).plan);
        expect(dropped.output).toMatch(LEFT_OFF);
      }
    });

    test("is never looked up", async () => {
      const searched: string[] = [];
      const serve = globalThis.fetch;
      globalThis.fetch = ((input: string, init?: RequestInit) => {
        searched.push(new URL(input).pathname);
        return serve(input, init);
      }) as unknown as typeof fetch;
      await submit({ ...SELF, labels: ["Beat Happening", PLACEHOLDER] });

      expect(searched).toContain("/releases/search");
      expect(searched).not.toContain("/labels/search");
      expect(creates()).toHaveLength(1);
    });

    test("a placeholder label on a release with no artist is left off when it is created", async () => {
      const { result, output } = await submit({ ...SAMPLER, labels: [PLACEHOLDER] });

      expect(result).toMatchObject({ created: 1, errors: 0 });
      expect(output).toMatch(LEFT_OFF);
      expect(writes.map((w) => w.path)).toEqual(["/releases"]);
    });

    test("two releases with no artist that share only a dropped label are compared without it", async () => {
      const first = { ...SAMPLER, labels: [PLACEHOLDER] };
      const other = { ...first, title: "Another Sampler" };
      expect((await submit([first, other], false)).result.actions.map((a) => a.action)).toEqual(["create", "create"]);

      const { result, output } = await submit([first, { ...first, release_year: undefined }]);
      expect(result).toMatchObject({ created: 1, errors: 1 });
      expect(output).toContain("possible duplicate of an earlier release in this input");
      expect(output).not.toContain("Not compared");
    });

    test("the note is printed for a refusal, a skip, an update and a failed lookup", async () => {
      store({ release_year: 1995 });
      const refused = await planned({ ...SAMPLER, labels: [PLACEHOLDER] });
      expect(refused.plan.refusal).toContain("possible duplicate");
      expect(refused.output).toMatch(LEFT_OFF);

      store({ release_year: 1995, artists: [{ id: 7, name: "Beat Happening" }] });
      const skipped = await planned({ ...SELF, labels: ["Beat Happening"] });
      expect(skipped.plan).toMatchObject({ action: "skip", refusal: undefined });
      expect(skipped.output).toMatch(LEFT_OFF);

      const updated = await planned({ ...SELF, labels: ["Beat Happening"], release_type: "ep" });
      expect(updated.plan.action).toBe("update");
      expect(updated.output).toMatch(LEFT_OFF);

      listFails = true;
      const failed = await submit({ ...SAMPLER, labels: [PLACEHOLDER] }, false);
      expect(failed.output).toContain("lookup failed");
      expect(failed.output).toMatch(LEFT_OFF);
    });
  });

  test.each([
    ["states no total", () => ({ releases: [] })],
    ["repeats a page", () => ({ releases: [{ id: 1, title: SAMPLER.title }], total: 1_000_000 })],
    ["runs out of rows before its total", () => ({ releases: [], total: 1_000_000 })],
  ])("reading the release list ends when the server %s", async (_what: string, page: () => object) => {
    let reads = 0;
    const serve = globalThis.fetch;
    globalThis.fetch = (async (input: string, init?: RequestInit) => {
      if (new URL(input).pathname !== "/releases" || init?.method === "POST") return serve(input, init);
      // Fails instead of looping when the read has no bound.
      if (++reads > 5) return new Response("{}", { status: 500 });
      return Response.json(page());
    }) as unknown as typeof fetch;

    const { result, output } = await submit(SAMPLER);
    expect(result).toMatchObject({ created: 0, errors: 1 });
    expect(output).toContain('duplicates of "Label Sampler" lookup failed: the release list');
    expect(reads).toBeLessThanOrEqual(2);
    expect(writes).toEqual([]);
  });

  test("is refused when the catalog cannot be read", async () => {
    listFails = true;
    const { result, output } = await submit(SAMPLER);

    expect(result).toMatchObject({ created: 0, errors: 1 });
    expect(output).toContain('duplicates of "Label Sampler" lookup failed');
  });
});

describe("displayPreview", () => {
  test("says a release will have no artist only when it credits placeholders alone", async () => {
    const preview = async (unresolvedArtists: string[]) =>
      (
        await captureStderr(async () =>
          displayPreview([
            {
              release: { title: "Sampler", artists: [] },
              action: "create",
              dupCheck: { action: "create", match: "none", fields: [], confidence: 0 },
              resolvedArtists: [],
              unresolvedArtists,
            },
          ]),
        )
      ).output;

    expect(await preview(["Various Artists"])).toContain(
      "Will be created with no artist: credited only to Various Artists",
    );
    // A batch may create this artist before it reaches the release.
    expect(await preview(["Various Artists", "New Band"])).not.toContain("no artist");
  });

  test("does not throw for create actions", () => {
    const origWrite = process.stderr.write;
    const output: string[] = [];
    process.stderr.write = ((s: string) => {
      output.push(s);
      return true;
    }) as typeof process.stderr.write;

    try {
      displayPreview([
        {
          release: {
            title: "Test Album",
            release_type: "lp",
            release_year: 2024,
            artists: [{ name: "Test Artist" }],
            external_links: [{ platform: "bandcamp", url: "https://example.com" }],
          },
          action: "create",
          dupCheck: { action: "create", match: "none", fields: [], confidence: 0 },
          resolvedArtists: [{ artist_id: 1, name: "Test Artist", role: "main" }],
          unresolvedArtists: [],
        },
      ]);

      const combined = output.join("");
      expect(combined).toContain("Test Album");
    } finally {
      process.stderr.write = origWrite;
    }
  });

  test("does not throw for update actions", () => {
    const origWrite = process.stderr.write;
    process.stderr.write = (() => true) as typeof process.stderr.write;

    try {
      displayPreview([
        {
          release: {
            title: "Test Album",
            artists: [{ name: "Test Artist" }],
          },
          action: "update",
          dupCheck: {
            action: "update",
            match: "exact",
            existingId: 10,
            existingName: "Test Album",
            fields: [
              { field: "release_year", existing: "", proposed: "2024", status: "new_info" },
            ],
            confidence: 1.0,
          },
          resolvedArtists: [{ artist_id: 1, name: "Test Artist", role: "main" }],
          unresolvedArtists: [],
        },
      ]);
    } finally {
      process.stderr.write = origWrite;
    }
  });

  test("does not throw for skip actions", () => {
    const origWrite = process.stderr.write;
    process.stderr.write = (() => true) as typeof process.stderr.write;

    try {
      displayPreview([
        {
          release: {
            title: "Test Album",
            artists: [{ name: "Test Artist" }],
          },
          action: "skip",
          dupCheck: {
            action: "skip",
            match: "exact",
            existingId: 10,
            existingName: "Test Album",
            fields: [],
            confidence: 1.0,
          },
          resolvedArtists: [],
          unresolvedArtists: [],
        },
      ]);
    } finally {
      process.stderr.write = origWrite;
    }
  });

  test("shows validation errors", () => {
    const origWrite = process.stderr.write;
    const output: string[] = [];
    process.stderr.write = ((s: string) => {
      output.push(s);
      return true;
    }) as typeof process.stderr.write;

    try {
      displayPreview([
        {
          release: {
            title: "",
            artists: [],
          } as any,
          action: "skip",
          dupCheck: { action: "skip", match: "none", fields: [], confidence: 0 },
          resolvedArtists: [],
          unresolvedArtists: [],
          validationErrors: ["title: title is required"],
        },
      ]);

      const combined = output.join("");
      expect(combined).toContain("title is required");
    } finally {
      process.stderr.write = origWrite;
    }
  });

  test("shows the catalog number for create actions", () => {
    const origWrite = process.stderr.write;
    const output: string[] = [];
    process.stderr.write = ((s: string) => {
      output.push(s);
      return true;
    }) as typeof process.stderr.write;

    try {
      displayPreview([
        {
          release: {
            title: "'73 in '83",
            release_type: "single",
            artists: [{ name: "The Legend!" }],
            labels: ["Creation Records"],
            catalog_number: "CRE001",
          },
          action: "create",
          dupCheck: { action: "create", match: "none", fields: [], confidence: 0 },
          resolvedArtists: [{ artist_id: 1, name: "The Legend!", role: "main" }],
          unresolvedArtists: [],
        },
      ]);

      const combined = output.join("");
      expect(combined).toContain("CRE001");
    } finally {
      process.stderr.write = origWrite;
    }
  });
});

describe("linkReleaseLabels", () => {
  interface PostCall {
    path: string;
    body: unknown;
  }

  /** Mock client resolving every label name to a unique id, recording POSTs. */
  function createLabelMockClient(postCalls: PostCall[]): APIClient {
    const client = new APIClient({ url: "http://test.local", token: "phk_test" });
    const ids: Record<string, number> = {};
    let nextId = 100;

    client.get = mock(async (path: string, params?: Record<string, string>) => {
      if (path === "/labels/search" && params?.q) {
        const name = params.q;
        if (!(name in ids)) ids[name] = nextId++;
        return { labels: [{ id: ids[name], name, slug: name.toLowerCase() }] };
      }
      return {};
    }) as typeof client.get;

    client.post = mock(async (path: string, body?: unknown) => {
      postCalls.push({ path, body });
      return {};
    }) as typeof client.post;

    return client;
  }

  function releaseLinks(postCalls: PostCall[]): PostCall[] {
    return postCalls.filter((c) => /\/admin\/labels\/\d+\/releases$/.test(c.path));
  }

  async function quiet<T>(fn: () => Promise<T>): Promise<T> {
    const orig = process.stderr.write;
    process.stderr.write = (() => true) as typeof process.stderr.write;
    try {
      return await fn();
    } finally {
      process.stderr.write = orig;
    }
  }

  test("applies catalog_number when there is exactly one label", async () => {
    const postCalls: PostCall[] = [];
    const client = createLabelMockClient(postCalls);

    await quiet(() =>
      linkReleaseLabels(client, 500, ["Creation Records"], [], "CRE001"),
    );

    const links = releaseLinks(postCalls);
    expect(links).toHaveLength(1);
    expect(links[0].body).toMatchObject({ release_id: 500, catalog_number: "CRE001" });
  });

  test("drops catalog_number when there are multiple labels (ambiguous)", async () => {
    const postCalls: PostCall[] = [];
    const client = createLabelMockClient(postCalls);

    await quiet(() =>
      linkReleaseLabels(client, 500, ["Label A", "Label B"], [], "CRE001"),
    );

    const links = releaseLinks(postCalls);
    expect(links).toHaveLength(2);
    for (const link of links) {
      expect((link.body as Record<string, unknown>).catalog_number).toBeUndefined();
    }
  });

  test("threads overwrite through to the link POST", async () => {
    const postCalls: PostCall[] = [];
    const client = createLabelMockClient(postCalls);

    await quiet(() =>
      linkReleaseLabels(client, 500, ["Creation Records"], [], "CRE001", true),
    );

    const links = releaseLinks(postCalls);
    expect(links).toHaveLength(1);
    expect(links[0].body).toMatchObject({
      release_id: 500,
      catalog_number: "CRE001",
      overwrite_catalog_number: true,
    });
  });

  test("does not set overwrite_catalog_number when overwrite is omitted", async () => {
    const postCalls: PostCall[] = [];
    const client = createLabelMockClient(postCalls);

    await quiet(() =>
      linkReleaseLabels(client, 500, ["Creation Records"], [], "CRE001"),
    );

    const links = releaseLinks(postCalls);
    expect((links[0].body as Record<string, unknown>).overwrite_catalog_number).toBeUndefined();
  });

  test("warns (does not silently drop) when a multi-label number is dropped", async () => {
    const postCalls: PostCall[] = [];
    const client = createLabelMockClient(postCalls);

    const { output } = await captureStderr(() =>
      linkReleaseLabels(client, 500, ["Label A", "Label B"], [], "CRE001"),
    );

    expect(output).toContain("not applied");
    expect(output).toContain("CRE001");
  });

  test("dedups case/whitespace-variant label names and keeps the catalog number", async () => {
    const postCalls: PostCall[] = [];
    const client = createLabelMockClient(postCalls);

    // One real label named twice (case/whitespace variant) must NOT be treated
    // as "multiple labels" — label resolution is case-insensitive exact-match.
    await quiet(() =>
      linkReleaseLabels(client, 500, ["Creation Records", " creation records "], [], "CRE001"),
    );

    const links = releaseLinks(postCalls);
    expect(links).toHaveLength(1);
    expect(links[0].body).toMatchObject({ release_id: 500, catalog_number: "CRE001" });
  });

  test("trims surrounding whitespace from the stored catalog number", async () => {
    const postCalls: PostCall[] = [];
    const client = createLabelMockClient(postCalls);

    await quiet(() =>
      linkReleaseLabels(client, 500, ["Creation Records"], [], "  CRE001  "),
    );

    const links = releaseLinks(postCalls);
    expect(links[0].body).toMatchObject({ release_id: 500, catalog_number: "CRE001" });
  });

  test("omits catalog_number when none is provided (no regression)", async () => {
    const postCalls: PostCall[] = [];
    const client = createLabelMockClient(postCalls);

    await quiet(() => linkReleaseLabels(client, 500, ["Creation Records"], []));

    const links = releaseLinks(postCalls);
    expect(links).toHaveLength(1);
    expect((links[0].body as Record<string, unknown>).catalog_number).toBeUndefined();
  });

  test("makes no calls when there are no labels", async () => {
    const postCalls: PostCall[] = [];
    const client = createLabelMockClient(postCalls);

    await quiet(() => linkReleaseLabels(client, 500, undefined, [], "CRE001"));
    await quiet(() => linkReleaseLabels(client, 500, [], [], "CRE001"));

    expect(postCalls).toHaveLength(0);
  });

  test("treats an empty-string catalog_number as absent", async () => {
    const postCalls: PostCall[] = [];
    const client = createLabelMockClient(postCalls);

    await quiet(() => linkReleaseLabels(client, 500, ["Creation Records"], [], ""));

    const links = releaseLinks(postCalls);
    expect(links).toHaveLength(1);
    expect((links[0].body as Record<string, unknown>).catalog_number).toBeUndefined();
  });

  test("treats a whitespace-only catalog_number as absent", async () => {
    const postCalls: PostCall[] = [];
    const client = createLabelMockClient(postCalls);

    await quiet(() => linkReleaseLabels(client, 500, ["Creation Records"], [], "   "));

    const links = releaseLinks(postCalls);
    expect(links).toHaveLength(1);
    expect((links[0].body as Record<string, unknown>).catalog_number).toBeUndefined();
  });

  test("treats a non-string catalog_number as absent (runtime guard)", async () => {
    const postCalls: PostCall[] = [];
    const client = createLabelMockClient(postCalls);

    // Input is JSON.parse'd + cast, so a non-string value can arrive at runtime.
    await quiet(() =>
      linkReleaseLabels(client, 500, ["Creation Records"], [], 123 as unknown as string),
    );

    const links = releaseLinks(postCalls);
    expect(links).toHaveLength(1);
    expect((links[0].body as Record<string, unknown>).catalog_number).toBeUndefined();
  });
});
