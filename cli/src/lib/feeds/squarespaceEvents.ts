/**
 * squarespace-events: a Squarespace events collection read as JSON
 * (<collection page>?format=json). The recipe's URL is used with format=json
 * set, so a recipe naming the collection page itself still reads the JSON.
 *
 * Only upcoming[] is read, as one page holding every upcoming event: its
 * pagination (pageSize, nextPageUrl) walks past[] only. The response carries
 * no upcoming-only count to check that against (collection.itemCount counts
 * past events too), so a collection that ever capped upcoming[] would show
 * its later events as gone rather than fail.
 *
 * Fields read: id (the event's key in the stored event list), startDate
 * (epoch milliseconds: the venue-local day and its wall clock in the run's
 * zone, the clock being the published start and so music_at), title
 * (HTML-decoded; the bill is the text before its subtitle, split by the
 * shared rule) and location.addressTitle (the room).
 *
 * A title that is a date and nothing else ("Saturday, December 26, 2026",
 * as one venue titles every night), or a date before a subtitle, names no
 * act: the event keeps its day from startDate and is read with no acts, so it
 * is counted, not dropped. Its title is the text a bill edit would change
 * (see datedTitle), so such an edit changes the event's hash.
 *
 * Not read: fullUrl (FeedEvent has no event-page field, and the page is the
 * venue's own, not a ticket link), body (free-text HTML with ticket links),
 * the excerpt of an event with a real title, and categories.
 */
import { dayInZone } from "../showTimes";
import { cleanHtmlText, feedId, twelveHourClock, titleBeyondAct } from "./fields";
import { isObject, mapFeedEvents, objectOrEmpty, parseFeedJSON } from "./json";
import { splitBill, textBeforeSubtitle } from "./lineup";
import { FeedError, type ContextFeedAdapter, type FeedAct, type FeedEvent, type FeedPage, type FeedPageContext, type Recipe } from "./types";

const KIND = "squarespace-events";

export const squarespaceEventsAdapter: ContextFeedAdapter = {
  kind: KIND,
  firstUrl(recipe: Recipe): string {
    let url: URL;
    try {
      url = new URL(recipe.url);
    } catch {
      throw new FeedError(`${KIND}: the recipe URL is not a valid URL`);
    }
    url.searchParams.set("format", "json");
    return url.toString();
  },
  parsePage(body: string, context: FeedPageContext): FeedPage {
    const doc = parseFeedJSON(body, KIND);
    if (!isObject(doc) || !Array.isArray(doc.upcoming)) {
      throw new FeedError(`${KIND}: the response has no upcoming array (not an events collection)`);
    }
    return { events: mapFeedEvents(doc.upcoming, KIND, (raw) => toEvent(raw, context.zone)) };
  },
};

function toEvent(raw: Record<string, unknown>, zone: string): FeedEvent {
  const start = localStart(raw.startDate, zone);
  const title = cleanHtmlText(raw.title);
  const event: FeedEvent = { date: start.day, acts: [] };
  if (start.clock) event.musicAt = start.clock;
  const dated = datedTitle(title, plainText(raw.excerpt));
  if (dated !== null) {
    if (dated) event.title = dated;
  } else {
    event.acts = billActs(title);
    const eventTitle = titleBeyondAct(title, event.acts[0]?.name);
    if (eventTitle) event.title = eventTitle;
  }
  const room = cleanHtmlText(objectOrEmpty(raw.location).addressTitle);
  if (room) event.room = room;
  const id = feedId(raw.id);
  if (id !== undefined) event.feedId = id;
  return event;
}

/**
 * The most characters kept in a dated event's title. The event hash sees the
 * whole kept title, so a bill edit within these characters reads as changed
 * and a later one does not. The stored list's label shows fewer
 * (MAX_EVENT_TITLE_LENGTH in eventList.ts), so an edit past the label but
 * within this cap reads as changed under a label that looks the same.
 */
const MAX_EXCERPT_TITLE_LENGTH = 200;

/**
 * The title of an event whose title names a date where a bill would be, or
 * null when it does not (its title is then read as a bill). Such an event has
 * no acts, so its title is the text a bill edit would change, for change
 * detection and the report's sample line:
 *  - the title is a date and nothing else: the excerpt, where such a venue
 *    writes the bill ("" when there is none);
 *  - a date before a subtitle ("Fri 12/26 - The Larks w/ The Owls"): the
 *    whole title, then " / " and the excerpt when there is one.
 * Either is capped at MAX_EXCERPT_TITLE_LENGTH.
 */
function datedTitle(title: string, excerpt: string): string | null {
  if (DATE_ONLY.test(title)) return capped(excerpt);
  const leadsWithDate =
    DATE_ONLY.test(textBeforeSubtitle(title)) || DATE_ONLY.test(textBeforeSubtitle(title.replace(LEADING_WEEKDAY, "")));
  if (leadsWithDate) return capped(excerpt ? `${title} / ${excerpt}` : title);
  return null;
}

/** HTML as plain text: tags dropped, entities decoded, whitespace collapsed. */
function plainText(value: unknown): string {
  return typeof value === "string" ? cleanHtmlText(value.replace(/<[^>]*>/g, " ")) : "";
}

function capped(text: string): string {
  const chars = [...text];
  return chars.length <= MAX_EXCERPT_TITLE_LENGTH ? text : chars.slice(0, MAX_EXCERPT_TITLE_LENGTH).join("").trimEnd();
}

function billActs(title: string): FeedAct[] {
  return splitBill(textBeforeSubtitle(title)).map((part) =>
    part.role === "special_guest" ? { name: part.name, setType: "special_guest" } : { name: part.name },
  );
}

/**
 * The venue-local day and wall clock of an epoch-milliseconds instant. The day
 * is the runner's own dayInZone, so it compares with the run's window on the
 * same rule. A missing start has no day (null); a start that is not a number
 * within the Date range comes back whole as `day`, so the runner's date check
 * reports it as the source's fault.
 */
function localStart(value: unknown, zone: string): { day: string | null; clock?: string } {
  if (value === null || value === undefined) return { day: null };
  if (typeof value !== "number" || Number.isNaN(new Date(value).getTime())) return { day: String(value) };
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone: zone,
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).formatToParts(new Date(value));
  const p = (type: string) => parts.find((x) => x.type === type)?.value ?? "";
  // Some engines print midnight as hour "24" even under h23.
  const hour = Number(p("hour")) % 24;
  return { day: dayInZone(value, zone), clock: twelveHourClock(hour, Number(p("minute"))) };
}

const WEEKDAY =
  "(?:mon(?:day)?|tue(?:s(?:day)?)?|weds?(?:nesday)?|thu(?:r(?:s(?:day)?)?)?|fri(?:day)?|sat(?:urday)?|sun(?:day)?)\\.?";
const MONTH =
  "(?:jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sep(?:t(?:ember)?)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)\\.?";
const DAY_NUMBER = "(?:0?[1-9]|[12]\\d|3[01])";
const MONTH_NUMBER = "(?:0?[1-9]|1[0-2])";
const DAY = `${DAY_NUMBER}(?:st|nd|rd|th)?`;
const YEAR = "(?:,?\\s*\\d{4})";
/** What may follow a leading weekday: a comma, period or colon, a dash, or a space. */
const WEEKDAY_SEPARATOR = "(?:\\s*[,.:]\\s*|\\s*[-\\u2013\\u2014]\\s*|\\s+)";
/**
 * A leading weekday and its separator. A spaced dash after it is also a
 * subtitle start to textBeforeSubtitle, so a date before a subtitle is looked
 * for with the weekday taken off as well ("Saturday - December 26 - SOLD OUT").
 */
const LEADING_WEEKDAY = new RegExp(`^${WEEKDAY}${WEEKDAY_SEPARATOR}`, "i");
/**
 * A text that is a calendar date and nothing else: an optional weekday (then
 * WEEKDAY_SEPARATOR), then one of "December 26[, 2026]",
 * "26 December[ 2026]", "12/26[/2026]" (also with "-" or "."), or
 * "2026-12-26", with an optional closing period. Month numbers run 1 to 12
 * and day numbers 1 to 31, so "50/50" or "24/7" is not a date. A date spelling
 * this does not match is read as a bill: the date becomes an act and the
 * excerpt is not read, so a later bill edit in the excerpt does not change
 * the event's hash.
 */
const DATE_ONLY = new RegExp(
  `^(?:${WEEKDAY}${WEEKDAY_SEPARATOR})?` +
    `(?:${MONTH}\\s*${DAY}${YEAR}?|${DAY}\\s+${MONTH}${YEAR}?|${MONTH_NUMBER}[/.-]${DAY_NUMBER}(?:[/.-]\\d{2,4})?|\\d{4}-${MONTH_NUMBER}-${DAY_NUMBER})\\.?$`,
  "i",
);
