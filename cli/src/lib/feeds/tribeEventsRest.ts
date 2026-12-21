/**
 * tribe-events-rest: The Events Calendar WordPress plugin's REST list
 * (/wp-json/tribe/events/v1/events), paged by next_rest_url.
 *
 * The recipe's URL is used with its start_date set to the venue-local run
 * date, whatever the recipe wrote there: recorded recipes carry a fixed past
 * date or a "<today>" placeholder, and the API reads start_date as "from".
 *
 * Fields read: start_date (venue-local "YYYY-MM-DD HH:MM:SS": the day, and
 * music_at as the published start unless all_day), title (HTML-decoded; the
 * bill is the text before its subtitle, split by the shared rule, with no
 * slots stated except a printed "special guest") and venue.venue (the room).
 *
 * Not read: cost and website. Recorded recipes for this kind disagree on both
 * (one venue's website field is the artist's site and its cost holds two
 * channel prices), so neither is a ticket link or a price without a
 * per-venue recipe field to say so.
 */
import { cleanHtmlText, sameName, splitLocalDateTime } from "./fields";
import { isObject, objectOrEmpty, parseFeedJSON } from "./json";
import { splitBill, textBeforeSubtitle } from "./lineup";
import { FeedError, type FeedAct, type FeedAdapter, type FeedEvent, type FeedPage, type Recipe } from "./types";

const KIND = "tribe-events-rest";

export const tribeEventsRestAdapter: FeedAdapter = {
  kind: KIND,
  firstUrl(recipe: Recipe, runDate: string): string {
    let url: URL;
    try {
      url = new URL(recipe.url);
    } catch {
      throw new FeedError(`${KIND}: the recipe URL is not a valid URL`);
    }
    url.searchParams.set("start_date", runDate);
    return url.toString();
  },
  parsePage(body: string): FeedPage {
    const doc = parseFeedJSON(body, KIND);
    if (!isObject(doc) || !Array.isArray(doc.events)) {
      throw new FeedError(`${KIND}: the response has no events array`);
    }
    const page: FeedPage = {
      events: doc.events.map((raw, index) => {
        if (!isObject(raw)) throw new FeedError(`${KIND}: event ${index + 1} is not an object`);
        return toEvent(raw);
      }),
    };
    if (typeof doc.next_rest_url === "string" && doc.next_rest_url !== "") page.nextUrl = doc.next_rest_url;
    return page;
  },
};

function toEvent(raw: Record<string, unknown>): FeedEvent {
  const title = cleanHtmlText(raw.title);
  const acts: FeedAct[] = splitBill(textBeforeSubtitle(title)).map((part) =>
    part.role === "special_guest" ? { name: part.name, setType: "special_guest" } : { name: part.name },
  );
  const start = splitLocalDateTime(raw.start_date);

  const event: FeedEvent = { date: start.day, acts };
  if (title && (!acts[0] || !sameName(title, acts[0].name))) event.title = title;
  if (start.clock && raw.all_day !== true) event.musicAt = start.clock;
  const room = cleanHtmlText(objectOrEmpty(raw.venue).venue);
  if (room) event.room = room;
  return event;
}
