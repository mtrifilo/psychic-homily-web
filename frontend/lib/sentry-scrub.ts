/**
 * Strip credentials, and the visitor's IP address and location, carried in
 * request headers and cookies before a server or edge event leaves us. This
 * module imports nothing, so the edge bundle pays only for this function.
 *
 * Sentry attaches request headers and cookies to events in three places:
 * - `request.headers`, filled by requestDataIntegration, which keeps every
 *   header, `cookie` and the IP headers included, verbatim. Its own removal of
 *   IP headers has no effect: it deletes mixed-case names (`X-Real-IP`) from
 *   an object with lowercase keys (@sentry/core 10.38). The Node runtime
 *   installs that integration by default; the edge runtime only with
 *   sendDefaultPii.
 * - `request.cookies`, the same integration's parse of the `cookie` header,
 *   one entry per cookie, values verbatim.
 * - `contexts.trace.data` of a transaction, where the root span carries each
 *   header as an attribute named `http.request.header.<name>`, the name
 *   lowercased with its dashes written as underscores, and the cookie header
 *   as one `http.request.header.cookie.<cookie name>` attribute per cookie.
 *   The SDK redacts these by name fragment, which misses some names listed
 *   here and any cookie whose name carries no such fragment.
 * Whatever the SDK leaves is shipped verbatim and retained, readable by anyone
 * with project access. All three are scrubbed here: the headers and their
 * attributes by the one list and one prefix below, and every cookie value
 * whatever its name, since no list of cookie names keeps up with new cookies.
 * A transaction's child spans are scrubbed the same way as its root: the SDK's
 * edge wrapper for `pages/api` routes copies the header attributes to one.
 *
 * `x-internal-secret` carries INTERNAL_API_SECRET or PAGE_REFRESH_SECRET to
 * /api/internal/revalidate; INTERNAL_API_SECRET is also the Go backend's
 * admin bypass. It rides on requests that report to Sentry on ordinary
 * paths, not just on errors, so this scrub is load-bearing rather than
 * defence in depth.
 *
 * `x-vercel-protection-bypass` carries the secret that lets a request past
 * Vercel's deployment protection on a protected deployment such as stage.
 * Automated callers of such a deployment send it on their requests: the
 * backend's page refresh sender (from PAGE_REFRESH_VERCEL_BYPASS) on every
 * revalidate request, and stage-check tooling (from VERCEL_PROTECTION_BYPASS).
 *
 * `x-sitemap-monitor-key` carries the sitemap monitor's firewall key, the
 * value a Vercel Firewall Bypass rule (configured outside this repository)
 * matches to let the request past bot protection. The monitor
 * (lib/sitemap-monitor, from SITEMAP_MONITOR_FIREWALL_KEY) sends it on every
 * request to its target on its production runs, the daily scheduled one
 * included, and those that reach a server function report to Sentry like any
 * visitor's, so this scrub is load-bearing. The SDK's name-fragment redaction
 * covers the span attribute but not `request.headers`.
 *
 * `x-server-read-secret` carries SERVER_READ_SECRET, which exempts a read from
 * the backend's rate limits. This app sends it to the backend and never reads
 * it from a visitor, so it is listed in case a request ever arrives with it.
 *
 * `cookie` carries the session token (`auth_token`) of every signed-in
 * visitor, and on a protected deployment the cookie Vercel sets in exchange
 * for the bypass secret.
 *
 * `x-vercel-ip-*` is the location Vercel infers from the visitor's address
 * (city, coordinates, postal code and more), set on every request to a
 * function. It is matched by prefix, so one Vercel adds later is covered. The
 * privacy policy says this location is read transiently and not stored.
 *
 * Names are compared with case ignored and dashes and underscores treated as
 * the same character, so neither a differently-cased key nor an attribute
 * spelled with the header's own dashes can slip past.
 *
 * The `sig` query parameter is removed too, wherever an address appears: the
 * request and its `referer`, the path Next.js reports with a server error, the
 * span attributes and descriptions, and the breadcrumbs. It signs
 * an unsubscribe link and does not expire, so whoever reads it in an event could
 * change that person's notification settings.
 */
export function scrubServerEvent<T extends ScrubbableEvent>(event: T): T {
  const request = event.request
  if (request) {
    filterKeys(request.headers, isSensitiveHeader)
    filterKeys(request.cookies, () => true)
    filterSignatures(request)
    filterSignatures(request.headers)
  }
  filterKeys(event.contexts?.trace?.data, isSensitiveHeaderAttribute)
  filterSignatures(event.contexts?.trace?.data)
  filterSignatures(event.contexts?.nextjs)
  for (const span of event.spans ?? []) {
    filterKeys(span.data, isSensitiveHeaderAttribute)
    filterSignatures(span.data)
    filterSignatures(span)
  }
  for (const breadcrumb of event.breadcrumbs ?? []) {
    filterSignatures(breadcrumb.data)
  }
  return event
}

interface ScrubbableEvent {
  request?: {
    headers?: Record<string, string>
    cookies?: Record<string, string>
    url?: string
    query_string?: unknown
  }
  contexts?: {
    trace?: { data?: Record<string, unknown> }
    /** Set by captureRequestError; its `request_path` holds the query string. */
    nextjs?: Record<string, unknown>
  }
  spans?: { data?: Record<string, unknown>; description?: string }[]
  breadcrumbs?: { data?: Record<string, unknown> }[]
}

const FILTERED = '[Filtered]'

// Literals, not imports: this module stays import-free for the edge bundle.
// sentry-scrub.test.ts pins the names defined elsewhere in this repo (the
// revalidate secret header, the sitemap monitor's key header and the server
// read secret header) to their constants.
const SENSITIVE_HEADERS = new Set(
  [
    'x-internal-secret',
    'authorization',
    'x-vercel-protection-bypass',
    'x-sitemap-monitor-key',
    'x-server-read-secret',
    'cookie',
    // The visitor's IP address, as Vercel sets it on every request.
    'x-real-ip',
    'x-forwarded-for',
    'x-vercel-forwarded-for',
    'x-vercel-proxied-for',
    'forwarded',
    // The same address as other proxies and clients spell it. Vercel passes
    // on headers it does not know, so any of these can arrive.
    'x-client-ip',
    'x-cluster-client-ip',
    'x-forwarded',
    'forwarded-for',
    'cf-connecting-ip',
    'fastly-client-ip',
    'fly-client-ip',
    'true-client-ip',
    'x-originating-ip',
    'x-remote-addr',
  ].map(normalizeKey)
)

const LOCATION_HEADER_PREFIX = normalizeKey('x-vercel-ip-')

const HEADER_ATTRIBUTE_PREFIX = 'http.request.header.'

function normalizeKey(key: string): string {
  return key.toLowerCase().replace(/-/g, '_')
}

function isSensitiveHeader(name: string): boolean {
  const normalized = normalizeKey(name)
  return SENSITIVE_HEADERS.has(normalized) || normalized.startsWith(LOCATION_HEADER_PREFIX)
}

/**
 * True for `http.request.header.<sensitive header>` and for its sub-keys, such as
 * the per-cookie `http.request.header.cookie.<cookie name>`.
 */
function isSensitiveHeaderAttribute(key: string): boolean {
  const normalized = normalizeKey(key)
  if (!normalized.startsWith(HEADER_ATTRIBUTE_PREFIX)) return false

  const headerName = normalized.slice(HEADER_ATTRIBUTE_PREFIX.length).split('.')[0]
  return isSensitiveHeader(headerName)
}

function filterKeys(
  record: Record<string, unknown> | undefined,
  isSensitive: (key: string) => boolean
): void {
  if (!record) return

  for (const key of Object.keys(record)) {
    if (isSensitive(key)) {
      record[key] = FILTERED
    }
  }
}

/** Matches in a whole address and in a bare query string. */
const SIGNATURE_PARAMETER = /(^|[?&])sig=[^&#\s]*/gi

/** Removes the `sig` parameter's value from every string directly in `record`. */
function filterSignatures(record: object | undefined): void {
  if (!record) return

  const fields = record as Record<string, unknown>
  for (const [key, value] of Object.entries(fields)) {
    if (typeof value === 'string') {
      fields[key] = value.replace(SIGNATURE_PARAMETER, `$1sig=${FILTERED}`)
    }
  }
}
