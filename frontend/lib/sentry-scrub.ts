/**
 * Strip credentials carried in request headers and cookies before a server or
 * edge event leaves us. This module imports nothing, so the edge bundle pays
 * only for this function.
 *
 * Sentry attaches request headers and cookies to events in three places:
 * - `request.headers`, filled by requestDataIntegration, which drops the IP
 *   headers but keeps every other header, `cookie` included, verbatim. The
 *   Node runtime installs that integration by default; the edge runtime only
 *   with sendDefaultPii.
 * - `request.cookies`, the same integration's parse of the `cookie` header,
 *   one entry per cookie, values verbatim.
 * - `contexts.trace.data` of a transaction, where the root span carries each
 *   header as an attribute named `http.request.header.<name>`, the name
 *   lowercased with its dashes written as underscores, and the cookie header
 *   as one `http.request.header.cookie.<cookie name>` attribute per cookie.
 *   The SDK redacts these by name fragment, which misses some names listed
 *   here and any cookie whose name carries no such fragment.
 * Whatever the SDK leaves is shipped verbatim and retained, readable by anyone
 * with project access. All three are scrubbed here: the listed headers and
 * their attributes from the one list below, and every cookie value whatever
 * its name, since no list of cookie names keeps up with new cookies.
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
 * Names are compared with case ignored and dashes and underscores treated as
 * the same character, so neither a differently-cased key nor an attribute
 * spelled with the header's own dashes can slip past.
 */
export function scrubSecretHeaders<T extends ScrubbableEvent>(event: T): T {
  const request = event.request
  if (request) {
    filterKeys(request.headers, isSecretHeader)
    filterKeys(request.cookies, () => true)
  }
  filterKeys(event.contexts?.trace?.data, isSecretHeaderAttribute)
  return event
}

interface ScrubbableEvent {
  request?: { headers?: Record<string, string>; cookies?: Record<string, string> }
  contexts?: { trace?: { data?: Record<string, unknown> } }
}

const FILTERED = '[Filtered]'

// Literals, not imports: this module stays import-free for the edge bundle.
// sentry-scrub.test.ts pins the names defined elsewhere in this repo (the
// revalidate secret header, the sitemap monitor's key header and the server
// read secret header) to their constants.
const SECRET_HEADERS = new Set(
  [
    'x-internal-secret',
    'authorization',
    'x-vercel-protection-bypass',
    'x-sitemap-monitor-key',
    'x-server-read-secret',
    'cookie',
  ].map(normalizeKey)
)

const HEADER_ATTRIBUTE_PREFIX = 'http.request.header.'

function normalizeKey(key: string): string {
  return key.toLowerCase().replace(/-/g, '_')
}

function isSecretHeader(name: string): boolean {
  return SECRET_HEADERS.has(normalizeKey(name))
}

/**
 * True for `http.request.header.<listed name>` and for its sub-keys, such as
 * the per-cookie `http.request.header.cookie.<cookie name>`.
 */
function isSecretHeaderAttribute(key: string): boolean {
  const normalized = normalizeKey(key)
  if (!normalized.startsWith(HEADER_ATTRIBUTE_PREFIX)) return false

  const headerName = normalized.slice(HEADER_ATTRIBUTE_PREFIX.length).split('.')[0]
  return SECRET_HEADERS.has(headerName)
}

function filterKeys(
  record: Record<string, unknown> | undefined,
  isSecret: (key: string) => boolean
): void {
  if (!record) return

  for (const key of Object.keys(record)) {
    if (isSecret(key)) {
      record[key] = FILTERED
    }
  }
}
