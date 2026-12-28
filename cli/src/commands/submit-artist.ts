import type { APIClient } from "../lib/api";
import type { EnvironmentConfig } from "../lib/types";
import type { DuplicateCheckResult, FieldComparison } from "../lib/duplicates";
import { checkDuplicate } from "../lib/duplicates";
import { validateArtist } from "../lib/schemas";
import { TagResolver, formatTagsPreview, formatFuzzyWarning } from "../lib/tags";
import type { TagInput, ResolvedTag } from "../lib/tags";
import { LabelRules, linkArtistToLabel, resolveLabelByName } from "../lib/labels";
import { isPlaceholderArtistName } from "../lib/placeholderArtists";
import * as display from "../lib/display";
import { lookupFailure, once } from "../lib/lookup";
import { green, yellow, gray, dim } from "../lib/ansi";

export interface SubmitArtistResult {
  name: string;
  action: "created" | "updated" | "skipped" | "error";
  id?: number;
  error?: string;
  /** The error is a failed lookup, so whether the artist exists is unknown. */
  lookupFailed?: boolean;
  /** The artist is invalid or its create failed, so nothing can credit it. */
  notCreated?: boolean;
}

export interface SubmitArtistsOptions {
  confirm?: boolean;
  force?: boolean;
  /** The run's label rules. A label they drop is left off its artist. */
  labelRules?: LabelRules;
}

/**
 * Parse JSON input into an array of artist objects.
 * Accepts a single object or an array.
 */
export function parseArtistInput(input: string): Record<string, unknown>[] {
  const parsed = JSON.parse(input);

  if (Array.isArray(parsed)) {
    return parsed;
  }

  if (parsed && typeof parsed === "object") {
    return [parsed];
  }

  throw new Error("Input must be a JSON object or array of objects");
}

/**
 * Read JSON from stdin (for piped input).
 */
async function readStdin(): Promise<string> {
  const chunks: string[] = [];
  const reader = Bun.stdin.stream().getReader();

  while (true) {
    const { done, value } = await reader.read();
    if (done) break;
    chunks.push(new TextDecoder().decode(value));
  }

  return chunks.join("");
}

/**
 * Display the preview for a single artist based on duplicate check results.
 */
export function displayArtistPreview(
  artist: Record<string, unknown>,
  dupResult: DuplicateCheckResult,
  index: number,
): void {
  const name = String(artist.name || "(unnamed)");

  switch (dupResult.action) {
    case "create":
      display.header(`[${index + 1}] CREATE: ${name}`);
      // Show the fields that will be set
      for (const [key, val] of Object.entries(artist)) {
        if (val !== undefined && val !== null && val !== "") {
          display.kv(key, String(val));
        }
      }
      break;

    case "update":
      display.header(
        `[${index + 1}] UPDATE: ${dupResult.existingName || name} (ID ${dupResult.existingId})`,
      );
      display.info(
        `Match: ${dupResult.match} (confidence: ${(dupResult.confidence * 100).toFixed(0)}%)`,
      );
      for (const field of dupResult.fields) {
        display.fieldDiff(field.field, field.existing, field.proposed);
      }
      break;

    case "skip":
      display.header(`[${index + 1}] SKIP: ${dupResult.existingName || name}`);
      display.info(
        `Already exists (ID ${dupResult.existingId}), no new info to add.`,
      );
      break;
  }
}

/**
 * Build the PATCH body for an update: only include fields with new_info status.
 */
export function buildUpdateBody(
  fields: FieldComparison[],
): Record<string, string> {
  const body: Record<string, string> = {};
  for (const field of fields) {
    if (field.status === "new_info") {
      body[field.field] = field.proposed;
    }
  }
  return body;
}

/**
 * Core submit artists logic. Exported for testing.
 *
 * A placeholder credit ("Various Artists") is skipped with a warning: it is
 * neither created nor updated nor linked to its label, and the rest of the
 * list goes on. Its results follow the others.
 */
export async function submitArtists(
  client: APIClient,
  artists: Record<string, unknown>[],
  options: SubmitArtistsOptions,
): Promise<SubmitArtistResult[]> {
  const skipped: SubmitArtistResult[] = [];
  const named: Record<string, unknown>[] = [];
  for (const artist of artists) {
    // An item that is not an object is reported with the invalid ones.
    if (!isPlaceholderArtistName(artist?.name)) {
      named.push(artist);
      continue;
    }
    const label = typeof artist.label === "string" && artist.label ? ` (label: ${artist.label})` : "";
    display.warn(`SKIP: "${artist.name}"${label} is a placeholder credit, not an artist`);
    skipped.push({ name: String(artist.name), action: "skipped" });
  }
  if (named.length === 0) return skipped;
  return [...(await submitNamedArtists(client, named, options)), ...skipped];
}

async function submitNamedArtists(
  client: APIClient,
  artists: Record<string, unknown>[],
  options: SubmitArtistsOptions,
): Promise<SubmitArtistResult[]> {
  const results: SubmitArtistResult[] = [];

  // Phase 1: Validate. An invalid artist is an error; the others go on.
  const valid: { artist: Record<string, unknown>; index: number }[] = [];
  for (const [index, artist] of artists.entries()) {
    const validation = validateArtist(artist);
    if (validation.valid) {
      valid.push({ artist, index });
      continue;
    }
    const name = String(artist?.name || `(item ${index + 1})`);
    const errors = validation.errors.map((e) => `${e.field}: ${e.message}`);
    display.error(`Validation failed for "${name}":`);
    for (const err of errors) display.kv("  ", err);
    results.push({ name, action: "error", error: errors.join("; "), notCreated: true });
  }
  if (valid.length === 0) return results;

  // Phase 2: Check duplicates for all artists (skip with --force) and look up
  // the label each one names. An artist whose lookup fails is an error here and
  // is not planned.
  const findLabel = once((name) => resolveLabelByName(client, name));
  const rules = options.labelRules ?? new LabelRules();
  const planned: { artist: Record<string, unknown>; index: number; dup: DuplicateCheckResult; labelDropped: string | null }[] = [];
  if (options.force) {
    display.info("Skipping duplicate check (--force)");
  } else {
    display.info("Checking for duplicates...");
  }
  for (const { artist, index } of valid) {
    try {
      const dup: DuplicateCheckResult = options.force
        ? { action: "create", match: "none", fields: [], confidence: 0 }
        : await checkDuplicate(client, "artist", artist);
      if (typeof artist.label !== "string" || !artist.label) {
        planned.push({ artist, index, dup, labelDropped: null });
        continue;
      }
      const labelDropped = rules.dropReason(artist.label, [String(artist.name)]);
      if (labelDropped) {
        const { label: _dropped, ...unlabeled } = artist;
        planned.push({ artist: unlabeled, index, dup, labelDropped });
        continue;
      }
      await findLabel(artist.label);
      planned.push({ artist, index, dup, labelDropped: null });
    } catch (err) {
      const message = lookupFailure(err);
      const name = String(artist.name || "");
      display.error(`[${index + 1}] ${name}: ${message}`);
      results.push({ name, action: "error", error: message, lookupFailed: true });
    }
  }

  // Phase 2b: Resolve tags for all artists
  const tagResolver = new TagResolver(client);
  const resolvedTags: ResolvedTag[][] = [];
  for (const { artist } of planned) {
    const tags = TagResolver.parseTags(artist.tags as TagInput[] | undefined);
    if (tags.length > 0) {
      resolvedTags.push(await tagResolver.resolveAll(tags));
    } else {
      resolvedTags.push([]);
    }
  }

  // Phase 2c: The label each planned artist names, keyed case-insensitively, so
  // the preview and the execute-path link reuse the Phase 2 lookup.
  const labelResolution = new Map<string, { id: number; name: string } | null>();
  for (const { artist } of planned) {
    if (typeof artist.label === "string" && artist.label) {
      const key = artist.label.toLowerCase();
      if (!labelResolution.has(key)) {
        labelResolution.set(key, await findLabel(artist.label));
      }
    }
  }

  // Phase 3: Display preview
  let creates = 0;
  let updates = 0;
  let skips = 0;
  let plannedLinks = 0;

  for (let i = 0; i < planned.length; i++) {
    const { artist, index, dup, labelDropped } = planned[i];
    displayArtistPreview(artist, dup, index);
    if (labelDropped) display.warn(labelDropped);

    // Show label link plan if specified
    const labelField = artist.label;
    if (typeof labelField === "string" && labelField) {
      plannedLinks++;
      const resolved = labelResolution.get(labelField.toLowerCase());
      if (resolved) {
        display.kv("label", `${labelField} → will link (resolved ✓ ID ${resolved.id})`);
      } else {
        display.kv("label", `${labelField} → will link after label is created (not found yet)`);
      }
    }

    // Show tags if any
    if (resolvedTags[i].length > 0) {
      display.kv("tags", formatTagsPreview(resolvedTags[i]));
      for (const tag of resolvedTags[i]) {
        const warning = formatFuzzyWarning(tag);
        if (warning) display.warn(warning);
      }
    }

    switch (dup.action) {
      case "create":
        creates++;
        break;
      case "update":
        updates++;
        break;
      case "skip":
        skips++;
        break;
    }
  }

  display.summary(creates, updates, skips);
  if (results.length > 0) display.error(`${results.length} artist(s) not submitted, see the errors above`);

  if (labelResolution.size > 0) {
    display.info(
      `Label links: ${plannedLinks} planned across ${labelResolution.size} label(s)`,
    );
  }

  // Phase 4: Execute if --confirm
  if (!options.confirm) {
    display.info("Dry run. Use --confirm to execute.");
    return results.concat(planned.map(({ artist, dup }) => ({
      name: String(artist.name || ""),
      action:
        dup.action === "create"
          ? ("created" as const)
          : dup.action === "update"
            ? ("updated" as const)
            : ("skipped" as const),
      id: dup.existingId,
    })));
  }

  display.info("Executing...");

  // Link each artist to its (already-resolved) label, tallying outcomes so a
  // failed link is surfaced, not silently warned. Reuses the Phase 2c lookup
  // rather than re-resolving the label per artist.
  const linkTally = { linked: 0, notFound: 0, failed: 0 };
  const linkArtist = async (artistId: number, labelName: string): Promise<void> => {
    const resolved = labelResolution.get(labelName.toLowerCase());
    if (!resolved) {
      display.warn(`Label "${labelName}" not found — skipping artist-label link`);
      linkTally.notFound++;
      return;
    }
    const ok = await linkArtistToLabel(client, resolved.id, artistId);
    if (ok) {
      display.info(`  Linked artist ${artistId} to label "${resolved.name}" (ID: ${resolved.id})`);
      linkTally.linked++;
    } else {
      linkTally.failed++;
    }
  };

  for (let i = 0; i < planned.length; i++) {
    const { artist, dup } = planned[i];
    const name = String(artist.name || "");

    // Extract label field (not an artist API field — used for linking)
    const labelName = typeof artist.label === "string" ? artist.label : undefined;

    try {
      switch (dup.action) {
        case "create": {
          // Build POST payload with only API-accepted fields.
          // Strip tags (applied separately), label (linked separately),
          // entity_type (batch routing only), and any other non-API fields.
          const artistApiFields = [
            "name", "city", "state", "country",
            "instagram", "facebook", "twitter", "youtube",
            "spotify", "soundcloud", "bandcamp", "website",
            "description",
          ];
          const artistPayload: Record<string, unknown> = {};
          for (const field of artistApiFields) {
            if (artist[field] !== undefined) {
              artistPayload[field] = artist[field];
            }
          }

          const response = await client.post<{
            artist?: { id: number; name: string };
            id?: number;
          }>("/admin/artists", artistPayload);
          const id = response.artist?.id ?? response.id;
          display.success(`Created "${name}" (ID ${id})`);
          // Apply tags if any
          if (id && resolvedTags[i].length > 0) {
            const parsedTags = TagResolver.parseTags(artist.tags as TagInput[] | undefined);
            const tagResult = await tagResolver.applyToEntity("artist", id, parsedTags);
            if (tagResult.applied > 0) {
              display.info(`  Applied ${tagResult.applied} tag(s)`);
            }
          }
          // Link artist to label if specified
          if (id && labelName) {
            await linkArtist(id, labelName);
          }
          results.push({ name, action: "created", id });
          break;
        }

        case "update": {
          const updateBody = buildUpdateBody(dup.fields);
          if (Object.keys(updateBody).length === 0) {
            display.info(`No new fields to update for "${name}", skipping.`);
            // Still link to label even when no field updates
            if (dup.existingId && labelName) {
              await linkArtist(dup.existingId, labelName);
            }
            results.push({
              name,
              action: "skipped",
              id: dup.existingId,
            });
            break;
          }
          await client.patch(
            `/admin/artists/${dup.existingId}`,
            updateBody,
          );
          display.success(
            `Updated "${dup.existingName || name}" (ID ${dup.existingId})`,
          );
          // Apply tags if any
          if (dup.existingId && resolvedTags[i].length > 0) {
            const parsedTags = TagResolver.parseTags(artist.tags as TagInput[] | undefined);
            const tagResult = await tagResolver.applyToEntity("artist", dup.existingId, parsedTags);
            if (tagResult.applied > 0) {
              display.info(`  Applied ${tagResult.applied} tag(s)`);
            }
          }
          // Link artist to label if specified
          if (dup.existingId && labelName) {
            await linkArtist(dup.existingId, labelName);
          }
          results.push({
            name,
            action: "updated",
            id: dup.existingId,
          });
          break;
        }

        case "skip": {
          display.info(
            `Skipped "${dup.existingName || name}" (ID ${dup.existingId}) — no new info.`,
          );
          // Still apply tags even on skip
          if (dup.existingId && resolvedTags[i].length > 0) {
            const parsedTags = TagResolver.parseTags(artist.tags as TagInput[] | undefined);
            const tagResult = await tagResolver.applyToEntity("artist", dup.existingId, parsedTags);
            if (tagResult.applied > 0) {
              display.info(`  Applied ${tagResult.applied} tag(s)`);
            }
          }
          // Link artist to label even on skip
          if (dup.existingId && labelName) {
            await linkArtist(dup.existingId, labelName);
          }
          results.push({
            name,
            action: "skipped",
            id: dup.existingId,
          });
          break;
        }
      }
    } catch (err) {
      const message = err instanceof Error ? err.message : "Unknown error";
      display.error(`Failed to process "${name}": ${message}`);
      results.push({ name, action: "error", error: message, notCreated: dup.action === "create" });
    }
  }

  if (labelResolution.size > 0) {
    const parts = [`${linkTally.linked} linked`];
    if (linkTally.notFound > 0) parts.push(`${linkTally.notFound} label-not-found`);
    if (linkTally.failed > 0) parts.push(`${linkTally.failed} link-failed`);
    const summary = `Label links: ${parts.join(", ")}`;
    if (linkTally.notFound > 0 || linkTally.failed > 0) {
      display.warn(summary);
    } else {
      display.success(summary);
    }
  }

  return results;
}

/**
 * CLI entry point for `ph submit artist`.
 */
export async function runSubmitArtist(
  json: string | undefined,
  env: EnvironmentConfig,
  options: SubmitArtistsOptions,
): Promise<void> {
  // Read JSON from argument or stdin
  let input: string;

  if (json) {
    input = json;
  } else if (!process.stdin.isTTY) {
    input = await readStdin();
  } else {
    display.error(
      'No JSON provided. Pass as argument or pipe via stdin.\n\n' +
        '  Usage:\n' +
        '    ph submit artist \'{"name": "Artist Name"}\'\n' +
        '    echo \'{"name": "Artist Name"}\' | ph submit artist\n',
    );
    process.exit(1);
  }

  input = input.trim();
  if (!input) {
    display.error("Empty input. Provide JSON data.");
    process.exit(1);
  }

  // Parse JSON
  let artists: Record<string, unknown>[];
  try {
    artists = parseArtistInput(input);
  } catch {
    display.error("Invalid JSON input. Expected a JSON object or array.");
    process.exit(1);
  }

  if (artists.length === 0) {
    display.warn("No artists to process (empty array).");
    return;
  }

  display.info(`Processing ${artists.length} artist${artists.length !== 1 ? "s" : ""}...`);

  const { APIClient } = await import("../lib/api");
  const client = new APIClient(env);

  const results = await submitArtists(client, artists, options);

  // Check for any errors and set exit code. `process.exitCode` rather than
  // `process.exit()`: entities written before the failure still need their ISR
  // revalidation flushed at the end of the run (PSY-1691), and an immediate
  // exit would skip it. Nothing runs after this, so the exit status is the same.
  const hasErrors = results.some((r) => r.action === "error");
  if (hasErrors) {
    process.exitCode = 1;
  }
}
