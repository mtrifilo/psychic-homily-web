/**
 * A source's event list: the upcoming events a refresh stamp records, and the
 * comparison a later run makes against it to say which events are new,
 * changed or gone.
 *
 * Each event is stored as { key, date, hash, title }:
 *  - key identifies the event across reads of the same feed: "id:<feed id>"
 *    where the adapter reads the feed's own id, otherwise
 *    "dt:<date>:<digest of the normalised title>". Events that share a key
 *    within one read are told apart by "#2", "#3", ... in the order of their
 *    hashes, so the same feed always yields the same keys.
 *  - hash is the SHA-256 of "ph-feed-event/v1\n" and the event's canonical
 *    row (contentHash.ts), so it moves when any hashed field moves. Changing
 *    the row or the version reads every stored event as changed once.
 *  - title is a label for reports, never compared.
 *
 * The bounds below mirror the backend's
 * (backend/internal/services/sourceregistry/source_config.go, and the tags on
 * SourceEventInfo and RefreshSourceRequest in
 * backend/internal/api/handlers/sources/sources.go): change them together.
 * Keys and titles are built inside them; a feed with more upcoming events
 * than MAX_STORED_EVENTS is refused by the runner before anything is sent.
 */
import { createHash } from "node:crypto";
import { canonicalRow } from "./contentHash";
import { cleanText } from "./fields";
import type { FeedEvent } from "./types";

export const MAX_STORED_EVENTS = 1000;
export const MAX_EVENT_KEY_LENGTH = 128;
export const MAX_EVENT_TITLE_LENGTH = 120;

export const EVENT_HASH_VERSION = "ph-feed-event/v1";

/** Printable ASCII with no space: the backend's whole rule on a key's characters. */
const KEY_CHARACTERS = /^[!-~]+$/;

/** How a key built from the feed's own id starts. */
const ID_KEY_PREFIX = "id:";

/**
 * The longest feed id used in a key: room for the "id:" prefix and the
 * longest "#n" suffix (n at most MAX_STORED_EVENTS + 1, as suffixes skip
 * taken keys) inside MAX_EVENT_KEY_LENGTH. A longer id falls back to the
 * date-and-title key.
 */
const MAX_FEED_ID_LENGTH = MAX_EVENT_KEY_LENGTH - ID_KEY_PREFIX.length - `#${MAX_STORED_EVENTS + 1}`.length;

/** How many events of each kind a report names. */
export const CHANGE_SAMPLE_SIZE = 3;

/** One event of a stored list, as the source read route returns it. */
export interface StoredEvent {
  key: string;
  date: string;
  hash: string;
  title: string;
}

export interface EventSample {
  date: string;
  title: string;
}

export interface EventChangeGroup {
  count: number;
  /** Up to CHANGE_SAMPLE_SIZE events, earliest first. */
  sample: EventSample[];
}

/** What differs between the feed's upcoming events and the stored list. */
export interface EventChanges {
  /** Upcoming events whose key is not in the stored list. */
  new: EventChangeGroup;
  /** Upcoming events whose key is stored with a different hash. */
  changed: EventChangeGroup;
  /** Stored events dated today or later whose key the feed no longer has upcoming. */
  gone: EventChangeGroup;
}

function sha256(text: string): string {
  return createHash("sha256").update(text, "utf8").digest("hex");
}

/** The SHA-256 over the event's canonical row, versioned. */
export function eventHash(event: FeedEvent): string {
  return sha256(`${EVENT_HASH_VERSION}\n${canonicalRow(event)}`);
}

/** The event's title, or its acts when it has none, as the feed states them. */
function statedTitle(event: FeedEvent): string {
  return cleanText(event.title ?? event.acts.map((a) => a.name).join(", "));
}

/** Case, accents, punctuation and spacing ignored. */
function normalisedTitle(event: FeedEvent): string {
  return statedTitle(event)
    .normalize("NFKD")
    .replace(/\p{M}+/gu, "")
    .toLowerCase()
    .replace(/[^\p{L}\p{N}]+/gu, " ")
    .trim();
}

/** The title a stored event and a report carry: cut to MAX_EVENT_TITLE_LENGTH characters. */
function reportTitle(event: FeedEvent): string {
  const chars = [...statedTitle(event)];
  return chars.length <= MAX_EVENT_TITLE_LENGTH ? chars.join("") : `${chars.slice(0, MAX_EVENT_TITLE_LENGTH - 3).join("")}...`;
}

function baseKey(event: FeedEvent): string {
  const id = event.feedId;
  if (id !== undefined && id.length <= MAX_FEED_ID_LENGTH && KEY_CHARACTERS.test(id)) return `${ID_KEY_PREFIX}${id}`;
  return `dt:${event.date}:${sha256(normalisedTitle(event)).slice(0, 24)}`;
}

/**
 * The stored-list form of a run's upcoming events (each has a YYYY-MM-DD
 * date: the screen keeps no other), ordered by date and then key.
 */
export function eventEntries(upcoming: FeedEvent[]): StoredEvent[] {
  const byKey = new Map<string, StoredEvent[]>();
  for (const event of upcoming) {
    if (event.date === null) throw new Error("an upcoming event has no date");
    const entry: StoredEvent = { key: baseKey(event), date: event.date, hash: eventHash(event), title: reportTitle(event) };
    const group = byKey.get(entry.key);
    if (group) group.push(entry);
    else byKey.set(entry.key, [entry]);
  }
  // A suffixed key must not equal another event's own key (a feed id may
  // itself end in "#2"), so suffixes skip every key already taken.
  const taken = new Set(byKey.keys());
  const entries: StoredEvent[] = [];
  for (const [key, group] of [...byKey.entries()].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))) {
    group.sort((a, b) => (a.hash < b.hash ? -1 : a.hash > b.hash ? 1 : 0));
    entries.push(group[0]);
    let n = 1;
    for (const entry of group.slice(1)) {
      do n++;
      while (taken.has(`${key}#${n}`));
      taken.add(`${key}#${n}`);
      entries.push({ ...entry, key: `${key}#${n}` });
    }
  }
  return entries.sort((a, b) => (a.date !== b.date ? (a.date < b.date ? -1 : 1) : a.key < b.key ? -1 : a.key > b.key ? 1 : 0));
}

function group(events: StoredEvent[]): EventChangeGroup {
  const earliest = [...events].sort((a, b) => (a.date < b.date ? -1 : a.date > b.date ? 1 : 0));
  return { count: events.length, sample: earliest.slice(0, CHANGE_SAMPLE_SIZE).map((e) => ({ date: e.date, title: e.title })) };
}

/**
 * Compare a run's entries with the stored list. A stored event dated before
 * `today` (venue-local YYYY-MM-DD) has passed, by the same rule the screen
 * drops a feed's past events with, and is never gone; its key still counts,
 * so an event moved from a passed day to a later one reads as changed.
 */
export function compareEvents(current: StoredEvent[], stored: StoredEvent[], today: string): EventChanges {
  const storedByKey = new Map(stored.map((e) => [e.key, e]));
  const currentKeys = new Set(current.map((e) => e.key));
  const added: StoredEvent[] = [];
  const changed: StoredEvent[] = [];
  for (const entry of current) {
    const before = storedByKey.get(entry.key);
    if (before === undefined) added.push(entry);
    else if (before.hash !== entry.hash) changed.push(entry);
  }
  const gone = stored.filter((e) => e.date >= today && !currentKeys.has(e.key));
  return { new: group(added), changed: group(changed), gone: group(gone) };
}

/**
 * The stored events dated `today` or later that the `current` events no
 * longer hold and the `moved` events do: what listing `moved` alongside
 * `current` would bring back. A feed-id key is matched as compareEvents
 * matches it, with `moved` keyed together with `current` as one read keys
 * them. A date-and-title key is matched on its key without the "#n" suffix
 * plus its hash, because suffixes are handed out across a whole read and
 * shift when events leave it, and because unrelated events on one day can
 * share a title, while an event that only changed room hashes alike (the
 * room is not hashed). Identical copies are matched by count: the current
 * events account for the first ones, the moved events for the next. Such an
 * event is not found once anything else about it changed too, and another
 * room's row identical in every hashed field stands in for it.
 */
export function storedEventsMovedTo(current: FeedEvent[], moved: FeedEvent[], stored: StoredEvent[], today: string): StoredEvent[] {
  const currentEntries = eventEntries(current);
  const movedHashes = new Set(moved.map(eventHash));
  const movedEntries = eventEntries([...current, ...moved]).filter((e) => movedHashes.has(e.hash));
  const currentKeys = new Set(currentEntries.map((e) => e.key));
  const movedKeys = new Set(movedEntries.map((e) => e.key));
  const currentTitled = countBy(currentEntries, titledIdentity);
  const movedTitled = countBy(movedEntries, titledIdentity);
  const storedTitledSeen = new Map<string, number>();
  return stored.filter((e) => {
    if (e.date < today) return false;
    if (e.key.startsWith(ID_KEY_PREFIX)) return !currentKeys.has(e.key) && movedKeys.has(e.key);
    const identity = titledIdentity(e);
    const nth = (storedTitledSeen.get(identity) ?? 0) + 1;
    storedTitledSeen.set(identity, nth);
    // movedTitled counts the current copies too: both are keyed in one read.
    return nth > (currentTitled.get(identity) ?? 0) && nth <= (movedTitled.get(identity) ?? 0);
  });
}

function countBy<T>(items: T[], key: (item: T) => string): Map<string, number> {
  const counts = new Map<string, number>();
  for (const item of items) counts.set(key(item), (counts.get(key(item)) ?? 0) + 1);
  return counts;
}

/** A date-and-title keyed event's identity across reads: its key without the "#n" suffix, and its hash. */
function titledIdentity(e: StoredEvent): string {
  return `${e.key.replace(/#\d+$/, "")} ${e.hash}`;
}

/** Whether a comparison found anything for an agent to refresh. */
export function hasChanges(changes: EventChanges): boolean {
  return changes.new.count + changes.changed.count + changes.gone.count > 0;
}
