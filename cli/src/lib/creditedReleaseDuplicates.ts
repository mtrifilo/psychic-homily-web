import type { APIClient } from "./api";
import { similarityScore } from "./duplicates";
import { lookup } from "./lookup";
import { isPlaceholderArtistName } from "./placeholderArtists";
import { joinsName, sameCreditName } from "./refresh/names";
import { compareYears, creditsNamedArtist, sameTitle, type ReleaseRow } from "./uncreditedReleaseDuplicates";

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

/** What tells a submitted release from others with its title and artists. */
export interface CreditedRelease {
  title: string;
  release_type?: string;
  release_year?: number;
  release_date?: string;
}

/** A stored release and how alike the titles are; 1 is the very same title. */
export interface StoredMatch {
  id: number;
  confidence: number;
}

export type CreditedMatch =
  /** The stored release this is. */
  | ({ kind: "same" } & StoredMatch)
  /** Several stored releases fit equally well. */
  | { kind: "several"; releases: ReleaseRow[] }
  /** Releases with this very title whose artists may be the credited ones, or others. */
  | { kind: "unclear"; releases: ReleaseRow[] }
  /**
   * No release with this title by a credited artist. `alike` are never written
   * to: this very title by other artists, or a similar one by an artist who is
   * not certain. A release without a named artist may have this title: when
   * that is ruled out, `similar`, by a credited artist, is the match.
   */
  | { kind: "none"; alike: ReleaseRow[]; uncreditedPossible: boolean; similar?: StoredMatch };

/** Reads every release of an artist. */
export type ArtistReleases = (artistId: number) => Promise<ReleaseRow[]>;

/** The rows GET /releases/search serves at most. It does not say when it dropped some. */
const SEARCH_LIMIT = 20;

/** The title score from which a release by the same artist is taken for the submitted one. */
const SIMILAR_TITLE_SCORE = 0.6;

type Relation = "same" | "unclear" | "other";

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

/** How many of the credits a stored release has. */
function sharedCredits(credits: Credit[], row: ReleaseRow): number {
  return credits.filter((credit) => (row.artists ?? []).some((artist) => relate(credit, artist) === "same")).length;
}

/**
 * One artist in common is enough, as a source may leave an artist out. When
 * each side also names an artist the other lacks, they may be two splits.
 */
function relateRelease(credits: Credit[], row: ReleaseRow): Relation | "uncredited" {
  if (!creditsNamedArtist(row)) return "uncredited";
  const artists = (row.artists ?? []).filter((artist) => !isPlaceholderArtistName(artist.name));
  const shared = sharedCredits(credits, row);
  if (shared > 0) {
    const storedHasMore = artists.some((artist) => credits.every((credit) => relate(credit, artist) !== "same"));
    return shared < credits.length && storedHasMore ? "unclear" : "same";
  }
  return credits.some((credit) => artists.some((artist) => relate(credit, artist) === "unclear")) ? "unclear" : "other";
}

/** The releases that fit best: most credits in common, then the same year, then the same type. */
function bestFitting(release: CreditedRelease, credits: Credit[], rows: ReleaseRow[]): ReleaseRow[] {
  const measures = [
    (row: ReleaseRow) => sharedCredits(credits, row),
    (row: ReleaseRow) => Number(compareYears(release, row) === "same"),
    (row: ReleaseRow) => Number(!!release.release_type && release.release_type === row.release_type),
  ];
  return measures.reduce((left, measure) => {
    const best = Math.max(...left.map(measure));
    return left.filter((row) => measure(row) === best);
  }, rows);
}

/** The release with the most similar title, the lowest id first among equals so that every run picks the same. */
function mostSimilar(title: string, rows: ReleaseRow[]): { row: ReleaseRow; score: number } | undefined {
  return rows
    .map((row) => ({ row, score: similarityScore(title, row.title) }))
    .filter(({ score }) => score >= SIMILAR_TITLE_SCORE)
    .sort((a, b) => b.score - a.score || a.row.id - b.row.id)[0];
}

/**
 * Stored releases that may have this title. A full search may have left out the
 * artist's own release, so then all releases of the credited artists are read.
 */
async function candidateRows(
  client: APIClient,
  title: string,
  credits: Credit[],
  artistReleases: ArtistReleases,
): Promise<{ rows: ReleaseRow[]; searchWasFull: boolean }> {
  const { releases } = await client.get<{ releases?: ReleaseRow[] }>("/releases/search", { q: title });
  const found = releases ?? [];
  if (found.length < SEARCH_LIMIT) return { rows: found, searchWasFull: false };

  const rows = new Map(found.map((row) => [row.id, row]));
  for (const id of new Set(credits.flatMap((credit) => credit.artistId ?? []))) {
    for (const row of await artistReleases(id)) if (sameTitle({ title }, row)) rows.set(row.id, row);
  }
  return { rows: [...rows.values()], searchWasFull: true };
}

/**
 * Compare a release that names an artist with the catalog. The very same title
 * always goes before a similar one. Throws a LookupError when the catalog
 * cannot be read.
 */
export async function findCreditedMatch(
  client: APIClient,
  release: CreditedRelease,
  allCredits: Credit[],
  artistReleases: ArtistReleases,
): Promise<CreditedMatch> {
  const credits = allCredits.filter((credit) => !isPlaceholderArtistName(credit.name));
  const { rows, searchWasFull } = await lookup(`release "${release.title}"`, () =>
    candidateRows(client, release.title, credits, artistReleases),
  );

  const groups = { same: [], unclear: [], other: [], uncredited: [] } as Record<Relation | "uncredited", ReleaseRow[]>;
  for (const row of rows) groups[relateRelease(credits, row)].push(row);
  const withThisTitle = (among: ReleaseRow[]) => among.filter((row) => sameTitle(release, row));

  const same = bestFitting(release, credits, withThisTitle(groups.same));
  if (same.length === 1) return { kind: "same", id: same[0].id, confidence: 1 };
  if (same.length > 1) return { kind: "several", releases: same };

  const unclear = withThisTitle(groups.unclear);
  if (unclear.length > 0) return { kind: "unclear", releases: unclear };

  const similar = mostSimilar(release.title, groups.same);
  const match = similar && { id: similar.row.id, confidence: similar.score };
  // A full search may have left out a release without an artist.
  const uncreditedPossible = searchWasFull || withThisTitle(groups.uncredited).length > 0;
  if (match && !uncreditedPossible) return { kind: "same", ...match };

  const uncertain = mostSimilar(release.title, groups.unclear);
  return {
    kind: "none",
    alike: [...withThisTitle(groups.other), ...(uncertain ? [uncertain.row] : [])],
    uncreditedPossible,
    similar: match,
  };
}
