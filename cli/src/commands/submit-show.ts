import { APIClient, APIError } from "../lib/api";
import { lookup, lookupFailure, once } from "../lib/lookup";
import { findVenue, isSameNameElsewhere, nameTakenError, placeLabel, possibleVenueNotes, samePlace, sameRoom, takesName, type WantedVenue } from "../lib/venueMatch";
import type { EnvironmentConfig } from "../lib/types";
import { validateShow } from "../lib/schemas";
import { searchArtistsByName, similarityScore, checkShowDuplicate, compareFields } from "../lib/duplicates";
import type { ShowDuplicateResult } from "../lib/duplicates";
import { TagResolver, formatTagsPreview, formatFuzzyWarning } from "../lib/tags";
import type { TagInput, ResolvedTag } from "../lib/tags";
import * as display from "../lib/display";
import { green, yellow, dim, gray } from "../lib/ansi";
import { knownTimezone, resolveVenueTimezone, localTimeToUTC } from "../lib/timezone";
import type { WrittenVenue } from "./submit-venue";
import { venueZones, type VenueZone, type ZoneOf, type ZonePlace } from "../lib/venueZone";
import { isValidSetType, statedSlot } from "../lib/setType";
import { readEventDate, resolveShowTimes } from "../lib/showTimes";
import type { ShowTimes, ShowTimesRefusal } from "../lib/showTimes";
import { reportSameNightOtherRooms } from "../lib/sameNightOtherRoom";
import { DATE_ONLY_CLOCK, reportSameRoomOtherTime } from "../lib/sameRoomOtherTime";
import {
  SHOW_EVENT_DATE_BOUND_MONTHS,
  isBeyondShowEventDateBound,
  showEventDateBound,
} from "../lib/dateBound";
import { TICKET_REUSE_SCAN_CAP, batchTicketURLReuse, findTicketURLReuse } from "../lib/ticketReuse";
import type { TicketURLLookupCache, TicketURLReuse } from "../lib/ticketReuse";
import { printable, reportArtistNameFlags } from "../lib/artistNameFlags";
import { isSettled, resolveSettledAct } from "../lib/settledAct";
import { artistsNamed, hasArtistPageWarning, textActsBody, type ArtistsNamed, type TextActBody, type TextOnlyMark } from "../lib/textActs";

/**
 * Normalize a date string to an ISO 8601 UTC timestamp.
 *
 * A date with no time of day takes 20:00 venue-local, the repo's convention for
 * "the source stated a day and no clock". A date with a naive time takes that
 * time, read venue-local. A date that already states a zone names its own
 * instant and is passed through.
 *
 * Anything else is returned unchanged, which sends it to the API to be rejected
 * per show rather than guessed at here. `readEventDate` is deliberately strict
 * about the shapes above, so a value that reaches this branch is one no reader
 * in this repo can place on a calendar; the dry run prints it on the Anchored
 * line and `resolveShowTimes` refuses the show's times for the same reason.
 *
 * The same goes for a date that needs a zone when none is known: it is returned
 * unchanged, never read in a default one.
 *
 * @param date     - Date string (YYYY-MM-DD, YYYY-MM-DDTHH:MM, or full ISO 8601)
 * @param state    - Venue state, used only when no venue timezone is known
 * @param timezone - The venue's IANA timezone. This is the authority: see
 *                   knownTimezone.
 */
export function normalizeDate(
  date: string,
  state?: string,
  timezone?: string,
): string {
  const zone = knownTimezone({ state, timezone });
  if (zone === undefined) return date;
  const reading = readEventDate(date, zone);
  if (reading === null) return date;

  switch (reading.kind) {
    case "day":
      return localTimeToUTC(reading.day, DATE_ONLY_CLOCK, zone);
    case "local":
      return localTimeToUTC(reading.day, reading.time, zone);
    case "instant":
      return date;
  }
}

// -- Types -------------------------------------------------------------------

interface ShowArtistInput extends TextOnlyMark {
  name: string;
  is_headliner?: boolean;
  /**
   * Curated bill role. Absent means the slot is unknown, which is what the API
   * records when the key is omitted; a default here would publish a guess.
   */
  set_type?: string;
  /** The stored artist this act is, or that none is: see SettledAct. */
  id?: number;
  new?: boolean;
}

interface ShowVenueInput {
  name: string;
  city?: string;
  state?: string;
  /** Not a field a show can create a venue with; read to tell a US state code from a foreign one. */
  country?: string;
  address?: string;
}

interface ShowInput {
  event_date: string;
  title?: string;
  city: string;
  state: string;
  /**
   * The advance price when a door price is also stated, otherwise the show's
   * only price.
   */
  price?: number;
  /**
   * The price at the door, carried ONLY when the source states one separately
   * from the advance price. Never derived from `price`.
   */
  door_price?: number;
  /**
   * The stated door time as a LOCAL WALL CLOCK ("7:00 PM"), not an instant. The
   * `shows.doors_at` column it feeds holds a UTC instant; the conversion is
   * buildShowPayload's, because only there is the venue's timezone known.
   */
  doors_at?: string;
  /** The stated music time, same shape and same conversion as `doors_at`. */
  music_at?: string;
  age_requirement?: string;
  description?: string;
  ticket_url?: string;
  /**
   * Marks the one show whose far-future date a person has confirmed. Sent as
   * the API's override only when the run also passes --allow-far-future, so the
   * flag alone never lifts the bound for a whole batch.
   */
  allow_far_future_date?: boolean;
  /** Stated, never read off an empty bill or a kind: a concert can have no artist page too. */
  is_party_night?: boolean;
  /** The kind of night in the source's own words. */
  night_kind?: string;
  /** The whole bill, in order. An entry marked text_only gets no artist. */
  artists: ShowArtistInput[];
  venues: ShowVenueInput[];
  tags?: TagInput[];
}

interface ResolvedArtist {
  id?: number;
  name: string;
  is_headliner?: boolean;
  set_type?: string;
  status: "existing" | "new";
  confidence?: number;
}

interface ResolvedVenue {
  id?: number;
  name: string;
  city?: string;
  state?: string;
  address?: string;
  /**
   * The matched venue's stored IANA timezone. Present only for an "existing"
   * match that has one. Never sent in the payload: it is a property of the
   * venue row, not of the show.
   */
  timezone?: string;
  /**
   * The matched venue ROW's state, as opposed to `state` above, which is the
   * one the batch stated and is only used to create a venue. Present only for
   * an "existing" match, and empty-string when the row carries no state, which
   * is the value the read surfaces judge the show's zone on.
   */
  matchedState?: string;
  /** The matched venue row's city and country, for its zone. */
  matchedCity?: string;
  matchedCountry?: string;
  /**
   * The batch's street address for a matched venue whose stored address is
   * empty: what --confirm writes onto that venue. Absent when nothing would be
   * written; `addressNote` then says why, if the batch carried an address.
   */
  addressFill?: string;
  addressNote?: string;
  /** For a venue the catalogue does not have: stored venues that may still be it. */
  possible?: string[];
  /** For a venue that cannot be created: why. */
  refused?: string;
  /** For a new venue the API would take for a stored one in a same-named city: that venue. */
  elsewhere?: string;
  status: "existing" | "new";
}

/**
 * Whether a value reads as a street line: a house number and letters, of
 * plausible length, not a P.O. box. "TBA" or "DM for address" is not one.
 */
export function usableStreet(value: string): boolean {
  return (
    value.length >= 4 &&
    value.length <= 200 &&
    /\p{N}/u.test(value) &&
    /\p{L}/u.test(value) &&
    !/\bp\.?\s*o\.?\s*box\b|\bpost\s+office\s+box\b/i.test(value)
  );
}

/**
 * Decides whether a batch address may fill a matched venue's address.
 *
 * Only an EMPTY address is ever filled, so a venue's stored address is never
 * replaced by an ingest. The stored name must be the stated one (`exactName`),
 * not another spelling of it, and the matched venue must be in the batch
 * venue's place, since chains share names across cities. The address must read as a street line. The search API
 * withholds the address of an unverified venue, which makes "empty"
 * unknowable there, so an unverified match is never written either. Each
 * refusal comes back as a note.
 */
export function planVenueAddress(
  proposed: string | undefined,
  batch: { city?: unknown; state?: unknown },
  match: { verified?: unknown; address?: unknown; city?: unknown; state?: unknown; exactName?: boolean },
): { addressFill?: string; addressNote?: string } {
  const address = typeof proposed === "string" ? proposed.trim() : "";
  if (!address) return {};
  if (match.exactName !== true) {
    return { addressNote: "address not written: the venue is stored under another spelling of its name" };
  }
  if (!usableStreet(address)) {
    return { addressNote: `address not written: "${address}" is not a street line` };
  }
  if (!samePlace(batch, match)) {
    return {
      addressNote: `address not written: the matched venue is in ${String(match.city ?? "?")}, ${String(match.state ?? "?")}, not ${String(batch.city ?? "?")}, ${String(batch.state ?? "?")}`,
    };
  }
  if (match.verified !== true) {
    return {
      addressNote:
        "address not written: the venue is unverified, so the API does not say whether it already has one",
    };
  }
  const stored = typeof match.address === "string" ? match.address.trim() : "";
  const [cmp] = compareFields({ address: stored }, { address }, ["address"]);
  switch (cmp.status) {
    case "new_info":
      return { addressFill: address };
    case "already_set":
      return { addressNote: `address kept: the venue already has "${stored}"` };
    default:
      return {};
  }
}

/** A text-only name as it is sent, and the stored artists of that name. For the preview only. */
interface PlannedTextAct extends TextActBody {
  pages: { id: number; name: string }[];
}

export interface ShowPlan {
  input: ShowInput;
  /** The artists on the bill. A text-only name is never among them. */
  artists: ResolvedArtist[];
  textActs?: PlannedTextAct[];
  venues: ResolvedVenue[];
  valid: boolean;
  errors: string[];
  /** A lookup failed, so nothing is known about this show and `valid` is false. */
  lookupFailed?: boolean;
  duplicate?: ShowDuplicateResult;
  /**
   * Set only for a show past the far-future bound when the run was given
   * --allow-far-future: the payload then carries the API's override.
   */
  allowFarFuture?: boolean;
  /** The duplicate was stored on the America/Phoenix default, so its start is wrong and no time is filled beside it. */
  storedInDefaultZone?: boolean;
  /** The zone of the first venue, in which every local date and clock of the show is read; or why none is known. */
  zone?: VenueZone;
  /** Other shows at the same room on another date with this ticket URL. */
  ticketReuse?: TicketURLReuse[];
  /** Why the ticket URL check could not be completed, when it could not. */
  ticketReuseNote?: string;
  /** Indices of other shows in this run with the same room and ticket URL on another date. */
  batchTicketReuse?: number[];
}

/** A venue item of the same run that is not in the catalogue yet. */
export interface PlannedVenue {
  name: string;
  city: string;
  state?: string;
  country?: string;
}

export interface SubmitShowsOptions {
  /**
   * Permit the far-future override. It is sent only for a show past the bound
   * whose input also carries "allow_far_future_date": true.
   */
  allowFarFuture?: boolean;
  /** Venues a confirmed run creates before its shows; they answer no lookup in a dry run. */
  plannedVenues?: PlannedVenue[];
  /** Venues with an ID whose place this run writes before its shows, as it is then. In a
   * confirmed run too, so that it decides by what the dry run decided by. */
  writtenVenues?: WrittenVenue[];
  /** The instant the bound is measured from; tests pin it. */
  now?: Date;
}

export interface SubmitShowsResult {
  plans: ShowPlan[];
  created: number;
  /**
   * Errors: an invalid show or a failed lookup (dry run included), a create the
   * API refused, an existing show whose missing times could not be filled, and
   * a venue address that could not be filled. The last is one per venue, on top
   * of the outcome of the shows that state it.
   */
  failed: number;
  /** Shows that already exist and needed nothing, or got what they lacked. */
  skipped: number;
}

// -- Core logic (exported for testing) ---------------------------------------

/** Parse JSON input into an array of show objects. */
export function parseShowInput(jsonStr: string): ShowInput[] {
  let parsed: unknown;
  try {
    parsed = JSON.parse(jsonStr);
  } catch {
    throw new Error("Invalid JSON input");
  }

  if (Array.isArray(parsed)) {
    return parsed as ShowInput[];
  }
  return [parsed as ShowInput];
}

/**
 * Resolve artists against the API, returning resolved entries with IDs when
 * found. An act that is already settled is never matched to a similar name, and
 * a text-only name is left out: it is no artist.
 * Throws when a read fails or a stated id is another artist's.
 */
export async function resolveArtists(
  client: APIClient,
  artists: ShowArtistInput[],
): Promise<ResolvedArtist[]> {
  const resolved: ResolvedArtist[] = [];

  for (const artist of artists) {
    if (artist.text_only) continue;
    if (isSettled(artist)) {
      const stored = await resolveSettledAct(client, artist);
      resolved.push({
        ...(stored ? { id: stored.id, confidence: 1 } : {}),
        name: stored?.name ?? artist.name,
        is_headliner: artist.is_headliner,
        set_type: artist.set_type,
        status: stored ? "existing" : "new",
      });
      continue;
    }
    const results = await lookup(`artist "${artist.name}"`, () => searchArtistsByName(client, artist.name));
    // Find best match by similarity score, require >= 0.7
    const best = results
      .map((r) => ({ ...r, score: similarityScore(artist.name, r.name) }))
      .filter((r) => r.score >= 0.7)
      .sort((a, b) => b.score - a.score)[0];

    if (best) {
      resolved.push({
        id: best.id,
        name: best.name,
        is_headliner: artist.is_headliner,
        set_type: artist.set_type,
        status: "existing",
        confidence: best.score,
      });
    } else {
      resolved.push({
        name: artist.name,
        is_headliner: artist.is_headliner,
        set_type: artist.set_type,
        status: "new",
      });
    }
  }

  return resolved;
}

/**
 * Resolve venues against the API, returning resolved entries with IDs when
 * found. Throws a LookupError when a search fails.
 */
export async function resolveVenues(
  client: APIClient,
  venues: ShowVenueInput[],
): Promise<ResolvedVenue[]> {
  const resolved: ResolvedVenue[] = [];

  for (const venue of venues) {
    const { venue: best, sameName, possible, nameTakenBy, sameNameElsewhere } = await findVenue(client, venue);

    if (best) {
      resolved.push({
        id: best.id,
        name: best.name,
        city: venue.city,
        state: venue.state,
        address: venue.address,
        timezone:
          typeof best.timezone === "string" ? best.timezone : undefined,
        matchedState:
          typeof best.state === "string" ? best.state : undefined,
        matchedCity: typeof best.city === "string" ? best.city : undefined,
        matchedCountry: typeof best.country === "string" ? best.country : undefined,
        ...planVenueAddress(
          venue.address,
          { city: venue.city, state: venue.state },
          {
            verified: best.verified,
            address: best.address,
            city: best.city,
            state: best.state,
            exactName: sameName,
          },
        ),
        status: "existing",
      });
    } else {
      resolved.push({
        name: venue.name,
        city: venue.city,
        state: venue.state,
        address: venue.address,
        ...(possible.length > 0 ? { possible: possibleVenueNotes(possible) } : {}),
        ...(nameTakenBy ? { refused: nameTakenError(nameTakenBy) } : {}),
        ...(sameNameElsewhere ? { elsewhere: `"${quoteLineValue(sameNameElsewhere.name)}" (ID ${sameNameElsewhere.id}) in ${quoteLineValue(placeLabel(sameNameElsewhere))}` } : {}),
        status: "new",
      });
    }
  }

  return resolved;
}

/**
 * The place whose zone every local date and clock on this show is read in: the
 * first venue's.
 *
 * When the venue already exists, its OWN row decides, because that row is what
 * the read surfaces render from: `showTimingInput` in
 * frontend/features/shows/utils.ts passes `venue.state ?? show.state` and the
 * venue's `timezone` to the same resolution this writer uses. A stored empty
 * state is an answer, not a gap, and falling through it to the state the batch
 * happened to claim is how a venue gets written in a zone its page will not
 * print. Only a venue this run is about to CREATE has no row to read, and then
 * the stated location is all there is, and all the API is given.
 */
export function firstVenuePlace(venues: ResolvedVenue[], input: { state: string; venues: ShowVenueInput[] }): ZonePlace & { timezone?: string } {
  const matched = venues[0];
  if (matched?.id !== undefined) {
    // `??`, not `||`: a stored empty state is the row's answer and the read
    // surfaces honour it. Only an ABSENT one falls through, which is the same
    // gesture `showTimingInput` makes with `venue?.state ?? show.state`.
    return {
      city: matched.matchedCity,
      state: matched.matchedState ?? input.state,
      country: matched.matchedCountry,
      timezone: matched.timezone,
    };
  }
  // The API gets no country with a show, so it places the venue without one.
  const stated = input.venues[0];
  return { city: stated?.city, state: stated?.state || input.state, unsentCountry: stated?.country };
}

/** The zone a built plan's clocks are read in, undefined when none is known. */
function planTimezone(plan: ShowPlan): string | undefined {
  return plan.zone ? plan.zone.timezone : knownTimezone(firstVenuePlace(plan.venues, plan.input));
}

/** The venues this run stores or corrects before its shows, and the zones it has read. */
interface VenueContext {
  planned: PlannedVenue[];
  written: WrittenVenue[];
  zoneOf: ZoneOf;
}

/** The first venue's zone. A venue whose place an item of the same run writes is placed as the item leaves it. */
async function firstVenueZone(venues: ResolvedVenue[], input: ShowInput, { planned, written, zoneOf }: VenueContext): Promise<VenueZone> {
  const item = plannedItem(venues[0], planned) ?? writtenVenue(venues[0], written);
  try {
    if (item) return await zoneOf({ city: item.city, state: item.state, country: item.country }, true);
    return await zoneOf(firstVenuePlace(venues, input));
  } catch (err) {
    if (!statesInstant(input)) throw err;
    return { why: lookupFailure(err) };
  }
}

/** Whether event_date states its own offset, so that no zone is needed to store it. */
const statesInstant = (input: ShowInput): boolean => readEventDate(input.event_date, "UTC")?.kind === "instant";

/** The place an item of this run writes on a venue with an ID, if one does. */
function writtenVenue(venue: ResolvedVenue, written: WrittenVenue[]): WrittenVenue | undefined {
  return venue.id === undefined ? undefined : written.find((v) => v.id === venue.id);
}

/** The venue item of this run that creates the venue, if one does. */
function plannedItem(venue: ResolvedVenue, planned: PlannedVenue[]): PlannedVenue | undefined {
  return venue.id === undefined ? planned.find((p) => sameRoom(p, venue)) : undefined;
}

/**
 * The door and music instants this plan will store, plus a refusal for every
 * stated time that is not being stored.
 *
 * Exported so the dry run reports exactly what the payload will carry rather
 * than a second derivation of it.
 */
export function planShowTimes(plan: ShowPlan): ShowTimes {
  return resolveShowTimes({
    eventDate: plan.input.event_date,
    statedDoors: plan.input.doors_at,
    statedMusic: plan.input.music_at,
    timezone: planTimezone(plan),
  });
}

/**
 * The instant `event_date` stores.
 *
 * A stated music time IS the show's start, so it anchors the date rather than
 * sitting beside a different one: the status stripe prints the start time from
 * `event_date` and MUSIC from `music_at`
 * (`startTimeFactSegment` / `doorsMusicFactSegment` in
 * frontend/features/shows/components/showStatusStripeCopy.ts), and two clocks
 * for one fact is a contradiction on the page. The 20:00 normalizeDate applies
 * to a date-only input is the convention for "no time known", so a known one
 * replaces it. An `event_date` that states its own time is left alone: the
 * caller stated both.
 */
function showStartInstant(plan: ShowPlan, times: ShowTimes): string {
  const timezone = planTimezone(plan);
  const reading = readEventDate(plan.input.event_date, resolveVenueTimezone(undefined, timezone));
  if (times.musicAt !== undefined && reading?.kind === "day") {
    return times.musicAt;
  }
  return normalizeDate(plan.input.event_date, undefined, timezone);
}

/** Build the API request body for creating a show. */
export function buildShowPayload(plan: ShowPlan): Record<string, unknown> {
  const times = planShowTimes(plan);

  const payload: Record<string, unknown> = {
    event_date: showStartInstant(plan, times),
    city: plan.input.city,
    state: plan.input.state,
    artists: plan.artists.map((a) => {
      const artist: Record<string, unknown> = {};
      if (a.id) artist.id = a.id;
      if (!a.id) artist.name = a.name;
      // A stated role is authoritative and is_headliner is DERIVED from it, so
      // the two halves cannot contradict. An UNSTATED role leaves the key off,
      // which is the only way to tell the API the slot is unknown.
      const role =
        a.set_type !== undefined && isValidSetType(a.set_type)
          ? a.set_type
          : undefined;
      if (role) {
        artist.set_type = role;
        artist.is_headliner = role === "headliner";
      } else if (a.is_headliner !== undefined) {
        artist.is_headliner = a.is_headliner;
      }
      return artist;
    }),
    venues: plan.venues.map((v) => {
      const venue: Record<string, unknown> = {};
      if (v.id) venue.id = v.id;
      if (!v.id) {
        venue.name = v.name;
        if (v.city) venue.city = v.city;
        if (v.state) venue.state = v.state;
        if (v.address) venue.address = v.address;
      }
      return venue;
    }),
  };

  if (plan.input.title) payload.title = plan.input.title;
  // Absence, not truthiness: zero is a price the site prints as "Free".
  if (plan.input.price != null) payload.price = plan.input.price;
  if (plan.input.door_price != null) {
    payload.door_price = plan.input.door_price;
  }
  if (times.doorsAt !== undefined) payload.doors_at = times.doorsAt;
  if (times.musicAt !== undefined) payload.music_at = times.musicAt;
  if (plan.input.age_requirement) payload.age_requirement = plan.input.age_requirement;
  if (plan.input.description) payload.description = plan.input.description;
  if (plan.input.ticket_url) payload.ticket_url = plan.input.ticket_url;
  if (plan.allowFarFuture) payload.allow_far_future_date = true;
  const textActs = textActsBody(plan.input.artists);
  if (textActs.length > 0) payload.text_acts = textActs;
  if (plan.input.night_kind?.trim()) payload.night_kind = plan.input.night_kind.trim();
  if (plan.input.is_party_night) payload.is_party_night = true;

  return payload;
}

/**
 * Refuses, in the plan, every show whose stored instant would be past the
 * far-future bound, unless the run allows it, in which case the show carries
 * the override. Duplicates are left alone: nothing is created for them.
 */
export function applyEventDateBound(plans: ShowPlan[], options: SubmitShowsOptions): void {
  const now = options.now ?? new Date();
  const bound = showEventDateBound(now).toISOString();
  for (const plan of plans) {
    if (!plan.valid || plan.duplicate?.isDuplicate) continue;
    const instant = String(buildShowPayload(plan).event_date);
    if (!isBeyondShowEventDateBound(instant, now)) continue;
    const marked = plan.input.allow_far_future_date === true;
    if (options.allowFarFuture && marked) {
      plan.allowFarFuture = true;
      continue;
    }
    const remedy = options.allowFarFuture
      ? `--allow-far-future is set, but this show does not carry "allow_far_future_date": true, which marks a show whose date is confirmed`
      : marked
        ? `The show carries "allow_far_future_date": true; re-run with --allow-far-future to send it`
        : `If the date is real, add "allow_far_future_date": true to this show and re-run with --allow-far-future`;
    plan.valid = false;
    plan.errors = [
      `event_date: ${quoteSourceValue(instant)} is more than ${SHOW_EVENT_DATE_BOUND_MONTHS} months ahead (the latest date accepted today is ${bound}); the API refuses it. ${remedy}.`,
    ];
  }
}

/** The API's error code for a show refused for its far-future date. */
export const SHOW_EVENT_DATE_BEYOND_BOUND = "SHOW_EVENT_DATE_BEYOND_BOUND";

/**
 * ph's own hint for the API's far-future refusal, recognised by its code
 * rather than its sentence, which is worded for every surface. Null for any
 * other error.
 */
export function farFutureRefusalHint(err: unknown): string | null {
  if (!(err instanceof APIError) || err.errorCode !== SHOW_EVENT_DATE_BEYOND_BOUND) return null;
  return `if the date is confirmed, add "allow_far_future_date": true to this show and re-run with --allow-far-future`;
}

/** How venues are told apart across the shows of one run: by id, and new ones by the first show that names the room. */
function venueKeyer(): (plan: ShowPlan) => string[] {
  const rooms: WantedVenue[] = [];
  return (plan) =>
    plan.venues.map((v, i) => {
      if (v.id !== undefined) return `id:${v.id}`;
      const room = { name: v.name, city: plan.input.venues[i]?.city ?? plan.input.city, state: v.state };
      const known = rooms.findIndex((r) => sameRoom(r, room));
      return `new:${known >= 0 ? known : rooms.push(room) - 1}`;
    });
}

/** The venue-local calendar day a plan's show lands on. */
function planDay(plan: ShowPlan): string {
  const timezone = planTimezone(plan);
  const reading = readEventDate(plan.input.event_date, resolveVenueTimezone(undefined, timezone));
  return reading ? reading.day : String(plan.input.event_date).slice(0, 10);
}

/**
 * Flags, without refusing, a show whose ticket URL already sells another date
 * at the same room: against the catalog, and against the other shows in this
 * run. See TicketURLReuse for why this is a flag.
 */
export async function flagTicketURLReuse(client: APIClient, plans: ShowPlan[]): Promise<void> {
  const creatable = plans.filter((p) => p.valid && !p.duplicate?.isDuplicate);

  const venueKeys = venueKeyer();
  const inRun = batchTicketURLReuse(
    creatable.map((p) => ({
      ticketUrl: p.input.ticket_url,
      venueKeys: venueKeys(p),
      day: planDay(p),
    })),
  );
  for (const [index, others] of inRun) {
    creatable[index].batchTicketReuse = others.map((j) => plans.indexOf(creatable[j]));
  }

  const cache: TicketURLLookupCache = new Map();
  for (const plan of creatable) {
    const venueIds = plan.venues.filter((v) => v.id !== undefined).map((v) => v.id!);
    try {
      const { reuse, truncated, unsupported } = await findTicketURLReuse(
        client,
        plan.input.ticket_url ?? "",
        venueIds,
        plan.input.event_date,
        undefined,
        planTimezone(plan),
        cache,
      );
      if (reuse.length > 0) plan.ticketReuse = reuse;
      if (truncated) {
        plan.ticketReuseNote = `the ticket URL check read its first ${TICKET_REUSE_SCAN_CAP} matching shows and stopped`;
      }
      if (unsupported) {
        plan.ticketReuseNote = "the ticket URL check was skipped: this API does not filter shows by ticket_url";
      }
    } catch (err) {
      const message = err instanceof Error ? err.message : "Unknown error";
      plan.ticketReuseNote = `the ticket URL check failed: ${message}`;
    }
  }
}

/** Only the two columns this path fills, as the API serves them. */
interface StoredShowTimes {
  event_date?: string | null;
  doors_at?: string | null;
  music_at?: string | null;
}

export interface TimeBackfill {
  doorsAt?: string;
  musicAt?: string;
}

/**
 * Which stated times may be written onto a show that already exists.
 *
 * THE INVARIANT: only a column the stored row leaves EMPTY is ever filled. A
 * stored time is the curated value and outranks a re-scrape, so it is never
 * overwritten and never cleared. Returns nothing when the row already answers
 * both questions.
 *
 * The pair is judged as it will END UP, stored plus incoming, because that is
 * what `validateShowTimeOrder` judges on the server
 * (`backend/internal/api/handlers/catalog/show.go`). Filling a doors time that
 * lands after the stored music time would be refused there, so it is not sent.
 */
export function timesToBackfill(
  stored: StoredShowTimes,
  times: ShowTimes,
): TimeBackfill | null {
  const fill: TimeBackfill = {};
  if (!stored.doors_at && times.doorsAt !== undefined) fill.doorsAt = times.doorsAt;
  if (!stored.music_at && times.musicAt !== undefined) fill.musicAt = times.musicAt;
  if (fill.doorsAt === undefined && fill.musicAt === undefined) return null;

  const doors = fill.doorsAt ?? stored.doors_at ?? undefined;
  const music = fill.musicAt ?? stored.music_at ?? undefined;
  if (doors && music && Date.parse(music) < Date.parse(doors)) return null;

  return fill;
}

/**
 * Fill the door and music times an already-existing show is missing.
 *
 * A re-ingest of a calendar that has since published its times is the only way
 * a show created before them ever gets them, and the create path cannot help:
 * the show is a duplicate and is skipped. See `timesToBackfill` for what may be
 * written.
 */
export async function backfillShowTimes(
  client: APIClient,
  showId: number,
  times: ShowTimes,
): Promise<{ fill: TimeBackfill; startsDisagree: boolean } | null> {
  const stored = await client.get<StoredShowTimes>(`/shows/${showId}`);
  const fill = timesToBackfill(stored ?? {}, times);
  if (fill === null) return null;

  const body: Record<string, unknown> = {};
  if (fill.doorsAt !== undefined) body.doors_at = fill.doorsAt;
  if (fill.musicAt !== undefined) body.music_at = fill.musicAt;
  await client.put(`/shows/${showId}`, body);

  // A backfill fills columns; it does NOT move `event_date`, because that would
  // change the instant an existing row is identified by. On the create path a
  // stated music time anchors `event_date` precisely so the show page does not
  // print two different start clocks (see `showStartInstant`). Here it can, and
  // the caller has to say so: the page reads its start from `event_date` and
  // MUSIC from `music_at`, and after this write those can disagree.
  const storedStart = stored?.event_date ? Date.parse(stored.event_date) : NaN;
  const filledMusic = fill.musicAt ? Date.parse(fill.musicAt) : NaN;
  const startsDisagree =
    Number.isFinite(storedStart) &&
    Number.isFinite(filledMusic) &&
    storedStart !== filledMusic;

  return { fill, startsDisagree };
}

/** Whether a stored start is the 20:00 the default zone gives a date-only show of another day than the given one. */
function isOtherDefaultNight(storedStart: string, venueDay: string | undefined): boolean {
  const day = new Date(storedStart).toLocaleDateString("en-CA", { timeZone: resolveVenueTimezone() });
  return Date.parse(storedStart) === Date.parse(normalizeDate(day, undefined, resolveVenueTimezone())) && day !== venueDay;
}

/**
 * Resolve a valid show's artists and venues and check whether it exists.
 * Throws a LookupError when any of those reads fails.
 */
async function planShow(client: APIClient, show: ShowInput, pagesNamed: ArtistsNamed, venueContext: VenueContext): Promise<ShowPlan> {
  const artists = await resolveArtists(client, show.artists);
  const textActs: PlannedTextAct[] = [];
  for (const act of textActsBody(show.artists)) textActs.push({ ...act, pages: await pagesNamed(act.name) });
  const venues = await resolveVenues(client, show.venues);

  // Check for duplicate shows (same date + venue + overlapping artist, or title)
  const resolvedVenueIds = venues.filter((v) => v.id !== undefined).map((v) => v.id!);
  const resolvedArtistIds = artists.filter((a) => a.id !== undefined).map((a) => a.id!);
  const resolvedArtistNames = artists.map((a) => a.name);

  // The dedup window and the instant this show will be written at must be
  // read in ONE zone, or the window brackets a day the row does not land on
  // and the duplicate is missed. With no known zone the window is read in the
  // default one, which earlier shows there were written in; nothing is written
  // in it now.
  const zone = await firstVenueZone(venues, show, venueContext);

  const storedOn = (timezone?: string, sameNight?: (storedStart: string) => boolean) =>
    checkShowDuplicate(client, show.event_date, resolvedVenueIds, resolvedArtistIds, resolvedArtistNames, undefined, timezone, {
      title: show.title,
      textOnly: textActs.map((act) => act.name),
    }, sameNight);
  let duplicate: ShowDuplicateResult;
  let storedInDefaultZone = false;
  const zoneIsNew = zone.source === "lookup" && !writtenVenue(venues[0], venueContext.written)?.zoneWasKnown;
  if (venues[0].id !== undefined && zoneIsNew) {
    // Until now this venue had no zone, so its earlier shows can be at the instant the default zone gives them. This very show is
    // looked for there first: in the venue's own zone such a start can fall on
    // the next day, where it must not be taken for that night's show.
    const instantIn = (timezone: string) => Date.parse(normalizeDate(show.event_date, undefined, timezone));
    const { musicAt } = resolveShowTimes({ eventDate: show.event_date, statedDoors: show.doors_at, statedMusic: show.music_at, timezone: zone.timezone });
    const own = [instantIn(zone.timezone), ...(musicAt ? [Date.parse(musicAt)] : [])];
    const byDefault = instantIn(resolveVenueTimezone());
    const day = readEventDate(show.event_date, zone.timezone)?.day;
    duplicate = await storedOn(undefined, (start) => Date.parse(start) === byDefault);
    storedInDefaultZone = duplicate.isDuplicate && !own.includes(byDefault);
    if (!duplicate.isDuplicate) {
      duplicate = await storedOn(zone.timezone, (start) => own.includes(Date.parse(start)) || !isOtherDefaultNight(start, day));
    }
  } else {
    duplicate = await storedOn(zone.timezone);
  }

  return {
    input: show,
    artists,
    ...(textActs.length > 0 ? { textActs } : {}),
    venues,
    zone,
    valid: true,
    errors: [],
    duplicate,
    ...(storedInDefaultZone ? { storedInDefaultZone } : {}),
  };
}

/**
 * Why a show has to be left out for want of a time zone, if it has to. A date
 * that states its own offset needs none, and a stored show is not written again.
 */
function zoneRefusal(plan: ShowPlan, { planned, written }: VenueContext): string | undefined {
  if (!plan.zone || plan.zone.timezone !== undefined || plan.duplicate?.isDuplicate) return undefined;
  if (statesInstant(plan.input)) return undefined;
  const venue = plan.venues[0];
  const item = plannedItem(venue, planned) ?? writtenVenue(venue, written);
  const place = item ?? firstVenuePlace(plan.venues, plan.input);
  const correct = "city, state and country; outside the US, use an empty state where it is also a US code";
  const itemRemedy = plan.zone.noLookup ? "Submit the venue item first and this show after it" : undefined;
  const [which, remedy] =
    venue.id !== undefined
      ? item
        ? [` (ID ${venue.id}, as its venue item places it)`, itemRemedy ?? `Correct the venue item and the stored venue: ${correct}`]
        : [` (ID ${venue.id}, stored without one)`, `Correct the stored venue's ${correct}`]
      : item
        ? [" (its venue item is still created)", itemRemedy ?? `Correct the venue item's ${correct}`]
        : ["", "Add it as a venue item with its country, before the show or in the same batch file"];
  return (
    `event_date: this show is left out, because no time zone is known for "${quoteLineValue(venue.name)}" in ${quoteLineValue(placeLabel(place))}${which}: ` +
    `${plan.zone.why}. ${remedy}. Or give the start with its UTC offset, as in 2026-06-01T20:00:00+01:00`
  );
}

/**
 * Refuse a show whose venue cannot be created: its name is taken in a
 * same-named city, or it has no state. The API needs a state to create a venue
 * from a show, and such a venue's country has no field there. A planned venue
 * needs none. Refuse too a show without a known zone, whose venue is then not
 * created either.
 */
function refuseUnstorableShows(plans: ShowPlan[], context: VenueContext): void {
  const { planned } = context;
  const created: WantedVenue[] = [...planned];
  const refusal = (venue: ResolvedVenue): string | undefined => {
    if (venue.status !== "new") return undefined;
    if (planned.some((p) => sameRoom(p, venue))) return undefined;
    if (venue.refused) return `: ${venue.refused}`;
    const asItem = "Add it as a venue item, before the show or in the same batch file";
    const name = quoteLineValue(venue.name);
    if (!venue.state) {
      return `.state: "${name}" is not in the catalogue, and a show cannot create a venue with an empty state. ${asItem}, with its country`;
    }
    const inRun = (rival: WantedVenue) => `"${quoteLineValue(rival.name)}" in ${quoteLineValue(placeLabel(rival))}, which this run creates`;
    const taker = created.find((c) => takesName(c, venue));
    if (taker) {
      return `: "${name}" cannot be created beside ${inRun(taker)}: the catalogue holds one venue per name and city name, whatever the state`;
    }
    const rival = created.find((c) => isSameNameElsewhere(c, venue));
    const other = venue.elsewhere ?? (rival && inRun(rival));
    if (!other) return undefined;
    return `: a show cannot create "${name}", because the API may take it for ${other}. If it is that room, state its name and place; if not, ${asItem[0].toLowerCase()}${asItem.slice(1)}`;
  };
  for (const plan of plans) {
    if (!plan.valid) continue;
    const errors = plan.venues.flatMap((venue, index) => {
      const why = refusal(venue);
      return why ? [`venues[${index}]${why}`] : [];
    });
    const noZone = errors.length === 0 ? zoneRefusal(plan, context) : undefined;
    if (noZone) errors.push(noZone);
    if (errors.length === 0) {
      created.push(...plan.venues.filter((v) => v.status === "new"));
      continue;
    }
    plan.valid = false;
    plan.errors = errors;
  }
}

/** Main entry point: validate, resolve, preview, and optionally submit shows. */
export async function submitShows(
  client: APIClient,
  jsonStr: string,
  confirm: boolean,
  options: SubmitShowsOptions = {},
): Promise<SubmitShowsResult> {
  // 1. Parse input
  const shows = parseShowInput(jsonStr);

  // 2. Validate and resolve each show
  const plans: ShowPlan[] = [];
  const pagesNamed = once((name) => artistsNamed(client, name));
  const zoneOf = venueZones(client);
  const plannedVenues = options.plannedVenues ?? [];
  const venueContext = { planned: plannedVenues, written: options.writtenVenues ?? [], zoneOf };

  for (const show of shows) {
    const validation = validateShow(show);
    if (!validation.valid) {
      plans.push({
        input: show,
        artists: [],
        venues: [],
        valid: false,
        errors: validation.errors.map((e) => `${e.field}: ${e.message}`),
      });
      continue;
    }

    try {
      plans.push(await planShow(client, show, pagesNamed, venueContext));
    } catch (err) {
      plans.push({
        input: show,
        artists: [],
        venues: [],
        valid: false,
        errors: [lookupFailure(err)],
        lookupFailed: true,
      });
    }
  }

  // 2a. The far-future bound refuses here, in the plan, before any write; the
  // ticket URL check only flags.
  applyEventDateBound(plans, options);
  // After it, since a show refused for its date creates no venue.
  refuseUnstorableShows(plans, venueContext);
  await flagTicketURLReuse(client, plans);

  // 2b. Resolve tags for all shows
  const tagResolver = new TagResolver(client);
  const resolvedTags: ResolvedTag[][] = [];
  for (const plan of plans) {
    const tags = plan.valid ? TagResolver.parseTags(plan.input.tags as TagInput[] | undefined) : [];
    if (tags.length > 0) {
      resolvedTags.push(await tagResolver.resolveAll(tags));
    } else {
      resolvedTags.push([]);
    }
  }

  // 3. Display preview
  const zoneOfPlan = (plan: ShowPlan) => ({ timezone: planTimezone(plan) });
  displayPreview(plans, resolvedTags);
  if (!confirm) await reportSameNightOtherRooms(client, plans, zoneOfPlan);
  if (!confirm) await reportArtistNameFlags(client, plans);
  if (!confirm) await reportSameRoomOtherTime(client, plans, zoneOfPlan, (p) => { const b = buildShowPayload(p); return String(b.music_at ?? b.event_date); });

  // 4. Fill empty venue addresses the batch states. Duplicate shows count:
  // a calendar refresh whose shows all exist still carries the address.
  const validPlans = plans.filter((p) => p.valid);
  const addressesFailed = await applyVenueAddressFills(client, validPlans, confirm);

  // 5. Summary
  const duplicatePlans = validPlans.filter((p) => p.duplicate?.isDuplicate);
  const creatablePlans = validPlans.filter((p) => !p.duplicate?.isDuplicate);
  const lookupFailed = plans.filter((p) => p.lookupFailed).length;
  const invalidCount = plans.length - validPlans.length - lookupFailed;
  const duplicateCount = duplicatePlans.length;

  if (invalidCount > 0) {
    display.error(`${invalidCount} show${invalidCount !== 1 ? "s" : ""} failed validation and will not be submitted.`);
  }
  if (lookupFailed > 0) {
    display.error(`${lookupFailed} show${lookupFailed !== 1 ? "s" : ""} could not be looked up and will not be submitted. Run them again.`);
  }

  let backfillFailed = 0;
  if (duplicateCount > 0) {
    for (const plan of duplicatePlans) {
      const label = printable(plan.input.title ?? "") || `${plan.input.event_date} show`;
      const id = plan.duplicate!.existingShowId!;
      display.info(`EXISTING: ${label} (ID: ${id}) — skipping`);

      if (plan.storedInDefaultZone) {
        display.warn(`  show ${id} is stored in the America/Phoenix default, not in ${planTimezone(plan)}; correct its start on the site. No time is filled`);
        continue;
      }
      const times = planShowTimes(plan);
      const states = times.doorsAt !== undefined || times.musicAt !== undefined;
      if (!states) {
        if (times.refusals.length > 0) {
          display.info(`  no times to backfill onto show ${id}; see the refusal above`);
        }
        continue;
      }

      if (!confirm) {
        display.info(`  times stated; --confirm fills only the columns show ${id} leaves empty`);
        continue;
      }
      try {
        const result = await backfillShowTimes(client, id, times);
        if (result === null) {
          display.info(`  EXISTING: times not backfilled (show ${id} already has them)`);
        } else {
          const parts = [
            result.fill.doorsAt ? `doors_at ${result.fill.doorsAt}` : null,
            result.fill.musicAt ? `music_at ${result.fill.musicAt}` : null,
          ].filter(Boolean);
          display.success(`  Backfilled ${parts.join(", ")} on show ${id}`);
          if (result.startsDisagree) {
            display.warn(
              `  show ${id} keeps its stored event_date, which is not the music time just written; the show page prints its start from event_date and MUSIC from music_at, so it will show two clocks until event_date is reconciled`,
            );
          }
        }
      } catch (err) {
        const message = err instanceof Error ? err.message : "Unknown error";
        display.error(`  Failed to backfill times on show ${id}: ${message}`);
        backfillFailed++;
      }
    }
  }

  let failed = invalidCount + lookupFailed + addressesFailed + backfillFailed;
  const skipped = duplicateCount - backfillFailed;

  if (plans.length === 0) display.warn("No shows to process.");
  if (validPlans.length === 0) return { plans, created: 0, failed, skipped };

  if (creatablePlans.length === 0) {
    display.info(`All ${duplicateCount} valid show${duplicateCount !== 1 ? "s" : ""} already exist. Nothing to create.`);
    return { plans, created: 0, failed, skipped };
  }

  // 5. Submit if confirmed
  if (!confirm) {
    display.info(`Dry run: ${creatablePlans.length} show${creatablePlans.length !== 1 ? "s" : ""} would be created. Use --confirm to submit.`);
    // Report would-be-creates under `created` so the batch summary mirrors the
    // confirmed-run accounting and the other entity types (artists/venues/...);
    // only genuinely existing (duplicate) shows count as skipped.
    return { plans, created: creatablePlans.length, failed, skipped };
  }

  let created = 0;

  for (const plan of creatablePlans) {
    const payload = buildShowPayload(plan);
    try {
      const result = await client.post<{ id: number; slug?: string }>("/shows", payload);
      created++;
      const label = printable(plan.input.title ?? "") || `${plan.input.event_date} show`;
      display.success(`Created: ${label} (ID: ${result.id})`);
      // Apply tags if any
      const parsedTags = TagResolver.parseTags(plan.input.tags as TagInput[] | undefined);
      if (result.id && parsedTags.length > 0) {
        const tagResult = await tagResolver.applyToEntity("show", result.id, parsedTags);
        if (tagResult.applied > 0) {
          display.info(`  Applied ${tagResult.applied} tag(s)`);
        }
      }
    } catch (err) {
      failed++;
      const label = printable(plan.input.title ?? "") || `${plan.input.event_date} show`;
      const message = err instanceof Error ? err.message : "Unknown error";
      display.error(`Failed to create ${label}: ${message}`);
      const hint = farFutureRefusalHint(err);
      if (hint) display.info(`  ${hint}`);
    }
  }

  display.summary(created, 0, skipped);
  if (failed > 0) display.error(`${failed} error(s)`);

  return { plans, created, failed, skipped };
}

export interface VenueAddressFill {
  venueId: number;
  venueName: string;
  address: string;
}

/**
 * One fill per matched venue across the batch. When shows in one batch state
 * DIFFERENT addresses for the same venue, the sources disagree, so that venue
 * gets no fill at all and the conflict is reported.
 */
export function venueAddressFills(plans: ShowPlan[]): {
  fills: VenueAddressFill[];
  conflicts: string[];
  notes: string[];
} {
  const byVenue = new Map<number, VenueAddressFill>();
  const conflicted = new Map<number, string>();
  const notes = new Map<number, string>();
  for (const plan of plans) {
    for (const v of plan.venues) {
      if (v.id !== undefined && v.addressNote) notes.set(v.id, `${v.name} (ID ${v.id}): ${v.addressNote}`);
      if (v.id === undefined || !v.addressFill) continue;
      const seen = byVenue.get(v.id);
      if (!seen) {
        byVenue.set(v.id, { venueId: v.id, venueName: v.name, address: v.addressFill });
      } else if (seen.address !== v.addressFill) {
        conflicted.set(
          v.id,
          `${v.name} (ID ${v.id}): the batch states both "${seen.address}" and "${v.addressFill}"; not writing either`,
        );
      }
    }
  }
  const fills = [...byVenue.values()].filter((f) => !conflicted.has(f.venueId));
  return { fills, conflicts: [...conflicted.values()], notes: [...notes.values()] };
}

/**
 * Previews, and on --confirm writes, the venue address fills a batch carries.
 * A failure is reported and does not stop the shows. Returns how many failed.
 */
async function applyVenueAddressFills(
  client: APIClient,
  plans: ShowPlan[],
  confirm: boolean,
): Promise<number> {
  let failed = 0;
  const { fills, conflicts, notes } = venueAddressFills(plans);
  if (fills.length === 0 && conflicts.length === 0 && notes.length === 0) return failed;

  display.header("Venue Addresses");
  for (const note of notes) display.info(note);
  for (const conflict of conflicts) display.warn(conflict);
  for (const fill of fills) {
    if (!confirm) {
      display.info(`FILL: ${fill.venueName} (ID ${fill.venueId}) has no address; --confirm sets "${fill.address}"`);
      continue;
    }
    try {
      // The plan read the venue during resolution; re-read it so an address
      // set since (by an editor or another run) is never overwritten.
      const current = await client.get<{ address?: string | null }>(`/venues/${fill.venueId}`);
      if (typeof current.address === "string" && current.address.trim() !== "") {
        display.info(`Kept the address of ${fill.venueName} (ID ${fill.venueId}): it was set to "${current.address}" since the plan was made`);
        continue;
      }
      await client.put(`/venues/${fill.venueId}`, { address: fill.address });
      display.success(`Set address of ${fill.venueName} (ID ${fill.venueId}): ${fill.address}`);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Unknown error";
      display.error(`Failed to set the address of ${fill.venueName} (ID ${fill.venueId}): ${message}`);
      failed++;
    }
  }
  return failed;
}

// -- Display helpers ---------------------------------------------------------

/**
 * One amount as the site spells it: `Free` for zero, `$20` for a whole number,
 * `$20.50` otherwise.
 *
 * The fourth statement of the site's money register, alongside `formatPrice` in
 * `frontend/lib/utils/formatters.ts`, `showPriceAmount` in
 * `backend/internal/services/shared/show_price.go` and `Show.formatPrice` in
 * `ios/PsychicHomily/Models/Show.swift`. No compiler holds the four together,
 * so a change here needs the same change in the other three. The whole-number
 * test is the part that drifts: rendering everything as whole dollars turns
 * $12.50 into `$12` and a fifty-cent door into `$0`.
 *
 * Anything that is not a finite number prints VERBATIM rather than throwing;
 * validation refuses such a price before it is previewed.
 */
function formatAmount(amount: number): string {
  if (typeof amount !== "number" || !Number.isFinite(amount)) {
    return String(amount);
  }
  if (amount === 0) return "Free";
  return Number.isInteger(amount) ? `$${amount}` : `$${amount.toFixed(2)}`;
}

/**
 * The dry run's `Price` line: `$20`, `$25 door`, `$20 / $25 door`, or null when
 * the show states no price at all.
 *
 * A preview of the PAYLOAD, so both numbers are printed whenever both will be
 * sent, including two equal ones — a preview that collapsed them would hide a
 * duplicated number from the one reader who can still fix it before it is
 * written.
 *
 * Zero is a price, not silence, which is why the guards test for absence.
 * Neither half is ever inferred from the other.
 */
export function showPriceLine(input: {
  price?: number;
  door_price?: number;
}): string | null {
  const parts: string[] = [];
  if (input.price != null) parts.push(formatAmount(input.price));
  if (input.door_price != null) {
    parts.push(`${formatAmount(input.door_price)} door`);
  }
  return parts.length > 0 ? parts.join(" / ") : null;
}

/**
 * The dry run's per-act role tag: `[headliner]`, `[direct_support]`, or nothing.
 *
 * Formatting only. Which slot an act states is {@link statedSlot}'s question,
 * so `performer`, blank and out-of-vocabulary values are all silent here.
 */
export function billRoleTag(artist: { is_headliner?: boolean; set_type?: string }): string {
  const role = statedSlot(artist);
  return role ? dim(` [${role}]`) : "";
}

/**
 * A source-supplied string, made safe to print in a preview a person approves.
 *
 * Batch values are extracted by a model from scraped third-party pages, so they
 * are attacker-influenced text on its way to a terminal. Control characters are
 * removed because a cursor-movement escape can rewrite lines already printed for
 * an EARLIER show, and the length is capped because an unbounded value scrolls
 * the rest of the batch out of the scrollback. Either one lets the preview
 * describe something other than what the confirmed run will send.
 *
 * Scoped to the values this command interpolates. The same treatment belongs on
 * every source-derived string `display` prints, which is a wider change than
 * this one.
 */
function quoteSourceValue(value: string): string {
  const stripped = value.replace(/[\u0000-\u0008\u000b-\u001f\u007f-\u009f]/g, "");
  return stripped.length > 120 ? `${stripped.slice(0, 120)}...` : stripped;
}

/**
 * quoteSourceValue for a value printed inside one warning line: tabs and line
 * breaks become spaces, so a stored name cannot print a line of its own.
 */
export function quoteLineValue(value: string): string {
  return quoteSourceValue(value.replace(/[\t\n\u2028\u2029]/g, " "));
}

/**
 * One line saying which stated time is not being stored, and why.
 *
 * The wording lives here rather than in `resolveShowTimes` because it is dry-run
 * copy: the rule is the library's, the sentence is this command's.
 */
export function describeShowTimeRefusal(refusal: ShowTimesRefusal): string {
  switch (refusal.reason) {
    case "no-timezone":
      return "doors/music times not stored: no timezone is known for this venue, so the clock names no instant";
    case "no-calendar-day":
      return `doors/music times not stored: "${quoteSourceValue(refusal.eventDate)}" does not name a calendar day to anchor them to`;
    case "unreadable-music":
      return `music time not stored: "${quoteSourceValue(refusal.music)}" is not a readable time, so no doors time is stored either`;
    case "doors-without-music":
      return `doors time "${quoteSourceValue(refusal.doors)}" not stored: the source states no music time, and doors alone is half a schedule`;
    case "unreadable-doors":
      return `doors time not stored: "${quoteSourceValue(refusal.doors)}" is not a readable time`;
    case "music-before-doors":
      return `doors/music times not stored: music at "${quoteSourceValue(refusal.music)}" is before doors at "${quoteSourceValue(refusal.doors)}", which states a day this listing did not`;
    case "clock-does-not-exist": {
      const also = refusal.alsoDropped
        ? `, which also drops the readable doors time "${quoteSourceValue(refusal.alsoDropped)}"`
        : "";
      return `time not stored: "${quoteSourceValue(refusal.clock)}" is an hour that does not exist on ${refusal.day} in this venue's timezone, because the clocks moved forward through it${also}`;
    }
    case "small-hours-music":
      return `doors/music times not stored: a music time of "${quoteSourceValue(refusal.music)}" before ${refusal.cutoff} on a date-only listing does not say which day it belongs to, so event_date keeps the 20:00 convention rather than moving back to it`;
  }
}

function placeLine(place: { city: string; state: string }): string {
  return [place.city, place.state].filter(Boolean).join(", ");
}

/** For a show that is already stored: that it was found by its title, and which of the file's marks and names are not written. */
function previewStoredNight(plan: ShowPlan, stored: ShowDuplicateResult): void {
  if (stored.byTitle) {
    const acts = plan.artists.length > 0 ? `. Not added to it: ${plan.artists.map((artist) => artist.name).join(", ")}` : "";
    display.warn(printable(`Show ${stored.existingShowId} is taken for this one by its title, or by an artist of that name, that night at this venue${acts}`));
  }
  const left = [
    plan.input.is_party_night !== undefined && `is_party_night: ${plan.input.is_party_night}`,
    plan.input.night_kind?.trim() && "night_kind",
    ...(plan.textActs ?? []).map((act) => `"${act.name}"`),
  ].filter(Boolean);
  if (left.length > 0) {
    display.warn(printable(`Not written to show ${stored.existingShowId}, which is already stored: ${left.join(", ")}. If it lacks them, use a changes file with ph venue apply`));
  }
}

/** Says what kind of show one without an artist is: which of the two it is decides where the site lists it. */
function previewNight(plan: ShowPlan): void {
  if (plan.duplicate?.isDuplicate) return previewStoredNight(plan, plan.duplicate);
  const party = plan.input.is_party_night === true;
  const hasArtist = plan.artists.length > 0;
  if (party && hasArtist) {
    display.warn("is_party_night does not count while an artist is on the bill: this show is listed as a concert");
  } else if (party) {
    display.kv("Party night", "yes: listed in the shows list and on the venue's page only, by its title");
  } else if (!hasArtist) {
    display.kv("Party night", `no: a concert with no artist page, listed by its title. For a party, add "is_party_night": true`);
  }
  if (plan.input.night_kind?.trim()) display.kv("Kind of night", quoteLineValue(plan.input.night_kind.trim()));
  for (const other of plan.duplicate?.possible ?? []) {
    display.warn(`${printable(other)} is stored that night at this venue and may be this night; check before --confirm`);
  }
}

/** Lists the text-only names, and warns about one that has an artist page all the same. */
function previewTextActs(plan: ShowPlan): void {
  if (!plan.textActs?.length || plan.duplicate?.isDuplicate) return;
  process.stderr.write(`\n  ${gray("Text only (no artist page is made or linked):")}\n`);
  for (const act of plan.textActs) {
    const place = act.position === undefined ? "" : dim(` [place ${act.position + 1} on the bill]`);
    process.stderr.write(`    ${quoteLineValue(act.name)} ${yellow("TEXT ONLY")}${act.kind ? ` (${quoteLineValue(act.kind)})` : ""}${place}\n`);
    if (act.pages.length > 0) display.warn(`    ${printable(hasArtistPageWarning(act.name, act.pages))}`);
  }
}

/** The zone a show is written in and where it is known from, for the preview. */
function zoneLabel(plan: ShowPlan): string {
  const zone = plan.zone;
  if (!zone?.timezone) return "as stated; no timezone is known for the venue";
  const isNew = plan.venues[0].id === undefined;
  const source = {
    venue: "venue",
    state: isNew ? "from state, venue not created yet" : "from state",
    lookup: `looked up from the city${isNew ? ", venue not created yet" : ""}`,
  }[zone.source];
  return `${zone.timezone}, ${source}`;
}

function displayPreview(plans: ShowPlan[], resolvedTags?: ResolvedTag[][]): void {
  for (let i = 0; i < plans.length; i++) {
    const plan = plans[i];
    const idx = plans.length > 1 ? ` [${i + 1}/${plans.length}]` : "";

    if (!plan.valid) {
      display.header(`Show${idx}: ${plan.lookupFailed ? "ERROR" : "INVALID"}`);
      for (const err of plan.errors) {
        display.error(printable(err));
      }
      continue;
    }

    const label = printable(plan.input.title ?? "") || `${plan.input.event_date} in ${placeLine(plan.input)}`;
    const dupTag = plan.duplicate?.isDuplicate
      ? ` ${green(`DUPLICATE (ID: ${plan.duplicate.existingShowId})`)}`
      : "";
    display.header(`Show${idx}: ${label}${dupTag}`);
    // Show the anchoring zone, where it comes from, and the instant it
    // produces, not just the date the input stated. The zone silently decides
    // what gets stored, and a wrong one is only visible here as a UTC timestamp
    // on the wrong day.
    // The same suffix goes on the doors and music lines, which it decides too.
    const zoneNote = gray(`(${zoneLabel(plan)})`);
    const payload = buildShowPayload(plan);
    display.kv("Date", quoteSourceValue(String(plan.input.event_date)));
    display.kv("Anchored", `${quoteSourceValue(String(payload.event_date))} ${zoneNote}`);
    display.kv("Location", placeLine(plan.input));

    // The stated wall clock next to the instant it becomes, for the same reason
    // the Anchored line prints both: the zone is what decides, and a wrong one
    // is only visible as a UTC timestamp. A stated time that is NOT being stored
    // says so here, since the preview is the only place a reader can still fix
    // it.
    const times = planShowTimes(plan);
    if (plan.duplicate?.isDuplicate) {
      // This show is not being created, so these instants are not what the run
      // writes. What it may do instead is fill columns the stored row lacks,
      // which is reported per show in the duplicate summary.
      if (times.doorsAt !== undefined || times.musicAt !== undefined) {
        display.kv("Times", "existing show; only absent columns can be filled");
      }
    } else if (times.doorsAt !== undefined) {
      display.kv(
        "Doors",
        `${quoteSourceValue(String(plan.input.doors_at))} ${gray(`-> ${times.doorsAt}`)} ${zoneNote}`,
      );
    }
    if (!plan.duplicate?.isDuplicate && times.musicAt !== undefined) {
      display.kv(
        "Music",
        `${quoteSourceValue(String(plan.input.music_at))} ${gray(`-> ${times.musicAt}`)} ${zoneNote}`,
      );
    }
    for (const refusal of times.refusals) {
      display.warn(describeShowTimeRefusal(refusal));
    }
    // event_date only yields to music_at when it states no time of its own, so
    // an input that states both can put two different clocks on one show.
    if (times.musicAt !== undefined && payload.event_date !== times.musicAt) {
      display.warn(
        `event_date states its own time, so the show starts at ${payload.event_date} while music_at says ${times.musicAt}; the page will print both`,
      );
    }

    const priceLine = showPriceLine(plan.input);
    if (priceLine) {
      display.kv("Price", priceLine);
    }
    if (plan.input.age_requirement) {
      display.kv("Ages", plan.input.age_requirement);
    }
    if (plan.input.ticket_url) {
      display.kv("Tickets", plan.input.ticket_url);
    }
    for (const reuse of plan.ticketReuse ?? []) {
      const slug = reuse.slug ? ` (${quoteLineValue(reuse.slug)})` : "";
      display.warn(
        `ticket URL already sells show ${reuse.showId}${slug} at ${quoteLineValue(reuse.venueName ?? "this room")} on ${quoteLineValue(reuse.eventDate)}; a residency can share one link, and so does a year-replicated copy: check before --confirm`,
      );
    }
    if (plan.batchTicketReuse && plan.batchTicketReuse.length > 0) {
      const others = plan.batchTicketReuse.map((j) => `#${j + 1}`).join(", ");
      display.warn(
        `ticket URL is also stated by show ${others} in this run at the same room on another date; check before --confirm`,
      );
    }
    if (plan.ticketReuseNote) {
      display.warn(plan.ticketReuseNote);
    }
    if (plan.allowFarFuture) {
      display.warn(
        `event_date is more than ${SHOW_EVENT_DATE_BOUND_MONTHS} months ahead; --allow-far-future sends the API's override for this show`,
      );
    }

    previewNight(plan);

    // Artists
    process.stderr.write(`\n  ${gray("Artists:")}${plan.artists.length === 0 ? " none" : ""}\n`);
    for (const artist of plan.artists) {
      const confidenceStr = artist.confidence !== undefined && artist.confidence < 1.0
        ? ` ${(artist.confidence * 100).toFixed(0)}%`
        : "";
      const tag = artist.status === "existing"
        ? green(`EXISTING (ID: ${artist.id})${confidenceStr ? yellow(` [${confidenceStr} match]`) : ""}`)
        : yellow("NEW");
      process.stderr.write(`    ${artist.name} ${tag}${billRoleTag(artist)}\n`);
    }

    previewTextActs(plan);

    // Venues
    process.stderr.write(`\n  ${gray("Venues:")}\n`);
    for (const venue of plan.venues) {
      const tag = venue.status === "existing" ? green(`EXISTING (ID: ${venue.id})`) : yellow("NEW");
      process.stderr.write(`    ${venue.name} ${tag}\n`);
      for (const note of venue.possible ?? []) display.warn(`    Possible twin: ${note}`);
    }

    // Tags
    if (resolvedTags && resolvedTags[i].length > 0) {
      display.kv("tags", formatTagsPreview(resolvedTags[i]));
      for (const tag of resolvedTags[i]) {
        const warning = formatFuzzyWarning(tag);
        if (warning) display.warn(warning);
      }
    }
  }
}

// -- CLI runner (called from cli.ts) -----------------------------------------

export async function runSubmitShow(
  json: string | undefined,
  env: EnvironmentConfig,
  confirm: boolean,
  options: SubmitShowsOptions = {},
): Promise<void> {
  let jsonStr: string;

  if (json) {
    jsonStr = json;
  } else {
    // Read from stdin
    jsonStr = await readStdin();
    if (!jsonStr.trim()) {
      display.error("No JSON input provided. Pass JSON as argument or pipe via stdin.");
      process.exit(1);
    }
  }

  const client = new APIClient(env);
  const result = await submitShows(client, jsonStr, confirm, options);

  // `process.exitCode`, not `process.exit()`: shows written before a failure
  // still need their ISR revalidation flushed at the end of the run (PSY-1691).
  if (result.failed > 0) {
    process.exitCode = 1;
  }
}

async function readStdin(): Promise<string> {
  // Check if stdin has data (piped input)
  if (process.stdin.isTTY) {
    return "";
  }

  const chunks: Uint8Array[] = [];
  for await (const chunk of process.stdin) {
    chunks.push(new Uint8Array(chunk));
  }
  return Buffer.concat(chunks).toString("utf-8");
}
