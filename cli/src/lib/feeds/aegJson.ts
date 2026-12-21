/**
 * aeg-json: the AEG Presents events document on the public Azure blob
 * (aegwebprod.blob.core.windows.net/json/events/<site id>/events.json), the
 * feed AEG venue sites load. One document, {meta, events[]}.
 *
 * Fields read: eventId (the event's key in the stored event list),
 * eventDateTime (venue-local start: the day, and music_at),
 * doorDateTime (doors_at, only on the same day), title.headlinersText and
 * title.supportingText (the bill), title.tour (the title when the headline
 * names only the act), active, age, ticketing.url, ticketPriceLow and
 * doorPriceLow (only above $0: AEG prints "$0" when no price is set), and
 * venue.title (the room).
 *
 * Bill: the headline before its subtitle, split by the shared rule; every lead
 * there is a headliner. The supporting line is the feed's own comma list, so
 * commas split it; a leading "with special guest(s)" makes its acts guests.
 */
import { cleanText, feedId, httpUrl, positivePrice, splitLocalDateTime, titleBeyondAct } from "./fields";
import { isObject, mapFeedEvents, objectOrEmpty, parseFeedJSON } from "./json";
import { dedupeParts, readSupportLine, splitBill, textBeforeSubtitle, type BillPart } from "./lineup";
import { FeedError, type FeedAct, type FeedAdapter, type FeedEvent, type FeedPage } from "./types";

const KIND = "aeg-json";

export const aegJsonAdapter: FeedAdapter = {
  kind: KIND,
  firstUrl: (recipe) => recipe.url,
  parsePage(body: string): FeedPage {
    const doc = parseFeedJSON(body, KIND);
    if (!isObject(doc) || !Array.isArray(doc.events)) {
      throw new FeedError(`${KIND}: the response has no events array`);
    }
    const total = objectOrEmpty(doc.meta).total;
    if (typeof total === "number" && total > doc.events.length) {
      throw new FeedError(
        `${KIND}: the feed lists ${total} events but carries ${doc.events.length}; a paged AEG feed is not read`,
      );
    }
    return { events: mapFeedEvents(doc.events, KIND, toEvent) };
  },
};

function toEvent(raw: Record<string, unknown>): FeedEvent {
  const title = objectOrEmpty(raw.title);
  const headline = cleanText(title.headlinersText);
  const acts = billActs(headline, cleanText(title.supportingText));
  const start = splitLocalDateTime(raw.eventDateTime);
  const doors = splitLocalDateTime(raw.doorDateTime);

  const event: FeedEvent = { date: start.day, acts };
  const eventTitle = showTitle(headline, cleanText(title.tour), acts[0]?.name);
  if (eventTitle) event.title = eventTitle;
  if (start.clock) event.musicAt = start.clock;
  if (doors.clock && doors.day === start.day) event.doorsAt = doors.clock;
  const price = positivePrice(raw.ticketPriceLow);
  if (price !== undefined) event.price = price;
  const doorPrice = positivePrice(raw.doorPriceLow);
  if (doorPrice !== undefined) event.doorPrice = doorPrice;
  const ticketUrl = httpUrl(objectOrEmpty(raw.ticketing).url);
  if (ticketUrl) event.ticketUrl = ticketUrl;
  const age = cleanText(raw.age);
  if (age) event.ageRequirement = age;
  const room = cleanText(objectOrEmpty(raw.venue).title);
  if (room) event.room = room;
  if (raw.active === false) event.feedExcluded = "inactive";
  const id = feedId(raw.eventId);
  if (id !== undefined) event.feedId = id;
  return event;
}

function billActs(headline: string, supporting: string): FeedAct[] {
  const parts: BillPart[] = splitBill(textBeforeSubtitle(headline));
  if (supporting) {
    const line = readSupportLine(supporting);
    for (const piece of line.body.split(/\s*,\s*/)) {
      for (const part of splitBill(piece)) {
        parts.push({ name: part.name, role: line.specialGuest || part.role === "special_guest" ? "special_guest" : "support" });
      }
    }
  }
  return dedupeParts(parts).map((part) => {
    if (part.role === "lead") return { name: part.name, setType: "headliner" };
    if (part.role === "special_guest") return { name: part.name, setType: "special_guest" };
    return { name: part.name };
  });
}

/** The headline when it says more than the act, else "<act>: <tour>" when a tour is set. */
function showTitle(headline: string, tour: string, firstAct: string | undefined): string | undefined {
  const beyond = titleBeyondAct(headline, firstAct);
  if (beyond !== undefined) return beyond;
  return tour && firstAct ? `${firstAct}: ${tour}` : undefined;
}
