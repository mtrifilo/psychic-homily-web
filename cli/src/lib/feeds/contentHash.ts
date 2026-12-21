/**
 * The content hash a scripted refresh stores as last_content_hash.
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
 * once rather than matching a different form by accident. The hex digest is
 * 64 characters, the width of the last_content_hash column.
 *
 * Only the events a refresh would import are hashed (after the room, feed
 * status, past-date and date-bound filters), so "unchanged" means the batch
 * would be the same as the one last stamped. Because past events leave the
 * set, a feed whose earliest event has passed since the last stamp hashes as
 * changed; the batch then skips what is already stored. The fields hashed are
 * the fields batchShowItems carries: change them together.
 */
import { createHash } from "node:crypto";
import type { FeedEvent } from "./types";

export const CONTENT_HASH_VERSION = "ph-feed-events/v1";

export function canonicalRows(events: FeedEvent[]): string[] {
  return events
    .map((e) =>
      JSON.stringify([
        e.date,
        e.title ?? null,
        e.acts.map((a) => [a.name, a.setType ?? null]),
        e.doorsAt ?? null,
        e.musicAt ?? null,
        e.price ?? null,
        e.doorPrice ?? null,
        e.ticketUrl ?? null,
        e.ageRequirement ?? null,
      ]),
    )
    .sort();
}

export function contentHash(events: FeedEvent[]): string {
  const text = `${CONTENT_HASH_VERSION}\n[${canonicalRows(events).join(",")}]`;
  return createHash("sha256").update(text, "utf8").digest("hex");
}
