import { APIClient, APIError } from "../lib/api";
import type { EnvironmentConfig } from "../lib/types";
import * as display from "../lib/display";
import { green, yellow, gray, dim, cyan } from "../lib/ansi";
import { similarityScore } from "../lib/duplicates";
import { LookupError, lookup, lookupFailure } from "../lib/lookup";
import {
  BILLING_TIER_VOCABULARY,
  isValidBillingTier,
  lineupEntryPath,
  isRowOfAct,
  onDay,
  type LineupEntry,
  type FestivalArtistInput,
  isCalendarDate,
  lineupInputProblem,
  lineupEntryBody,
  lineupEntryRef,
  outsideDatesWarning,
  textOnlyLabel,
} from "../lib/festivalLineup";
import { actMark, carryActMarks, planActMarks, storedSourceKept, type ActEntry, type CancelledDay } from "../lib/festivalCancellations";
import { isPlaceholderArtistName, placeholderCreator } from "../lib/placeholderArtists";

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
 * Throws a LookupError when the search fails.
 */
export async function resolveArtistId(
  client: APIClient,
  name: string,
): Promise<{ id: number; name: string; confidence: number } | null> {
  return lookup(`artist "${name}"`, async () => {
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
  });
}

export interface ResolvedFestival {
  id: number;
  name: string;
  slug: string;
  lineup_order?: string;
  start_date?: string;
  end_date?: string;
  series_slug?: string;
  edition_year?: number;
  status?: string;
  cancelled_source_url?: string | null;
  /** Undefined when the API does not know cancellations. */
  cancelled_days?: CancelledDay[];
}

/**
 * Resolve a festival slug or numeric ID to a festival object via the API.
 * Returns null if not found. Throws a LookupError on any failure but a 404.
 */
export async function resolveFestival(
  client: APIClient,
  festivalRef: string,
): Promise<ResolvedFestival | null> {
  try {
    const result = await client.get<ResolvedFestival>(`/festivals/${festivalRef}`);

    if (result?.id) {
      return {
        id: result.id,
        name: result.name,
        slug: result.slug,
        lineup_order: result.lineup_order,
        start_date: result.start_date,
        end_date: result.end_date,
        series_slug: result.series_slug,
        edition_year: result.edition_year,
        status: result.status,
        cancelled_source_url: result.cancelled_source_url,
        cancelled_days: result.cancelled_days,
      };
    }
    return null;
  } catch (err) {
    if (err instanceof APIError && err.status === 404) return null;
    throw new LookupError(`festival "${festivalRef}"`, err);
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
 * Marks an act that is already in the lineup as the input says, on the row for
 * the input's day. A row that has a mark keeps it, whatever its source. For an
 * entry that `planActMarks` found no problem with. Throws when no row is for
 * that day.
 */
export async function markListedAct(
  client: APIClient,
  festivalId: number,
  artist: FestivalArtistInput,
  artistId: number | undefined,
): Promise<void> {
  const source = artist.cancelled_source_url;
  if (!source) return;
  const row = (await getFestivalArtists(client, festivalId)).find(
    (entry) => isRowOfAct(entry, artistId, artist.name) && (entry.day_date ?? "") === (artist.day_date ?? ""),
  );
  if (!row) throw new Error("not marked cancelled: the lineup lists this act by day, so its entry needs a day_date");
  if (row.cancelled_source_url) return;
  await client.put(lineupEntryPath(festivalId, row.id), { cancelled_source_url: source.trim() });
  display.success(`  Marked cancelled: ${actMark(row.artist_name, row.day_date, source)}`);
}

/**
 * Says that a failed replace may have removed an act's stored mark. The next
 * run cannot carry over a mark that is gone, so the input has to state it.
 */
function warnMarkLost(name: string, dayDate: string | null | undefined, source: string | null | undefined): void {
  display.warn(
    `  May no longer be marked cancelled: ${actMark(name, dayDate, source)}. ` +
      "Give its entry this cancelled_source_url before you run the command again.",
  );
}

/**
 * Add one act to a festival lineup: `resolved`, or the input's name as text
 * when it is a text-only act. Returns the link result.
 */
async function linkSingleArtist(
  client: APIClient,
  festivalId: number,
  artist: FestivalArtistInput,
  resolved: { id: number; name: string; confidence: number } | null,
): Promise<ArtistLinkResult> {
  const label = resolved
    ? `artist "${resolved.name}" (ID: ${resolved.id})`
    : `"${artist.name}" (${textOnlyLabel(artist)})`;
  const result = { name: artist.name, artistId: resolved?.id };
  try {
    await client.post(
      `/festivals/${festivalId}/artists`,
      lineupEntryBody(artist, resolved?.id, artist.position),
    );
    const confidenceStr = resolved && resolved.confidence < 1.0
      ? ` (${(resolved.confidence * 100).toFixed(0)}% match)`
      : "";
    display.success(
      `  ${resolved ? "Linked" : "Listed"} ${label}${confidenceStr}${artist.billing_tier ? ` as ${artist.billing_tier}` : ""}${onDay(artist.day_date)}`,
    );
    return { ...result, action: "linked" };
  } catch (err) {
    if (err instanceof APIError && err.status === 409) {
      display.info(
        `  Already in the lineup: ${label}${onDay(artist.day_date)}: ${err.message}`,
      );
      try {
        await markListedAct(client, festivalId, artist, resolved?.id);
        return { ...result, action: "already_linked" };
      } catch (markErr) {
        err = markErr;
      }
    }
    const message = err instanceof Error ? err.message : "Unknown error";
    display.error(`  Failed to add ${label}: ${message}`);
    return { ...result, action: "error", error: message };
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
 * @returns Array of link results; a dry run returns only errors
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
  let festival: Awaited<ReturnType<typeof resolveFestival>>;
  try {
    festival = await resolveFestival(client, festivalRef);
  } catch (err) {
    const message = lookupFailure(err);
    display.error(message);
    return [{ name: festivalRef, action: "error", error: message }];
  }
  if (!festival) {
    const message = `Festival "${festivalRef}" not found.`;
    display.error(message);
    return [{ name: festivalRef, action: "error", error: message }];
  }
  display.success(`Found festival: "${festival.name}" (ID: ${festival.id}, slug: ${festival.slug})`);

  // --- Step 2: Validate the entries and their billing tiers ---
  const lineupProblem = lineupInputProblem(artists);
  if (lineupProblem) {
    display.error(lineupProblem);
    return [{ name: festival.name, action: "error", error: lineupProblem }];
  }

  for (const artist of artists) {
    if (artist.billing_tier && !isValidBillingTier(artist.billing_tier)) {
      const message =
        `Artist "${artist.name}" has invalid billing_tier "${artist.billing_tier}". ` +
        `Must be one of: ${BILLING_TIER_VOCABULARY.join(", ")}`;
      display.error(message);
      return [{ name: artist.name, action: "error", error: message }];
    }
  }

  // --- Step 3: Resolve artist names ---
  display.header("Resolving artists...");
  const resolutions: ActEntry[] = [];

  for (const artist of artists) {
    try {
      const match = artist.text_only ? null : await resolveArtistId(client, artist.name);
      resolutions.push({ input: artist, resolved: match });
    } catch (err) {
      const message = lookupFailure(err);
      display.error(message);
      results.push({ name: artist.name, action: "error", error: message });
    }
  }
  // Without these acts a replace would take them off the lineup, and a link
  // would leave them to be appended after acts they come before.
  if (results.length > 0) {
    display.error(`${results.length} artist lookup(s) failed, nothing changed. Run the command again.`);
    return results;
  }

  // Two spellings can resolve to one artist, which the check by name misses.
  const resolvedDayProblem = lineupInputProblem(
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
  let superseded: LineupEntry[] = [];
  if (options.replace) {
    try {
      existingArtists = await getFestivalArtists(client, festival.id);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Unknown error";
      display.error(`Failed to read the existing lineup, nothing changed: ${message}`);
      return [{ name: festival.name, action: "error", error: message }];
    }
    // An API that knows text-only acts and cancelled marks has the field on
    // every row. One that does not would refuse them only after the old lineup
    // is gone.
    const unsupported =
      artists.some((a) => a.text_only) && existingArtists.some((e) => e.text_only === undefined)
        ? "text-only acts"
        : artists.some((a) => a.cancelled_source_url) &&
            existingArtists.some((e) => e.cancelled_source_url === undefined)
          ? "cancelled marks"
          : null;
    if (unsupported) {
      const message = `this API does not support ${unsupported} yet, nothing changed`;
      display.error(message);
      return [{ name: festival.name, action: "error", error: message }];
    }

    const { homeless, superseded: replaced } = carryActMarks(existingArtists, resolutions);
    superseded = replaced;
    if (homeless.length > 0) {
      const marks = homeless.map((e) => actMark(e.artist_name, e.day_date, e.cancelled_source_url));
      const message =
        "the new lineup has no entry for these acts marked cancelled, nothing changed. " +
        `List each with the same day, or remove its mark with "ph festival uncancel": ${marks.join("; ")}`;
      display.error(message);
      return [{ name: festival.name, action: "error", error: message }];
    }
  }

  let lineupNow: LineupEntry[] = [];
  if (!options.replace && artists.some((a) => a.cancelled_source_url)) {
    try {
      lineupNow = await getFestivalArtists(client, festival.id);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Unknown error";
      display.error(`Failed to read the existing lineup, nothing changed: ${message}`);
      return [{ name: festival.name, action: "error", error: message }];
    }
  }
  const marks = planActMarks(resolutions, lineupNow);
  const markProblems = [...marks.problems, ...marks.notFound.map((mark) => `${mark}: no artist of that name`)];
  if (markProblems.length > 0) {
    const message = `cannot be marked cancelled, nothing changed: ${markProblems.join("; ")}`;
    display.error(message);
    return [{ name: festival.name, action: "error", error: message }];
  }

  // --- Step 5: Preview ---
  display.header("Preview");

  if (options.replace && existingArtists.length > 0) {
    display.info(
      `${yellow("REPLACE")} Will remove ${existingArtists.length} existing lineup entries first:`,
    );
    for (const ea of existingArtists) {
      display.info(`    ${dim("UNLINK")} "${ea.artist_name}"${lineupEntryRef(ea)}${onDay(ea.day_date)}`);
    }
    display.info("");
  }

  let linkCount = 0;
  let createCount = 0;
  let notFoundCount = 0;

  for (const r of resolutions) {
    const tierLabel = r.input.billing_tier ? ` [${r.input.billing_tier}]` : "";
    if (r.input.text_only) {
      display.info(`  ${green("LIST")} ${r.input.name} ${cyan(textOnlyLabel(r.input))}${tierLabel}${onDay(r.input.day_date)}`);
      linkCount++;
    } else if (r.resolved) {
      const conf = `${(r.resolved.confidence * 100).toFixed(0)}%`;
      const matchLabel = r.resolved.confidence >= 1.0
        ? green(`EXACT -> "${r.resolved.name}" (ID: ${r.resolved.id})`)
        : yellow(`FUZZY ${conf} -> "${r.resolved.name}" (ID: ${r.resolved.id})`);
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

  if (marks.add.length > 0) {
    display.info(`${yellow("CANCELLED")} ${marks.add.length} marked cancelled:`);
    for (const mark of marks.add) display.info(`    ${mark}`);
  }
  resolutions.forEach(({ input, carriedMark }, i) => {
    const stated = artists[i].cancelled_source_url?.trim();
    if (carriedMark && stated && stated !== input.cancelled_source_url) {
      marks.kept.push(storedSourceKept(actMark(input.name, input.day_date, input.cancelled_source_url)));
    }
  });
  for (const note of marks.kept) display.warn(note);
  for (const row of superseded) {
    display.warn(
      "The days this input marks replace a stored mark with no day: " +
        actMark(row.artist_name, null, row.cancelled_source_url),
    );
  }

  const dayWarning = outsideDatesWarning(festival, artists);
  if (dayWarning) display.warn(dayWarning);

  if (festival.lineup_order === "set_time") {
    const placedByApi = resolutions
      .filter((r) => (r.resolved || r.input.text_only) && r.input.position === undefined)
      .map((r) => r.input);
    // A replace that gives no set times keeps its input order, so nothing in it
    // is misplaced.
    const untimed = placedByApi.filter((a) => !a.set_time);
    if (untimed.length > 0 && (!options.replace || resolutions.some((r) => r.input.set_time))) {
      display.warn(
        `"${festival.name}" is ordered by set time: an act with no set_time and no ` +
          `position is listed last: ${untimed.map((a) => a.name).join(", ")}`,
      );
    }
    const undated = placedByApi.filter((a) => a.set_time && !a.day_date);
    if (undated.length > 0 && festival.start_date !== festival.end_date) {
      display.warn(
        `"${festival.name}" lasts several days: acts with a set_time and no day_date are ` +
          `listed together after the dated acts: ${undated.map((a) => a.name).join(", ")}`,
      );
    }
  }

  // --- Step 6: Execute (if --confirm) ---
  if (!options.confirm) {
    display.warn("Dry run. Pass --confirm to execute.");
    return [];
  }

  // Replace: remove all existing artists first
  if (options.replace && existingArtists.length > 0) {
    display.header("Removing existing artists...");
    const removedMarks: LineupEntry[] = [];
    for (const ea of existingArtists) {
      try {
        // Before the answer: a removal whose answer was lost may be applied.
        if (ea.cancelled_source_url) removedMarks.push(ea);
        await client.delete(lineupEntryPath(festival.id, ea.id));
        display.success(`  Removed "${ea.artist_name}"${lineupEntryRef(ea)}${onDay(ea.day_date)}`);
      } catch (err) {
        const message = err instanceof Error ? err.message : "Unknown error";
        display.error(`  Failed to remove "${ea.artist_name}"${onDay(ea.day_date)}: ${message}`);
        results.push({
          name: ea.artist_name,
          action: "error",
          artistId: ea.artist_id ?? undefined,
          error: message,
        });
      }
    }
    // Linking now would put the new days beside the ones that should be gone.
    if (results.length > 0) {
      for (const row of removedMarks) warnMarkLost(row.artist_name, row.day_date, row.cancelled_source_url);
      display.error("Not linking: some existing entries could not be removed. Run the command again.");
      return results;
    }
  }

  // Link new artists
  display.header("Linking artists...");
  const createPlaceholder = placeholderCreator(client, resolveArtistId);
  for (const r of resolutions) {
    if (!r.resolved && !r.input.text_only && isPlaceholderArtistName(r.input.name)) {
      try {
        r.resolved = await createPlaceholder(r.input.name);
      } catch (err) {
        const message = err instanceof Error ? err.message : "Unknown error";
        display.error(`  Failed to create "${r.input.name}": ${message}`);
        results.push({ name: r.input.name, action: "error", error: message });
        continue;
      }
    }
    if (!r.resolved && !r.input.text_only) {
      display.warn(`  Artist "${r.input.name}" not found — skipping`);
      results.push({
        name: r.input.name,
        action: "not_found",
      });
      continue;
    }

    const linkResult = await linkSingleArtist(client, festival.id, r.input, r.resolved);
    if (linkResult.action === "error" && r.carriedMark) {
      warnMarkLost(r.resolved?.name ?? r.input.name, r.input.day_date, r.input.cancelled_source_url);
    }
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
 * Remove one act from a festival lineup: every day they played, or only `day`.
 *
 * A name picks a text-only act when the lineup lists one by exactly that name
 * (whatever the case) and no linked artist has it, or none has it on `day`, so a
 * near match in the artist search never removes someone else in its place.
 *
 * @param festivalRef - Festival slug or numeric ID
 * @param artistRef - Artist name or numeric ID, or a text-only act's name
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
  let festival: Awaited<ReturnType<typeof resolveFestival>>;
  try {
    festival = await resolveFestival(client, festivalRef);
  } catch (err) {
    const message = lookupFailure(err);
    display.error(message);
    return { name: artistRef, action: "error", error: message };
  }
  if (!festival) {
    const message = `Festival "${festivalRef}" not found.`;
    display.error(message);
    return { name: artistRef, action: "error", error: message };
  }
  display.success(`Found festival: "${festival.name}" (ID: ${festival.id}, slug: ${festival.slug})`);

  // --- Step 2: Resolve artist ---
  display.header("Resolving artist...");
  let resolved: { id: number; name: string; confidence: number } | null;
  const numericId = parseInt(artistRef, 10);
  const byId = !isNaN(numericId) && String(numericId) === artistRef;
  if (byId) {
    resolved = { id: numericId, name: `ID:${numericId}`, confidence: 1.0 };
    display.info(`Using artist ID: ${numericId}`);
  } else {
    try {
      resolved = await resolveArtistId(client, artistRef);
    } catch (err) {
      const message = lookupFailure(err);
      display.error(message);
      return { name: artistRef, action: "error", error: message };
    }
  }

  // --- Step 3: Find the act's lineup rows and preview ---
  let lineup: LineupEntry[];
  try {
    lineup = await getFestivalArtists(client, festival.id);
  } catch (err) {
    const message = err instanceof Error ? err.message : "Unknown error";
    display.error(`Failed to read the lineup: ${message}`);
    return { name: artistRef, action: "error", artistId: resolved?.id, error: message };
  }

  const wanted = artistRef.trim().toLowerCase();
  const isOnDay = (e: LineupEntry) => day === undefined || e.day_date === day;
  const namedAnyDay = byId ? [] : lineup.filter((e) => e.artist_name.toLowerCase() === wanted);
  const named = namedAnyDay.filter(isOnDay);
  // With nothing of that name on `day`, the name still says who was meant: a
  // text-only act is then not found, rather than swapped for a near match.
  const meant = named.length > 0 ? named : namedAnyDay;
  const textOnly = meant.length > 0 && meant.every((e) => e.artist_id === null);

  let artistId: number | undefined;
  let label: string;
  let entries: LineupEntry[];
  if (textOnly) {
    label = `"${meant[0].artist_name}" (text only)`;
    entries = named;
  } else if (resolved) {
    const { id, name, confidence } = resolved;
    artistId = id;
    label = `"${name}" (ID: ${id})`;
    entries = lineup.filter((e) => e.artist_id === id && isOnDay(e));
    if (!byId) {
      const confidenceStr = confidence < 1.0 ? ` (${(confidence * 100).toFixed(0)}% match)` : "";
      display.success(`Found artist: ${label}${confidenceStr}`);
    }
  } else {
    const message = `Artist "${artistRef}" not found in database, and no text-only act of that name in the lineup.`;
    display.error(message);
    return { name: artistRef, action: "error", error: message };
  }

  if (!textOnly && named.some((e) => e.artist_id === null)) {
    display.warn(
      `The lineup also has a text-only act named "${artistRef}", which stays. Run the command again to remove it.`,
    );
  }

  if (entries.length === 0) {
    display.warn(`${label} is not in the lineup of "${festival.name}"${onDay(day)}`);
    return { name: artistRef, action: "not_found", artistId };
  }

  display.header("Preview");
  for (const entry of entries) {
    display.info(`Will unlink ${label} from "${festival.name}"${onDay(entry.day_date)}`);
    if (entry.cancelled_source_url) {
      display.warn(
        `  Its cancelled mark goes too: ${actMark(entry.artist_name, entry.day_date, entry.cancelled_source_url)}. ` +
          "To list the act again as cancelled, give its new entry this cancelled_source_url.",
      );
    }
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
      display.success(`Unlinked ${label} from "${festival.name}"${onDay(entry.day_date)}`);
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
