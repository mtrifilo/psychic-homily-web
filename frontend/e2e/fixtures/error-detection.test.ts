import { describe, expect, it } from 'vitest'
import { shouldIgnore } from './error-detection'

/**
 * These strings are captured verbatim from a local production build
 * (`next build` && `next start`) loading `/`, `/shows` and `/artists`. A dev
 * server does not emit them: only a production build loads the analytics
 * scripts from `/_vercel/`, and only Vercel's edge serves that path, so every
 * other host 404s them.
 *
 * Each script produces a pair of console errors, and only one of the two
 * carries the URL in its text; the other one is a bare "Failed to load
 * resource" whose URL the fixture appends from `location()`. Both forms are
 * asserted here, because a pattern that matched only the chatty one would
 * still leave the gate red.
 */
const VERCEL_ANALYTICS_NOISE = [
  // console.error — URL is in the message text
  "Refused to execute script from 'http://localhost:3457/_vercel/insights/script.js' because its MIME type ('text/html') is not executable, and strict MIME type checking is enabled.",
  "Refused to execute script from 'http://localhost:3457/_vercel/speed-insights/script.js' because its MIME type ('text/html') is not executable, and strict MIME type checking is enabled.",
  // console.error — bare text, URL appended by the fixture from location()
  'Failed to load resource: the server responded with a status of 404 (Not Found) (http://localhost:3457/_vercel/insights/script.js)',
  'Failed to load resource: the server responded with a status of 404 (Not Found) (http://localhost:3457/_vercel/speed-insights/script.js)',
  // requestfailed
  'GET http://localhost:3457/_vercel/insights/script.js - net::ERR_ABORTED',
  'GET http://localhost:3457/_vercel/speed-insights/script.js - net::ERR_ABORTED',
]

describe('error-detection ignore patterns', () => {
  it.each(VERCEL_ANALYTICS_NOISE)('ignores Vercel analytics noise: %s', (message) => {
    expect(shouldIgnore(message)).toBe(true)
  })

  it('ignores the noise regardless of host and port', () => {
    expect(
      shouldIgnore(
        'Failed to load resource: the server responded with a status of 404 (Not Found) (http://127.0.0.1:3000/_vercel/insights/script.js)',
      ),
    ).toBe(true)
  })

  /**
   * The guard rail on the entry above. Suppressing a whole error *shape*
   * ("Failed to load resource", "404") would hide genuine broken assets and
   * dead endpoints, which is precisely the class of bug this gate exists to
   * catch. Only the `/_vercel/` path is spent.
   */
  it('still reports a 404 that is not a Vercel analytics path', () => {
    expect(
      shouldIgnore(
        'Failed to load resource: the server responded with a status of 404 (Not Found) (http://localhost:3000/api/shows)',
      ),
    ).toBe(false)
  })

  it('still reports a missing application asset', () => {
    expect(
      shouldIgnore(
        'Failed to load resource: the server responded with a status of 404 (Not Found) (http://localhost:3000/_next/static/chunks/main.js)',
      ),
    ).toBe(false)
  })

  it('still reports application exceptions and server errors', () => {
    expect(shouldIgnore('TypeError: Cannot read properties of undefined')).toBe(
      false,
    )
    expect(shouldIgnore('500 http://localhost:3000/api/artists')).toBe(false)
  })

  /**
   * Appending the URL is what makes the bare "Failed to load resource" form
   * matchable, but it necessarily widens every OTHER entry too: a pattern
   * naming a route now also matches a browser-generated error that merely
   * happened on that route, because `location()` reports the page URL for
   * those. Pinned here so the reach is a decision rather than a surprise —
   * the affected entries all name flows whose errors are already excused.
   */
  it('matches an ignore pattern against the appended URL, not just the text', () => {
    expect(
      shouldIgnore(
        "Refused to execute script from 'http://localhost:3000/x.js' because its MIME type ('text/html') is not executable. (http://localhost:3000/verify-email/confirm)",
      ),
    ).toBe(true)
  })

  it('does not ignore a path that merely mentions vercel', () => {
    expect(
      shouldIgnore(
        'Failed to load resource: the server responded with a status of 404 (Not Found) (http://localhost:3000/blog/vercel-migration)',
      ),
    ).toBe(false)
  })
})

/**
 * Under `next dev` (the server Playwright starts) the same components load
 * debug builds from va.vercel-scripts.com. The requestfailed messages are
 * verbatim from a CI run where that third-party request was blocked. The
 * console form has not been captured; it is the shape the fixture builds by
 * appending the resource URL from `location()` in parentheses, asserted so the
 * pattern keeps accepting a URL that ends at ")".
 */
const VERCEL_DEV_DEBUG_SCRIPT_FAILURES = [
  // requestfailed, captured
  'GET https://va.vercel-scripts.com/v1/script.debug.js - net::ERR_BLOCKED_BY_ORB',
  'GET https://va.vercel-scripts.com/v1/speed-insights/script.debug.js - net::ERR_BLOCKED_BY_ORB',
  // console.error, as the fixture formats it
  'Failed to load resource: net::ERR_BLOCKED_BY_ORB (https://va.vercel-scripts.com/v1/script.debug.js)',
  'Failed to load resource: net::ERR_BLOCKED_BY_ORB (https://va.vercel-scripts.com/v1/speed-insights/script.debug.js)',
]

describe('error-detection ignore patterns for the dev server debug scripts', () => {
  it.each(VERCEL_DEV_DEBUG_SCRIPT_FAILURES)('ignores %s', (message) => {
    expect(shouldIgnore(message)).toBe(true)
  })

  it('still reports the same failure from another host', () => {
    expect(
      shouldIgnore(
        'GET https://cdn.example.com/v1/script.debug.js - net::ERR_BLOCKED_BY_ORB',
      ),
    ).toBe(false)
  })

  it('still reports a URL that names the host only in its path', () => {
    expect(
      shouldIgnore(
        'GET https://cdn.example.com/va.vercel-scripts.com/v1/script.debug.js - net::ERR_BLOCKED_BY_ORB',
      ),
    ).toBe(false)
    expect(
      shouldIgnore(
        'GET https://cdn.example.com/https://va.vercel-scripts.com/v1/script.debug.js - net::ERR_BLOCKED_BY_ORB',
      ),
    ).toBe(false)
  })

  it('still reports a URL that names the host only in its query', () => {
    expect(
      shouldIgnore(
        'GET https://cdn.example.com/load?src=https://va.vercel-scripts.com/v1/script.debug.js - net::ERR_BLOCKED_BY_ORB',
      ),
    ).toBe(false)
    expect(
      shouldIgnore(
        'GET http://localhost:3000/api/proxy?u=va.vercel-scripts.com/v1/speed-insights/script.debug.js - net::ERR_FAILED',
      ),
    ).toBe(false)
  })

  it('still reports a lookalike host that only begins with the real one', () => {
    expect(
      shouldIgnore(
        'GET https://va.vercel-scripts.com.example.net/v1/script.debug.js - net::ERR_BLOCKED_BY_ORB',
      ),
    ).toBe(false)
    expect(
      shouldIgnore(
        'GET https://va.vercel-scripts.com@example.net/v1/script.debug.js - net::ERR_BLOCKED_BY_ORB',
      ),
    ).toBe(false)
  })

  it('still reports a different file on the same host', () => {
    expect(
      shouldIgnore(
        'GET https://va.vercel-scripts.com/v1/script.debug.js.map.evil - net::ERR_FAILED',
      ),
    ).toBe(false)
  })
})

/**
 * From a failing run under `next dev` 16.5.3, with the stack shortened to two
 * frames and the folder to `/app`.
 */
const DEV_UNCACHED_DATA = `Error: Route "/artists/[slug]": Next.js encountered uncached data during prerendering or a navigation.

\`fetch(...)\` or \`connection()\` accessed outside of \`<Suspense>\` prevents the route from being prerendered or the navigation from being instant, leading to a slower user experience.

Ways to fix this:
  - [stream] Provide a placeholder with \`<Suspense fallback={...}>\` around the data access
  - [cache] Cache the data access with \`"use cache"\` (does not apply to \`connection()\`)
  - [block] Set \`export const instant = false\` to allow a blocking route

Learn more: https://nextjs.org/docs/messages/blocking-prerender-dynamic
    at seedFirstScreen (about://React/Server/file:///app/frontend/.next/dev/server/chunks/ssr/%5Broot-of-the-server%5D__1n72xmkn0rpv7._.js?107:1285:15)
    at resolveErrorDev (http://localhost:3000/_next/static/chunks/node_modules_next_dist_compiled_react-server-dom-turbopack_164kp-67asdr9._.js:2047:105) (http://localhost:3000/_next/static/chunks/node_modules_next_dist_0rqjmb9o6jxks._.js)`

describe('error-detection ignore pattern for the dev uncached-data warning', () => {
  it('ignores the warning, whichever route it names', () => {
    expect(shouldIgnore(DEV_UNCACHED_DATA)).toBe(true)
    for (const route of ['/', '/shows', '/scenes/[slug]/[period]']) {
      expect(shouldIgnore(DEV_UNCACHED_DATA.replace('/artists/[slug]', route))).toBe(true)
    }
  })

  /** Next's own siblings of the message, and changes to any part of its text. */
  it.each([
    ['another cause', 'uncached data during', 'runtime data during'],
    ['a prerender alone', 'prerendering or a navigation.', 'prerendering.'],
    ['metadata', 'uncached data during prerendering or a navigation', 'uncached data in `generateMetadata()`'],
    ['another explanation', '`fetch(...)` or `connection()` accessed', '`cookies()` accessed'],
    ['another remedy', '[block] Set', '[block] Do not set'],
    ['another help page', 'blocking-prerender-dynamic', 'blocking-prerender-runtime'],
  ])('still reports the message for %s', (_what, from, to) => {
    const other = DEV_UNCACHED_DATA.replace(from, to)
    expect(other).not.toBe(DEV_UNCACHED_DATA)
    expect(shouldIgnore(other)).toBe(false)
  })

  it('still reports it from a production build, or without a stack', () => {
    expect(shouldIgnore(DEV_UNCACHED_DATA.replace('/.next/dev/server/', '/.next/server/'))).toBe(false)
    expect(shouldIgnore(DEV_UNCACHED_DATA.split('\n    at ')[0])).toBe(false)
  })

  it.each([
    ['on its last line', '-prerender-dynamic\n', '-prerender-dynamic and more\n'],
    ['before the stack', '\n    at seedFirstScreen', '\nTypeError: boom\n    at seedFirstScreen'],
    ['after the stack', /$/, '\nCaused by: TypeError: boom'],
    ['in the route', '/artists/[slug]"', '/artists/[slug]" and "/shows"'],
  ])('still reports it with text added %s', (_where, from, to) => {
    const added = DEV_UNCACHED_DATA.replace(from, to)
    expect(added).not.toBe(DEV_UNCACHED_DATA)
    expect(shouldIgnore(added)).toBe(false)
  })

  it('still reports an error that only quotes it', () => {
    expect(shouldIgnore(`TypeError: boom, caused by ${DEV_UNCACHED_DATA}`)).toBe(false)
  })
})
