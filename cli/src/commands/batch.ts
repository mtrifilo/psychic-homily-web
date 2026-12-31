import { APIClient } from "../lib/api";
import type { EnvironmentConfig } from "../lib/types";
import * as display from "../lib/display";
import { FailedItems } from "../lib/failedItems";
import { LabelRules } from "../lib/labels";
import { rematchRadioPlaysChunked, rematchRadioPlays, dedupeArtistNames, aggregateRematchResults } from "../lib/radio";
import { artistNamesIn, expandInlineRosters, type RosterItem } from "../lib/roster";
import { green, yellow, gray, dim } from "../lib/ansi";
import { sameArtistName } from "../lib/refresh/names";
import { printable } from "../lib/artistNameFlags";
import type { PlannedVenue, SubmitShowsOptions } from "./submit-show";
import type { CorrectedVenue } from "./submit-venue";

// -- Types --

/** Valid entity types for batch processing. */
const ENTITY_TYPES = ["label", "artist", "release", "venue", "festival", "show"] as const;
type BatchEntityType = (typeof ENTITY_TYPES)[number];

/** Processing order ensures dependencies are created before dependents. */
const PROCESSING_ORDER: BatchEntityType[] = [
  "label",
  "artist",
  "release",
  "venue",
  "festival",
  "show",
];

interface BatchItem {
  entity_type: string;
  [key: string]: unknown;
}

interface BatchGroupResult {
  type: BatchEntityType;
  total: number;
  created: number;
  updated: number;
  skipped: number;
  errors: number;
}

export interface BatchResult {
  groups: BatchGroupResult[];
  totalProcessed: number;
  totalCreated: number;
  totalUpdated: number;
  totalSkipped: number;
  totalErrors: number;
}

// -- Parsing & Validation --

/**
 * Parse and validate a batch JSON file.
 * Returns the parsed items or throws on invalid input.
 */
export function parseBatchInput(content: string): BatchItem[] {
  let parsed: unknown;
  try {
    parsed = JSON.parse(content);
  } catch {
    throw new Error("Invalid JSON: could not parse file contents");
  }

  if (!Array.isArray(parsed)) {
    throw new Error("Batch file must contain a JSON array");
  }

  return parsed as BatchItem[];
}

/**
 * Validate that all batch items have a valid entity_type field.
 * Returns validation errors (empty array = all valid).
 */
export function validateBatchItems(
  items: BatchItem[],
): { index: number; error: string }[] {
  const errors: { index: number; error: string }[] = [];

  for (let i = 0; i < items.length; i++) {
    const item = items[i];

    if (!item || typeof item !== "object") {
      errors.push({ index: i, error: "Item is not an object" });
      continue;
    }

    if (!item.entity_type) {
      errors.push({ index: i, error: "Missing required field: entity_type" });
      continue;
    }

    if (typeof item.entity_type !== "string") {
      errors.push({ index: i, error: "entity_type must be a string" });
      continue;
    }

    if (!ENTITY_TYPES.includes(item.entity_type as BatchEntityType)) {
      errors.push({
        index: i,
        error: `Invalid entity_type "${item.entity_type}". Must be one of: ${ENTITY_TYPES.join(", ")}`,
      });
    }
  }

  return errors;
}

/**
 * Group batch items by entity type, preserving order within each group.
 */
export function groupByType(
  items: BatchItem[],
): Map<BatchEntityType, Record<string, unknown>[]> {
  const groups = new Map<BatchEntityType, Record<string, unknown>[]>();

  for (const type of PROCESSING_ORDER) {
    groups.set(type, []);
  }

  for (const item of items) {
    const type = item.entity_type as BatchEntityType;
    const { entity_type, ...rest } = item;
    groups.get(type)!.push(rest);
  }

  return groups;
}

/** Artist/label names from a batch file — scoped post-confirm radio rematch. */
export function batchRematchNames(items: BatchItem[]): {
  artistNames: string[];
  labelNames: string[];
} {
  const artists: string[] = [];
  const labels: string[] = [];
  for (const item of items) {
    if (typeof item.name !== "string" || !item.name.trim()) continue;
    if (item.entity_type === "artist") artists.push(item.name);
    if (item.entity_type === "label") labels.push(item.name);
  }
  return {
    artistNames: dedupeArtistNames(artists),
    labelNames: dedupeArtistNames(labels),
  };
}

/**
 * The names a file bills as text only on a show and also lists as an artist
 * item, which would create the page the mark is there to avoid.
 */
export function textOnlyNamesWithArtistItem(items: BatchItem[]): string[] {
  const listed = items.filter((item) => item?.entity_type === "artist" && typeof item.name === "string");
  const textOnly = items
    .filter((item) => item?.entity_type === "show" && Array.isArray(item.artists))
    .flatMap((item) => item.artists as ({ name?: unknown; text_only?: unknown } | null)[])
    .flatMap((act) => (act?.text_only && typeof act.name === "string" ? [act.name] : []));
  return listed.map((item) => String(item.name)).filter((name) => textOnly.some((other) => sameArtistName(other, name)));
}

// -- Core batch logic --

/**
 * Process a batch of mixed entities in dependency order.
 * Reuses the core submit functions from each entity module.
 */
export async function processBatch(
  items: BatchItem[],
  env: EnvironmentConfig,
  confirm: boolean,
  showOptions: SubmitShowsOptions = {},
  allowLabels: string[] = [],
): Promise<BatchResult> {
  const invalid = validateBatchItems(items);
  const invalidIndices = new Set(invalid.map((ve) => ve.index));
  const groups = groupByType(items.filter((_, index) => !invalidIndices.has(index)));
  const client = new APIClient(env);
  const result: BatchResult = {
    groups: [],
    totalProcessed: invalid.length,
    totalCreated: 0,
    totalUpdated: 0,
    totalSkipped: 0,
    totalErrors: invalid.length,
  };

  // An item with no usable entity_type belongs to no group. It may have been
  // meant as an artist, or as a label with a roster, so nothing that credits
  // its name or its roster is written.
  const failed = new FailedItems();
  const labelRules = new LabelRules(allowLabels);
  const runArtists = artistNamesIn(items.filter((_, index) => !invalidIndices.has(index)));
  for (const { index, error } of invalid) {
    display.error(`Item #${index + 1}: ${error}`);
    const { name, artists } = items[index] ?? {};
    if (!name) continue;
    for (const missing of [name, ...(Array.isArray(artists) ? artists : [])]) {
      failed.addNotCreated("artist", (missing as { name?: unknown } | null)?.name ?? missing);
    }
  }
  for (const name of textOnlyNamesWithArtistItem(items)) {
    display.warn(`"${printable(name)}" is text only on a show in this file, and the file also has an artist item for it, which makes an artist page: drop one of the two`);
  }
  const plannedVenues: PlannedVenue[] = [];
  const correctedVenues: CorrectedVenue[] = [];
  for (const type of PROCESSING_ORDER) {
    const groupItems = groups.get(type)!;
    if (groupItems.length === 0) continue;

    display.header(`Processing ${groupItems.length} ${type}(s)...`);

    const groupResult = await processGroup(client, type, groupItems, env, confirm, showOptions, failed, plannedVenues, correctedVenues, labelRules, runArtists);
    result.groups.push(groupResult);
    result.totalProcessed += groupResult.total;
    result.totalCreated += groupResult.created;
    result.totalUpdated += groupResult.updated;
    result.totalSkipped += groupResult.skipped;
    result.totalErrors += groupResult.errors;
  }

  // Final summary
  display.header("Batch Summary");
  for (const group of result.groups) {
    const parts: string[] = [];
    if (group.created > 0) parts.push(green(`${group.created} created`));
    if (group.updated > 0) parts.push(yellow(`${group.updated} updated`));
    if (group.skipped > 0) parts.push(gray(`${group.skipped} skipped`));
    if (group.errors > 0) parts.push(`${group.errors} error(s)`);
    display.kv(
      `${group.type}s (${group.total})`,
      parts.join(", ") || dim("none"),
    );
  }
  display.summary(result.totalCreated, result.totalUpdated, result.totalSkipped);
  if (result.totalErrors > 0) display.error(`${result.totalErrors} error(s)`);

  if (!confirm) {
    display.warn("Dry run. Use --confirm to execute.");
  } else if (result.totalCreated > 0 || result.totalUpdated > 0) {
    try {
      const names = batchRematchNames(items.filter((_, index) => !invalidIndices.has(index)));
      const { artistNames } = names;
      // Plays must not be linked to a label this run refused or could not check.
      const labelNames = names.labelNames.filter((name) => !labelRules.wasRefused(name) && !failed.has("label", name));
      const artistResult =
        artistNames.length > 0
          ? await rematchRadioPlaysChunked(client, { artistNames })
          : { namesProcessed: 0, total: 0, matched: 0, unmatched: 0 };
      const labelResults = [];
      for (const labelName of labelNames) {
        labelResults.push(await rematchRadioPlays(client, { labelName }));
      }
      const labelAgg = aggregateRematchResults(labelResults);
      const matched = artistResult.matched + labelAgg.matched;
      const total = artistResult.total + labelAgg.total;
      const unmatched = artistResult.unmatched + labelAgg.unmatched;
      const namesProcessed = artistResult.namesProcessed + labelNames.length;
      if (matched > 0) {
        display.info(
          `Radio rematch linked ${matched} play(s) across ${namesProcessed} batch name(s) ` +
            `(${unmatched} still unmatched of ${total} scanned).`,
        );
      } else if (namesProcessed > 0) {
        display.info(
          `Radio rematch: no new play links across ${namesProcessed} batch name(s) ` +
            `(${total} unmatched plays scanned).`,
        );
      }
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      display.warn(`Radio rematch failed (non-fatal): ${message}`);
    }
  }

  return result;
}

/**
 * Process a single entity type group using the corresponding submit module.
 * Items `failed` blocks are errors; the names that fail here are added to it.
 * Venues created here, or in a dry run to be created, are added to `plannedVenues`,
 * and stored ones whose place a dry run would correct to `correctedVenues`.
 */
async function processGroup(
  client: APIClient,
  type: BatchEntityType,
  groupItems: Record<string, unknown>[],
  env: EnvironmentConfig,
  confirm: boolean,
  showOptions: SubmitShowsOptions,
  failed: FailedItems,
  plannedVenues: PlannedVenue[],
  correctedVenues: CorrectedVenue[],
  labelRules: LabelRules,
  runArtists: string[],
): Promise<BatchGroupResult> {
  const items = failed.clear(type, groupItems);
  const blocked = groupItems.length - items.length;
  const groupResult: BatchGroupResult = {
    type,
    total: groupItems.length,
    created: 0,
    updated: 0,
    skipped: 0,
    errors: 0,
  };
  if (items.length === 0) return { ...groupResult, errors: blocked };

  switch (type) {
    case "artist": {
      const { submitArtists } = await import("./submit-artist");
      const results = await submitArtists(client, items, { confirm, labelRules });
      for (const r of results) {
        if (r.lookupFailed) failed.addFailedLookup("artist", r.name);
        if (r.notCreated) failed.addNotCreated("artist", r.name);
        switch (r.action) {
          case "created":
            groupResult.created++;
            break;
          case "updated":
            groupResult.updated++;
            break;
          case "skipped":
            groupResult.skipped++;
            break;
          case "error":
            groupResult.errors++;
            break;
        }
      }
      break;
    }

    case "venue": {
      const { submitVenues } = await import("./submit-venue");
      const result = await submitVenues(client, items, confirm);
      for (const r of result.results) {
        if (r.lookupFailed) failed.addFailedVenue(r.venue);
        if (r.action === "create") plannedVenues.push(r.venue);
        if (r.corrected) correctedVenues.push(r.corrected);
      }
      groupResult.created = result.creates;
      groupResult.updated = result.updates;
      groupResult.skipped = result.skips;
      groupResult.errors = result.errors;
      break;
    }

    case "show": {
      const { submitShows } = await import("./submit-show");
      const jsonStr = JSON.stringify(items);
      const result = await submitShows(client, jsonStr, confirm, { ...showOptions, plannedVenues: confirm ? [] : plannedVenues, correctedVenues });
      groupResult.created = result.created;
      groupResult.skipped = result.skipped;
      groupResult.errors = result.failed;
      break;
    }

    case "release": {
      const { submitReleases } = await import("./submit-release");
      const jsonStr = JSON.stringify(items);
      const result = await submitReleases(jsonStr, env, confirm, false, labelRules);
      groupResult.created = result.created;
      groupResult.updated = result.updated;
      groupResult.skipped = result.skipped;
      groupResult.errors = result.errors;
      break;
    }

    case "label": {
      const { submitLabels } = await import("./submit-label");
      const result = await submitLabels(items, client, confirm, labelRules, runArtists);
      for (const name of result.failedLookups) failed.addFailedLookup("label", name);
      groupResult.created = result.created;
      groupResult.updated = result.updated;
      groupResult.skipped = result.skipped;
      groupResult.errors = result.errors;
      break;
    }

    case "festival": {
      const { submitFestivals, linkErrorCount } = await import("./submit-festival");
      const results = await submitFestivals(
        items as unknown as Parameters<typeof submitFestivals>[0],
        env,
        confirm,
        confirm ? [] : plannedVenues,
      );
      for (const r of results) {
        groupResult.errors += linkErrorCount(r);
        switch (r.action) {
          case "created":
            groupResult.created++;
            break;
          case "updated":
            groupResult.updated++;
            break;
          case "skipped":
            groupResult.skipped++;
            break;
          case "error":
            groupResult.errors++;
            break;
        }
      }
      break;
    }
  }

  groupResult.errors += blocked;
  return groupResult;
}

// -- CLI entry point --

/**
 * CLI entry point for `ph batch <file>`.
 */
export async function runBatch(
  filePath: string,
  env: EnvironmentConfig,
  confirm: boolean,
  showOptions: SubmitShowsOptions = {},
  allowLabels: string[] = [],
): Promise<void> {
  // Read file
  const file = Bun.file(filePath);
  if (!(await file.exists())) {
    display.error(`File not found: ${filePath}`);
    process.exit(1);
  }

  const content = await file.text();
  if (!content.trim()) {
    display.error("File is empty.");
    process.exit(1);
  }

  // Parse
  let items: BatchItem[];
  try {
    items = parseBatchInput(content);
  } catch (err) {
    const message = err instanceof Error ? err.message : "Invalid JSON";
    display.error(message);
    process.exit(1);
  }

  if (items.length === 0) {
    display.warn("Empty array — nothing to process.");
    return;
  }

  // Expand any inline label rosters ({entity_type:"label", artists:[...]}) into
  // flat label + artist items before validation/grouping. The existing
  // label-before-artist processing order then links each roster artist.
  const expansion = expandInlineRosters(items as RosterItem[]);
  items = expansion.items as BatchItem[];
  if (expansion.expandedLabels > 0) {
    display.info(
      `Expanded ${expansion.expandedLabels} label roster(s) into ${expansion.expandedArtists} artist item(s).`,
    );
  }

  display.info(`Batch file contains ${items.length} item(s).`);

  // Show what will be processed in which order
  const invalidIndices = new Set(validateBatchItems(items).map((ve) => ve.index));
  const groups = groupByType(items.filter((_, index) => !invalidIndices.has(index)));
  const activeGroups: string[] = [];
  for (const type of PROCESSING_ORDER) {
    const count = groups.get(type)!.length;
    if (count > 0) {
      activeGroups.push(`${count} ${type}(s)`);
    }
  }
  if (activeGroups.length > 0) display.info(`Processing order: ${activeGroups.join(" -> ")}`);

  // Process
  const result = await processBatch(items, env, confirm, showOptions, allowLabels);

  // `process.exitCode`, not `process.exit()`: entities written before a failure
  // still need their ISR revalidation flushed at the end of the run (PSY-1691).
  if (result.totalErrors > 0) {
    process.exitCode = 1;
  }
}
