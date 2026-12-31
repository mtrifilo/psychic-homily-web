import type { APIClient } from "./api";
import type { EntityType } from "./types";
import { resolveVenueTimezone, localTimeToUTC } from "./timezone";
import * as display from "./display";
import { lookup } from "./lookup";
import { nearName, sameOnBill } from "./refresh/names";
import { readEventDate } from "./showTimes";
import { sameTitledNight } from "./textActs";
import { resolvableByName } from "./placeholderArtists";
import { findVenue, nameTakenError, possibleVenueNotes, type WantedVenue } from "./venueMatch";

export type MatchResult = "exact" | "fuzzy" | "none";
export type ActionType = "create" | "update" | "skip";

export interface FieldComparison {
  field: string;
  existing: string;
  proposed: string;
  status: "new_info" | "already_set" | "unchanged";
}

export interface DuplicateCheckResult {
  action: ActionType;
  match: MatchResult;
  existingId?: number;
  existingSlug?: string;
  existingName?: string;
  /** Where the stored entity is, when it has a place, and a venue's stored zone. */
  existingPlace?: { city?: string; state?: string; country?: string; timezone?: string };
  fields: FieldComparison[];
  confidence: number;
  /** For a venue without a match: stored venues that may still be it. */
  possibleVenues?: string[];
  /** For a venue that cannot be created: why. */
  refused?: string;
}

export interface EntitySearchResult {
  id: number;
  name: string;
  slug: string;
  city?: unknown;
  state?: unknown;
  country?: unknown;
  [key: string]: unknown;
}

/** Normalize a string for comparison: lowercase, trim, collapse whitespace, strip accents. */
export function normalizeForComparison(s: string): string {
  return s
    .normalize("NFD")
    .replace(/[\u0300-\u036f]/g, "") // strip combining diacritical marks
    .toLowerCase()
    .trim()
    .replace(/\s+/g, " ");
}

/**
 * Check if the shorter string is embedded inside a longer word in the other string,
 * creating a false positive risk.
 *
 * E.g., "dram" inside "dream" — "dram" is a substring of the word "dream", which is
 * a completely different word. Returns true (trap).
 *
 * But "the shin" inside "the shins" — the only difference is a trailing 's' (plural).
 * We allow this because it's a minor suffix variation. Returns false (not a trap).
 *
 * Heuristic: if the non-matching portion on either side is just 1 character, it's likely
 * a typo, plural, or minor variant — not a trap. If 2+ extra characters, it's a trap.
 */
/**
 * Check if two individual words are similar enough to be variants of each other
 * (e.g., plural "shins"/"shin", minor suffix like "mannequin"/"mannequins").
 * Returns false for clearly different words like "keys"/"lips" or "pussy"/"s".
 */
function areSimilarWords(a: string, b: string): boolean {
  if (a === b) return true;
  const [shorter, longer] = a.length <= b.length ? [a, b] : [b, a];
  // Allow singular/plural: "shin"/"shins", "key"/"keys", "box"/"boxes"
  if (longer === shorter + "s" || longer === shorter + "es") return true;
  // Check character prefix overlap — 75%+ means likely a variant
  let prefix = 0;
  for (let i = 0; i < shorter.length; i++) {
    if (shorter[i] === longer[i]) prefix++;
    else break;
  }
  return prefix / longer.length >= 0.75;
}

function isSubstringTrap(shorter: string, longer: string): boolean {
  const idx = longer.indexOf(shorter);
  if (idx === -1) return false;

  // Check character boundaries
  const charsBefore = idx;
  const charsAfter = longer.length - (idx + shorter.length);

  const startsAtWordBoundary = idx === 0 || /\W/.test(longer[idx - 1]);
  const endsAtWordBoundary = (idx + shorter.length === longer.length) || /\W/.test(longer[idx + shorter.length]);

  // If both ends are at word boundaries, not a trap (e.g., "national" in "the national")
  if (startsAtWordBoundary && endsAtWordBoundary) {
    return false;
  }

  // If the non-matching part is just 1 trailing character (like plural 's'), allow it
  // "the shin" in "the shins" — only 1 char after, not a trap
  // But only when the start is aligned to a word boundary (avoid "dram" in "drama")
  if (!endsAtWordBoundary && charsAfter === 1 && startsAtWordBoundary) {
    return false;
  }

  // More than 1 extra character on a non-word-boundary side, or both sides misaligned
  return true;
}

/** Simple similarity score between two strings (0-1). Uses normalized comparison. */
export function similarityScore(a: string, b: string): number {
  const na = normalizeForComparison(a);
  const nb = normalizeForComparison(b);

  if (na === nb) return 1.0;
  if (na.length === 0 || nb.length === 0) return 0;

  const longer = na.length >= nb.length ? na : nb;
  const shorter = na.length < nb.length ? na : nb;

  // Short name guard: names with 3 or fewer chars require exact match
  if (shorter.length <= 3) {
    return 0;
  }

  // Short name guard: names with 4 chars get heavily penalized for non-exact matches
  // Only a very close match (like a single accent difference already handled above) should pass
  if (shorter.length <= 4) {
    // Only allow if the shorter appears as a complete word (both boundaries aligned)
    if (longer.includes(shorter)) {
      const idx = longer.indexOf(shorter);
      const startOk = idx === 0 || /\W/.test(longer[idx - 1]);
      const endOk = (idx + shorter.length === longer.length) || /\W/.test(longer[idx + shorter.length]);
      if (startOk && endOk) {
        const coverage = shorter.length / longer.length;
        if (coverage >= 0.6) {
          return 0.8 + 0.2 * coverage;
        }
      }
    }
    // For 4-char names, prefix/suffix overlap rarely indicates a real match
    return 0;
  }

  // Substring trap: if shorter is embedded inside a longer word, reject
  if (longer.includes(shorter) && isSubstringTrap(shorter, longer)) {
    return 0.3; // Low score — not a match
  }

  // One contains the other (word-boundary aligned)
  if (longer.includes(shorter)) {
    const coverage = shorter.length / longer.length;
    // Require at least 60% coverage for substring match to count
    // "house" in "houseofvivian" = 38% → not a match
    // "national" in "the national" = 67% → match
    if (coverage >= 0.6) {
      return 0.8 + 0.2 * coverage;
    }
    // Low coverage substring: penalize heavily to prevent false matches
    // "langhorne slim" in "viva phx: langhorne slim" = 58% → not a match
    return 0.4 + 0.3 * coverage;
  }

  // Common prefix scoring
  let commonPrefix = 0;
  const minLen = Math.min(na.length, nb.length);
  for (let i = 0; i < minLen; i++) {
    if (na[i] === nb[i]) {
      commonPrefix++;
    } else {
      break;
    }
  }

  // Common suffix scoring
  let commonSuffix = 0;
  for (let i = 0; i < minLen - commonPrefix; i++) {
    if (na[na.length - 1 - i] === nb[nb.length - 1 - i]) {
      commonSuffix++;
    } else {
      break;
    }
  }

  const totalOverlap = commonPrefix + commonSuffix;
  const maxLen = Math.max(na.length, nb.length);
  const rawScore = totalOverlap / maxLen;

  // Word-divergence guard: when names share prefix characters but diverge into
  // different words, cap the score to prevent false positives.
  // "Black Keys" vs "Black Lips", "Mannequin Pussy" vs "Mannequins"
  if (commonPrefix >= 4 && rawScore >= 0.5) {
    const wordsA = na.split(" ");
    const wordsB = nb.split(" ");

    // Count shared complete words from start
    let sharedWords = 0;
    for (let i = 0; i < Math.min(wordsA.length, wordsB.length); i++) {
      if (wordsA[i] === wordsB[i]) sharedWords++;
      else break;
    }

    // Case 1: Names share complete words but diverge after
    // "black keys" vs "black lips" → shared ["black"], diverge at "keys" vs "lips"
    if (sharedWords > 0 && sharedWords < Math.min(wordsA.length, wordsB.length)) {
      const nextA = wordsA[sharedWords];
      const nextB = wordsB[sharedWords];
      if (!areSimilarWords(nextA, nextB)) {
        return Math.min(rawScore, 0.5);
      }
    }

    // Case 2: First words are similar (e.g., "mannequin"/"mannequins") but one name
    // has additional words — clearly different entities.
    // "mannequin pussy" vs "mannequins" → first words similar, extra word "pussy"
    if (sharedWords === 0) {
      const firstA = wordsA[0];
      const firstB = wordsB[0];
      const maxWords = Math.max(wordsA.length, wordsB.length);
      if (areSimilarWords(firstA, firstB) && maxWords > 1) {
        return Math.min(rawScore, 0.5);
      }
    }
  }

  return rawScore;
}

/** Compare fields between an existing entity and a proposed entity. */
export function compareFields(
  existing: Record<string, unknown>,
  proposed: Record<string, unknown>,
  fieldNames: string[],
): FieldComparison[] {
  const comparisons: FieldComparison[] = [];

  for (const field of fieldNames) {
    const proposedVal = proposed[field];

    // Skip fields not present or empty in the proposed data
    if (proposedVal === undefined || proposedVal === null || proposedVal === "") {
      continue;
    }

    const existingVal = existing[field];
    const existingStr = existingVal != null ? String(existingVal) : "";
    const proposedStr = String(proposedVal);

    let status: FieldComparison["status"];

    if (!existingStr && proposedStr) {
      status = "new_info";
    } else if (existingStr === proposedStr) {
      status = "unchanged";
    } else {
      status = "already_set";
    }

    comparisons.push({
      field,
      existing: existingStr,
      proposed: proposedStr,
      status,
    });
  }

  return comparisons;
}

/** Classify the action based on match confidence and field comparisons. */
export function classifyAction(
  confidence: number,
  fields: FieldComparison[],
): ActionType {
  if (confidence < 0.6) return "create";

  const hasNewInfo = fields.some((f) => f.status === "new_info");
  return hasNewInfo ? "update" : "skip";
}

/** Classify the match result based on confidence. */
export function classifyMatch(confidence: number): MatchResult {
  if (confidence >= 1.0) return "exact";
  if (confidence >= 0.6) return "fuzzy";
  return "none";
}

// -- Entity-specific field lists for comparison --

// Canonical field names matching the create/update path (submit-artist.ts
// artistApiFields) — these names double as PATCH body keys via buildUpdateBody,
// so they MUST be the flat API names (bandcamp, not bandcamp_url). PSY-1171.
const ARTIST_FIELDS = [
  "name", "city", "state", "country", "description",
  "website", "bandcamp", "spotify", "instagram",
  "facebook", "twitter", "youtube", "soundcloud",
];

// Compared fields for venue dedup. address/zipcode/capacity were restored in
// PSY-1179: capacity now has a backend column, and all three are mapped from the
// /venues/search VenueDetailResponse (the response key is `zipcode`, never
// `zip_code`). address/zipcode are REDACTED by the API for UNVERIFIED venues, so
// checkDuplicate drops them from the comparison when the matched venue is
// unverified — otherwise they'd read empty and force a spurious UPDATE on every
// re-ingest. capacity is not redacted, so it's always compared. PSY-1171/1179.
const VENUE_FIELDS = [
  "name", "city", "state", "country", "description",
  "address", "zipcode", "capacity",
  "website", "bandcamp", "spotify", "instagram",
  "facebook", "twitter", "youtube", "soundcloud",
];

const RELEASE_FIELDS = [
  "title", "release_type", "release_year", "release_date",
  "bandcamp_url", "spotify_url", "description",
];

// Compared fields for label dedup. PSY-1179 widened LabelListResponse to carry
// the full social set + founded_year (previously only website/bandcamp), so
// these now compare against real existing values instead of always reading empty
// (which forced a spurious UPDATE every re-ingest). `status` is net-new to
// LABEL_FIELDS here but is effectively defensive: the column is NOT NULL default
// 'active' (existing value never empty) and the ingest doesn't carry status, so
// it resolves to already_set/unchanged and won't fire new_info. PSY-1157/1171/1179.
const LABEL_FIELDS = [
  "name", "city", "state", "country", "founded_year", "status", "description",
  "website", "bandcamp", "spotify", "instagram",
  "facebook", "twitter", "youtube", "soundcloud",
];

const FESTIVAL_FIELDS = [
  "name", "series_slug", "edition_year", "start_date", "end_date",
  "city", "state", "country", "website", "description",
];

/** Get the comparable fields for a given entity type. Exported so tests can
 * assert the field-list ⊆ search-mapper invariant without hardcoding the set. */
export function getFieldsForType(entityType: EntityType): string[] {
  switch (entityType) {
    case "artist": return ARTIST_FIELDS;
    case "venue": return VENUE_FIELDS;
    case "release": return RELEASE_FIELDS;
    case "label": return LABEL_FIELDS;
    case "festival": return FESTIVAL_FIELDS;
    case "show": return [];
  }
}

/** Get the display name field from a proposed entity. */
function getEntityName(entityType: EntityType, proposed: Record<string, unknown>): string {
  if (entityType === "release") {
    return String(proposed.title || "");
  }
  return String(proposed.name || "");
}

// -- Entity-specific search functions --

async function searchArtists(
  client: APIClient,
  name: string,
): Promise<EntitySearchResult[]> {
  // /artists/search returns the full ArtistDetailResponse, which nests the link
  // fields (website + socials) under `social`. Flatten them to the canonical
  // top-level names the create/update path uses so dedup compares real existing
  // values instead of always reading empty — which previously suppressed link
  // enrichment on re-ingest (the field names also never matched: ARTIST_FIELDS
  // asked for bandcamp_url while the proposed entity carries bandcamp). PSY-1171.
  const result = await client.get<{
    artists: Array<{
      id: number;
      name: string;
      slug: string;
      city?: string;
      state?: string;
      country?: string;
      description?: string;
      social?: {
        website?: string;
        bandcamp?: string;
        spotify?: string;
        instagram?: string;
        facebook?: string;
        twitter?: string;
        youtube?: string;
        soundcloud?: string;
      };
    }>;
  }>("/artists/search", { q: name });

  return (result.artists || []).map((a) => ({
    id: a.id,
    name: a.name,
    slug: a.slug,
    city: a.city || "",
    state: a.state || "",
    country: a.country || "",
    description: a.description || "",
    website: a.social?.website || "",
    bandcamp: a.social?.bandcamp || "",
    spotify: a.social?.spotify || "",
    instagram: a.social?.instagram || "",
    facebook: a.social?.facebook || "",
    twitter: a.social?.twitter || "",
    youtube: a.social?.youtube || "",
    soundcloud: a.social?.soundcloud || "",
  }));
}

/** Search for venues by name. Returns matching results from the API. */
export async function searchVenuesByName(
  client: APIClient,
  name: string,
): Promise<EntitySearchResult[]> {
  // /venues/search returns the full VenueDetailResponse, which nests the link
  // fields (website + socials) under `social`. Flatten them to the canonical
  // top-level names the create/update path uses so dedup compares real existing
  // values instead of always reading empty (which suppressed link enrichment on
  // re-ingest). Mirrors the artist fix above. PSY-1171.
  // PSY-1179: also map address/zipcode/capacity (top-level on the response) and
  // `verified` — checkDuplicate uses `verified` to gate address/zipcode, which
  // the API redacts for unverified venues. capacity is a number; stringify it
  // for the (string) comparison, mirroring release_year.
  const result = await client.get<{
    venues: Array<{
      id: number;
      name: string;
      slug: string;
      city: string;
      state: string;
      country?: string;
      address?: string;
      zipcode?: string;
      capacity?: number;
      verified?: boolean;
      // PSY-1873: the geocoded IANA zone. Not a dedup field. It is carried
      // through so the show writer can anchor a date-only show in the venue's
      // real zone.
      timezone?: string | null;
      description?: string;
      social?: {
        website?: string;
        bandcamp?: string;
        spotify?: string;
        instagram?: string;
        facebook?: string;
        twitter?: string;
        youtube?: string;
        soundcloud?: string;
      };
    }>;
  }>("/venues/search", { q: name });

  return (result.venues || []).map((v) => ({
    id: v.id,
    name: v.name,
    slug: v.slug,
    city: v.city,
    state: v.state,
    country: v.country || "",
    address: v.address || "",
    zipcode: v.zipcode || "",
    capacity: v.capacity != null ? String(v.capacity) : "",
    verified: v.verified ?? false,
    timezone: v.timezone ?? undefined,
    description: v.description || "",
    website: v.social?.website || "",
    bandcamp: v.social?.bandcamp || "",
    spotify: v.social?.spotify || "",
    instagram: v.social?.instagram || "",
    facebook: v.social?.facebook || "",
    twitter: v.social?.twitter || "",
    youtube: v.social?.youtube || "",
    soundcloud: v.social?.soundcloud || "",
  }));
}

/** A release as GET /releases/search and GET /releases list it. */
export interface ReleaseRow {
  id: number;
  title: string;
  slug: string;
  release_type?: string;
  release_year?: number | null;
  release_date?: string;
  bandcamp_url?: string;
  spotify_url?: string;
  description?: string;
  artists?: Array<{ id: number; name: string }>;
}

export async function searchReleaseRows(client: APIClient, title: string): Promise<ReleaseRow[]> {
  // PSY-1184: hit the dedicated /releases/search endpoint (searches the whole
  // dataset) instead of GET /releases (first page only) + a client-side filter.
  // The old approach silently missed any release past page 1, so re-running a
  // release batch at scale re-created existing releases as duplicates. Mirrors
  // searchArtists/searchVenuesByName. findBestMatch applies the fuzzy score, so no
  // client-side pre-filter is needed.
  const result = await client.get<{ releases: ReleaseRow[] }>("/releases/search", { q: title });
  return result.releases || [];
}

/** A release row in the form {@link matchByName} compares. */
export function releaseCandidate(r: ReleaseRow): EntitySearchResult {
  return {
    id: r.id,
    name: r.title,
    slug: r.slug,
    title: r.title,
    release_type: r.release_type || "",
    release_year: r.release_year ? String(r.release_year) : "",
    release_date: r.release_date || "",
    bandcamp_url: r.bandcamp_url || "",
    spotify_url: r.spotify_url || "",
    description: r.description || "",
  };
}

async function searchLabels(
  client: APIClient,
  name: string,
): Promise<EntitySearchResult[]> {
  // Client-side filter over the /labels list. The list response carries the
  // dedup fields flat (PSY-1157 added country/website/bandcamp/description;
  // PSY-1179 widened it to the FULL social set + founded_year), so existing
  // values compare correctly instead of always reading empty (which forced
  // spurious UPDATEs on re-ingest). founded_year is a number; stringify it.
  const result = await client.get<{
    labels: Array<{
      id: number;
      name: string;
      slug: string;
      city?: string;
      state?: string;
      country?: string;
      founded_year?: number;
      status?: string;
      website?: string;
      bandcamp?: string;
      instagram?: string;
      facebook?: string;
      twitter?: string;
      youtube?: string;
      spotify?: string;
      soundcloud?: string;
      description?: string;
    }>;
  }>("/labels", {});

  const normalizedName = normalizeForComparison(name);
  return (result.labels || [])
    .filter((l) => normalizeForComparison(l.name).includes(normalizedName) ||
      normalizedName.includes(normalizeForComparison(l.name)))
    .map((l) => ({
      id: l.id,
      name: l.name,
      slug: l.slug,
      city: l.city || "",
      state: l.state || "",
      country: l.country || "",
      founded_year: l.founded_year != null ? String(l.founded_year) : "",
      status: l.status || "",
      website: l.website || "",
      bandcamp: l.bandcamp || "",
      instagram: l.instagram || "",
      facebook: l.facebook || "",
      twitter: l.twitter || "",
      youtube: l.youtube || "",
      spotify: l.spotify || "",
      soundcloud: l.soundcloud || "",
      description: l.description || "",
    }));
}

/** Every stored festival: the list has no pages, and an edition is not found by its name (see findStoredEdition). */
async function searchFestivals(client: APIClient): Promise<EntitySearchResult[]> {
  const result = await client.get<{
    festivals: Array<{
      id: number;
      name: string;
      slug: string;
      series_slug?: string;
      edition_year?: number;
      start_date?: string;
      end_date?: string;
      city?: string;
      state?: string;
      country?: string;
      website?: string;
      description?: string;
    }>;
  }>("/festivals", {});

  return (result.festivals || [])
    .map((f) => ({
      id: f.id,
      name: f.name,
      slug: f.slug,
      series_slug: f.series_slug || "",
      edition_year: f.edition_year ? String(f.edition_year) : "",
      start_date: f.start_date || "",
      end_date: f.end_date || "",
      city: f.city || "",
      state: f.state || "",
      country: f.country || "",
      website: f.website || "",
      description: f.description || "",
    }));
}

/** Find the best matching entity from search results, by name alone. */
function findBestMatch(
  entityType: EntityType,
  proposed: Record<string, unknown>,
  results: EntitySearchResult[],
): { entity: EntitySearchResult; confidence: number } | null {
  if (results.length === 0) return null;

  const proposedName = getEntityName(entityType, proposed);
  if (!proposedName) return null;

  let bestMatch: EntitySearchResult | null = null;
  let bestScore = 0;

  for (const result of results) {
    const score = similarityScore(proposedName, result.name);

    if (score > bestScore) {
      bestScore = score;
      bestMatch = result;
    }
  }

  if (!bestMatch || bestScore < 0.6) return null;

  return { entity: bestMatch, confidence: bestScore };
}

/**
 * The stored edition a submitted festival is. Series and year decide, because
 * the editions of a series share their name and the API holds one edition per
 * series and year. Failing that, the very same dates with one name whole inside
 * the other ("Riot Fest", "Riot Fest Chicago 2026") are the same edition under
 * another series slug or year. A similarity score cannot decide that: "Boise
 * Music Festival" scores high against "Miami Music Festival".
 */
function findStoredEdition(
  proposed: Record<string, unknown>,
  stored: EntitySearchResult[],
): EntitySearchResult | undefined {
  const same = (field: string) => (f: EntitySearchResult) =>
    f[field] !== "" && f[field] === String(proposed[field] ?? "");
  const edition = stored.filter(same("series_slug")).find(same("edition_year"));
  if (edition) return edition;

  const words = (name: unknown) => ` ${normalizeForComparison(String(name)).replace(/[^\p{L}\p{N}]+/gu, " ").trim()} `;
  const name = words(proposed.name);
  if (name.trim() === "") return undefined;
  // How many letters one name has beyond the other; 0 is the same name, which wins over any longer or shorter one.
  const beyond = (f: EntitySearchResult) => Math.abs(words(f.name).length - name.length);
  return stored
    .filter(same("start_date"))
    .filter(same("end_date"))
    .filter((f) => words(f.name).trim() !== "" && (name.includes(words(f.name)) || words(f.name).includes(name)))
    .sort((a, b) => beyond(a) - beyond(b))[0];
}

/**
 * Check for duplicates by searching the API and comparing with the proposed entity.
 *
 * For each entity type:
 * 1. Extracts the name/title from the proposed entity
 * 2. Calls the appropriate search endpoint via the API client
 * 3. Fuzzy-matches results against the proposed entity (a festival by its
 *    edition, a venue by findVenue: never one in another city)
 * 4. If a match is found, compares all fields to classify the action
 *
 * A release is matched here by title alone, which does not make it the same
 * release: use findCreditedMatch before writing to one. Throws a LookupError
 * when the search fails.
 */
export async function checkDuplicate(
  client: APIClient,
  entityType: EntityType,
  proposed: Record<string, unknown>,
): Promise<DuplicateCheckResult> {
  const noMatch = noStoredMatch();

  // Shows use a simpler date+venue match — not implemented in v1
  if (entityType === "show") {
    return noMatch;
  }

  const name = getEntityName(entityType, proposed);
  if (!name) return noMatch;

  if (entityType === "venue") {
    const { venue, sameName, possible, nameTakenBy } = await findVenue(client, { ...proposed, name } as WantedVenue);
    if (!venue) {
      return {
        ...noMatch,
        ...(possible.length > 0 ? { possibleVenues: possibleVenueNotes(possible) } : {}),
        ...(nameTakenBy ? { refused: nameTakenError(nameTakenBy) } : {}),
      };
    }
    return compareWithStored(entityType, proposed, { entity: venue, confidence: sameName ? 1 : 0.9 });
  }

  const search = {
    artist: async (c: APIClient, n: string) => resolvableByName(n, await searchArtists(c, n)),
    release: async (c: APIClient, n: string) => (await searchReleaseRows(c, n)).map(releaseCandidate),
    label: searchLabels,
    festival: searchFestivals,
  }[entityType];
  if (!search) return noMatch;

  const results = await lookup(`${entityType} "${name}"`, () => search(client, name));

  if (entityType !== "festival") return matchByName(entityType, proposed, results);
  const edition = findStoredEdition(proposed, results);
  return edition ? compareWithStored(entityType, proposed, { entity: edition, confidence: 1 }) : noMatch;
}

function noStoredMatch(): DuplicateCheckResult {
  return { action: "create", match: "none", fields: [], confidence: 0 };
}

/** Match a proposed entity among stored ones by the closest name, and say what a run would do to it. */
export function matchByName(
  entityType: EntityType,
  proposed: Record<string, unknown>,
  stored: EntitySearchResult[],
): DuplicateCheckResult {
  const best = findBestMatch(entityType, proposed, stored);
  return best ? compareWithStored(entityType, proposed, best) : noStoredMatch();
}

const text = (value: unknown): string | undefined => (typeof value === "string" ? value : undefined);

/** What a run would do to the stored entity a proposed one matched. */
function compareWithStored(
  entityType: EntityType,
  proposed: Record<string, unknown>,
  best: { entity: EntitySearchResult; confidence: number },
): DuplicateCheckResult {
  let fieldsToCompare = getFieldsForType(entityType);
  // The API redacts address/zipcode for UNVERIFIED venues (buildVenueResponse),
  // so the search response reads empty for them — comparing would falsely flag an
  // ingested address/zipcode as new_info and force a spurious UPDATE on every
  // re-ingest. Drop them from the comparison for unverified venues; capacity is
  // not redacted, so it stays compared. PSY-1179.
  if (entityType === "venue" && !best.entity.verified) {
    fieldsToCompare = fieldsToCompare.filter(
      (f) => f !== "address" && f !== "zipcode",
    );
  }

  const fields = compareFields(
    best.entity as unknown as Record<string, unknown>,
    proposed,
    fieldsToCompare,
  );

  const action = classifyAction(best.confidence, fields);
  const match = classifyMatch(best.confidence);

  return {
    action,
    match,
    existingId: best.entity.id,
    existingSlug: best.entity.slug,
    existingName: best.entity.name,
    existingPlace: { city: text(best.entity.city), state: text(best.entity.state), country: text(best.entity.country), timezone: text(best.entity.timezone) },
    fields,
    confidence: best.confidence,
  };
}

// -- Public search helpers for use by submit commands -------------------------

/** Search for artists by name. Returns matching results from the API. */
export async function searchArtistsByName(
  client: APIClient,
  name: string,
): Promise<EntitySearchResult[]> {
  return searchArtists(client, name);
}

// -- Show deduplication -------------------------------------------------------

export interface ShowDuplicateResult {
  isDuplicate: boolean;
  existingShowId?: number;
  existingShowSlug?: string;
  /** True when no artist matched and sameTitledNight did. */
  byTitle?: boolean;
  existingEventDate?: string;
  /** For a show that is no duplicate: shows of that night here that may still be it, by a similar title or a text-only name. */
  possible?: string[];
}

interface ShowResponseForDedup {
  id: number;
  slug?: string;
  event_date: string;
  title?: string | null;
  venues?: Array<{ id: number; name: string }>;
  artists?: Array<{ id: number; name: string }>;
  text_acts?: Array<{ name: string }> | null;
}

/** What a show with no artist, or one whose night may be stored without one, is told by. */
export interface NightTitle {
  title?: string;
  /** The text-only names on its bill. */
  textOnly: string[];
}

/**
 * How many shows this check will read before giving up.
 *
 * SITE-WIDE, not per venue. The request carries only the date window, so it
 * returns every visible show on that span across every venue and the venue
 * match happens in JS below. The cap is therefore a ceiling on how many shows
 * the whole site has on one calendar day, not on how many one venue has.
 *
 * It is a bound against an unbounded page walk (a misresolved zone, a seeded
 * database), not a product limit. Exceeding it is reported by
 * `checkShowDuplicate` rather than swallowed, because a silent stop here reads
 * as "not a duplicate" and the run then tries a create that the backend's
 * unique key rejects.
 */
const DEDUP_SCAN_CAP = 600;

/**
 * Extract the calendar date (YYYY-MM-DD) from a date string.
 * Handles full ISO timestamps, date-only strings, etc.
 */
function extractCalendarDate(dateStr: string): string {
  return dateStr.slice(0, 10);
}

/**
 * Compute the UTC query window that covers a show's local calendar day.
 *
 * Shows are stored with their event_date normalized to the venue's local
 * evening time converted to UTC (see `normalizeDate` in submit-show.ts) — e.g.
 * 2026-07-17 at a California (PDT) venue is stored as 2026-07-18T03:00:00Z.
 * A naive `${date}T00:00:00Z`..`${date}T23:59:59Z` window therefore queries the
 * wrong UTC day for every US timezone (20:00 local always crosses into the next
 * UTC day), never matches the stored row, and lets a re-run miss the duplicate —
 * the backend then rejects the re-insert with a 422 SHOW_DUPLICATE.
 *
 * Deriving the window from venue-local 00:00..23:59 (converted to UTC) keeps the
 * dedup check aligned with how the show was actually stored.
 *
 * The zone must be resolved the SAME way `normalizeDate` resolves it, or the
 * window and the row it is looking for drift apart. That is why this takes the
 * venue's timezone too (PSY-1873): once the writer anchors a Leeds show in
 * Europe/London, a Phoenix-derived window is seven hours off and a re-ingest
 * stops recognising its own rows. Callers pass both the one zone they resolved.
 *
 * The DAY goes through `readEventDate` for the same reason, not through a
 * leading-ten-character slice. An `event_date` that states its own zone names a
 * day in the VENUE's calendar, not in UTC: `2026-09-06T01:00:00Z` at a Chicago
 * venue is the evening of September 5, and a window built on the 6th does not
 * contain the row the writer is about to store. That is the shape this CLI
 * itself writes, so the slice missed its own rows.
 */
export function showDedupWindow(
  eventDate: string,
  state?: string,
  timezone?: string,
): { fromDate: string; toDate: string } {
  const zone = resolveVenueTimezone(state, timezone);
  const reading = readEventDate(eventDate, zone);
  const calendarDate = reading ? reading.day : extractCalendarDate(eventDate);
  return {
    fromDate: localTimeToUTC(calendarDate, "00:00", zone),
    toDate: localTimeToUTC(calendarDate, "23:59", zone),
  };
}

/**
 * The name score from which two acts make two shows of one night and room the
 * same show. `ph venue refresh` reads it too, to keep out of its batch file any
 * show the check below would take for a stored one.
 */
export const SAME_SHOW_ACT_SCORE = 0.7;

/**
 * Check if a show is a duplicate by searching for existing shows on the same
 * date with the same venue and at least one overlapping artist, or, when one of
 * the two has no artist, the same title (sameTitledNight).
 *
 * Requires at least one resolved venue ID, and an artist ID/name or a title to check.
 * `timezone` (the matched venue's IANA zone) and `state` (its fallback) align
 * the query window with the venue-timezone normalization applied when the show
 * is created. Pass the same pair the writer will. `sameNight` can turn down a
 * stored start inside that window. Throws a LookupError when a read fails.
 */
export async function checkShowDuplicate(
  client: APIClient,
  eventDate: string,
  resolvedVenueIds: number[],
  resolvedArtistIds: number[],
  resolvedArtistNames: string[],
  state?: string,
  timezone?: string,
  night: NightTitle = { textOnly: [] },
  sameNight: (storedStart: string) => boolean = () => true,
): Promise<ShowDuplicateResult> {
  const noMatch: ShowDuplicateResult = { isDuplicate: false };

  // Need at least one venue ID to check
  if (resolvedVenueIds.length === 0) return noMatch;

  // Need at least one artist identifier, or a title, to compare
  const noArtist = resolvedArtistIds.length === 0 && resolvedArtistNames.length === 0;
  if (noArtist && !night.title) return noMatch;

  // Query shows across the venue-local calendar day (converted to UTC) so the
  // window matches how event_date is stored. See showDedupWindow.
  const { fromDate, toDate } = showDedupWindow(eventDate, state, timezone);

  // `/shows` answers with an ENVELOPE, `{shows, total, limit, offset}`, and
  // pages at 50 by default. Reading it as a bare array yielded [] on every
  // call, so this check reported "not a duplicate" for every show ever put
  // through it and the 422 from the backend's unique key was the only thing
  // catching a re-ingest. Both shapes are accepted here because the bare-array
  // reading is what the code has always claimed the endpoint returns.
  //
  // Paging matters as much as the shape: a busy venue-local day easily
  // exceeds one page, and the duplicate is as likely to be on page two.
  const shows: ShowResponseForDedup[] = [];
  let scanTruncated = false;
  const pageSize = 200;
  for (let offset = 0; offset < DEDUP_SCAN_CAP; offset += pageSize) {
    const result = await lookup(`existing shows on ${eventDate}`, () =>
      client.get<ShowResponseForDedup[] | { shows?: ShowResponseForDedup[]; total?: number }>("/shows", {
        from_date: fromDate,
        to_date: toDate,
        limit: String(pageSize),
        offset: String(offset),
      }),
    );

    const page = Array.isArray(result) ? result : (result?.shows ?? []);
    shows.push(...page);
    if (page.length < pageSize) break;
    scanTruncated = offset + pageSize >= DEDUP_SCAN_CAP;
  }

  if (scanTruncated) {
    // Say it rather than return a quiet "no duplicate": the caller would
    // create a show the backend then refuses on its unique key, and the
    // operator would have no way to tell that from a genuinely new show.
    display.warn(
      `Duplicate check read the first ${DEDUP_SCAN_CAP} shows in this date window and stopped; a duplicate beyond that was not seen.`,
    );
  }

  const possible: string[] = [];
  for (const show of shows) {
    // Check if any venue matches
    const showVenueIds = (show.venues || []).map((v) => v.id);
    const venueOverlap = resolvedVenueIds.some((vid) => showVenueIds.includes(vid));
    if (!venueOverlap || !sameNight(show.event_date)) continue;

    // Check if any artist matches (by ID or fuzzy name)
    const showArtistIds = (show.artists || []).map((a) => a.id);
    const showArtistNames = (show.artists || []).map((a) => a.name);

    const artistIdOverlap = resolvedArtistIds.some((aid) => showArtistIds.includes(aid));
    const artistNameOverlap = resolvedArtistNames.some((name) =>
      showArtistNames.some((existingName) => similarityScore(name, existingName) >= SAME_SHOW_ACT_SCORE),
    );

    const sameTitle = sameTitledNight({ title: night.title, artists: resolvedArtistNames }, { title: show.title, artists: showArtistNames });

    if (artistIdOverlap || artistNameOverlap || sameTitle) {
      return {
        isDuplicate: true,
        existingShowId: show.id,
        existingShowSlug: show.slug,
        existingEventDate: show.event_date,
        ...(artistIdOverlap || artistNameOverlap ? {} : { byTitle: true }),
      };
    }

    const theirText = (show.text_acts ?? []).map((act) => act.name);
    // Text on one bill or on both: two bills of artists were compared above.
    const shares =
      night.textOnly.some((name) => [...showArtistNames, ...theirText].some((other) => sameOnBill(name, other))) ||
      resolvedArtistNames.some((name) => theirText.some((other) => sameOnBill(name, other)));
    const known = (title: string | null | undefined, names: string[]) => [title ?? "", ...names].filter((name) => name !== "");
    const alike =
      (noArtist || showArtistNames.length === 0) &&
      known(night.title, resolvedArtistNames).some((name) => known(show.title, showArtistNames).some((other) => nearName(name, other)));
    if (shares || alike) {
      const names = [show.title, ...showArtistNames, ...theirText].filter(Boolean).join(", ");
      possible.push(`show ${show.id} (${names})`);
    }
  }

  return possible.length > 0 ? { isDuplicate: false, possible } : noMatch;
}
