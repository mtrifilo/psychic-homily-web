/**
 * Strip request headers that carry credentials before a server or edge event
 * leaves us. This module imports nothing, so the edge bundle pays only for
 * this function.
 *
 * Sentry attaches request headers to server events in two places, and each
 * has its own redaction that misses some of the names listed here:
 * - `request.headers`, filled by requestDataIntegration, which redacts
 *   `cookie` and the IP headers only.
 * - `contexts.trace.data` of a transaction, where the root span carries each
 *   header as an attribute named `http.request.header.<name>`, the name
 *   lowercased with its dashes written as underscores. The SDK redacts those
 *   by name fragment (`auth`, `secret`, `token`, `key` and others), which
 *   covers `authorization` and `x-internal-secret` but not
 *   `x-vercel-protection-bypass`.
 * A header that either redaction misses is shipped verbatim in that place
 * and retained, readable by anyone with project access. Both places are scrubbed here from the one list
 * of header names below.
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
 * Names are compared case-insensitively so a differently-cased key cannot
 * slip past.
 */
export function scrubSecretHeaders<T extends ScrubbableEvent>(event: T): T {
  filterKeys(event.request?.headers, SECRET_HEADERS)
  filterKeys(event.contexts?.trace?.data, SECRET_HEADER_ATTRIBUTES)
  return event
}

interface ScrubbableEvent {
  request?: { headers?: Record<string, string> }
  contexts?: { trace?: { data?: Record<string, unknown> } }
}

const FILTERED = '[Filtered]'

const SECRET_HEADERS = new Set(['x-internal-secret', 'authorization', 'x-vercel-protection-bypass'])

const SECRET_HEADER_ATTRIBUTES = new Set(
  [...SECRET_HEADERS].map((name) => `http.request.header.${name.replace(/-/g, '_')}`)
)

function filterKeys(record: Record<string, unknown> | undefined, secretKeys: Set<string>): void {
  if (!record) return

  for (const key of Object.keys(record)) {
    if (secretKeys.has(key.toLowerCase())) {
      record[key] = FILTERED
    }
  }
}
