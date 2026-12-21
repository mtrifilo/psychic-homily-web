/**
 * FeedEvents as the show items `ph batch` reads. The event fields carried here
 * are the fields contentHash covers (the venue keys come from the stored
 * venue, not the feed): a field added to one belongs in the other, or
 * "unchanged" stops meaning "the batch would be the same". A test in
 * feeds-fields.test.ts fails when a FeedEvent field reaches only one of them.
 */
import type { FeedEvent } from "./types";

/** The venue fields a batch item needs (from GET /venues/{id}). */
export interface VenueRow {
  id: number;
  name: string;
  city: string;
  state: string;
  timezone?: string | null;
}

/** A show item in the shape `ph batch` reads. */
export type BatchShowItem = { entity_type: "show" } & Record<string, unknown>;

/** Build the show items at the source's own venue, named as stored. */
export function batchShowItems(events: FeedEvent[], venue: VenueRow): BatchShowItem[] {
  return events.map((e) => {
    const item: BatchShowItem = {
      entity_type: "show",
      event_date: e.date,
      city: venue.city,
      state: venue.state,
      venues: [{ name: venue.name, city: venue.city, state: venue.state }],
      artists: e.acts.map((a) => (a.setType ? { name: a.name, set_type: a.setType } : { name: a.name })),
    };
    if (e.title) item.title = e.title;
    if (e.doorsAt) item.doors_at = e.doorsAt;
    if (e.musicAt) item.music_at = e.musicAt;
    if (e.price !== undefined) item.price = e.price;
    if (e.doorPrice !== undefined) item.door_price = e.doorPrice;
    if (e.ticketUrl) item.ticket_url = e.ticketUrl;
    if (e.ageRequirement) item.age_requirement = e.ageRequirement;
    return item;
  });
}
