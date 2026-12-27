/**
 * Deciding what a refresh proposes: which listings are new shows, which stored
 * shows get times, a corrected start or more acts, and which questions a
 * person has to answer first. It reads the API and writes nothing.
 *
 * Anything uncertain is a question, never a proposal. Any failed read throws,
 * and the caller stops the venue: "not found" and "could not look" must not
 * end in the same plan.
 */
import type { APIClient } from "../api";
import { artistNameFlags, catalogueArtistLookup, eventWording } from "../artistNameFlags";
import { searchArtistsByName } from "../duplicates";
import { SAME_SHOW_SPAN_MINUTES } from "../sameRoomOtherTime";
import { lookup, LookupError, once } from "../lookup";
import type { SettledAct } from "../settledAct";
import { dayInZone, resolveShowTimes, type ShowTimes } from "../showTimes";
import type { AddedAct, ShowChange } from "./changes";
import { listingActs, listingText, type Comparison, type GoneShow, type Listing, type Match, type StoredShow, type Unmatched } from "./compare";
import type { VenueDecisions } from "./decisions";
import { artistNameScore, nameKey, NEAR_NAME_SCORE, sameArtistName, straightQuotes } from "./names";

export interface RefreshVenue {
  id: number;
  name: string;
  city: string;
  state: string;
  timezone?: string | null;
}

export interface NewShow {
  listing: Listing;
  acts: AddedAct[];
  /** The feed's clocks, unless the reviewer said to ignore them. */
  musicAt?: string;
  doorsAt?: string;
}

export interface Question {
  /** The listing's key in a decisions file. */
  key: string;
  date: string;
  text: string;
  /** The stored show the question is about, when there is one. */
  showId?: number;
  reasons: string[];
}

export interface StartDifference {
  date: string;
  show: StoredShow;
  stored: string;
  feed: string;
  /** Why the correction is not in the changes file, when it is not. */
  notProposed?: string;
}

export interface RefreshPlan {
  newShows: NewShow[];
  changes: ShowChange[];
  questions: Question[];
  skipped: { listing: Listing; reason: string }[];
  /** Listings that stand for a stored show, skipped ones aside. */
  storedCount: number;
  startDiffers: StartDifference[];
  differs: { date: string; show: StoredShow; notes: string[] }[];
  /** Stored shows the feed calls moved, cancelled or postponed. */
  calledOff: { date: string; show: StoredShow; text: string }[];
  gone: GoneShow[];
  storedTwice: Comparison["storedTwice"];
  /** Answers in the decisions file that matched nothing. */
  unusedDecisions: string[];
}

export interface PlanInput {
  client: APIClient;
  venue: RefreshVenue;
  zone: string;
  stored: StoredShow[];
  comparison: Comparison;
  decisions: VenueDecisions;
}

/** Listings that are usually not a concert. A match is a question, not a refusal: bands use these words too. */
const NOT_A_CONCERT =
  /\b(?:private event|karaoke|trivia|bingo|sing-?along|dance party|dj night|drag|burlesque|pride party|wrestling|comedy|comedian|stand-?up|podcast|film|movie|screening|recital|school of rock|rave|zine fest|day pass|closed|holiday hours)\b/i;
/** What joins two acts in one string, and also stands in plenty of band names. */
const JOINED_NAMES = /,\s|\s(?:and|&|\+|x)\s/i;
const FESTIVAL = /\b(?:fest|festival)\b/i;
const CALLED_OFF = /\b(?:moved to|cancell?ed|postponed)\b/i;

/** The hour ph stores a show at when its start is unknown. */
const PLACEHOLDER_START = "8:00 PM";

interface Context extends PlanInput {
  settle: (name: string) => Promise<Settled>;
  isArtist: (name: string) => Promise<boolean>;
}

type Settled = { act: SettledAct; stored: boolean } | { question: string };

/** The parts of a stored show only its own page has. */
interface StoredTimes {
  event_date: string;
  doors_at?: string | null;
  music_at?: string | null;
}

export async function planRefresh(input: PlanInput): Promise<RefreshPlan> {
  const { client, comparison, decisions } = input;
  const usedArtists = new Set<string>();
  const context: Context = { ...input, settle: artistSettler(input, usedArtists), isArtist: catalogueArtistLookup(client) };
  const plan: RefreshPlan = {
    newShows: [],
    changes: [],
    questions: [],
    skipped: [],
    storedCount: 0,
    startDiffers: [],
    differs: [],
    calledOff: [],
    gone: comparison.gone,
    storedTwice: comparison.storedTwice,
    unusedDecisions: [],
  };
  const skip = (listing: Listing): boolean => {
    const reason = decisions.listings.get(listing.key)?.skip;
    if (reason !== undefined) plan.skipped.push({ listing, reason });
    return reason !== undefined;
  };

  for (const match of comparison.matches) if (!skip(match.listing)) await planStored(match, context, plan);
  for (const unmatched of comparison.unmatched) if (!skip(unmatched.listing)) await planNew(unmatched, context, plan);

  const listed = new Set([...comparison.matches, ...comparison.unmatched].map((m) => m.listing.key));
  plan.unusedDecisions = [
    ...[...decisions.listings.keys()].filter((key) => !listed.has(key)).map((key) => `listing "${key}"`),
    ...[...decisions.artists].filter(([key]) => !usedArtists.has(key)).map(([, d]) => `artist "${d.name}"`),
  ];
  plan.storedCount = comparison.matches.length - plan.skipped.filter((s) => comparison.matches.some((m) => m.listing === s.listing)).length;
  return plan;
}

/**
 * Settles which artist a feed name is: the stored artist of exactly that name,
 * the reviewer's answer, or a new artist when no stored name is close. A close
 * name is a question, because the closest name is so often another act.
 */
function artistSettler({ client, decisions }: PlanInput, used: Set<string>): (name: string) => Promise<Settled> {
  const search = once((name: string) => lookup(`artist "${name}"`, () => searchArtistsByName(client, name)));
  return async (raw) => {
    const name = straightQuotes(raw);
    const decided = decisions.artists.get(nameKey(raw))?.answer;
    if (decided !== undefined) used.add(nameKey(raw));
    if (typeof decided === "number") {
      const artist = await lookup(`artist ${decided}`, () => client.get<{ id: number; name: string }>(`/artists/${decided}`));
      return { act: { name: artist.name, id: artist.id }, stored: true };
    }
    const found = await search(name);
    const same = found.filter((artist) => sameArtistName(artist.name, name));
    const spelledAlike = same.filter((artist) => straightQuotes(artist.name).toLowerCase() === name.toLowerCase());
    const [exact, another] = spelledAlike.length > 0 ? spelledAlike : same;
    if (exact && another) {
      return { question: `"${name}" could be "${exact.name}" #${exact.id} or "${another.name}" #${another.id}: which artist is it?` };
    }
    if (exact) return { act: { name: exact.name, id: exact.id }, stored: true };
    if (decided === "new") return { act: { name, new: true }, stored: false };
    const near = found
      .map((artist) => ({ ...artist, score: artistNameScore(name, artist.name) }))
      .filter((artist) => artist.score >= NEAR_NAME_SCORE)
      .sort((a, b) => b.score - a.score);
    if (near.length > 0) {
      const names = near.slice(0, 3).map((a) => `"${a.name}" #${a.id} (${Math.floor(a.score * 100)}%)`);
      return { question: `"${name}" is not stored; the nearest is ${names.join(", ")}. Is it that artist, or new?` };
    }
    return { act: { name, new: true }, stored: false };
  };
}

/** Why a name that no artist has may not be an artist. Throws when a read the answer needs fails. */
async function doubtsAbout(name: string, { isArtist, venue }: Context): Promise<string[]> {
  let failure: { cause: unknown } | undefined;
  const flags = await artistNameFlags(name, { rooms: [venue.name], cities: [venue.city], subtitles: [] }, (part) =>
    isArtist(part).catch((cause) => {
      // artistNameFlags turns a failed read into a flag; here it has to stop the venue.
      failure = { cause };
      throw cause;
    }),
  );
  if (failure) throw new LookupError(`the names in "${name}"`, failure.cause);
  const doubts = flags.map((flag) => `"${name}": ${flag.detail}`);
  if (JOINED_NAMES.test(name)) doubts.push(`"${name}" may be several acts`);
  return doubts;
}

async function planNew(unmatched: Unmatched, context: Context, plan: RefreshPlan): Promise<void> {
  const { listing, others, secondOf } = unmatched;
  const { decisions, settle, stored, zone } = context;
  const decision = decisions.listings.get(listing.key);
  const text = listingText(listing.event);
  const reasons: string[] = [];

  if (decision?.show !== undefined) reasons.push(`show ${decision.show} is not a stored show of ${listing.date} here, or another listing already stands for it`);

  const answered = decision?.acts !== undefined;
  const names = decision?.acts ?? listingActs(listing.event);
  const acts: AddedAct[] = [];
  for (const [index, name] of names.entries()) {
    const settled = await settle(name);
    if ("question" in settled) {
      reasons.push(settled.question);
      continue;
    }
    const setType = answered ? undefined : listing.event.acts.find((act) => nameKey(act.name) === nameKey(name))?.setType;
    acts.push({ ...settled.act, ...(setType ? { set_type: setType } : {}) });
    if (settled.stored || answered || decisions.artists.has(nameKey(name))) continue;
    // With no stored artist behind it, a listing's first act is as likely to be the event's name.
    if (index === 0) reasons.push(`"${name}" is not a stored artist: is it an act, or the event's name?`);
    reasons.push(...(await doubtsAbout(name, context)));
  }

  if (!answered) {
    if (names.length === 0) reasons.push("the feed names no act");
    const everything = [text, ...listing.event.acts.map((act) => act.name)].join(" ");
    const off = CALLED_OFF.exec(everything);
    if (off) reasons.push(`the listing says "${off[0]}"`);
    const kind = NOT_A_CONCERT.exec(everything) ?? FESTIVAL.exec(everything);
    if (kind) reasons.push(`the listing says "${kind[0]}": is it a concert?`);
    if (names[0] && eventWording(names[0])) reasons.push(`"${names[0]}" may name a presenter or an event, not an act`);
    if (secondOf) reasons.push(`it shares an act with #${secondOf.id}, which another listing that night stands for: a second show, or one show listed twice?`);
    else for (const other of others) reasons.push(`${describe(other)} is stored that night and not in the feed: is it this show?`);
  }

  // ph batch reads a show that shares an act with a stored one that night as that show, and would put these times on it.
  const taken = stored.find(
    (show) =>
      dayInZone(Date.parse(show.event_date), zone) === listing.date &&
      show.artists.some((artist) => names.some((name) => artistNameScore(artist.name, name) >= NEAR_NAME_SCORE) || acts.some((act) => act.id === artist.id)),
  );
  if (taken && (answered || reasons.length === 0)) reasons.push(`ph batch would take it for ${describe(taken)}; if it is a second show, add it on the site and skip it here`);

  // For the same reason a night's second listing of an act cannot follow the first into the batch.
  const twin = plan.newShows.find((n) => n.listing.date === listing.date && n.acts.some((a) => names.some((name) => artistNameScore(a.name, name) >= NEAR_NAME_SCORE)));
  if (twin) reasons.push(`it shares an act with the new show "${twin.listing.key}": one show listed twice, or a second show to add on the site?`);

  if (reasons.length > 0) plan.questions.push({ key: listing.key, date: listing.date, text, reasons: [...new Set(reasons)] });
  else plan.newShows.push({ listing, acts, ...(decisions.ignoreTimes ? {} : { musicAt: listing.event.musicAt, doorsAt: listing.event.doorsAt }) });
}

async function planStored(match: Match, context: Context, plan: RefreshPlan): Promise<void> {
  const { listing, show } = match;
  const { client, decisions, settle, venue } = context;
  const { date } = listing;
  const text = listingText(listing.event);
  const decided = decisions.listings.get(listing.key)?.show !== undefined;

  if (CALLED_OFF.test([text, ...listing.event.acts.map((act) => act.name)].join(" "))) {
    plan.calledOff.push({ date, show, text });
    return;
  }

  const notes = [...match.differs];
  if (!match.byName && !decided) notes.unshift(`no act is on both bills${notes.length === 0 ? `; the feed says "${text}"` : ""}`);
  const change: ShowChange = { show_id: show.id, date, listing: text, bill: show.artists.map((artist) => artist.name) };

  // Only a show known to be this listing takes anything from it. One of two copies does not: which one stays is a person's call.
  const sure = match.byName || decided;
  const open = sure && !show.is_cancelled && match.copies.length === 0;
  if (open) {
    const reasons: string[] = [];
    const added: AddedAct[] = [];
    for (const name of match.missing) {
      const settled = await settle(name);
      if ("question" in settled) {
        reasons.push(settled.question);
        continue;
      }
      if (show.artists.some((artist) => artist.id === settled.act.id)) continue;
      const doubts = settled.stored || decisions.artists.has(nameKey(name)) || decisions.listings.get(listing.key)?.acts ? [] : await doubtsAbout(name, context);
      if (doubts.length > 0) {
        reasons.push(...doubts);
        continue;
      }
      const setType = listing.event.acts.find((act) => nameKey(act.name) === nameKey(name))?.setType;
      added.push({ ...settled.act, ...(setType ? { set_type: setType } : {}) });
    }
    if (reasons.length > 0) plan.questions.push({ key: listing.key, date, text, showId: show.id, reasons });
    // Acts are added at the end of the bill, so they wait for the unsettled one to keep the feed's order.
    else if (added.length > 0) change.add_artists = added;
  }

  const { musicAt, doorsAt } = listing.event;
  let times: StoredTimes | undefined;
  let stated: ShowTimes = { refusals: [] };
  if (open && musicAt !== undefined && !decisions.ignoreTimes) {
    times = await lookup(`show ${show.id}`, () => client.get<StoredTimes>(`/shows/${show.id}`));
    stated = resolveShowTimes({ eventDate: date, statedDoors: doorsAt, statedMusic: musicAt, state: venue.state, timezone: venue.timezone ?? undefined });
  }
  const statedDoors = stated.doorsAt === undefined ? {} : { doors_at: doorsAt };

  if (match.start) {
    const { stored, feed, minutesApart } = match.start;
    // A start at the placeholder hour with no music time was never a stated one, so any distance from it is fine.
    const placeholder = stored === PLACEHOLDER_START && times !== undefined && !times.music_at;
    let notProposed: string | undefined;
    if (decisions.ignoreTimes) notProposed = "the decisions file says to ignore this venue's times";
    else if (show.is_cancelled) notProposed = "the show is cancelled";
    else if (!sure) notProposed = "no act is on both bills";
    else if (match.copies.length > 0) notProposed = "the show looks stored twice";
    else if (stated.musicAt === undefined) notProposed = "ph does not store that clock";
    else if (minutesApart >= SAME_SHOW_SPAN_MINUTES && !placeholder && !decided) notProposed = `${minutesApart} minutes apart: it may be a second show`;
    else change.start = { from: show.event_date, from_clock: stored, to: musicAt!, ...statedDoors };
    plan.startDiffers.push({ date, show, stored, feed, ...(notProposed ? { notProposed } : {}) });
  } else if (times && stated.musicAt !== undefined) {
    const fillsMusic = !times.music_at;
    const fillsDoors = !times.doors_at && stated.doorsAt !== undefined;
    if (fillsMusic || fillsDoors) change.fill_times = { music_at: musicAt!, ...statedDoors };
  }

  if (!open && match.missing.length > 0) notes.push(`the feed also lists ${match.missing.join(", ")}`);
  if (notes.length > 0) plan.differs.push({ date, show, notes });
  if (change.add_artists || change.start || change.fill_times) plan.changes.push(change);
}

/** A stored show as a report names it: "#18220 (Jim James)". */
export function describe(show: StoredShow): string {
  return `#${show.id} (${show.artists.map((artist) => artist.name).join(", ") || show.title || "no acts"})`;
}
