/**
 * An act whose artist is already decided, so the usual closest-name match must
 * not decide it again: `id` names the stored artist, `new` says that no artist
 * with a similar name is this act.
 */
import type { APIClient } from "./api";
import { searchArtistsByName } from "./duplicates";
import { lookup } from "./lookup";
import { sameArtistName } from "./refresh/names";

export interface SettledAct {
  name: string;
  id?: number;
  new?: boolean;
}

export function isSettled(act: { id?: unknown; new?: unknown }): boolean {
  return (act.id !== undefined && act.id !== null) || act.new === true;
}

/** What is wrong with an act's `id` and `new`, or null. */
export function settledActProblem(act: { id?: unknown; new?: unknown }): string | null {
  const hasId = act.id !== undefined && act.id !== null;
  if (hasId && !(Number.isSafeInteger(act.id) && (act.id as number) > 0)) return `id must be a positive whole number, got ${JSON.stringify(act.id)}`;
  if (act.new !== undefined && act.new !== null && typeof act.new !== "boolean") return `new must be true or false, got ${JSON.stringify(act.new)}`;
  if (hasId && act.new === true) return "id names a stored artist and new says there is none; keep one";
  return null;
}

/**
 * The stored artist a settled act is, or null when it is to be created by
 * name. A `new` act that is stored under exactly that name by now is that
 * artist, so a second run links what the first one created. Throws when a read
 * fails, or when `id` belongs to an artist with another name.
 */
export async function resolveSettledAct(client: APIClient, act: SettledAct): Promise<{ id: number; name: string } | null> {
  if (act.id !== undefined && act.id !== null) {
    const artist = await lookup(`artist ${act.id} ("${act.name}")`, () => client.get<{ id: number; name: string }>(`/artists/${act.id}`));
    if (!sameArtistName(artist.name, act.name)) throw new Error(`artist ${act.id} is "${artist.name}", not "${act.name}"`);
    return { id: artist.id, name: artist.name };
  }
  const found = await lookup(`artist "${act.name}"`, () => searchArtistsByName(client, act.name));
  const same = found.filter((artist) => sameArtistName(artist.name, act.name));
  const best = same.find((artist) => artist.name.toLowerCase() === act.name.toLowerCase()) ?? same[0];
  return best ? { id: best.id, name: best.name } : null;
}
