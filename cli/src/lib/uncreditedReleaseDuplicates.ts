import type { APIClient } from "./api";
import { normalizeForComparison } from "./duplicates";
import { isPlaceholderArtistName } from "./placeholderArtists";
import { isNonEmptyString } from "./schemas";

/**
 * Duplicate check for a release that will be created with no artist. Without a
 * credit a title says little ("Greatest Hits"), so the title only selects
 * candidates and the label and year decide.
 */

/** What identifies a release here, as read from the input or from the catalog. */
export interface ReleaseIdentity {
  title: string;
  release_year?: number | null;
  release_date?: string | null;
  labels?: string[] | null;
}

/** The fields of GET /releases/{id} the check reads. */
export interface CatalogRelease {
  id: number;
  title: string;
  slug: string;
  release_type?: string;
  release_year?: number | null;
  release_date?: string | null;
  description?: string | null;
  artists?: Array<{ name: string }> | null;
  labels?: Array<{ name: string }> | null;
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
  return new Set((release.labels ?? []).filter(isNonEmptyString).map(normalizeForComparison));
}

function compareYears(a: ReleaseIdentity, b: ReleaseIdentity): FactComparison {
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

function sameTitle(a: ReleaseIdentity, b: ReleaseIdentity): boolean {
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
 * spacing. One plain word matches both spellings; {@link sameTitle} then
 * decides. A title with no such word of four letters is sent whole.
 */
function titleSearchTerm(title: string): string {
  const words = title.split(/\s+/).filter((word) => /^[\x21-\x7e]{4,}$/.test(word));
  const longest = words.reduce((best, word) => (word.length > best.length ? word : best), "");
  return (longest || title.trim()).slice(0, MAX_SEARCH_LENGTH);
}

function creditsNamedArtist(release: CatalogRelease): boolean {
  return (release.artists ?? []).some((artist) => !isPlaceholderArtistName(artist.name));
}

function identityOf(release: CatalogRelease): ReleaseIdentity {
  return { ...release, labels: (release.labels ?? []).map((label) => label.name) };
}

/**
 * Ids of every release with this title. Reads the paged list, not
 * /releases/search: that returns at most 20 rows and does not say when it
 * dropped some. Throws rather than return an incomplete set.
 */
async function releaseIdsByTitle(client: APIClient, release: ReleaseIdentity): Promise<number[]> {
  const read = new Map<number, string>();
  for (let offset = 0; ; offset += PAGE_SIZE) {
    const page = await client.get<{
      releases: Array<{ id: number; title: string }>;
      total: number;
    }>("/releases", {
      search: titleSearchTerm(release.title),
      sort: "recently_added",
      limit: String(PAGE_SIZE),
      offset: String(offset),
    });
    for (const row of page.releases) read.set(row.id, row.title);
    if (offset + PAGE_SIZE >= page.total) {
      if (read.size < page.total) throw new Error("the release list changed while it was read");
      break;
    }
  }
  return [...read].filter(([, title]) => sameTitle(release, { title })).map(([id]) => id);
}

/**
 * Compare a release that credits no artist with the catalog. `release.labels`
 * must be names the catalog knows: a label it does not know may be another
 * spelling of one it does, so it cannot show that two releases differ. Throws when the
 * catalog cannot be read: an unanswered check must not pass as "no duplicate".
 */
export async function findUncreditedMatch(
  client: APIClient,
  release: ReleaseIdentity,
): Promise<UncreditedMatch> {
  const candidates: CatalogRelease[] = [];
  for (const id of await releaseIdsByTitle(client, release)) {
    const candidate = await client.get<CatalogRelease>(`/releases/${id}`);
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
