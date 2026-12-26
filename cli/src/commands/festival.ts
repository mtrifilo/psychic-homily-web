import { APIClient, APIError } from "../lib/api";
import type { EnvironmentConfig } from "../lib/types";
import * as display from "../lib/display";
import { green, yellow, gray, dim, cyan } from "../lib/ansi";
import { similarityScore } from "../lib/duplicates";
import {
  BILLING_TIER_VOCABULARY,
  isValidBillingTier,
  lineupEntryPath,
  onDay,
  type LineupEntry,
  isCalendarDate,
  lineupDayProblem,
} from "../lib/festivalLineup";
import { findOrCreateAct, isPlaceholderArtistName } from "../lib/placeholderArtists";

/** Festival artist entry from the input JSON. */
export interface FestivalArtistInput {
  name: string;
  billing_tier?: string;
  position?: number;
  day_date?: string;
  stage?: string;
  set_time?: string;
}

/** Result of linking a single artist. */
export interface ArtistLinkResult {
  name: string;
  action: "linked" | "already_linked" | "not_found" | "error";
  artistId?: number;
  error?: string;
}

/** Result of unlinking a single artist. */
export interface ArtistUnlinkResult {
  name: string;
  action: "unlinked" | "not_found" | "error";
  artistId?: number;
  error?: string;
}


/**
 * Resolve an artist name to an ID via GET /artists/search.
 * Returns the best match's ID and confidence score, or null if not found.
 */
export async function resolveArtistId(
  client: APIClient,
  name: string,
): Promise<{ id: number; name: string; confidence: number } | null> {
  try {
    const result = await client.get<{
      artists: Array<{ id: number; name: string; slug: string }>;
    }>("/artists/search", { q: name });

    if (!result.artists?.length) return null;

    // Look for exact match first (case-insensitive)
    const exact = result.artists.find(
      (a) => a.name.toLowerCase() === name.toLowerCase(),
    );
    if (exact) return { id: exact.id, name: exact.name, confidence: 1.0 };

    // Find best match by similarity score, require >= 0.7
    const scored = result.artists
      .map((a) => ({ ...a, score: similarityScore(name, a.name) }))
      .filter((a) => a.score >= 0.7)
      .sort((a, b) => b.score - a.score);

    if (scored.length > 0) {
      return { id: scored[0].id, name: scored[0].name, confidence: scored[0].score };
    }

    return null;
  } catch {
    return null;
  }
}

/**
 * Resolve a festival slug or numeric ID to a festival object via the API.
 * Returns { id, name, slug, lineup_order } or null if not found.
 */
export async function resolveFestival(
  client: APIClient,
  festivalRef: string,
): Promise<{ id: number; name: string; slug: string; lineup_order?: string } | null> {
  try {
    const result = await client.get<{
      id: number;
      name: string;
      slug: string;
      lineup_order?: string;
    }>(`/festivals/${festivalRef}`);

    if (result?.id) {
      return {
        id: result.id,
        name: result.name,
        slug: result.slug,
        lineup_order: result.lineup_order,
      };
    }
    return null;
  } catch {
    return null;
  }
}

/**
 * The festival's lineup rows, one per artist per day. Throws when the read
 * fails: a caller that took a failed read for an empty lineup would skip the
 * removals it was asked for.
 */
export async function getFestivalArtists(
  client: APIClient,
  festivalId: number,
): Promise<LineupEntry[]> {
  const result = await client.get<{ artists: LineupEntry[] }>(
    `/festivals/${festivalId}/artists`,
  );
  return result.artists || [];
}

/**
 * Link a single artist to a festival. Returns the link result.
 */
async function linkSingleArtist(
  client: APIClient,
  festivalId: number,
  artist: FestivalArtistInput,
  resolved: { id: number; name: string; confidence: number },
): Promise<ArtistLinkResult> {
  try {
    const body: Record<string, unknown> = {
      artist_id: resolved.id,
    };
    if (artist.billing_tier) body.billing_tier = artist.billing_tier;
    if (artist.position !== undefined) body.position = artist.position;
    if (artist.day_date) body.day_date = artist.day_date;
    if (artist.stage) body.stage = artist.stage;
    if (artist.set_time) body.set_time = artist.set_time;

    await client.post(`/festivals/${festivalId}/artists`, body);
    const confidenceStr = resolved.confidence < 1.0
      ? ` (${(resolved.confidence * 100).toFixed(0)}% match)`
      : "";
    display.success(
      `  Linked artist "${resolved.name}" (ID: ${resolved.id})${confidenceStr}${artist.billing_tier ? ` as ${artist.billing_tier}` : ""}${onDay(artist.day_date)}`,
    );
    return {
      name: artist.name,
      action: "linked",
      artistId: resolved.id,
    };
  } catch (err) {
    if (err instanceof APIError && err.status === 409) {
      display.info(
        `  Already linked: "${resolved.name}" (ID: ${resolved.id})${onDay(artist.day_date)}: ${err.message}`,
      );
      return {
        name: artist.name,
        action: "already_linked",
        artistId: resolved.id,
      };
    }
    const message = err instanceof Error ? err.message : "Unknown error";
    display.error(
      `  Failed to link artist "${resolved.name}": ${message}`,
    );
    return {
      name: artist.name,
      action: "error",
      artistId: resolved.id,
      error: message,
    };
  }
}

/**
 * Parse JSON input for artist entries.
 * Accepts a JSON array of FestivalArtistInput objects.
 */
export function parseArtistInput(jsonStr: string): FestivalArtistInput[] {
  const parsed = JSON.parse(jsonStr);

  if (Array.isArray(parsed)) {
    return parsed;
  }

  // Single object — wrap in array
  return [parsed];
}

/**
 * Link artists to an existing festival.
 *
 * @param festivalRef - Festival slug or numeric ID
 * @param artists - Array of artist inputs to link
 * @param env - API environment config
 * @param options - Options: confirm (execute), replace (clear existing first)
 * @returns Array of link results
 */
export async function linkArtistsToFestival(
  festivalRef: string,
  artists: FestivalArtistInput[],
  env: EnvironmentConfig,
  options: { confirm: boolean; replace: boolean },
): Promise<ArtistLinkResult[]> {
  const client = new APIClient(env);
  const results: ArtistLinkResult[] = [];

  // --- Step 1: Resolve festival ---
  display.header("Resolving festival...");
  const festival = await resolveFestival(client, festivalRef);
  if (!festival) {
    display.error(`Festival "${festivalRef}" not found.`);
    return [];
  }
  display.success(`Found festival: "${festival.name}" (ID: ${festival.id}, slug: ${festival.slug})`);

  // --- Step 2: Validate billing tiers and days ---
  const dayProblem = lineupDayProblem(artists);
  if (dayProblem) {
    display.error(dayProblem);
    return [{ name: festival.name, action: "error", error: dayProblem }];
  }

  for (const artist of artists) {
    if (artist.billing_tier && !isValidBillingTier(artist.billing_tier)) {
      display.error(
        `Artist "${artist.name}" has invalid billing_tier "${artist.billing_tier}". ` +
          `Must be one of: ${BILLING_TIER_VOCABULARY.join(", ")}`,
      );
      return [];
    }
  }

  // --- Step 3: Resolve artist names ---
  display.header("Resolving artists...");
  const resolutions: Array<{
    input: FestivalArtistInput;
    resolved: { id: number; name: string; confidence: number } | null;
  }> = [];

  for (const artist of artists) {
    const match = await resolveArtistId(client, artist.name);
    resolutions.push({ input: artist, resolved: match });
  }

  // Two spellings can resolve to one artist, which the check by name misses.
  const resolvedDayProblem = lineupDayProblem(
    resolutions.flatMap((r) =>
      r.resolved ? [{ name: r.resolved.name, day_date: r.input.day_date }] : [],
    ),
  );
  if (resolvedDayProblem) {
    display.error(resolvedDayProblem);
    return [{ name: festival.name, action: "error", error: resolvedDayProblem }];
  }

  // --- Step 4: Get existing artists (for replace mode preview) ---
  let existingArtists: LineupEntry[] = [];
  if (options.replace) {
    try {
      existingArtists = await getFestivalArtists(client, festival.id);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Unknown error";
      display.error(`Failed to read the existing lineup, nothing changed: ${message}`);
      return [{ name: festival.name, action: "error", error: message }];
    }
  }

  // --- Step 5: Preview ---
  display.header("Preview");

  if (options.replace && existingArtists.length > 0) {
    display.info(
      `${yellow("REPLACE")} Will remove ${existingArtists.length} existing lineup entries first:`,
    );
    for (const ea of existingArtists) {
      display.info(`    ${dim("UNLINK")} "${ea.artist_name}" (ID: ${ea.artist_id})${onDay(ea.day_date)}`);
    }
    display.info("");
  }

  let linkCount = 0;
  let createCount = 0;
  let notFoundCount = 0;

  for (const r of resolutions) {
    if (r.resolved) {
      const conf = `${(r.resolved.confidence * 100).toFixed(0)}%`;
      const matchLabel = r.resolved.confidence >= 1.0
        ? green(`EXACT -> "${r.resolved.name}" (ID: ${r.resolved.id})`)
        : yellow(`FUZZY ${conf} -> "${r.resolved.name}" (ID: ${r.resolved.id})`);
      const tierLabel = r.input.billing_tier ? ` [${r.input.billing_tier}]` : "";
      display.info(`  ${green("LINK")} ${r.input.name} ${matchLabel}${tierLabel}${onDay(r.input.day_date)}`);
      linkCount++;
    } else if (isPlaceholderArtistName(r.input.name)) {
      display.info(`  ${green("CREATE")} ${r.input.name} for the lineup${onDay(r.input.day_date)}`);
      createCount++;
    } else {
      display.warn(`  ${r.input.name} — not found in database`);
      notFoundCount++;
    }
  }

  display.info("");
  const parts: string[] = [];
  if (linkCount > 0) parts.push(green(`${linkCount} to link`));
  if (createCount > 0) parts.push(green(`${createCount} to create and link`));
  if (notFoundCount > 0) parts.push(yellow(`${notFoundCount} not found`));
  display.info(`Summary: ${parts.join(", ")}`);

  // The API appends an act with no position without reading its set time. A
  // replace relinks the whole lineup in input order, so nothing is misplaced.
  if (
    festival.lineup_order === "set_time" &&
    !options.replace &&
    resolutions.some((r) => r.resolved && r.input.position === undefined)
  ) {
    display.warn(
      `"${festival.name}" is ordered by set time: an act with no position goes after ` +
        "the current last act. Give each act the position its set time needs.",
    );
  }

  // --- Step 6: Execute (if --confirm) ---
  if (!options.confirm) {
    display.warn("Dry run. Pass --confirm to execute.");
    return [];
  }

  // Replace: remove all existing artists first
  if (options.replace && existingArtists.length > 0) {
    display.header("Removing existing artists...");
    for (const ea of existingArtists) {
      try {
        await client.delete(lineupEntryPath(festival.id, ea.id));
        display.success(`  Removed "${ea.artist_name}" (ID: ${ea.artist_id})${onDay(ea.day_date)}`);
      } catch (err) {
        const message = err instanceof Error ? err.message : "Unknown error";
        display.error(`  Failed to remove "${ea.artist_name}"${onDay(ea.day_date)}: ${message}`);
        results.push({
          name: ea.artist_name,
          action: "error",
          artistId: ea.artist_id,
          error: message,
        });
      }
    }
    // Linking now would put the new days beside the ones that should be gone.
    if (results.length > 0) {
      display.error("Not linking: some existing entries could not be removed. Run the command again.");
      return results;
    }
  }

  // Link new artists
  display.header("Linking artists...");
  for (const r of resolutions) {
    if (!r.resolved && isPlaceholderArtistName(r.input.name)) {
      try {
        // Looks it up again first: an earlier entry may have created it.
        r.resolved = await findOrCreateAct(client, r.input.name, resolveArtistId);
      } catch (err) {
        const message = err instanceof Error ? err.message : "Unknown error";
        display.error(`  Failed to create "${r.input.name}": ${message}`);
        results.push({ name: r.input.name, action: "error", error: message });
        continue;
      }
    }
    if (!r.resolved) {
      display.warn(`  Artist "${r.input.name}" not found — skipping`);
      results.push({
        name: r.input.name,
        action: "not_found",
      });
      continue;
    }

    const linkResult = await linkSingleArtist(client, festival.id, r.input, r.resolved);
    results.push(linkResult);
  }

  // --- Step 7: Final report ---
  display.header("Results");
  const linked = results.filter((r) => r.action === "linked").length;
  const alreadyLinked = results.filter((r) => r.action === "already_linked").length;
  const notFound = results.filter((r) => r.action === "not_found").length;
  const errors = results.filter((r) => r.action === "error").length;

  const reportParts: string[] = [];
  if (linked > 0) reportParts.push(green(`${linked} linked`));
  if (alreadyLinked > 0) reportParts.push(gray(`${alreadyLinked} already linked`));
  if (notFound > 0) reportParts.push(yellow(`${notFound} not found`));
  if (errors > 0) reportParts.push(`${errors} error(s)`);
  display.info(`Summary: ${reportParts.join(", ")}`);

  return results;
}

/**
 * Unlink a single artist from a festival: every day they played, or only `day`.
 *
 * @param festivalRef - Festival slug or numeric ID
 * @param artistRef - Artist name or numeric ID
 * @param env - API environment config
 * @param confirm - Whether to execute (default: dry-run)
 * @param day - Remove only the entry for this day (YYYY-MM-DD)
 * @returns The unlink result
 */
export async function unlinkArtistFromFestival(
  festivalRef: string,
  artistRef: string,
  env: EnvironmentConfig,
  confirm: boolean,
  day?: string,
): Promise<ArtistUnlinkResult> {
  // An empty --day (an unset shell variable) must not read as "every day".
  if (day !== undefined && !isCalendarDate(day)) {
    const message = `--day must be YYYY-MM-DD, got "${day}"`;
    display.error(message);
    return { name: artistRef, action: "error", error: message };
  }

  const client = new APIClient(env);

  // --- Step 1: Resolve festival ---
  display.header("Resolving festival...");
  const festival = await resolveFestival(client, festivalRef);
  if (!festival) {
    display.error(`Festival "${festivalRef}" not found.`);
    return { name: artistRef, action: "not_found" };
  }
  display.success(`Found festival: "${festival.name}" (ID: ${festival.id}, slug: ${festival.slug})`);

  // --- Step 2: Resolve artist ---
  display.header("Resolving artist...");
  let artistId: number;
  let artistName: string;

  // Check if it's a numeric ID
  const numericId = parseInt(artistRef, 10);
  if (!isNaN(numericId) && String(numericId) === artistRef) {
    artistId = numericId;
    artistName = `ID:${numericId}`;
    display.info(`Using artist ID: ${numericId}`);
  } else {
    // Resolve by name
    const resolved = await resolveArtistId(client, artistRef);
    if (!resolved) {
      display.error(`Artist "${artistRef}" not found in database.`);
      return { name: artistRef, action: "not_found" };
    }
    artistId = resolved.id;
    artistName = resolved.name;
    const confidenceStr = resolved.confidence < 1.0
      ? ` (${(resolved.confidence * 100).toFixed(0)}% match)`
      : "";
    display.success(`Found artist: "${resolved.name}" (ID: ${resolved.id})${confidenceStr}`);
  }

  // --- Step 3: Find the artist's lineup rows and preview ---
  let entries: LineupEntry[];
  try {
    entries = (await getFestivalArtists(client, festival.id)).filter(
      (e) => e.artist_id === artistId && (day === undefined || e.day_date === day),
    );
  } catch (err) {
    const message = err instanceof Error ? err.message : "Unknown error";
    display.error(`Failed to read the lineup: ${message}`);
    return { name: artistRef, action: "error", artistId, error: message };
  }
  if (entries.length === 0) {
    display.warn(`Artist "${artistName}" is not linked to "${festival.name}"${onDay(day)}`);
    return { name: artistRef, action: "not_found", artistId };
  }

  display.header("Preview");
  for (const entry of entries) {
    display.info(
      `Will unlink "${artistName}" (ID: ${artistId}) from "${festival.name}"${onDay(entry.day_date)}`,
    );
  }

  if (!confirm) {
    display.warn("Dry run. Pass --confirm to execute.");
    return { name: artistRef, action: "unlinked", artistId };
  }

  // --- Step 4: Execute ---
  display.header("Unlinking artist...");
  try {
    for (const entry of entries) {
      await client.delete(lineupEntryPath(festival.id, entry.id));
      display.success(
        `Unlinked "${artistName}" (ID: ${artistId}) from "${festival.name}"${onDay(entry.day_date)}`,
      );
    }
    return { name: artistRef, action: "unlinked", artistId };
  } catch (err) {
    // A 404 here is an error too: the lineup listed this row a moment ago, so
    // either someone else just removed it or the API predates this path.
    const message = err instanceof Error ? err.message : "Unknown error";
    display.error(`Failed to unlink: ${message}`);
    return { name: artistRef, action: "error", artistId, error: message };
  }
}

/**
 * Entry point for `ph festival link-artists`.
 */
export async function runFestivalLinkArtists(
  festivalRef: string,
  json: string | undefined,
  env: EnvironmentConfig,
  options: { confirm?: boolean; replace?: boolean; file?: string },
): Promise<void> {
  let jsonStr = json;

  // Read from file if --file provided
  if (options.file) {
    try {
      const file = Bun.file(options.file);
      jsonStr = await file.text();
    } catch (err) {
      display.error(
        `Failed to read file "${options.file}": ${err instanceof Error ? err.message : "unknown error"}`,
      );
      process.exit(1);
    }
  }

  // Read from stdin if no JSON argument and no file
  if (!jsonStr) {
    const chunks: string[] = [];
    const reader = process.stdin;
    reader.resume();
    reader.setEncoding("utf-8");

    jsonStr = await new Promise<string>((resolve, reject) => {
      reader.on("data", (chunk: string) => chunks.push(chunk));
      reader.on("end", () => resolve(chunks.join("")));
      reader.on("error", reject);
    });
  }

  if (!jsonStr?.trim()) {
    display.error(
      "No JSON provided. Pass as argument, use --file, or pipe to stdin.",
    );
    process.exit(1);
  }

  let artists: FestivalArtistInput[];
  try {
    artists = parseArtistInput(jsonStr);
  } catch (err) {
    display.error(
      `Invalid JSON: ${err instanceof Error ? err.message : "parse error"}`,
    );
    process.exit(1);
  }

  if (artists.length === 0) {
    display.warn("Empty array — nothing to link.");
    return;
  }

  display.info(`Processing ${artists.length} artist(s)...`);

  const results = await linkArtistsToFestival(festivalRef, artists, env, {
    confirm: !!options.confirm,
    replace: !!options.replace,
  });

  // `process.exitCode`, not `process.exit()`: writes made before a failure
  // still need their ISR revalidation flushed at end of run (PSY-1691).
  const hasErrors = results.some((r) => r.action === "error");
  if (hasErrors) {
    process.exitCode = 1;
  }
}

/**
 * Entry point for `ph festival unlink-artist`.
 */
export async function runFestivalUnlinkArtist(
  festivalRef: string,
  artistRef: string,
  env: EnvironmentConfig,
  confirm: boolean,
  day?: string,
): Promise<void> {
  const result = await unlinkArtistFromFestival(
    festivalRef,
    artistRef,
    env,
    confirm,
    day,
  );

  // `process.exitCode`, not `process.exit()`: see runFestivalLinkArtists.
  if (result.action === "error") {
    process.exitCode = 1;
  }
}
