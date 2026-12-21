import { APIClient, type JSONReviver } from "../lib/api";
import type { EnvironmentConfig } from "../lib/types";
import * as display from "../lib/display";
import { printable, printableJSON } from "../lib/radio";
import type { StoredEvent } from "../lib/feeds/eventList";

/** API representation of a source-config registry row (mirrors the backend). */
export interface SourceConfigInfo {
  id: number;
  entity_type: string;
  entity_id: number;
  source_url: string | null;
  last_refreshed_at: string | null;
  last_content_hash: string | null;
  consecutive_failures: number;
  fetch_kind: string | null;
  fetch_config: Record<string, unknown> | null;
  recipe_checked_at: string | null;
  last_failure_reason: string | null;
  created_at: string;
  updated_at: string;
}

/**
 * One source as its read route returns it: the row plus the event list its
 * last refresh stamp recorded, null when that stamp recorded none. The list
 * route never carries the list.
 */
export interface SourceDetail extends SourceConfigInfo {
  last_events: StoredEvent[] | null;
}

/** Whether a row came from the read route (getSource), which alone carries last_events. */
export function isSourceDetail(source: SourceConfigInfo): source is SourceDetail {
  return "last_events" in source;
}

const ENTITY_TYPES = ["venue", "label"];

/*
 * The kind shape and the three bounds below mirror the backend's
 * (backend/internal/services/sourceregistry/source_config.go, and the
 * fetch_kind tags in backend/internal/api/handlers/sources/sources.go), so a
 * bad value is refused before it is sent: change them together. No list of known kinds
 * is kept: any kind of this shape is accepted, because kinds change as feeds
 * are measured.
 */
const FETCH_KIND_PATTERN = /^[a-z0-9_-]+$/;
export const MAX_FETCH_KIND_LENGTH = 64;

/** Largest fetch config the backend accepts, in bytes of the JSON sent. */
export const MAX_FETCH_CONFIG_BYTES = 16 * 1024;

/** Longest failure reason the backend accepts, in characters after trimming. */
export const MAX_FAILURE_REASON_LENGTH = 1000;

/**
 * A JSON.parse reviver that keeps any number whose JavaScript value would not
 * write back as the same text (an integer above 2^53, a decimal with more
 * digits than a double holds) as raw JSON, so JSON.stringify emits its
 * original digits. A fetch config is opaque: a feed id must reach the server,
 * and come back from it, exactly as written.
 */
export const keepExactNumbers: JSONReviver = (_key, value, context) => {
  if (typeof value === "number" && context?.source !== undefined && JSON.stringify(value) !== context.source) {
    return (JSON as unknown as { rawJSON(text: string): unknown }).rawJSON(context.source);
  }
  return value;
};

export interface StaleOptions {
  limit?: string | number;
  maxFailures?: string | number;
}

/**
 * Validate and normalize an (entity_type, entity_id) pair. Throws on bad input
 * so the CLI wrappers can surface a clean error; the testable cores stay pure.
 */
export function parseEntity(entityType: string, entityId: string): { entityType: string; entityId: number } {
  if (!ENTITY_TYPES.includes(entityType)) {
    throw new Error(`Invalid entity type "${entityType}". Must be one of: ${ENTITY_TYPES.join(", ")}`);
  }
  const id = Number(entityId);
  if (!Number.isInteger(id) || id <= 0) {
    throw new Error(`entity_id must be a positive integer, got "${entityId}"`);
  }
  return { entityType, entityId: id };
}

/** Throw unless `kind` is a non-empty lower-case kind of a-z, 0-9, _ and -. */
export function validateFetchKind(kind: string): string {
  if (kind.length > MAX_FETCH_KIND_LENGTH) {
    throw new Error(`--kind is longer than ${MAX_FETCH_KIND_LENGTH} characters`);
  }
  if (!FETCH_KIND_PATTERN.test(kind)) {
    throw new Error(`--kind must be non-empty and use only a-z, 0-9, _ and -, got "${printable(kind)}"`);
  }
  return kind;
}

/**
 * Parse the text of a --config-file. It must be one JSON object no larger than
 * MAX_FETCH_CONFIG_BYTES once serialized, which is the form the request body
 * carries. Errors never quote the config.
 */
export function parseFetchConfig(text: string): Record<string, unknown> {
  let parsed: unknown;
  try {
    parsed = JSON.parse(text, keepExactNumbers as (key: string, value: unknown) => unknown);
  } catch {
    throw new Error("--config-file is not valid JSON");
  }
  if (parsed === null || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw new Error("--config-file must hold a JSON object");
  }
  const size = Buffer.byteLength(JSON.stringify(parsed), "utf8");
  if (size > MAX_FETCH_CONFIG_BYTES) {
    throw new Error(`--config-file is ${size} bytes as JSON; the limit is ${MAX_FETCH_CONFIG_BYTES}`);
  }
  return parsed as Record<string, unknown>;
}

/**
 * Read and parse a --config-file. An empty path is refused rather than read as
 * "no config", because a recipe write replaces the stored config and an unset
 * shell variable must not erase it.
 */
export async function readFetchConfigFile(path: string): Promise<Record<string, unknown>> {
  if (path.trim() === "") throw new Error("--config-file is empty");
  const file = Bun.file(path);
  if (!(await file.exists())) throw new Error(`--config-file not found: ${path}`);
  return parseFetchConfig(await file.text());
}

/** Trim a failure reason; a blank one is no reason. Throws when too long. */
export function normalizeFailureReason(reason: string | undefined): string | undefined {
  const trimmed = reason?.trim();
  if (!trimmed) return undefined;
  if ([...trimmed].length > MAX_FAILURE_REASON_LENGTH) {
    throw new Error(`--reason is longer than ${MAX_FAILURE_REASON_LENGTH} characters`);
  }
  return trimmed;
}

/**
 * A failure reason cut to MAX_FAILURE_REASON_LENGTH characters, for a reason a
 * script composes from feed text, where refusing the whole record would lose it.
 */
export function truncateFailureReason(reason: string): string {
  const chars = [...reason];
  return chars.length <= MAX_FAILURE_REASON_LENGTH ? reason : `${chars.slice(0, MAX_FAILURE_REASON_LENGTH - 3).join("")}...`;
}

/** Table rows for `ph sources stale`, header first. Server text is made printable. */
export function staleRows(sources: SourceConfigInfo[]): string[][] {
  const rows: string[][] = [["TYPE", "ID", "LAST REFRESHED", "FAILS", "KIND", "SOURCE URL", "LAST FAILURE"]];
  for (const s of sources) {
    rows.push([
      s.entity_type,
      String(s.entity_id),
      s.last_refreshed_at ? s.last_refreshed_at.slice(0, 10) : "never",
      String(s.consecutive_failures),
      printable(s.fetch_kind ?? "-"),
      printable((s.source_url ?? "").slice(0, 60)),
      printable((s.last_failure_reason ?? "").slice(0, 60)),
    ]);
  }
  return rows;
}

// --- Testable cores (take a client) ---

/** Fetch the stalest registered sources (stalest first). */
export async function listStale(client: APIClient, opts: StaleOptions): Promise<SourceConfigInfo[]> {
  const params: Record<string, string> = {};
  if (opts.limit !== undefined && opts.limit !== "") params.limit = String(opts.limit);
  if (opts.maxFailures !== undefined && opts.maxFailures !== "") params.max_failures = String(opts.maxFailures);
  const res = await client.get<{ sources: SourceConfigInfo[]; count: number }>("/admin/sources", params);
  return res.sources ?? [];
}

/** Register or update a source for a venue/label. */
export async function registerSource(
  client: APIClient,
  entityType: string,
  entityId: string,
  sourceUrl?: string,
): Promise<SourceConfigInfo> {
  const { entityType: t, entityId: id } = parseEntity(entityType, entityId);
  const body: Record<string, unknown> = { entity_type: t, entity_id: id };
  if (sourceUrl) body.source_url = sourceUrl;
  return client.put<SourceConfigInfo>("/admin/sources", body);
}

/**
 * Stamp a successful refresh (sets last_refreshed_at, resets failures). The
 * stamp replaces the stored event list with `events`; without them it clears
 * the stored list, so a list never outlives the stamp that recorded it.
 */
export async function recordRefresh(
  client: APIClient,
  entityType: string,
  entityId: string,
  contentHash?: string,
  events?: StoredEvent[],
): Promise<SourceConfigInfo> {
  const { entityType: t, entityId: id } = parseEntity(entityType, entityId);
  const body: Record<string, unknown> = { entity_type: t, entity_id: id };
  if (contentHash) body.content_hash = contentHash;
  if (events !== undefined) body.events = events;
  return client.post<SourceConfigInfo>("/admin/sources/refresh", body);
}

/**
 * Fetch one registered source with its recipe, failure state and stored event
 * list. A response with no list array (a server from before lists were
 * stored) reads as no stored list.
 */
export async function getSource(client: APIClient, entityType: string, entityId: string): Promise<SourceDetail> {
  const { entityType: t, entityId: id } = parseEntity(entityType, entityId);
  const row = await client.get<SourceDetail>(`/admin/sources/${t}/${id}`, undefined, keepExactNumbers);
  return { ...row, last_events: Array.isArray(row.last_events) ? row.last_events : null };
}

/**
 * Replace a source's whole fetch recipe. Without a config the stored config
 * becomes null. The backend stamps recipe_checked_at.
 */
export async function setRecipe(
  client: APIClient,
  entityType: string,
  entityId: string,
  kind: string,
  config?: Record<string, unknown>,
): Promise<SourceConfigInfo> {
  const { entityType: t, entityId: id } = parseEntity(entityType, entityId);
  const body: Record<string, unknown> = { entity_type: t, entity_id: id, fetch_kind: validateFetchKind(kind) };
  if (config !== undefined) body.fetch_config = config;
  return client.put<SourceConfigInfo>("/admin/sources/recipe", body);
}

/**
 * Record a failed refresh: raises consecutive_failures and stores the reason.
 * Without a reason the backend clears any older one.
 */
export async function recordFailure(
  client: APIClient,
  entityType: string,
  entityId: string,
  reason?: string,
): Promise<SourceConfigInfo> {
  const { entityType: t, entityId: id } = parseEntity(entityType, entityId);
  const body: Record<string, unknown> = { entity_type: t, entity_id: id };
  const normalized = normalizeFailureReason(reason);
  if (normalized !== undefined) body.reason = normalized;
  return client.post<SourceConfigInfo>("/admin/sources/failure", body);
}

// --- CLI wrappers (build the client, render, exit on error) ---

function fail(err: unknown): never {
  display.error(err instanceof Error ? err.message : String(err));
  process.exit(1);
}

export async function runSourcesStale(env: EnvironmentConfig, opts: StaleOptions): Promise<void> {
  const client = new APIClient(env);
  try {
    const sources = await listStale(client, opts);
    if (sources.length === 0) {
      display.info("No source configs registered.");
      return;
    }
    display.table(staleRows(sources));
    display.info(`${sources.length} source(s), stalest first`);
  } catch (err) {
    fail(err);
  }
}

export async function runSourcesRegister(
  entityType: string,
  entityId: string,
  sourceUrl: string | undefined,
  env: EnvironmentConfig,
): Promise<void> {
  const client = new APIClient(env);
  try {
    const out = await registerSource(client, entityType, entityId, sourceUrl);
    display.success(`Registered ${out.entity_type} ${out.entity_id}${out.source_url ? ` → ${out.source_url}` : ""}`);
  } catch (err) {
    fail(err);
  }
}

export async function runSourcesRefresh(
  entityType: string,
  entityId: string,
  env: EnvironmentConfig,
  opts: { contentHash?: string },
): Promise<void> {
  const client = new APIClient(env);
  try {
    const out = await recordRefresh(client, entityType, entityId, opts.contentHash);
    display.success(`Stamped refresh for ${out.entity_type} ${out.entity_id} (failures reset; stored event list cleared)`);
  } catch (err) {
    fail(err);
  }
}

export async function runSourcesShow(
  entityType: string,
  entityId: string,
  env: EnvironmentConfig,
  opts: { json?: boolean },
): Promise<void> {
  const client = new APIClient(env);
  try {
    const s = await getSource(client, entityType, entityId);
    if (opts.json) {
      process.stdout.write(`${printableJSON(s)}\n`);
      return;
    }
    display.header(`${s.entity_type} ${s.entity_id}`);
    display.kv("source url", printable(s.source_url ?? "-"));
    display.kv("last refreshed", s.last_refreshed_at ?? "never");
    display.kv("stored events", s.last_events === null ? "none" : String(s.last_events.length));
    display.kv("failures", String(s.consecutive_failures));
    display.kv("last failure", printable(s.last_failure_reason ?? "-"));
    display.kv("fetch kind", printable(s.fetch_kind ?? "-"));
    display.kv("recipe checked", s.recipe_checked_at ?? "never");
    display.kv("fetch config", s.fetch_config ? printableJSON(s.fetch_config) : "-");
  } catch (err) {
    fail(err);
  }
}

export async function runSourcesRecipe(
  entityType: string,
  entityId: string,
  env: EnvironmentConfig,
  opts: { kind: string; configFile: string },
): Promise<void> {
  const client = new APIClient(env);
  try {
    const config = await readFetchConfigFile(opts.configFile);
    const out = await setRecipe(client, entityType, entityId, opts.kind, config);
    display.success(
      `Set recipe for ${out.entity_type} ${out.entity_id}: ${printable(out.fetch_kind ?? "")}${out.fetch_config ? " with config" : ", no config"}`,
    );
  } catch (err) {
    fail(err);
  }
}

export async function runSourcesFail(
  entityType: string,
  entityId: string,
  env: EnvironmentConfig,
  opts: { reason?: string },
): Promise<void> {
  const client = new APIClient(env);
  try {
    const out = await recordFailure(client, entityType, entityId, opts.reason);
    display.success(
      `Recorded failure for ${out.entity_type} ${out.entity_id} (${out.consecutive_failures} in a row)`,
    );
  } catch (err) {
    fail(err);
  }
}
