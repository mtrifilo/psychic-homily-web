/**
 * Sentry reports for requests that got no answer at all.
 *
 * A save that never reaches the server leaves no trace there, so the browser
 * is the only place that can report it. Every failed save is reported, and
 * every failed `/auth/` request. Other reads are not: they retry, and are far
 * more numerous.
 *
 * Sentry's default grouping goes by stack trace, which is the same for every
 * caller of `apiRequest`. The fingerprint makes one issue per method and route
 * instead, so a broken save cannot hide inside another one's issue: the
 * backend's Sentry watch sends a notice when an issue is new.
 */

import * as Sentry from '@sentry/nextjs'
import { toTelemetryPath } from './rate-limit-telemetry'

export interface NetworkFailure {
  /** Path without the API base. Scrubbed before it is sent. */
  endpointPath: string
  method: string
  error: unknown
}

/** Path parameters that `toTelemetryPath` keeps, by the segment before them. */
const NAMED_BY_SLUG = /\/(collections|crates|scenes|users)\/[^/]+/

function routeShape(endpointPath: string): string {
  return toTelemetryPath(endpointPath).replace(NAMED_BY_SLUG, '/$1/:slug')
}

export function reportNetworkFailure({
  endpointPath,
  method: rawMethod,
  error,
}: NetworkFailure): void {
  const method = rawMethod.toUpperCase()
  const isAuth = endpointPath.startsWith('/auth/')
  const isSave = method !== 'GET' && method !== 'HEAD'
  if (!isAuth && !isSave) return
  if (typeof navigator !== 'undefined' && navigator.onLine === false) return

  const route = routeShape(endpointPath)
  Sentry.captureException(error, {
    level: 'error',
    tags: {
      service: isAuth ? 'auth' : 'api',
      error_type: 'network_failure',
      method,
    },
    extra: { endpoint: route },
    ...(isSave && { fingerprint: ['network-failure', method, route] }),
  })
}
