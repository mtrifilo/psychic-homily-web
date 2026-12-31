/**
 * Shows that need no artist page: names on a bill that are text only, and
 * nights known by their title. In the files `ph` reads, a text-only name is an
 * entry of `artists` marked `text_only`, as on a festival lineup, so the list
 * stays the bill in order. The API takes such names apart, in `text_acts`.
 */
import type { APIClient } from "./api";
import { searchArtistsByName } from "./duplicates";
import { TEXT_ACT_MAX_LENGTH, textMarkProblem } from "./festivalLineup";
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

/** What is wrong with the text-only marks of an act on a show, or null. */
export function textOnlyProblem(act: Record<string, unknown>): string | null {
  const problem = textMarkProblem(act);
  if (problem || !act.text_only) return problem;
  const extra = ["id", "new", "set_type", "is_headliner"].find((key) => act[key] !== undefined && act[key] !== null);
  return extra ? `${extra} says something about an artist, and a text-only name is none: leave out one of the two` : null;
}

/**
 * A name that is on one bill as text and once more, said as a problem, or null.
 * The API keeps the artist and drops the text, or refuses two texts.
 */
export function textOnlyTwin(acts: Record<string, unknown>[]): string | null {
  const nameOf = (act: Record<string, unknown>) => (typeof act.name === "string" ? act.name : "");
  const twin = acts.find((act, index) => act.text_only === true && nameKey(nameOf(act)) !== "" && acts.some((other, at) => at !== index && sameArtistName(nameOf(other), nameOf(act))));
  return twin ? `"${nameOf(twin).slice(0, 60)}" is on the bill twice, once as text only` : null;
}

/** What is wrong with the marks a reviewer puts on a night, or null. */
export function nightMarksProblem({ is_party_night: party, night_kind: kind }: Record<string, unknown>): string | null {
  if (party !== undefined && typeof party !== "boolean") return "is_party_night must be true or false";
  if (kind !== undefined && (typeof kind !== "string" || kind.trim() === "" || [...kind].length > TEXT_ACT_MAX_LENGTH)) {
    return `night_kind must be the source's words, at most ${TEXT_ACT_MAX_LENGTH} characters; leave it out when it states none`;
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

/** artistsNamed with its client bound, for a caller that asks for a name on many shows. */
export type ArtistsNamed = (name: string) => ReturnType<typeof artistsNamed>;

/** The dry run's warning for a text-only name that has an artist page. */
export function hasArtistPageWarning(name: string, artists: { id: number; name: string }[]): string {
  const pages = artists.map((artist) => `"${artist.name}" (ID: ${artist.id})`).join(", ");
  return `"${name}" is text only in this file, and there is an artist page: ${pages}. If it is that artist, take "text_only" off`;
}
