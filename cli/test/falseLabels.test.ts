import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import { mkdtemp, rm, writeFile } from "fs/promises";
import { tmpdir } from "os";
import { join } from "path";
import { processBatch } from "../src/commands/batch";
import { submitArtists } from "../src/commands/submit-artist";
import { runSubmitLabel, submitLabels } from "../src/commands/submit-label";
import { submitReleases } from "../src/commands/submit-release";
import { APIClient } from "../src/lib/api";
import { LabelRules } from "../src/lib/labels";

/** Label names that are not labels, end to end against a fake API that records its writes. */
const ENV = { url: "http://api.test", token: "phk_test" };
const realFetch = globalThis.fetch;
const realWrite = process.stderr.write;

let stderr: string;
let writes: string[];
let labelSearches: string[];
let artists: { id: number; name: string; slug: string }[];
let labels: { id: number; name: string; slug: string }[];
let artistSearchFails: boolean;

beforeEach(() => {
  stderr = "";
  writes = [];
  labelSearches = [];
  artists = [{ id: 5, name: "Pixel Grip", slug: "pixel-grip" }];
  labels = [{ id: 9, name: "Pixel Grip", slug: "pixel-grip" }];
  artistSearchFails = false;
  process.stderr.write = ((chunk: string | Uint8Array) => {
    stderr += String(chunk);
    return true;
  }) as typeof process.stderr.write;
  globalThis.fetch = (async (input: string, init?: RequestInit) => {
    const url = new URL(input);
    const method = init?.method ?? "GET";
    if (method !== "GET") {
      writes.push(`${method} ${url.pathname} ${init?.body ?? ""}`.trim());
      return Response.json({ id: 900 });
    }
    const q = (url.searchParams.get("q") ?? "").toLowerCase();
    if (url.pathname === "/artists/search") {
      if (artistSearchFails) return Response.json({ message: "database down" }, { status: 500 });
      return Response.json({ artists: artists.filter((a) => a.name.toLowerCase().includes(q)) });
    }
    if (url.pathname === "/labels/search") {
      labelSearches.push(q);
      return Response.json({ labels: labels.filter((l) => l.name.toLowerCase().includes(q)) });
    }
    return Response.json(url.pathname === "/labels" ? { labels } : {});
  }) as unknown as typeof fetch;
});

afterEach(() => {
  process.stderr.write = realWrite;
  globalThis.fetch = realFetch;
  process.exitCode = 0;
});

const client = () => new APIClient(ENV);
const release = (extra: object = {}) =>
  JSON.stringify([{ title: "Percepticide", artists: ["Pixel Grip"], labels: ["Pixel Grip"], ...extra }]);

describe("release", () => {
  test("is imported without the label, and the run says why, dry and confirmed", async () => {
    const dry = await submitReleases(release(), ENV, false);
    expect(dry.errors).toBe(0);
    expect(stderr).toContain("CREATE: Percepticide");
    expect(stderr).toContain('Label "Pixel Grip" left off');
    expect(writes).toEqual([]);

    stderr = "";
    expect(await submitReleases(release(), ENV, true)).toMatchObject({ created: 1, errors: 0 });
    expect(stderr).toContain('Label "Pixel Grip" left off');
    expect(writes).toHaveLength(1);
    expect(writes[0]).toStartWith("POST /releases ");
    expect(labelSearches).toEqual([]);
  });

  test("is linked to the label when it is allowed", async () => {
    await submitReleases(release(), ENV, true, false, new LabelRules(["Pixel Grip"]));
    expect(stderr).not.toContain("left off");
    expect(writes).toContain('POST /admin/labels/9/releases {"release_id":900}');
  });
});

describe("artist", () => {
  test("is imported without a label of its own name", async () => {
    artists = [];
    const results = await submitArtists(client(), [{ name: "Pixel Grip", label: "Pixel Grip" }], { confirm: true });
    expect(results[0].action).toBe("created");
    expect(stderr).toContain('Label "Pixel Grip" left off');
    expect(writes).toEqual(['POST /admin/artists {"name":"Pixel Grip"}']);
  });

  test("is linked to a label of its own name when it is allowed", async () => {
    await submitArtists(client(), [{ name: "Pixel Grip", label: "Pixel Grip" }], {
      confirm: true,
      labelRules: new LabelRules(["Pixel Grip"]),
    });
    expect(writes).toEqual(['POST /admin/labels/9/artists {"artist_id":5}']);
  });
});

describe("label entry", () => {
  test("named after an artist we have is refused, and the refusal says how to allow it", async () => {
    const result = await submitLabels([{ name: "Pixel Grip", city: "Chicago" }], client(), true);
    expect(result).toMatchObject({ created: 0, updated: 0, errors: 1, failedLookups: [] });
    expect(stderr).toContain('Label "Pixel Grip" refused');
    expect(stderr).toContain("--allow-label 'Pixel Grip'");
    expect(writes).toEqual([]);
  });

  test("is submitted when it is allowed, and only that one", async () => {
    artists.push({ id: 6, name: "Dark Chisme", slug: "dark-chisme" });
    labels = [];
    const items = [{ name: "Pixel Grip" }, { name: "Dark Chisme" }];
    const result = await submitLabels(items, client(), true, new LabelRules(["Pixel Grip"]));
    expect(result).toMatchObject({ created: 1, errors: 1 });
    expect(writes).toEqual(['POST /labels {"name":"Pixel Grip"}']);
  });

  test("is an error when the artist search fails", async () => {
    artistSearchFails = true;
    const result = await submitLabels([{ name: "Dais" }], client(), true);
    expect(result).toMatchObject({ errors: 1, failedLookups: ["Dais"] });
    expect(writes).toEqual([]);
  });

  test("named after an artist on its own roster is refused, and the roster is imported without it", async () => {
    artists = [];
    labels = [];
    const item = { name: "Pixel Grip", artists: ["Pixel Grip", "Rita Lukea"] };
    await runSubmitLabel(JSON.stringify(item), { confirm: true }, ENV);
    expect(stderr).toContain('Label "Pixel Grip" refused');
    expect(writes).toEqual([
      'POST /admin/artists {"name":"Pixel Grip"}',
      'POST /admin/artists {"name":"Rita Lukea"}',
    ]);
    expect(process.exitCode).toBe(1);
  });
});

describe("batch", () => {
  const items = [
    { entity_type: "label", name: "Pixel Grip" },
    { entity_type: "artist", name: "Rita Lukea", label: "Pixel Grip" },
    { entity_type: "release", title: "Pendulum", artists: ["Pixel Grip"], labels: ["Pixel Grip"] },
  ];

  test("links nothing to a label it refused, not even radio plays", async () => {
    const result = await processBatch(items, ENV, true);
    expect(result).toMatchObject({ totalCreated: 2, totalErrors: 1 });
    expect(stderr).toContain("refused earlier in this run");
    expect(writes.filter((write) => write.includes("/labels"))).toEqual([]);
    expect(writes.filter((write) => write.includes("label_name"))).toEqual([]);
    expect(stderr).toContain("across 1 batch name(s)");
  });

  test("links nothing to a false label whose entry is also invalid", async () => {
    await processBatch([{ ...items[0], tags: "synth" }, items[1]], ENV, true);
    expect(stderr).toContain('Label "Pixel Grip" refused');
    expect(writes.filter((write) => write.includes("/labels") || write.includes("label_name"))).toEqual([]);
  });

  test("links no radio plays to a label whose artist search failed", async () => {
    artistSearchFails = true;
    const venue = { entity_type: "venue", name: "Room", city: "Phoenix", state: "AZ" };
    await processBatch([items[0], venue], ENV, true);
    expect(stderr).toContain('artist "Pixel Grip" lookup failed');
    expect(writes).toHaveLength(1);
    expect(writes[0]).toStartWith("POST /admin/venues ");
  });

  test.each([
    ["show", { event_date: "2026-12-30", city: "Phoenix", state: "AZ", venues: [{ name: "Room", city: "Phoenix", state: "AZ" }] }],
    ["festival", { name: "Fest", series_slug: "fest", edition_year: 2026, start_date: "2026-03-06", end_date: "2026-03-08" }],
  ])("refuses a label named after a new act of a %s in the file", async (entity_type: string, item: object) => {
    artists = [];
    const label = { entity_type: "label", name: "New Band" };
    const result = await processBatch([label, { ...item, entity_type, artists: [{ name: "New Band" }] }], ENV, false);
    expect(result.groups[0]).toMatchObject({ type: "label", errors: 1 });
    expect(stderr).toContain('Label "New Band" refused');
  });

  test("does not refuse a label named after a text-only act", async () => {
    artists = [];
    const festival = {
      entity_type: "festival", name: "Fest", series_slug: "fest", edition_year: 2026,
      start_date: "2026-03-06", end_date: "2026-03-08", artists: [{ name: "New Name", text_only: true }],
    };
    await processBatch([{ entity_type: "label", name: "New Name" }, festival], ENV, false);
    expect(stderr).not.toContain("refused");
  });

  test("passes the allowed label to every group", async () => {
    const result = await processBatch(items, ENV, true, {}, ["Pixel Grip"]);
    expect(result.totalErrors).toBe(0);
    expect(stderr).not.toContain("left off");
    expect(writes).toContain('POST /admin/labels/9/artists {"artist_id":900}');
    expect(writes).toContain('POST /admin/labels/9/releases {"release_id":900}');
  });
});

describe("--allow-label on the command line", () => {
  /** Dry-run `ph` against a server where every searched name is an artist. */
  async function ph(args: (dir: string) => string[]): Promise<string> {
    const server = Bun.serve({
      port: 0,
      fetch: (request) => {
        const url = new URL(request.url);
        const name = url.searchParams.get("q");
        return Response.json(url.pathname === "/artists/search" ? { artists: [{ id: 1, name, slug: "x" }] } : {});
      },
    });
    const dir = await mkdtemp(join(tmpdir(), "ph-false-labels-"));
    try {
      const config = {
        environments: { fake: { url: `http://127.0.0.1:${server.port}`, token: "phk_test" } },
        default_environment: "fake",
      };
      await writeFile(join(dir, "config.json"), JSON.stringify(config), { mode: 0o600 });
      const items = ["One", "Two", "Three"].map((name) => ({ entity_type: "label", name }));
      await writeFile(join(dir, "batch.json"), JSON.stringify(items));
      const proc = Bun.spawn(["bun", "run", join(import.meta.dir, "..", "src", "entry.ts"), ...args(dir)], {
        stdin: "ignore",
        stdout: "ignore",
        stderr: "pipe",
        env: { ...process.env, PH_CONFIG_PATH: dir },
      });
      const output = await new Response(proc.stderr as ReadableStream).text();
      await proc.exited;
      return output;
    } finally {
      server.stop(true);
      await rm(dir, { recursive: true, force: true });
    }
  }
  const allow = ["--allow-label", "One", "--allow-label", "Two"];
  const release = JSON.stringify({ title: "Album", artists: ["One", "Three"], labels: ["One", "Three"] });

  test.each([
    ["batch", (dir: string) => ["batch", join(dir, "batch.json"), ...allow]],
    ["submit label", () => ["submit", "label", '[{"name":"One"},{"name":"Two"},{"name":"Three"}]', ...allow]],
  ])("ph %s accepts each allowed label and still refuses another", async (_command: string, args: (dir: string) => string[]) => {
    const output = await ph(args);
    expect(output).toContain("CREATE: One");
    expect(output).toContain("CREATE: Two");
    expect(output).toContain('Label "Three" refused');
    expect(output).not.toContain("CREATE: Three");
  });

  test.each([
    ["release", release],
    ["artist", '[{"name":"One","label":"One"},{"name":"Three","label":"Three"}]'],
  ])("ph submit %s keeps the allowed label only", async (type: string, json: string) => {
    const output = await ph(() => ["submit", type, json, ...allow]);
    expect(output).toContain('Label "Three" left off');
    expect(output).not.toContain('Label "One" left off');
  });
});
