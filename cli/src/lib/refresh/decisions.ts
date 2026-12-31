/**
 * The decisions file: a reviewer's answers to the questions a refresh asked.
 *
 *   { "34": {
 *       "listings": {
 *         "2027-01-15 tm-event:elevated": { "skip": "drag show" },
 *         "2027-02-09 tm-event:mardi-gras": { "acts": ["Beth McKee", "The Brackish Horns"], "title": "Mardi Gras Mambo" },
 *         "2027-02-20 tm-event:jose-james": { "show": 18220 },
 *         "2027-02-20 tm-event:jose-james-2": { "show": "new" },
 *         "2027-02-26 tm-event:emo-night": { "acts": ["DJ Example"], "title": "Emo Night", "is_party_night": true, "night_kind": "dance party" } },
 *       "artists": { "Space Kid": "new", "tearyeyes": 16078, "DJ Example": { "text_only": true, "act_kind": "DJ set" } },
 *       "ignore_times": true } }
 *
 * Venues are keyed by id, listings by the key the report prints, artists by
 * the name the feed gives. "text_only" alone answers for a name whose kind the
 * source does not state.
 */
import { textMarkProblem } from "../festivalLineup";
import { nightMarksProblem } from "../textActs";
import { isId, isObject, object, onlyKeys, venueEntries } from "./json";
import { nameKey } from "./names";

export interface ListingDecision {
  /** Why the listing is not a show to store. */
  skip?: string;
  /** The bill, in order, in place of the feed's. Empty when nobody is named, which needs a title. */
  acts?: string[];
  /** The stored show this listing is, or "new" when it is none of them. */
  show?: number | "new";
  /** The new show's own title; without it none is stored. */
  title?: string;
  /** Whether it is a party night. Stated here or not at all. */
  is_party_night?: boolean;
  /** The kind of night, in the source's words. */
  night_kind?: string;
}

/** A name with no artist page, and what the source calls it. */
export interface TextOnlyDecision {
  text_only: true;
  act_kind?: string;
}

/** "new", the id of the stored artist, or that the name is text only. */
export type ArtistDecision = "new" | number | TextOnlyDecision;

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

const isText = (value: unknown): value is string => typeof value === "string" && value.trim() !== "";

function artistDecision(value: unknown, where: string): ArtistDecision {
  if (value === "new" || isId(value)) return value;
  if (value === "text_only") return { text_only: true };
  if (!isObject(value)) throw new Error(`${where}: say "new", the stored artist's id, or "text_only"`);
  onlyKeys(value, ["text_only", "act_kind"], where);
  if (value.text_only !== true) throw new Error(`${where}: text_only must be true`);
  const problem = textMarkProblem(value);
  if (problem) throw new Error(`${where}: ${problem}`);
  if (value.act_kind === undefined) return { text_only: true };
  if (!isText(value.act_kind)) throw new Error(`${where}: act_kind must be the source's words; leave it out when it states none`);
  return { text_only: true, act_kind: value.act_kind.trim() };
}

function listingDecision(value: unknown, where: string): ListingDecision {
  const d = object(value, where);
  onlyKeys(d, ["skip", "acts", "show", "title", "is_party_night", "night_kind"], where);
  if (d.skip !== undefined) {
    if (!isText(d.skip)) throw new Error(`${where}: skip must say why`);
    if (Object.keys(d).length > 1) throw new Error(`${where}: skip stands alone`);
    return { skip: d.skip.trim() };
  }
  const decision: ListingDecision = {};
  if (d.acts !== undefined) {
    if (!Array.isArray(d.acts) || !d.acts.every(isText)) throw new Error(`${where}: acts must be a list of names`);
    if (d.acts.length === 0 && d.title === undefined) throw new Error(`${where}: with nobody in acts, the night needs its title`);
    decision.acts = d.acts.map((name: string) => name.trim());
    if (new Set(decision.acts.map(nameKey)).size !== decision.acts.length) throw new Error(`${where}: acts names one act twice`);
  }
  if (d.show !== undefined) {
    if (d.show !== "new" && !isId(d.show)) throw new Error(`${where}: show must be a stored show's id, or "new"`);
    decision.show = d.show;
  }
  if (d.title !== undefined) {
    if (!isText(d.title)) throw new Error(`${where}: title must be text`);
    decision.title = d.title.trim();
  }
  const problem = nightMarksProblem(d);
  if (problem) throw new Error(`${where}: ${problem}`);
  if (d.is_party_night !== undefined) decision.is_party_night = d.is_party_night as boolean;
  if (d.night_kind !== undefined) decision.night_kind = (d.night_kind as string).trim();
  if (Object.keys(decision).length === 0) throw new Error(`${where} needs skip, acts, show, title, is_party_night or night_kind`);
  return decision;
}

/** Parse a decisions file into each venue's decisions, by venue id. Throws on anything it does not know. */
export function parseDecisions(text: string): Map<number, VenueDecisions> {
  const venues = new Map<number, VenueDecisions>();
  for (const [id, value] of venueEntries(text, "decisions")) {
    const venue = object(value, `venue ${id}`);
    onlyKeys(venue, ["listings", "artists", "ignore_times"], `venue ${id}`);
    const decisions = noDecisions();
    for (const [key, d] of Object.entries(object(venue.listings ?? {}, `venue ${id} listings`))) {
      decisions.listings.set(key, listingDecision(d, `venue ${id}, listing "${key}"`));
    }
    for (const [name, answer] of Object.entries(object(venue.artists ?? {}, `venue ${id} artists`))) {
      decisions.artists.set(nameKey(name), { name, answer: artistDecision(answer, `venue ${id}, artist "${name}"`) });
    }
    if (venue.ignore_times !== undefined && typeof venue.ignore_times !== "boolean") throw new Error(`venue ${id}: ignore_times must be true or false`);
    decisions.ignoreTimes = venue.ignore_times === true;
    venues.set(id, decisions);
  }
  return venues;
}
