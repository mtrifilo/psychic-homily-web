/**
 * `ph bandcamp check`: sort the release pass's saved Bandcamp pages into those
 * that are the same band as our artist and those held for a person.
 *
 * It reads our API and the saved file only. It never requests a Bandcamp page
 * and never writes to the API.
 */
import { realpath } from "node:fs/promises";
import { resolve } from "node:path";
import { APIClient } from "../lib/api";
import type { EnvironmentConfig } from "../lib/types";
import {
  hostOf,
  judgePage,
  matchingTitles,
  type BandcampPage,
  type OurArtist,
  type OurRelease,
} from "../lib/bandcampBand";
import { normalizeForComparison } from "../lib/duplicates";
import { printable, printableJSON } from "../lib/radio";
import { placeText } from "../lib/sameCity";
import { isNonEmptyString } from "../lib/schemas";
import * as display from "../lib/display";

/** "allowed": held by the check, passed because --allow names the artist. "error": not compared, so not passed. */
export type PageStatus = "confirmed" | "allowed" | "held" | "error";

export interface PageResult {
  artist_id: number;
  artist_name: string;
  status: PageStatus;
  /** The signal that confirmed the page, if one did. */
  confirmed_by: "title" | "city" | null;
  reasons: string[];
  page: { url: string; name: string; location: string | null; titles: string[] };
  /** Null when our side could not be loaded. */
  ours: { place: string; bandcamp: string | null; titles: string[] } | null;
}

export interface CheckOptions {
  out?: string;
  allow?: string;
  json?: boolean;
}

/** Parse the saved pages, naming every problem at once. */
export function parsePages(text: string): BandcampPage[] {
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    throw new Error("the saved pages file is not valid JSON");
  }
  if (!Array.isArray(parsed)) throw new Error("the saved pages file must hold a JSON array, one entry per artist");
  if (parsed.length === 0) throw new Error("the saved pages file holds no pages");

  const problems: string[] = [];
  const seen = new Set<number>();
  parsed.forEach((entry: unknown, i) => {
    const page = (entry !== null && typeof entry === "object" ? entry : {}) as Record<string, unknown>;
    const bad = (what: string): void => {
      problems.push(`entry ${i + 1}: ${what}`);
    };
    const id = page.artist_id;
    if (typeof id !== "number" || !Number.isSafeInteger(id) || id <= 0) bad("artist_id must be a positive integer");
    else if (seen.has(id)) bad(`artist_id ${id} is listed twice; keep one page per artist`);
    else seen.add(id);
    if (!isNonEmptyString(page.artist_name)) bad("artist_name is missing");
    if (typeof page.page_url !== "string" || hostOf(page.page_url) === null) bad("page_url must be an http(s) address");
    if (!isNonEmptyString(page.page_name)) bad("page_name (the band name the page shows) is missing");
    if (page.page_location !== null && typeof page.page_location !== "string") {
      bad("page_location is missing (the place as the page shows it, or null when it shows none)");
    }
    if (!Array.isArray(page.releases)) {
      bad("releases must be an array");
    } else {
      page.releases.forEach((r: unknown, j) => {
        const release = (r !== null && typeof r === "object" ? r : {}) as Record<string, unknown>;
        if (!isNonEmptyString(release.title)) bad(`release ${j + 1} has no title`);
        // The release addresses show which other hosts are this same page.
        if (typeof release.url !== "string" || hostOf(release.url) === null) {
          bad(`release ${j + 1}: url must be the release's http(s) address`);
        }
      });
    }
  });
  if (problems.length > 0) throw new Error(`the saved pages file has problems:\n  ${problems.join("\n  ")}`);
  return parsed as BandcampPage[];
}

/** The artist ids --allow names. Each must be in the file, so a mistyped id is not passed over in silence. */
export function parseAllowed(value: string | undefined, pages: BandcampPage[]): Set<number> {
  const inFile = new Set(pages.map((p) => p.artist_id));
  if (value === undefined) return new Set();
  return new Set(
    value
      .split(",")
      .map((v) => {
        const id = /^\s*\d+\s*$/.test(v) ? Number(v) : NaN;
        if (!Number.isSafeInteger(id)) throw new Error(`--allow takes artist ids, not "${v}"`);
        if (!inFile.has(id)) throw new Error(`--allow ${id}: that artist is not in the saved pages file`);
        return id;
      }),
  );
}

// The API client answers an unreadable body with {}, so each response is
// checked for the field the comparison needs.

async function loadArtist(client: APIClient, page: BandcampPage): Promise<OurArtist> {
  const artist = await client.get<{
    id?: number;
    name?: string;
    city?: string | null;
    state?: string | null;
    country?: string | null;
    social?: { bandcamp?: string | null };
  }>(`/artists/${page.artist_id}`);
  if (!artist.name) throw new Error("the API returned no artist");
  // The batch import finds the artist by name, so a wrong id would vouch for another artist's page.
  if (normalizeForComparison(artist.name) !== normalizeForComparison(page.artist_name)) {
    throw new Error(`artist ${page.artist_id} is "${artist.name}", but the saved page says "${page.artist_name}"`);
  }
  return {
    name: artist.name,
    city: artist.city,
    state: artist.state,
    country: artist.country,
    bandcamp: artist.social?.bandcamp,
  };
}

async function loadReleases(client: APIClient, artistId: number): Promise<OurRelease[]> {
  const { releases } = await client.get<{ releases?: OurRelease[] }>(`/artists/${artistId}/releases`);
  if (!Array.isArray(releases)) throw new Error("the API returned no release list");
  return releases.map(({ id, title }) => ({ id, title }));
}

async function loadLinks(client: APIClient, releaseId: number): Promise<string[]> {
  const { external_links } = await client.get<{ external_links?: Array<{ url: string }> }>(`/releases/${releaseId}`);
  if (!Array.isArray(external_links)) throw new Error(`the API returned no links for release ${releaseId}`);
  return external_links.map((l) => l.url);
}

async function checkPage(client: APIClient, page: BandcampPage, allowed: boolean): Promise<PageResult> {
  const result: PageResult = {
    artist_id: page.artist_id,
    artist_name: page.artist_name,
    status: "error",
    confirmed_by: null,
    reasons: [],
    page: {
      url: page.page_url,
      name: page.page_name,
      location: page.page_location,
      titles: page.releases.map((r) => r.title),
    },
    ours: null,
  };
  try {
    const artist = await loadArtist(client, page);
    const releases = await loadReleases(client, page.artist_id);
    const links = new Map<number, string[]>();
    for (const { release } of matchingTitles(page, artist, releases)) {
      links.set(release.id, await loadLinks(client, release.id));
    }
    const { same, by, reasons } = judgePage(page, artist, releases, links);
    return {
      ...result,
      status: same ? "confirmed" : allowed ? "allowed" : "held",
      confirmed_by: by,
      reasons,
      ours: {
        place: placeText(artist),
        bandcamp: artist.bandcamp ?? null,
        titles: releases.map((r) => r.title),
      },
    };
  } catch (err) {
    return { ...result, reasons: [err instanceof Error ? err.message : String(err)] };
  }
}

/** Compare every page with our artist, in file order. */
export async function checkPages(
  client: APIClient,
  pages: BandcampPage[],
  allowed: ReadonlySet<number>,
): Promise<PageResult[]> {
  const results: PageResult[] = [];
  for (const page of pages) results.push(await checkPage(client, page, allowed.has(page.artist_id)));
  return results;
}

const TITLES_SHOWN = 10;

function titleList(titles: string[]): string {
  if (titles.length === 0) return "no titles";
  const shown = titles.slice(0, TITLES_SHOWN).join("; ");
  return titles.length > TITLES_SHOWN ? `${shown}; and ${titles.length - TITLES_SHOWN} more` : shown;
}

/** The report as plain lines, with both sides' facts for every page a shared title did not confirm. */
export function formatReport(results: PageResult[]): string[] {
  const lines: string[] = [];
  for (const r of results) {
    lines.push(`${r.status.toUpperCase()}  ${r.artist_name} (artist ${r.artist_id})`);
    for (const reason of r.reasons) lines.push(`    ${reason}`);
    if (r.confirmed_by === "title" || r.status === "error") continue;
    lines.push(`    page:  ${r.page.name} | ${r.page.location || "no place"} | ${r.page.url}`);
    lines.push(`           ${titleList(r.page.titles)}`);
    if (r.ours) {
      lines.push(`    ours:  ${r.artist_name} | ${r.ours.place || "no place"} | ${r.ours.bandcamp ?? "no Bandcamp address"}`);
      lines.push(`           ${titleList(r.ours.titles)}`);
    }
  }
  const count = (status: PageStatus): number => results.filter((r) => r.status === status).length;
  lines.push(
    `${results.length} checked: ${count("confirmed")} confirmed, ${count("allowed")} allowed by name, ` +
      `${count("held")} held, ${count("error")} not checked`,
  );
  return lines.map(printable);
}

async function samePath(a: string, b: string): Promise<boolean> {
  const real = (p: string): Promise<string> => realpath(p).catch(() => resolve(p));
  return (await real(a)) === (await real(b));
}

/** Run the check. `client` is replaceable so tests need no server. */
export async function runBandcampCheck(
  path: string,
  env: EnvironmentConfig,
  opts: CheckOptions,
  client: APIClient = new APIClient(env),
): Promise<PageResult[]> {
  const file = Bun.file(path);
  if (!(await file.exists())) throw new Error(`saved pages file not found: ${path}`);
  if (opts.out !== undefined && opts.out.trim() === "") throw new Error("--out is empty");
  if (opts.out !== undefined && (await samePath(path, opts.out))) {
    throw new Error("--out must not be the saved pages file: the held pages would be lost from it");
  }
  // Emptied first, so a run that fails or stops cannot leave an earlier run's pages to import.
  if (opts.out !== undefined) await Bun.write(opts.out, "[]\n");
  const pages = parsePages(await file.text());
  const allowed = parseAllowed(opts.allow, pages);

  const results = await checkPages(client, pages, allowed);

  if (opts.json) process.stdout.write(`${printableJSON(results)}\n`);
  else for (const line of formatReport(results)) process.stdout.write(`${line}\n`);

  if (opts.out !== undefined) {
    const passed = pages.filter((_, i) => results[i].status === "confirmed" || results[i].status === "allowed");
    await Bun.write(opts.out, `${JSON.stringify(passed, null, 2)}\n`);
    display.success(`Wrote ${passed.length} of ${pages.length} pages to ${opts.out}`);
  }
  if (results.some((r) => r.status === "error")) process.exitCode = 1;
  return results;
}
