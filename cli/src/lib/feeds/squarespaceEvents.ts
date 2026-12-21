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
 * and is read with no acts and no title, so it is counted, not dropped.
 *
 * Not read: fullUrl (FeedEvent has no event-page field, and the page is the
 * venue's own, not a ticket link), body and excerpt (free-text HTML, where
 * some venues put the lineup and ticket links), and categories.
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
  if (!isOnlyADate(title)) {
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

function billActs(title: string): FeedAct[] {
  return splitBill(textBeforeSubtitle(title)).map((part) =>
    part.role === "special_guest" ? { name: part.name, setType: "special_guest" } : { name: part.name },
  );
}

/**
 * The venue-local day and wall clock of an epoch-milliseconds instant. A
 * missing start has no day (null); a start that is not a finite number comes
 * back whole as `day`, so the runner's date check reports it.
 */
function localStart(value: unknown, zone: string): { day: string | null; clock?: string } {
  if (value === null || value === undefined) return { day: null };
  if (typeof value !== "number" || !Number.isFinite(value)) return { day: String(value) };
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
 * A whole title that is a calendar date and nothing else: an optional weekday,
 * then "December 26[th][, 2026]" or "12/26[/2026]". Anything more (an act, a
 * time, a price) is not only a date.
 */
const DATE_ONLY = new RegExp(
  `^(?:${WEEKDAY},?\\s+)?(?:${MONTH}\\s+\\d{1,2}(?:st|nd|rd|th)?(?:,?\\s+\\d{4})?|\\d{1,2}/\\d{1,2}(?:/\\d{2,4})?)$`,
  "i",
);

function isOnlyADate(title: string): boolean {
  return DATE_ONLY.test(title);
}
