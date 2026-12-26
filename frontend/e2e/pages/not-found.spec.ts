import { test } from '../fixtures/error-detection'
import { expect } from '@playwright/test'
import { workerAuthFile } from '../fixtures/auth'
import { lookupWorkerUserId } from '../fixtures/test-fixtures-reset'

/**
 * PSY-721: HTTP-404 regression guard for not-found pages.
 *
 * Why the status assertion is the point
 * -------------------------------------
 * Under Next 16's `cacheComponents: true` (PPR), an entity slug page that
 * calls `notFound()` rendered the not-found UI but committed HTTP **200**, not
 * 404 — the streaming-200 trap documented in `frontend/proxy.ts`. PSY-897
 * fixed this with a slug-existence proxy (Phase 1 #885 shows-only; Phase 2 #890
 * the other six types) that rewrites an unknown slug to a synthetic no-route
 * path so the framework returns a TRUE 404 before the stream commits.
 *
 * `proxy.ts` had ZERO automated coverage. This spec is that guard. The KEY
 * assertion in every invalid-slug case is `response.status() === 404` —
 * asserting not-found *content* alone is what let the original soft-404 bug
 * hide (200-with-404-content). We assert content only where it adds signal
 * (the global not-found UI, via the generic no-route case and the tag case),
 * and assert status everywhere.
 *
 * NOTE on the not-found UI rendered: proxy.ts rewrites every unknown entity
 * slug (all 7 types) to ONE synthetic no-route path (`/_psy-not-found`), which
 * renders the GLOBAL `app/global-not-found.tsx`. The route-local
 * `app/tags/[slug]/not-found.tsx` ("Tag Not Found" / "Back to Tags") is NOT
 * reached on a direct navigation — the proxy short-circuits before the tag page
 * renders — so the invalid-tag case asserts the GLOBAL 404 UI (verified against
 * the captured page snapshot during this spec's e2e run), not the tag-local UI.
 *
 * Scope (verified against frontend/proxy.ts on this branch's base)
 * ---------------------------------------------------------------
 * `ENTITY_CHECKS` maps exactly EIGHT types — shows, venues, artists, releases,
 * labels, festivals, tags, scenes — each `config.matcher`-intercepted. Seven
 * fetch the backend `/<type>/<slug>`; tags is the lone exception, fetching the
 * enriched `/tags/<slug>/detail`, so the invalid-tag case exercises that
 * distinct path. `scenes` (PSY-906) is a derived city/state aggregation whose
 * `/scenes/<slug>` backend call 404s for an unresolvable or below-threshold
 * slug. All eight are covered below.
 *
 * Radio routes and collections have proxy branches of their own, each covered
 * in its own describe block below.
 *
 * Intentionally EXCLUDED (still soft-404 / 200 — asserting 404 would FAIL):
 *   - blog, dj-sets (local MDX soft-404)
 * These get coverage when their fixes land.
 *
 * The `error-detection` fixture (no auth — these are public, read-only routes)
 * auto-fails on console.error / failed browser request / 5xx. A clean 404 page
 * produces none of those: the proxy's backend existence check runs server-side
 * (inside `proxy()`), so the browser only ever sees the final 404 from Next —
 * not the proxy's internal backend lookup.
 *
 * Selectors prefer `getByRole`/`getByText` (PSY-859 anti-false-coverage) and
 * scope headings to `getByRole('main')` so the persistent topbar/sidebar
 * (app/layout.tsx wraps `{children}` in `<main className="flex-1">`) can't
 * satisfy a heading query.
 *
 * Per-run random suffix on every invalid slug so it can never collide with a
 * seeded row (which would resolve -> 200 and silently weaken the test).
 */

/** Unique-per-run token; appended to every invalid slug to avoid seed collision. */
const NONCE = `psy721-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`

/**
 * The eight entity types `proxy.ts` existence-checks. An invalid slug on each
 * must yield a TRUE HTTP 404 (backend 404 -> proxy rewrite -> no-route 404).
 * `tags` is listed because it alone takes the `/tags/<slug>/detail` backend
 * path — covering it guards that branch specifically. `scenes` (PSY-906) is a
 * derived aggregation; an unresolvable slug 404s at `/scenes/<slug>`.
 */
const PROXY_FIXED_ENTITIES = [
  'shows',
  'venues',
  'artists',
  'releases',
  'labels',
  'festivals',
  'tags',
  'scenes',
] as const

/**
 * Reserved, stable seeded slugs (from frontend/e2e/setup-db.sh) for the
 * over-404 regression guard. Both are proxy-intercepted types, so a 200 here
 * proves the proxy lets REAL pages through (it doesn't 404 valid slugs).
 * Reserved rows (not `.first()` cards) so parallel mutating workers can't
 * disturb them — same rationale as navigation.spec.ts.
 */
const VALID_SEEDED = [
  { label: 'show', path: '/shows/e2e-attendance-test' },
  { label: 'venue', path: '/venues/e2e-reserved-venue' },
  // Phoenix, AZ qualifies as a scene: setup-db.sh seeds 3 verified Phoenix
  // venues (Rebel Lounge / Crescent Ballroom / Valley Bar) — above the ≥2
  // verified-venue threshold — plus approved Phoenix shows. The slug is derived
  // (city+state), so no single row a parallel worker could delete gates it.
  { label: 'scene', path: '/scenes/phoenix-az' },
] as const

test.describe('Not-found pages — HTTP 404 status', () => {
  test('generic no-route match returns HTTP 404 with global not-found UI', async ({
    page,
  }) => {
    const response = await page.goto(`/this-route-does-not-exist-${NONCE}`)

    // KEY assertion: real 404 status, not a soft-404 200.
    expect(response?.status()).toBe(404)

    // The app/not-found.tsx content, which app/global-not-found.tsx renders
    // inside <main>.
    const main = page.getByRole('main')
    await expect(
      main.getByRole('heading', { name: '404', level: 1 })
    ).toBeVisible({ timeout: 10_000 })
    await expect(main.getByText('Page not found')).toBeVisible()
    // "Go home" link is the global not-found's primary CTA.
    await expect(main.getByRole('link', { name: 'Go home' })).toBeVisible()

    // Next keeps the not-found document across a client-side navigation, so a
    // link can change the URL and leave the 404 up (NotFoundSlot).
    await main.getByRole('link', { name: 'Browse shows' }).click()
    await expect(page).toHaveURL(/\/shows$/)
    await expect(
      main.getByRole('heading', { name: 'Upcoming Shows', level: 1 })
    ).toBeVisible({ timeout: 15_000 })
    await expect(main.getByRole('heading', { name: '404' })).toHaveCount(0)
  })

  for (const entity of PROXY_FIXED_ENTITIES) {
    test(`invalid /${entity}/<slug> returns HTTP 404`, async ({ page }) => {
      const response = await page.goto(`/${entity}/nonexistent-${NONCE}`)

      // KEY assertion: proxy.ts rewrote the unknown slug to a real 404.
      expect(
        response?.status(),
        `invalid /${entity} slug must return 404 (proxy.ts existence check); ` +
          `a 200 means the proxy regressed or this type isn't covered`
      ).toBe(404)
    })
  }

  test('invalid tag slug returns HTTP 404 with GLOBAL not-found UI (proxy bypasses route-local not-found)', async ({
    page,
  }) => {
    // The invalid-tag case exercises proxy.ts's lone non-uniform backend path
    // (`/tags/<slug>/detail`, vs `/<type>/<slug>` for the other six). The status
    // assertion below proves that branch 404s correctly.
    const response = await page.goto(`/tags/nonexistent-${NONCE}`)
    expect(response?.status()).toBe(404)

    // IMPORTANT — proxy.ts rewrites EVERY unknown entity slug (all 7 types) to
    // a SINGLE synthetic no-route path (`/_psy-not-found`). That path renders
    // the GLOBAL `app/global-not-found.tsx`, NOT the route-local
    // `app/tags/[slug]/not-found.tsx`. The tag page never renders on a direct
    // navigation (the proxy short-circuits before it), so its co-located
    // not-found.tsx ("Tag Not Found" / "Back to Tags") does NOT fire here.
    // (It would only fire on a client-side RSC prefetch, which proxy.ts's
    // `missing: [next-router-prefetch, purpose:prefetch]` excludes — not a
    // full `page.goto`.) So we assert the global 404 UI that actually renders.
    // Verified against the captured page snapshot during the PSY-721 e2e run.
    const main = page.getByRole('main')
    await expect(
      main.getByRole('heading', { name: '404', level: 1 })
    ).toBeVisible({ timeout: 10_000 })
    await expect(main.getByText('Page not found')).toBeVisible()
  })

  for (const { label, path } of VALID_SEEDED) {
    test(`valid seeded ${label} returns HTTP 200 (proxy does not over-404)`, async ({
      page,
    }) => {
      const response = await page.goto(path)

      // Over-404 guard: a real, seeded slug must still resolve to 200. If this
      // flips to 404, proxy.ts is incorrectly 404-ing valid pages.
      expect(
        response?.status(),
        `valid seeded ${label} (${path}) must return 200 — proxy.ts must not over-404 real pages`
      ).toBe(200)

      // Sanity: the success-state H1 (entity name) renders, not a 404 body.
      await expect(
        page.getByRole('main').getByRole('heading', { level: 1 })
      ).toBeVisible({ timeout: 10_000 })
    })
  }

  /**
   * PSY-913 over-404 guard for RESERVED static routes under a proxied prefix.
   *
   * `proxy.ts`'s `/shows/:path*` matcher intercepts `/shows/submit`, a REAL
   * Next route (`app/shows/submit/page.tsx`), NOT an entity slug. PSY-897's
   * shows phase made the proxy existence-check `submit` as if it were a slug →
   * backend 404 → rewrote the genuine page to a 404, breaking the full E2E
   * suite on main (`submit-show.spec.ts`). `RESERVED_SEGMENTS` excludes it.
   * This test pins that the proxy lets the real page through. (Distinct from
   * the seeded-slug guard above: a slug-existence backend call would 404 it;
   * the exclusion is what saves it.)
   */
  test.describe('Reserved static routes under proxied prefixes (PSY-913)', () => {
    test('/shows/submit is NOT 404-ed by proxy (real route renders, anon → client-redirect to /auth)', async ({
      page,
    }) => {
      // `/shows/submit` is a client component with no server `notFound()`, so the
      // INITIAL document is HTTP 200 (pre-fix the proxy rewrote it to the
      // synthetic no-route path → 404). The page then client-redirects anon
      // visitors to `/auth` (verified: app/shows/submit/page.tsx delegates to
      // useAuthRouteGuard, whose effect pushes the sign-in href). Both
      // assertions together prove the proxy let the real page render+hydrate,
      // not 404.
      const response = await page.goto('/shows/submit')
      expect(
        response?.status(),
        '/shows/submit must return 200 — proxy.ts must not existence-check this static route (PSY-913)'
      ).toBe(200)

      // The anon client-redirect only fires if the real page hydrated. A 404
      // body would never reach this useEffect.
      await page.waitForURL(/\/auth/, { timeout: 10_000 })
      await expect(
        page.getByText('Sign in to your account')
      ).toBeVisible({ timeout: 5_000 })
    })
  })

  /**
   * `/shows/saved` sits under the proxied `/shows/:path*` prefix but is not a
   * page: a `redirects()` entry in `next.config.ts` answers it, and Next
   * evaluates that before the proxy, so no existence check can 404 it and no
   * page streams a 200 ahead of the redirect.
   */
  test.describe('Config redirects under proxied prefixes', () => {
    test('/shows/saved answers a 308 to /library, carrying the query string (anon lands on /auth)', async ({
      page,
      request,
    }) => {
      // At a CI shard's start `goto` takes up to about 11 s, and a passing
      // run spends up to about 10 s in the redirects after it. The 25 s wait
      // below and this budget leave room for a slower runner.
      test.setTimeout(45_000)

      const redirect = await request.get('/shows/saved?submitted=pending', {
        maxRedirects: 0,
      })
      expect(
        redirect.status(),
        '/shows/saved must answer the permanent redirect itself, not a 200 page'
      ).toBe(308)
      const location = new URL(redirect.headers()['location'], 'http://origin')
      expect(`${location.pathname}${location.search}`).toBe(
        '/library?submitted=pending'
      )

      const response = await page.goto('/shows/saved')
      expect(new URL(response!.url()).pathname).toBe('/library')
      expect(response?.status()).toBe(200)

      // `/library` sends the anonymous visitor to `/auth` as a new document
      // (`useAuthRouteGuard` in app/library/page.tsx). The `/auth` navigation
      // is the signal (with no cookie the server render seeds the anonymous
      // profile, so there is no profile request to wait on). It settles on
      // commit: `/auth`'s load event also waits for every subresource of the
      // page, which says nothing about where the chain ended.
      await page.waitForURL(/\/auth/, { waitUntil: 'commit', timeout: 25_000 })
    })
  })
  /**
   * Scene-week routes (PSY-1577) — the proxy branch that handles a THIRD path
   * segment under `/scenes/`.
   *
   * The generic entity check only inspects the 3-segment `/<entity>/<slug>`
   * shape, so `/scenes/<slug>/<week>` fell straight through to
   * `NextResponse.next()` and every bad week key soft-404'd: the global 404 body
   * committed at HTTP 200. These pin both directions of the new branch, because
   * the proxy is the only thing that can produce a real 404 here — the page's
   * own `notFound()` fires after the shell has already streamed.
   */
  test.describe('Scene week routes (PSY-1577)', () => {
    test('rolling /scenes/<slug>/week returns HTTP 200 (proxy does not over-404)', async ({
      page,
    }) => {
      const response = await page.goto('/scenes/phoenix-az/week')
      expect(
        response?.status(),
        '/scenes/phoenix-az/week must return 200 — proxy.ts must not over-404 the rolling week route'
      ).toBe(200)
      await expect(
        page.getByRole('main').getByRole('heading', { level: 1 })
      ).toBeVisible({ timeout: 10_000 })
    })

    test('a week key that does not exist returns HTTP 404', async ({ page }) => {
      // 2025 has 52 ISO weeks, so 2025-W53 is well-formed but unreal. Only the
      // backend can say so, which is why the proxy existence-checks the week
      // endpoint rather than re-deriving the calendar in TS.
      const response = await page.goto('/scenes/phoenix-az/2025-W53')
      expect(
        response?.status(),
        '/scenes/phoenix-az/2025-W53 must return 404 — a well-formed but nonexistent week must not soft-404'
      ).toBe(404)
    })

    test('a non-week segment under a scene returns HTTP 404', async ({ page }) => {
      const response = await page.goto('/scenes/phoenix-az/garbage')
      expect(
        response?.status(),
        '/scenes/phoenix-az/garbage must return 404 — no route can serve it'
      ).toBe(404)
    })

    test('a week under an unresolvable scene returns HTTP 404', async ({ page }) => {
      const response = await page.goto('/scenes/nowhere-zz/week')
      expect(
        response?.status(),
        '/scenes/nowhere-zz/week must return 404 — the scene itself does not resolve'
      ).toBe(404)
    })
  })

  /**
   * Scene WINDOW routes (PSY-1849) — the same third-segment branch, for the two
   * multi-day rolling windows.
   *
   * These are the reason the branch needed extending at all: `proxy.ts` 404s any
   * segment under `/scenes/<slug>/` that it does not recognise, so both routes
   * were hard-404ed before Next ever saw them. Nothing short of reading the HTTP
   * status can tell that from a page choosing not to exist, which is why it is
   * pinned here rather than in the unit suite.
   */
  test.describe('Scene window routes (PSY-1849)', () => {
    for (const segment of ['this-weekend', 'next-4-weeks']) {
      test(`rolling /scenes/<slug>/${segment} returns HTTP 200 (proxy does not over-404)`, async ({
        page,
      }) => {
        const response = await page.goto(`/scenes/phoenix-az/${segment}`)
        expect(
          response?.status(),
          `/scenes/phoenix-az/${segment} must return 200 — proxy.ts must not over-404 the rolling window route`
        ).toBe(200)
        await expect(
          page.getByRole('main').getByRole('heading', { level: 1 })
        ).toBeVisible({ timeout: 10_000 })
      })

      test(`/${segment} under an unresolvable scene returns HTTP 404`, async ({ page }) => {
        const response = await page.goto(`/scenes/nowhere-zz/${segment}`)
        expect(
          response?.status(),
          `/scenes/nowhere-zz/${segment} must return 404 — the scene itself does not resolve`
        ).toBe(404)
      })
    }
  })

  /**
   * Scene-day routes (PSY-1627) — the same third-segment branch, for the
   * nightly pages.
   *
   * Same failure mode as the week routes above and the same reason it can only
   * be caught here: the proxy is the only thing that can produce a real 404 for
   * these paths, and nothing short of reading the HTTP status can tell a 404
   * from a 404 body served at 200.
   */
  test.describe('Scene day routes (PSY-1627)', () => {
    test('rolling /scenes/<slug>/tonight returns HTTP 200 (proxy does not over-404)', async ({
      page,
    }) => {
      const response = await page.goto('/scenes/phoenix-az/tonight')
      expect(
        response?.status(),
        '/scenes/phoenix-az/tonight must return 200 — proxy.ts must not over-404 the rolling day route'
      ).toBe(200)
      // The SCENE, not merely "an h1 rendered". `app/not-found.tsx` puts its
      // own <h1>404</h1> inside the same <main>, so a presence check passes on
      // a soft-404 — which is the one failure this whole block exists to
      // catch, and the one the cheap scene probe could reintroduce.
      await expect(
        page.getByRole('main').getByRole('heading', { level: 1 })
      ).toContainText('Phoenix', { timeout: 10_000 })
    })

    // The `[period]` segment now dispatches BOTH shapes from one route. Nothing
    // else asserts the week branch still resolves to the week view: the week
    // block above is decided entirely by proxy.ts before the page component
    // runs, so a branch-order regression there would ship green.
    test('the shared period route still renders the WEEK view for a week key', async ({
      page,
    }) => {
      const response = await page.goto('/scenes/phoenix-az/2026-W31')
      expect(response?.status()).toBe(200)
      // A marker only the week view emits — the day view has no week range.
      await expect(page.getByRole('main')).toContainText(/Mon,.*–.*Sun,/, {
        timeout: 10_000,
      })
    })

    test('/tonight declares itself as its canonical', async ({ page }) => {
      // /tonight is the URL the scene's tonight searches should rank and the
      // one the sitemap announces, so it names itself: never a week permalink,
      // which rotates every Monday, and never a dated day.
      await page.goto('/scenes/phoenix-az/tonight')
      const href = await page.locator('link[rel="canonical"]').getAttribute('href')

      expect(href, '/tonight must declare a canonical').toBeTruthy()
      expect(href, 'the canonical must be /tonight itself').toBe(
        'https://psychichomily.com/scenes/phoenix-az/tonight'
      )
    })

    /**
     * A real DATED day permalink still resolves.
     *
     * A dated permalink is no rolling page's canonical, but it is still linked
     * from every day page's prev/next chips, and this is the
     * only place the assembled path (proxy.ts's date branch, then `[period]`'s
     * `looksLikeCalendarDate` dispatch to the DAY view) is exercised against a
     * date the server agrees exists. Without it, a change that 404s or
     * soft-404s every dated permalink ships green.
     */
    test('a real dated day permalink returns HTTP 200 and renders the DAY view', async ({
      page,
    }) => {
      // Read the date off the page rather than hardcoding today's: a fixed date
      // would keep passing while testing nothing, since any valid date 200s.
      //
      // Parsed in the page rather than via a Playwright text filter because the
      // day route emits SEVERAL ld+json blocks and one of them is a top-level
      // ARRAY (the MusicEvent graph), so the block has to be identified by its
      // parsed @type, not by matching source text.
      await page.goto('/scenes/phoenix-az/tonight')
      const leaf = await page.evaluate(() => {
        const blocks = document.querySelectorAll('script[type="application/ld+json"]')
        for (const block of Array.from(blocks)) {
          const parsed = JSON.parse(block.textContent ?? 'null')
          if (parsed && !Array.isArray(parsed) && parsed['@type'] === 'BreadcrumbList') {
            return parsed.itemListElement[parsed.itemListElement.length - 1].item as string
          }
        }
        return null
      })

      expect(leaf, '/tonight must emit a BreadcrumbList').toBeTruthy()
      expect(
        leaf,
        'the breadcrumb leaf must name the dated day permalink'
      ).toMatch(/\/scenes\/phoenix-az\/\d{4}-\d{2}-\d{2}$/)

      const { pathname } = new URL(leaf!)
      const response = await page.goto(pathname)
      expect(
        response?.status(),
        `${pathname} must return 200 — it is linked from every day page`
      ).toBe(200)
      await expect(
        page.getByRole('main').getByRole('heading', { level: 1 })
      ).toContainText('Phoenix', { timeout: 10_000 })

      // The DAY view, not the week view. `[period]` dispatches both shapes, so
      // a branch-order regression there would otherwise ship green. Asserted on
      // the canonical rather than on rendered prose: a dated day permalink is
      // its own canonical, while the week view would declare a `-W##` key.
      const served = await page.locator('link[rel="canonical"]').getAttribute('href')
      expect(
        served,
        'a dated day permalink must self-canonicalize, proving the DAY branch ran'
      ).toBe(`https://psychichomily.com${pathname}`)
    })

    test('a date that does not exist returns HTTP 404', async ({ page }) => {
      // February never has 30 days. Go's date parser NORMALIZES this to March
      // 2nd rather than rejecting it, so only the backend's round-trip check
      // stands between an impossible date and a duplicate URL for a real day.
      const response = await page.goto('/scenes/phoenix-az/2026-02-30')
      expect(
        response?.status(),
        '/scenes/phoenix-az/2026-02-30 must return 404 — an impossible date must not soft-404'
      ).toBe(404)
    })

    test('tonight under an unresolvable scene returns HTTP 404', async ({ page }) => {
      const response = await page.goto('/scenes/nowhere-zz/tonight')
      expect(
        response?.status(),
        '/scenes/nowhere-zz/tonight must return 404 — the scene itself does not resolve'
      ).toBe(404)
    })
  })

  /**
   * Scene canonical redirects. A metro member city (Tempe is in the Phoenix
   * metro) and a case variant of the slug answer a permanent redirect to the
   * metro's lowercase URL on every scene shape, in ONE hop, keeping the rest of
   * the path and the query string; a lower-case ISO week key is upper-cased in
   * the same hop. The canonical URL itself answers 200 with the scene.
   */
  test.describe('Scene canonical redirects', () => {
    const shapes = ['', '/tonight', '/this-weekend', '/week', '/next-4-weeks', '/2026-W31', '/2026-07-31']

    for (const shape of shapes) {
      test(`a member city and a case variant of /scenes/phoenix-az${shape} redirect to it in one hop`, async ({
        page,
        request,
      }) => {
        const target = `/scenes/phoenix-az${shape}`
        for (const from of [`/scenes/tempe-az${shape}`, `/scenes/TEMPE-AZ${shape.toLowerCase()}`, `/scenes/PHOENIX-AZ${shape}`]) {
          const redirect = await request.get(`${from}?utm_source=e2e`, { maxRedirects: 0 })
          expect(redirect.status(), `${from} must answer the permanent redirect itself`).toBe(308)
          const location = new URL(redirect.headers()['location'], 'http://origin')
          expect(`${location.pathname}${location.search}`, from).toBe(`${target}?utm_source=e2e`)
        }

        const response = await page.goto(`/scenes/tempe-az${shape}`)
        expect(response?.status(), `${target} must render once reached`).toBe(200)
        expect(new URL(response!.url()).pathname).toBe(target)
        // One hop: the request the page answered was redirected from the
        // member-city URL, and that one was not itself redirected.
        expect(response!.request().redirectedFrom()?.redirectedFrom() ?? null).toBeNull()
        await expect(
          page.getByRole('main').getByRole('heading', { level: 1 })
        ).toBeVisible({ timeout: 10_000 })
      })
    }

    test('the canonical scene URL answers 200 without a redirect', async ({ request }) => {
      const response = await request.get('/scenes/phoenix-az', { maxRedirects: 0 })
      expect(response.status()).toBe(200)
    })

    test('an unknown scene slug still returns HTTP 404', async ({ request }) => {
      const response = await request.get('/scenes/NO-SUCH-CITY-ZZ', { maxRedirects: 0 })
      expect(response.status()).toBe(404)
    })
  })

  /**
   * Radio station, show, episode and channel routes. Seeded rows come from
   * backend/internal/seeddata/radio.go: KEXP carries The Morning Show, which
   * has an episode on 2025-01-15, and WFMU's Give the Drummer Radio stream is
   * `wfmu-drummer`. A show is a 404 under any station segment but its own.
   */
  test.describe('Radio routes', () => {
    // Titles carry `{nonce}` rather than NONCE itself: each worker computes its
    // own NONCE, and a title that differs between processes is not found.
    const missing = [
      '/radio/nonexistent-{nonce}',
      '/radio/kexp/nonexistent-{nonce}',
      '/radio/nonexistent-{nonce}/the-morning-show',
      '/radio/wfmu/the-morning-show',
      '/radio/kexp/nonexistent-{nonce}/2025-01-15',
      '/radio/kexp/the-morning-show/2025-01-16',
      '/radio/kexp/the-morning-show/2025-02-30',
      '/radio/wfmu/channel/nonexistent-{nonce}',
      '/radio/playlists/nonexistent-{nonce}',
    ]
    for (const template of missing) {
      const pathname = template.replace('{nonce}', NONCE)
      test(`${template} returns HTTP 404`, async ({ page }) => {
        const response = await page.goto(pathname)
        expect(response?.status(), `${pathname} must return 404, not a not-found body at 200`).toBe(404)
      })
    }

    const present = [
      '/radio',
      '/radio/kexp',
      '/radio/kexp/the-morning-show',
      '/radio/kexp/the-morning-show/2025-01-15',
      '/radio/wfmu/channel/drummer',
      '/radio/new-releases',
      '/radio/playlists',
    ]
    for (const pathname of present) {
      test(`${pathname} returns HTTP 200 (proxy does not over-404)`, async ({ page }) => {
        const response = await page.goto(pathname)
        expect(response?.status(), `${pathname} must return 200`).toBe(200)
        await expect(page.getByRole('main').getByRole('heading', { level: 1 })).toBeVisible({
          timeout: 10_000,
        })
      })
    }
  })

  /**
   * Collections, as a visitor without a session sees them. A private
   * collection answers exactly as a missing one; the backend existence suite
   * pins that, since no private collection is seeded here.
   */
  test.describe('Collections', () => {
    test('an unknown collection returns HTTP 404', async ({ page }) => {
      const response = await page.goto(`/collections/nonexistent-${NONCE}`)
      expect(response?.status()).toBe(404)
    })

    test('a public collection returns HTTP 200 (proxy does not over-404)', async ({ page }, testInfo) => {
      // setup-db.sh seeds one public collection per worker user, slugged
      // with that user's id; it is read here rather than assumed.
      const userId = await lookupWorkerUserId(workerAuthFile(testInfo.workerIndex))
      const response = await page.goto(`/collections/e2e-worker-collection-${userId}`)
      expect(response?.status()).toBe(200)
      await expect(page.getByRole('main').getByRole('heading', { level: 1 })).toBeVisible({
        timeout: 10_000,
      })
    })
  })
})
