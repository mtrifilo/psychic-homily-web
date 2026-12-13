import * as Sentry from '@sentry/nextjs'

Sentry.init({
  dsn: process.env.NEXT_PUBLIC_SENTRY_DSN,

  // Environment for filtering in Sentry dashboard
  environment: process.env.NODE_ENV,

  // Adjust tracing sample rate for production
  // Disable tracing in development to reduce noise
  tracesSampleRate: process.env.NODE_ENV === 'production' ? 0.1 : 0,

  // Debug mode off - too verbose
  debug: false,

  // requestDataIntegration attaches request headers to transactions as well
  // as errors, and beforeSend sees errors only.
  beforeSend: scrubSecretHeaders,
  beforeSendTransaction: scrubSecretHeaders,
})

/**
 * Strip request headers that carry credentials before an event leaves us.
 *
 * Sentry's requestDataIntegration is on by default and attaches request
 * headers to server events. Its built-in redaction covers `cookie` and the
 * IP headers only, so a custom credential header would be shipped verbatim
 * and then retained, readable by anyone with project access.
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
 * Header names are lowercased on the wire but compared case-insensitively
 * here so a differently-cased key cannot slip past.
 */
function scrubSecretHeaders<T extends { request?: { headers?: Record<string, string> } }>(
  event: T
): T {
  const headers = event.request?.headers
  if (!headers) return event

  for (const name of Object.keys(headers)) {
    if (SECRET_HEADERS.has(name.toLowerCase())) {
      headers[name] = '[Filtered]'
    }
  }
  return event
}

const SECRET_HEADERS = new Set(['x-internal-secret', 'authorization', 'x-vercel-protection-bypass'])
