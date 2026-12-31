import { APIClient, APIError } from "../lib/api";
import type { EnvironmentConfig } from "../lib/types";
import * as display from "../lib/display";
import { green, yellow, gray, dim } from "../lib/ansi";
import { resolveArtistId } from "./festival";
import { lookupFailure } from "../lib/lookup";
import {
  roundTrippableRole,
  isUnroundtrippableSetType,
  isValidSetType,
  SET_TYPE_VOCABULARY_CSV,
} from "../lib/setType";
import type { SetType } from "../lib/setType";
import { printable } from "../lib/radio";
import { nameKey } from "../lib/refresh/names";
import { isSettled, resolveSettledAct, settledActProblem } from "../lib/settledAct";
import type { TextOnlyMark } from "../lib/textActs";
import { isPlaceholderArtistName, placeholderCreator } from "../lib/placeholderArtists";

/** Show artist entry from the input JSON. */
export interface ShowArtistInput extends TextOnlyMark {
  name: string;
  is_headliner?: boolean;
  /** Curated bill role for this act. Overrides the command's --role flag. */
  set_type?: string;
  /** The stored artist this act is, or that it is to be created: see SettledAct. */
  id?: number;
  new?: boolean;
}

/**
 * One entry of the bill this command PUTs back.
 *
 * `set_type` is OPTIONAL and its absence is load-bearing: an absent key is the
 * only way to say "nobody has curated this act's slot". Sending `performer`
 * instead would publish a default as a curated fact.
 *
 * `is_headliner` is always present, and that is equally load-bearing on the way
 * out: an act that states NEITHER field is read as the headliner when it is
 * first on a bill where no act names one. Both subcommands rewrite the whole
 * bill, so dropping the flag would let a preserved act be re-inferred into a
 * slot nobody gave it.
 */
interface ShowArtistUpdate {
  id?: number;
  /** In place of an id, for an act the API is to create. */
  name?: string;
  is_headliner: boolean;
  set_type?: SetType;
}

/** Result of adding a single artist. */
export interface ArtistAddResult {
  name: string;
  action: "added" | "already_linked" | "not_found" | "error";
  artistId?: number;
  error?: string;
}

/** Result of removing a single artist. */
export interface ArtistRemoveResult {
  name: string;
  action: "removed" | "not_found" | "error";
  artistId?: number;
  error?: string;
}

/** Artist as returned in the show response. */
interface ShowArtistResponse {
  id: number;
  name: string;
  slug: string;
  is_headliner?: boolean | null;
  set_type?: string | null;
}

/** Minimal show response shape for our needs. */
interface ShowResponse {
  id: number;
  title: string;
  slug: string;
  artists: ShowArtistResponse[];
  ticket_url?: string | null;
  show_ticket_link?: boolean;
}

/**
 * Fetch a show by numeric ID.
 *
 * Null means the show is NOT THERE. Every other failure throws, because a 401,
 * a 429 or a dead connection answers a different question than "no such show",
 * and reporting them alike is how a run that wrote nothing exits 0.
 */
export async function getShow(
  client: APIClient,
  showId: string,
): Promise<ShowResponse | null> {
  try {
    const result = await client.get<ShowResponse>(`/shows/${showId}`);
    return result?.id ? result : null;
  } catch (err) {
    if (err instanceof APIError && err.status === 404) return null;
    throw err;
  }
}

/** How a failed show fetch reads to the operator. */
function showFetchMessage(showId: string, err: unknown): string {
  const detail = err instanceof Error ? err.message : "unknown error";
  return `Could not read show "${showId}": ${detail}`;
}

/**
 * Parse JSON input for show artist entries.
 * Accepts a JSON array of ShowArtistInput objects.
 */
export function parseShowArtistInput(jsonStr: string): ShowArtistInput[] {
  const parsed = JSON.parse(jsonStr);

  if (Array.isArray(parsed)) {
    return parsed;
  }

  // Single object — wrap in array
  return [parsed];
}

/**
 * The bill entry that re-states an act already on the show, unchanged.
 *
 * Both subcommands edit a bill by rewriting it whole, so every act they are not
 * touching has to be re-stated exactly or its curation is lost.
 */
function preserveBillEntry(existing: ShowArtistResponse): ShowArtistUpdate {
  const entry: ShowArtistUpdate = {
    id: existing.id,
    is_headliner: existing.is_headliner ?? false,
  };
  const role = roundTrippableRole(existing.set_type);
  if (role) entry.set_type = role;
  return entry;
}

/**
 * The role stated for an act being ADDED, or undefined when none was.
 *
 * The act's own `set_type` outranks the command's `--role`, which is a default
 * for the acts that state nothing. Undefined leaves the key off the payload
 * entirely: the act's slot is then unknown, which is a fact the API records as
 * such rather than a role it has to invent.
 *
 * The default does NOT reach an act that stated `is_headliner`, so a per-act
 * statement always outranks a command-level one. Deriving a role over that flag
 * would let `--role opener` demote an act the caller named the headliner.
 *
 * Returns a validated role, so the payload cannot carry a value the API would
 * refuse. An out-of-vocabulary role reads as unstated here; invalidRoleErrors
 * is what reports it, and it runs first.
 *
 * `performer` is a role an operator may state, unlike the `performer` READ off
 * a stored row, which is that row's slot being unknown (roundTrippableRole). The
 * two are asymmetric on purpose: stating it holds bill position out of the
 * API's headliner inference, which silence does not.
 */
function requestedRole(
  artist: ShowArtistInput,
  defaultRole?: string,
): SetType | undefined {
  const own = artist.set_type;
  if (own !== undefined && own.trim() !== "") {
    return isValidSetType(own) ? own : undefined;
  }
  if (artist.is_headliner !== undefined) return undefined;
  if (defaultRole === undefined || defaultRole.trim() === "") return undefined;
  return isValidSetType(defaultRole) ? defaultRole : undefined;
}

/**
 * Every stated role that the API would reject, as operator-facing messages.
 *
 * Checked before the first request rather than after: an invalid role names the
 * vocabulary here instead of arriving as a 422 body, and no partial bill is
 * written on the way to finding out.
 */
export function invalidRoleErrors(
  artists: ShowArtistInput[],
  defaultRole?: string,
): { flag?: string; byArtist: Map<number, string>; all: string[] } {
  const byArtist = new Map<number, string>();
  let flag: string | undefined;
  if (
    defaultRole !== undefined &&
    defaultRole.trim() !== "" &&
    !isValidSetType(defaultRole)
  ) {
    flag = `--role "${defaultRole}" is not a valid bill role (allowed: ${SET_TYPE_VOCABULARY_CSV})`;
  }
  artists.forEach((artist, index) => {
    const stated = artist.set_type;
    if (stated === undefined || stated.trim() === "") return;
    if (isValidSetType(stated)) return;
    byArtist.set(
      index,
      `"${artist.name}": set_type "${stated}" is not a valid bill role (allowed: ${SET_TYPE_VOCABULARY_CSV})`,
    );
  });
  const all = flag ? [flag, ...byArtist.values()] : [...byArtist.values()];
  return { flag, byArtist, all };
}

/**
 * Whether this act's own stated signal puts it in the headline slot.
 *
 * A curated role decides it; the legacy flag answers only for an act that
 * states no role, which is the order the API resolves them in.
 */
function claimsHeadlineSlot(role: SetType | undefined, isHeadliner?: boolean): boolean {
  return role ? role === "headliner" : isHeadliner === true;
}

/**
 * The acts being added that claim a headline slot a kept act already holds,
 * paired with the act they collide with.
 *
 * The API validates each role but not how many acts claim the top of the bill,
 * so two stated headliners are written as asked, and charts read a curated
 * bill's headline slot as EVERY row curated 'headliner'. Reporting the
 * collision rather than refusing it: two headliners is a real bill shape and
 * this is the caller's own statement, not an inference.
 */
export function headlinerCollisions(
  kept: ShowArtistResponse[],
  additions: Array<{
    input: ShowArtistInput;
    resolved: { id: number; name: string } | null;
    role: SetType | undefined;
  }>,
  alreadyLinked: Set<number>,
): Array<{ added: string; existing: string }> {
  const existingHeadliner = kept.find(
    (a) => roundTrippableRole(a.set_type) === "headliner",
  );
  if (!existingHeadliner) return [];
  const collisions: Array<{ added: string; existing: string }> = [];
  for (const addition of additions) {
    if (addition.resolved ? alreadyLinked.has(addition.resolved.id) : !addition.input.new && !isPlaceholderArtistName(addition.input.name)) continue;
    if (!claimsHeadlineSlot(addition.role, addition.input.is_headliner)) continue;
    collisions.push({
      added: addition.resolved?.name ?? addition.input.name,
      existing: existingHeadliner.name,
    });
  }
  return collisions;
}

/**
 * Acts on the surviving bill whose stored role cannot be sent back, so the
 * rewrite is about to reset them to the default.
 *
 * A role nobody named is being changed, so the caller says so out loud rather
 * than letting it happen quietly.
 */
export function unroundtrippableActs(
  kept: ShowArtistResponse[],
): ShowArtistResponse[] {
  return kept.filter((act) => isUnroundtrippableSetType(act.set_type));
}

/**
 * Prints the CURATED roles on the bill that survives this edit, and warns about
 * any the rewrite cannot send back.
 *
 * Only acts carrying a curated role print a line: an act whose slot is unknown
 * has nothing being preserved, and listing every act would bury the ones that
 * do. Takes the surviving bill, so both subcommands preview the list they are
 * about to send.
 */
function previewKeptBill(kept: ShowArtistResponse[]): void {
  for (const act of kept) {
    const role = roundTrippableRole(act.set_type);
    if (role) {
      display.info(`  ${gray("KEEP")} "${act.name}" ${dim(`[${role}]`)}`);
    }
  }
  for (const act of unroundtrippableActs(kept)) {
    display.warn(
      `  "${act.name}" (ID: ${act.id}) has an unrecognized role "${act.set_type}" — it will be reset to the default (allowed: ${SET_TYPE_VOCABULARY_CSV})`,
    );
  }
}

/** resolveSettledAct in the shape a name match has. */
async function settledMatch(client: APIClient, artist: ShowArtistInput): Promise<{ id: number; name: string; confidence: number } | null> {
  const stored = await resolveSettledAct(client, artist);
  return stored && { ...stored, confidence: 1 };
}

/**
 * Add artists to an existing show.
 *
 * Strategy: GET the show to get current artists, merge new ones in,
 * PUT back the full artist list via the show update endpoint.
 *
 * Acts already on the bill are re-stated exactly, curated role included, so an
 * edit here never rewrites a slot the operator did not name.
 *
 * @param showId - Numeric show ID
 * @param artists - Array of artist inputs to add
 * @param env - API environment config
 * @param confirm - Whether to execute (default: dry-run)
 * @param defaultRole - Bill role for added acts that state none of their own
 * @returns Array of add results; a dry run returns only errors
 */
export async function addArtistsToShow(
  showId: string,
  artists: ShowArtistInput[],
  env: EnvironmentConfig,
  confirm: boolean,
  defaultRole?: string,
): Promise<ArtistAddResult[]> {
  const client = new APIClient(env);
  const results: ArtistAddResult[] = [];

  // --- Step 0: Refuse invalid roles before any request goes out ---
  const roleErrors = invalidRoleErrors(artists, defaultRole);
  if (roleErrors.all.length > 0) {
    for (const message of roleErrors.all) {
      display.error(message);
    }
    // Each act reports its OWN bad role; a bad --role is everyone's problem
    // because it is the default they would all have taken.
    return artists.map((artist, index) => ({
      name: artist.name,
      action: "error" as const,
      error: roleErrors.byArtist.get(index) ?? roleErrors.flag ?? roleErrors.all[0],
    }));
  }

  // This command adds artists. Taking a text-only name for one would make it a page.
  const settledProblem = artists
    .map((artist) => (artist.text_only ? `"${printable(artist.name)}" is text only, and this command adds artists. Use a changes file with ph venue apply` : settledActProblem(artist)))
    .find((problem) => problem !== null);
  if (settledProblem) {
    display.error(settledProblem);
    return artists.map((artist) => ({ name: artist.name, action: "error" as const, error: settledProblem }));
  }

  // --- Step 1: Fetch the show ---
  display.header("Resolving show...");
  let show: ShowResponse | null;
  try {
    show = await getShow(client, showId);
  } catch (err) {
    const message = showFetchMessage(showId, err);
    display.error(message);
    return artists.map((artist) => ({
      name: artist.name,
      action: "error" as const,
      error: message,
    }));
  }
  if (!show) {
    const message = `Show "${showId}" not found.`;
    display.error(message);
    return artists.map((artist) => ({
      name: artist.name,
      action: "error" as const,
      error: message,
    }));
  }
  display.success(
    `Found show: "${show.title || "(untitled)"}" (ID: ${show.id}, slug: ${show.slug})`,
  );

  // --- Step 2: Resolve artist names ---
  display.header("Resolving artists...");
  // `role` is derived once here, so the preview, the payload and the success
  // line cannot describe the added act three different ways.
  const resolutions: Array<{
    input: ShowArtistInput;
    resolved: { id: number; name: string; confidence: number } | null;
    role: SetType | undefined;
  }> = [];

  for (const artist of artists) {
    try {
      const match = isSettled(artist) ? await settledMatch(client, artist) : await resolveArtistId(client, artist.name);
      resolutions.push({
        input: artist,
        resolved: match,
        role: requestedRole(artist, defaultRole),
      });
    } catch (err) {
      const message = lookupFailure(err);
      display.error(message);
      results.push({ name: artist.name, action: "error", error: message });
    }
  }
  // The bill is written whole and in order, so an act left out now would come
  // last when it is added later.
  if (results.length > 0) {
    display.error(`${results.length} artist lookup(s) failed, nothing changed. Run the command again.`);
    return results;
  }

  // --- Step 3: Check which are already linked ---
  const existingArtistIds = new Set(show.artists.map((a) => a.id));

  // --- Step 4: Preview ---
  display.header("Preview");

  display.info(
    `Show currently has ${show.artists.length} artist(s): ${show.artists.map((a) => `"${a.name}"`).join(", ") || "(none)"}`,
  );
  previewKeptBill(show.artists);
  for (const collision of headlinerCollisions(
    show.artists,
    resolutions,
    existingArtistIds,
  )) {
    display.warn(
      `  "${collision.added}" is being added as headliner, and "${collision.existing}" already holds that slot — the show will have two.`,
    );
  }
  display.info("");

  let addCount = 0;
  let alreadyLinkedCount = 0;
  let notFoundCount = 0;

  for (const r of resolutions) {
    const roleTag = r.role
      ? ` [${r.role}]`
      : r.input.is_headliner
        ? " [headliner]"
        : "";
    if (r.resolved) {
      if (existingArtistIds.has(r.resolved.id)) {
        display.info(
          `  ${gray("SKIP")} "${r.input.name}" -> "${r.resolved.name}" (ID: ${r.resolved.id}) — already linked`,
        );
        // This subcommand ADDS acts; it never restates the role of one already
        // on the bill, whose stored role is preserved instead. Saying so beats
        // discarding the operator's stated role in silence.
        if (r.role) {
          display.warn(
            `  "${r.resolved.name}" is already on this bill, so the stated role "${r.role}" is not applied; its stored role is kept.`,
          );
        }
        alreadyLinkedCount++;
      } else {
        const conf = `${(r.resolved.confidence * 100).toFixed(0)}%`;
        const matchLabel =
          r.resolved.confidence >= 1.0
            ? green(
                `EXACT -> "${r.resolved.name}" (ID: ${r.resolved.id})`,
              )
            : yellow(
                `FUZZY ${conf} -> "${r.resolved.name}" (ID: ${r.resolved.id})`,
              );
        display.info(`  ${green("ADD")} ${r.input.name} ${matchLabel}${roleTag}`);
        addCount++;
      }
    } else if (r.input.new) {
      display.info(`  ${green("ADD")} ${printable(r.input.name)} ${yellow("NEW ARTIST")}${r.role ? ` [${r.role}]` : ""}`);
      addCount++;
    } else if (isPlaceholderArtistName(r.input.name)) {
      display.info(`  ${green("CREATE")} ${r.input.name} for the bill${roleTag}`);
      addCount++;
    } else {
      display.warn(`  ${r.input.name} — not found in database`);
      notFoundCount++;
    }
  }

  display.info("");
  const parts: string[] = [];
  if (addCount > 0) parts.push(green(`${addCount} to add`));
  if (alreadyLinkedCount > 0) parts.push(gray(`${alreadyLinkedCount} already linked`));
  if (notFoundCount > 0) parts.push(yellow(`${notFoundCount} not found`));
  display.info(`Summary: ${parts.join(", ")}`);

  // --- Step 5: Execute (if --confirm) ---
  if (!confirm) {
    display.warn("Dry run. Pass --confirm to execute.");
    return [];
  }

  if (addCount === 0) {
    display.info("Nothing to add.");
    // Still report already-linked and not-found
    for (const r of resolutions) {
      if (r.resolved && existingArtistIds.has(r.resolved.id)) {
        results.push({
          name: r.input.name,
          action: "already_linked",
          artistId: r.resolved.id,
        });
      } else if (!r.resolved) {
        results.push({
          name: r.input.name,
          action: "not_found",
        });
      }
    }
    return results;
  }

  // Build the merged artist list: keep existing + add new
  const updatedArtists: ShowArtistUpdate[] = show.artists.map(preserveBillEntry);

  // Every act on the bill, including the ones appended below. `show_artists` is
  // keyed on (show_id, artist_id), so two inputs that fuzzy-resolve to the same
  // artist would send that id twice and roll the whole edit back.
  const billArtistIds = new Set(existingArtistIds);
  // The same for acts created by name, which have no id yet.
  const newNames = new Set<string>();
  const created: string[] = [];

  // Add new artists
  const createPlaceholder = placeholderCreator(client, resolveArtistId);
  for (const r of resolutions) {
    if (!r.resolved && r.input.new) {
      if (newNames.has(nameKey(r.input.name))) {
        results.push({ name: r.input.name, action: "already_linked" });
        continue;
      }
      newNames.add(nameKey(r.input.name));
      updatedArtists.push({
        name: r.input.name,
        is_headliner: r.role ? r.role === "headliner" : (r.input.is_headliner ?? false),
        ...(r.role ? { set_type: r.role } : {}),
      });
      created.push(r.input.name);
      continue;
    }
    if (!r.resolved && isPlaceholderArtistName(r.input.name)) {
      try {
        r.resolved = await createPlaceholder(r.input.name);
      } catch (err) {
        const message = err instanceof Error ? err.message : "Unknown error";
        display.error(`  Failed to create "${r.input.name}": ${message}`);
        results.push({ name: r.input.name, action: "error", error: message });
        continue;
      }
    }
    if (!r.resolved) {
      results.push({ name: r.input.name, action: "not_found" });
      continue;
    }

    if (existingArtistIds.has(r.resolved.id)) {
      results.push({
        name: r.input.name,
        action: "already_linked",
        artistId: r.resolved.id,
      });
      continue;
    }

    if (billArtistIds.has(r.resolved.id)) {
      display.warn(
        `  "${r.input.name}" resolved to "${r.resolved.name}" (ID: ${r.resolved.id}), which another entry in this request already adds — sending it once.`,
      );
      results.push({
        name: r.input.name,
        action: "already_linked",
        artistId: r.resolved.id,
      });
      continue;
    }
    billArtistIds.add(r.resolved.id);

    // A stated role is authoritative and is_headliner is DERIVED from it, so
    // the two halves of the payload cannot contradict each other.
    updatedArtists.push(
      r.role
        ? {
            id: r.resolved.id,
            is_headliner: r.role === "headliner",
            set_type: r.role,
          }
        : {
            id: r.resolved.id,
            is_headliner: r.input.is_headliner ?? false,
          },
    );
  }

  // PUT the updated artist list
  display.header("Updating show artists...");
  try {
    await client.put(`/shows/${show.id}`, {
      artists: updatedArtists,
    });

    for (const name of created) {
      display.success(`  Added "${printable(name)}" (new artist)`);
      results.push({ name, action: "added" });
    }
    // Mark all new artists as added
    for (const r of resolutions) {
      if (r.resolved && !existingArtistIds.has(r.resolved.id)) {
        const roleStr = r.role
          ? ` as ${r.role}`
          : r.input.is_headliner
            ? " as headliner"
            : "";
        display.success(
          `  Added "${r.resolved.name}" (ID: ${r.resolved.id})${roleStr}`,
        );
        results.push({
          name: r.input.name,
          action: "added",
          artistId: r.resolved.id,
        });
      }
    }
  } catch (err) {
    const message = err instanceof Error ? err.message : "Unknown error";
    display.error(`Failed to update show: ${message}`);

    for (const name of created) results.push({ name, action: "error", error: message });
    // Mark all pending adds as errors
    for (const r of resolutions) {
      if (r.resolved && !existingArtistIds.has(r.resolved.id)) {
        results.push({
          name: r.input.name,
          action: "error",
          artistId: r.resolved.id,
          error: message,
        });
      }
    }
  }

  // --- Step 6: Final report ---
  display.header("Results");
  const added = results.filter((r) => r.action === "added").length;
  const alreadyLinked = results.filter((r) => r.action === "already_linked").length;
  const notFound = results.filter((r) => r.action === "not_found").length;
  const errors = results.filter((r) => r.action === "error").length;

  const reportParts: string[] = [];
  if (added > 0) reportParts.push(green(`${added} added`));
  if (alreadyLinked > 0) reportParts.push(gray(`${alreadyLinked} already linked`));
  if (notFound > 0) reportParts.push(yellow(`${notFound} not found`));
  if (errors > 0) reportParts.push(`${errors} error(s)`);
  display.info(`Summary: ${reportParts.join(", ")}`);

  return results;
}

/**
 * Remove an artist from an existing show.
 *
 * Strategy: GET the show to get current artists, filter out the target,
 * PUT back the remaining artist list via the show update endpoint.
 *
 * @param showId - Numeric show ID
 * @param artistRef - Artist name or numeric ID
 * @param env - API environment config
 * @param confirm - Whether to execute (default: dry-run)
 * @returns The remove result
 */
export async function removeArtistFromShow(
  showId: string,
  artistRef: string,
  env: EnvironmentConfig,
  confirm: boolean,
): Promise<ArtistRemoveResult> {
  const client = new APIClient(env);

  // --- Step 1: Fetch the show ---
  display.header("Resolving show...");
  let show: ShowResponse | null;
  try {
    show = await getShow(client, showId);
  } catch (err) {
    const message = showFetchMessage(showId, err);
    display.error(message);
    return { name: artistRef, action: "error", error: message };
  }
  if (!show) {
    const message = `Show "${showId}" not found.`;
    display.error(message);
    return { name: artistRef, action: "error", error: message };
  }
  display.success(
    `Found show: "${show.title || "(untitled)"}" (ID: ${show.id}, slug: ${show.slug})`,
  );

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
    let resolved: Awaited<ReturnType<typeof resolveArtistId>>;
    try {
      resolved = await resolveArtistId(client, artistRef);
    } catch (err) {
      const message = lookupFailure(err);
      display.error(message);
      return { name: artistRef, action: "error", error: message };
    }
    if (!resolved) {
      const message = `Artist "${artistRef}" not found in database.`;
      display.error(message);
      return { name: artistRef, action: "error", error: message };
    }
    artistId = resolved.id;
    artistName = resolved.name;
    const confidenceStr =
      resolved.confidence < 1.0
        ? ` (${(resolved.confidence * 100).toFixed(0)}% match)`
        : "";
    display.success(
      `Found artist: "${resolved.name}" (ID: ${resolved.id})${confidenceStr}`,
    );
  }

  // --- Step 3: Check if artist is on this show ---
  const existingArtist = show.artists.find((a) => a.id === artistId);
  if (!existingArtist) {
    display.warn(
      `Artist "${artistName}" (ID: ${artistId}) is not linked to this show.`,
    );
    display.info(
      `Current artists: ${show.artists.map((a) => `"${a.name}" (ID: ${a.id})`).join(", ") || "(none)"}`,
    );
    return { name: artistRef, action: "not_found", artistId };
  }

  // Use the real name from the show if we only had an ID
  if (artistName.startsWith("ID:")) {
    artistName = existingArtist.name;
  }

  // The bill that survives this removal, resolved once so the preview and the
  // payload cannot describe different bills.
  const kept = show.artists.filter((a) => a.id !== artistId);

  // An empty `artists` array reads as "no bill supplied" on the update
  // endpoint, so the show keeps every act. Refusing here is the difference
  // between saying so and reporting a removal that did not happen.
  if (kept.length === 0) {
    display.error(
      `"${artistName}" is the only act on this show; the update endpoint cannot empty a bill. Delete the show instead.`,
    );
    return {
      name: artistRef,
      action: "error",
      artistId,
      error: "cannot remove the last act on a show",
    };
  }

  // --- Step 4: Preview ---
  display.header("Preview");
  display.info(
    `Will remove "${artistName}" (ID: ${artistId}) from "${show.title || "(untitled)"}"`,
  );
  display.info(`Show will have ${kept.length} artist(s) after removal.`);
  previewKeptBill(kept);

  if (!confirm) {
    display.warn("Dry run. Pass --confirm to execute.");
    return { name: artistRef, action: "removed", artistId };
  }

  // --- Step 5: Execute ---
  display.header("Removing artist...");

  try {
    await client.put(`/shows/${show.id}`, {
      artists: kept.map(preserveBillEntry),
    });
    display.success(
      `Removed "${artistName}" (ID: ${artistId}) from "${show.title || "(untitled)"}"`,
    );
    return { name: artistRef, action: "removed", artistId };
  } catch (err) {
    const message = err instanceof Error ? err.message : "Unknown error";
    display.error(`Failed to update show: ${message}`);
    return { name: artistRef, action: "error", artistId, error: message };
  }
}

/**
 * Entry point for `ph show add-artist`.
 */
export async function runShowAddArtist(
  showId: string,
  json: string | undefined,
  env: EnvironmentConfig,
  options: { confirm?: boolean; file?: string; role?: string },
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

  let artists: ShowArtistInput[];
  try {
    artists = parseShowArtistInput(jsonStr);
  } catch (err) {
    display.error(
      `Invalid JSON: ${err instanceof Error ? err.message : "parse error"}`,
    );
    process.exit(1);
  }

  if (artists.length === 0) {
    display.warn("Empty array — nothing to add.");
    return;
  }

  display.info(`Processing ${artists.length} artist(s)...`);

  const results = await addArtistsToShow(
    showId,
    artists,
    env,
    !!options.confirm,
    options.role,
  );

  // `process.exitCode`, not `process.exit()`: bill edits written before a
  // failure still need their ISR revalidation flushed at end of run (PSY-1691).
  const hasErrors = results.some((r) => r.action === "error");
  if (hasErrors) {
    process.exitCode = 1;
  }
}

/**
 * Show or hide a show's ticket link, for `ph show ticket-link`. Admin only on
 * the server. The approval names the link this command printed, so the API
 * refuses it if the show's link changes in between.
 */
export async function setShowTicketLink(
  showId: string,
  state: string,
  env: EnvironmentConfig,
  confirm: boolean,
): Promise<boolean> {
  if (state !== "on" && state !== "off") {
    display.error(`Say "on" or "off", not "${state}".`);
    return false;
  }
  const value = state === "on";
  const client = new APIClient(env);

  let show: ShowResponse | null;
  try {
    show = await getShow(client, showId);
  } catch (err) {
    display.error(showFetchMessage(showId, err));
    return false;
  }
  if (!show) {
    display.error(`Show "${showId}" not found.`);
    return false;
  }

  display.info(`Show: "${show.title || "(untitled)"}" (ID: ${show.id}, slug: ${show.slug})`);
  display.info(`Ticket link: ${show.ticket_url || "(none)"}`);
  display.info(`Admin approval now: ${show.show_ticket_link ? "yes" : "no"}`);
  display.info(
    "A past, cancelled or sold-out show never links its tickets; a free show or a paid link does without approval.",
  );

  if (value && !show.ticket_url) {
    display.error("This show has no ticket link to show.");
    return false;
  }
  if (!confirm) {
    display.warn(`Dry run: would turn the approval ${state}. Pass --confirm to execute.`);
    return true;
  }

  try {
    await client.post(
      `/admin/shows/${show.id}/ticket-link`,
      value ? { value, ticket_url: show.ticket_url } : { value },
    );
    display.success(`Ticket link approval is ${state}.`);
    return true;
  } catch (err) {
    display.error(
      `Failed to update show: ${err instanceof Error ? err.message : "unknown error"}`,
    );
    return false;
  }
}

/**
 * Entry point for `ph show ticket-link`.
 */
export async function runShowTicketLink(
  showId: string,
  state: string,
  env: EnvironmentConfig,
  confirm: boolean,
): Promise<void> {
  // `process.exitCode`, not `process.exit()`: a queued page refresh still has
  // to be sent at the end of the run.
  if (!(await setShowTicketLink(showId, state, env, confirm))) {
    process.exitCode = 1;
  }
}

/**
 * Entry point for `ph show remove-artist`.
 */
export async function runShowRemoveArtist(
  showId: string,
  artistRef: string,
  env: EnvironmentConfig,
  confirm: boolean,
): Promise<void> {
  const result = await removeArtistFromShow(showId, artistRef, env, confirm);

  // `process.exitCode`, not `process.exit()`: see runShowAddArtist (PSY-1691).
  if (result.action === "error") {
    process.exitCode = 1;
  }
}
