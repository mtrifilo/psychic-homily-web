import * as Sentry from '@sentry/nextjs'
import { scrubNetworkFailurePage } from './lib/network-failure-telemetry'
import { toTelemetryPath } from './lib/rate-limit-telemetry'
import { browserSentryEnvironment } from './lib/sentry-environment'

const isProduction = process.env.NODE_ENV === 'production'

// Session Replay runs only on the live site. NODE_ENV is production in every
// Vercel build, stage and pull request previews included, so the deployment
// label decides; replays from those builds would spend the same small quota.
const recordsReplays = browserSentryEnvironment() === 'production'

/**
 * Strip query strings from the SDK's automatic HTTP breadcrumbs.
 *
 * `breadcrumbsIntegration` is on by default and records the FULL url of every
 * fetch and XHR in the tab, which then rides along on every event we send. On
 * this app that trail routinely contains feed tokens (`/feeds/phcal_...`),
 * verification and magic-link tokens, and user-typed search and filter terms,
 * none of which we have any reason to ship to a third party.
 *
 * `toTelemetryPath` is reused rather than reimplemented so there is ONE
 * definition of "safe to send" (PSY-1912). It drops the query and fragment
 * outright and reduces ids and token-shaped segments to placeholders.
 *
 * The cost is real and accepted: a breadcrumb no longer shows which page of a
 * paginated call was requested. The endpoint family, method, and status code
 * all survive, which is what an incident actually gets debugged from.
 */
function scrubBreadcrumbUrls(
  breadcrumb: Sentry.Breadcrumb
): Sentry.Breadcrumb {
  if (!breadcrumb.data) return breadcrumb
  const data = { ...breadcrumb.data }
  // `url` on requests, `from` and `to` on navigations.
  for (const field of ['url', 'from', 'to']) {
    if (typeof data[field] === 'string') {
      data[field] = toTelemetryPath(data[field])
    }
  }
  return { ...breadcrumb, data }
}

Sentry.init({
  dsn: process.env.NEXT_PUBLIC_SENTRY_DSN,

  // Names the deployment: production, stage, preview or development
  environment: browserSentryEnvironment(),

  beforeBreadcrumb: scrubBreadcrumbUrls,
  beforeSend: scrubNetworkFailurePage,

  // Adjust tracing sample rate for production
  // Disable tracing in development to reduce noise
  tracesSampleRate: isProduction ? 0.1 : 0,

  // Debug mode off - too verbose
  debug: false,

  // Session Replay sampling (read by the lazily-attached replay integration
  // below). Live site only. Ordinary sessions stay low because the free plan
  // allows 50 replays per period and much traffic is bots; sessions with an
  // error are recorded at 100% once replay has attached.
  replaysSessionSampleRate: recordsReplays ? 0.02 : 0,
  replaysOnErrorSampleRate: recordsReplays ? 1.0 : 0,

  // replayIntegration is intentionally NOT eager here (PSY-1091): statically
  // including it pulls @sentry-internal/replay (~45KB) + its init into every
  // route's eager bundle — it was the top non-framework scripting cost on
  // /explore's TTI. It is attached lazily after interactivity below.
})

// Attach Session Replay after the page is interactive, live site only (sampling
// is 0 everywhere else, so there's nothing to capture). The dynamic import lands replay
// in a self-hosted lazy chunk (off the eager critical path) — see
// ./instrumentation-replay for why this is a local import, not the Sentry CDN
// lazyLoadIntegration path. Tradeoff: replay attaches a beat late, so an error
// in the very first moments of a session may lack a replay.
if (recordsReplays && typeof window !== 'undefined') {
  const attachReplay = () => {
    void import('./instrumentation-replay')
      .then(m => m.attachReplay())
      .catch(() => {
        // Replay is best-effort; a load failure must not break the app.
      })
  }

  if ('requestIdleCallback' in window) {
    window.requestIdleCallback(attachReplay, { timeout: 5000 })
  } else {
    setTimeout(attachReplay, 2000)
  }
}

// Export for router instrumentation (Next.js 15+)
export const onRouterTransitionStart = Sentry.captureRouterTransitionStart
