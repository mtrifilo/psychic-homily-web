/**
 * Timezone utilities for converting local venue times to UTC.
 *
 * The state to timezone mapping mirrors the frontend's getTimezoneForState()
 * in frontend/lib/utils/timeUtils.ts. Keep them in sync.
 *
 * `localTimeToUTC` and the frontend's `resolveLocalClockToUTC` both probe the
 * zone offset twice, and both return the instant Go's `time.Date` returns for a
 * wall clock inside a DST transition. They are two implementations of one rule,
 * and all three implementations are held to it by one file:
 * `backend/internal/utils/testdata/dst_clock_corpus.json`, whose every row the
 * Go suite, the frontend suite, and `cli/test/timezone.test.ts` each assert.
 */

import { isUnitedStates } from "./regions";

/** Map of US state abbreviations to IANA timezones. */
const STATE_TIMEZONES: Record<string, string> = {
  AZ: "America/Phoenix",
  CA: "America/Los_Angeles",
  NV: "America/Los_Angeles",
  CO: "America/Denver",
  NM: "America/Denver",
  TX: "America/Chicago",
  NY: "America/New_York",
  // Eastern
  CT: "America/New_York",
  DC: "America/New_York",
  DE: "America/New_York",
  FL: "America/New_York",
  GA: "America/New_York",
  MA: "America/New_York",
  MD: "America/New_York",
  ME: "America/New_York",
  MI: "America/New_York",
  NC: "America/New_York",
  NH: "America/New_York",
  NJ: "America/New_York",
  OH: "America/New_York",
  PA: "America/New_York",
  RI: "America/New_York",
  SC: "America/New_York",
  VA: "America/New_York",
  VT: "America/New_York",
  WV: "America/New_York",
  // Central
  AL: "America/Chicago",
  AR: "America/Chicago",
  IA: "America/Chicago",
  IL: "America/Chicago",
  IN: "America/Indiana/Indianapolis",
  KS: "America/Chicago",
  KY: "America/New_York",
  LA: "America/Chicago",
  MN: "America/Chicago",
  MO: "America/Chicago",
  MS: "America/Chicago",
  ND: "America/Chicago",
  NE: "America/Chicago",
  OK: "America/Chicago",
  SD: "America/Chicago",
  TN: "America/Chicago",
  WI: "America/Chicago",
  // Mountain
  ID: "America/Boise",
  MT: "America/Denver",
  UT: "America/Denver",
  WY: "America/Denver",
  // Pacific
  OR: "America/Los_Angeles",
  WA: "America/Los_Angeles",
  // Non-contiguous
  AK: "America/Anchorage",
  HI: "Pacific/Honolulu",
};

/**
 * Get IANA timezone for a US state abbreviation.
 * Defaults to America/Phoenix (Arizona, no DST) — same as frontend.
 */
export function getTimezoneForState(state: string): string {
  return STATE_TIMEZONES[state.trim().toUpperCase()] || "America/Phoenix";
}

/** Whether the state map covers this state, as opposed to handing back its America/Phoenix default. */
export function hasTimezoneForState(state?: string): boolean {
  return !!state && state.trim().toUpperCase() in STATE_TIMEZONES;
}

/**
 * The zone that is KNOWN for a venue, undefined when none is.
 *
 * The venue's stored zone is the authority: it is the value every read surface
 * renders the show in. Without one, a US state code names a zone, but only for
 * a venue whose country is the US or is not stated: "WA" is Western Australia
 * too. An unloadable zone string counts as none, because Intl.DateTimeFormat
 * throws a RangeError on it.
 */
export function knownTimezone(venue: { state?: string; country?: string; timezone?: string | null }): string | undefined {
  if (venue.timezone && isValidTimeZone(venue.timezone)) return venue.timezone;
  if (venue.country?.trim() && !isUnitedStates(venue.country)) return undefined;
  return hasTimezoneForState(venue.state) ? getTimezoneForState(venue.state!) : undefined;
}

/**
 * Whether a zone is known for a show, rather than the America/Phoenix default.
 *
 * Mirrors isShowTimezoneResolved in frontend/lib/utils/formatters.ts. The read
 * surfaces that print a clock (the status stripe's DOORS / MUSIC / start-time
 * segments, MusicEvent.startDate) all refuse when this is false, so a write path
 * that stores a time on the default stores an instant nothing renders.
 */
export function isShowTimezoneResolved(
  state?: string,
  timezone?: string,
): boolean {
  return knownTimezone({ state, timezone }) !== undefined;
}

/**
 * The zone to READ a stored show's day and clock in: the known one, else
 * America/Phoenix, the default the site has too. (The site does not look at the
 * country, so beside a foreign one it still reads a US state code.)
 *
 * Mirrors the LOGIC of resolveShowTimezone in
 * frontend/lib/utils/formatters.ts. Never write a local date or clock in its
 * answer: the default is not a zone anybody stated, and 20:00 Phoenix is
 * already the next morning in Europe. A writer asks knownTimezone, or
 * venueZones, which can also look a zone up.
 */
export function resolveVenueTimezone(
  state?: string,
  timezone?: string,
): string {
  return knownTimezone({ state, timezone }) ?? getTimezoneForState("");
}

/** Whether a zone is one of the US states'. */
export function isUSZone(zone: string): boolean {
  return /^(America\/(New_York|Detroit|Chicago|Menominee|Denver|Boise|Phoenix|Los_Angeles|Anchorage|Juneau|Sitka|Metlakatla|Yakutat|Nome|Adak|(Indiana|Kentucky|North_Dakota)\/\w+)|Pacific\/Honolulu)$/.test(zone);
}

/** Whether an IANA zone name exists in this runtime's tz database. */
function isValidTimeZone(name: string): boolean {
  try {
    new Intl.DateTimeFormat("en-US", { timeZone: name });
    return true;
  } catch {
    return false;
  }
}

/**
 * Convert a local date+time in a given timezone to a UTC ISO 8601 string.
 *
 * Offset probing, because JS has no "this wall clock, in this zone" constructor.
 * The probe runs TWICE: the first offset is read at the wall clock interpreted
 * as UTC, which is up to a day away from the answer and lands on the wrong side
 * of any DST transition in between. Re-reading the offset at the candidate
 * instant and re-deriving from it is what makes a clock inside a transition
 * window come out right, and a listing that states 12:30 AM and 1:30 AM on a
 * spring-forward night is exactly such a clock.
 *
 * A wall clock that does not exist (the hour a spring-forward skips) has no
 * correct answer, and one that happens twice (fall-back) has two. For both,
 * this returns the instant Go's `time.Date` returns for the same wall clock and
 * zone. That agreement is the whole specification: which side of the transition
 * it lands on varies by zone and is not a rule worth restating here. The rows
 * that pin it are in `dst_clock_corpus.json`, which `test/timezone.test.ts`
 * asserts every row of. A caller that must not store a clock the source could
 * not have meant should ask `localClockExists` first.
 *
 * @param dateStr  Date in YYYY-MM-DD format
 * @param timeStr  Time in HH:MM or HH:MM:SS format
 * @param timezone IANA timezone (e.g., "America/Phoenix")
 * @returns ISO 8601 UTC string like "2026-04-15T03:00:00Z"
 */
export function localTimeToUTC(
  dateStr: string,
  timeStr: string,
  timezone: string,
): string {
  const [year, month, day] = dateStr.split("-").map(Number);
  const timeParts = timeStr.split(":").map(Number);
  const hours = timeParts[0];
  const minutes = timeParts[1] || 0;

  // The requested wall clock, read as if it were UTC.
  const wanted = Date.UTC(year, month - 1, day, hours, minutes, 0, 0);

  const formatter = new Intl.DateTimeFormat("en-US", {
    timeZone: timezone,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });

  /** The wall clock this instant reads as in the zone, as a UTC-shaped number. */
  const wallClockAt = (instant: number): number => {
    const parts = formatter.formatToParts(new Date(instant));
    const p = (type: string) =>
      Number(parts.find((x) => x.type === type)?.value ?? 0);
    let hour = p("hour");
    if (hour === 24) hour = 0; // Intl may return 24 for midnight
    return Date.UTC(p("year"), p("month") - 1, p("day"), hour, p("minute"), 0, 0);
  };

  // The offset read at an instant, and the candidate that offset implies.
  const offsetAt = (instant: number): number => wallClockAt(instant) - instant;
  const first = wanted - offsetAt(wanted);
  const second = wanted - offsetAt(first);

  // `second` is the answer whenever it reads back as the clock that was asked
  // for; `first` covers the case where the re-probe overshot back across the
  // same transition. When neither reads back, the clock does not exist and
  // `second` is the post-transition instant.
  const chosen =
    wallClockAt(second) === wanted
      ? second
      : wallClockAt(first) === wanted
        ? first
        : second;

  // Return as RFC3339 without milliseconds (Go's time.Time expects this)
  return new Date(chosen).toISOString().replace(/\.\d{3}Z$/, "Z");
}

/**
 * Whether this wall clock exists on this day in this zone.
 *
 * False only inside the hour a spring-forward skips, where `localTimeToUTC` must
 * still return something and returns the instant Go does. A writer that refuses
 * to store a time the source did not state asks this first: 2:30 AM on a
 * spring-forward night is not a time that happened, and storing it as 1:30 AM
 * publishes a clock nobody printed.
 */
export function localClockExists(
  dateStr: string,
  timeStr: string,
  timezone: string,
): boolean {
  const instant = Date.parse(localTimeToUTC(dateStr, timeStr, timezone));
  const parts = new Intl.DateTimeFormat("en-GB", {
    timeZone: timezone,
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  }).formatToParts(new Date(instant));
  const p = (type: string) => parts.find((x) => x.type === type)?.value ?? "";
  const hour = p("hour") === "24" ? "00" : p("hour");
  const [wantedHour, wantedMinute] = timeStr.split(":");
  return hour === wantedHour && p("minute") === wantedMinute;
}
