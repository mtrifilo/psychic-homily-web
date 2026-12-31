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
import { SAME_SHOW_ACT_SCORE, searchArtistsByName } from "../duplicates";
import { DATE_ONLY_CLOCK, SAME_SHOW_SPAN_MINUTES } from "../sameRoomOtherTime";
import { lookup, LookupError, once } from "../lookup";
import { dayInZone, parseClockTime, resolveShowTimes, type ShowTimes } from "../showTimes";
import { sameTitledNight } from "../textActs";
import { marksNight, type AddedAct, type ShowChange } from "./changes";
import { clockText, knownNames, listingActs, listingText, type Comparison, type GoneShow, type Listing, type Match, type StoredShow, type Unmatched } from "./compare";
import type { VenueDecisions } from "./decisions";
import { artistNameScore, initialsVariant, mayJoinActs, nameKey, nearName, plainName, sameArtistName, sameOnBill } from "./names";

export interface RefreshVenue {
  id: number;
  name: string;
  city: string;
  state: string;
  /** The zone known for the venue, stored or looked up. Without one no time is proposed. */
  timezone?: string | null;
}

export interface NewShow {
  listing: Listing;
  acts: AddedAct[];
  /** Stored only when the reviewer gave one. */
  title?: string;
  /** Both only as the reviewer stated them. */
  isPartyNight?: boolean;
  nightKind?: string;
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
  key: string;
  date: string;
  show: StoredShow;
  stored: string;
  feed: string;
  /** The doors time the correction sets too, when it does. */
  doors?: string;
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
  /** What each fill_times change will write: only the empty fields. */
  timesToFill: { date: string; show: StoredShow; music?: string; doors?: string }[];
  differs: { key: string; date: string; show: StoredShow; notes: string[] }[];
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
  /\b(?:private event|karaoke|trivia|bingo|sing-?along|dance party|dj night|drag|burlesque|pride party|wrestling|comedy|comedian|stand-?up|podcast|film|movie|screening|recital|school of rock|\w*(?<![bcgt])rave|zine fest|day pass|closed|holiday hours)\b/i;
const FESTIVAL = /\b(?:fest|festival)\b/i;
/** "Postponed from" and "moved from" stand on the new date of a show that is on. */
const CALLED_OFF = /\b(?:moved to|cancell?ed|postponed(?! from\b))\b/i;

/** A time, a price or a doors line, in digits or words ("Doors at noon"): a note about the night more often than an act. */
const NIGHT_WORDING = /\b\d{1,2}(?::\d{2}|\s*[ap]\.?m\b)|[$\u00a3\u20ac]\s*\d|^doors\b/i;

/** The clock of a show stored with no known start. */
const { hour: placeholderHour, minute: placeholderMinute } = parseClockTime(DATE_ONLY_CLOCK)!;
const PLACEHOLDER_START = clockText(placeholderHour * 60 + placeholderMinute);

interface Context extends PlanInput {
  settle: (name: string) => Promise<Settled>;
  isArtist: (name: string) => Promise<boolean>;
}

type Settled = { act: AddedAct; stored: boolean } | { question: string };

/** The parts of a stored show only its own page has. */
interface StoredTimes {
  event_date: string;
  doors_at?: string | null;
  music_at?: string | null;
}

export async function planRefresh(input: PlanInput): Promise<RefreshPlan> {
  const { client, comparison, decisions } = input;
  const context: Context = { ...input, settle: artistSettler(input), isArtist: catalogueArtistLookup(client) };
  const plan: RefreshPlan = {
    newShows: [],
    changes: [],
    questions: [],
    skipped: [],
    storedCount: 0,
    startDiffers: [],
    timesToFill: [],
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

  const all = [...comparison.matches, ...comparison.unmatched].map((m) => m.listing);
  const listed = new Set(all.map((listing) => listing.key));
  const billed = new Set(all.flatMap((listing) => [...listingActs(listing.event), ...(decisions.listings.get(listing.key)?.acts ?? [])]).map(nameKey));
  plan.unusedDecisions = [
    ...[...decisions.listings.keys()].filter((key) => !listed.has(key)).map((key) => `listing "${key}"`),
    ...[...decisions.artists].filter(([key]) => !billed.has(key)).map(([, d]) => `artist "${d.name}"`),
  ];
  plan.storedCount = comparison.matches.length - plan.skipped.filter((s) => comparison.matches.some((m) => m.listing === s.listing)).length;
  return plan;
}

/**
 * Settles which artist a feed name is: the stored artist of exactly that name,
 * the reviewer's answer, or a new artist when no stored name is close. A close
 * name is a question, because the closest name is so often another act. A name
 * answered as text only is no artist, also when one of that name is stored.
 */
function artistSettler({ client, decisions }: PlanInput): (name: string) => Promise<Settled> {
  const search = once((name: string) => lookup(`artist "${name}"`, () => searchArtistsByName(client, name)));
  const aliasesOf = once(async (id: string): Promise<string[]> => {
    const { aliases } = await lookup(`the aliases of artist ${id}`, () => client.get<{ aliases?: { alias: string }[] | null }>(`/artists/${id}/aliases`));
    return (aliases ?? []).map((a) => a.alias);
  });
  return async (raw) => {
    const name = plainName(raw);
    const decided = decisions.artists.get(nameKey(raw))?.answer;
    if (typeof decided === "object") return { act: { name, ...decided }, stored: false };
    if (typeof decided === "number") {
      const artist = await lookup(`artist ${decided}`, () => client.get<{ id: number; name: string }>(`/artists/${decided}`));
      return { act: { name: artist.name, id: artist.id }, stored: true };
    }
    const variant = initialsVariant(name);
    const found = [...(await search(name)), ...(variant === null ? [] : await search(variant))].filter((artist, i, all) => all.findIndex((a) => a.id === artist.id) === i);
    const same = found.filter((artist) => sameArtistName(artist.name, name));
    const spelledAlike = same.filter((artist) => plainName(artist.name).toLowerCase() === name.toLowerCase());
    const [exact, another] = spelledAlike.length > 0 ? spelledAlike : same;
    if (exact && another) {
      return { question: `"${name}" could be "${exact.name}" #${exact.id} or "${another.name}" #${another.id}: which artist is it?` };
    }
    if (exact) return { act: { name: exact.name, id: exact.id }, stored: true };
    if (decided === "new") return { act: { name, new: true }, stored: false };
    const near = found
      .filter((artist) => nearName(name, artist.name))
      .map((artist) => ({ ...artist, score: artistNameScore(name, artist.name) }))
      .sort((a, b) => b.score - a.score);
    if (near.length > 0) {
      const names = near.slice(0, 3).map((a) => `"${a.name}" #${a.id}`);
      return { question: `"${name}" is not stored; the nearest is ${names.join(", ")}. Is it that artist, or new?` };
    }
    // The search also finds artists by alias, and returns only their main names.
    for (const artist of found) {
      const alias = (await aliasesOf(String(artist.id))).find((a) => nearName(name, a));
      if (alias !== undefined) return { question: `"${name}" is not stored, but "${artist.name}" #${artist.id} is also known as "${alias}". Is it that artist, or new?` };
    }
    return { act: { name, new: true }, stored: false };
  };
}

/** Whether the reviewer said that a feed name has no artist page. */
function isTextOnly(name: string, decisions: VenueDecisions): boolean {
  return typeof decisions.artists.get(nameKey(name))?.answer === "object";
}

/** An act with the role the feed states. A text-only name has none: roles belong to artists. */
function billed(act: AddedAct, listing: Listing, name: string): AddedAct {
  return act.text_only ? act : { ...act, ...statedRole(listing, name) };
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
  if (mayJoinActs(name)) doubts.push(`"${name}" may be several acts`);
  if (NIGHT_WORDING.test(name)) doubts.push(`"${name}" may be a note about times or prices, not an act`);
  return doubts;
}

/** A date as nameKey writes it, year or not: "jan 10", "sunday january 10th 2027", "1 10". */
function spokenDate(date: string): string {
  const [year, month, day] = date.split("-").map(Number);
  const at = new Date(Date.UTC(year, month - 1, day));
  const name = (part: "month" | "weekday") => at.toLocaleDateString("en-US", { [part]: "long", timeZone: "UTC" }).toLowerCase();
  const months = `(?:${name("month")}|${name("month").slice(0, 3)}t?) 0?${day}(?:st|nd|rd|th)?`;
  return `(?:(?:${name("weekday")}|${name("weekday").slice(0, 3)}) )?(?:${months}|0?${month} 0?${day})(?: (?:20)?${year % 100})?`;
}

/** Words that may name a day, as nameKey writes them. */
const MAY_NAME_A_DAY =
  /\b(?:(?:mon|tues?|wed(?:nes)?|thu(?:rs?)?|fri|sat(?:ur)?|sun)(?:day)?|(?:jan|feb|mar|apr|may|jun|jul|aug|sept?|oct|nov|dec)(?:uary|ruary|ch|il|e|y|ust|tember|ober|ember)?|\d{1,2}(?:st|nd|rd|th)|\d{1,2} \d{1,2}(?! ?[ap] ?m\b)|dates?|next|week|month|tomorrow|tonight|rescheduled)\b/;

/**
 * What a listing says of being called off, or null. "Moved to" this very venue
 * is not, unless the text after it may name a day other than the listing's own.
 */
function calledOff(listing: Listing, venue: RefreshVenue): string | null {
  const everything = [listingText(listing.event), ...listing.event.acts.map((act) => act.name)].join(" | ");
  const here = nameKey(venue.name).replace(/^the /, "");
  const own = spokenDate(listing.date);
  const movedHere = (after: string) => {
    if (MAY_NAME_A_DAY.test(nameKey(after).replace(new RegExp(`\\b${own}\\b`, "g"), "|"))) return false;
    // The place ends at the next mark: "The Observatory North Park" is another room than "The Observatory".
    const place = nameKey(after.split(/[|()[\],:;!]|\s[-\u2013\u2014]\s/, 1)[0]).replace(/^the /, "").replace(new RegExp(` on ${own}$`), "");
    return place === here || place.startsWith(`${here} from `);
  };
  for (const found of everything.matchAll(new RegExp(CALLED_OFF, "gi"))) {
    if (!(/^moved/i.test(found[0]) && movedHere(everything.slice(found.index + found[0].length)))) return found[0];
  }
  return null;
}

/** The bill role the feed states for an act, whichever name the reviewer settled on. */
function statedRole(listing: Listing, name: string): { set_type?: string } {
  const setType = listing.event.acts.find((act) => nameKey(act.name) === nameKey(name))?.setType;
  return setType ? { set_type: setType } : {};
}

/** Whether an act is already among others: the API refuses a bill that has one twice. */
function isBilled(act: AddedAct, among: { id?: number; name: string }[]): boolean {
  return among.some((other) => (act.id !== undefined && act.id === other.id) || sameArtistName(act.name, other.name));
}

async function planNew(unmatched: Unmatched, context: Context, plan: RefreshPlan): Promise<void> {
  const { listing, others, secondOf } = unmatched;
  const { comparison, decisions, settle, stored, venue, zone } = context;
  const { event, date } = listing;
  const decision = decisions.listings.get(listing.key);
  const text = listingText(event);
  const reasons: string[] = [];

  if (typeof decision?.show === "number") reasons.push(`show ${decision.show} is not a stored show of ${date} here, or another listing already stands for it`);

  // Either answer says that this is a show of its own; neither says that it is still on.
  const confirmed = decision?.acts !== undefined || decision?.show === "new";
  const names = decision?.acts ?? listingActs(event);
  const acts: AddedAct[] = [];
  let unsettled = names.length === 0 && decision?.acts === undefined;
  for (const [index, name] of names.entries()) {
    const settled = await settle(name);
    // With no stored artist behind it, a listing's first act is as likely to be the event's name.
    const unknownLead = index === 0 && !confirmed && !decisions.artists.has(nameKey(name));
    if ("question" in settled) {
      reasons.push(settled.question);
      unsettled = true;
      continue;
    }
    if (isBilled(settled.act, acts)) continue;
    acts.push(billed(settled.act, listing, name));
    if (settled.stored || decision?.acts !== undefined || decisions.artists.has(nameKey(name))) continue;
    if (unknownLead) reasons.push(`"${name}" is not a stored artist: is it an act, or the event's name?`);
    reasons.push(...(await doubtsAbout(name, context)));
  }
  if (names.length === 0 && decision?.acts === undefined) reasons.push("the feed names no act");
  const artists = acts.filter((act) => !act.text_only);
  if (artists.length === 0 && !unsettled && !decision?.title) {
    reasons.push(`no artist is on the bill: give the night's own name as its title, and "is_party_night": true if it is a party`);
  }
  const off = calledOff(listing, venue);
  if (off) reasons.push(`the listing says "${off}": if it is on all the same, add it on the site`);

  if (!confirmed) {
    const everything = [text, ...event.acts.map((act) => act.name)].join(" ");
    const kind = NOT_A_CONCERT.exec(everything) ?? FESTIVAL.exec(everything);
    if (kind) reasons.push(`the listing says "${kind[0]}": is it a concert?`);
    if (names[0] && eventWording(names[0])) reasons.push(`"${names[0]}" may name a presenter or an event, not an act`);
    if (secondOf) reasons.push(`it shares an act with #${secondOf.id}, which another listing that night stands for: a second show, or one show listed twice?`);
    else for (const other of others) reasons.push(`${describe(other)} is stored that night and not in the feed: is it this show?`);
    for (const gone of comparison.gone) {
      if (gone.date !== date && names[0] && knownNames(gone.show).some(({ name }) => sameOnBill(name, names[0]))) {
        reasons.push(`${describe(gone.show)} is stored on ${gone.date} and gone from the feed: did it move to this date?`);
      }
    }
  }

  // ph batch reads a show that shares an artist with a stored one that night, or the title when one has no artist, as that show, and would put these times on it.
  const artistNames = [...names.filter((name) => !isTextOnly(name, decisions)), ...artists.map((act) => act.name)];
  const sharesAct = (bill: { id?: number; name: string }[]) =>
    bill.some((artist) => artistNames.some((name) => artistNameScore(artist.name, name) >= SAME_SHOW_ACT_SCORE) || (artist.id !== undefined && artists.some((act) => act.id === artist.id)));
  const sameNight = (bill: { id?: number; name: string }[], title?: string) =>
    sharesAct(bill) || sameTitledNight({ title: decision?.title, artists: artistNames }, { title, artists: bill.map((artist) => artist.name) });
  const taken = stored.find((show) => dayInZone(Date.parse(show.event_date), zone) === date && sameNight(show.artists, show.title));
  if (taken && (confirmed || reasons.length === 0)) reasons.push(`ph batch would take it for ${describe(taken)}; if it is a second show, add it on the site and skip it here`);
  // For the same reason a night's second listing of an act cannot follow the first into the batch.
  const twin = plan.newShows.find((n) => n.listing.date === date && sameNight(n.acts.filter((act) => !act.text_only), n.title));
  if (twin) reasons.push(`it shares ${sharesAct(twin.acts.filter((act) => !act.text_only)) ? "an act" : "its title"} with the new show "${twin.listing.key}": one show listed twice, or a second show to add on the site?`);

  if (reasons.length > 0) {
    plan.questions.push({ key: listing.key, date, text, reasons: [...new Set(reasons)] });
    return;
  }
  plan.newShows.push({
    listing,
    acts,
    ...(decision?.title ? { title: decision.title } : {}),
    ...(decision?.is_party_night ? { isPartyNight: true } : {}),
    ...(decision?.night_kind ? { nightKind: decision.night_kind } : {}),
    ...(decisions.ignoreTimes ? {} : { musicAt: event.musicAt, doorsAt: event.doorsAt }),
  });
}

/** Why a start correction would be refused or wrong, or null. */
function startObjection(match: Match, context: Context, times: StoredTimes | undefined, stated: ShowTimes): string | null {
  const { show, copies, sure, start } = match;
  const decided = context.decisions.listings.get(match.listing.key)?.show !== undefined;
  if (context.decisions.ignoreTimes) return "the decisions file says to ignore this venue's times";
  if (show.is_cancelled) return "the show is marked cancelled";
  if (copies.length > 0) return "the show looks stored twice";
  if (!sure) return "it may be another show";
  if (stated.musicAt === undefined || !times || !start) return "ph does not store that clock";
  const music = times.music_at ? Date.parse(times.music_at) : undefined;
  if (music !== undefined && music !== Date.parse(times.event_date) && music !== Date.parse(stated.musicAt)) return "the show has a music time of its own";
  if (times.doors_at && Date.parse(times.doors_at) > Date.parse(stated.musicAt)) return "the stored doors time is after the feed's start";
  // A start at the placeholder hour with no music time was never a stated one, so any distance from it is fine.
  const placeholder = start.stored === PLACEHOLDER_START && !times.music_at;
  if (start.minutesApart >= SAME_SHOW_SPAN_MINUTES && !placeholder && !decided) return `${start.minutesApart} minutes apart: it may be a second show`;
  return null;
}

/** Puts the reviewer's party mark and kind of night on a change where the show has others. Returns what to report. */
function markNight(change: ShowChange, { listing, show }: Match, decisions: VenueDecisions): string[] {
  const { is_party_night: party, night_kind: kind } = decisions.listings.get(listing.key) ?? {};
  if (kind !== undefined && kind !== show.night_kind) change.night_kind = kind;
  if (party === undefined || party === (show.is_party_night ?? false)) return [];
  if (party && show.artists.length > 0) return ["the decisions file calls it a party night, and it has an artist on its bill, which makes it a concert"];
  change.is_party_night = party;
  return [];
}

async function planStored(match: Match, context: Context, plan: RefreshPlan): Promise<void> {
  const { listing, show, sure } = match;
  const { client, decisions, settle, venue } = context;
  const { key, date } = listing;
  const { musicAt, doorsAt } = listing.event;
  const text = listingText(listing.event);

  if (calledOff(listing, venue)) {
    plan.calledOff.push({ date, show, text });
    return;
  }

  const notes = [...match.differs];
  const reasons: string[] = [];
  const change: ShowChange = { show_id: show.id, date, event_date: show.event_date, listing: text, bill: knownNames(show).map(({ name }) => name) };
  if (show.is_cancelled) notes.unshift("it is marked cancelled here, and the feed still lists it");

  // Only a show known to be this listing takes anything from it. One of two copies does not: which one stays is a person's call.
  const single = !show.is_cancelled && match.copies.length === 0;
  const open = sure && single;
  if (open) {
    const added: AddedAct[] = [];
    for (const act of match.joined) reasons.push(`the feed's "${act}" seems to name acts the show does not have: which acts are on the bill?`);
    for (const name of match.missing) {
      const settled = await settle(name);
      if ("question" in settled) {
        reasons.push(settled.question);
        continue;
      }
      if (isBilled(settled.act, [...show.artists, ...(show.text_acts ?? []), ...added])) continue;
      // An artist on a bill that has none turns the night into a concert, so nobody but the reviewer puts one there.
      if (show.artists.length === 0 && !settled.act.text_only && !decisions.artists.has(nameKey(name))) {
        reasons.push(`"${name}" would be the first artist on the bill of ${describe(show)}: is it an artist with released music, or text only?`);
        continue;
      }
      if (!settled.stored && !decisions.artists.has(nameKey(name)) && !decisions.listings.get(key)?.acts) reasons.push(...(await doubtsAbout(name, context)));
      added.push(billed(settled.act, listing, name));
    }
    // Acts are added at the end of the bill, so they wait for the unsettled one to keep the feed's order.
    if (added.length > 0 && reasons.length === 0) change.add_artists = added;
    for (const artist of show.artists) {
      if (isTextOnly(artist.name, decisions)) notes.push(`"${artist.name}" is text only by the decisions file, and artist #${artist.id} is on the show's bill`);
    }
    for (const { name, kind } of show.text_acts ?? []) {
      const answer = decisions.artists.get(nameKey(name))?.answer;
      if (typeof answer === "object" && answer.act_kind && answer.act_kind !== kind) {
        notes.push(`"${name}" is "${answer.act_kind}" by the decisions file, and the show says ${kind ? `"${kind}"` : "nothing"}: change it on the site`);
      }
    }
    notes.push(...markNight(change, match, decisions));
  } else {
    const more = [...match.joined, ...match.missing];
    if (more.length > 0) notes.push(`the feed also lists ${more.join(", ")}`);
    if (single) reasons.push(`is it ${describe(show)}, or a new show?`, ...notes.splice(0));
  }

  let times: StoredTimes | undefined;
  let stated: ShowTimes = { refusals: [] };
  if (open && musicAt !== undefined && !decisions.ignoreTimes) {
    times = await lookup(`show ${show.id}`, () => client.get<StoredTimes>(`/shows/${show.id}`));
    stated = resolveShowTimes({ eventDate: date, statedDoors: doorsAt, statedMusic: musicAt, timezone: venue.timezone ?? undefined });
  }
  const setsDoors = !times?.doors_at && stated.doorsAt !== undefined ? { doors_at: doorsAt } : {};

  const ownMusic = !match.start && !!times?.music_at && stated.musicAt !== undefined && Date.parse(times.music_at) !== Date.parse(stated.musicAt);
  if (match.start) {
    const { stored, feed } = match.start;
    const objection = startObjection(match, context, times, stated);
    if (!objection) change.start = { from: stored, to: musicAt!, ...setsDoors };
    plan.startDiffers.push({ key, date, show, stored, feed, ...(objection ? { notProposed: objection } : change.start?.doors_at ? { doors: doorsAt } : {}) });
  } else if (times && stated.musicAt !== undefined && (!times.music_at || setsDoors.doors_at)) {
    if (times.doors_at && Date.parse(times.doors_at) > Date.parse(stated.musicAt)) notes.push("the stored doors time is after the start");
    else if (!ownMusic) {
      change.fill_times = { music_at: musicAt!, ...setsDoors };
      plan.timesToFill.push({ date, show, ...(times.music_at ? {} : { music: musicAt }), ...(setsDoors.doors_at ? { doors: doorsAt } : {}) });
    }
  }
  if (ownMusic) notes.push(`its stored music time is not the ${musicAt} the feed gives`);

  if (reasons.length > 0) plan.questions.push({ key, date, text, showId: show.id, reasons });
  if (notes.length > 0) plan.differs.push({ key, date, show, notes });
  if (change.add_artists || change.start || change.fill_times || marksNight(change)) plan.changes.push(change);
}

/** A stored show as a report names it: "#18220 (Jim James)", or by its title when it has no artist. */
export function describe(show: StoredShow): string {
  const names = knownNames(show).map(({ name, as }) => (as === "text only" ? `${name}, text only` : name));
  return `#${show.id} (${names.join(", ") || "no acts"})`;
}
