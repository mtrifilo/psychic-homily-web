import type { APIClient } from "./api";
import * as display from "./display";

/**
 * Credits that stand for "no named artist". A placeholder never resolves by
 * name to an artist and never creates one; an artist that carries such a name
 * is reachable by id only.
 *
 * A copy of placeholderArtistNames in
 * backend/internal/services/catalog/placeholder_artist.go. The CLI matches
 * names against /artists/search results itself, and a search for "Unknown"
 * returns "Unknown Mortal Orchestra", so it has to know the names before it
 * searches. test/placeholderArtists.test.ts holds the two lists equal.
 *
 * Bills are not covered: a show or festival act named "TBA" still resolves, or
 * is created, as on the backend (FindOrCreateBillArtistTx).
 */
export const PLACEHOLDER_ARTIST_NAMES = [
  "various artists",
  "various",
  "v/a",
  "va",
  "unknown artist",
  "unknown",
  "TBA",
  "TBD",
  "untitled",
] as const;

/** normalizeName in backend/internal/services/catalog/radio_matching.go. */
function normalizeArtistName(name: string): string {
  return name
    .normalize("NFKD")
    .replace(/\p{Mn}/gu, "")
    .normalize("NFC")
    .toLowerCase()
    .replace(/^[^\p{L}\p{Nd}]+|[^\p{L}\p{Nd}]+$/gu, "")
    .replace(/\s+/g, " ");
}

const PLACEHOLDER_KEYS = new Set(PLACEHOLDER_ARTIST_NAMES.map(normalizeArtistName));

/** Whether the whole name is a placeholder credit. */
export function isPlaceholderArtistName(name: unknown): boolean {
  return typeof name === "string" && PLACEHOLDER_KEYS.has(normalizeArtistName(name));
}

/** The artist an act on a bill resolved to. */
export interface ResolvedAct {
  id: number;
  name: string;
  confidence: number;
}

/** Creates the artist of a placeholder act, or answers with the one this run created. */
export type PlaceholderCreator = (name: string) => Promise<ResolvedAct>;

/**
 * For acts with a placeholder name that planning found no artist for. Commands
 * that link acts by artist id need it: no other command creates such an artist,
 * so an unannounced act would have no row to link.
 *
 * Use one creator for a whole run: it remembers what it created, so a later
 * entry with the name needs no search. A search after the first write could fail
 * and lose the act. The command's own lookup `find` runs again only when a
 * create fails, because the artist may exist by then. Throws the create's error
 * when that finds nothing either.
 */
export function placeholderCreator(
  client: APIClient,
  find: (client: APIClient, name: string) => Promise<ResolvedAct | null>,
): PlaceholderCreator {
  const created = new Map<string, ResolvedAct>();
  return async (name) => {
    const key = normalizeArtistName(name);
    let act = created.get(key);
    if (act) return act;
    try {
      const response = await client.post<{ id: number; name: string }>("/admin/artists", { name, bill_act: true });
      display.success(`  Created "${response.name}" (ID: ${response.id}) for the bill`);
      act = { id: response.id, name: response.name, confidence: 1.0 };
    } catch (err) {
      const found = await find(client, name).catch(() => null);
      if (!found) throw err;
      act = found;
    }
    created.set(key, act);
    return act;
  };
}

/**
 * The search results a credit may resolve to by name: none for a placeholder
 * credit, and never an artist whose own name is a placeholder, which a fuzzy
 * match would otherwise reach from "Various Artist" or "Untitled Band".
 */
export function resolvableByName<T extends { name: string }>(credit: string, results: T[]): T[] {
  if (isPlaceholderArtistName(credit)) return [];
  return results.filter((r) => !isPlaceholderArtistName(r.name));
}
