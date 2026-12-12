import { createHash, timingSafeEqual } from 'node:crypto'
import * as Sentry from '@sentry/nextjs'
import { safeRevalidatePath } from './revalidate-entity'
import { OUT_OF_BAND_SEGMENTS, outOfBandPages } from './revalidation-paths'

/**
 * Auth, validation and fan-out for the out-of-band ISR revalidation endpoint
 * (PSY-1691). The route handler at app/api/internal/revalidate/route.ts is a
 * thin shell over this module — Next.js route files may only export handlers
 * and segment config, so the testable pieces live here.
 *
 * Context: browser mutations go through app/api/[...path]/route.ts, which
 * revalidates affected pages via lib/proxy-revalidation.ts. Backend-originated
 * writes — the `ph` ingest CLI today, discovery/radio jobs later — talk to the
 * Go API directly, so nothing revalidates and the change stays invisible for
 * up to the page's revalidate window (1h for entity pages). A deploy does NOT
 * shorten that: the Data Cache survives a rebuild, so only the timer or an
 * on-demand revalidate busts it (measured in PSY-1650; see the cacheComponents
 * note in next.config.ts). This endpoint is the on-demand path.
 *
 * Callers are fire-and-forget: they log failures and never fail the write that
 * triggered them. So this module is deliberately lenient about the CONTENTS of
 * a batch (unusable entries are skipped and counted, so one bad slug cannot
 * drop a whole ingest run's revalidation) and strict about its SHAPE (a
 * malformed envelope is a caller bug and answers 400).
 */

/**
 * Header carrying the caller's secret. The backend's admin bypass reads a
 * header of the same name, but only INTERNAL_API_SECRET is accepted there.
 */
export const SECRET_HEADER = 'x-internal-secret'

/**
 * Max entities per request. Callers chunk larger runs. Bounds the work one
 * request can queue and keeps the body small enough to read into memory.
 */
export const MAX_ENTITIES_PER_REQUEST = 100

/**
 * Max request body bytes. 100 entries of {type, slug} is well under 16 KB.
 *
 * This bounds JSON.parse and the work after it, NOT the read: the runtime has
 * already buffered the body by the time we can measure it. The route's
 * Content-Length pre-check rejects an HONEST oversized request before the read,
 * but Content-Length is optional and caller-supplied, so this is the guarantee.
 * Both checks sit behind auth, so an anonymous caller reaches neither.
 */
export const MAX_BODY_BYTES = 64 * 1024

/** Longest slug accepted. Backend slugs are far shorter; this is a guard. */
const MAX_SLUG_LENGTH = 200

/**
 * Backend slugs are lowercase alphanumerics joined by single hyphens, with no
 * leading or trailing hyphen (backend/internal/utils/slug.go). Enforcing that
 * shape is what keeps `/`, `.`, `%` and `[` out of the string that reaches
 * revalidatePath — no traversal to another route, and no way to smuggle a
 * `[slug]` route pattern in and blow away a whole route's cache.
 */
const SLUG_PATTERN = /^[a-z0-9]+(?:-[a-z0-9]+)*$/

/** One entity an out-of-band write touched. */
interface TouchedEntity {
  /** Singular entity type: a key of OUT_OF_BAND_SEGMENTS. */
  type: string
  slug: string
  /**
   * True when the write changed the entity's NAME, which also stales every
   * page embedding that name. Defaults to false: see outOfBandPages in
   * lib/revalidation-paths.ts for why the cascade is opt-in.
   */
  renamed: boolean
}

export interface RevalidateResult {
  /** Entities accepted and resolved to paths. */
  accepted: number
  /** Entities dropped as unusable (unknown type or malformed slug). */
  skipped: number
  /** Distinct paths revalidated. */
  paths: number
}

// ---------------------------------------------------------------------------
// Auth
// ---------------------------------------------------------------------------

/**
 * The secrets that authorize a caller, with '' for an unset variable or a
 * PAGE_REFRESH_SECRET under the floor. Either one is enough.
 *
 * - INTERNAL_API_SECRET: the operator's secret, the one the `ph` CLI sends. The
 *   backend's admin bypass accepts the same value, so it is admin-capable.
 * - PAGE_REFRESH_SECRET: a secret that authorizes this endpoint and nothing
 *   else, for automated senders that must not hold an admin-capable value.
 *
 * Read by literal name: a computed `process.env` lookup is not inlined on
 * every runtime.
 */
function acceptedSecrets(): string[] {
  return [
    process.env.INTERNAL_API_SECRET || '',
    usableRefreshSecret(process.env.PAGE_REFRESH_SECRET || ''),
  ]
}

/**
 * Shortest PAGE_REFRESH_SECRET that authorizes a caller: the same floor the
 * backend applies to INTERNAL_API_SECRET (`minInternalAPISecretLength` in
 * backend/internal/config/config.go).
 */
export const MIN_PAGE_REFRESH_SECRET_LENGTH = 32

/**
 * The configured refresh secret, or '' when it is shorter than the floor. A
 * too-short value is treated as unset, so it never authorizes, and the state
 * is reported once. Only the configured value is measured, never the caller's.
 */
function usableRefreshSecret(configured: string): string {
  if (configured === '' || configured.length >= MIN_PAGE_REFRESH_SECRET_LENGTH) {
    return configured
  }
  reportShortRefreshSecretOnce()
  return ''
}

/**
 * Constant-time check of the caller's secret against every accepted variable.
 *
 * An unset or empty variable never matches, nor does a PAGE_REFRESH_SECRET
 * under the floor, so with none usable the endpoint is inert rather than open.
 *
 * Every variable is hashed and compared whether it is set or not, and the loop
 * never stops early, so the time taken does not say which variable matched or
 * which ones are set. Both sides are SHA-256'd first because `timingSafeEqual`
 * throws on a length mismatch, and returning early on that would leak the
 * secret's length.
 */
export function isAuthorized(provided: string | null | undefined): boolean {
  const configured = acceptedSecrets()
  if (configured.every((secret) => secret === '')) reportUnconfiguredOnce()
  if (!provided) return false

  const providedDigest = sha256(provided)
  let matched = false
  for (const secret of configured) {
    const equal = timingSafeEqual(providedDigest, sha256(secret))
    matched = (equal && secret !== '') || matched
  }
  return matched
}

/**
 * Having no accepted secret set is a static deployment fact, not a per-request
 * event.
 * Reporting it on every call would let anyone who finds this URL turn an
 * anonymous request loop into unbounded Sentry volume — and a misconfigured
 * deployment (Vercel Preview, most likely) is exactly where that bites.
 * Module scope means once per server instance, which is the right cadence.
 */
let reportedUnconfigured = false

function reportUnconfiguredOnce(): void {
  if (reportedUnconfigured) return
  reportedUnconfigured = true
  Sentry.captureMessage(
    'internal-revalidate: INTERNAL_API_SECRET and PAGE_REFRESH_SECRET unset, rejecting all callers',
    {
      level: 'warning',
      tags: { service: 'isr-revalidation', source: 'internal-revalidate' },
    }
  )
}

/**
 * A too-short refresh secret is a static deployment fact too, reported once
 * per server instance for the same reason. The message names the variable and
 * the floor, never the value.
 */
let reportedShortRefreshSecret = false

function reportShortRefreshSecretOnce(): void {
  if (reportedShortRefreshSecret) return
  reportedShortRefreshSecret = true
  Sentry.captureMessage(
    `internal-revalidate: PAGE_REFRESH_SECRET is shorter than ${MIN_PAGE_REFRESH_SECRET_LENGTH} characters, treating it as unset`,
    {
      level: 'warning',
      tags: { service: 'isr-revalidation', source: 'internal-revalidate' },
    }
  )
}

/** Test seam: reset the once-per-process report latches. */
export function resetConfigReportsForTest(): void {
  reportedUnconfigured = false
  reportedShortRefreshSecret = false
}

function sha256(value: string): Buffer {
  return createHash('sha256').update(value, 'utf8').digest()
}

// ---------------------------------------------------------------------------
// Request parsing
// ---------------------------------------------------------------------------

/**
 * Shape-check the request envelope.
 *
 * Only the envelope is validated here; individual entries are filtered during
 * fan-out so that one malformed entity does not discard the rest of the batch.
 */
export function parseRevalidateBody(
  text: string
): { entities: unknown[] } | { error: string } {
  if (Buffer.byteLength(text, 'utf8') > MAX_BODY_BYTES) {
    return { error: `Body exceeds ${MAX_BODY_BYTES} bytes` }
  }

  let body: unknown
  try {
    body = JSON.parse(text)
  } catch {
    return { error: 'Invalid JSON body' }
  }

  const entities =
    typeof body === 'object' && body !== null
      ? (body as Record<string, unknown>).entities
      : undefined
  if (!Array.isArray(entities)) {
    return { error: 'Expected an "entities" array' }
  }
  if (entities.length > MAX_ENTITIES_PER_REQUEST) {
    return {
      error: `Too many entities (max ${MAX_ENTITIES_PER_REQUEST} per request)`,
    }
  }

  return { entities }
}

/** A usable entity entry, or undefined when it cannot be used. */
function toTouchedEntity(value: unknown): TouchedEntity | undefined {
  if (typeof value !== 'object' || value === null) return undefined
  const { type, slug, renamed } = value as Record<string, unknown>

  // Object.hasOwn, not `in` or a bare lookup: `in` would accept 'constructor'
  // and 'toString' as entity types and hand their prototype values to the
  // path builder.
  if (typeof type !== 'string' || !Object.hasOwn(OUT_OF_BAND_SEGMENTS, type)) {
    return undefined
  }
  if (
    typeof slug !== 'string' ||
    slug.length > MAX_SLUG_LENGTH ||
    !SLUG_PATTERN.test(slug)
  ) {
    return undefined
  }

  // A non-boolean `renamed` is a caller bug, but dropping the whole entry over
  // it would lose a revalidation the entity genuinely needs. Treat anything
  // that is not exactly true as "not renamed" — the safe, cheaper reading.
  return { type, slug, renamed: renamed === true }
}

// ---------------------------------------------------------------------------
// Revalidation
// ---------------------------------------------------------------------------

/**
 * Resolve every accepted entity to its stale pages and revalidate the union.
 *
 * Deduplicating first matters: an ingest run touching 40 artists resolves to
 * the same handful of list pages and route patterns 40 times over.
 */
export function revalidateEntities(
  entries: readonly unknown[]
): RevalidateResult {
  const paths = new Set<string>()
  let accepted = 0
  let skipped = 0

  for (const entry of entries) {
    const entity = toTouchedEntity(entry)
    if (!entity) {
      skipped++
      continue
    }
    accepted++
    for (const path of outOfBandPages(
      OUT_OF_BAND_SEGMENTS[entity.type],
      entity.slug,
      { renamed: entity.renamed }
    )) {
      paths.add(path)
    }
  }

  if (skipped > 0) {
    Sentry.captureMessage('internal-revalidate: skipped unusable entities', {
      level: 'warning',
      tags: { service: 'isr-revalidation', source: 'internal-revalidate' },
      extra: { skipped, accepted },
    })
  }

  // safeRevalidatePath never throws, so a single bad path cannot stop the rest.
  for (const path of paths) {
    safeRevalidatePath(path, 'internal-revalidate')
  }

  return { accepted, skipped, paths: paths.size }
}
