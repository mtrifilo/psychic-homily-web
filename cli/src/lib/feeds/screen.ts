/**
 * The platform-blind checks and filters a scripted run applies to a feed's
 * events before it stamps or records anything. They catch a broken feed, not
 * a bad event. Pure: the checks that need our API (the venue resolves, the
 * stored count) take their measured values as arguments.
 */
import { printable } from "../radio";
import { readEventDate } from "../showTimes";
import { storedEventsMovedTo, type StoredEvent } from "./eventList";
import type { FeedEvent } from "./types";

/**
 * PROVISIONAL, to be set from the shadow runs: the feed's upcoming events must
 * number at least this share of the venue's stored upcoming shows. The stored
 * count stands in for "the last run's count", which nothing records.
 */
export const MIN_FEED_TO_STORED_RATIO = 0.5;

export interface CheckResult {
  name: string;
  passed: boolean;
  /** What was measured, always printed. */
  measured: string;
  /** The bar it was held to, when there is one. */
  limit?: string;
  provisional?: boolean;
}

export interface DroppedCounts {
  feed_excluded: number;
  other_room: number;
  undated: number;
  past: number;
  /** On or past the last day the API accepts a show without its override. */
  far_future: number;
}

export interface Screened {
  /** The events the content hash covers, in feed order. */
  upcoming: FeedEvent[];
  /**
   * The events dropped as other_room that would otherwise be upcoming, in
   * feed order: where a listed room's events go when the feed renames it.
   */
  otherRoomUpcoming: FeedEvent[];
  dropped: DroppedCounts;
  /** The room and dates checks, in that order. */
  checks: CheckResult[];
}

/** The days a run covers: from `today` up to, not including, `boundDay`. Both venue-local YYYY-MM-DD. */
export interface DateWindow {
  today: string;
  /**
   * The venue-local day of the API's event-date bound. Events from this day on
   * are dropped, so the content hash only covers shows the API accepts
   * without its override: an event past the bound today is hashed in once it
   * falls inside.
   */
  boundDay: string;
}

/** Room names compared with case and spacing ignored. */
export function roomKey(room: string | undefined): string {
  return (room ?? "").trim().replace(/\s+/g, " ").toLowerCase();
}

/**
 * Keep the recipe's rooms: every listed room is this venue, and every other
 * room is dropped; this check passes, and roomMoveCheck fails it once the
 * stored event list shows a dropped room holds this venue's events. With no
 * room_name, a feed that files events under more than one room fails: the
 * script cannot tell which room is this venue.
 */
function filterRoom(
  events: FeedEvent[],
  roomNames: string[] | undefined,
): { kept: FeedEvent[]; otherRoom: FeedEvent[]; check: CheckResult } {
  if (roomNames !== undefined) {
    const keys = new Set(roomNames.map(roomKey));
    const kept = events.filter((e) => keys.has(roomKey(e.room)));
    const otherRoom = events.filter((e) => !keys.has(roomKey(e.room)));
    if (roomNames.length === 1) {
      return {
        kept,
        otherRoom,
        check: { name: "room", passed: true, measured: `${kept.length} of ${events.length} events are in room "${roomNames[0]}"` },
      };
    }
    // With two or more rooms listed, each listed room's count (events of any date) and every
    // dropped room with its count, most events first, are printed, as is the
    // count of dropped events naming no room. A listed room the feed renamed,
    // or stopped naming, then shows as a low count next to where its events went.
    const inRoom = (name: string) => kept.filter((e) => roomKey(e.room) === roomKey(name)).length;
    const droppedNote = describeDropped(otherRoom);
    return {
      kept,
      otherRoom,
      check: {
        name: "room",
        passed: true,
        measured: `${kept.length} of ${events.length} events are in rooms ${roomNames.map((r) => `"${r}" (${inRoom(r)})`).join(", ")}${droppedNote}`,
      },
    };
  }
  const rooms = distinctRooms(events);
  let measured: string;
  if (rooms.length === 0) measured = "no room named in the feed";
  else if (rooms.length === 1) measured = "one room in the feed";
  else measured = `the feed names ${rooms.length} rooms (${rooms.slice(0, 5).join(", ")}); set fetch_config.room_name to this venue's room or list of rooms`;
  return { kept: events, otherRoom: [], check: { name: "room", passed: rooms.length <= 1, measured } };
}

/** "; dropped rooms: side stage (4), patio (1); 2 dropped events name no room", or "" when nothing was dropped. */
function describeDropped(dropped: FeedEvent[]): string {
  const counts = new Map<string, number>();
  let unnamed = 0;
  for (const e of dropped) {
    if (!e.room) unnamed++;
    else counts.set(roomKey(e.room), (counts.get(roomKey(e.room)) ?? 0) + 1);
  }
  const rooms = [...counts.entries()].sort((a, b) => b[1] - a[1]).map(([room, n]) => `${room} (${n})`);
  const parts = [];
  if (rooms.length > 0) parts.push(`dropped rooms: ${rooms.join(", ")}`);
  if (unnamed > 0) parts.push(`${unnamed} dropped event${unnamed === 1 ? " names" : "s name"} no room`);
  return parts.map((p) => `; ${p}`).join("");
}

/** The rooms the events name, as roomKeys, in feed order; events naming no room are left out. */
function distinctRooms(events: FeedEvent[]): string[] {
  return [...new Set(events.map((e) => e.room).filter((r): r is string => !!r).map(roomKey))];
}

/**
 * Drop what the feed marks off, other rooms, undated, past and far-future
 * events, and check the rest. Past events are dropped, not failed: feeds
 * commonly keep tonight's and recent events listed, and those are not a broken
 * feed. Today (venue-local) counts as upcoming. A date that does not read as a
 * day fails. Whether a feed left with no upcoming event is broken depends on
 * what is stored, so that check is upcomingCheck.
 */
export function screenEvents(events: FeedEvent[], roomNames: string[] | undefined, zone: string, window: DateWindow): Screened {
  const listed = events.filter((e) => !e.feedExcluded);
  const room = filterRoom(listed, roomNames);

  const upcoming: FeedEvent[] = [];
  const unreadable: FeedEvent[] = [];
  let undated = 0;
  let past = 0;
  let farFuture = 0;
  for (const e of room.kept) {
    const when = dateClass(e, zone, window);
    if (when === "undated") undated++;
    else if (when === "unreadable") unreadable.push(e);
    else if (when === "past") past++;
    else if (when === "far future") farFuture++;
    else upcoming.push(e);
  }
  const dated = room.kept.length - undated;

  return {
    upcoming,
    otherRoomUpcoming: room.otherRoom.filter((e) => dateClass(e, zone, window) === "upcoming"),
    dropped: {
      feed_excluded: events.length - listed.length,
      other_room: listed.length - room.kept.length,
      undated,
      past,
      far_future: farFuture,
    },
    checks: [
      room.check,
      {
        name: "dates",
        passed: unreadable.length === 0,
        measured:
          unreadable.length === 0
            ? `every date of ${dated} reads as a day`
            : `${unreadable.length} of ${dated} dates do not read as a day (first: "${printable(String(unreadable[0].date)).slice(0, 40)}")`,
      },
    ],
  };
}

/** Where an event's date falls against the run's window. */
function dateClass(e: FeedEvent, zone: string, window: DateWindow): "undated" | "unreadable" | "past" | "far future" | "upcoming" {
  if (e.date === null) return "undated";
  if (readEventDate(e.date, zone)?.kind !== "day") return "unreadable";
  if (e.date < window.today) return "past";
  if (e.date >= window.boundDay) return "far future";
  return "upcoming";
}

/**
 * The room check, failed when listing a dropped room would bring back stored
 * events the kept rooms no longer hold (storedEventsMovedTo): the room is a
 * listed room the feed renamed, or one it stopped naming, and those events
 * have not gone.
 * Each dropped room (events naming no room count as one) is tried on its own.
 * A dropped room holding no stored event, such as another venue's room on a
 * shared feed, never fails the check, nor does a listed room with no events.
 */
export function roomMoveCheck(
  room: CheckResult,
  upcoming: FeedEvent[],
  otherRoomUpcoming: FeedEvent[],
  stored: StoredEvent[],
  today: string,
): CheckResult {
  if (stored.length === 0 || otherRoomUpcoming.length === 0) return room;
  const byRoom = new Map<string, FeedEvent[]>();
  for (const e of otherRoomUpcoming) byRoom.set(roomKey(e.room), [...(byRoom.get(roomKey(e.room)) ?? []), e]);
  const moved: MovedTo[] = [];
  for (const events of byRoom.values()) {
    const count = storedEventsMovedTo(upcoming, events, stored, today).length;
    if (count > 0) moved.push({ room: events[0].room, count });
  }
  if (moved.length === 0) return room;
  // Each room is asked on its own, so per-room counts can overlap; the total asks once for every named room.
  const namedTotal = storedEventsMovedTo(upcoming, otherRoomUpcoming.filter((e) => e.room), stored, today).length;
  return { ...room, passed: false, measured: `${describeMoved(moved, namedTotal)}; ${room.measured}` };
}

/** A dropped room (undefined: events naming no room) and how many stored events it holds. */
interface MovedTo {
  room: string | undefined;
  count: number;
}

/**
 * '3 stored events now file under "Mohawk Inside", which room_name does not
 * list', or with several rooms '4 stored events now file under rooms
 * room_name does not list: "Mohawk Inside" (3), "Patio" (1)', then '2 stored
 * events now name no room' when some do. namedTotal is the number of stored
 * events the named rooms hold together.
 */
function describeMoved(moved: MovedTo[], namedTotal: number): string {
  const events = (n: number) => `${n} stored event${n === 1 ? " now files" : "s now file"}`;
  const named = moved.filter((m) => m.room).sort((a, b) => b.count - a.count);
  const unnamed = moved.find((m) => !m.room);
  const parts: string[] = [];
  if (named.length === 1) parts.push(`${events(named[0].count)} under "${named[0].room}", which room_name does not list`);
  else if (named.length > 1) {
    parts.push(`${events(namedTotal)} under rooms room_name does not list: ${named.map((m) => `"${m.room}" (${m.count})`).join(", ")}`);
  }
  if (unnamed) parts.push(`${unnamed.count} stored event${unnamed.count === 1 ? " now names" : "s now name"} no room`);
  return parts.join("; ");
}

/**
 * A feed with no upcoming event passes only while the venue has no upcoming
 * show stored. With shows stored, an empty feed, a renamed date field (every
 * event undated), a renamed room or a feed of only past events all look like
 * this, and stamping it would hide the breakage.
 */
export function upcomingCheck(upcoming: number, seen: number, stored: number): CheckResult {
  const share = `${upcoming} of ${seen} feed events are upcoming at this venue`;
  let measured = share;
  if (upcoming === 0) measured = stored === 0 ? `${share}, and none are stored` : `${share}, but ${stored} upcoming shows are stored`;
  return { name: "upcoming", passed: upcoming > 0 || stored === 0, measured, limit: "at least 1 while upcoming shows are stored" };
}

/** The count check, against the venue's stored upcoming shows as the proxy. */
export function countCheck(upcoming: number, stored: number): CheckResult {
  const needed = stored * MIN_FEED_TO_STORED_RATIO;
  return {
    name: "count",
    passed: upcoming >= needed,
    measured: `${upcoming} upcoming in the feed; ${stored} upcoming stored (proxy for the last run)`,
    limit: `at least ${MIN_FEED_TO_STORED_RATIO} x stored = ${needed}`,
    provisional: true,
  };
}
