/**
 * prekindle-json: Prekindle's organizer feed
 * (www.prekindle.com/api/events/organizer-markup/<organizer id>), whose body
 * is {html: "<JSON text>"}: a schema.org MusicEvent array written as a string.
 *
 * Fields read: startDate (the venue-local day; a clock, if one is ever given,
 * is the published start and so music_at), name (the title when it says more
 * than the first act), performer[].name (the bill, already split by the feed,
 * in its order and with no slots stated), eventStatus (only EventScheduled is
 * kept), offers.lowPrice, offers.url (the ticket link), location.name (the
 * room) and url (the event's own Prekindle page). The feed has no id field;
 * the event number in that page's path (/event/<number>-<slug>) is the
 * event's key in the stored event list, so a change of scheme, host or slug
 * keeps the key. A url without a number keys by the whole url.
 */
import { cleanText, feedId, httpUrl, positivePrice, sameName, splitLocalDateTime, titleBeyondAct } from "./fields";
import { isObject, mapFeedEvents, objectOrEmpty, parseFeedJSON } from "./json";
import { FeedError, type FeedAct, type FeedAdapter, type FeedEvent, type FeedPage } from "./types";

const KIND = "prekindle-json";
const SCHEDULED = "EventScheduled";

export const prekindleJsonAdapter: FeedAdapter = {
  kind: KIND,
  firstUrl: (recipe) => recipe.url,
  parsePage(body: string): FeedPage {
    const doc = parseFeedJSON(body, KIND);
    if (!isObject(doc) || typeof doc.html !== "string") {
      throw new FeedError(`${KIND}: the response has no html string`);
    }
    let events: unknown;
    try {
      events = JSON.parse(doc.html);
    } catch {
      throw new FeedError(`${KIND}: the html field is not a JSON event list`);
    }
    if (!Array.isArray(events)) throw new FeedError(`${KIND}: the html field is not a JSON event list`);
    return { events: mapFeedEvents(events, KIND, toEvent) };
  },
};

function toEvent(raw: Record<string, unknown>): FeedEvent {
  const acts = performers(raw.performer);
  const start = splitLocalDateTime(raw.startDate);
  const name = cleanText(raw.name);
  const offers = objectOrEmpty(raw.offers);

  const event: FeedEvent = { date: start.day, acts };
  const title = titleBeyondAct(name, acts[0]?.name);
  if (title) event.title = title;
  if (start.clock) event.musicAt = start.clock;
  const price = positivePrice(offers.lowPrice);
  if (price !== undefined) event.price = price;
  const ticketUrl = httpUrl(offers.url);
  if (ticketUrl) event.ticketUrl = ticketUrl;
  const room = cleanText(objectOrEmpty(raw.location).name);
  if (room) event.room = room;
  const status = statusName(raw.eventStatus);
  if (status !== SCHEDULED) event.feedExcluded = status ? `status ${status}` : "no event status";
  const id = eventNumber(httpUrl(raw.url));
  if (id !== undefined) event.feedId = id;
  return event;
}

function performers(value: unknown): FeedAct[] {
  if (!Array.isArray(value)) return [];
  const acts: FeedAct[] = [];
  for (const performer of value) {
    const name = cleanText(objectOrEmpty(performer).name);
    if (name && !acts.some((a) => sameName(a.name, name))) acts.push({ name });
  }
  return acts;
}

/** "https://www.prekindle.com/event/15185-kat-edmonson-houston" -> "15185"; the url itself when its path has no number. */
function eventNumber(url: string | undefined): string | undefined {
  if (url === undefined) return undefined;
  const match = /\/event\/(\d+)(?:-|\/|$)/.exec(new URL(url).pathname);
  return match ? match[1] : feedId(url);
}

/** "http://schema.org/EventScheduled" -> "EventScheduled". */
function statusName(value: unknown): string {
  const text = cleanText(value);
  return text.slice(text.lastIndexOf("/") + 1);
}
