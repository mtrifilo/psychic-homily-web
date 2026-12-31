import { APIClient } from "../lib/api";
import type { EnvironmentConfig } from "../lib/types";
import { validateRelease, isNonEmptyString } from "../lib/schemas";
import {
  classifyAction,
  classifyMatch,
  compareFields,
  getFieldsForType,
  noStoredMatch,
  normalizeForComparison,
  type DuplicateCheckResult,
  type FieldComparison,
} from "../lib/duplicates";
import { TagResolver, formatTagsPreview, formatFuzzyWarning } from "../lib/tags";
import type { TagInput, ResolvedTag } from "../lib/tags";
import { LabelRules, resolveAndLinkReleaseLabel, resolveLabelByName, type LabelFinder } from "../lib/labels";
import { isPlaceholderArtistName, resolvableByName } from "../lib/placeholderArtists";
import {
  findUncreditedMatch,
  identifyRelease,
  listReleases,
  mayBeSameRelease,
  type CatalogRelease,
  type IdentifiedRelease,
  type ReleaseRow,
  type StoredLabel,
} from "../lib/uncreditedReleaseDuplicates";
import { findCreditedMatch, type ArtistReleases, type Credit, type StoredMatch } from "../lib/creditedReleaseDuplicates";
import * as display from "../lib/display";
import { lookup, lookupFailure, once } from "../lib/lookup";
import { dim } from "../lib/ansi";
import { printable } from "../lib/radio";

// -- Types --

interface ReleaseArtistInput {
  name: string;
  role?: string;
}

interface ReleaseLinkInput {
  platform: string;
  url: string;
}

/**
 * A label name, or a name with the address of the page that names the label for
 * this very release. A stored release gets only labels that have the address.
 */
type ReleaseLabelInput = string | { name: string; source_url?: string | null };

/** A label as the code reads it; see {@link distinctLabels}. `source_url` is "" when the input gives none. */
interface ReleaseLabel {
  name: string;
  source_url: string;
}

interface ReleaseInput {
  title: string;
  release_type?: string;
  release_year?: number;
  release_date?: string;
  cover_art_url?: string;
  description?: string;
  artists: ReleaseArtistInput[];
  labels?: ReleaseLabelInput[];
  /**
   * Catalogue number for this release within its label's catalogue (e.g.
   * "CRE001"). Stored on the release↔label association, so it only applies
   * when `labels` names a single label — see {@link linkReleaseLabels}.
   */
  catalog_number?: string;
  /**
   * Opt this release into overwriting an already-stored catalog_number with
   * `catalog_number` above (PSY-1194). Default behavior is write-once: an
   * existing number is preserved. The batch-wide `--overwrite-catalog` flag
   * sets this for every item; this per-item field opts a single item in.
   */
  overwrite_catalog_number?: boolean;
  external_links?: ReleaseLinkInput[];
  tags?: TagInput[];
}

interface ResolvedArtist {
  artist_id: number;
  name: string;
  role: string;
}

interface ReleaseAction {
  release: ReleaseInput;
  action: "create" | "update" | "skip";
  dupCheck: DuplicateCheckResult;
  resolvedArtists: ResolvedArtist[];
  unresolvedArtists: string[];
  /** What the label rules left off the release, and why. */
  labelNotes?: string[];
  /** The stored release this one matched. */
  stored?: CatalogRelease;
  /** One line for each label and catalog number the stored release gets. */
  additions?: string[];
  /** One line for each label or catalog number the stored release does not get, and why. */
  leftOff?: string[];
  /** Labels the catalog does not have. They are linked only if the same batch creates them first. */
  unknownLabels?: string[];
  /** Stored releases with the title, by artists who are others or not certain. They are left alone. */
  alike?: string[];
  validationErrors?: string[];
  /** Why a valid release is not submitted. Set only with action "skip". */
  refusal?: string;
  /** A lookup failed: the release is an error and nothing is written for it. */
  lookupError?: string;
}

export interface SubmitResult {
  created: number;
  updated: number;
  skipped: number;
  errors: number;
  actions: ReleaseAction[];
}

// -- Core logic --

/** Parse release JSON input (single object or array). */
export function parseReleaseInput(json: string): ReleaseInput[] {
  const parsed = JSON.parse(json);

  if (Array.isArray(parsed)) {
    return parsed;
  }

  return [parsed];
}

/**
 * Give every artist of a release the object form. Only for a list that
 * `validateRelease` accepted: turned into text, an entry with no name would be
 * looked up as an artist called "null".
 */
function normalizeArtists(artists: (string | ReleaseArtistInput)[]): ReleaseArtistInput[] {
  return artists.map((a) =>
    typeof a === "string" ? { name: a, role: "main" } : { name: a.name, role: String(a.role || "main") },
  );
}

/** Resolve an artist name to an ID via the search API. */
async function resolveArtist(
  client: APIClient,
  name: string,
): Promise<{ id: number; name: string } | null> {
  return lookup(`artist "${name}"`, async () => {
    const result = await client.get<{
      artists: Array<{ id: number; name: string; slug: string }>;
    }>("/artists/search", { q: name });

    const candidates = resolvableByName(name, result.artists ?? []);
    if (candidates.length === 0) return null;

    // Find exact match first (case-insensitive)
    const normalizedName = name.toLowerCase().trim();
    const exact = candidates.find(
      (a) => a.name.toLowerCase().trim() === normalizedName,
    );
    if (exact) return { id: exact.id, name: exact.name };

    // Fall back to first result if it's a close match
    const first = candidates[0];
    if (first.name.toLowerCase().includes(normalizedName) ||
        normalizedName.includes(first.name.toLowerCase())) {
      return { id: first.id, name: first.name };
    }

    return null;
  });
}

/** Whether every credit is a placeholder, so the release is created with no artist. */
function creditsOnlyPlaceholders(
  action: Pick<ReleaseAction, "resolvedArtists" | "unresolvedArtists">,
): boolean {
  return (
    action.resolvedArtists.length === 0 &&
    action.unresolvedArtists.length > 0 &&
    action.unresolvedArtists.every(isPlaceholderArtistName)
  );
}

function describeCatalogRelease(release: CatalogRelease): string {
  const facts = [
    release.artists?.length ? `by ${release.artists.map((a) => a.name).join(", ")}` : "no artist",
    release.labels?.length
      ? `label ${release.labels.map((l) => l.name).join(", ")}`
      : "no label",
    release.release_year ? `year ${release.release_year}` : "no year",
  ];
  return `"${release.title}" (ID: ${release.id}; ${facts.join("; ")})`;
}

type Plan = Pick<ReleaseAction, "action" | "dupCheck" | "refusal" | "alike" | "stored" | "additions" | "leftOff">;

/** A release this run already plans to create, which the catalog does not have yet. */
interface PlannedCreate {
  identity: IdentifiedRelease;
  credited: boolean;
}

/** Stop on a possible duplicate, and say what would settle it. */
function refuseAsPossibleDuplicate(of: string, { unknownLabels }: IdentifiedRelease): Plan {
  const ignored = unknownLabels.length
    ? ` Not compared, because the catalog does not have them yet: label ${unknownLabels.join(", ")}.` +
      " If this batch creates them, --confirm may decide otherwise."
    : "";
  return refuse(
    `possible duplicate of ${of}. When one of two releases has no artist, only a different year, ` +
      `or a different label the catalog knows, tells them apart.${ignored}`,
  );
}

function refuse(refusal: string): Plan {
  return {
    action: "skip",
    dupCheck: { action: "skip", match: "none", fields: [], confidence: 0 },
    refusal,
  };
}

/**
 * Take the labels the rules drop off a release and return one note per change.
 * A catalog number goes with them: it was given for all the labels named, so it
 * cannot be known to belong to one that is left.
 */
function dropFalseLabels(release: ReleaseInput, artistNames: string[], rules: LabelRules): string[] {
  const notes: string[] = [];
  const kept = distinctLabels(release.labels).filter((label) => {
    const reason = rules.dropReason(label.name, artistNames);
    if (reason) notes.push(reason);
    return !reason;
  });
  if (notes.length === 0) return notes;

  release.labels = kept;
  if (isNonEmptyString(release.catalog_number)) {
    notes.push(`Catalog number "${release.catalog_number.trim()}" left off with the label`);
    delete release.catalog_number;
  }
  return notes;
}

/** A label on a stored release, or one this run adds. No `id`: the catalog does not have the label yet. */
type LabelLink = Omit<StoredLabel, "id"> & { id?: number };

/**
 * Reduce the input's labels and catalog number to what may be written to the
 * stored release, and return a line for each change and for each thing left
 * off. Only a label with a source may be written. One without is taken off even
 * when the release has it, because linking it again records that a person
 * asserted it.
 *
 * `links` holds the release's labels as the earlier items of this run leave
 * them, and is brought up to date here: a second item for the release is
 * compared with what the first one writes.
 */
async function applySourceRule(
  release: ReleaseInput,
  stored: CatalogRelease,
  links: LabelLink[],
  findLabel: LabelFinder,
  overwriteCatalog: boolean,
): Promise<Pick<Plan, "additions" | "leftOff">> {
  const on = `on ${describeCatalogRelease(stored)}`;
  const additions: string[] = [];
  const leftOff: string[] = [];
  const labels = distinctLabels(release.labels);
  let link: LabelLink | undefined;
  let isNew = false;
  for (const label of labels) {
    const known = await findLabel(label.name);
    const existing = links.find(({ id, name }) =>
      known ? id === known.id : normalizeForComparison(name) === normalizeForComparison(label.name),
    );
    if (existing) {
      link = existing;
      // The write finds a label by its exact name only.
      label.name = existing.name;
      if (!known && label.source_url) await findLabel(label.name);
    } else if (label.source_url) {
      link = { id: known?.id, name: label.name };
      links.push(link);
      isNew = true;
      additions.push(`Label ${label.name}${known ? "" : " (not in the catalog yet)"}: ${on}, source ${label.source_url}`);
    } else {
      leftOff.push(`Label "${label.name}": it has no source_url; ${on}`);
    }
  }
  release.labels = labels.filter((label) => label.source_url);

  if (isNonEmptyString(release.catalog_number)) {
    const number = release.catalog_number.trim();
    const problem = catalogNumberProblem(number, labels, isNew ? undefined : link, overwriteCatalog);
    if (link && problem === null) {
      const before = isNew ? "" : ` instead of ${describeNumber(link)}`;
      additions.push(`Catalog number "${number}"${before} at ${link.name}: ${on}, source ${labels[0].source_url}`);
      link.catalog_number = number;
    } else {
      delete release.catalog_number;
      if (problem) leftOff.push(`Catalog number "${number}": ${problem}; ${on}`);
    }
  }
  return { additions, leftOff };
}

/**
 * Why a catalog number is not written to a stored release, or null when it is.
 * "" means the release has this very number. `link` is set when the release has
 * the label already: the API changes its number, an empty one too, only
 * when told to overwrite.
 */
function catalogNumberProblem(
  number: string,
  labels: ReleaseLabel[],
  link: LabelLink | undefined,
  overwrite: boolean,
): string | null {
  if (labels.length !== 1) return `it needs exactly one label, and the input names ${labels.length || "none"}`;
  if (link?.catalog_number === number) return "";
  const missing = [
    labels[0].source_url ? "" : "a source_url on its label",
    link && !overwrite ? '"overwrite_catalog_number": true' : "",
  ].filter(Boolean);
  if (missing.length === 0) return null;
  const has = link ? `the release has ${describeNumber(link)} at ${link.name}, and ` : "";
  return `${has}it needs ${missing.join(" and ")}`;
}

function describeNumber({ catalog_number }: LabelLink): string {
  return catalog_number ? `"${catalog_number}"` : "no number";
}

/**
 * Plan a release by title, label and year, for when it or the release it may
 * duplicate has no artist. `credited` says whether it names an artist itself:
 * then only releases without one are compared here.
 */
async function planByLabelAndYear(
  client: APIClient,
  release: ReleaseInput,
  identity: IdentifiedRelease,
  credited: boolean,
): Promise<Plan> {
  const match = await lookup(`duplicates of "${release.title}"`, () =>
    findUncreditedMatch(client, identity, credited ? "uncredited" : "all"),
  );

  switch (match.kind) {
    case "none":
      return { action: "create", dupCheck: noStoredMatch() };
    case "possible":
      return refuseAsPossibleDuplicate(
        match.releases.map(describeCatalogRelease).join(", "),
        identity,
      );
    case "same":
      return planForStored(release, match.release, 1);
  }
}

/** Plan a release that is this stored one: only its empty fields are filled in. */
function planForStored(release: ReleaseInput, stored: CatalogRelease, confidence: number): Plan {
  const fields = compareFields(
    stored as unknown as Record<string, unknown>,
    release as unknown as Record<string, unknown>,
    getFieldsForType("release"),
  );
  const action = classifyAction(confidence, fields);
  return {
    action,
    stored,
    dupCheck: {
      action,
      match: classifyMatch(confidence),
      existingId: stored.id,
      existingSlug: stored.slug,
      existingName: stored.title,
      fields,
      confidence,
    },
  };
}

/**
 * Plan a release that names an artist. Only a stored release that credits one
 * of its artists is a match. The same title by another band is another release,
 * and "Greatest Hits" by a band is not the compilation of that name.
 */
async function planCredited(
  client: APIClient,
  release: ReleaseInput,
  identity: IdentifiedRelease,
  credits: Credit[],
  artistReleases: ArtistReleases,
): Promise<Plan> {
  const found = await findCreditedMatch(client, release, credits, artistReleases);
  const planForMatch = async ({ id, confidence }: StoredMatch) => {
    const stored = await lookup(`release ${id}`, () => client.get<CatalogRelease>(`/releases/${id}`));
    return planForStored(release, stored, confidence);
  };
  if (found.kind === "same") return planForMatch(found);
  if (found.kind === "several") {
    return refuse(
      `it fits several stored releases: ${found.releases.map(describeTitleAndArtists).join(", ")}. ` +
        "State the release_year and release_type of the one you mean. If they do not settle it, take the release out of the file.",
    );
  }
  if (found.kind === "unclear") {
    return refuse(
      `the title matches ${found.releases.map(describeTitleAndArtists).join(", ")}, and it is not certain that ` +
        `"${credits.map((credit) => credit.name).join(", ")}" is the same credit. ` +
        "If it is the same release, credit the artists by their stored names. If not, take it out of the file and add it by hand.",
    );
  }

  const plan: Plan = found.uncreditedPossible
    ? await planByLabelAndYear(client, release, identity, true)
    : { action: "create", dupCheck: noStoredMatch() };
  if (plan.action === "create" && found.similar) return planForMatch(found.similar);
  return { ...plan, alike: found.alike.map(describeTitleAndArtists) };
}

function describeTitleAndArtists({ title, id, artists, release_type, release_year }: ReleaseRow): string {
  const facts = [`ID: ${id}`, release_type, release_year].filter(Boolean).join(", ");
  return `"${title}" by ${(artists ?? []).map((artist) => artist.name).join(", ")} (${facts})`;
}

/**
 * Plan release actions: validate, resolve artists and labels, check duplicates.
 *
 * Pass the same `findLabel` to the writes: it remembers what was found here, so
 * a label lookup cannot fail once the release exists. `overwriteAll` is the
 * batch-wide catalog number flag.
 */
export async function planReleases(
  client: APIClient,
  releases: ReleaseInput[],
  findLabel: LabelFinder = once((name) => resolveLabelByName(client, name)),
  rules: LabelRules = new LabelRules(),
  overwriteAll?: boolean,
): Promise<ReleaseAction[]> {
  const actions: ReleaseAction[] = [];
  const plannedCreates: PlannedCreate[] = [];
  /** The labels of each stored release matched so far, as this run leaves them. */
  const linksOf = new Map<number, LabelLink[]>();
  const artistReleases = once((id: number) => listReleases(client, { artist_id: String(id) }));

  for (const release of releases) {
    // Validate
    const validation = validateRelease(release);
    if (!validation.valid) {
      actions.push({
        release,
        action: "skip",
        dupCheck: { action: "skip", match: "none", fields: [], confidence: 0 },
        resolvedArtists: [],
        unresolvedArtists: [],
        validationErrors: validation.errors.map(
          (e) => `${e.field}: ${e.message}`,
        ),
      });
      continue;
    }
    release.artists = normalizeArtists(release.artists);
    // Before any lookup: a label identifies a release, and a false one must not.
    const labelNotes = dropFalseLabels(release, release.artists.map((artist) => artist.name), rules);

    let plan: Plan;
    let unknownLabels: string[];
    const credits: Credit[] = [];
    const resolvedArtists: ResolvedArtist[] = [];
    const unresolvedArtists: string[] = [];
    try {
      // Resolve artists
      for (const artist of release.artists) {
        const resolved = await resolveArtist(client, artist.name);
        credits.push({ name: artist.name, artistId: resolved?.id });
        if (resolved) {
          resolvedArtists.push({
            artist_id: resolved.id,
            name: resolved.name,
            role: artist.role || "main",
          });
        } else {
          unresolvedArtists.push(artist.name);
        }
      }

      const placeholdersOnly = creditsOnlyPlaceholders({ resolvedArtists, unresolvedArtists });
      const identity = await identifyRelease({ ...release, labels: distinctLabels(release.labels).map((label) => label.name) }, findLabel);
      unknownLabels = identity.unknownLabels;
      const inThisRun = plannedCreates.some(
        (other) =>
          !(other.credited && !placeholdersOnly) && mayBeSameRelease(identity, other.identity),
      );
      if (inThisRun) {
        plan = refuseAsPossibleDuplicate("an earlier release in this input", identity);
      } else if (placeholdersOnly) {
        plan = await planByLabelAndYear(client, release, identity, false);
      } else {
        plan = await planCredited(client, release, identity, credits, artistReleases);
      }
      if (plan.action === "create" && (placeholdersOnly || resolvedArtists.length > 0)) {
        plannedCreates.push({ identity, credited: !placeholdersOnly });
      }
      if (plan.stored) {
        const { stored } = plan;
        const links = (linksOf.get(stored.id) ?? stored.labels ?? []).map((label) => ({ ...label }));
        const overwrite = shouldOverwriteCatalog(release, overwriteAll);
        plan = { ...plan, ...(await applySourceRule(release, stored, links, findLabel, overwrite)) };
        // Only now: an item whose lookup failed writes nothing.
        linksOf.set(stored.id, links);
      }
    } catch (err) {
      actions.push({
        release,
        action: "skip",
        dupCheck: { action: "skip", match: "none", fields: [], confidence: 0 },
        resolvedArtists: [],
        unresolvedArtists: [],
        labelNotes,
        lookupError: lookupFailure(err),
      });
      continue;
    }

    actions.push({
      release,
      ...plan,
      resolvedArtists,
      unresolvedArtists,
      labelNotes,
      unknownLabels,
    });
  }

  return actions;
}

/**
 * Effective overwrite for one release item: the batch-wide flag OR the item's
 * own opt-in field. Shared by the dry-run preview and the executor so the
 * preview can never claim something different from what the write actually does.
 */
function shouldOverwriteCatalog(
  release: ReleaseInput,
  overwriteAll?: boolean,
): boolean {
  return (overwriteAll ?? false) || !!release.overwrite_catalog_number;
}

/** An invalid release, or one whose lookup failed: nothing is written for it. */
function isPlanError(action: ReleaseAction): boolean {
  return !!action.lookupError || !!action.validationErrors?.length;
}

/** Display the planned actions as a preview. */
export function displayPreview(actions: ReleaseAction[], resolvedTags?: ResolvedTag[][], overwriteAll?: boolean): void {
  let creates = 0;
  let updates = 0;
  let skips = 0;
  let errors = 0;

  for (let i = 0; i < actions.length; i++) {
    const action = actions[i];
    const title = action.release?.title || "(untitled)";

    const showLabelNotes = () => {
      for (const note of action.labelNotes ?? []) display.warn(note);
    };

    if (action.lookupError) {
      display.error(`${title} - ${action.lookupError}`);
      showLabelNotes();
      errors++;
      continue;
    }

    if (action.validationErrors?.length) {
      display.error(`${title} - validation failed`);
      for (const err of action.validationErrors) {
        display.kv("  Error", err);
      }
      errors++;
      continue;
    }

    if (action.refusal) {
      display.error(`${title} - will not be created: ${action.refusal}`);
      showLabelNotes();
      skips++;
      continue;
    }

    switch (action.action) {
      case "create": {
        display.success(`CREATE: ${title}`);
        if (action.release.release_type) {
          display.kv("Type", action.release.release_type);
        }
        if (action.release.release_year) {
          display.kv("Year", String(action.release.release_year));
        }
        if (action.resolvedArtists.length > 0) {
          display.kv(
            "Artists",
            action.resolvedArtists
              .map((a) => `${a.name} (ID: ${a.artist_id}, ${a.role})`)
              .join(", "),
          );
        }
        if (creditsOnlyPlaceholders(action)) {
          display.info(
            `Will be created with no artist: credited only to ${action.unresolvedArtists.join(", ")}`,
          );
        } else if (action.unresolvedArtists.length > 0) {
          display.warn(
            `Unresolved artists: ${action.unresolvedArtists.join(", ")}`,
          );
        }
        if (distinctLabels(action.release.labels).length > 0) {
          display.kv("Labels", distinctLabels(action.release.labels).map((label) => describeLabel(label, action)).join(", "));
        }
        if (action.alike?.length) {
          display.info(`Left alone, by another artist or one who is not certain: ${action.alike.join(", ")}`);
        }
        if (action.release.external_links?.length) {
          display.kv(
            "Links",
            action.release.external_links
              .map((l) => `${l.platform}: ${l.url}`)
              .join(", "),
          );
        }
        creates++;
        break;
      }
      case "update": {
        display.info(
          `UPDATE: ${title}${describeCredits(action)} (matches ${describeMatch(action)})`,
        );
        const newFields = action.dupCheck.fields.filter(
          (f) => f.status === "new_info",
        );
        for (const field of newFields) {
          display.fieldDiff(field.field, field.existing, field.proposed);
        }
        if (action.unresolvedArtists.length > 0 && !creditsOnlyPlaceholders(action)) {
          display.warn(
            `Unresolved artists: ${action.unresolvedArtists.join(", ")}`,
          );
        }
        updates++;
        break;
      }
      case "skip": {
        display.kv(
          `SKIP`,
          `${title}${describeCredits(action)} ${dim(`(matches ${describeMatch(action)})`)}`,
        );
        skips++;
        break;
      }
    }

    for (const { field, existing, proposed, status } of action.dupCheck.fields) {
      if (status === "already_set" && (field === "release_year" || field === "release_type")) {
        display.warn(`Is this the same release? The input has ${field} ${proposed}, the stored release ${existing}`);
      }
    }
    showLabelNotes();

    // Catalog number applies on every action that links labels (create/update/
    // skip — backfill re-ingests hit the skip path), so show it for all three.
    if (isNonEmptyString(action.release.catalog_number)) {
      const suffix = shouldOverwriteCatalog(action.release, overwriteAll)
        ? dim(" (overwrite)")
        : "";
      display.kv("Catalog", `${action.release.catalog_number.trim()}${suffix}`);
    }

    // Show tags if any
    if (resolvedTags && resolvedTags[i].length > 0) {
      display.kv("tags", formatTagsPreview(resolvedTags[i]));
      for (const tag of resolvedTags[i]) {
        const warning = formatFuzzyWarning(tag);
        if (warning) display.warn(warning);
      }
    }
  }

  displayLabelsForStored(actions);
  display.summary(creates, updates, skips);
  if (errors > 0) display.error(`${errors} release(s) not submitted, see the errors above`);
}

/** The artists as the input names them, so that a match can be compared with the stored credit. */
function describeCredits({ release }: ReleaseAction): string {
  return release.artists.length > 0 ? ` by ${release.artists.map((artist) => artist.name).join(", ")}` : "";
}

function describeMatch({ stored, dupCheck }: ReleaseAction): string {
  return stored ? describeCatalogRelease(stored) : `"${dupCheck.existingName}", ID: ${dupCheck.existingId}`;
}

function describeLabel({ name }: ReleaseLabel, { unknownLabels }: ReleaseAction): string {
  return unknownLabels?.includes(name) ? `${name} (not in the catalog yet)` : name;
}

/** List what the run would add to stored releases, and what it leaves off. */
function displayLabelsForStored(actions: ReleaseAction[]): void {
  displayWarnings(
    "Labels to add to releases we already have",
    actions.flatMap((action) => action.additions ?? []),
    "Keep a label only when the page at its address names it for that release. A page about the label or the artist alone is not a source.",
  );
  displayWarnings(
    "Left off releases we already have",
    actions.flatMap((action) => action.leftOff ?? []),
    'A label needs the address of the page that names it for that release: {"name": "...", "source_url": "..."}.',
  );
}

function displayWarnings(heading: string, lines: string[], advice: string): void {
  if (lines.length === 0) return;
  display.header(heading);
  for (const line of lines) display.warn(printable(line));
  display.info(advice);
}

/**
 * Labels once each, ignoring case and surrounding space, blanks dropped. Of two
 * entries for one label, the one with a source stays.
 */
function distinctLabels(labels: ReleaseLabelInput[] | undefined): ReleaseLabel[] {
  const distinct = new Map<string, ReleaseLabel>();
  for (const label of labels ?? []) {
    const { name, source_url } = typeof label === "string" ? { name: label, source_url: "" } : label;
    const key = name.trim().toLowerCase();
    const source = source_url?.trim() ?? "";
    const earlier = distinct.get(key);
    if (key && (!earlier || (!earlier.source_url && source))) distinct.set(key, { name: name.trim(), source_url: source });
  }
  return [...distinct.values()];
}

/**
 * Link a release (and its artists) to the labels given. For a stored release,
 * pass only what {@link applySourceRule} left.
 *
 * A catalogue number identifies a release *within one label's* catalogue
 * (`release_labels.catalog_number`), so it's only meaningful when the release
 * names a single label. Discography-page ingests emit exactly one label per
 * release — the normal case. When multiple *distinct* labels are present we
 * can't know which one the number belongs to, so we drop it (with a warning)
 * rather than stamp the same number onto every association.
 */
export async function linkReleaseLabels(
  client: APIClient,
  releaseId: number,
  labels: ReleaseLabelInput[] | undefined,
  artistIds: number[],
  catalogNumber?: string,
  overwrite?: boolean,
  findLabel?: LabelFinder,
): Promise<void> {
  // Dedup label names case-insensitively + trimmed. Label resolution is itself
  // case-insensitive exact-match (resolveLabelByName), so "Sub Pop"/"sub pop"/
  // " Sub Pop " all resolve to one label — counting raw array entries would
  // mis-classify a single label named twice as "multiple labels" and wrongly
  // drop its catalog number. Empty/whitespace-only entries are dropped too.
  const uniqueLabels = distinctLabels(labels);
  if (uniqueLabels.length === 0) return;

  // Trim + require a genuinely non-empty string (matches the repo's
  // isNonEmptyString convention); a whitespace-only or non-string value is
  // treated as "no catalog number" rather than stored verbatim.
  const catalog = isNonEmptyString(catalogNumber)
    ? catalogNumber.trim()
    : undefined;
  if (catalog && uniqueLabels.length > 1) {
    display.warn(
      `Catalog number "${catalog}" not applied — release has ${uniqueLabels.length} labels (ambiguous which it belongs to)`,
    );
  }
  const catalogForLink = catalog && uniqueLabels.length === 1 ? catalog : undefined;

  for (const label of uniqueLabels) {
    await resolveAndLinkReleaseLabel(
      client,
      label.name,
      releaseId,
      artistIds,
      catalogForLink,
      overwrite,
      findLabel,
    );
  }
}

/** Execute the planned actions (create/update releases). */
async function executeActions(
  client: APIClient,
  actions: ReleaseAction[],
  findLabel: LabelFinder,
  tagResolver?: TagResolver,
  overwriteAll?: boolean,
): Promise<SubmitResult> {
  let created = 0;
  let updated = 0;
  let skipped = 0;
  let errors = 0;

  for (const action of actions) {
    if (isPlanError(action)) {
      errors++;
      continue;
    }

    if (action.refusal) {
      display.error(`Cannot create "${action.release.title}": ${action.refusal}`);
      errors++;
      continue;
    }

    const parsedTags = tagResolver
      ? TagResolver.parseTags(action.release.tags as TagInput[] | undefined)
      : [];
    // On a stored release only its own artists join the label: another credit may have resolved loosely.
    const storedArtists = action.stored && new Set((action.stored.artists ?? []).map((artist) => artist.id));
    const artistIds = action.resolvedArtists.map((a) => a.artist_id).filter((id) => storedArtists?.has(id) ?? true);
    // Overwrite an existing catalog_number when the batch-wide flag is set OR
    // this specific item opted in. Default stays write-once (PSY-1194).
    const overwriteCatalog = shouldOverwriteCatalog(action.release, overwriteAll);

    if (action.action === "skip") {
      // Still apply tags even on skip
      if (tagResolver && action.dupCheck.existingId && parsedTags.length > 0) {
        const tagResult = await tagResolver.applyToEntity("release", action.dupCheck.existingId, parsedTags);
        if (tagResult.applied > 0) {
          display.info(`  Applied ${tagResult.applied} tag(s)`);
        }
      }
      // Still link labels even on skip (idempotent)
      if (action.dupCheck.existingId) {
        await linkReleaseLabels(client, action.dupCheck.existingId, action.release.labels, artistIds, action.release.catalog_number, overwriteCatalog, findLabel);
      }
      skipped++;
      continue;
    }

    if (action.action === "create") {
      // An unresolved real name is a missing artist, not a release without one.
      if (action.resolvedArtists.length === 0 && !creditsOnlyPlaceholders(action)) {
        display.error(
          `Cannot create "${action.release.title}": no resolved artists`,
        );
        errors++;
        continue;
      }

      try {
        const body: Record<string, unknown> = {
          title: action.release.title,
          artists: action.resolvedArtists.map((a) => ({
            artist_id: a.artist_id,
            role: a.role,
          })),
        };

        if (action.release.release_type) {
          body.release_type = action.release.release_type;
        }
        if (action.release.release_year != null) {
          body.release_year = action.release.release_year;
        }
        if (action.release.release_date) {
          body.release_date = action.release.release_date;
        }
        if (action.release.cover_art_url) {
          body.cover_art_url = action.release.cover_art_url;
        }
        if (action.release.description) {
          body.description = action.release.description;
        }
        if (action.release.external_links?.length) {
          body.external_links = action.release.external_links;
        }
        // NB: catalog_number is intentionally NOT in the release body — it lives
        // on the release↔label association and is sent via linkReleaseLabels below.

        const result = await client.post<{ id?: number; release?: { id: number } }>("/releases", body);
        const releaseId = result.release?.id ?? result.id;
        display.success(`Created: ${action.release.title}`);
        // Apply tags if any
        if (tagResolver && releaseId && parsedTags.length > 0) {
          const tagResult = await tagResolver.applyToEntity("release", releaseId, parsedTags);
          if (tagResult.applied > 0) {
            display.info(`  Applied ${tagResult.applied} tag(s)`);
          }
        }
        // Link release and its artists to labels
        if (releaseId) {
          await linkReleaseLabels(client, releaseId, action.release.labels, artistIds, action.release.catalog_number, overwriteCatalog, findLabel);
        }
        created++;
      } catch (err) {
        const message =
          err instanceof Error ? err.message : "Unknown error";
        display.error(
          `Failed to create "${action.release.title}": ${message}`,
        );
        errors++;
      }
    }

    if (action.action === "update") {
      // Only send fields that are new_info
      const newFields = action.dupCheck.fields.filter(
        (f) => f.status === "new_info",
      );

      if (newFields.length === 0) {
        // Still apply tags even when no field updates
        if (tagResolver && action.dupCheck.existingId && parsedTags.length > 0) {
          const tagResult = await tagResolver.applyToEntity("release", action.dupCheck.existingId, parsedTags);
          if (tagResult.applied > 0) {
            display.info(`  Applied ${tagResult.applied} tag(s)`);
          }
        }
        // Still link labels even when no field updates (idempotent)
        if (action.dupCheck.existingId) {
          await linkReleaseLabels(client, action.dupCheck.existingId, action.release.labels, artistIds, action.release.catalog_number, overwriteCatalog, findLabel);
        }
        skipped++;
        continue;
      }

      const body: Record<string, unknown> = {};
      for (const field of newFields) {
        body[field.field] = field.proposed;
      }

      // Convert release_year back to number if present
      if (body.release_year && typeof body.release_year === "string") {
        body.release_year = parseInt(body.release_year, 10);
      }

      try {
        await client.put(
          `/releases/${action.dupCheck.existingId}`,
          body,
        );
        display.success(
          `Updated: ${action.release.title} (ID: ${action.dupCheck.existingId})`,
        );
        // Apply tags if any
        if (tagResolver && action.dupCheck.existingId && parsedTags.length > 0) {
          const tagResult = await tagResolver.applyToEntity("release", action.dupCheck.existingId, parsedTags);
          if (tagResult.applied > 0) {
            display.info(`  Applied ${tagResult.applied} tag(s)`);
          }
        }
        // Link release and its artists to labels
        if (action.dupCheck.existingId) {
          await linkReleaseLabels(client, action.dupCheck.existingId, action.release.labels, artistIds, action.release.catalog_number, overwriteCatalog, findLabel);
        }
        updated++;
      } catch (err) {
        const message =
          err instanceof Error ? err.message : "Unknown error";
        display.error(
          `Failed to update "${action.release.title}": ${message}`,
        );
        errors++;
      }
    }
  }

  const incomplete = actions.filter((action) => action.leftOff?.length).length;
  if (incomplete > 0) {
    display.warn(`${incomplete} stored release(s) did not get a label or catalog number from the input. They are listed above, each with the reason`);
  }

  return { created, updated, skipped, errors, actions };
}

/** Main entry point for the submit release command. */
export async function submitReleases(
  jsonInput: string,
  env: EnvironmentConfig,
  confirm: boolean,
  overwriteCatalog?: boolean,
  labelRules?: LabelRules,
): Promise<SubmitResult> {
  // Parse input
  let releases: ReleaseInput[];
  try {
    releases = parseReleaseInput(jsonInput);
  } catch {
    display.error("Invalid JSON input");
    return { created: 0, updated: 0, skipped: 0, errors: 1, actions: [] };
  }

  if (releases.length === 0) {
    display.warn("No releases to process.");
    return { created: 0, updated: 0, skipped: 0, errors: 0, actions: [] };
  }

  display.header(`Processing ${releases.length} release${releases.length !== 1 ? "s" : ""}...`);

  const client = new APIClient(env);

  // Plan
  const findLabel: LabelFinder = once((name) => resolveLabelByName(client, name));
  const actions = await planReleases(client, releases, findLabel, labelRules, overwriteCatalog);

  // Resolve tags for all releases
  const tagResolver = new TagResolver(client);
  const resolvedTags: ResolvedTag[][] = [];
  for (const action of actions) {
    const tags = isPlanError(action) ? [] : TagResolver.parseTags(action.release.tags as TagInput[] | undefined);
    if (tags.length > 0) {
      resolvedTags.push(await tagResolver.resolveAll(tags));
    } else {
      resolvedTags.push([]);
    }
  }

  // Preview
  displayPreview(actions, resolvedTags, overwriteCatalog);

  if (!confirm) {
    display.info('Dry run complete. Use --confirm to submit.');
    return {
      created: 0,
      updated: 0,
      skipped: actions.filter((a) => a.action === "skip" && !isPlanError(a)).length,
      errors: actions.filter(isPlanError).length,
      actions,
    };
  }

  // Execute
  display.header("Submitting...");
  return executeActions(client, actions, findLabel, tagResolver, overwriteCatalog);
}
