import type { APIClient } from "./api";
import {
  matchByName,
  releaseCandidate,
  searchReleaseRows,
  type DuplicateCheckResult,
  type ReleaseRow,
} from "./duplicates";
import { lookup } from "./lookup";
import { isPlaceholderArtistName } from "./placeholderArtists";
import { joinsName, sameCreditName } from "./refresh/names";
import { creditsNamedArtist, sameTitle } from "./uncreditedReleaseDuplicates";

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

export type CreditedMatch =
  /** The stored release this is. */
  | { kind: "same"; match: DuplicateCheckResult }
  /** Releases with this very title whose artist may be one of the credits, or another act. */
  | { kind: "unclear"; releases: ReleaseRow[] }
  /**
   * No release by a credited artist. `byOthers` have this very title and are
   * never written to. `uncreditedTitle` says that a release without a named
   * artist has a title close enough to compare further.
   */
  | { kind: "none"; byOthers: ReleaseRow[]; uncreditedTitle: boolean };

/** Reads every release of an artist. */
export type ArtistReleases = (artistId: number) => Promise<ReleaseRow[]>;

/** The rows GET /releases/search serves at most. It does not say when it dropped some. */
const SEARCH_LIMIT = 20;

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

function relateRelease(credits: Credit[], row: ReleaseRow): Relation | "uncredited" {
  if (!creditsNamedArtist(row)) return "uncredited";
  const relations = credits.flatMap((credit) => (row.artists ?? []).map((artist) => relate(credit, artist)));
  if (relations.includes("same")) return "same";
  return relations.includes("unclear") ? "unclear" : "other";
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
): Promise<ReleaseRow[]> {
  const found = await searchReleaseRows(client, title);
  if (found.length < SEARCH_LIMIT) return found;

  const rows = new Map(found.map((row) => [row.id, row]));
  for (const id of new Set(credits.flatMap((credit) => credit.artistId ?? []))) {
    for (const row of await artistReleases(id)) rows.set(row.id, row);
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
  artistReleases: ArtistReleases,
): Promise<CreditedMatch> {
  const credits = allCredits.filter((credit) => !isPlaceholderArtistName(credit.name));
  const rows = await lookup(`release "${release.title}"`, () =>
    candidateRows(client, release.title, credits, artistReleases),
  );

  const groups = { same: [], unclear: [], other: [], uncredited: [] } as Record<Relation | "uncredited", ReleaseRow[]>;
  for (const row of rows) groups[relateRelease(credits, row)].push(row);
  const closest = (among: ReleaseRow[]) =>
    matchByName("release", release as unknown as Record<string, unknown>, among.map(releaseCandidate));
  const withThisTitle = (among: ReleaseRow[]) => among.filter((row) => sameTitle(release, row));

  const match = closest(groups.same);
  if (match.existingId) return { kind: "same", match };
  const releases = withThisTitle(groups.unclear);
  if (releases.length > 0) return { kind: "unclear", releases };
  return {
    kind: "none",
    byOthers: withThisTitle(groups.other),
    uncreditedTitle: closest(groups.uncredited).existingId !== undefined,
  };
}
