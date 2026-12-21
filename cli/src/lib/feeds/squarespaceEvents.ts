/**
 * squarespace-events: a Squarespace events collection read as JSON
 * (<collection page>?format=json). The recipe's URL is used with format=json
 * set, so a recipe naming the collection page itself still reads the JSON.
 *
 * Only upcoming[] is read. It holds every upcoming event in one response
 * (128 on one live collection whose page size is 30); past[] and
 * pagination.nextPageUrl walk past events only, so neither is read and the
 * feed is one page.
 *
 * Fields read: id (the event's key in the stored event list), startDate
 * (epoch milliseconds: the venue-local day and its wall clock in the run's
 * zone, the clock being the published start and so music_at), title
 * (HTML-decoded; the bill is the text before its subtitle, split by the
 * shared rule) and location.addressTitle (the room).
 *
 * A title that is only a date ("Saturday, December 26, 2026", as one venue
 * titles every night) names no act: the event keeps its day from startDate
 * and is read with no acts, so it is counted, not dropped. Its title is the
 * excerpt as plain text (where such a venue writes the bill), so an edit to
 * the bill changes the event's hash; acts are never read from it.
 *
 * Not read: fullUrl (FeedEvent has no event-page field, and the page is the
 * venue's own, not a ticket link), body (free-text HTML with ticket links),
 * the excerpt of an event with a real title, and categories.
 */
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
  if (isOnlyADate(title)) {
    const excerpt = excerptTitle(raw.excerpt);
    if (excerpt) event.title = excerpt;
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
 * The most characters of an excerpt kept as a title. The title is hashed in
 * full and cut only for the stored list's label (MAX_EVENT_TITLE_LENGTH), so
 * a cap above that label keeps more of a bill edit visible to the hash.
 */
const MAX_EXCERPT_TITLE_LENGTH = 200;

/** An excerpt's HTML as plain text, capped; undefined when it has no text. */
function excerptTitle(value: unknown): string | undefined {
  if (typeof value !== "string") return undefined;
  const text = cleanHtmlText(value.replace(/<[^>]*>/g, " "));
  if (text === "") return undefined;
  const chars = [...text];
  return chars.length <= MAX_EXCERPT_TITLE_LENGTH ? text : chars.slice(0, MAX_EXCERPT_TITLE_LENGTH).join("").trimEnd();
}

function billActs(title: string): FeedAct[] {
  return splitBill(textBeforeSubtitle(title)).map((part) =>
    part.role === "special_guest" ? { name: part.name, setType: "special_guest" } : { name: part.name },
  );
}

/**
 * The venue-local day and wall clock of an epoch-milliseconds instant. A
 * missing start has no day (null); a start that is not a number within the
 * Date range comes back whole as `day`, so the runner's date check reports
 * it as the source's fault.
 */
function localStart(value: unknown, zone: string): { day: string | null; clock?: string } {
  if (value === null || value === undefined) return { day: null };
  if (typeof value !== "number" || Number.isNaN(new Date(value).getTime())) return { day: String(value) };
  const parts = new Intl.DateTimeFormat("en-CA", {
    timeZone: zone,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).formatToParts(new Date(value));
  const p = (type: string) => parts.find((x) => x.type === type)?.value ?? "";
  return { day: `${p("year")}-${p("month")}-${p("day")}`, clock: twelveHourClock(Number(p("hour")), Number(p("minute"))) };
}

const WEEKDAY =
  "(?:mon(?:day)?|tue(?:s(?:day)?)?|wed(?:nesday)?|thu(?:r(?:s(?:day)?)?)?|fri(?:day)?|sat(?:urday)?|sun(?:day)?)\\.?";
const MONTH =
  "(?:jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sep(?:t(?:ember)?)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)\\.?";
/**
 * A whole title that is a calendar date and nothing else: an optional weekday
 * (followed by a comma, a spaced dash or a space), then "December 26[th][, 2026]"
 * or "12/26[/2026]". Anything more (an act, a time, a price) is not only a
 * date, so a spelling this does not list is read as a bill, where the agent
 * reading the change sees it.
 */
const DATE_ONLY = new RegExp(
  `^(?:${WEEKDAY}(?:,|\\s+[-\\u2013])?\\s+)?(?:${MONTH}\\s+\\d{1,2}(?:st|nd|rd|th)?(?:,?\\s+\\d{4})?|\\d{1,2}/\\d{1,2}(?:/\\d{2,4})?)$`,
  "i",
);

function isOnlyADate(title: string): boolean {
  return DATE_ONLY.test(title);
}
