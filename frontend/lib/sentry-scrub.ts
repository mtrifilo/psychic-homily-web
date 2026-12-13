/**
 * Strip request headers that carry credentials before a server or edge event
 * leaves us. This module imports nothing, so the edge bundle pays only for
 * this function.
 *
 * Sentry attaches request headers to server events in two places:
 * - `request.headers`, filled by requestDataIntegration, which drops the IP
 *   headers but redacts no credential header.
 * - `contexts.trace.data` of a transaction, where the root span carries each
 *   header as an attribute named `http.request.header.<name>`, the name
 *   lowercased with its dashes written as underscores. The SDK redacts these
 *   by name fragment, which misses some names listed here.
 * A listed header the SDK does not redact is shipped verbatim and retained,
 * readable by anyone with project access. Both places are scrubbed from the
 * one list of header names below.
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
 * Names are compared with case ignored and dashes and underscores treated as
 * the same character, so neither a differently-cased key nor an attribute
 * spelled with the header's own dashes can slip past.
 */
export function scrubSecretHeaders<T extends ScrubbableEvent>(event: T): T {
  filterKeys(event.request?.headers, SECRET_HEADER_KEYS)
  filterKeys(event.contexts?.trace?.data, SECRET_HEADER_ATTRIBUTES)
  return event
}

interface ScrubbableEvent {
  request?: { headers?: Record<string, string> }
  contexts?: { trace?: { data?: Record<string, unknown> } }
}

const FILTERED = '[Filtered]'

const SECRET_HEADERS = ['x-internal-secret', 'authorization', 'x-vercel-protection-bypass']

const SECRET_HEADER_KEYS = new Set(SECRET_HEADERS.map(normalizeKey))

const SECRET_HEADER_ATTRIBUTES = new Set(
  SECRET_HEADERS.map((name) => normalizeKey(`http.request.header.${name}`))
)

function normalizeKey(key: string): string {
  return key.toLowerCase().replace(/-/g, '_')
}

function filterKeys(record: Record<string, unknown> | undefined, secretKeys: Set<string>): void {
  if (!record) return

  for (const key of Object.keys(record)) {
    if (secretKeys.has(normalizeKey(key))) {
      record[key] = FILTERED
    }
  }
}
