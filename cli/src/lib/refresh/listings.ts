/**
 * The listings file: venues' events that somebody has already read from their
 * calendars, for venues whose calendar no script reads.
 *
 *   { "34": {
 *       "source_url": "https://hall.example/calendar",
 *       "read_at": "2026-12-30T18:00:00Z",
 *       "events": [
 *         { "date": "2027-01-15", "title": "Moon Party Night", "acts": [{ "name": "Moon", "setType": "headliner" }],
 *           "doorsAt": "7:00 PM", "musicAt": "8:00 PM", "price": 25, "ticketUrl": "https://tix.example/1" },
 *         { "date": "2027-01-16", "title": "Owls and Friends", "acts": [], "doorsAt": "6:30 PM" }] } }
 *
 * Venues are keyed by id, and events have the FeedEvent shape. Nothing a
 * reader would have cleaned or refused has been checked yet, so everything is
 * checked here, and a value that does not read is refused, never dropped. An
 * event with no acts gets them from its title, as readEvent says.
 */
import { cleanHtmlText, decodeEntities, httpUrl, titleBeyondAct, twelveHourClock } from "../feeds/fields";
import { titleActs } from "../feeds/lineup";
import type { FeedAct, FeedEvent } from "../feeds/types";
import { MAX_SHOW_PRICE, MIN_SHOW_PRICE } from "../schemas";
import { parseClockTime, readEventDate } from "../showTimes";
import { object, onlyKeys, venueEntries } from "./json";

/** One venue's events, checked. */
export interface PreparedList {
  /** The calendar address the events were read from. */
  sourceUrl: string;
  readAt: Date;
  events: FeedEvent[];
}

function text(value: unknown): string {
  const cleaned = cleanHtmlText(value);
  if (cleaned === "") throw new Error("must be text; leave the key out when the page states none");
  return cleaned;
}

function clock(value: unknown): string {
  const read = parseClockTime(value);
  const shown = read && twelveHourClock(read.hour, read.minute);
  if (!shown) throw new Error('must be a clock such as "7:30 PM"');
  return shown;
}

function price(value: unknown): number {
  if (typeof value !== "number" || !(value >= MIN_SHOW_PRICE && value <= MAX_SHOW_PRICE)) {
    throw new Error(`must be a number from ${MIN_SHOW_PRICE} to ${MAX_SHOW_PRICE}`);
  }
  return value;
}

function date(value: unknown): string | null {
  if (value === null) return null;
  const read = readEventDate(value, "UTC");
  if (read?.kind !== "day") throw new Error("must be a day that exists, as YYYY-MM-DD, or null when the page states none");
  return read.day;
}

function link(value: unknown): string {
  const url = typeof value === "string" ? httpUrl(decodeEntities(value)) : undefined;
  if (url === undefined) throw new Error("must be an http or https address");
  return url;
}

function setType(value: unknown): FeedAct["setType"] {
  if (value !== "headliner" && value !== "special_guest") throw new Error('must be "headliner" or "special_guest"');
  return value;
}

function acts(value: unknown): FeedAct[] {
  if (!Array.isArray(value)) throw new Error("must be a list, empty when the page names no act");
  return value.map((act, index) => read<FeedAct>(act, ACT_FIELDS, ["name"], `act ${index + 1}`));
}

/** A reader for every field of T: each returns the checked value or throws what it must be. */
type Fields<T> = { [K in keyof T]-?: (value: unknown) => T[K] };

const ACT_FIELDS: Fields<FeedAct> = { name: text, setType };

const EVENT_FIELDS: Fields<FeedEvent> = {
  date,
  title: text,
  acts,
  doorsAt: clock,
  musicAt: clock,
  price,
  doorPrice: price,
  ticketUrl: link,
  ageRequirement: text,
  room: text,
  feedExcluded: text,
  feedId: text,
};

/** Read an object field by field. Throws on a key T does not have, a required one that is missing and a value that does not read. */
function read<T>(value: unknown, fields: Fields<T>, required: (keyof T & string)[], where: string): T {
  const raw = object(value, where);
  onlyKeys(raw, Object.keys(fields), where);
  const missing = required.find((key) => !(key in raw));
  if (missing) throw new Error(`${where} has no ${missing}`);
  const checked = Object.entries(raw).map(([key, given]) => {
    try {
      return [key, fields[key as keyof T](given)];
    } catch (err) {
      throw new Error(`${where}: ${key} ${err instanceof Error ? err.message : String(err)}`);
    }
  });
  return Object.fromEntries(checked) as T;
}

/** How an error names an event: its place in the list, and its date and title as far as it has them. */
function eventName(value: unknown, index: number): string {
  const { date, title } = (value ?? {}) as Record<string, unknown>;
  const stated = [date, title].filter((part) => typeof part === "string").join(" ");
  return `event ${index + 1}${stated ? ` (${stated})` : ""}`;
}

/**
 * One checked event. When the page gives only a title, that title is the bill,
 * read as the tribe-events-rest reader reads one: split by the shared rule, and
 * kept as the title only when it says more than the first act. A title that
 * names nobody leaves the event without acts. Acts the list gives stay as given.
 */
function readEvent(value: unknown, where: string): FeedEvent {
  const checked = read<FeedEvent>(value, EVENT_FIELDS, ["date", "acts"], where);
  if (checked.title === undefined && checked.acts.length === 0) throw new Error(`${where} has neither a title nor acts`);
  if (checked.title === undefined || checked.acts.length > 0) return checked;
  const { title, ...rest } = checked;
  const acts = titleActs(title);
  const beyond = titleBeyondAct(title, acts[0]?.name);
  return { ...rest, acts, ...(beyond ? { title: beyond } : {}) };
}

/** Parse a listings file into each venue's entry, by venue id. preparedList checks an entry, so a bad one stops its own venue only. */
export function parseListings(contents: string): Map<number, unknown> {
  return venueEntries(contents, "listings");
}

/** A site's host. A site answers with and without "www.", so the two are one host. */
function siteHost(url: string | null): string | undefined {
  const address = httpUrl(url);
  return address && new URL(address).hostname.replace(/^www\./, "");
}

/**
 * One venue's checked events. Throws, naming the venue and the event, on
 * anything it does not know, and when the list was read on another host than
 * the venue's registered address: it would then be another venue's list. Two
 * venues on one site are not told apart here.
 */
export function preparedList(venues: Map<number, unknown>, venueId: number, registeredUrl: string | null, now: Date): PreparedList {
  const where = `venue ${venueId}`;
  if (!venues.has(venueId)) throw new Error(`${where} is not in the listings file`);
  const entry = object(venues.get(venueId), where);
  onlyKeys(entry, ["source_url", "read_at", "events"], where);

  const sourceUrl = httpUrl(entry.source_url);
  if (sourceUrl === undefined) throw new Error(`${where}: source_url must be an http or https address`);
  const registered = siteHost(registeredUrl);
  if (registered === undefined) throw new Error(`${where} is registered without an http or https address to compare source_url with: register its calendar's address`);
  if (siteHost(sourceUrl) !== registered) {
    throw new Error(`${where}: source_url is on ${siteHost(sourceUrl)}, but the venue is registered on ${registered}: is it this venue's list?`);
  }
  // An instant on a day that does not exist reads as a later one, so its day is read on its own too.
  const day = typeof entry.read_at === "string" ? entry.read_at.slice(0, 10) : undefined;
  if (readEventDate(entry.read_at, "UTC")?.kind !== "instant" || readEventDate(day, "UTC")?.kind !== "day") throw new Error(`${where}: read_at must be an ISO time with its zone, such as 2026-12-30T18:00:00Z`);
  const readAt = new Date(entry.read_at as string);
  if (readAt > now) throw new Error(`${where}: read_at is in the future`);
  if (!Array.isArray(entry.events)) throw new Error(`${where}: events must be a list`);
  return {
    sourceUrl,
    readAt,
    events: entry.events.map((value, index) => readEvent(value, `${where}, ${eventName(value, index)}`)),
  };
}
