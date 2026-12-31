/**
 * Shows that need no artist page: names on a bill that are text only, and
 * nights known by their title. In the files `ph` reads, a text-only name is an
 * entry of `artists` marked `text_only`, as on a festival lineup, so the list
 * stays the bill in order. The API takes such names apart, in `text_acts`.
 */
import type { APIClient } from "./api";
import { searchArtistsByName } from "./duplicates";
import { TEXT_ACT_MAX_LENGTH } from "./festivalLineup";
import { lookup } from "./lookup";
import { nameKey, sameArtistName, sameOnBill } from "./refresh/names";

/** The API's words for a show that nothing names. */
export const ARTIST_OR_TITLE = "Add an artist or a show title.";

/** The marks an act in a file carries when it has no artist page. */
export interface TextOnlyMark {
  text_only?: boolean;
  /** What the source calls the act, in its own words. */
  act_kind?: string;
}

/** One text-only name in a show request. */
export interface TextActBody {
  name: string;
  kind?: string;
  position?: number;
}

/** A show's bill as the API lists it. `position` counts artists and names alike. */
export interface StoredBill {
  artists?: { id: number; name: string }[] | null;
  text_acts?: { name: string; kind?: string | null; position: number }[] | null;
}

export type BillEntry = { name: string; id: number } | { name: string; text_only: true; act_kind?: string };

/** What is wrong with an act's text-only marks, or null. */
export function textOnlyProblem(act: Record<string, unknown>): string | null {
  // A mark that is not a real boolean would silently pick artist or text.
  if (act.text_only !== undefined && typeof act.text_only !== "boolean") return `text_only must be true or false, got ${JSON.stringify(act.text_only)}`;
  if (act.act_kind !== undefined && typeof act.act_kind !== "string") return "act_kind must be text";
  if (act.text_only !== true) return act.act_kind ? `act_kind needs "text_only": true: only a text-only name has a kind` : null;
  const extra = ["id", "new", "set_type", "is_headliner"].find((key) => act[key] !== undefined && act[key] !== null);
  if (extra) return `${extra} says something about an artist, and a text-only name is none: leave out one of the two`;
  for (const key of ["name", "act_kind"]) {
    if ([...String(act[key] ?? "")].length > TEXT_ACT_MAX_LENGTH) return `${key} is over ${TEXT_ACT_MAX_LENGTH} characters`;
  }
  return null;
}

/**
 * The `text_acts` of a request, from the whole bill in order. A name states its
 * place only when an artist comes after it: without a place the API bills it
 * after everyone else, also when artists are added later.
 */
export function textActsBody(bill: ({ name: string } & TextOnlyMark)[]): TextActBody[] {
  const lastArtist = bill.findLastIndex((act) => !act.text_only);
  return bill.flatMap((act, index) => {
    if (!act.text_only) return [];
    const kind = act.act_kind?.trim();
    return [{ name: act.name.trim(), ...(kind ? { kind } : {}), ...(index < lastArtist ? { position: index } : {}) }];
  });
}

/** A stored show's whole bill, in order. */
export function billOf(show: StoredBill): BillEntry[] {
  const bill: BillEntry[] = (show.artists ?? []).map(({ id, name }) => ({ id, name }));
  for (const act of show.text_acts ?? []) {
    bill.splice(act.position, 0, { name: act.name, text_only: true, ...(act.kind ? { act_kind: act.kind } : {}) });
  }
  return bill;
}

/** What names a night: its artists, and its title when it has none. */
export interface NightNames {
  title?: string | null;
  artists: string[];
}

/**
 * Whether two shows of one venue and day are one night by title. It asks only
 * when one of them has no artist, since a title alone does not make two bills
 * of artists one. The other one's artist counts as its title: a party may be
 * stored with its own name as an artist.
 */
export function sameTitledNight(a: NightNames, b: NightNames): boolean {
  if (a.artists.length > 0 && b.artists.length > 0) return false;
  const keys = (night: NightNames) => [night.title ?? "", ...night.artists].map(nameKey).filter((key) => key !== "");
  const theirs = new Set(keys(b));
  return keys(a).some((key) => theirs.has(key));
}

/** The stored artists that carry a text-only name. A note in brackets and a leading "The" may differ. Throws when the search fails. */
export async function artistsNamed(client: APIClient, name: string): Promise<{ id: number; name: string }[]> {
  const found = await lookup(`artist "${name}"`, () => searchArtistsByName(client, name));
  return found.filter((artist) => sameArtistName(artist.name, name) || sameOnBill(artist.name, name)).map(({ id, name: stored }) => ({ id, name: stored }));
}

/** The dry run's warning for a text-only name that has an artist page. */
export function hasArtistPageWarning(name: string, artists: { id: number; name: string }[]): string {
  const pages = artists.map((artist) => `"${artist.name}" (ID: ${artist.id})`).join(", ");
  return `"${name}" is text only in this file, and there is an artist page: ${pages}. If it is that artist, take "text_only" off`;
}
