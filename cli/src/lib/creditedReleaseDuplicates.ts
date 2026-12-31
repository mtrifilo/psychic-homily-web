import type { APIClient } from "./api";
import {
  matchByName,
  normalizeForComparison,
  releaseCandidate,
  searchReleaseRows,
  type DuplicateCheckResult,
  type ReleaseRow,
} from "./duplicates";
import { lookup } from "./lookup";
import { isPlaceholderArtistName } from "./placeholderArtists";
import { joinsName, nameKey } from "./refresh/names";
import { listReleases } from "./uncreditedReleaseDuplicates";

/**
 * Duplicate check for a release that names an artist. A stored release is the
 * same one only when the title matches and it credits an artist of the
 * submitted release: a title alone is shared by unrelated bands.
 */

/** An artist a submitted release names, and the stored artist the name resolved to. */
export interface Credit {
  name: string;
  /** Absent when no stored artist was found. The match may be loose: see resolveArtist. */
  artistId?: number;
}

export interface CreditedMatch {
  /** The stored release this is. */
  same?: DuplicateCheckResult;
  /** Stored releases with this very title whose artist may be one of the credits, or another act. */
  unclear: ReleaseRow[];
  /** Stored releases with this very title by other artists. Never written to. */
  byOthers: ReleaseRow[];
  /** Whether the closest title among the releases that credit no named artist is close enough to compare further. */
  uncreditedTitle: boolean;
}

/** The rows GET /releases/search serves at most. It does not say when it dropped some. */
const SEARCH_LIMIT = 20;

type Relation = "same" | "unclear" | "other";

/** One name up to case, accents, punctuation and a leading "The". */
function sameCreditName(a: string, b: string): boolean {
  const key = (name: string) => nameKey(name).replace(/^the (?=.)/, "");
  return key(a) === key(b);
}

/**
 * Whether a credit is this stored artist. The name and the id must agree,
 * because a credit resolves loosely: "Religion" finds "Bad Religion", and
 * "A & B" finds "A". A joint name and one of its members are unclear.
 */
function relate(credit: Credit, artist: { id: number; name: string }): Relation {
  const sameId = credit.artistId === artist.id;
  if (sameCreditName(credit.name, artist.name)) {
    return sameId || credit.artistId === undefined ? "same" : "unclear";
  }
  const joint = joinsName(credit.name, artist.name) || joinsName(artist.name, credit.name);
  return sameId || joint ? "unclear" : "other";
}

function namedArtists(row: ReleaseRow): Array<{ id: number; name: string }> {
  return (row.artists ?? []).filter((artist) => !isPlaceholderArtistName(artist.name));
}

function relateRelease(credits: Credit[], row: ReleaseRow): Relation {
  const relations = credits.flatMap((credit) => namedArtists(row).map((artist) => relate(credit, artist)));
  if (relations.includes("same")) return "same";
  return relations.includes("unclear") ? "unclear" : "other";
}

/**
 * Stored releases that may have this title. A full search may have left out the
 * artist's own release, so then all releases of the credited artists are read.
 */
async function candidateRows(client: APIClient, title: string, credits: Credit[]): Promise<ReleaseRow[]> {
  const found = await searchReleaseRows(client, title);
  if (found.length < SEARCH_LIMIT) return found;

  const rows = new Map(found.map((row) => [row.id, row]));
  for (const id of new Set(credits.flatMap((credit) => credit.artistId ?? []))) {
    for (const row of await listReleases(client, { artist_id: String(id) })) rows.set(row.id, row);
  }
  return [...rows.values()];
}

/**
 * Compare a release that names an artist with the catalog. Throws a LookupError
 * when the catalog cannot be read.
 */
export async function findCreditedMatch(
  client: APIClient,
  release: { title: string },
  allCredits: Credit[],
): Promise<CreditedMatch> {
  const credits = allCredits.filter((credit) => !isPlaceholderArtistName(credit.name));
  const rows = await lookup(`release "${release.title}"`, () => candidateRows(client, release.title, credits));

  const credited = rows.filter((row) => namedArtists(row).length > 0);
  const related = (relation: Relation) => credited.filter((row) => relateRelease(credits, row) === relation);
  const closest = (among: ReleaseRow[]) =>
    matchByName("release", release as unknown as Record<string, unknown>, among.map(releaseCandidate));
  const sameTitle = (row: ReleaseRow) => normalizeForComparison(row.title) === normalizeForComparison(release.title);

  const same = closest(related("same"));
  return {
    same: same.existingId ? same : undefined,
    unclear: related("unclear").filter(sameTitle),
    byOthers: related("other").filter(sameTitle),
    uncreditedTitle: closest(rows.filter((row) => namedArtists(row).length === 0)).existingId !== undefined,
  };
}
