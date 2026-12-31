/**
 * Sentry reports for requests that got no answer at all.
 *
 * A save that never reaches the server leaves no trace there, so the browser
 * is the only place that can report it. Every save that fails in `apiRequest`
 * is reported, and every `/auth/` request. Other reads are not: they retry, and
 * are far more numerous. A save the browser cancelled because its page was left
 * counts: it is lost all the same, and nobody aborted it on purpose.
 *
 * Sentry's default grouping goes by stack trace, which is the same for every
 * caller of `apiRequest`. The fingerprint makes one issue per method and route
 * instead, so a broken save cannot hide inside another one's issue: the
 * backend's Sentry watch sends a notice when an issue is new.
 */

import * as Sentry from '@sentry/nextjs'
import { reportSafely, toTelemetryPath } from './rate-limit-telemetry'

export interface NetworkFailure {
  /** Path without the API base. Scrubbed before it is sent. */
  endpointPath: string
  method: string
  isAuthEndpoint: boolean
  error: unknown
}

/**
 * Lists of ids too long for a URL, so these reads are POSTs. List pages send
 * them without a click; add a route here when it is one of those.
 */
const POST_READS = new Set([
  '/shows/saves/batch',
  '/releases/saves/batch',
  '/follows/batch',
])

/** The slug in a save's path, which `toTelemetryPath` keeps. */
const SLUG =
  /^((?:\/admin)?\/(?:collections|crates|scenes|users)\/)(?!resolve-items$)[^/]+/

function routeShape(endpointPath: string): string {
  return toTelemetryPath(endpointPath).replace(SLUG, '$1:slug')
}

export function reportNetworkFailure(failure: NetworkFailure): void {
  reportSafely(() => reportNetworkFailureUnguarded(failure))
}

function reportNetworkFailureUnguarded({
  endpointPath,
  method: rawMethod,
  isAuthEndpoint,
  error,
}: NetworkFailure): void {
  const method = rawMethod.toUpperCase()
  const isSave =
    method !== 'GET' && method !== 'HEAD' && !POST_READS.has(endpointPath)
  if (!isAuthEndpoint && !isSave) return
  if (typeof navigator !== 'undefined' && navigator.onLine === false) return

  const route = routeShape(endpointPath)
  Sentry.captureException(error, {
    level: 'error',
    tags: {
      service: isAuthEndpoint ? 'auth' : 'api',
      error_type: 'network_failure',
      method,
    },
    extra: { endpoint: route },
    ...(isSave && { fingerprint: ['network-failure', method, route] }),
  })
}
