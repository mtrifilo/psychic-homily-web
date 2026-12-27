/**
 * The decisions file: a reviewer's answers to the questions a refresh asked.
 *
 *   { "34": {
 *       "listings": {
 *         "2027-01-15 tm-event:elevated": { "skip": "drag show" },
 *         "2027-02-09 tm-event:mardi-gras": { "acts": ["Beth McKee", "The Brackish Horns"] },
 *         "2027-02-20 tm-event:jose-james": { "show": 18220 } },
 *       "artists": { "Space Kid": "new", "tearyeyes": 16078 },
 *       "ignore_times": true } }
 *
 * Venues are keyed by id, listings by the key the report prints, artists by
 * the name the feed gives.
 */
import { nameKey } from "./names";

export interface ListingDecision {
  /** Why the listing is not a show to store. */
  skip?: string;
  /** The bill, in order, in place of the feed's. */
  acts?: string[];
  /** The stored show this listing is. */
  show?: number;
}

/** "new", or the id of the stored artist. */
export type ArtistDecision = "new" | number;

export interface VenueDecisions {
  listings: Map<string, ListingDecision>;
  /** By nameKey of the feed's name. */
  artists: Map<string, { name: string; answer: ArtistDecision }>;
  /** The feed's clock is not the start at this venue: no time is filled or corrected. */
  ignoreTimes: boolean;
}

export function noDecisions(): VenueDecisions {
  return { listings: new Map(), artists: new Map(), ignoreTimes: false };
}

type Json = Record<string, unknown>;

function object(value: unknown, where: string): Json {
  if (value === null || typeof value !== "object" || Array.isArray(value)) throw new Error(`${where} must be an object`);
  return value as Json;
}

/** A misspelled key would otherwise drop an answer without a word. */
function onlyKeys(value: Json, known: string[], where: string): void {
  const unknown = Object.keys(value).find((key) => !known.includes(key));
  if (unknown !== undefined) throw new Error(`${where}: "${unknown}" is not one of ${known.join(", ")}`);
}

const isId = (value: unknown): value is number => Number.isSafeInteger(value) && (value as number) > 0;
const isText = (value: unknown): value is string => typeof value === "string" && value.trim() !== "";

function listingDecision(value: unknown, where: string): ListingDecision {
  const d = object(value, where);
  onlyKeys(d, ["skip", "acts", "show"], where);
  if (d.skip !== undefined) {
    if (!isText(d.skip)) throw new Error(`${where}: skip must say why`);
    if (d.acts !== undefined || d.show !== undefined) throw new Error(`${where}: skip stands alone`);
    return { skip: d.skip.trim() };
  }
  const decision: ListingDecision = {};
  if (d.acts !== undefined) {
    if (!Array.isArray(d.acts) || d.acts.length === 0 || !d.acts.every(isText)) throw new Error(`${where}: acts must be a list of names`);
    decision.acts = d.acts.map((name: string) => name.trim());
    if (new Set(decision.acts.map(nameKey)).size !== decision.acts.length) throw new Error(`${where}: acts names one act twice`);
  }
  if (d.show !== undefined) {
    if (!isId(d.show)) throw new Error(`${where}: show must be a show id`);
    decision.show = d.show;
  }
  if (decision.acts === undefined && decision.show === undefined) throw new Error(`${where} needs skip, acts or show`);
  return decision;
}

/** Parse a decisions file into each venue's decisions, by venue id. Throws on anything it does not know. */
export function parseDecisions(text: string): Map<number, VenueDecisions> {
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch (err) {
    throw new Error(`the decisions file is not JSON: ${err instanceof Error ? err.message : String(err)}`);
  }
  const venues = new Map<number, VenueDecisions>();
  for (const [id, value] of Object.entries(object(parsed, "the decisions file"))) {
    if (!/^[1-9]\d*$/.test(id)) throw new Error(`the decisions file: "${id}" is not a venue id`);
    const venue = object(value, `venue ${id}`);
    onlyKeys(venue, ["listings", "artists", "ignore_times"], `venue ${id}`);
    const decisions = noDecisions();
    for (const [key, d] of Object.entries(object(venue.listings ?? {}, `venue ${id} listings`))) {
      decisions.listings.set(key, listingDecision(d, `venue ${id}, listing "${key}"`));
    }
    for (const [name, answer] of Object.entries(object(venue.artists ?? {}, `venue ${id} artists`))) {
      if (answer !== "new" && !isId(answer)) throw new Error(`venue ${id}, artist "${name}": say "new" or the stored artist's id`);
      decisions.artists.set(nameKey(name), { name, answer });
    }
    if (venue.ignore_times !== undefined && typeof venue.ignore_times !== "boolean") throw new Error(`venue ${id}: ignore_times must be true or false`);
    decisions.ignoreTimes = venue.ignore_times === true;
    venues.set(Number(id), decisions);
  }
  return venues;
}
