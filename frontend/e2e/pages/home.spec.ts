import { test, expect } from '../fixtures'
import type { Locator, Page } from '@playwright/test'
import { USER_COUNT, userAuthFileForWorker } from '../global-setup'
import {
  lookupWorkerUserId,
  resetTestFixtures,
} from '../fixtures/test-fixtures-reset'
import { CLIENT_NAVIGATION_TIMEOUT_MS, warmRoutes } from '../helpers/navigation'

// The homepage has two server-picked viewer variants (PSY-2103). These are the
// ANONYMOUS one; the signed-in variant has its own describe below.
test.describe('Homepage', () => {
  test('loads and displays upcoming shows', { tag: '@smoke' }, async ({ page }) => {
    await page.goto('/')

    // Page title (PSY-389: global "%s | Psychic Homily" template, no
    // "Arizona Music Community").
    await expect(page).toHaveTitle(/Psychic Homily/)

    // Discovery hero (PSY-389; PSY-1137 animated wordmark). The <h1> is the
    // "Psychic Homily" wordmark (an sr-only heading backs the decorative canvas
    // for SEO/a11y); the tagline below it is supporting copy, not a heading.
    await expect(
      page.getByRole('heading', { name: 'Psychic Homily', level: 1 })
    ).toBeVisible()
    // Scope to <main>: the footer brand column carries this same tagline
    // (PSY-1533), so an unscoped match resolves to two elements and
    // strict-mode-violates. The footer is a sibling of <main> in the root
    // layout, so this isolates the hero copy.
    await expect(
      page.getByRole('main').getByText('Your music knowledge graph.')
    ).toBeVisible()

    // Current stats band (PSY-1431) — global stats under the hero.
    await expect(
      page.getByRole('region', { name: /current stats/i })
    ).toBeVisible({ timeout: 10_000 })
    await expect(page.getByText('shows in the next 7 days')).toBeVisible()
    await expect(page.getByText('entities in the graph')).toBeVisible()

    // "Upcoming shows" section heading
    await expect(
      page.getByRole('heading', { name: /upcoming shows/i })
    ).toBeVisible()

    // "View all shows" link to /shows (quiet link above the list)
    await expect(
      page.getByRole('link', { name: /view all shows/i }).first()
    ).toBeVisible()

    // Wait for show cards to load (client-side fetch via TanStack Query)
    await expect(page.locator('article').first()).toBeVisible({
      timeout: 10_000,
    })

    // Verify at least one show card has a link (artist or venue)
    const firstShow = page.locator('article').first()
    await expect(firstShow.locator('a').first()).toBeVisible()
    await expect(firstShow.getByRole('link', { name: 'Details' })).toBeVisible()
  })

  test('displays navigation links', async ({ page }) => {
    await page.goto('/')

    // Top-bar primary nav (PSY-1013): explicit links + the menu triggers,
    // visible on the default 1280x720 viewport (>= the lg breakpoint). Scope to
    // the Primary nav landmark — the editorial footer (PSY-389) and the hero
    // discovery row also expose "Shows"/"Artists" links, so an unscoped
    // getByRole would strict-mode-violate.
    const primaryNav = page.getByRole('navigation', { name: 'Primary' })
    await expect(primaryNav.getByRole('link', { name: 'Shows' })).toBeVisible()
    await expect(primaryNav.getByRole('link', { name: 'Artists' })).toBeVisible()
    await expect(primaryNav.getByRole('button', { name: 'Browse the catalog' })).toBeVisible()
    await expect(primaryNav.getByRole('button', { name: 'Contribute' })).toBeVisible()

    // Login link visible when not authenticated
    await expect(page.getByRole('link', { name: /login/i })).toBeVisible()

    // Destinations the retired sidebar exposed directly are now reachable
    // inside the menus (no discoverability regression — PSY-1013).
    await primaryNav.getByRole('button', { name: 'Browse the catalog' }).click()
    await expect(page.getByRole('menuitem', { name: 'Venues' })).toBeVisible()
    await page.keyboard.press('Escape')

    await primaryNav.getByRole('button', { name: 'Contribute' }).click()
    await expect(page.getByRole('menuitem', { name: 'Blog' })).toBeVisible()
    await expect(page.getByRole('menuitem', { name: 'DJ Sets' })).toBeVisible()
  })

  test('displays discovery sections and footer (PSY-389)', async ({ page }) => {
    await page.goto('/')

    // Discover quick-links row in the hero
    await expect(
      page.getByRole('link', { name: 'Shows in any city' })
    ).toBeVisible()

    // Scene-graph section (PSY-1344/1450). Lazy-mounted on scroll intent, and
    // the heading names whichever seeded scene is liveliest, so match the whole
    // heading with the city as the wildcard. Fully anchored on purpose: the
    // section's copy must carry no time window, and an unanchored pattern would
    // still pass on a reintroduced one. The e2e seed carries a metro'd
    // Phoenix scene (PSY-1319), so the section must not self-hide. Scroll
    // deterministically to the section BELOW it (radio renders immediately)
    // rather than a magic wheel delta, so content growth can't strand the
    // observer.
    await page
      .getByRole('heading', { name: /latest radio shows/i })
      .scrollIntoViewIfNeeded()
    await expect(
      page.getByRole('heading', { name: /^the .+ scene graph$/i })
    ).toBeVisible({ timeout: 10_000 })
    await expect(
      page.getByRole('link', { name: /open the graph/i })
    ).toBeVisible()
    // The graph area must settle to a real state — canvas (aria-label) or
    // the honest empty-roster fallback — and never the error card. This
    // catches a 500ing graph endpoint or a failed ForceGraphView chunk,
    // which the heading/CTA assertions alone would miss. (The seed stamps
    // venue metros but not artist home metros, so an empty based-here
    // roster is a legitimate settled state here.)
    const graph = page.getByLabel(/knowledge graph of the .* scene/i)
    const emptyGraph = page.getByText(/not enough connected names/i)
    await expect(graph.or(emptyGraph)).toBeVisible({ timeout: 15_000 })
    // Count copy is truthful only when a settled canvas roster exists; the
    // fallback deliberately carries no synthetic "0 artists" caption.
    // `[^.]*` rather than `.*` for the city: a greedy wildcard would happily
    // swallow a reintroduced "… tied to Phoenix this month." and still pass.
    const graphCaption = page.getByText(
      /of the most connected artists tied to [^.]*\. Ties like shared bills and labels link them/i
    )
    if (await graph.isVisible()) await expect(graphCaption).toBeVisible()
    else await expect(graphCaption).toHaveCount(0)
    await expect(page.getByText(/the graph couldn’t load/i)).toHaveCount(0)

    // Latest radio shows section + station cards deep-linking to their /radio
    // tabs. Card content is real data now (PSY-1329), so assert only the
    // stable editorial aria-label prefix (call sign · city) — the seeded e2e
    // DB may or may not carry radio episodes.
    await expect(
      page.getByRole('heading', { name: /latest radio shows/i })
    ).toBeVisible()
    await expect(
      page.getByRole('link', { name: /KEXP · Seattle/i })
    ).toHaveAttribute('href', '/radio/kexp')

    // Editorial footer columns (PSY-389). Scope to the footer landmark — the
    // hero also renders a "Discover" quick-links nav, so an unscoped match is
    // a strict-mode violation (two `navigation[name="Discover"]` on the page).
    await expect(
      page.getByRole('contentinfo').getByRole('navigation', { name: 'Discover' })
    ).toBeVisible()
    await expect(
      page.getByRole('contentinfo').getByText('Your music knowledge graph.')
    ).toBeVisible()
  })

  test('never offers the Customize home control (PSY-2104)', async ({ page }) => {
    await page.goto('/')

    await expect(
      page.getByRole('button', { name: 'Customize home' })
    ).toHaveCount(0)
  })
})

/** Resolves once a home-layout write of `method` has landed. Changes apply
 *  optimistically, so a reload or a next step taken on a UI assertion alone
 *  races the commit. */
function layoutWritten(page: Page, method: 'PUT' | 'DELETE') {
  return page.waitForResponse(
    response =>
      response.url().includes('/auth/preferences/home-layout') &&
      response.request().method() === method &&
      response.ok()
  )
}

/** Resolves once the signed-in home has settled: the venues section has left
 *  its one loading state, for its map or for nothing (an area with no rooms
 *  to map). Opening Customize before then races that change of state, which
 *  moves everything below the section. Waits on the section's own marker, so
 *  it also holds while the section is hidden (nothing to wait for). */
async function homeSettled(page: Page) {
  await expect(
    page.getByRole('button', { name: /customize home/i })
  ).toHaveCount(1)
  await expect(
    page.locator('[data-testid="home-nearby-venues"][data-state="loading"]')
  ).toHaveCount(0, { timeout: 10_000 })
}

/** Unchecks a Customize row that is checked. The row flips a moment AFTER the
 *  click: the optimistic write first waits out any profile read in flight.
 *  Playwright's own `uncheck()` re-reads the box straight after clicking and
 *  throws if it has not changed yet, so the wait here is a retrying
 *  assertion instead. */
async function uncheckRow(row: Locator) {
  await expect(row).toBeChecked()
  await row.click()
  await expect(row).not.toBeChecked()
}

test.describe('Homepage (signed in)', () => {
  // PSY-2103: the saved-shows module replaces the wordmark hero, and the
  // general "Upcoming shows" section is gone for signed-in viewers.
  //
  // These tests assert the ZERO state on a worker user that every other spec
  // on this worker shares, and save-show.spec unsaves only as its last step. A
  // reset at SETUP is what protects the first attempt from a sibling's
  // leftovers; `cleanBetweenRetries` runs at teardown and only protects a
  // retry, so both are used.
  test.beforeEach(async ({}, testInfo) => {
    const authFile = userAuthFileForWorker(testInfo.workerIndex % USER_COUNT)
    await resetTestFixtures(await lookupWorkerUserId(authFile))
  })

  // The relocated Discover row reaches /artists by client navigation, whose
  // URL wait would otherwise take the route's first compile.
  test.beforeAll(async ({ browser }, testInfo) => {
    await warmRoutes(browser, testInfo, ['/artists'])
  })

  test('replaces the hero with the saved-shows module', async ({
    authenticatedPage,
    cleanBetweenRetries: _cleanup,
  }) => {
    await authenticatedPage.goto('/')

    await expect(
      authenticatedPage.getByRole('heading', {
        name: 'Your upcoming shows',
        level: 2,
      })
    ).toBeVisible()

    // The logged-out hero and its sign-up nudge are gone.
    await expect(
      authenticatedPage.getByRole('heading', {
        name: 'Psychic Homily',
        level: 1,
      })
    ).toHaveCount(0)

    // The general list is gone, and /shows is still one click away.
    await expect(
      authenticatedPage.getByRole('heading', { name: 'Upcoming shows', exact: true })
    ).toHaveCount(0)
    await expect(
      authenticatedPage.getByRole('link', { name: /view all shows/i })
    ).toHaveCount(0)
    await expect(
      authenticatedPage.getByRole('link', { name: 'Find a show' })
    ).toBeVisible()
    // Nothing saved, so no Library pointer in the header.
    await expect(
      authenticatedPage.getByRole('link', { name: /in library/i })
    ).toHaveCount(0)

    // Zero-saves prompt row.
    await expect(
      authenticatedPage.getByText('Save a show and it shows up here.')
    ).toBeVisible()

    // The nearby list renders for every signed-in viewer, saves or none.
    await expect(
      authenticatedPage.getByRole('heading', {
        name: /Shows (near you )?this week/,
      })
    ).toBeVisible()
    await expect(
      authenticatedPage.getByRole('link', { name: /all upcoming shows/i })
    ).toBeVisible()
    await expect(
      authenticatedPage.locator('article').first()
    ).toBeVisible({ timeout: 10_000 })
  })

  // The Home tab's masthead: the dot wordmark takes the bar's eye cell below
  // `sm` with the dateline under it; from `sm` the bar is as shipped and the
  // nameplate sits above the sections. Every other route keeps the eye.
  test('sets the bar wordmark and dateline on phones, the nameplate from sm', async ({
    authenticatedPage: page,
  }) => {
    const brand = page
      .getByRole('banner')
      .getByRole('link', { name: 'Psychic Homily, home' })
    const main = page.getByRole('main')

    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto('/')
    await expect(brand.getByRole('img', { name: 'Psychic Homily' })).toBeVisible()
    await expect(
      main.getByText(/· [\d,]+ shows? in the next 7 days · [\d,]+ entit(y|ies)$/i)
    ).toBeVisible({ timeout: 10_000 })
    // The page's own sr-only heading stays the only h1.
    await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1)

    // Narrower than the 390px board, the mark gives up width: the search
    // target stays inside the bar's padding and the page does not scroll
    // sideways.
    for (const width of [360, 320]) {
      await page.setViewportSize({ width, height: 700 })
      await expect(async () => {
        const search = await page
          .getByRole('banner')
          .getByRole('search')
          .boundingBox()
        expect(search).not.toBeNull()
        expect(search!.x + search!.width).toBeLessThanOrEqual(width - 16)
        expect(
          await page.evaluate(() => document.documentElement.scrollWidth)
        ).toBeLessThanOrEqual(width)
      }).toPass({ timeout: 5_000 })
    }
    // From sm the bar is as shipped (eye + text wordmark) and the page
    // carries the nameplate and the long dateline.
    for (const width of [768, 1440]) {
      await page.setViewportSize({ width, height: 900 })
      await expect(brand.getByRole('img', { name: 'Psychic Homily' })).toBeHidden()
      await expect(brand.locator('img')).toBeVisible()
      await expect(brand.getByText('Psychic Homily', { exact: true })).toBeVisible()
      await expect(main.getByRole('img', { name: 'Psychic Homily' })).toBeVisible()
      await expect(
        main.getByText(
          /· [\d,]+ shows? in the next 7 days · [\d,]+ entit(y|ies) in the graph$/i
        )
      ).toBeVisible()
    }

    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto('/shows')
    await expect(brand.getByRole('img', { name: 'Psychic Homily' })).toHaveCount(0)
    await expect(brand.locator('img')).toBeVisible()
  })

  // The unit fake cannot compile GLSL. The WebGL2 canvas joins the mark only
  // once every program has compiled and linked, and a failure is logged with
  // console.error outside production, which the error fixture fails on.
  test('draws the nameplate rig with WebGL2 where it can, with its pause button', async ({
    authenticatedPage: page,
  }, testInfo) => {
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto('/')
    // CI's Chromium has WebGL2 (the Atlas spec asserts it); a local headless
    // shell may not, and then the rig must draw with Canvas 2D instead.
    const hasWebGL2 = await page.evaluate(
      () => !!document.createElement('canvas').getContext('webgl2')
    )
    testInfo.annotations.push({ type: 'renderer', description: hasWebGL2 ? 'webgl2' : 'canvas2d' })
    const mark = page.getByRole('main').getByRole('img', { name: 'Psychic Homily' })
    await expect(page.getByRole('button', { name: 'Pause animation', exact: true })).toBeVisible({
      timeout: 15_000,
    })
    await expect(async () => {
      const drawn = await mark.evaluate((el, webgl2Expected) => {
        const opacity = (node: Element | null | undefined) =>
          node ? getComputedStyle(node).opacity : 'missing'
        const gl = el.querySelector<HTMLCanvasElement>('span[aria-hidden] > canvas')
        const context = gl?.getContext('webgl2')
        const flat = el.querySelector<HTMLCanvasElement>(':scope > canvas')
        let inkedPixels = 0
        if (!webgl2Expected && flat && flat.width > 0 && flat.height > 0) {
          const pixels = flat.getContext('2d')!.getImageData(0, 0, flat.width, flat.height).data
          for (let i = 3; i < pixels.length; i += 4) if (pixels[i] > 0) inkedPixels++
        }
        return {
          // The text hides at the first frame drawn, the loading frame's
          // included, so this alone proves nothing about the rig.
          fallback: opacity(el.querySelector('[data-hero-fallback]')),
          webgl2: !!context && !context.isContextLost() && gl!.width > 0,
          glLayer: opacity(gl?.parentElement),
          // The rig places its canvas past the box, above it; the loading
          // frame sits at the box with no offset.
          flatTop: flat ? parseFloat(flat.style.top) || 0 : 0,
          flatLayer: opacity(flat),
          inkedPixels,
        }
      }, hasWebGL2)
      expect(drawn.fallback, 'the text fallback is still showing').toBe('0')
      if (hasWebGL2) {
        expect(drawn.webgl2, 'no live WebGL2 canvas in the nameplate').toBe(true)
        expect(drawn.glLayer).toBe('1')
      } else {
        expect(drawn.webgl2).toBe(false)
        expect(drawn.flatTop, 'the rig never took the Canvas 2D canvas over').toBeLessThan(0)
        expect(drawn.flatLayer).toBe('1')
        expect(drawn.inkedPixels, 'the Canvas 2D rig drew nothing').toBeGreaterThan(0)
      }
    }).toPass({ timeout: 15_000 })
    if (hasWebGL2) {
      // GL pixels cannot be read back (the drawing buffer is not preserved),
      // so compare the mark with its GL layer shown and hidden. The 2D canvas
      // is emptied once WebGL2 takes over: a GL layer that drew nothing
      // changes nothing.
      const glLayer = mark.locator('span[aria-hidden]:has(> canvas)')
      await expect(async () => {
        const shown = await mark.screenshot()
        await glLayer.evaluate(el => (el.style.visibility = 'hidden'))
        const hidden = await mark.screenshot()
        await glLayer.evaluate(el => (el.style.visibility = ''))
        expect(shown.equals(hidden), 'the WebGL2 rig drew nothing').toBe(false)
      }).toPass({ timeout: 10_000 })
    }
  })

  // AC3 (second half) and AC4: the save loop this ticket exists to close.
  // Saving from the nearby list must move the row into the module with no
  // reload, and unsaving from the module must send it back and reach /library.
  test('moves a show between the nearby list and the module without a reload', async ({
    authenticatedPage,
    cleanBetweenRetries: _cleanup,
  }) => {
    await authenticatedPage.goto('/')

    // The heading drops "near you" when the city was only a guess (no geo in
    // the e2e stack), so match either form.
    const nearby = authenticatedPage.getByRole('region', {
      name: /Shows (near you )?this week/,
    })
    await expect(nearby.locator('article').first()).toBeVisible({
      timeout: 10_000,
    })

    // Pin the row by its own accessible name so the assertions below cannot
    // silently follow a different show when the list reorders.
    const firstRow = nearby.locator('article').first()
    const savedTitle = await firstRow.getAttribute('aria-label')
    expect(savedTitle).toBeTruthy()

    const savedModule = authenticatedPage.getByRole('region', {
      name: 'Your upcoming shows',
    })

    await firstRow.getByRole('button', { name: 'Save show' }).click()

    // No goto(): the row must cross over on invalidation alone.
    const savedRow = savedModule.getByRole('article', {
      name: savedTitle!,
      exact: true,
    })
    await expect(savedRow).toBeVisible({ timeout: 10_000 })
    await expect(
      nearby.getByRole('article', { name: savedTitle!, exact: true })
    ).toHaveCount(0)
    await expect(savedModule.getByText('1 saved · soonest first')).toBeVisible()
    await expect(
      savedModule.getByRole('link', { name: 'All 1 saved show in Library →' })
    ).toHaveAttribute('href', '/library')

    // Unsave from the module: the row leaves it and returns to the nearby list.
    await savedRow
      .getByRole('button', { name: /remove from saved shows/i })
      .click()

    await expect(savedRow).toHaveCount(0, { timeout: 10_000 })
    await expect(
      authenticatedPage.getByText('Save a show and it shows up here.')
    ).toBeVisible()

    // ...and /library agrees on the next visit.
    await authenticatedPage.goto('/library')
    await expect(
      authenticatedPage.getByRole('main').getByText('Nothing saved yet.')
    ).toBeVisible({ timeout: 10_000 })
  })

  test('keeps the discovery sections below the module', async ({
    authenticatedPage,
  }) => {
    await authenticatedPage.goto('/')

    await expect(
      authenticatedPage.getByRole('link', { name: 'Shows in any city' })
    ).toBeVisible()

    // The signed-in home has no stats band; its counts are in the dateline.
    await expect(
      authenticatedPage.getByRole('region', { name: /current stats/i })
    ).toHaveCount(0)

    await authenticatedPage
      .getByRole('heading', { name: /latest radio shows/i })
      .scrollIntoViewIfNeeded()
    await expect(
      authenticatedPage.getByRole('heading', { name: /^the .+ scene graph$/i })
    ).toBeVisible({ timeout: 10_000 })
    await expect(
      authenticatedPage.getByRole('heading', { name: /latest radio shows/i })
    ).toBeVisible()
    // Signed in, radio is a list of station rows under an "All stations" link,
    // not the logged-out cards.
    await expect(
      authenticatedPage.getByRole('link', { name: 'All stations →' })
    ).toHaveAttribute('href', '/radio')
    // The row's name opens with its visible text. The seed carries one KEXP
    // episode, so line 1 names it; line 2 depends on now-playing.
    await expect(
      authenticatedPage.getByRole('link', {
        name: /^KEXP · The Morning Show, Seattle · /,
      })
    ).toHaveAttribute('href', '/radio/kexp')
    await expect(
      authenticatedPage.getByRole('link', { name: /browse all stations/i })
    ).toHaveCount(0)
  })

  // PSY-2104. One test, not four: each step depends on the one before it, and
  // the layout it writes is stored on the worker user that every other
  // signed-in spec shares. It therefore ENDS at the shipped default, and the
  // reset is asserted rather than assumed.
  // `user_preferences` is deliberately OUTSIDE the fixture-reset allowlist
  // ("upsert-on-login; resetting would hide regressions"), so neither the
  // per-worker teardown nor `cleanBetweenRetries` can undo what this test
  // writes. The DELETE therefore runs here, on every outcome, rather than as
  // the test's last line where a failure halfway through would skip it and
  // leave every later signed-in spec on this worker running against a
  // customized home. It covers every test in this describe on purpose: any of
  // them could be the one that fails mid-write once more land here.
  //
  // The status is asserted: a cleanup that silently 401s leaves exactly the
  // dirty state it exists to prevent, and the run still reports green.
  test.afterEach(async ({ authenticatedPage }) => {
    const response = await authenticatedPage.request.delete(
      '/api/auth/preferences/home-layout'
    )
    expect(response.status()).toBeLessThan(400)
  })

  test('hides, reorders and resets home sections, and remembers across a reload', async ({
    authenticatedPage: page,
    cleanBetweenRetries: _cleanup,
  }) => {
    // Every UI assertion below is satisfied BEFORE the write reaches the
    // backend, so each gesture is paired with the response it must have landed.
    const layoutWrite = (method: 'PUT' | 'DELETE') => layoutWritten(page, method)

    await page.goto('/')

    // Scoped to the list: the page carries other lists (nav, cards), and an
    // unscoped listitem query would resolve against whichever came first.
    const sectionRows = page
      .getByRole('list', { name: 'Home sections' })
      .getByRole('listitem')
    const customize = page.getByRole('button', { name: /customize home/i })
    await expect(customize).toHaveCount(1)
    await expect(customize).toHaveText('Customize home →')
    await expect(page.getByText(/your layout/i)).toHaveCount(0)

    await homeSettled(page)
    await customize.click()
    // Asserted, not assumed. If a previous run left this worker's user
    // customized, fail HERE naming the reason, rather than three assertions
    // later in a way that reads as a product bug.
    await expect(sectionRows).toHaveCount(6)
    await expect(sectionRows.nth(0)).toContainText('Your upcoming shows')
    await expect(sectionRows.nth(1)).toContainText('From your library')
    await expect(sectionRows.nth(2)).toContainText('Shows near you this week')
    await expect(sectionRows.nth(3)).toContainText('Venues near you')
    await expect(sectionRows.nth(4)).toContainText('Latest radio shows')
    await expect(sectionRows.nth(5)).toContainText('Scene graph')
    await expect(
      page.getByRole('button', { name: 'Reset to default' })
    ).toBeDisabled()

    const radioHeading = page.getByRole('heading', {
      name: /latest radio shows/i,
    })
    await expect(radioHeading).toBeVisible()

    const radioRow = page.getByRole('checkbox', { name: 'Latest radio shows' })
    await expect(radioRow).toBeChecked()

    // Hide it: the section goes, and the row says so.
    const hideWritten = layoutWrite('PUT')
    await uncheckRow(radioRow)
    await expect(radioHeading).toHaveCount(0)
    await hideWritten

    // Reorder: the scene graph one step up, which is a swap with the (hidden)
    // radio row rather than a re-sort.
    const moveWritten = layoutWrite('PUT')
    await page.getByRole('button', { name: 'Move Scene graph up' }).click()
    await expect(sectionRows.nth(4)).toContainText('Scene graph')
    await moveWritten

    // Persisted on the account, not in this tab.
    await page.reload()
    await expect(radioHeading).toHaveCount(0)
    await homeSettled(page)
    await customize.click()
    await expect(
      page.getByRole('checkbox', { name: 'Latest radio shows' })
    ).not.toBeChecked()
    await expect(sectionRows.nth(4)).toContainText('Scene graph')

    // Back to the shipped layout, so the rest of this worker's specs see the
    // page they were written against.
    const resetWritten = layoutWrite('DELETE')
    await page.getByRole('button', { name: 'Reset to default' }).click()
    await expect(
      page.getByRole('checkbox', { name: 'Latest radio shows' })
    ).toBeChecked()
    await expect(sectionRows.nth(2)).toContainText('Shows near you this week')
    await resetWritten
    await page.keyboard.press('Escape')
    await expect(radioHeading).toBeVisible()

    await page.reload()
    await expect(radioHeading).toBeVisible()
    await expect(
      page.getByRole('heading', { name: /Shows (near you )?this week/ })
    ).toBeVisible()
  })

  // The Discover row belongs to the nearby section; hiding that section moves
  // it to the saved-shows footer instead of taking it off the page. Scoped to
  // the two regions because the site footer carries a Discover nav of its own.
  // The afterEach DELETE restores the shipped layout.
  test('moves the Discover row to the saved-shows footer when the nearby section is hidden', async ({
    authenticatedPage: page,
    cleanBetweenRetries: _cleanup,
  }) => {
    await page.goto('/')

    const nearby = page.getByRole('region', {
      name: /Shows (near you )?this week/,
    })
    const savedModule = page.getByRole('region', {
      name: 'Your upcoming shows',
    })
    const discoverIn = (region: typeof nearby) =>
      region.getByRole('navigation', { name: 'Discover' })

    await expect(discoverIn(nearby)).toBeVisible()
    await expect(discoverIn(savedModule)).toHaveCount(0)

    const hideWritten = layoutWritten(page, 'PUT')
    await homeSettled(page)
    await page.getByRole('button', { name: /customize home/i }).click()
    await uncheckRow(
      page.getByRole('checkbox', { name: 'Shows near you this week' })
    )
    await expect(nearby).toHaveCount(0)
    await expect(discoverIn(savedModule)).toBeVisible()
    await hideWritten
    await page.keyboard.press('Escape')

    // The relocated row is the same five working links.
    await discoverIn(savedModule).getByRole('link', { name: 'Artists' }).click()
    await expect(page).toHaveURL(/\/artists$/, {
      timeout: CLIENT_NAVIGATION_TIMEOUT_MS,
    })
  })

  // Hiding both carriers sends the city link and the Discover row to the
  // row after the last section, above the one Customize control; hiding the
  // rest leaves the empty-state line and still exactly one control, whose
  // popover stays open and on screen while the page collapses under it. The
  // afterEach DELETE restores the shipped layout.
  test('carries the link rows to the page end and keeps one Customize control when every section is hidden', async ({
    authenticatedPage: page,
    cleanBetweenRetries: _cleanup,
  }) => {
    const hide = async (name: string) => {
      const written = layoutWritten(page, 'PUT')
      await uncheckRow(page.getByRole('checkbox', { name }))
      await written
    }

    await page.goto('/')

    const customize = page.getByRole('button', { name: /customize home/i })
    const pageEnd = page.getByTestId('home-page-end')
    const popover = page.getByRole('dialog', { name: 'Customize home' })
    await expect(customize).toHaveCount(1)
    await expect(
      pageEnd.getByRole('link', { name: /all upcoming shows/i })
    ).toHaveCount(0)

    await homeSettled(page)
    await customize.click()
    await expect(page.getByRole('list', { name: 'Home sections' })).toBeVisible()

    await hide('Shows near you this week')
    await hide('Your upcoming shows')
    await expect(
      pageEnd.getByRole('link', { name: /all upcoming shows/i })
    ).toBeVisible()
    await expect(
      pageEnd.getByRole('navigation', { name: 'Discover' })
    ).toBeVisible()
    await expect(
      page.getByRole('link', { name: /all upcoming shows/i })
    ).toHaveCount(1)

    await hide('From your library')
    await hide('Venues near you')
    await hide('Latest radio shows')
    await hide('Scene graph')
    await expect(page.getByText('You have hidden every section.')).toBeVisible()
    await expect(customize).toHaveCount(1)
    await expect(popover).toBeVisible()

    // The shortest page, at phone size: the popover must fit the viewport.
    await page.setViewportSize({ width: 390, height: 844 })
    await page.keyboard.press('Escape')
    await expect(popover).toHaveCount(0)
    await customize.click()
    await expect(popover).toBeVisible()
    const box = await popover.boundingBox()
    expect(box).not.toBeNull()
    expect(box!.y).toBeGreaterThanOrEqual(0)
    expect(box!.y + box!.height).toBeLessThanOrEqual(844)
    // No Discover row below `sm`, wherever it would sit.
    await expect(
      page.getByRole('main').getByRole('navigation', { name: 'Discover' })
    ).toBeHidden()
  })

  // With the link near the top of a short phone screen the popover opens
  // downward and does not fit its natural height on either side, so the
  // collision boundary decides where it ends: above the fixed tab bar, which
  // Radix cannot see.
  test('keeps the Customize popover above the phone tab bar when it opens downward', async ({
    authenticatedPage: page,
  }) => {
    await page.setViewportSize({ width: 390, height: 640 })
    await page.goto('/')

    const customize = page.getByRole('button', { name: /customize home/i })
    const placeLinkUnderTopBar = () =>
      customize.evaluate(node => {
        node.scrollIntoView({ block: 'start' })
        // Clear the sticky top bar so the link sits just under it.
        window.scrollBy(0, -80)
      })
    await homeSettled(page)
    // The scene graph section above the link mounts as it nears the viewport,
    // which this scroll brings about, and pushes the link down. Clicked while
    // it moves, Playwright re-scrolls the link elsewhere on its retry, so let
    // the section land and place the link again before the click.
    await placeLinkUnderTopBar()
    await expect(
      page.getByRole('region', { name: /scene graph/i })
    ).toBeVisible()
    await placeLinkUnderTopBar()
    await customize.click()

    const popover = page.getByRole('dialog', { name: 'Customize home' })
    await expect(popover).toBeVisible()
    const popoverBox = await popover.boundingBox()
    const linkBox = await customize.boundingBox()
    const tabBarBox = await page.locator('[data-bottom-tab-bar]').boundingBox()
    expect(popoverBox && linkBox && tabBarBox).toBeTruthy()
    // Below the link, and ending above the bar.
    expect(popoverBox!.y).toBeGreaterThan(linkBox!.y)
    expect(popoverBox!.y + popoverBox!.height).toBeLessThanOrEqual(tabBarBox!.y)
  })
})
