import { knownTimezone } from "../lib/timezone";
import { APIClient } from "../lib/api";
import type { EnvironmentConfig } from "../lib/types";
import { validateVenue } from "../lib/schemas";
import { checkDuplicate, type DuplicateCheckResult } from "../lib/duplicates";
import { TagResolver, formatTagsPreview, formatFuzzyWarning } from "../lib/tags";
import type { TagInput, ResolvedTag } from "../lib/tags";
import { printable } from "../lib/radio";
import { sameRoom, takesName } from "../lib/venueMatch";
import * as display from "../lib/display";
import { lookupFailure } from "../lib/lookup";

interface VenueInput {
  name: string;
  city: string;
  state: string;
  country?: string;
  address?: string;
  zipcode?: string;
  website?: string;
  capacity?: number;
  description?: string;
  instagram?: string;
  facebook?: string;
  twitter?: string;
  youtube?: string;
  spotify?: string;
  soundcloud?: string;
  bandcamp?: string;
}

/**
 * Inclusive capacity range the venue API accepts, mirroring
 * `contracts.MinVenueCapacity` / `contracts.MaxVenueCapacity` on the backend.
 * A zero, a negative, or an absurd number is now a 422 rather than a stored
 * value, so an extraction that produced one has to be dropped here or it takes
 * the whole venue down with it.
 */
const VENUE_CAPACITY_MIN = 1;
const VENUE_CAPACITY_MAX = 200000;

/**
 * Drops an ingest capacity the API would reject, so a bad number costs the
 * FIELD rather than the venue.
 *
 * Extracted capacities come from scraped pages and model output, so a 0 or a
 * garbage magnitude is a normal occurrence, not an exceptional one. Before the
 * bound existed, a 0 was accepted and stored; now it 422s the create/update
 * outright, which on a batch run would fail a venue over a field nobody asked
 * for. Warn and continue: the venue is the thing the operator wanted.
 */
function usableCapacity(
  capacity: unknown,
  venueName: string,
): number | undefined {
  if (capacity === undefined || capacity === null) return undefined;
  if (
    typeof capacity === "number" &&
    Number.isInteger(capacity) &&
    capacity >= VENUE_CAPACITY_MIN &&
    capacity <= VENUE_CAPACITY_MAX
  ) {
    return capacity;
  }
  display.warn(
    `  Dropping capacity ${JSON.stringify(capacity)} for ${venueName}: outside ${VENUE_CAPACITY_MIN}-${VENUE_CAPACITY_MAX}`,
  );
  return undefined;
}

const text = (value: unknown): string | undefined => (typeof value === "string" ? value : undefined);

/** A stored venue whose place this run's venue item writes, with the place it then has. */
export interface WrittenVenue {
  id: number;
  city?: string;
  state?: string;
  country?: string;
  /** A zone was known for it before this run, or it is new: none of its shows were written in the default zone. */
  zoneWasKnown: boolean;
}

/** The place an update leaves a stored venue with, when it writes any part of it. What the item leaves out stays. */
function correctedVenue({ action, existingId, existingPlace, fields }: DuplicateCheckResult): WrittenVenue | undefined {
  const written = fields.filter((f) => ["city", "state", "country"].includes(f.field) && f.status === "new_info");
  if (action !== "update" || existingId === undefined || written.length === 0) return undefined;
  const { timezone, ...place } = existingPlace ?? {};
  return {
    id: existingId,
    ...place,
    ...Object.fromEntries(written.map((f) => [f.field, f.proposed])),
    zoneWasKnown: knownTimezone({ ...place, timezone }) !== undefined,
  };
}

export interface SubmitVenuesResult {
  creates: number;
  updates: number;
  skips: number;
  errors: number;
  results: Array<{
    venue: VenueInput;
    action: "create" | "update" | "skip" | "error";
    message: string;
    /** The error is a failed lookup, so whether the venue exists is unknown. */
    lookupFailed?: boolean;
    /** Set when the item writes the place of a venue that has an ID, from which the API sets its zone. */
    written?: WrittenVenue;
  }>;
}

/**
 * Parse venue JSON from a CLI argument or stdin.
 * Accepts a single venue object or an array of venue objects.
 */
export async function parseVenueInput(
  jsonArg: string | undefined,
): Promise<Record<string, unknown>[]> {
  let raw: string;

  if (jsonArg) {
    raw = jsonArg;
  } else {
    // Read from stdin
    raw = await readStdin();
  }

  if (!raw.trim()) {
    throw new Error("No JSON input provided. Pass JSON as argument or pipe via stdin.");
  }

  const parsed = JSON.parse(raw);

  if (Array.isArray(parsed)) {
    return parsed;
  }

  return [parsed];
}

async function readStdin(): Promise<string> {
  const chunks: string[] = [];
  const reader = Bun.stdin.stream().getReader();

  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      chunks.push(new TextDecoder().decode(value));
    }
  } finally {
    reader.releaseLock();
  }

  return chunks.join("");
}

/**
 * Submit venues for creation/update.
 *
 * Validates each venue, checks for duplicates, previews changes,
 * and optionally executes API calls when confirm is true.
 */
export async function submitVenues(
  client: APIClient,
  venues: Record<string, unknown>[],
  confirm: boolean,
): Promise<SubmitVenuesResult> {
  const result: SubmitVenuesResult = {
    creates: 0,
    updates: 0,
    skips: 0,
    errors: 0,
    results: [],
  };

  // Step 1: Validate all venues first
  const validVenues: Array<{ venue: Record<string, unknown>; index: number }> = [];

  for (let i = 0; i < venues.length; i++) {
    const venue = venues[i];
    const validation = validateVenue(venue);

    if (!validation.valid) {
      const errorMsg = validation.errors
        .map((e) => `${e.field}: ${e.message}`)
        .join(", ");
      display.error(
        `Venue ${i + 1}: validation failed — ${errorMsg}`,
      );
      result.errors++;
      result.results.push({
        venue: venue as unknown as VenueInput,
        action: "error",
        message: `Validation failed: ${errorMsg}`,
      });
      continue;
    }

    validVenues.push({ venue, index: i });
  }

  if (validVenues.length === 0) {
    return result;
  }

  // Step 2: Check for duplicates and classify actions
  const plans: Array<{
    venue: Record<string, unknown>;
    index: number;
    dupResult: DuplicateCheckResult;
  }> = [];

  for (const { venue, index } of validVenues) {
    try {
      const dupResult = await checkDuplicate(client, "venue", venue);
      const wanted = venue as unknown as VenueInput;
      const twin = plans.find((p) => p.dupResult.action === "create" && sameRoom(p.venue as unknown as VenueInput, wanted));
      const rival = plans.find((p) => p.dupResult.action === "create" && takesName(p.venue as unknown as VenueInput, wanted));
      const refusal =
        dupResult.refused ??
        (rival && dupResult.action === "create" ? `the catalogue holds one venue per name and city name, whatever the state, and venue ${rival.index + 1} takes this one` : undefined) ??
        (twin && dupResult.action === "create" ? printable(`it is the same room as venue ${twin.index + 1}, "${twin.venue.name}"`) : undefined);
      if (refusal) {
        display.error(`Venue ${index + 1}: ${refusal}`);
        result.errors++;
        result.results.push({ venue: wanted, action: "error", message: refusal });
        continue;
      }
      plans.push({ venue, index, dupResult });
    } catch (err) {
      const message = lookupFailure(err);
      display.error(`Venue ${index + 1}: ${message}`);
      result.errors++;
      result.results.push({ venue: venue as unknown as VenueInput, action: "error", message, lookupFailed: true });
    }
  }

  // Step 2b: Resolve tags for all venues
  const tagResolver = new TagResolver(client);
  const resolvedTags: ResolvedTag[][] = [];
  for (const { venue } of plans) {
    const tags = TagResolver.parseTags(venue.tags as TagInput[] | undefined);
    if (tags.length > 0) {
      resolvedTags.push(await tagResolver.resolveAll(tags));
    } else {
      resolvedTags.push([]);
    }
  }

  // Step 3: Display preview
  display.header("Venue Submit Preview");

  for (let planIdx = 0; planIdx < plans.length; planIdx++) {
    const { venue, index, dupResult } = plans[planIdx];
    const venueName = String(venue.name);
    const venueLocation = [venue.city, venue.state || venue.country].filter(Boolean).join(", ");

    if (dupResult.action === "create") {
      display.info(`#${index + 1} CREATE: ${venueName} (${venueLocation})`);
      for (const note of dupResult.possibleVenues ?? []) display.warn(`  Possible twin: ${note}`);
    } else if (dupResult.action === "update") {
      display.info(
        `#${index + 1} UPDATE: ${venueName} → existing "${dupResult.existingName}" (ID ${dupResult.existingId})`,
      );
      for (const field of dupResult.fields) {
        if (field.status === "new_info") {
          display.fieldDiff(field.field, field.existing, field.proposed);
        }
      }
    } else {
      display.info(
        `#${index + 1} SKIP: ${venueName} — already exists as "${dupResult.existingName}" (ID ${dupResult.existingId})`,
      );
    }

    // Show tags if any
    if (resolvedTags[planIdx].length > 0) {
      display.kv("tags", formatTagsPreview(resolvedTags[planIdx]));
      for (const tag of resolvedTags[planIdx]) {
        const warning = formatFuzzyWarning(tag);
        if (warning) display.warn(warning);
      }
    }
  }

  // Step 4: Summary
  const createCount = plans.filter((p) => p.dupResult.action === "create").length;
  const updateCount = plans.filter((p) => p.dupResult.action === "update").length;
  const skipCount = plans.filter((p) => p.dupResult.action === "skip").length;

  display.summary(createCount, updateCount, skipCount);

  // Step 5: Execute if --confirm
  if (!confirm) {
    display.warn("Dry run — pass --confirm to execute.");
    result.creates = createCount;
    result.updates = updateCount;
    result.skips = skipCount;

    for (const { venue, dupResult } of plans) {
      result.results.push({
        venue: venue as unknown as VenueInput,
        action: dupResult.action,
        message: `Dry run: would ${dupResult.action}`,
        written: correctedVenue(dupResult),
      });
    }

    return result;
  }

  // Execute API calls
  for (let planIdx = 0; planIdx < plans.length; planIdx++) {
    const { venue, index, dupResult } = plans[planIdx];
    const venueName = String(venue.name);
    const parsedTags = TagResolver.parseTags(venue.tags as TagInput[] | undefined);

    try {
      if (dupResult.action === "create") {
        // Build POST payload with only fields the venue create API
        // (CreateVenueRequest) accepts. Strip tags (applied separately),
        // entity_type (batch routing only), label/label_name (not part of the
        // venue API). PSY-1179: dropped `zip_code` — the backend key is
        // `zipcode`, so `zip_code` was silently discarded on create; `capacity`
        // is now a real column, so it persists (was also silently dropped before).
        const venueApiFields = [
          "name", "city", "state", "country", "address",
          "zipcode", "capacity", "description", "website",
          "instagram", "facebook", "twitter", "youtube",
          "spotify", "soundcloud", "bandcamp",
        ];
        const venuePayload: Record<string, unknown> = {};
        for (const field of venueApiFields) {
          if (venue[field] !== undefined) {
            venuePayload[field] = venue[field];
          }
        }
        // The API now bounds capacity, so an unusable extraction is dropped
        // rather than allowed to 422 the whole create.
        const createCapacity = usableCapacity(venue.capacity, venueName);
        if (createCapacity === undefined) {
          delete venuePayload.capacity;
        } else {
          venuePayload.capacity = createCapacity;
        }

        const response = await client.post<{
          venue?: { id: number };
          id?: number;
        }>("/admin/venues", venuePayload);
        const venueId = response.venue?.id ?? response.id;
        display.success(`Created venue: ${venueName}`);
        // Apply tags if any
        if (venueId && parsedTags.length > 0) {
          const tagResult = await tagResolver.applyToEntity("venue", venueId, parsedTags);
          if (tagResult.applied > 0) {
            display.info(`  Applied ${tagResult.applied} tag(s)`);
          }
        }
        result.creates++;
        result.results.push({
          venue: venue as unknown as VenueInput,
          action: "create",
          message: "Created successfully",
          ...(venueId ? { written: { id: venueId, city: text(venue.city), state: text(venue.state), country: text(venue.country), zoneWasKnown: true } } : {}),
        });
      } else if (dupResult.action === "update") {
        // Build update body with only new_info fields
        const updateBody: Record<string, unknown> = {};
        for (const field of dupResult.fields) {
          if (field.status === "new_info") {
            updateBody[field.field] = venue[field.field];
          }
        }
        // Same bound as the create branch above: a capacity the API would
        // reject must not take the rest of the enrichment down with it.
        if ("capacity" in updateBody) {
          const updateCapacity = usableCapacity(updateBody.capacity, venueName);
          if (updateCapacity === undefined) {
            delete updateBody.capacity;
          } else {
            updateBody.capacity = updateCapacity;
          }
        }

        if (Object.keys(updateBody).length > 0) {
          await client.put(
            `/venues/${dupResult.existingId}`,
            updateBody,
          );
          display.success(
            `Updated venue: ${venueName} (ID ${dupResult.existingId})`,
          );
        }
        // Apply tags if any
        if (dupResult.existingId && parsedTags.length > 0) {
          const tagResult = await tagResolver.applyToEntity("venue", dupResult.existingId, parsedTags);
          if (tagResult.applied > 0) {
            display.info(`  Applied ${tagResult.applied} tag(s)`);
          }
        }
        result.updates++;
        result.results.push({
          venue: venue as unknown as VenueInput,
          action: "update",
          message: `Updated (ID ${dupResult.existingId})`,
          written: correctedVenue(dupResult),
        });
      } else {
        display.info(`Skipped venue: ${venueName} (already exists)`);
        // Still apply tags even on skip
        if (dupResult.existingId && parsedTags.length > 0) {
          const tagResult = await tagResolver.applyToEntity("venue", dupResult.existingId, parsedTags);
          if (tagResult.applied > 0) {
            display.info(`  Applied ${tagResult.applied} tag(s)`);
          }
        }
        result.skips++;
        result.results.push({
          venue: venue as unknown as VenueInput,
          action: "skip",
          message: `Already exists (ID ${dupResult.existingId})`,
        });
      }
    } catch (err) {
      const message =
        err instanceof Error ? err.message : "Unknown error";
      display.error(`Failed to ${dupResult.action} venue #${index + 1} "${venueName}": ${message}`);
      result.errors++;
      result.results.push({
        venue: venue as unknown as VenueInput,
        action: "error",
        message: `API error: ${message}`,
      });
    }
  }

  return result;
}

/** CLI entry point for `ph submit venue`. */
export async function runSubmitVenue(
  json: string | undefined,
  opts: { confirm?: boolean },
  env: EnvironmentConfig,
): Promise<void> {
  const client = new APIClient(env);

  let venues: Record<string, unknown>[];
  try {
    venues = await parseVenueInput(json);
  } catch (err) {
    const message =
      err instanceof Error ? err.message : "Invalid JSON input";
    display.error(message);
    process.exit(1);
  }

  if (venues.length === 0) {
    display.warn("No venues in input.");
    process.exit(0);
  }

  display.info(`Processing ${venues.length} venue${venues.length !== 1 ? "s" : ""}...`);

  const result = await submitVenues(client, venues, opts.confirm ?? false);

  // `process.exitCode`, not `process.exit()`: entities written before a failure
  // still need their ISR revalidation flushed at the end of the run (PSY-1691).
  if (result.errors > 0) {
    process.exitCode = 1;
  }
}
