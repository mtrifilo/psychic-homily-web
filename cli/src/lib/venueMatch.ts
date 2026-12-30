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
  /** The matched name is the stated one, ignoring only case, accents and spacing. */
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

// Codes of the countries whose venues always carry a state code. DE and NL are
// left out because they are also how Germany and the Netherlands are stored.
const STATE_NAMES: Record<string, string> = {
  al: "alabama", ak: "alaska", az: "arizona", ar: "arkansas", ca: "california", co: "colorado", ct: "connecticut",
  dc: "district of columbia", fl: "florida", ga: "georgia", hi: "hawaii", id: "idaho", il: "illinois", in: "indiana",
  ia: "iowa", ks: "kansas", ky: "kentucky", la: "louisiana", me: "maine", md: "maryland", ma: "massachusetts",
  mi: "michigan", mn: "minnesota", ms: "mississippi", mo: "missouri", mt: "montana", ne: "nebraska", nv: "nevada",
  nh: "new hampshire", nj: "new jersey", nm: "new mexico", ny: "new york", nc: "north carolina", nd: "north dakota",
  oh: "ohio", ok: "oklahoma", or: "oregon", pa: "pennsylvania", pr: "puerto rico", ri: "rhode island",
  sc: "south carolina", sd: "south dakota", tn: "tennessee", tx: "texas", ut: "utah", vt: "vermont", va: "virginia",
  wa: "washington", wv: "west virginia", wi: "wisconsin", wy: "wyoming",
  ab: "alberta", bc: "british columbia", mb: "manitoba", nb: "new brunswick", ns: "nova scotia", on: "ontario",
  pe: "prince edward island", qc: "quebec", sk: "saskatchewan",
  nsw: "new south wales", qld: "queensland", sa: "south australia", tas: "tasmania", vic: "victoria",
};

// The nations of the UK are one region: stored rows name Glasgow in England.
const COUNTRY_NAMES: Record<string, string[]> = {
  gb: ["uk", "united kingdom", "great britain", "england", "scotland", "wales", "northern ireland", "ni"],
  ie: ["ireland"], de: ["germany"], nl: ["netherlands", "the netherlands", "holland"], fr: ["france"], be: ["belgium"],
  es: ["spain"], pt: ["portugal"], it: ["italy"], ch: ["switzerland"], at: ["austria"], dk: ["denmark"],
  se: ["sweden"], no: ["norway"], fi: ["finland"], pl: ["poland"], cz: ["czech republic", "czechia"],
  gr: ["greece"], nz: ["new zealand"], jp: ["japan"], mx: ["mexico"], sg: ["singapore"],
};

const REGION_CODES = new Map<string, string>([
  ...Object.entries(STATE_NAMES).map(([code, name]): [string, string] => [name, code]),
  ...Object.entries(COUNTRY_NAMES).flatMap(([code, names]) => names.map((name): [string, string] => [name, code])),
]);

const STATE_CODES = new Set(Object.keys(STATE_NAMES));
const COUNTRY_CODES = new Set(Object.keys(COUNTRY_NAMES));

function regionKey(place: VenuePlace): string {
  const region = words(place.state).join(" ") || words(place.country).join(" ");
  return REGION_CODES.get(region) ?? region;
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
  const state = words(place.state);
  const inCity = state.length > 0 ? withoutTail(all, [...city, ...state.map(placeWord)]) : null;
  return (city.length > 0 && (inCity ?? withoutTail(all, city))) || all;
}

/** Spacing is left out of the key, so "HiFi Annex" and "Hi-Fi Annex" agree. */
function nameKey(name: string[]): string {
  const rest = name.length > 1 && name[0] === "the" ? name.slice(1) : name;
  return rest.map((w) => NAME_ABBREVIATIONS.get(w) ?? w).join("");
}

/** The name a venue is compared by: equal keys in the same place are the same room. */
export function roomKey(name: string, place: VenuePlace): string {
  return nameKey(roomWords(name, place));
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
    const sameRoom = roomKey(wanted.name, wanted) === roomKey(stored.name, stored);
    return sameRoom && regionKey(wanted) === regionKey(stored) ? `has this name in ${place}` : null;
  }
  const address = nameKey(words(wanted.address));
  if (address !== "" && address === nameKey(words(stored.address))) return "is at this address";
  const [a, b] = [roomWords(wanted.name, wanted), roomWords(stored.name, stored)];
  return contains(a, b) || similarityScore(a.join(" "), b.join(" ")) >= 0.7 ? "has a similar name in this city" : null;
}

/** Decides among search results. The stated name itself wins over another spelling of it, then the oldest row. */
export function matchVenue<T extends EntitySearchResult>(wanted: WantedVenue, stored: T[]): VenueMatch<T> {
  const key = roomKey(wanted.name, wanted);
  const plain = plainName(wanted.name);
  const spelled = nameKey(words(wanted.name));
  const rank = (v: T): number => (plainName(v.name) === plain ? 0 : nameKey(words(v.name)) === spelled ? 1 : 2);
  const venue = stored
    .filter((v) => key !== "" && samePlace(wanted, v) && roomKey(v.name, v) === key)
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
    ({ venue, why }) => `"${venue.name}" (ID ${venue.id}) ${why}; if it is the same room, use that name and city`,
  );
}

/**
 * Finds the stored venue a batch entry is. The search ranks by the whole name,
 * so a name that carries its city is searched for without it as well. Throws a
 * LookupError when a search fails: nothing is then known about the venue.
 */
export async function findVenue(client: APIClient, wanted: WantedVenue): Promise<VenueMatch<EntitySearchResult>> {
  const short = roomWords(wanted.name, wanted).join(" ");
  const queries = short === plainName(wanted.name) ? [wanted.name] : [wanted.name, short];
  return lookup(`venue "${wanted.name}"`, async () => {
    const found = new Map<number, EntitySearchResult>();
    for (const query of queries) {
      for (const venue of await searchVenuesByName(client, query)) found.set(venue.id, venue);
    }
    return matchVenue(wanted, [...found.values()]);
  });
}
