/**
 * Which stored venue a name in a batch is: the one place `ph` decides it, for
 * shows, festivals and venue items alike.
 *
 * A stored venue is the same room only when it is in the same place AND its
 * name is the same once spelling, a leading "The" and the place written after
 * the name are set aside ("Tulips Fort Worth" in Fort Worth is "Tulips").
 * A similar name is never enough: rooms of one building have similar names
 * ("White Oak Music Hall", "White Oak Music Hall Lawn"), and a wrong match puts
 * shows in the wrong room, while a missed one only leaves a twin to merge.
 * Similar names are returned as `possible`, for a person to read.
 */
import type { APIClient } from "./api";
import { searchVenuesByName, similarityScore, type EntitySearchResult } from "./duplicates";
import { lookup } from "./lookup";
import { printable } from "./radio";
import { STATES } from "./regions";

export interface VenuePlace {
  city?: unknown;
  state?: unknown;
  country?: unknown;
}

export interface WantedVenue extends VenuePlace {
  name: string;
  address?: unknown;
}

export interface PossibleVenue<T> {
  venue: T;
  /** Why a person should look, as the end of a sentence about the stored venue. */
  why: string;
}

export interface VenueMatch<T> {
  venue?: T;
  /** The matched name is the stated one, ignoring only case, accents and punctuation. */
  sameName: boolean;
  /** Without a match: stored venues that may still be the room. */
  possible: PossibleVenue<T>[];
}

/** Lower case, no accents, and every run of other characters as one space. */
function words(value: unknown): string[] {
  if (typeof value !== "string") return [];
  return value
    .normalize("NFD")
    .replace(/\p{M}+/gu, "")
    .toLowerCase()
    .replace(/&/g, " and ")
    .replace(/['‘’ʼ`]+/gu, "")
    .replace(/[^\p{L}\p{N}]+/gu, " ")
    .trim()
    .split(" ")
    .filter(Boolean);
}

const PLACE_ABBREVIATIONS = new Map([["st", "saint"], ["ft", "fort"], ["mt", "mount"]]);
const placeWord = (w: string): string => PLACE_ABBREVIATIONS.get(w) ?? w;

/**
 * A place name reduced for comparison: case, accents, punctuation, and the
 * St./Ft./Mt. abbreviations folded, so "St. Paul" and "Saint Paul" agree.
 */
export function placeKey(name: unknown): string {
  return words(name).map(placeWord).join(" ");
}

/** Venue words with one common expansion; an ambiguous one ("dr", "co") would join two rooms. */
const NAME_ABBREVIATIONS = new Map([
  ["st", "street"], ["ave", "avenue"], ["av", "avenue"], ["rd", "road"], ["blvd", "boulevard"], ["ln", "lane"],
  ["hwy", "highway"], ["sq", "square"], ["theatre", "theater"], ["amphitheatre", "amphitheater"], ["bros", "brothers"],
]);

/** The country a code or name of a venue's region stands for more often than for a state: Berlin's DE, Amsterdam's NL. */
const COUNTRY_FIRST = new Set(["de", "nl"]);

/** Codes and names of the states of the countries whose venues always carry one. */
const STATE_ENTRIES = [STATES.US, STATES.CA, STATES.AU]
  .flatMap((states) => Object.entries(states))
  .filter(([code]) => !COUNTRY_FIRST.has(code));

// The nations of the UK are one region: stored rows name Glasgow in England.
const COUNTRY_NAMES: Record<string, string[]> = {
  gb: ["uk", "united kingdom", "great britain", "england", "scotland", "wales", "northern ireland", "ni"],
  ie: ["ireland"], de: ["germany"], nl: ["netherlands", "the netherlands", "holland"], fr: ["france"], be: ["belgium"],
  es: ["spain"], pt: ["portugal"], it: ["italy"], ch: ["switzerland"], at: ["austria"], dk: ["denmark"],
  se: ["sweden"], no: ["norway"], fi: ["finland"], pl: ["poland"], cz: ["czech republic", "czechia"],
  gr: ["greece"], nz: ["new zealand"], jp: ["japan"], mx: ["mexico"], sg: ["singapore"],
};

const REGION_CODES = new Map<string, string>([
  ...STATE_ENTRIES.map(([code, name]): [string, string] => [name.toLowerCase(), code]),
  ...Object.entries(COUNTRY_NAMES).flatMap(([code, names]) => names.map((name): [string, string] => [name, code])),
]);

const STATE_CODES = new Set(STATE_ENTRIES.map(([code]) => code));
const COUNTRY_CODES = new Set(Object.keys(COUNTRY_NAMES));

/** The words of a region, with the dots of "D.C." taken out. */
const regionWords = (region: unknown): string[] => words(typeof region === "string" ? region.replaceAll(".", "") : region);

function regionKey(place: VenuePlace): string {
  const region = regionWords(place.state).join(" ") || regionWords(place.country).join(" ");
  return REGION_CODES.get(region) ?? region;
}

/** The ways a venue's name may write its state: as the row does, as the code, and as each name of it. */
function stateSpellings(place: VenuePlace): string[][] {
  if (words(place.state).length === 0) return [];
  const code = regionKey({ state: place.state });
  const names = [...REGION_CODES].filter(([, c]) => c === code).map(([name]) => name);
  return [words(place.state), ...[code, ...names].map((s) => s.split(" "))];
}

/**
 * Whether two regions name different places. Rows outside the US, Canada and
 * Australia hold a country, a district or the city again as their state, so a
 * region that is not recognised contradicts only a state code: an empty state
 * means a place that has none.
 */
function regionsConflict(a: string, b: string): boolean {
  if (a === b) return false;
  if (STATE_CODES.has(a) || STATE_CODES.has(b)) return true;
  return COUNTRY_CODES.has(a) && COUNTRY_CODES.has(b);
}

/** Whether two venues are in the same city. An unstated city is never the same as another. */
export function samePlace(a: VenuePlace, b: VenuePlace): boolean {
  const city = placeKey(a.city);
  return city !== "" && city === placeKey(b.city) && !regionsConflict(regionKey(a), regionKey(b));
}

/** The words of a name without `tail` at its end; null when it does not end so or is nothing else. */
function withoutTail(name: string[], tail: string[]): string[] | null {
  if (tail.length === 0 || name.length <= tail.length) return null;
  const head = name.slice(0, name.length - tail.length);
  if (name.slice(head.length).map(placeWord).join(" ") !== tail.join(" ")) return null;
  return head.join(" ") === "the" ? null : head;
}

/** The words of a venue's name without its own city, or city and state, at the end. */
function roomWords(name: string, place: VenuePlace): string[] {
  const all = words(name);
  const city = placeKey(place.city).split(" ").filter(Boolean);
  if (city.length === 0) return all;
  for (const state of [...stateSpellings(place), []]) {
    const head = withoutTail(all, [...city, ...state.map(placeWord)]);
    if (head) return head;
  }
  return all;
}

const withoutArticle = (name: string[]): string[] => (name.length > 1 && name[0] === "the" ? name.slice(1) : name);

/**
 * Spacing is left out of the key, so "HiFi Annex" and "Hi-Fi Annex" agree. "St"
 * is "Saint" at the start of a name (St. Vitus) and "Street" after it (7th St Entry).
 */
function nameKey(name: string[]): string {
  return withoutArticle(name)
    .map((w, i) => (i === 0 && w === "st" ? "saint" : (NAME_ABBREVIATIONS.get(w) ?? w)))
    .join("");
}

/** The name a venue is compared by: equal keys in the same place are the same room. */
export function roomKey(name: string, place: VenuePlace): string {
  return nameKey(roomWords(name, place));
}

/** Whether two venues are the same room, by the rule above. */
export function sameRoom(a: WantedVenue, b: WantedVenue): boolean {
  const key = roomKey(a.name, a);
  return key !== "" && samePlace(a, b) && key === roomKey(b.name, b);
}

const plainName = (name: string): string => words(name).join(" ");

/** Whether every word of the shorter name is in the longer one. */
function contains(a: string[], b: string[]): boolean {
  const [shorter, longer] = a.length <= b.length ? [a, b] : [b, a];
  return shorter.length > 0 && shorter.every((w) => longer.includes(w));
}

function whyPossible(wanted: WantedVenue, stored: EntitySearchResult): string | null {
  const place = [stored.city, stored.state].filter(Boolean).join(", ");
  if (!samePlace(wanted, stored)) {
    const near = placeKey(wanted.city) === placeKey(stored.city) || regionKey(wanted) === regionKey(stored);
    return near && roomKey(wanted.name, wanted) === roomKey(stored.name, stored) ? `has this name in ${place}` : null;
  }
  const address = nameKey(words(wanted.address));
  if (address !== "" && address === nameKey(words(stored.address))) return "is at this address";
  const [a, b] = [roomWords(wanted.name, wanted), roomWords(stored.name, stored)];
  return contains(a, b) || similarityScore(a.join(" "), b.join(" ")) >= 0.7 ? "has a similar name in this city" : null;
}

/** Decides among search results. The stated name itself wins over another spelling of it, then the oldest row. */
export function matchVenue<T extends EntitySearchResult>(wanted: WantedVenue, stored: T[]): VenueMatch<T> {
  const plain = plainName(wanted.name);
  const spelled = nameKey(words(wanted.name));
  const rank = (v: T): number => (plainName(v.name) === plain ? 0 : nameKey(words(v.name)) === spelled ? 1 : 2);
  const venue = stored
    .filter((v) => sameRoom(wanted, v))
    .sort((a, b) => rank(a) - rank(b) || a.id - b.id)[0];
  if (venue) return { venue, sameName: rank(venue) === 0, possible: [] };

  const possible = stored.flatMap((v) => {
    const why = whyPossible(wanted, v);
    return why ? [{ venue: v, why }] : [];
  });
  return { sameName: false, possible };
}

/** One line per possible venue, for a preview that is about to call the venue new. */
export function possibleVenueNotes(possible: PossibleVenue<EntitySearchResult>[]): string[] {
  return possible.map(
    ({ venue, why }) => printable(`"${venue.name}" (ID ${venue.id}) ${why}; if it is the same room, use that name, city and state`),
  );
}

/**
 * Finds the stored venue a batch entry is. The search ranks by the whole name,
 * so one with a leading "The" or its city at the end is searched for without them
 * as well. Throws a
 * LookupError when a search fails: nothing is then known about the venue.
 */
export async function findVenue(client: APIClient, wanted: WantedVenue): Promise<VenueMatch<EntitySearchResult>> {
  const short = withoutArticle(roomWords(wanted.name, wanted)).join(" ");
  return lookup(`venue "${wanted.name}"`, async () => {
    const found = await searchVenuesByName(client, wanted.name);
    const match = matchVenue(wanted, found);
    if (match.sameName || short === plainName(wanted.name)) return match;
    const seen = new Set(found.map((v) => v.id));
    const more = await searchVenuesByName(client, short);
    return matchVenue(wanted, [...found, ...more.filter((v) => !seen.has(v.id))]);
  });
}
