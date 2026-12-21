/**
 * The content hash a refresh stamp stores as last_content_hash.
 *
 * Canonical form, version 1: each event becomes the array
 *   [date, title, [[act name, set type], ...], doors_at, music_at, price,
 *    door_price, ticket_url, age_requirement]
 * with null for any absent value and acts in bill order. The rows are sorted
 * by their own JSON text, so the order the feed lists events in does not
 * matter, and the hash is the lowercase hex SHA-256 of
 *   "ph-feed-events/v1\n" + JSON.stringify(rows).
 *
 * The version line is part of the hashed text: changing the canonical form
 * means changing the version, and every stored hash then reads as changed
 * once rather than matching a different form by accident. eventList.ts hashes
 * each event's canonicalRow under its own EVENT_HASH_VERSION; a change to the
 * row changes both versions together. The hex digest is
 * 64 characters, the width of the last_content_hash column.
 *
 * Only the upcoming events are hashed (after the room, feed status,
 * past-date and date-bound filters). The hash is the fingerprint
 * --mark-refreshed matches: it names exactly the upcoming events a refresh
 * read, so it moves whenever an event passes or enters the date bound. Which
 * events are new, changed or gone is the stored event list's job
 * (eventList.ts), not this hash's. Every FeedEvent field but the room, the
 * feed's own marks, which the filters read, and the feed's event id is hashed.
 */
import { createHash } from "node:crypto";
import type { FeedEvent } from "./types";

export const CONTENT_HASH_VERSION = "ph-feed-events/v1";

/** One event in the canonical form above, as JSON text. */
export function canonicalRow(e: FeedEvent): string {
  return JSON.stringify([
    e.date,
    e.title ?? null,
    e.acts.map((a) => [a.name, a.setType ?? null]),
    e.doorsAt ?? null,
    e.musicAt ?? null,
    e.price ?? null,
    e.doorPrice ?? null,
    e.ticketUrl ?? null,
    e.ageRequirement ?? null,
  ]);
}

export function canonicalRows(events: FeedEvent[]): string[] {
  return events.map(canonicalRow).sort();
}

export function contentHash(events: FeedEvent[]): string {
  const text = `${CONTENT_HASH_VERSION}\n[${canonicalRows(events).join(",")}]`;
  return createHash("sha256").update(text, "utf8").digest("hex");
}
