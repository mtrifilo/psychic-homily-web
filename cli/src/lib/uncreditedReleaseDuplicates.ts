import type { APIClient } from "./api";
import { normalizeForComparison } from "./duplicates";
import { isPlaceholderArtistName } from "./placeholderArtists";

/**
 * Duplicate check where one of the two releases has no artist. Without a credit
 * on both sides a title says little ("Greatest Hits"), so the title only selects
 * candidates and the label and year decide.
 */

/**
 * What identifies a release here, as read from the input or from the catalog.
 * `labels` holds only names the catalog knows. An unknown one may be another
 * spelling of a known one, so it cannot show that two releases differ.
 */
export interface ReleaseIdentity {
  title: string;
  release_year?: number | null;
  release_date?: string | null;
  labels?: string[] | null;
}

/** An input release whose labels were looked up; see {@link identifyRelease}. */
export interface IdentifiedRelease extends ReleaseIdentity {
  labels: string[];
  labelIds: number[];
  /** Input labels the catalog does not have. */
  unknownLabels: string[];
}

/** The fields of GET /releases and GET /releases/search the checks read. */
export interface ReleaseRow {
  id: number;
  title: string;
  slug: string;
  release_type?: string;
  release_year?: number | null;
  artists?: Array<{ id: number; name: string }> | null;
}

/** A label of a stored release, with the release's number at that label. */
export interface StoredLabel {
  id: number;
  name: string;
  catalog_number?: string | null;
}

/** The fields of GET /releases/{id} the checks read. */
export interface CatalogRelease extends ReleaseRow {
  release_date?: string | null;
  description?: string | null;
  labels?: StoredLabel[] | null;
}

export type UncreditedMatch =
  /** No release has this title, or every one that does has another label or year. */
  | { kind: "none" }
  /** One release has this title, label and year, and credits no named artist. */
  | { kind: "same"; release: CatalogRelease }
  /** Releases that share the title and that label and year do not rule out. */
  | { kind: "possible"; releases: CatalogRelease[] };

/** `unknown` when either side does not state the fact. */
type FactComparison = "same" | "different" | "unknown";

/** The largest page GET /releases serves. */
const PAGE_SIZE = 200;

/** The longest search term GET /releases accepts. */
const MAX_SEARCH_LENGTH = 200;

function yearOf(release: ReleaseIdentity): number | null {
  if (release.release_year) return Number(release.release_year);
  const fromDate = /^(\d{4})/.exec(release.release_date ?? "");
  return fromDate ? Number(fromDate[1]) : null;
}

function labelKeys(release: ReleaseIdentity): Set<string> {
  return new Set((release.labels ?? []).map(normalizeForComparison));
}

export function compareYears(a: ReleaseIdentity, b: ReleaseIdentity): FactComparison {
  const [yearA, yearB] = [yearOf(a), yearOf(b)];
  if (yearA === null || yearB === null) return "unknown";
  return yearA === yearB ? "same" : "different";
}

/** One label in common is the same label: the catalog may hold fewer than the input names. */
function compareLabels(a: ReleaseIdentity, b: ReleaseIdentity): FactComparison {
  const [labelsA, labelsB] = [labelKeys(a), labelKeys(b)];
  if (labelsA.size === 0 || labelsB.size === 0) return "unknown";
  return [...labelsA].some((label) => labelsB.has(label)) ? "same" : "different";
}

export function sameTitle(a: ReleaseIdentity, b: ReleaseIdentity): boolean {
  return normalizeForComparison(a.title) === normalizeForComparison(b.title);
}

/** Whether the two may be one release: same title, and neither label nor year differs. */
export function mayBeSameRelease(a: ReleaseIdentity, b: ReleaseIdentity): boolean {
  return (
    sameTitle(a, b) &&
    compareYears(a, b) !== "different" &&
    compareLabels(a, b) !== "different"
  );
}

/**
 * What to ask the server for. Its title filter is a plain substring match, so
 * the whole title would miss a stored one that differs only in accents or
 * spacing. One plain word is less likely to differ; {@link sameTitle} decides.
 * A stored title that puts an accent in this very word is still missed here,
 * and is found only through a label (see {@link releasesByTitle}).
 */
function titleSearchTerm(title: string): string {
  const words = title.split(/\s+/).filter((word) => /^[\x21-\x7e]{4,}$/.test(word));
  const longest = words.reduce((best, word) => (word.length > best.length ? word : best), "");
  return (longest || title.trim()).slice(0, MAX_SEARCH_LENGTH);
}

export function creditsNamedArtist(release: ReleaseRow): boolean {
  return (release.artists ?? []).some((artist) => !isPlaceholderArtistName(artist.name));
}

function identityOf(release: CatalogRelease): ReleaseIdentity {
  return { ...release, labels: (release.labels ?? []).map((label) => label.name) };
}

/**
 * Every release the filter selects. Reads the paged list, not /releases/search:
 * that returns at most 20 rows and does not say when it dropped some. Throws
 * rather than return an incomplete set. Every page must add a row, so the read
 * ends whatever the server answers.
 */
export async function listReleases(
  client: APIClient,
  filter: Record<string, string>,
): Promise<ReleaseRow[]> {
  const rows = new Map<number, ReleaseRow>();
  for (let offset = 0; ; offset += PAGE_SIZE) {
    const page = await client.get<{
      releases: ReleaseRow[];
      total: number;
    }>("/releases", {
      ...filter,
      sort: "recently_added",
      limit: String(PAGE_SIZE),
      offset: String(offset),
    });
    if (typeof page.total !== "number") throw new Error("the release list did not say how many it has");
    const before = rows.size;
    for (const row of page.releases) rows.set(row.id, row);
    if (rows.size === before || offset + PAGE_SIZE >= page.total) {
      if (rows.size < page.total) throw new Error("the release list changed while it was read");
      return [...rows.values()];
    }
  }
}

/** The releases with this title, searched by title and among its labels' releases. */
async function releasesByTitle(client: APIClient, release: IdentifiedRelease): Promise<ReleaseRow[]> {
  const rows = await listReleases(client, { search: titleSearchTerm(release.title) });
  for (const labelId of release.labelIds) {
    rows.push(...(await listReleases(client, { label_id: String(labelId) })));
  }
  return [...new Map(rows.filter((row) => sameTitle(release, row)).map((row) => [row.id, row])).values()];
}

/** Look up a release's labels, so it can be compared with others. */
export async function identifyRelease(
  release: ReleaseIdentity,
  findLabel: (name: string) => Promise<{ id: number; name: string } | null>,
): Promise<IdentifiedRelease> {
  const identified: IdentifiedRelease = {
    title: release.title,
    release_year: release.release_year,
    release_date: release.release_date,
    labels: [],
    labelIds: [],
    unknownLabels: [],
  };
  for (const name of release.labels ?? []) {
    if (!name.trim()) continue;
    const known = await findLabel(name);
    if (known) {
      identified.labels.push(known.name);
      identified.labelIds.push(known.id);
    } else {
      identified.unknownLabels.push(name);
    }
  }
  return identified;
}

/**
 * Compare a release with the catalog by title, label and year. `among` limits
 * the comparison to releases that credit no named artist. Throws when the
 * catalog cannot be read: an unanswered check must not pass as "no duplicate".
 */
export async function findUncreditedMatch(
  client: APIClient,
  release: IdentifiedRelease,
  among: "all" | "uncredited" = "all",
): Promise<UncreditedMatch> {
  const candidates: CatalogRelease[] = [];
  for (const row of await releasesByTitle(client, release)) {
    if (among === "uncredited" && creditsNamedArtist(row)) continue;
    const candidate = await client.get<CatalogRelease>(`/releases/${row.id}`);
    if (mayBeSameRelease(release, identityOf(candidate))) candidates.push(candidate);
  }
  if (candidates.length === 0) return { kind: "none" };

  const same = candidates.filter(
    (candidate) =>
      !creditsNamedArtist(candidate) &&
      compareYears(release, identityOf(candidate)) === "same" &&
      compareLabels(release, identityOf(candidate)) === "same",
  );
  return same.length === 1
    ? { kind: "same", release: same[0] }
    : { kind: "possible", releases: candidates };
}
