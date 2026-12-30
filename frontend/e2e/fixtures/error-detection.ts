import { test as base, expect } from '@playwright/test'

/**
 * Error detection fixture that auto-fails tests on:
 * - Uncaught exceptions (pageerror)
 * - console.error calls
 * - Failed network requests
 * - 5xx server responses
 *
 * Filters out known acceptable errors.
 *
 * WHEN IT IS ARMED: Playwright builds a fixture only when something
 * destructures it, and the listeners below attach to the default `page`
 * fixture. The auth fixtures in ./auth.ts (`authenticatedPage`, `adminPage`)
 * destructure `errors`, but they drive a page they open themselves via
 * `browser.newContext()`, which is a different Page object. So the gate sees
 * real traffic only in a test that builds this fixture AND navigates the
 * default `page`. A test that drives only an auth fixture's page leaves the
 * watcher on a blank page, where its end-of-test assertion passes trivially.
 * A spec whose every case is like that may import ./signed-in-only.ts, which
 * builds neither this fixture nor the default page.
 *
 * The Vercel Analytics and Speed Insights entries below cover both the dev
 * server that E2E runs against and a production build. Other noise a newly
 * armed spec meets under `next dev` is not yet known.
 */

/**
 * What `next dev` logs (Next 16.3 and later) for a page that waits for uncached
 * data outside `<Suspense>`. `seedFirstScreen` does, through `connection()`. The
 * message reaches the browser on some visits only, so a spec that opens such a
 * page would fail now and then. Visitors never get it.
 *
 * The whole text is matched. Next has siblings of it for other causes, such as
 * cookies or metadata, and a new one of those must still fail a spec.
 */
const DEV_UNCACHED_DATA_WARNING = [
  'Next.js encountered uncached data during prerendering or a navigation.',
  '',
  '`fetch(...)` or `connection()` accessed outside of `<Suspense>` prevents the route from being prerendered or the navigation from being instant, leading to a slower user experience.',
  '',
  'Ways to fix this:',
  '  - [stream] Provide a placeholder with `<Suspense fallback={...}>` around the data access',
  '  - [cache] Cache the data access with `"use cache"` (does not apply to `connection()`)',
  '  - [block] Set `export const instant = false` to allow a blocking route',
  '',
  'Learn more: https://nextjs.org/docs/messages/blocking-prerender-dynamic',
].join('\n')

const escapeRegExp = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

// Patterns to ignore (expected in normal operation).
// Keep these narrow: every entry here is an error the gate can never report
// again, so a pattern broader than the noise it targets silently buys back
// real failures.
const IGNORED_PATTERNS = [
  /401.*\/auth\/profile/, // Expected when not logged in
  /favicon/, // Favicon load failures
  /\/api\/auth\/profile.*401/, // Auth check on unauthenticated pages
  /verify-email\/confirm/, // Expected errors when testing invalid verification tokens
  /magic-link\/verify/, // Expected errors when testing invalid magic link tokens
  // Vercel Analytics and Speed Insights choose their client script by
  // NODE_ENV. A production build loads it from `/_vercel/`, which only
  // Vercel's edge serves, so it 404s on any other host (local `next start`,
  // self-hosted). Each one emits both a "Refused to execute script" console
  // error and a "Failed to load resource" one. `/_vercel/` is reserved by the
  // platform and no application route lives under it, so this cannot mask a
  // failure of our own code.
  /\/_vercel\//,
  // Under `next dev`, which Playwright's webServer runs, the same two
  // components load `script.debug.js` from va.vercel-scripts.com instead, and
  // that third-party request can fail in CI (net::ERR_BLOCKED_BY_ORB) for
  // reasons outside the app. The URL must start at a delimiter with that exact
  // host and one of the two debug paths, so a URL that only names the host in
  // its own path or query still reports.
  /(?:^|[\s('"])https:\/\/va\.vercel-scripts\.com\/v1\/(?:speed-insights\/)?script\.debug\.js(?=$|[\s)'"?#])/,
  // Only stack lines may follow, and one must name a file of the dev server's
  // own build: added lines, or the same text from a production build, reports.
  new RegExp(
    `^Error: Route "/[^"\\n]*": ${escapeRegExp(DEV_UNCACHED_DATA_WARNING)}` +
      `(?=[^]*/\\.next/dev/server/)(?:\\n    at [^\\n]*)+$`
  ),
]

export function shouldIgnore(message: string): boolean {
  return IGNORED_PATTERNS.some((pattern) => pattern.test(message))
}

type ErrorEntry = {
  type: 'pageerror' | 'console.error' | 'request-failed' | 'server-error'
  message: string
}

export const test = base.extend<{ errors: ErrorEntry[] }>({
  errors: async ({ page }, runFixture) => {
    const errors: ErrorEntry[] = []

    // Uncaught exceptions
    page.on('pageerror', (error) => {
      const msg = error.message
      if (!shouldIgnore(msg)) {
        errors.push({ type: 'pageerror', message: msg })
      }
    })

    // console.error
    page.on('console', (consoleMessage) => {
      if (consoleMessage.type() === 'error') {
        // Chromium reports a failed subresource as a bare "Failed to load
        // resource: …" text and carries the offending URL in `location()`
        // instead. Appending the URL is what lets a URL-targeted ignore
        // pattern match those at all, and it means a reported failure names
        // the resource rather than leaving the reader to guess which one.
        const text = consoleMessage.text()
        const url = consoleMessage.location()?.url
        const msg = url ? `${text} (${url})` : text
        if (!shouldIgnore(msg)) {
          errors.push({ type: 'console.error', message: msg })
        }
      }
    })

    // Failed network requests
    page.on('requestfailed', (request) => {
      const msg = `${request.method()} ${request.url()} - ${request.failure()?.errorText}`
      if (!shouldIgnore(msg)) {
        errors.push({ type: 'request-failed', message: msg })
      }
    })

    // 5xx server errors
    page.on('response', (response) => {
      if (response.status() >= 500) {
        const msg = `${response.status()} ${response.url()}`
        if (!shouldIgnore(msg)) {
          errors.push({ type: 'server-error', message: msg })
        }
      }
    })

    // Run the test
    await runFixture(errors)

    // After the test: assert no unexpected errors occurred
    if (errors.length > 0) {
      const summary = errors
        .map((e) => `  [${e.type}] ${e.message}`)
        .join('\n')
      expect(
        errors.length,
        `Test produced ${errors.length} unexpected error(s):\n${summary}`
      ).toBe(0)
    }
  },
})

export { expect } from '@playwright/test'
