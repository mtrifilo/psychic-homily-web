import type { EntityType } from "./types";
import { isValidSetType, SET_TYPE_VOCABULARY_CSV } from "./setType";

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

/** Validate artist data. Required: name. */
export function validateArtist(data: unknown): ValidationResult {
  const errors: ValidationError[] = [];

  if (!data || typeof data !== "object") {
    return { valid: false, errors: [{ field: "_root", message: "Data must be an object" }] };
  }

  const d = data as Record<string, unknown>;
  requireField(d, "name", errors);

  return { valid: errors.length === 0, errors };
}

/** Validate venue data. Required: name, city, state. */
export function validateVenue(data: unknown): ValidationResult {
  const errors: ValidationError[] = [];

  if (!data || typeof data !== "object") {
    return { valid: false, errors: [{ field: "_root", message: "Data must be an object" }] };
  }

  const d = data as Record<string, unknown>;
  requireField(d, "name", errors);
  requireField(d, "city", errors);
  requireField(d, "state", errors);

  return { valid: errors.length === 0, errors };
}

/** Validate show data. Required: event_date, city, state, at least 1 artist and 1 venue. */
export function validateShow(data: unknown): ValidationResult {
  const errors: ValidationError[] = [];

  if (!data || typeof data !== "object") {
    return { valid: false, errors: [{ field: "_root", message: "Data must be an object" }] };
  }

  const d = data as Record<string, unknown>;
  requireField(d, "event_date", errors);
  requireField(d, "city", errors);
  requireField(d, "state", errors);

  if (!isNonEmptyArray(d.artists)) {
    errors.push({ field: "artists", message: "At least one artist is required" });
  }

  if (!isNonEmptyArray(d.venues)) {
    errors.push({ field: "venues", message: "At least one venue is required" });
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
  requireField(d, "title", errors);

  if (!isNonEmptyArray(d.artists)) {
    errors.push({ field: "artists", message: "At least one artist is required" });
  }

  const { labels } = d;
  if (labels != null && !(Array.isArray(labels) && labels.every((l) => typeof l === "string"))) {
    errors.push({ field: "labels", message: "labels must be an array of names" });
  }

  return { valid: errors.length === 0, errors };
}

/** Validate label data. Required: name. Optional inline `artists` roster. */
export function validateLabel(data: unknown): ValidationResult {
  const errors: ValidationError[] = [];

  if (!data || typeof data !== "object") {
    return { valid: false, errors: [{ field: "_root", message: "Data must be an object" }] };
  }

  const d = data as Record<string, unknown>;
  requireField(d, "name", errors);

  // Optional inline roster: each entry must be a non-empty name string or an
  // object carrying a name. Deeper per-artist validation happens once the roster
  // is expanded into artist items (see lib/roster.ts), but catch obvious shape
  // errors here so a malformed roster fails fast.
  if (d.artists !== undefined && d.artists !== null) {
    if (!Array.isArray(d.artists)) {
      errors.push({ field: "artists", message: "artists must be an array" });
    } else {
      d.artists.forEach((entry, idx) => {
        const okString = typeof entry === "string" && entry.trim().length > 0;
        const okObject =
          !!entry &&
          typeof entry === "object" &&
          isNonEmptyString((entry as Record<string, unknown>).name);
        if (!okString && !okObject) {
          errors.push({
            field: `artists[${idx}]`,
            message: "each roster entry must be a name string or an object with a name",
          });
        }
      });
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
  requireField(d, "name", errors);
  requireField(d, "series_slug", errors);

  if (d.edition_year === undefined || d.edition_year === null || d.edition_year === "") {
    errors.push({ field: "edition_year", message: "edition_year is required" });
  }

  requireField(d, "start_date", errors);
  requireField(d, "end_date", errors);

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
