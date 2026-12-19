import { type Page } from '@playwright/test'
import { test, expect } from '../fixtures'
import { workerStorageState } from '../fixtures/auth'
import { bottomTabBar, primaryNav } from '../helpers/nav-layout'
import { CLIENT_NAVIGATION_TIMEOUT_MS, warmRoutes } from '../helpers/navigation'

/**
 * A signed-in person changes a bar from Settings, Appearance.
 *
 * What only a browser can check: that the way in from each Browse surface
 * lands on its card and leaves focus there once the surface has closed, that
 * the list of pages gives focus back to the tab or link it was opened for,
 * that the real bar follows the change before any reload, and that the
 * account still holds the change after one.
 *
 * The stored lists belong to the worker's seeded user and the fixture reset
 * leaves preferences alone, so every test clears them when it ends.
 */
const NAV_SHORTCUTS_API = '/api/auth/preferences/nav-shortcuts'
const APPEARANCE = '/settings/appearance'

// What a request made by the test and a response to the page's own request
// have in common.
interface Answer {
  status(): number
  text(): Promise<string>
}

async function expectOk(response: Answer, what: string) {
  expect(response.status(), `${what}: ${await response.text()}`).toBe(200)
}

/** Resolves when the browser's own save of the lists has been answered. */
function nextSave(page: Page) {
  return page.waitForResponse(
    response =>
      response.url().includes('/auth/preferences/nav-shortcuts') &&
      response.request().method() === 'PUT'
  )
}

test.describe('nav shortcuts editor', () => {
  test.beforeAll(async ({ browser }, testInfo) => {
    await warmRoutes(browser, testInfo, ['/shows', APPEARANCE], {
      storageState: workerStorageState(testInfo.workerIndex),
    })
  })

  test.afterEach(async ({ authenticatedPage: page }) => {
    await expectOk(await page.request.delete(NAV_SHORTCUTS_API), 'clearing nav shortcuts')
  })

  test('on a phone, the Browse sheet leads to the Bottom bar card and a changed tab survives a reload', async ({
    authenticatedPage: page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto('/shows')
    const bar = bottomTabBar(page)
    await expect(bar).toBeVisible({ timeout: 15_000 })

    await bar.getByRole('button', { name: 'Browse' }).click()
    await page
      .getByRole('dialog', { name: 'Browse' })
      .getByRole('link', { name: 'Customize bottom bar' })
      .click()
    await expect(page).toHaveURL(/\/settings\/appearance#bottom-bar$/, {
      timeout: CLIENT_NAVIGATION_TIMEOUT_MS,
    })
    const card = page.locator('#bottom-bar')
    await expect(card).toBeFocused()
    // The other bar's card is on the page and not shown at this width.
    await expect(page.locator('#top-bar')).toBeHidden()

    const model = card.getByRole('group', { name: 'Bottom bar' })
    const list = page.getByRole('dialog', { name: 'Choose a tab' })

    // Closed without a choice, the list gives focus back to the tab it was
    // opened for.
    await model.getByRole('button', { name: 'Change Library' }).click()
    await expect(list).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(list).toHaveCount(0)
    await expect(model.getByRole('button', { name: 'Change Library' })).toBeFocused()

    await model.getByRole('button', { name: 'Change Library' }).click()
    await expect(list.getByRole('button', { name: 'Library' })).toHaveAttribute(
      'aria-current',
      'true'
    )
    const saved = nextSave(page)
    await list.getByRole('button', { name: 'Atlas', exact: true }).click()
    await expectOk(await saved, 'saving the changed tab')
    await expect(card.getByText('Saved', { exact: true })).toBeVisible()

    // The real bar follows without a reload, and focus is on the tab that
    // changed, not behind the list or on the page body.
    await expect(list).toHaveCount(0)
    await expect(bar.getByRole('link', { name: 'Atlas' })).toBeVisible()
    await expect(bar.getByRole('link', { name: 'Library' })).toHaveCount(0)
    await expect(model.getByRole('button', { name: 'Change Atlas' })).toBeFocused()

    await page.reload()
    await expect(bar.getByRole('link', { name: 'Atlas' })).toBeVisible({ timeout: 15_000 })
    await expect(model.getByRole('button', { name: 'Change Atlas' })).toBeVisible()
  })

  test('on a desktop, the Browse menu leads to the Top bar card and a changed link survives a reload', async ({
    authenticatedPage: page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto('/shows')
    const nav = primaryNav(page)
    await expect(nav).toBeVisible({ timeout: 15_000 })
    const browse = nav.getByRole('button', { name: 'Browse the catalog' })

    await browse.click()
    await page.getByRole('menuitem', { name: 'Customize top bar' }).click()
    await expect(page).toHaveURL(/\/settings\/appearance#top-bar$/, {
      timeout: CLIENT_NAVIGATION_TIMEOUT_MS,
    })
    const card = page.locator('#top-bar')
    await expect(card).toBeFocused()
    await expect(page.locator('#bottom-bar')).toBeHidden()

    const model = card.getByRole('group', { name: 'Top bar' })
    await model.getByRole('button', { name: 'Change Radio' }).click()
    const list = page.getByRole('dialog', { name: 'Choose a link' })
    const saved = nextSave(page)
    await list.getByRole('button', { name: 'Venues', exact: true }).click()
    await expectOk(await saved, 'saving the changed link')
    await expect(card.getByText('Saved', { exact: true })).toBeVisible()

    await expect(list).toHaveCount(0)
    await expect(nav.getByRole('link', { name: 'Venues' })).toBeVisible()
    await expect(nav.getByRole('link', { name: 'Radio' })).toHaveCount(0)
    await expect(model.getByRole('button', { name: 'Change Venues' })).toBeFocused()

    // Radio left the bar, so the Browse menu is where it is now.
    await browse.click()
    await expect(page.getByRole('menuitem', { name: 'Radio' })).toBeVisible()
    await page.keyboard.press('Escape')

    await page.reload()
    await expect(nav.getByRole('link', { name: 'Venues' })).toBeVisible({ timeout: 15_000 })
    await expect(nav.getByRole('link', { name: 'Radio' })).toHaveCount(0)
    await expect(model.getByRole('button', { name: 'Change Venues' })).toBeVisible()
  })
})
