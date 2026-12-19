import { type Page } from '@playwright/test'
import { test, expect } from '../fixtures'
import {
  bottomTabBar,
  primaryNav,
  rememberNavLayout,
  rememberedNavLayout,
  sideNavRail,
  type NavLayout,
} from '../helpers/nav-layout'

/**
 * The desktop nav layout switch, in a browser.
 *
 * Every page's HTML holds both layouts: the top bar's Primary nav and the
 * side rail. CSS displays one of them from `data-nav-mode` on <html>, which
 * an inline <head> script sets from the `nav_mode` cookie before first paint,
 * and only from 1280px (`xl`) up. Below that the bottom tab bar is the nav in
 * both layouts. jsdom loads no stylesheet and runs no inline script, so the
 * unit tests pin each piece and only a browser shows that the pieces agree.
 */

const DESKTOP = { width: 1440, height: 900 }

/**
 * Lets the document, its stylesheets and its INLINE scripts through and drops
 * every script file. Nothing hydrates and no effect runs, so what the page
 * shows is what first paint shows.
 */
async function blockScriptFiles(page: Page) {
  await page.route('**/*', route =>
    route.request().resourceType() === 'script' ? route.abort() : route.continue()
  )
}

/** Every id that more than one element in the document carries. */
function duplicateIds(page: Page) {
  return page.evaluate(() => {
    const seen = new Set<string>()
    const repeated = new Set<string>()
    for (const el of document.querySelectorAll('[id]')) {
      if (seen.has(el.id)) repeated.add(el.id)
      seen.add(el.id)
    }
    return [...repeated]
  })
}

/**
 * Collects what React reports when the server's HTML and the first client
 * render disagree. The suite runs on the dev server, which prints the full
 * message. Call before the navigation under test.
 */
function watchForHydrationComplaints(page: Page): string[] {
  const complaints: string[] = []
  const record = (text: string) => {
    if (/hydrat|did(?: not|n't) match/i.test(text)) complaints.push(text)
  }
  page.on('console', message => record(message.text()))
  page.on('pageerror', error => record(error.message))
  return complaints
}

type Shown = 'primary nav' | 'rail' | 'tab bar'

const FIRST_PAINT: readonly { cookie: NavLayout | null; desktop: Shown }[] = [
  { cookie: null, desktop: 'primary nav' },
  { cookie: 'top', desktop: 'primary nav' },
  { cookie: 'side', desktop: 'rail' },
]

// The two sides of the `xl` boundary, and one width well clear of it each way.
const WIDTHS = [1440, 1280, 1279, 1024]

const chose = (cookie: NavLayout | null) => (cookie ? `the ${cookie} cookie` : 'no cookie')

test.describe('Nav layout on first paint', () => {
  for (const { cookie, desktop } of FIRST_PAINT) {
    // Pull-request checks run only the smoke set. One load for each desktop
    // nav is in it, because whether a desktop nav displays at all rests on the
    // stylesheet's variants and the inline script, which no unit test runs.
    const details = cookie === 'top' ? {} : { tag: '@smoke' }

    test(`${chose(cookie)} shows the ${desktop} alone from 1280px and the tab bar alone below`, details, async ({
      page,
      baseURL,
    }) => {
      await page.setViewportSize({ width: WIDTHS[0], height: 900 })
      if (cookie) await rememberNavLayout(page, baseURL, cookie)
      await blockScriptFiles(page)
      await page.goto('/shows')

      // Both desktop layouts are in the document whatever was chosen.
      await expect(primaryNav(page)).toHaveCount(1)
      await expect(sideNavRail(page)).toHaveCount(1)

      const html = page.locator('html')
      if (cookie === 'side') {
        await expect(html).toHaveAttribute('data-nav-mode', 'side')
      } else {
        await expect(html).not.toHaveAttribute('data-nav-mode')
      }

      // No script file ran, so only the stylesheet answers a resize: each
      // width shows what a first paint at that width shows.
      for (const width of WIDTHS) {
        const shown: Shown = width >= 1280 ? desktop : 'tab bar'

        await test.step(`${width}px shows the ${shown} alone`, async () => {
          await page.setViewportSize({ width, height: 900 })

          for (const [name, nav] of [
            ['primary nav', primaryNav(page)],
            ['rail', sideNavRail(page)],
            ['tab bar', bottomTabBar(page)],
          ] as const) {
            if (name === shown) await expect(nav, name).toBeVisible()
            else await expect(nav, name).toBeHidden()
          }

          // The layout not in use is out of the accessibility tree as well,
          // so a screen reader meets one set of destinations, not two.
          await expect(
            page.getByRole('navigation', { name: 'Primary' })
          ).toHaveCount(shown === 'primary nav' ? 1 : 0)
          await expect(
            page.getByRole('button', { name: 'Collapse sidebar' })
          ).toHaveCount(shown === 'rail' ? 1 : 0)
        })
      }

      // Two layouts in one document must not mean one id twice: a label, an
      // aria reference or a fragment link would then point at the hidden copy.
      expect(await duplicateIds(page)).toEqual([])
    })
  }

  // For one cached copy of a page to serve both layouts, the choice may not
  // reach the server's markup. Checked signed out: a signed-in page differs by
  // the viewer, not by the layout.
  test('the server sends both layouts and no choice, whatever the cookie says', async ({
    request,
  }) => {
    const markupWith = async (headers: Record<string, string>) => {
      const response = await request.get('/shows', { headers })
      expect(response.ok()).toBe(true)
      return response.text()
    }

    for (const markup of [
      await markupWith({}),
      await markupWith({ cookie: 'nav_mode=side' }),
    ]) {
      expect(markup.match(/<html[^>]*>/)?.[0]).not.toContain('data-nav-mode')
      expect(markup).toContain('aria-label="Primary"')
      expect(markup).toContain('aria-label="Collapse sidebar"')
    }
  })
})

test.describe('Nav layout after hydration', () => {
  // The server renders one markup for both layouts, so each layout hydrates
  // against HTML that also holds the other.
  for (const { cookie, desktop } of FIRST_PAINT) {
    test(`a signed-out visitor with ${chose(cookie)} keeps the ${desktop}, with no hydration mismatch`, async ({
      page,
      baseURL,
    }) => {
      const hydrationComplaints = watchForHydrationComplaints(page)

      await page.setViewportSize(DESKTOP)
      if (cookie) await rememberNavLayout(page, baseURL, cookie)
      await page.goto('/shows')

      // A control in the nav on screen answers only once React has hydrated it.
      if (desktop === 'rail') {
        await page.getByRole('button', { name: 'Collapse sidebar' }).click()
        await expect(page.getByRole('button', { name: 'Expand sidebar' })).toBeVisible()
        await expect(sideNavRail(page)).toBeVisible()
        await expect(primaryNav(page)).toBeHidden()
      } else {
        await primaryNav(page).getByRole('button', { name: 'Browse the catalog' }).click()
        await expect(page.getByRole('menuitem', { name: 'Venues' })).toBeVisible()
        await page.keyboard.press('Escape')
        await expect(primaryNav(page)).toBeVisible()
        await expect(sideNavRail(page)).toBeHidden()
      }

      // Hydration leaves what the browser remembers as it found it.
      expect(await rememberedNavLayout(page)).toBe(cookie ?? undefined)
      expect(await duplicateIds(page)).toEqual([])
      expect(hydrationComplaints).toEqual([])
    })
  }

  // The banner is fixed to the viewport's bottom edge and stacks above the
  // rail, so a rail that ran to the bottom would have its last control under
  // the banner, unreachable until the visitor answers it.
  test('the rail ends above the cookie banner, so its collapse control can be clicked', async ({
    page,
    baseURL,
  }) => {
    await page.setViewportSize(DESKTOP)
    await rememberNavLayout(page, baseURL, 'side')
    await page.goto('/shows')

    const banner = page.getByRole('dialog', { name: 'Cookie consent' })
    await expect(banner).toBeVisible({ timeout: 15_000 })
    const collapse = page.getByRole('button', { name: 'Collapse sidebar' })
    await expect(collapse).toBeVisible()

    // Polled: the rail's height follows a custom property the banner sets
    // after it has measured itself.
    await expect
      .poll(async () => {
        const [bannerBox, collapseBox, railBox] = await Promise.all([
          banner.boundingBox(),
          collapse.boundingBox(),
          sideNavRail(page).boundingBox(),
        ])
        if (!bannerBox || !collapseBox || !railBox) return 'not laid out'
        return {
          collapseClearOfBanner: collapseBox.y + collapseBox.height <= bannerBox.y,
          railEndsAtBanner: Math.abs(railBox.y + railBox.height - bannerBox.y) <= 1,
        }
      })
      .toEqual({ collapseClearOfBanner: true, railEndsAtBanner: true })

    // The click lands on the control, not on the banner over it.
    await collapse.click()
    await expect(page.getByRole('button', { name: 'Expand sidebar' })).toBeVisible()
    await expect(banner).toBeVisible()
  })
})

/** Saves the signed-in account's layout the way the app does. */
async function saveAccountNavMode(page: Page, mode: NavLayout) {
  const response = await page.request.patch('/api/auth/profile', {
    data: { nav_mode: mode },
  })
  expect(response.ok(), `saving nav_mode=${mode} to the account`).toBe(true)
}

// The account's nav_mode is outside the fixture reset, so each test puts the
// worker's user back on the top bar itself, pass or fail.
test.describe('Nav layout signed in', () => {
  test('the Settings switch moves the layout in place and the choice survives a reload', async ({
    authenticatedPage: page,
  }) => {
    const hydrationComplaints = watchForHydrationComplaints(page)
    await page.setViewportSize(DESKTOP)
    const toggle = page.getByRole('switch', { name: 'Use side navigation' })
    const sameDocument = () =>
      page.evaluate(() => (window as { __sameDocument?: true }).__sameDocument)

    try {
      await page.goto('/settings/appearance')
      await expect(toggle).not.toBeChecked({ timeout: 15_000 })
      await expect(primaryNav(page)).toBeVisible()

      // A reload or a hard navigation would drop this.
      await page.evaluate(() => {
        ;(window as { __sameDocument?: true }).__sameDocument = true
      })

      await toggle.click()
      await expect(sideNavRail(page)).toBeVisible()
      await expect(primaryNav(page)).toBeHidden()
      expect(await sameDocument()).toBe(true)
      expect(await rememberedNavLayout(page)).toBe('side')

      await page.reload()
      await expect(toggle).toBeChecked({ timeout: 15_000 })
      await expect(sideNavRail(page)).toBeVisible()
      await expect(primaryNav(page)).toBeHidden()

      await toggle.click()
      await expect(primaryNav(page)).toBeVisible()
      await expect(sideNavRail(page)).toBeHidden()
      expect(await rememberedNavLayout(page)).toBe('top')
      expect(hydrationComplaints).toEqual([])
    } finally {
      await saveAccountNavMode(page, 'top')
    }
  })

  test('a signed-in browser follows the account, whichever way its cookie disagrees', async ({
    authenticatedPage: page,
  }) => {
    const hydrationComplaints = watchForHydrationComplaints(page)
    await page.setViewportSize(DESKTOP)

    try {
      // The account says side and this browser has no cookie: the page paints
      // the top bar, then follows the account.
      await saveAccountNavMode(page, 'side')
      await page.context().clearCookies({ name: 'nav_mode' })
      await page.goto('/shows')
      await expect(sideNavRail(page)).toBeVisible({ timeout: 15_000 })
      await expect(primaryNav(page)).toBeHidden()
      await expect.poll(() => rememberedNavLayout(page)).toBe('side')

      // The browser now remembers it, so the next load paints the side layout
      // first, with no script file run and so no account to follow.
      await blockScriptFiles(page)
      await page.reload()
      await expect(page.locator('html')).toHaveAttribute('data-nav-mode', 'side')
      await expect(sideNavRail(page)).toBeVisible()
      await expect(primaryNav(page)).toBeHidden()
      await page.unroute('**/*')

      // The account says top and the cookie still says side.
      await saveAccountNavMode(page, 'top')
      await page.reload()
      await expect(primaryNav(page)).toBeVisible({ timeout: 15_000 })
      await expect(sideNavRail(page)).toBeHidden()
      await expect.poll(() => rememberedNavLayout(page)).toBe('top')
      expect(hydrationComplaints).toEqual([])
    } finally {
      await saveAccountNavMode(page, 'top')
    }
  })
})
