/**
 * Comparing one venue's feed with its stored shows, night by night. Pure: it
 * reads nothing and decides nothing about writing. What it cannot tell apart
 * it reports as a question instead of picking an answer.
 */
import type { FeedEvent } from "../feeds/types";
import { roomKey, type DateWindow } from "../feeds/screen";
import { dayInZone, parseClockTime } from "../showTimes";
import { SAME_SHOW_SPAN_MINUTES } from "../sameRoomOtherTime";
import { billOf } from "../textActs";
import { containsName, joinsName, mayJoinActs, nameKey, nearName, onlyNames, sameOnBill } from "./names";

/** A stored show, as GET /venues/{id}/shows returns it. */
export interface StoredShow {
  id: number;
  title?: string;
  event_date: string;
  is_cancelled?: boolean;
  /** The acts with an artist page; the names without one are in text_acts. */
  artists: { id: number; name: string }[];
  text_acts?: { name: string; kind?: string | null; position: number }[];
  is_party_night?: boolean;
  night_kind?: string | null;
}

/** One name a stored show is known by. */
interface KnownName {
  name: string;
  /** Unset for an act with an artist page. */
  as?: "title" | "text only";
}

/**
 * What a listing may call a stored show, first name first: its whole bill, and
 * before it the title when no artist is on the bill, since the title then
 * stands where a listing names its first act.
 */
export function knownNames(show: StoredShow): KnownName[] {
  const bill = billOf(show).map(({ name, ...act }): KnownName => ("text_only" in act ? { name, as: "text only" } : { name }));
  return show.artists.length === 0 && show.title?.trim() ? [{ name: show.title, as: "title" }, ...bill] : bill;
}

/** One upcoming feed event and the key a decisions file names it by. */
export interface Listing {
  key: string;
  date: string;
  event: FeedEvent;
}

export interface Match {
  listing: Listing;
  show: StoredShow;
  /** Other stored shows that night that look like this one. */
  copies: StoredShow[];
  /**
   * Whether the two are known to be one show: a reviewer said so, the
   * listing's title is an act of the show, or an act is on both bills by name
   * and one of the two first acts is on the other bill.
   * A resident host or a shared opener alone does not make two bills one.
   */
  sure: boolean;
  /** Set when the listing starts at another time than the show. */
  start?: { stored: string; feed: string; minutesApart: number };
  /** Feed acts on neither this show nor a second copy of it. The first act of a listing is never here. */
  missing: string[];
  /** Feed strings that hold an act of this show and, it seems, others it does not have. */
  joined: string[];
  /** Differences between the two bills that adding an act would not settle. */
  differs: string[];
}

export interface Unmatched {
  listing: Listing;
  /** Stored shows that night that no listing accounts for. */
  others: StoredShow[];
  /** The stored show another listing that night already stands for, when this one shares its acts. */
  secondOf?: StoredShow;
}

export interface GoneShow {
  show: StoredShow;
  date: string;
  /** What else the feed says about the act: another date, another room, marked off. */
  notes: string[];
}

export interface Comparison {
  matches: Match[];
  unmatched: Unmatched[];
  gone: GoneShow[];
  /** Two stored shows that look like one. */
  storedTwice: { date: string; shows: [StoredShow, StoredShow] }[];
}

export interface CompareInput {
  upcoming: FeedEvent[];
  /** Every event the feed gave, the dropped ones included. */
  all: FeedEvent[];
  stored: StoredShow[];
  zone: string;
  window: DateWindow;
  /** The recipe's rooms, when it names any. */
  roomNames?: string[];
}

/** What a reviewer said about a listing that bears on which show it is: see ListingDecision. */
export interface ListingAnswers {
  skip?: string;
  acts?: string[];
  show?: number | "new";
  title?: string;
}

/** The feed's words for "nothing more to name", which are never acts. */
const NOT_AN_ACT = /^(?:(?:and|&|plus)\s+)?(?:very\s+)?(?:special\s+)?(?:guests?|more|friends|others|support|tba|tbd)(?:\s*\(?(?:tba|tbd)\)?)?[!.…]*$/i;

/** The acts a listing names, in bill order, each once. */
export function listingActs(event: FeedEvent): string[] {
  const seen = new Set<string>();
  return event.acts
    .map((act) => act.name)
    .filter((name) => {
      const key = nameKey(name);
      if (key === "" || NOT_AN_ACT.test(name.trim()) || seen.has(key)) return false;
      seen.add(key);
      return true;
    });
}

/** Everything the feed says a listing is, for reports and text rules. */
export function listingText(event: FeedEvent): string {
  return event.title ?? event.acts.map((act) => act.name).join(", ");
}

/**
 * The upcoming events with their keys: the date, then the feed's id or, where
 * it gives none, the title. Dated, because a feed may reuse an id across the
 * nights of a run.
 */
export function listings(upcoming: FeedEvent[]): Listing[] {
  const uses = new Map<string, number>();
  return upcoming.map((event) => {
    if (event.date === null) throw new Error("an upcoming event has no date");
    const base = `${event.date} ${event.feedId ?? (nameKey(listingText(event)).slice(0, 60).trim() || "(no title)")}`;
    const n = (uses.get(base) ?? 0) + 1;
    uses.set(base, n);
    return { key: n === 1 ? base : `${base} #${n}`, date: event.date, event };
  });
}

/** An instant's venue-local clock as minutes since midnight. */
function localMinutes(instant: string, zone: string): number {
  const parts = new Intl.DateTimeFormat("en-US", { timeZone: zone, hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).formatToParts(
    new Date(instant),
  );
  const of = (type: string) => Number(parts.find((p) => p.type === type)?.value ?? NaN);
  return (of("hour") % 24) * 60 + of("minute");
}

export function clockText(minutes: number): string {
  const hour = Math.floor(minutes / 60);
  return `${hour % 12 === 0 ? 12 : hour % 12}:${String(minutes % 60).padStart(2, "0")} ${hour < 12 ? "AM" : "PM"}`;
}

/** The clock a stored show starts at, in the venue's zone. */
export function storedClock(show: StoredShow, zone: string): string {
  return clockText(localMinutes(show.event_date, zone));
}

function feedMinutes(event: FeedEvent): number | undefined {
  const clock = parseClockTime(event.musicAt);
  return clock === null ? undefined : clock.hour * 60 + clock.minute;
}

/** The titles a listing goes by: the feed's, and the one a reviewer gave it. */
function titlesOf(event: FeedEvent, answer?: ListingAnswers): string[] {
  return [event.title, answer?.title].filter((title) => title !== undefined);
}

interface Tie {
  sharedActs: number;
  similar: number;
}

/** What ties a listing to a show: acts on both bills, and names that are only similar or stand in the listing's text. */
function tie({ acts, listing: { event }, answer }: Entry, show: StoredShow): Tie {
  const text = nameKey([event.title ?? "", ...event.acts.map((a) => a.name)].join(" "));
  const titles = titlesOf(event, answer);
  let sharedActs = 0;
  let similar = 0;
  for (const { name, as } of knownNames(show)) {
    const candidates = as === "title" ? [...acts, ...titles] : acts;
    if (candidates.some((act) => sameOnBill(act, name))) sharedActs++;
    else if (containsName(text, nameKey(name)) || candidates.some((act) => nearName(act, name))) similar++;
  }
  return { sharedActs, similar };
}

interface Entry {
  listing: Listing;
  acts: string[];
  answer?: ListingAnswers;
}

function group<T>(items: T[], day: (item: T) => string): Map<string, T[]> {
  const days = new Map<string, T[]>();
  for (const item of items) days.set(day(item), [...(days.get(day(item)) ?? []), item]);
  return days;
}

export function compareNights(input: CompareInput, answers: Map<string, ListingAnswers> = new Map()): Comparison {
  const { zone, window } = input;
  const dayOf = (show: StoredShow) => dayInZone(Date.parse(show.event_date), zone);
  // The feed is only read inside the window, so a stored show outside it is not missing from the feed.
  const stored = input.stored.filter((s) => dayOf(s) >= window.today && dayOf(s) < window.boundDay);
  const storedByDay = group(stored, dayOf);
  const entries: Entry[] = listings(input.upcoming).map((listing) => {
    const answer = answers.get(listing.key);
    return { listing, acts: answer?.acts ?? listingActs(listing.event), answer };
  });

  const result: Comparison = { matches: [], unmatched: [], gone: [], storedTwice: [] };
  const entriesByDay = group(entries, (e) => e.listing.date);
  for (const date of [...new Set([...storedByDay.keys(), ...entriesByDay.keys()])].sort()) {
    compareNight(date, entriesByDay.get(date) ?? [], storedByDay.get(date) ?? [], input, result);
  }
  return result;
}

function compareNight(date: string, entries: Entry[], shows: StoredShow[], input: CompareInput, result: Comparison): void {
  const { zone } = input;
  const minutesApart = (entry: Entry, show: StoredShow) => {
    const feed = feedMinutes(entry.listing.event);
    return feed === undefined ? 0 : Math.abs(feed - localMinutes(show.event_date, zone));
  };
  const pairs = entries.flatMap((entry) =>
    shows.flatMap((show) => {
      if (entry.answer?.show === "new") return [];
      if (entry.answer?.show !== undefined) {
        return entry.answer.show === show.id ? [{ entry, show, sharedActs: Number.MAX_SAFE_INTEGER, similar: 0, apart: 0 }] : [];
      }
      const t = tie(entry, show);
      return t.sharedActs + t.similar > 0 ? [{ entry, show, ...t, apart: minutesApart(entry, show) }] : [];
    }),
  );
  // The strongest tie is settled first; between equal ties the nearer start wins, which tells an early show from a late one.
  // A skipped listing only takes a show no other listing wants.
  const skipped = (entry: Entry) => Number(entry.answer?.skip !== undefined);
  pairs.sort((a, b) => skipped(a.entry) - skipped(b.entry) || b.sharedActs - a.sharedActs || b.similar - a.similar || a.apart - b.apart || a.show.id - b.show.id);

  const showOf = new Map<Entry, StoredShow>();
  const entryOf = new Map<StoredShow, Entry>();
  for (const { entry, show } of pairs) {
    if (showOf.has(entry) || entryOf.has(show)) continue;
    showOf.set(entry, show);
    entryOf.set(show, entry);
  }

  const copies = new Map<StoredShow, StoredShow[]>();
  const alone: StoredShow[] = [];
  for (const show of shows) {
    if (entryOf.has(show)) continue;
    const tied = pairs.find((p) => p.show === show);
    const original = tied && showOf.get(tied.entry);
    if (!original) {
      alone.push(show);
      continue;
    }
    // Starts this far apart are an early and a late show, and the feed has only one of them.
    if (Math.abs(localMinutes(show.event_date, zone) - localMinutes(original.event_date, zone)) >= SAME_SHOW_SPAN_MINUTES) {
      result.gone.push({ show, date, notes: [`it shares an act with #${original.id} that night, which the feed lists`] });
      continue;
    }
    copies.set(original, [...(copies.get(original) ?? []), show]);
    result.storedTwice.push({ date, shows: [original, show] });
  }

  for (const entry of entries) {
    const show = showOf.get(entry);
    if (show) {
      result.matches.push(matchOf(entry, show, copies.get(show) ?? [], zone));
      continue;
    }
    const secondOf = pairs.find((p) => p.entry === entry)?.show;
    result.unmatched.push({ listing: entry.listing, others: alone, ...(secondOf ? { secondOf } : {}) });
  }
  for (const show of alone) result.gone.push({ show, date, notes: elsewhere(show, date, input) });
}

function matchOf(entry: Entry, show: StoredShow, copies: StoredShow[], zone: string): Match {
  const { listing, acts } = entry;
  const known = knownNames(show);
  const ownTitle = known.find(({ as }) => as === "title")?.name;
  const billedNames = [show, ...copies].flatMap(knownNames).map(({ name }) => name);
  // A feed that joins its acts in one string names each of them all the same.
  const onBill = (act: string) => billedNames.some((name) => sameOnBill(name, act)) || onlyNames(act, billedNames);
  const everything = ` ${nameKey([listing.event.title ?? "", ...acts].join(" , "))} `;
  const namedInAct = (name: string) => acts.some((act) => sameOnBill(act, name) || joinsName(act, name) || (onlyNames(act, billedNames) && ` ${nameKey(act)} `.includes(` ${nameKey(name)} `)));

  const missing: string[] = [];
  const joined: string[] = [];
  const differs: string[] = [];
  acts.forEach((act, index) => {
    if (onBill(act)) return;
    const near = known.find(({ name }) => !acts.some((a) => sameOnBill(a, name)) && nearName(act, name));
    // A reviewer's bill names one act at a time.
    if (near && entry.answer?.acts === undefined && mayJoinActs(act) && containsName(nameKey(act), nameKey(near.name))) joined.push(act);
    else if (near) differs.push(`the feed says "${act}", the show has "${near.name}"`);
    // Added acts go last on the bill, which is wrong for the act the feed lists first, unless the night is known by its title.
    else if (index === 0 && ownTitle === undefined) differs.push(`the feed lists "${act}" first, and the show does not have it`);
    else missing.push(act);
  });
  for (const { name, as } of known) {
    if (as === "title" || namedInAct(name) || acts.some((act) => nearName(act, name))) continue;
    const onlyText = everything.includes(` ${nameKey(name)} `);
    differs.push(`the show has ${as === "text only" ? "the text-only name " : ""}"${name}", ${onlyText ? "which the feed has only inside other text" : "the feed does not"}`);
  }

  const titled =
    (listing.event.title !== undefined && onBill(listing.event.title)) ||
    (ownTitle !== undefined && titlesOf(listing.event, entry.answer).some((title) => sameOnBill(title, ownTitle)));
  const sharesLead = acts.length > 0 && (onBill(acts[0]) || (known.length > 0 && namedInAct(known[0].name)));
  const sure = entry.answer?.show !== undefined || titled || (acts.some(onBill) && sharesLead);
  const match: Match = { listing, show, copies, sure, missing, joined, differs };
  const feed = feedMinutes(listing.event);
  const stored = localMinutes(show.event_date, zone);
  if (feed !== undefined && feed !== stored) {
    match.start = { stored: clockText(stored), feed: clockText(feed), minutesApart: Math.abs(feed - stored) };
  }
  return match;
}

/** Where else the feed lists a gone show's first act. */
function elsewhere(show: StoredShow, date: string, input: CompareInput): string[] {
  const lead = knownNames(show)[0];
  if (!lead) return [];
  const rooms = input.roomNames && new Set(input.roomNames.map(roomKey));
  const notes = input.all
    .filter((event) => [...listingActs(event), ...(lead.as === "title" ? titlesOf(event) : [])].some((name) => nameKey(name) === nameKey(lead.name)))
    .flatMap((event) => {
      const when = event.date ?? "no date";
      if (event.feedExcluded) return [`the feed marks it off on ${when}: ${event.feedExcluded}`];
      if (rooms && !rooms.has(roomKey(event.room))) return [`the feed lists it on ${when} in ${event.room ?? "no named room"}`];
      return event.date === date ? [] : [`the feed lists it on ${when}`];
    });
  return [...new Set(notes)];
}
