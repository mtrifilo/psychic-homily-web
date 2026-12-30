import { APIClient, APIError } from "../lib/api";
import type { EnvironmentConfig } from "../lib/types";
import * as display from "../lib/display";
import { lookup, lookupFailure, once } from "../lib/lookup";
import { findVenue, possibleVenueNotes, type VenueMatch, type WantedVenue } from "../lib/venueMatch";
import { green, yellow, gray, dim, cyan } from "../lib/ansi";
import { validateFestival } from "../lib/schemas";
import {
  checkDuplicate,
  similarityScore,
  type EntitySearchResult,
  type DuplicateCheckResult,
  type FieldComparison,
} from "../lib/duplicates";
import { TagResolver, formatTagsPreview, formatFuzzyWarning } from "../lib/tags";
import type { TagInput, ResolvedTag } from "../lib/tags";
import {
  BILLING_TIER_VOCABULARY,
  LINEUP_ORDER_VOCABULARY,
  isValidBillingTier,
  isValidLineupOrder,
  lineupPosition,
  onDay,
  lineupInputProblem,
  lineupEntryBody,
  outsideDatesWarning,
  textOnlyLabel,
  type FestivalArtistInput,
  type LineupEntry,
} from "../lib/festivalLineup";
import {
  cancellationProblem,
  cancelledDaysProblem,
  hasCancellation,
  planActMarks,
  storedSourceKept,
  type CancelledDay,
} from "../lib/festivalCancellations";
import { getFestivalArtists, markListedAct, resolveFestival } from "./festival";
import { isPlaceholderArtistName, placeholderCreator, type PlaceholderCreator, type ResolvedAct } from "../lib/placeholderArtists";

/** Festival venue entry from the input JSON. */
interface FestivalVenueInput {
  name: string;
  /** The venue's own place, when it is not in the festival's city. */
  city?: string;
  state?: string;
  is_primary?: boolean;
}

/** Parsed festival input data. */
interface FestivalInput {
  name: string;
  series_slug: string;
  edition_year: number;
  start_date: string;
  end_date: string;
  description?: string;
  location_name?: string;
  city?: string;
  state?: string;
  country?: string;
  website?: string;
  ticket_url?: string;
  flyer_url?: string;
  status?: string;
  /** The page that says the edition was cancelled; goes with status "cancelled". */
  cancelled_source_url?: string;
  /** Days cancelled as a whole, whether or not an act is dated to them. */
  cancelled_days?: CancelledDay[];
  /** What the order of `artists` means; one of LINEUP_ORDER_VOCABULARY. */
  lineup_order?: string;
  artists?: FestivalArtistInput[];
  venues?: FestivalVenueInput[];
  tags?: TagInput[];
}

/** Result of processing a single festival. */
export interface FestivalResult {
  name: string;
  action: "created" | "updated" | "skipped" | "error";
  id?: number;
  artistResults?: ArtistLinkResult[];
  venueResults?: VenueLinkResult[];
  dayResults?: CancelledDayResult[];
  error?: string;
}

interface CancelledDayResult {
  day: string;
  action: "marked" | "error";
  error?: string;
}

interface ArtistLinkResult {
  name: string;
  action: "linked" | "already_linked" | "not_found" | "error";
  artistId?: number;
  error?: string;
}

interface VenueLinkResult {
  name: string;
  action: "linked" | "already_linked" | "not_found" | "error";
  venueId?: number;
  error?: string;
}

/** One act in the preview; a text-only act is never looked up. */
interface ArtistPreview {
  input: FestivalArtistInput;
  resolved: { id: number; name: string; confidence: number } | null;
}

function previewArtists(artists: ArtistPreview[]): void {
  display.kv("Artists", "");
  for (const a of artists) {
    if (a.input.text_only) {
      display.info(`    ${a.input.name} ${cyan(textOnlyLabel(a.input))}`);
    } else if (a.resolved) {
      const conf = `${(a.resolved.confidence * 100).toFixed(0)}%`;
      const matchLabel = a.resolved.confidence >= 1.0
        ? green(`EXACT → "${a.resolved.name}" (ID: ${a.resolved.id})`)
        : yellow(`FUZZY ${conf} → "${a.resolved.name}" (ID: ${a.resolved.id})`);
      display.info(`    ${a.input.name} ${matchLabel}`);
    } else {
      display.warn(`    ${a.input.name}: ${unresolvedActNote(a.input.name)}`);
    }
  }
}

/** Planned action for a festival, after duplicate check. */
interface PlannedFestival {
  input: FestivalInput;
  dupResult: DuplicateCheckResult;
  artists: ArtistPreview[];
  marks: PlannedMarks;
}

/** The marks a run adds to a festival. The marks of acts go with their lineup rows. */
interface PlannedMarks {
  /** The source, when the edition is to be marked. */
  edition?: string;
  days: CancelledDay[];
  acts: string[];
  /** Notes for the preview about marks that will not be stored. */
  notes: string[];
}

/**
 * Plans the marks in the input, against the stored festival when `festivalId`
 * says there is one: a stored mark keeps its source. Throws when a mark cannot
 * be stored, and when the festival matched by name and dates has another
 * series slug or year: a cancellation must never land on another festival. In a
 * dry run an act with no artist is only a note, because the same batch may
 * create the artist.
 */
async function planMarks(
  client: APIClient,
  festivalId: number | undefined,
  input: FestivalInput,
  artists: ArtistPreview[],
  confirm: boolean,
): Promise<PlannedMarks> {
  const marks: PlannedMarks = { days: [], acts: [], notes: [] };
  if (!hasCancellation(input)) return marks;

  let lineup: LineupEntry[] = [];
  if (festivalId === undefined) {
    marks.edition = input.cancelled_source_url?.trim();
    marks.days = input.cancelled_days ?? [];
  } else {
    await planStoredMarks(client, festivalId, input, marks);
    if (artists.some((a) => a.input.cancelled_source_url)) lineup = await getFestivalArtists(client, festivalId);
  }

  const acts = planActMarks(artists, lineup);
  const notFound = acts.notFound.map((mark) => `${mark}: no artist of that name, not marked`);
  const problems = confirm ? [...acts.problems, ...notFound] : acts.problems;
  if (problems.length > 0) throw new Error(`cannot be marked cancelled: ${problems.join("; ")}`);
  marks.acts = acts.add;
  marks.notes.push(...acts.kept, ...notFound);
  return marks;
}

/** Fills in the edition and day marks the stored festival does not have yet. */
async function planStoredMarks(
  client: APIClient,
  festivalId: number,
  input: FestivalInput,
  marks: PlannedMarks,
): Promise<void> {
  const stored = await resolveFestival(client, String(festivalId));
  if (!stored) throw new Error(`festival ${festivalId} not found`);
  if (stored.edition_year !== Number(input.edition_year) || stored.series_slug !== input.series_slug) {
    throw new Error(
      `the stored festival on these dates is "${stored.name}", with series_slug "${stored.series_slug}" and edition_year ` +
        `${stored.edition_year}, so nothing was written. If it is the same festival, use that series_slug and edition_year. ` +
        "If not, create this one in the admin form",
    );
  }
  if (!stored.cancelled_days) throw new Error("this API does not support cancelled marks yet");

  const keepsSource = (what: string, storedSource: string, source: string) => {
    if (storedSource !== source.trim()) {
      marks.notes.push(storedSourceKept(`${what}: ${storedSource}`));
    }
  };
  if (input.status === "cancelled" && input.cancelled_source_url) {
    if (stored.status === "cancelled" && stored.cancelled_source_url) {
      keepsSource(`"${stored.name}"`, stored.cancelled_source_url, input.cancelled_source_url);
    } else {
      marks.edition = input.cancelled_source_url.trim();
    }
  }
  for (const day of input.cancelled_days ?? []) {
    const storedDay = stored.cancelled_days.find((d) => d.day_date === day.day_date);
    if (storedDay) keepsSource(day.day_date, storedDay.source_url, day.source_url);
    else marks.days.push(day);
  }
  const problem =
    marks.days.length > 0 &&
    cancelledDaysProblem(
      stored.start_date ?? input.start_date,
      stored.end_date ?? input.end_date,
      [...stored.cancelled_days, ...marks.days].map((d) => d.day_date),
    );
  if (problem) throw new Error(problem);
}

/**
 * Says which stored edition the input was matched to and why, because editions
 * of a series can share a name, and warns about what the input says differently.
 */
function previewEdition({ dupResult }: PlannedFestival): void {
  const field = (name: string) => dupResult.fields.find((f) => f.field === name);
  const stored = (name: string) => field(name)?.existing ?? "";
  const sameEdition = ["series_slug", "edition_year"].every((name) => field(name)?.status === "unchanged");
  display.kv(
    "Stored edition",
    `${stored("series_slug")} ${stored("edition_year")}, ${stored("start_date")} to ${stored("end_date")} ` +
      `(matched by ${sameEdition ? "series and year" : "name and dates"})`,
  );
  const kept = ["name", "series_slug", "edition_year", "start_date", "end_date"]
    .map(field)
    .filter((f) => f?.status === "already_set")
    .map((f) => `${f!.field} "${f!.existing}", not "${f!.proposed}"`);
  if (kept.length > 0) display.warn(`Is it the same edition? The stored one keeps ${kept.join("; ")}`);
}

/**
 * Warns about acts on a day outside the dates the festival has after this run:
 * a stored date stays, whatever the input says.
 */
function warnDaysOutsideDates({ input, dupResult }: PlannedFestival): void {
  const date = (name: "start_date" | "end_date") => {
    const field = dupResult.fields.find((f) => f.field === name);
    return field?.existing || input[name];
  };
  const warning = outsideDatesWarning(
    { name: dupResult.existingName ?? input.name, start_date: date("start_date"), end_date: date("end_date") },
    input.artists ?? [],
  );
  if (warning) display.warn(`  ${warning}`);
}

function previewCancellations({ marks }: PlannedFestival): void {
  if (marks.edition) display.kv("Cancelled edition", marks.edition);
  for (const day of marks.days) display.kv("Cancelled day", `${day.day_date}: ${day.source_url}`);
  for (const act of marks.acts) display.kv("Cancelled act", act);
  for (const note of marks.notes) display.warn(`  ${note}`);
}

/** Marks days as cancelled. A day the API refuses does not stop the others. */
async function cancelDays(client: APIClient, festivalId: number, days: CancelledDay[]): Promise<CancelledDayResult[]> {
  const results: CancelledDayResult[] = [];
  for (const { day_date: day, source_url } of days) {
    try {
      await client.put(`/festivals/${festivalId}/cancelled-days/${day}`, { source_url: source_url.trim() });
      display.success(`  Marked cancelled: ${day}`);
      results.push({ day, action: "marked" });
    } catch (err) {
      const message = err instanceof Error ? err.message : "Unknown error";
      display.error(`  Failed to mark ${day} cancelled: ${message}`);
      results.push({ day, action: "error", error: message });
    }
  }
  return results;
}

type VenueFinder = (venue: WantedVenue) => Promise<VenueMatch<EntitySearchResult>>;

/** A festival's venue is in the festival's place, unless it states its own city. */
function venueOf(festival: FestivalInput, venue: FestivalVenueInput): WantedVenue {
  const { name } = venue;
  if (venue.city) return { name, city: venue.city, state: venue.state };
  return { name, city: festival.city, state: festival.state, country: festival.country };
}

/** Says, before anything is written, that a venue will not be linked and what to state instead. */
function warnUnlinkedVenue(venue: WantedVenue, { venue: stored, possible }: VenueMatch<EntitySearchResult>): void {
  if (stored) return;
  const place = [venue.city, venue.state || venue.country].filter(Boolean).join(", ");
  display.warn(
    place && venue.city
      ? `  Venue "${venue.name}" will not be linked: none of that name is stored in ${place}. If it is elsewhere, state its own city and state`
      : `  Venue "${venue.name}" will not be linked: neither it nor the festival states a city`,
  );
  for (const note of possibleVenueNotes(possible)) display.warn(`  Possible twin: ${note}`);
}

/** The best catalogue match for a name, or null when there is none. */
type Finder = (name: string) => Promise<{ id: number; name: string; confidence: number } | null>;

/**
 * Resolve an artist name to an ID via GET /artists/search.
 * Returns the best match's ID and confidence score, or null if not found.
 * Uses similarityScore to prevent false positives on short/ambiguous names.
 * Throws a LookupError when the search fails.
 */
async function resolveArtistId(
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

/**
 * Build the update body, sending only fields with "new_info" status.
 */
function buildUpdateBody(
  fields: FieldComparison[],
  input: FestivalInput,
): Record<string, unknown> {
  const body: Record<string, unknown> = {};

  for (const f of fields) {
    if (f.status !== "new_info") continue;

    const value = (input as unknown as Record<string, unknown>)[f.field];
    if (value !== undefined && value !== null && value !== "") {
      body[f.field] = value;
    }
  }

  return body;
}

/**
 * Parse JSON input (single object or array) into an array of festival inputs.
 */
export function parseFestivalInput(jsonStr: string): FestivalInput[] {
  const parsed = JSON.parse(jsonStr);

  if (Array.isArray(parsed)) {
    return parsed;
  }

  return [parsed];
}

/**
 * Submit festivals: validate, check duplicates, preview, and optionally create/update.
 *
 * Exported for testing.
 */
export async function submitFestivals(
  festivals: FestivalInput[],
  env: EnvironmentConfig,
  confirm: boolean,
): Promise<FestivalResult[]> {
  const client = new APIClient(env);

  // --- Phase 1: Validate ---
  display.header("Validating festivals...");

  const validFestivals: FestivalInput[] = [];
  const results: FestivalResult[] = [];

  for (const festival of festivals) {
    const validation = validateFestival(festival);
    if (!validation.valid) {
      const errMsg = validation.errors
        .map((e) => `${e.field}: ${e.message}`)
        .join(", ");
      display.error(`${festival?.name || "(unnamed)"}: ${errMsg}`);
      results.push({
        name: festival?.name || "(unnamed)",
        action: "error",
        error: errMsg,
      });
      continue;
    }

    if (
      festival.lineup_order !== undefined &&
      !isValidLineupOrder(festival.lineup_order)
    ) {
      const message =
        `invalid lineup_order "${festival.lineup_order}". ` +
        `Must be one of: ${LINEUP_ORDER_VOCABULARY.join(", ")}`;
      display.error(`${festival.name}: ${message}`);
      results.push({ name: festival.name, action: "error", error: message });
      continue;
    }

    const markProblem = cancellationProblem(festival);
    if (markProblem) {
      display.error(`${festival.name}: ${markProblem}`);
      results.push({ name: festival.name, action: "error", error: markProblem });
      continue;
    }

    // Validate the lineup entries and their billing tiers if present
    if (festival.artists) {
      const lineupProblem = lineupInputProblem(festival.artists);
      if (lineupProblem) {
        display.error(`${festival.name}: ${lineupProblem}`);
        results.push({ name: festival.name, action: "error", error: lineupProblem });
        continue;
      }

      let tierError = false;
      for (const artist of festival.artists) {
        if (artist.billing_tier && !isValidBillingTier(artist.billing_tier)) {
          display.error(
            `${festival.name}: artist "${artist.name}" has invalid billing_tier "${artist.billing_tier}". ` +
              `Must be one of: ${BILLING_TIER_VOCABULARY.join(", ")}`,
          );
          tierError = true;
        }
      }
      if (tierError) {
        results.push({
          name: festival.name,
          action: "error",
          error: "Invalid billing tier",
        });
        continue;
      }
    }

    // One spelling for the match, the marks and the create: the API stores a slug as sent.
    validFestivals.push({ ...festival, series_slug: String(festival.series_slug).trim() });
  }

  if (validFestivals.length === 0) {
    display.warn("No valid festivals to process.");
    return results;
  }

  // --- Phase 2: Duplicate check ---
  display.header("Checking for duplicates...");

  const planned: PlannedFestival[] = [];
  // Every act and venue is looked up here and remembered for the writes, so a
  // lookup cannot fail once a festival exists: a partial lineup would keep
  // wrong positions.
  const findArtist: Finder = once((name) => resolveArtistId(client, name));
  const createPlaceholder = placeholderCreator(client, resolveArtistId);
  const findStoredVenue: VenueFinder = once(
    (venue: WantedVenue) => findVenue(client, venue),
    (venue) => JSON.stringify([venue.name, venue.city, venue.state, venue.country]),
  );
  let lookupErrors = 0;

  for (const festival of validFestivals) {
    try {
      const dupResult = await checkDuplicate(
        client,
        "festival",
        festival as unknown as Record<string, unknown>,
      );
      const artists: ArtistPreview[] = [];
      for (const artist of festival.artists ?? []) {
        artists.push({ input: artist, resolved: artist.text_only ? null : await findArtist(artist.name) });
      }
      const marks = await planMarks(client, dupResult.existingId, festival, artists, confirm);
      if (dupResult.action === "skip" && (marks.edition || marks.days.length > 0)) dupResult.action = "update";
      for (const input of festival.venues ?? []) {
        const venue = venueOf(festival, input);
        warnUnlinkedVenue(venue, await findStoredVenue(venue));
      }
      planned.push({ input: festival, dupResult, artists, marks });
    } catch (err) {
      const message = lookupFailure(err);
      display.error(`${festival.name}: ${message}`);
      results.push({ name: festival.name, action: "error", error: message });
      lookupErrors++;
    }
  }

  // --- Phase 2b: Resolve tags ---
  const tagResolver = new TagResolver(client);
  const resolvedTags: ResolvedTag[][] = [];
  for (const p of planned) {
    const tags = TagResolver.parseTags(p.input.tags as TagInput[] | undefined);
    if (tags.length > 0) {
      resolvedTags.push(await tagResolver.resolveAll(tags));
    } else {
      resolvedTags.push([]);
    }
  }

  // --- Phase 3: Preview ---
  display.header("Preview");

  const creates = planned.filter((p) => p.dupResult.action === "create");
  const updates = planned.filter((p) => p.dupResult.action === "update");
  const skips = planned.filter((p) => p.dupResult.action === "skip");

  for (const p of creates) {
    const planIdx = planned.indexOf(p);
    const f = p.input;
    display.info(
      `${green("CREATE")} ${f.name} (${f.series_slug} ${f.edition_year})`,
    );
    display.kv("Dates", `${f.start_date} to ${f.end_date}`);
    if (f.city) display.kv("Location", `${f.city}${f.state ? `, ${f.state}` : ""}`);
    // Show resolved artists with confidence
    if (p.artists.length > 0) {
      previewArtists(p.artists);
    }
    warnDaysOutsideDates(p);
    previewCancellations(p);
    if (f.venues?.length) {
      display.kv("Venues", `${f.venues.length} to resolve`);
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

  for (const p of updates) {
    const planIdx = planned.indexOf(p);
    const f = p.input;
    const newFields = p.dupResult.fields.filter(
      (field) => field.status === "new_info",
    );
    display.info(
      `${yellow("UPDATE")} ${f.name} → ${p.dupResult.existingName} (ID: ${p.dupResult.existingId})`,
    );
    previewEdition(p);
    for (const field of newFields) {
      display.fieldDiff(field.field, field.existing, field.proposed);
    }
    warnLineupOrderNotApplied(f);
    // Show resolved artists with confidence
    if (p.artists.length > 0) {
      previewArtists(p.artists);
    }
    warnDaysOutsideDates(p);
    previewCancellations(p);
    if (f.venues?.length) {
      display.kv("Venues", `${f.venues.length} to resolve & link`);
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

  for (const p of skips) {
    const planIdx = planned.indexOf(p);
    display.info(
      `${dim("SKIP")} ${p.input.name} → already exists as "${p.dupResult.existingName}" (ID: ${p.dupResult.existingId})`,
    );
    previewEdition(p);
    warnLineupOrderNotApplied(p.input);
    if (p.input.artists?.length) {
      display.kv("Artists", `${p.input.artists.length} to resolve & link`);
    }
    warnDaysOutsideDates(p);
    previewCancellations(p);
    if (p.input.venues?.length) {
      display.kv("Venues", `${p.input.venues.length} to resolve & link`);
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

  display.summary(creates.length, updates.length, skips.length);
  if (lookupErrors > 0) display.error(`${lookupErrors} festival(s) not submitted, see the errors above`);

  // --- Phase 4: Execute (if --confirm) ---
  if (!confirm) {
    // Add skip results for dry run
    for (const p of skips) {
      results.push({
        name: p.input.name,
        action: "skipped",
        id: p.dupResult.existingId,
      });
    }
    display.warn('Dry run. Pass --confirm to submit.');
    return results;
  }

  // Process skipped festivals — still link artists/venues and apply tags
  for (const p of skips) {
    const f = p.input;
    const festivalId = p.dupResult.existingId!;
    const parsedTags = TagResolver.parseTags(f.tags as TagInput[] | undefined);

    display.info(
      `Festival already exists: "${p.dupResult.existingName}" (ID: ${festivalId}), linking artists/venues...`,
    );

    const result: FestivalResult = {
      name: f.name,
      action: "skipped",
      id: festivalId,
      artistResults: [],
      venueResults: [],
    };

    // Link artists
    if (f.artists?.length) {
      result.artistResults = await linkArtists(client, festivalId, f.artists, undefined, findArtist, createPlaceholder);
    }

    // Link venues
    if (f.venues?.length) {
      result.venueResults = await linkVenues(client, festivalId, f, findStoredVenue);
    }

    // Apply tags
    if (festivalId && parsedTags.length > 0) {
      const tagResult = await tagResolver.applyToEntity("festival", festivalId, parsedTags);
      if (tagResult.applied > 0) {
        display.info(`  Applied ${tagResult.applied} tag(s) to "${f.name}"`);
      }
    }

    results.push(result);
  }

  display.header("Submitting...");

  // Process creates
  for (const p of creates) {
    const planIdx = planned.indexOf(p);
    const f = p.input;
    const parsedTags = TagResolver.parseTags(f.tags as TagInput[] | undefined);
    try {
      const body: Record<string, unknown> = {
        name: f.name,
        series_slug: f.series_slug,
        edition_year: f.edition_year,
        start_date: f.start_date,
        end_date: f.end_date,
      };
      if (f.description) body.description = f.description;
      if (f.location_name) body.location_name = f.location_name;
      if (f.city) body.city = f.city;
      if (f.state) body.state = f.state;
      if (f.country) body.country = f.country;
      if (f.website) body.website = f.website;
      if (f.ticket_url) body.ticket_url = f.ticket_url;
      if (f.flyer_url) body.flyer_url = f.flyer_url;
      if (f.status) body.status = f.status;
      if (p.marks.edition) body.cancelled_source_url = p.marks.edition;
      if (f.lineup_order) body.lineup_order = f.lineup_order;

      const created = await client.post<{ id: number }>(
        "/festivals",
        body,
      );

      const festivalId = created.id;
      display.success(`Created "${f.name}" (ID: ${festivalId})`);

      const result: FestivalResult = {
        name: f.name,
        action: "created",
        id: festivalId,
        artistResults: [],
        venueResults: [],
        dayResults: await cancelDays(client, festivalId, p.marks.days),
      };

      // Link artists
      if (f.artists?.length) {
        result.artistResults = await linkArtists(client, festivalId, f.artists, f.lineup_order, findArtist, createPlaceholder);
      }

      // Link venues
      if (f.venues?.length) {
        result.venueResults = await linkVenues(client, festivalId, f, findStoredVenue);
      }

      // Apply tags if any
      if (festivalId && parsedTags.length > 0) {
        const tagResult = await tagResolver.applyToEntity("festival", festivalId, parsedTags);
        if (tagResult.applied > 0) {
          display.info(`  Applied ${tagResult.applied} tag(s)`);
        }
      }

      results.push(result);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Unknown error";
      display.error(`Failed to create "${f.name}": ${message}`);
      results.push({ name: f.name, action: "error", error: message });
    }
  }

  // Process updates
  for (const p of updates) {
    const planIdx = planned.indexOf(p);
    const f = p.input;
    const festivalId = p.dupResult.existingId!;
    const parsedTags = TagResolver.parseTags(f.tags as TagInput[] | undefined);
    try {
      const updateBody = buildUpdateBody(p.dupResult.fields, f);
      if (p.marks.edition) {
        updateBody.status = "cancelled";
        updateBody.cancelled_source_url = p.marks.edition;
      }

      if (Object.keys(updateBody).length > 0) {
        await client.put(`/festivals/${festivalId}`, updateBody);
        display.success(
          `Updated "${p.dupResult.existingName}" (ID: ${festivalId}) with ${Object.keys(updateBody).length} field(s)`,
        );
      } else {
        display.info(
          `No field updates needed for "${p.dupResult.existingName}" (ID: ${festivalId})`,
        );
      }

      const result: FestivalResult = {
        name: f.name,
        action: "updated",
        id: festivalId,
        artistResults: [],
        venueResults: [],
        dayResults: await cancelDays(client, festivalId, p.marks.days),
      };

      // Link artists
      if (f.artists?.length) {
        result.artistResults = await linkArtists(client, festivalId, f.artists, undefined, findArtist, createPlaceholder);
      }

      // Link venues
      if (f.venues?.length) {
        result.venueResults = await linkVenues(client, festivalId, f, findStoredVenue);
      }

      // Apply tags if any
      if (festivalId && parsedTags.length > 0) {
        const tagResult = await tagResolver.applyToEntity("festival", festivalId, parsedTags);
        if (tagResult.applied > 0) {
          display.info(`  Applied ${tagResult.applied} tag(s)`);
        }
      }

      results.push(result);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Unknown error";
      display.error(
        `Failed to update "${p.dupResult.existingName}" (ID: ${festivalId}): ${message}`,
      );
      results.push({ name: f.name, action: "error", error: message });
    }
  }

  // --- Phase 5: Final report ---
  display.header("Results");

  const created = results.filter((r) => r.action === "created").length;
  const updated = results.filter((r) => r.action === "updated").length;
  const skipped = results.filter((r) => r.action === "skipped").length;
  const errored = results.filter((r) => r.action === "error").length;

  display.summary(created, updated, skipped);
  if (errored > 0) {
    display.error(`${errored} error(s)`);
  }
  const linkErrors = results.reduce((sum, r) => sum + linkErrorCount(r), 0);
  if (linkErrors > 0) {
    display.error(`${linkErrors} lineup, venue or cancelled day error(s)`);
  }

  return results;
}

/**
 * How many of a festival's lineup entries, venues and cancelled days the API refused. `action` describes
 * the festival itself, so a run that lost entries can still be "updated" or
 * "skipped"; callers that report failure must count these too.
 */
export function linkErrorCount(result: FestivalResult): number {
  const parts = [...(result.artistResults ?? []), ...(result.venueResults ?? []), ...(result.dayResults ?? [])];
  return parts.filter((r) => r.action === "error").length;
}

/**
 * An existing festival keeps its stored lineup_order: acts it already lists
 * keep their stored positions (a re-link answers 409), so taking the order
 * from this input would claim one the stored rows do not have. New acts
 * are sent with only an explicit position; without one the API picks the place
 * from the stored order (see lineupPosition).
 */
function warnLineupOrderNotApplied(f: FestivalInput): void {
  if (f.lineup_order) {
    display.warn(
      `  "${f.name}" already exists: lineup_order "${f.lineup_order}" is not applied. ` +
        "New acts are linked with only the positions given explicitly; without one, " +
        "an act goes after the current last act if the festival's stored order is source, and by its day_date and set_time if it is set_time (last with no set_time).",
    );
  }
}

/** What a confirmed run does with an act no artist was found for. */
function unresolvedActNote(name: string): string {
  return isPlaceholderArtistName(name) ? "will be created for the lineup" : "not found";
}

/**
 * Resolve artist names and link them to a festival.
 *
 * `lineupOrder` is the festival's lineup_order when this run created it, else
 * undefined; with a known order, acts without an explicit position take their
 * index in `artists` (see lineupPosition). Text-only acts are added by name,
 * with no artist looked up.
 */
async function linkArtists(
  client: APIClient,
  festivalId: number,
  artists: FestivalArtistInput[],
  lineupOrder: string | undefined,
  findArtist: Finder,
  createPlaceholder: PlaceholderCreator,
): Promise<ArtistLinkResult[]> {
  const linkResults: ArtistLinkResult[] = [];

  for (const [index, artist] of artists.entries()) {
    let resolved: ResolvedAct | null;
    try {
      resolved = artist.text_only ? null : await findArtist(artist.name);
      if (!resolved && !artist.text_only && isPlaceholderArtistName(artist.name)) {
        resolved = await createPlaceholder(artist.name);
      }
    } catch (err) {
      const message = err instanceof Error ? err.message : "Unknown error";
      display.error(`  Failed to create "${artist.name}": ${message}`);
      linkResults.push({ name: artist.name, action: "error", error: message });
      continue;
    }
    if (!resolved && !artist.text_only) {
      display.warn(
        `Artist "${artist.name}" not found in database — skipping`,
      );
      linkResults.push({
        name: artist.name,
        action: "not_found",
      });
      continue;
    }

    const label = resolved
      ? `artist "${resolved.name}" (ID: ${resolved.id})`
      : `"${artist.name}" (${textOnlyLabel(artist)})`;
    try {
      const position = lineupPosition(lineupOrder, artist.position, index);
      await client.post(
        `/festivals/${festivalId}/artists`,
        lineupEntryBody(artist, resolved?.id, position),
      );
      const confidenceStr = resolved && resolved.confidence < 1.0
        ? ` (${(resolved.confidence * 100).toFixed(0)}% match)`
        : "";
      display.success(
        `  ${resolved ? "Linked" : "Listed"} ${label}${confidenceStr}${artist.billing_tier ? ` as ${artist.billing_tier}` : ""}${onDay(artist.day_date)}`,
      );
      linkResults.push({
        name: artist.name,
        action: "linked",
        artistId: resolved?.id,
      });
    } catch (err) {
      // Treat 409 Conflict as "already linked" — not an error
      if (err instanceof APIError && err.status === 409) {
        display.info(
          `  Already in the lineup: ${label}${onDay(artist.day_date)}: ${err.message}`,
        );
        try {
          await markListedAct(client, festivalId, artist, resolved?.id);
          linkResults.push({
            name: artist.name,
            action: "already_linked",
            artistId: resolved?.id,
          });
          continue;
        } catch (markErr) {
          err = markErr;
        }
      }
      const message = err instanceof Error ? err.message : "Unknown error";
      display.error(`  Failed to add ${label}: ${message}`);
      linkResults.push({
        name: artist.name,
        action: "error",
        artistId: resolved?.id,
        error: message,
      });
    }
  }

  return linkResults;
}

/**
 * Resolve a festival's venues and link them to it.
 */
async function linkVenues(
  client: APIClient,
  festivalId: number,
  festival: FestivalInput,
  findStoredVenue: VenueFinder,
): Promise<VenueLinkResult[]> {
  const linkResults: VenueLinkResult[] = [];

  for (const venue of festival.venues ?? []) {
    const { venue: resolved } = await findStoredVenue(venueOf(festival, venue));
    if (!resolved) {
      display.warn(
        `Venue "${venue.name}" not found in database — skipping`,
      );
      linkResults.push({
        name: venue.name,
        action: "not_found",
      });
      continue;
    }

    try {
      const body: Record<string, unknown> = {
        venue_id: resolved.id,
      };
      if (venue.is_primary !== undefined) body.is_primary = venue.is_primary;

      await client.post(`/festivals/${festivalId}/venues`, body);
      display.success(
        `  Linked venue "${resolved.name}" (ID: ${resolved.id})${venue.is_primary ? " (primary)" : ""}`,
      );
      linkResults.push({
        name: venue.name,
        action: "linked",
        venueId: resolved.id,
      });
    } catch (err) {
      // Treat 409 Conflict as "already linked" — not an error
      if (err instanceof APIError && err.status === 409) {
        display.info(
          `  Already linked: "${resolved.name}" (ID: ${resolved.id})`,
        );
        linkResults.push({
          name: venue.name,
          action: "already_linked",
          venueId: resolved.id,
        });
      } else {
        const message = err instanceof Error ? err.message : "Unknown error";
        display.error(
          `  Failed to link venue "${resolved.name}": ${message}`,
        );
        linkResults.push({
          name: venue.name,
          action: "error",
          venueId: resolved.id,
          error: message,
        });
      }
    }
  }

  return linkResults;
}

/**
 * Entry point called from CLI dispatcher.
 */
export async function runSubmitFestival(
  json: string | undefined,
  env: EnvironmentConfig,
  confirm: boolean,
): Promise<void> {
  let jsonStr = json;

  // Read from stdin if no JSON argument provided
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
      "No JSON provided. Pass as argument or pipe to stdin.",
    );
    process.exit(1);
  }

  let festivals: FestivalInput[];
  try {
    festivals = parseFestivalInput(jsonStr);
  } catch (err) {
    display.error(
      `Invalid JSON: ${err instanceof Error ? err.message : "parse error"}`,
    );
    process.exit(1);
  }

  if (festivals.length === 0) {
    display.warn("Empty array — nothing to submit.");
    return;
  }

  display.info(`Processing ${festivals.length} festival(s)...`);

  const results = await submitFestivals(festivals, env, confirm);

  // `process.exitCode`, not `process.exit()`: entities written before a failure
  // still need their ISR revalidation flushed at the end of the run (PSY-1691).
  const hasErrors = results.some((r) => r.action === "error" || linkErrorCount(r) > 0);
  if (hasErrors) {
    process.exitCode = 1;
  }
}
