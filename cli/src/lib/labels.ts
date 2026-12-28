import type { APIClient } from "./api";
import * as display from "./display";
import { normalizeForComparison } from "./duplicates";
import { lookup } from "./lookup";

/**
 * Distributor placeholder shape: five or more digits, then "Records",
 * optionally a two-letter suffix ("3245973 Records DK"). Real labels that
 * start with digits ("4AD", "12XU", "2000 Records") have fewer digits or no
 * "Records" word, so they do not match.
 */
const PLACEHOLDER_LABEL_NAME = /^\d{5,}\s+records(?:\s+[a-z]{2})?$/i;

/** True when `name` has the distributor placeholder shape; surrounding whitespace is ignored. */
export function isPlaceholderLabelName(name: string): boolean {
  return PLACEHOLDER_LABEL_NAME.test(name.trim());
}

/**
 * Decides which label names are not labels: a distributor placeholder, and a
 * name that is also the name of an artist concerned, which is a self-release.
 * Names are equal under `normalizeForComparison`; part of a name never counts,
 * so "Pixel Grip Records" by Pixel Grip is a label.
 *
 * Use one instance for a whole run: it remembers the label entries the run
 * refused, so no later entry is linked to one of them.
 */
export class LabelRules {
  private allowed: Set<string>;
  private refused = new Set<string>();

  /** `allowed` names pass the artist-name check. A placeholder is never allowed. */
  constructor(allowed: string[] = []) {
    this.allowed = new Set(allowed.map(normalizeForComparison));
  }

  /**
   * Why an entry by `artistNames` must not carry the label `name`, or null when
   * it may. Pass the names the entry states, not the artists they matched: a
   * loose match to another artist would cost the entry its real label.
   */
  dropReason(name: string, artistNames: string[]): string | null {
    if (isPlaceholderLabelName(name)) return `Label "${name}" left off: ${PLACEHOLDER_REASON}`;
    if (this.wasRefused(name)) return `Label "${name}" left off: the label was refused earlier in this run`;
    if (!this.isArtistName(name, artistNames)) return null;
    return `Label "${name}" left off: it is the name of an artist on this entry, so this is a self-release. ${howToAllow(name)}`;
  }

  /** Why the label entry `name` must not be submitted, or null when it may. A refusal is remembered. */
  refuseEntry(name: string, artistNames: string[]): string | null {
    let reason: string;
    if (isPlaceholderLabelName(name)) {
      reason = PLACEHOLDER_REASON;
    } else if (this.isArtistName(name, artistNames)) {
      reason = `an artist has this name, so it is probably a self-release. ${howToAllow(name)}`;
    } else {
      return null;
    }
    this.refused.add(normalizeForComparison(name));
    return `Label "${name}" refused: ${reason}`;
  }

  /** Whether this run refused a label entry with this name. */
  wasRefused(name: string): boolean {
    return this.refused.has(normalizeForComparison(name));
  }

  private isArtistName(name: string, artistNames: string[]): boolean {
    const key = normalizeForComparison(name);
    return !this.allowed.has(key) && artistNames.some((artist) => normalizeForComparison(artist) === key);
  }
}

const PLACEHOLDER_REASON = 'it is a distributor placeholder, not a real label (five or more digits, then "Records")';

/** The name is quoted for a shell: `$` and backticks in it must not be expanded. */
function howToAllow(name: string): string {
  return `If it is a real label, rerun with --allow-label '${name.replaceAll("'", "'\\''")}'`;
}

/** Names of the artists we have that a search for `name` finds. Throws a LookupError when the search fails. */
export async function searchArtistNames(client: APIClient, name: string): Promise<string[]> {
  return lookup(`artist "${name}"`, async () => {
    const result = await client.get<{ artists?: Array<{ name: string }> }>("/artists/search", { q: name });
    return (result.artists ?? []).map((artist) => artist.name);
  });
}

/**
 * Resolve a label name to its ID via the search API.
 * Returns the label ID if an exact (case-insensitive) match is found, or null.
 * Throws a LookupError when the search fails.
 */
export async function resolveLabelByName(
  client: APIClient,
  name: string,
): Promise<{ id: number; name: string } | null> {
  return lookup(`label "${name}"`, async () => {
    const result = await client.get<{
      labels: Array<{ id: number; name: string; slug: string }>;
    }>("/labels/search", { q: name });

    if (!result.labels?.length) return null;

    // Exact case-insensitive match
    const normalizedName = name.toLowerCase().trim();
    const exact = result.labels.find(
      (l) => l.name.toLowerCase().trim() === normalizedName,
    );
    if (exact) return { id: exact.id, name: exact.name };

    // No fuzzy fallback for labels — exact match only to avoid wrong associations
    return null;
  });
}

/** Finds a label by name; see resolveLabelByName. */
export type LabelFinder = (name: string) => Promise<{ id: number; name: string } | null>;

/**
 * Link an artist to a label via the admin API.
 * Idempotent — succeeds silently if the link already exists.
 */
export async function linkArtistToLabel(
  client: APIClient,
  labelId: number,
  artistId: number,
): Promise<boolean> {
  try {
    await client.post(`/admin/labels/${labelId}/artists`, {
      artist_id: artistId,
    });
    return true;
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    display.warn(`Failed to link artist ${artistId} to label ${labelId}: ${message}`);
    return false;
  }
}

/**
 * Link a release to a label via the admin API.
 * Idempotent — succeeds silently if the link already exists.
 *
 * `catalog_number` is write-once on the backend: by default an existing link's
 * number is preserved. Pass `overwrite=true` to correct an already-stored
 * number (PSY-1194). Overwrite only makes sense alongside a catalogNumber, so
 * the flag is sent only when a number is also present.
 */
export async function linkReleaseToLabel(
  client: APIClient,
  labelId: number,
  releaseId: number,
  catalogNumber?: string,
  overwrite?: boolean,
): Promise<boolean> {
  try {
    const body: Record<string, unknown> = { release_id: releaseId };
    if (catalogNumber) {
      body.catalog_number = catalogNumber;
      if (overwrite) {
        body.overwrite_catalog_number = true;
      }
    }
    await client.post(`/admin/labels/${labelId}/releases`, body);
    return true;
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    display.warn(`Failed to link release ${releaseId} to label ${labelId}: ${message}`);
    return false;
  }
}

/**
 * Resolve a label name and link it to a release (and optionally its artists).
 * Returns the label ID if successful, or null.
 *
 * `findLabel` must be the finder the plan used when the release is already
 * written. The default asks the API again and throws when that fails.
 */
export async function resolveAndLinkReleaseLabel(
  client: APIClient,
  labelName: string,
  releaseId: number,
  artistIds?: number[],
  catalogNumber?: string,
  overwrite?: boolean,
  findLabel: LabelFinder = (name) => resolveLabelByName(client, name),
): Promise<number | null> {
  const label = await findLabel(labelName);
  if (!label) {
    display.warn(`Label "${labelName}" not found — skipping release-label link`);
    return null;
  }

  const linked = await linkReleaseToLabel(client, label.id, releaseId, catalogNumber, overwrite);
  if (linked) {
    display.info(`  Linked release ${releaseId} to label "${label.name}" (ID: ${label.id})`);
  }

  // Also link each artist to the label
  if (artistIds?.length) {
    for (const artistId of artistIds) {
      await linkArtistToLabel(client, label.id, artistId);
    }
    display.info(`  Linked ${artistIds.length} artist(s) to label "${label.name}"`);
  }

  return linked ? label.id : null;
}
