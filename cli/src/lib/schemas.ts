import type { EntityType } from "./types";
import { settledActProblem } from "./settledAct";
import { isValidSetType, SET_TYPE_VOCABULARY_CSV } from "./setType";
import { isUnitedStates } from "./regions";
import { readEventDate } from "./showTimes";
import { sourceUrlProblem } from "./sourceUrl";
import { ARTIST_OR_TITLE, nightMarksProblem, textOnlyProblem, textOnlyTwin } from "./textActs";

/**
 * The most characters `state` holds on shows, venues and artists: the columns
 * are VARCHAR(10) (backend/db/migrations/000001_create_initial_schema.up.sql).
 * Labels and festivals have wider columns.
 */
export const STATE_MAX_LENGTH = 10;

/** Prices the API accepts: MinShowPrice and MaxShowPrice in backend/internal/services/contracts/catalog.go. */
export const MIN_SHOW_PRICE = 0;
export const MAX_SHOW_PRICE = 10000;

/** maxShowArtists and maxShowVenues in backend/internal/api/handlers/catalog/show.go. */
export const MAX_SHOW_ARTISTS = 50;
export const MAX_SHOW_VENUES = 10;

/** A plain number counts characters; where the API's handler counts UTF-8 bytes, so does the limit. */
type TextLimit = number | { bytes: number };

const SOCIAL_LIMITS = {
  instagram: 255,
  facebook: 255,
  twitter: 255,
  youtube: 255,
  spotify: 255,
  soundcloud: 255,
  bandcamp: 255,
  website: 255,
};

/**
 * The longest text the API or its column accepts, per field, from the create
 * bodies in backend/internal/api/handlers/catalog (artist.go, venue.go,
 * show.go). Tests compare them with that code.
 */
export const ARTIST_LIMITS = {
  name: 255,
  city: 100,
  state: STATE_MAX_LENGTH,
  country: 100,
  description: { bytes: 5000 },
  ...SOCIAL_LIMITS,
};
export const VENUE_LIMITS = { ...ARTIST_LIMITS, address: 500, zipcode: 20 };
export const SHOW_LIMITS = {
  title: { bytes: 255 },
  city: 255,
  state: STATE_MAX_LENGTH,
  age_requirement: { bytes: 50 },
  description: { bytes: 5000 },
  ticket_url: { bytes: 500 },
};
export const SHOW_ARTIST_LIMITS = { name: { bytes: 255 } };
export const SHOW_VENUE_LIMITS = { name: { bytes: 255 }, city: 255, state: STATE_MAX_LENGTH, address: 500 };

const STATE_RULE =
  'state holds a short region code (AZ, NSW, ON), or "" for a place outside the US that has none; ' +
  "a country name goes in the venue's or artist's country";

export interface ValidationError {
  field: string;
  message: string;
}

export interface ValidationResult {
  valid: boolean;
  errors: ValidationError[];
}

export function isNonEmptyString(value: unknown): value is string {
  return typeof value === "string" && value.trim().length > 0;
}

function isNonEmptyArray(value: unknown): boolean {
  return Array.isArray(value) && value.length > 0;
}

function requireField(
  data: Record<string, unknown>,
  field: string,
  errors: ValidationError[],
  message?: string,
): void {
  if (!isNonEmptyString(data[field])) {
    errors.push({
      field,
      message: message || `${field} is required`,
    });
  }
}

/** Each entry of an optional list must be an object with a name, or a bare name where allowed. */
function checkNamedList(
  data: Record<string, unknown>,
  field: string,
  errors: ValidationError[],
  options: { bareNames: boolean },
): void {
  const list = data[field];
  if (list === undefined || list === null || list === "") return;
  if (!Array.isArray(list)) {
    errors.push({ field, message: `${field} must be an array` });
    return;
  }
  list.forEach((entry, index) => {
    if (options.bareNames && typeof entry === "string") return;
    if (isNonEmptyString((entry as Record<string, unknown> | null)?.name)) return;
    const shape = options.bareNames ? "a name or an object with a name" : "an object with a name";
    errors.push({ field: `${field}[${index}]`, message: `must be ${shape}` });
  });
}

/** The entries of a list that are objects, with their index; the others are reported elsewhere. */
function listOfObjects(list: unknown): [number, Record<string, unknown>][] {
  if (!Array.isArray(list)) return [];
  return [...list.entries()].filter(([, entry]) => entry && typeof entry === "object");
}

/** Refuse text the API would: a value that is not text, or one over its limit. */
function checkTextLimits(
  data: Record<string, unknown>,
  limits: Record<string, TextLimit>,
  errors: ValidationError[],
  prefix = "",
): void {
  for (const [name, limit] of Object.entries(limits)) {
    const value = data[name];
    if (value === undefined || value === null) continue;
    const field = prefix + name;
    if (typeof value !== "string") {
      errors.push({ field, message: `must be text, got ${JSON.stringify(value)}` });
      continue;
    }
    const [length, max, unit] =
      typeof limit === "number"
        ? [[...value].length, limit, "characters"]
        : [Buffer.byteLength(value), limit.bytes, "bytes"];
    if (length <= max) continue;
    const shown = value.length > 60 ? `${value.slice(0, 60)}...` : value;
    const rule = name === "state" ? `. ${STATE_RULE}` : "";
    errors.push({ field, message: `"${shown}" is ${length} ${unit}, the limit is ${max}${rule}` });
  }
}

/** The API refuses a social link without its scheme, such as a bare "@handle". */
function checkSocialLinks(data: Record<string, unknown>, errors: ValidationError[]): void {
  for (const field of Object.keys(SOCIAL_LIMITS)) {
    const value = data[field];
    if (typeof value !== "string" || value === "" || /^https?:\/\//i.test(value)) continue;
    errors.push({ field, message: `"${value.slice(0, 60)}" must be a full URL (http:// or https://)` });
  }
}

/**
 * `state` has to be stated, and "" states that the place has no region code.
 * A missing key says nothing, so it is refused.
 */
function requireState(data: Record<string, unknown>, errors: ValidationError[], prefix = ""): void {
  const { state } = data;
  if (state === "" || isNonEmptyString(state)) return;
  if (state !== undefined && state !== null && typeof state !== "string") return; // checkTextLimits reports it
  errors.push({ field: `${prefix}state`, message: `state is required. ${STATE_RULE}` });
}

/** Each entry of a list of artists must be a name or an object with one, never blank. */
function checkArtistNames(list: unknown[], errors: ValidationError[], message: string): void {
  list.forEach((entry, index) => {
    if (isNonEmptyString(entry) || isNonEmptyString((entry as Record<string, unknown> | null)?.name)) return;
    errors.push({ field: `artists[${index}]`, message });
  });
}

/** Tags are read outside the per-item error handling, so a malformed one must fail its item here. */
function checkTags(data: Record<string, unknown>, errors: ValidationError[]): void {
  checkNamedList(data, "tags", errors, { bareNames: true });
}

/** Validate artist data. Required: name. */
export function validateArtist(data: unknown): ValidationResult {
  const errors: ValidationError[] = [];

  if (!data || typeof data !== "object") {
    return { valid: false, errors: [{ field: "_root", message: "Data must be an object" }] };
  }

  const d = data as Record<string, unknown>;
  checkTags(d, errors);
  requireField(d, "name", errors);
  checkTextLimits(d, ARTIST_LIMITS, errors);
  checkSocialLinks(d, errors);

  return { valid: errors.length === 0, errors };
}

/** Validate venue data. Required: name, city, state; a venue with an empty state needs its non-US country. */
export function validateVenue(data: unknown): ValidationResult {
  const errors: ValidationError[] = [];

  if (!data || typeof data !== "object") {
    return { valid: false, errors: [{ field: "_root", message: "Data must be an object" }] };
  }

  const d = data as Record<string, unknown>;
  checkTags(d, errors);
  requireField(d, "name", errors);
  requireField(d, "city", errors);
  requireState(d, errors);
  if (d.state === "" && (!isNonEmptyString(d.country) || isUnitedStates(d.country))) {
    errors.push({ field: "state", message: `state is empty and country names no place outside the US. ${STATE_RULE}` });
  }
  checkTextLimits(d, VENUE_LIMITS, errors);
  checkSocialLinks(d, errors);

  return { valid: errors.length === 0, errors };
}

/**
 * A show is named by an artist or by its title; a text-only name does not name
 * it. Without an artist the list still has to be there, so that a misspelled
 * key does not become a night on which nobody plays.
 */
function checkShowIsNamed(d: Record<string, unknown>, errors: ValidationError[]): void {
  const hasArtist = Array.isArray(d.artists) && d.artists.some((act) => (act as Record<string, unknown> | null)?.text_only !== true);
  if (!hasArtist && !isNonEmptyString(d.title)) errors.push({ field: "artists", message: ARTIST_OR_TITLE });
  else if (!Array.isArray(d.artists)) {
    errors.push({ field: "artists", message: 'artists is required. Give "artists": [] when the source names nobody who performs' });
  }
}

/**
 * Refuses marks that would be read as something else: the API's own key for
 * text-only names, which ph does not read, a mark that does not read, and one name on the bill as text and once more, of which the API keeps one
 * or none.
 */
function checkTextOnlyNames(d: Record<string, unknown>, errors: ValidationError[]): void {
  if (d.text_acts !== undefined) {
    errors.push({ field: "text_acts", message: 'put these names in artists, in bill order, each with "text_only": true' });
  }
  const acts = listOfObjects(d.artists);
  for (const [index, act] of acts) {
    const problem = textOnlyProblem(act);
    if (problem) errors.push({ field: `artists[${index}]`, message: problem });
  }
  const twin = textOnlyTwin(acts.map(([, act]) => act));
  if (twin) errors.push({ field: "artists", message: twin });
}

/** Validate show data. Required: event_date, city, state, 1 venue, and an artist or a title. */
export function validateShow(data: unknown): ValidationResult {
  const errors: ValidationError[] = [];

  if (!data || typeof data !== "object") {
    return { valid: false, errors: [{ field: "_root", message: "Data must be an object" }] };
  }

  const d = data as Record<string, unknown>;
  checkTags(d, errors);
  requireField(d, "event_date", errors);
  // The zone does not decide whether a date can be read.
  if (isNonEmptyString(d.event_date) && readEventDate(d.event_date, "UTC") === null) {
    errors.push({ field: "event_date", message: `"${d.event_date.slice(0, 60)}" is not a date; use YYYY-MM-DD` });
  }
  requireField(d, "city", errors);
  requireState(d, errors);
  checkTextLimits(d, SHOW_LIMITS, errors);
  checkShowIsNamed(d, errors);
  checkTextOnlyNames(d, errors);
  const marks = nightMarksProblem(d);
  if (marks) errors.push({ field: "night", message: marks });
  for (const field of ["price", "door_price"]) {
    const price = d[field];
    if (price === undefined || price === null) continue;
    if (typeof price !== "number" || !(price >= MIN_SHOW_PRICE && price <= MAX_SHOW_PRICE)) {
      errors.push({
        field,
        message: `must be a number from ${MIN_SHOW_PRICE} to ${MAX_SHOW_PRICE}, got ${JSON.stringify(price)}; leave it out when the source states none`,
      });
    }
  }

  if (!isNonEmptyArray(d.venues)) {
    errors.push({ field: "venues", message: "At least one venue is required" });
  }
  checkNamedList(d, "artists", errors, { bareNames: false });
  checkNamedList(d, "venues", errors, { bareNames: false });
  for (const [field, max] of [["artists", MAX_SHOW_ARTISTS], ["venues", MAX_SHOW_VENUES]] as const) {
    const list = d[field];
    if (Array.isArray(list) && list.length > max) {
      errors.push({ field, message: `${list.length} ${field}, the limit is ${max}` });
    }
  }
  for (const [index, act] of listOfObjects(d.artists)) {
    if (act.text_only !== true) checkTextLimits(act, SHOW_ARTIST_LIMITS, errors, `artists[${index}].`);
  }
  for (const [index, venue] of listOfObjects(d.venues)) {
    const prefix = `venues[${index}].`;
    if (!isNonEmptyString(venue.city)) errors.push({ field: `${prefix}city`, message: "city is required" });
    requireState(venue, errors, prefix);
    checkTextLimits(venue, SHOW_VENUE_LIMITS, errors, prefix);
  }

  // Optional ticket_url validation
  if (d.ticket_url !== undefined && d.ticket_url !== null && d.ticket_url !== "") {
    const url = String(d.ticket_url);
    if (!url.startsWith("http://") && !url.startsWith("https://")) {
      errors.push({ field: "ticket_url", message: "ticket_url must be a valid URL (http:// or https://)" });
    }
  }

  // A bill role the API would refuse fails the show here rather than being
  // dropped from the payload, which would create the act with its slot silently
  // unknown.
  if (Array.isArray(d.artists)) {
    d.artists.forEach((artist, index) => {
      if (!artist || typeof artist !== "object") return;
      const unsettled = settledActProblem(artist as Record<string, unknown>);
      if (unsettled) errors.push({ field: `artists[${index}]`, message: unsettled });
      const stated = (artist as Record<string, unknown>).set_type;
      if (stated === undefined || stated === null || stated === "") return;
      if (typeof stated === "string" && isValidSetType(stated)) return;
      errors.push({
        field: `artists[${index}].set_type`,
        message: `"${String(stated)}" is not a valid bill role (allowed: ${SET_TYPE_VOCABULARY_CSV})`,
      });
    });
  }

  return { valid: errors.length === 0, errors };
}

/** Validate release data. Required: title, at least 1 artist. */
export function validateRelease(data: unknown): ValidationResult {
  const errors: ValidationError[] = [];

  if (!data || typeof data !== "object") {
    return { valid: false, errors: [{ field: "_root", message: "Data must be an object" }] };
  }

  const d = data as Record<string, unknown>;
  checkTags(d, errors);
  requireField(d, "title", errors);

  if (!isNonEmptyArray(d.artists)) {
    errors.push({ field: "artists", message: "At least one artist is required" });
  } else {
    checkArtistNames(d.artists as unknown[], errors, "must be a name or an object with a name");
  }

  const links = d.external_links || undefined;
  const isLink = (link: unknown) =>
    isNonEmptyString((link as Record<string, unknown> | null)?.platform) &&
    isNonEmptyString((link as Record<string, unknown> | null)?.url);
  if (links !== undefined && !(Array.isArray(links) && links.every(isLink))) {
    errors.push({ field: "external_links", message: "external_links must be an array of objects with a platform and a url" });
  }

  checkReleaseLabels(d.labels, errors);

  return { valid: errors.length === 0, errors };
}

/**
 * A label is a name, or a name with the address of the page that names it for
 * the release. An empty address counts as none, which is not an error.
 */
function checkReleaseLabels(labels: unknown, errors: ValidationError[]): void {
  if (labels === undefined || labels === null) return;
  const isLabel = (label: unknown) =>
    typeof label === "string" || isNonEmptyString((label as Record<string, unknown> | null)?.name);
  if (!Array.isArray(labels) || !labels.every(isLabel)) {
    errors.push({ field: "labels", message: "labels must be an array of names, or of objects with a name and a source_url" });
    return;
  }
  labels.forEach((label, index) => {
    const source = typeof label === "string" ? undefined : label.source_url;
    if (source === undefined || source === null) return;
    const problem = typeof source === "string"
      ? source.trim() && sourceUrlProblem(source, "a label's source_url")
      : "a label's source_url must be text";
    if (problem) errors.push({ field: `labels[${index}].source_url`, message: problem });
  });
}

/** Validate label data. Required: name. Optional inline `artists` roster. */
export function validateLabel(data: unknown): ValidationResult {
  const errors: ValidationError[] = [];

  if (!data || typeof data !== "object") {
    return { valid: false, errors: [{ field: "_root", message: "Data must be an object" }] };
  }

  const d = data as Record<string, unknown>;
  checkTags(d, errors);
  requireField(d, "name", errors);

  // Optional inline roster: each entry must be a non-empty name string or an
  // object carrying a name. Deeper per-artist validation happens once the roster
  // is expanded into artist items (see lib/roster.ts), but catch obvious shape
  // errors here so a malformed roster fails fast.
  if (d.artists !== undefined && d.artists !== null) {
    if (!Array.isArray(d.artists)) {
      errors.push({ field: "artists", message: "artists must be an array" });
    } else {
      checkArtistNames(d.artists, errors, "each roster entry must be a name string or an object with a name");
    }
  }

  return { valid: errors.length === 0, errors };
}

/** Validate festival data. Required: name, series_slug, edition_year, start_date, end_date. */
export function validateFestival(data: unknown): ValidationResult {
  const errors: ValidationError[] = [];

  if (!data || typeof data !== "object") {
    return { valid: false, errors: [{ field: "_root", message: "Data must be an object" }] };
  }

  const d = data as Record<string, unknown>;
  checkTags(d, errors);
  requireField(d, "name", errors);
  requireField(d, "series_slug", errors);

  if (d.edition_year === undefined || d.edition_year === null || d.edition_year === "") {
    errors.push({ field: "edition_year", message: "edition_year is required" });
  }

  requireField(d, "start_date", errors);
  requireField(d, "end_date", errors);
  // Each lineup entry is checked by lineupInputProblem.
  if (d.artists !== undefined && d.artists !== null && !Array.isArray(d.artists)) {
    errors.push({ field: "artists", message: "artists must be an array" });
  }
  checkNamedList(d, "venues", errors, { bareNames: false });

  return { valid: errors.length === 0, errors };
}

/** Validate any entity by type. */
export function validateEntity(entityType: EntityType, data: unknown): ValidationResult {
  switch (entityType) {
    case "artist":
      return validateArtist(data);
    case "venue":
      return validateVenue(data);
    case "show":
      return validateShow(data);
    case "release":
      return validateRelease(data);
    case "label":
      return validateLabel(data);
    case "festival":
      return validateFestival(data);
    default: {
      const _exhaustive: never = entityType;
      return { valid: false, errors: [{ field: "_root", message: `Unknown entity type: ${_exhaustive}` }] };
    }
  }
}
