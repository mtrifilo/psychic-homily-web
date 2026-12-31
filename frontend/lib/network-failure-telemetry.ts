/**
 * Sentry reports for requests that got no answer at all.
 *
 * A save that never reaches the server leaves no trace there, so the browser
 * is the only place that can report it. `apiRequest` reports every save and
 * every `/auth/` request that gets no answer, except a deliberate abort and a
 * failure while the browser says it is offline. Other reads are not reported:
 * they retry, and are far more numerous. A save the browser cancelled because
 * its page was left counts: it is lost all the same.
 *
 * Sentry's default grouping goes by stack trace, which is the same for every
 * caller of `apiRequest`. The fingerprint makes one issue per release, method
 * and route instead, because the backend's Sentry watch sends its notice when an
 * issue is new: a save that a release breaks must not join the open issue of
 * another save, or of one phone that lost its signal weeks ago.
 */

import * as Sentry from '@sentry/nextjs'
import { reportSafely, toTelemetryPath } from './rate-limit-telemetry'

const NETWORK_FAILURE = 'network_failure'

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

/** The parameters of a save's path that `toTelemetryPath` keeps. */
const SLUG =
  /^((?:\/admin)?\/(?:collections|crates|scenes|users)\/)(?!resolve-items\b)[^/?#]+/
const DATE = /\/\d{4}-\d{2}-\d{2}(?=[/?#]|$)/

function routeShape(endpointPath: string): string {
  // Before toTelemetryPath, which cuts long paths and would cut the route off.
  return toTelemetryPath(
    endpointPath.replace(SLUG, '$1:slug').replace(DATE, '/:date')
  )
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
      error_type: NETWORK_FAILURE,
      method,
    },
    extra: { endpoint: route },
    ...(isSave && {
      fingerprint: ['network-failure', release(), method, route],
    }),
  })
}

const release = () => Sentry.getClient()?.getOptions().release ?? 'unknown'

export const isNetworkFailure = (event: Sentry.Event): boolean =>
  event.tags?.error_type === NETWORK_FAILURE

/**
 * Sentry adds the page's address and referrer to every event. A slug taken out
 * of the request's path would still be in them, and so would search words.
 * Breadcrumbs lose their search words too, but keep slugs, which are public.
 */
export function scrubNetworkFailurePage(
  event: Sentry.ErrorEvent
): Sentry.ErrorEvent {
  if (!isNetworkFailure(event) || !event.request) return event
  const { url } = event.request
  const headers = { ...event.request.headers }
  delete headers.Referer
  return {
    ...event,
    request: { ...event.request, url: url && routeShape(pathOf(url)), headers },
  }
}

const pathOf = (url: string) => url.replace(/^https?:\/\/[^/]*/, '')
