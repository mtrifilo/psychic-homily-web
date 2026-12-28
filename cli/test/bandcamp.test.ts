import { afterEach, beforeEach, describe, expect, mock, test } from "bun:test";
import { mkdtemp, readFile, rm, symlink, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { formatReport, parseAllowed, parsePages, runBandcampCheck } from "../src/commands/bandcamp";
import { APIClient } from "../src/lib/api";
import pagesFixture from "./fixtures/bandcamp/pages.json";
import oursFixture from "./fixtures/bandcamp/ours.json";

const ENV = { url: "http://test.local", token: "phk_test" };
const PAGES = join(import.meta.dir, "fixtures/bandcamp/pages.json");

/** A client that answers GETs from `routes` and fails on any write. */
function fakeClient(routes: Record<string, unknown>): { client: APIClient; paths: string[] } {
  const paths: string[] = [];
  const client = new APIClient(ENV);
  client.get = mock(async (path: string) => {
    paths.push(path);
    if (!(path in routes)) throw new Error(`no route ${path}`);
    return routes[path];
  }) as typeof client.get;
  const refuse = mock(async () => {
    throw new Error("the check must not write");
  });
  client.post = refuse as typeof client.post;
  client.put = refuse as typeof client.put;
  client.patch = refuse as typeof client.patch;
  client.delete = refuse as typeof client.delete;
  return { client, paths };
}

let dir: string;
let stdout: string;
const realFetch = globalThis.fetch;
const realOut = process.stdout.write;
const realErr = process.stderr.write;
const fetchSpy = mock(async () => {
  throw new Error("the check must not fetch");
});

beforeEach(async () => {
  dir = await mkdtemp(join(tmpdir(), "ph-bandcamp-"));
  stdout = "";
  fetchSpy.mockClear();
  globalThis.fetch = fetchSpy as unknown as typeof fetch;
  process.stdout.write = ((s: string) => {
    stdout += s;
    return true;
  }) as typeof process.stdout.write;
  process.stderr.write = (() => true) as typeof process.stderr.write;
});

afterEach(async () => {
  globalThis.fetch = realFetch;
  process.stdout.write = realOut;
  process.stderr.write = realErr;
  process.exitCode = 0;
  await rm(dir, { recursive: true });
});

async function writePages(pages: unknown): Promise<string> {
  const path = join(dir, "pages.json");
  await writeFile(path, JSON.stringify(pages));
  return path;
}

const outPages = async (path: string): Promise<unknown> => JSON.parse(await readFile(path, "utf8"));

describe("ph bandcamp check", () => {
  test("holds The Spits and Spahn Ranch, whose pages are other bands", async () => {
    const { client, paths } = fakeClient(oursFixture);
    const out = join(dir, "confirmed.json");
    const results = await runBandcampCheck(PAGES, ENV, { out }, client);

    expect(results.map((r) => [r.artist_name, r.status])).toEqual([["The Spits", "held"], ["Spahn Ranch", "held"]]);
    expect(results[0].reasons[0]).toContain('only from this page: "The Womb"');
    expect(results[1].reasons[1]).toContain("Detroit, Michigan");
    expect(await outPages(out)).toEqual([]);
    expect(fetchSpy).not.toHaveBeenCalled();
    // Links are read only for titles the page shares.
    expect(paths.filter((p) => p.startsWith("/releases/"))).toEqual(["/releases/4", "/releases/16", "/releases/17"]);
    expect(process.exitCode ?? 0).toBe(0);
  });

  test("the report gives both sides' facts for a held page", async () => {
    await runBandcampCheck(PAGES, ENV, {}, fakeClient(oursFixture).client);
    expect(stdout).toContain("HELD  Spahn Ranch (artist 2414)");
    expect(stdout).toContain("page:  Spahn Ranch | Detroit, Michigan | https://spahnranch.bandcamp.com/music");
    expect(stdout).toContain("ours:  Spahn Ranch | Los Angeles, United States | https://spahnranch.bandcamp.com");
    expect(stdout).toContain("Collateral Damage");
    expect(stdout).toContain("2 checked: 0 confirmed, 0 allowed by name, 2 held, 0 not checked");
  });

  test("--allow passes only the named held artist, with every saved field", async () => {
    const out = join(dir, "confirmed.json");
    const results = await runBandcampCheck(PAGES, ENV, { out, allow: "2414" }, fakeClient(oursFixture).client);
    expect(results.map((r) => r.status)).toEqual(["held", "allowed"]);
    expect(await outPages(out)).toEqual([pagesFixture[1]]);
  });

  test("an artist whose lookup fails is not passed, even when allowed, and the run exits 1", async () => {
    const routes: Record<string, unknown> = { ...oursFixture };
    delete routes["/releases/4"];
    const out = join(dir, "confirmed.json");
    const results = await runBandcampCheck(PAGES, ENV, { out, allow: "146,2414" }, fakeClient(routes).client);
    expect(results.map((r) => r.status)).toEqual(["error", "allowed"]);
    expect(await outPages(out)).toEqual([pagesFixture[1]]);
    expect(process.exitCode).toBe(1);
  });

  test.each(["/artists/146", "/artists/146/releases", "/releases/4"])("an unreadable answer from %s is an error, not a verdict", async (path: string) => {
    const results = await runBandcampCheck(PAGES, ENV, {}, fakeClient({ ...oursFixture, [path]: {} }).client);
    expect(results[0].status).toBe("error");
  });

  test("an id that belongs to another artist is an error", async () => {
    const path = await writePages([{ ...pagesFixture[0], artist_name: "The Spots" }]);
    const [result] = await runBandcampCheck(path, ENV, {}, fakeClient(oursFixture).client);
    expect(result.status).toBe("error");
    expect(result.reasons[0]).toContain('artist 146 is "The Spits"');
  });

  test("--json prints only the results on stdout", async () => {
    await runBandcampCheck(PAGES, ENV, { json: true, out: join(dir, "o.json") }, fakeClient(oursFixture).client);
    const printed = JSON.parse(stdout);
    expect(printed).toHaveLength(2);
    expect(printed[1].ours.titles).toContain("Beat Noir");
  });

  test("a page confirmed by city alone is reported with both sides' titles", async () => {
    const path = await writePages([{ ...pagesFixture[1], page_location: "Los Angeles, California" }]);
    const [result] = await runBandcampCheck(path, ENV, {}, fakeClient(oursFixture).client);
    expect([result.status, result.confirmed_by]).toEqual(["confirmed", "city"]);
    expect(stdout).toContain("Beat Noir");
  });

  test("a run that fails leaves no earlier pages in --out", async () => {
    const out = join(dir, "confirmed.json");
    await writeFile(out, JSON.stringify(pagesFixture));
    const path = await writePages([{}]);
    await expect(runBandcampCheck(path, ENV, { out }, fakeClient(oursFixture).client)).rejects.toThrow("problems");
    expect(await outPages(out)).toEqual([]);
  });

  test("--out may not be the saved pages file, by any path", async () => {
    const path = await writePages(pagesFixture);
    const link = join(dir, "link.json");
    await symlink(path, link);
    for (const out of [path, link]) {
      await expect(runBandcampCheck(path, ENV, { out }, fakeClient(oursFixture).client)).rejects.toThrow("--out must not be");
    }
    expect(await outPages(path)).toEqual(pagesFixture);
  });
});

describe("parsePages", () => {
  test("names every missing field at once", () => {
    const { page_name, page_location, ...old } = pagesFixture[0];
    const twice = JSON.stringify([old, pagesFixture[0], { artist_id: 7 }]);
    expect(() => parsePages(twice)).toThrow(
      /entry 1: page_name[^]*entry 1: page_location[^]*entry 2: artist_id 146 is listed twice[^]*entry 3: artist_name[^]*entry 3: releases/,
    );
  });

  test.each([undefined, "", "/album/x"])("refuses a release whose url is %p", (url: string | undefined) => {
    const pages = [{ ...pagesFixture[0], releases: [{ title: "The Womb", url }] }];
    expect(() => parsePages(JSON.stringify(pages))).toThrow("release 1: url must be");
  });

  test("accepts a page that shows no place", () => {
    expect(parsePages(JSON.stringify([{ ...pagesFixture[0], page_location: null }]))).toHaveLength(1);
  });

  test.each(["{", "{}", "[]"])("refuses %s", (text: string) => {
    expect(() => parsePages(text)).toThrow("saved pages file");
  });
});

describe("parseAllowed", () => {
  const pages = parsePages(JSON.stringify(pagesFixture));

  test("refuses a value that is not an id in the file", () => {
    expect(() => parseAllowed("The Spits", pages)).toThrow("artist ids");
    expect(() => parseAllowed("", pages)).toThrow("artist ids");
    expect(() => parseAllowed("147", pages)).toThrow("not in the saved pages file");
  });
});

test("formatReport strips terminal control characters from page text", () => {
  const lines = formatReport([
    {
      artist_id: 1,
      artist_name: "A",
      status: "held",
      confirmed_by: null,
      reasons: [],
      page: { url: "https://a.bandcamp.com", name: "A\u001b[2J", location: null, titles: [] },
      ours: null,
    },
  ]);
  expect(lines.join("")).not.toContain("\u001b");
});
