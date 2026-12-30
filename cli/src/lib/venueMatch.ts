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
import { COUNTRY_READINGS, regionName, STATE_READINGS, type Reading } from "./regions";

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
  /**
   * Without a match: the stored venue with this very name in a same-named city
   * elsewhere. The catalogue holds one venue per name and city name, whatever
   * the state, so the wanted venue cannot be created beside it.
   */
  nameTakenBy?: T;
  /**
   * Without a match: a stored venue in a same-named city elsewhere whose name is
   * this one in some spelling. An API that still looks a venue up without its
   * state would put a show that names the wanted venue there. Can go once
   * production compares the place too.
   */
  sameNameElsewhere?: T;
}

/** Lower case, no accents, and every run of other characters as one space. */
function words(value: unknown): string[] {
  if (typeof value !== "string") return [];
  return value
    .normalize("NFD")
    // Only a mark on a Latin or Greek letter is an accent; on others it makes another letter.
    .replace(/([\p{Script=Latin}\p{Script=Greek}])\p{M}+/gu, "$1")
    .normalize("NFC")
    .toLowerCase()
    .replace(/ς/g, "σ")
    .replace(/&/g, " and ")
    .replace(/['‘’ʼ`]+/gu, "")
    .replace(/(\p{L}\p{M}*)|\p{M}+/gu, "$1")
    .replace(/[^\p{L}\p{N}\p{M}]+/gu, " ")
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

const UK = COUNTRY_READINGS.get("gb")![0].country;

/** What a venue's place says about its region. The nations of the UK are one: stored rows name Glasgow in England. */
interface Region {
  country?: string;
  state?: string;
  /** A stated region that is neither a state nor a country: a district, a province, or the city again. */
  other?: string;
}

const nationAsCountry = ({ country, state }: Reading): Region => (country === UK ? { country } : { country, state });

/** Every meaning a place's region may have. A country field settles which one it is. */
function regionsOf(place: VenuePlace): Region[] {
  const text = regionName(place.state);
  const country = regionName(place.country);
  const stated: Region[] = [...(STATE_READINGS.get(text) ?? []), ...(COUNTRY_READINGS.get(text) ?? [])].map(nationAsCountry);
  const regions = stated.length > 0 ? stated : [text && text !== regionName(place.city) ? { other: text } : {}];
  const countries = (COUNTRY_READINGS.get(country) ?? STATE_READINGS.get(country) ?? []).map((r) => r.country);
  // A country that is not recognised is still a different one from any other, unless the state already settles it.
  if (countries.length === 0 && country && stated.length === 0) countries.push(country);
  if (countries.length === 0) return regions;
  const settled = regions.filter((r) => !r.country || countries.includes(r.country));
  return (settled.length > 0 ? settled : [{}]).map((r) => ({ ...r, country: countries[0] }));
}

/**
 * Whether two regions can be one. A state does not fit a place that states
 * none: an empty state means a place that has none. Nor does a district fit a
 * country it does not state, since which country it is in is not known.
 */
function regionsFit(a: Region, b: Region): boolean {
  if (a.state !== b.state) return false;
  if (a.country && b.country && a.country !== b.country) return false;
  if (a.other && b.other) return a.other === b.other;
  return !(a.other && !a.country && b.country) && !(b.other && !b.country && a.country);
}

function sameRegion(a: VenuePlace, b: VenuePlace): boolean {
  const [text, country] = [regionName(a.state), regionName(a.country)];
  // One text means one region, even when only one side states the country that
  // settles it: "MI" is Milan's province beside Italy and Michigan alone.
  if (text && text === regionName(b.state) && (!country || !regionName(b.country))) return true;
  // "GA" is Georgia and Gabon. Beside a place that states no region only the
  // state is meant, and a state does not fit there.
  const [ours, theirs] = [regionsOf(a), regionsOf(b)];
  const unplaced = (place: VenuePlace) => !regionName(place.state) && !regionName(place.country);
  if ((unplaced(a) && theirs.some((r) => r.state)) || (unplaced(b) && ours.some((r) => r.state))) return false;
  return ours.some((x) => theirs.some((y) => regionsFit(x, y)));
}

/** The ways a venue's name may write its state: as the row does, and as each code and name of it. */
function stateSpellings(place: VenuePlace): string[][] {
  const text = regionName(place.state);
  if (!text) return [];
  const names = [
    ...(STATE_READINGS.get(text) ?? []).flatMap((r) => [r.code!, r.state!]),
    ...(COUNTRY_READINGS.get(text) ?? []).map((r) => r.country),
  ];
  return [words(place.state), ...names.map((name) => name.split(" "))];
}

/** Whether two venues are in the same city. An unstated city is never the same as another. */
export function samePlace(a: VenuePlace, b: VenuePlace): boolean {
  const city = placeKey(a.city);
  return city !== "" && city === placeKey(b.city) && sameRegion(a, b);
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

/** The name a venue is compared by. A name of symbols only ("!!!") is compared as written. */
function roomKey(name: string, place: VenuePlace): string {
  return nameKey(roomWords(name, place)) || name.trim().toLowerCase();
}

/** Whether two venues are the same room, by the rule above. */
export function sameRoom(a: WantedVenue, b: WantedVenue): boolean {
  const key = roomKey(a.name, a);
  return key !== "" && samePlace(a, b) && key === roomKey(b.name, b);
}

const plainName = (name: string): string => words(name).join(" ") || name.trim().toLowerCase();

/** The place of a venue listed on an item (a festival): the venue's own when it states a city, else the item's. */
export function listedVenue(item: VenuePlace, venue: WantedVenue): WantedVenue {
  return { name: venue.name, ...placeOf(venue.city ? venue : item) };
}

const placeOf = ({ city, state, country }: VenuePlace): VenuePlace => ({ city, state, country });

const sameText = (a: unknown, b: unknown): boolean => String(a ?? "").trim().toLowerCase() === String(b ?? "").trim().toLowerCase();

/** Whether every word of the shorter name is in the longer one. */
function contains(a: string[], b: string[]): boolean {
  const [shorter, longer] = a.length <= b.length ? [a, b] : [b, a];
  return shorter.length > 0 && shorter.every((w) => longer.includes(w));
}

function whyPossible(wanted: WantedVenue, stored: EntitySearchResult): string | null {
  const place = placeLabel(stored);
  if (!samePlace(wanted, stored)) {
    const near = placeKey(wanted.city) === placeKey(stored.city) || sameRegion(wanted, stored);
    return near && roomKey(wanted.name, wanted) === roomKey(stored.name, stored) ? `has this name in ${place}` : null;
  }
  const address = nameKey(words(wanted.address));
  if (address !== "" && address === nameKey(words(stored.address))) return "is at this address";
  const [a, b] = [wanted, stored].map((v) =>
    withoutArticle(roomWords(v.name, v)).map((w) => NAME_ABBREVIATIONS.get(w) ?? w),
  );
  return contains(a, b) || similarityScore(a.join(" "), b.join(" ")) >= 0.7 ? "has a similar name in this city" : null;
}

/** Whether one of two different rooms keeps the other out of the catalogue. */
export function takesName(a: WantedVenue, b: WantedVenue): boolean {
  return !sameRoom(a, b) && sameText(a.name, b.name) && sameText(a.city, b.city);
}

/**
 * Whether an API that does not compare states takes one of two different rooms
 * for the other when a show names it. Wider than what it matches, so that it is
 * never asked.
 */
export function isSameNameElsewhere(a: WantedVenue, b: WantedVenue): boolean {
  const key = nameKey(words(a.name));
  return key !== "" && !sameRoom(a, b) && sameText(a.city, b.city) && key === nameKey(words(b.name));
}

/** A venue's place for a message: its country stands in for a state it does not have. */
export function placeLabel(place: VenuePlace): string {
  return [place.city, place.state || place.country].filter(Boolean).join(", ");
}

/** Decides among search results. The stated name itself wins over another spelling of it, then the oldest row. */
export function matchVenue<T extends EntitySearchResult>(wanted: WantedVenue, stored: T[]): VenueMatch<T> {
  const spelled = nameKey(words(wanted.name));
  const rank = (v: T): number => (sameText(v.name, wanted.name) ? 0 : nameKey(words(v.name)) === spelled ? 1 : 2);
  const venue = stored
    .filter((v) => sameRoom(wanted, v))
    .sort((a, b) => rank(a) - rank(b) || a.id - b.id)[0];
  if (venue) return { venue, sameName: rank(venue) === 0, possible: [] };

  const possible = stored.flatMap((v) => {
    const why = whyPossible(wanted, v);
    return why ? [{ venue: v, why }] : [];
  });
  return {
    sameName: false,
    possible,
    nameTakenBy: stored.find((v) => takesName(v, wanted)),
    sameNameElsewhere: stored.find((v) => isSameNameElsewhere(v, wanted)),
  };
}

/** Why a venue whose name is taken cannot be created, for the item's error. */
export function nameTakenError(venue: EntitySearchResult): string {
  return printable(
    `"${venue.name}" is stored in ${placeLabel(venue)} (ID ${venue.id}). If that is the venue, state its place as stored; ` +
      "if not, it cannot be created, because the catalogue holds one venue per name and city name, whatever the state",
  );
}

/** One line per possible venue, for a preview that is about to call the venue new. */
export function possibleVenueNotes(possible: PossibleVenue<EntitySearchResult>[]): string[] {
  return possible.map(
    ({ venue, why }) => printable(`"${venue.name}" (ID ${venue.id}) ${why}; if it is the same room, use that name, city and state`),
  );
}

/**
 * Finds the stored venue a batch entry is. The search returns the ten most
 * similar names of any city, so unless the stated name is found, the bare name
 * and the bare name with its city are searched for as well. Throws a
 * LookupError when a search fails: nothing is then known about the venue.
 */
export async function findVenue(client: APIClient, wanted: WantedVenue): Promise<VenueMatch<EntitySearchResult>> {
  const bare = withoutArticle(roomWords(wanted.name, wanted)).join(" ");
  const city = words(wanted.city).join(" ");
  const queries = new Map([wanted.name, bare, city && bare && `${bare} ${city}`].filter(Boolean).map((q) => [plainName(q), q]));
  queries.delete(plainName(wanted.name));
  return lookup(`venue "${wanted.name}"`, async () => {
    const found = new Map<number, EntitySearchResult>();
    let match: VenueMatch<EntitySearchResult> = { sameName: false, possible: [] };
    for (const query of [wanted.name, ...queries.values()]) {
      for (const venue of await searchVenuesByName(client, query)) if (!found.has(venue.id)) found.set(venue.id, venue);
      match = matchVenue(wanted, [...found.values()]);
      if (match.sameName) break;
    }
    return match;
  });
}
