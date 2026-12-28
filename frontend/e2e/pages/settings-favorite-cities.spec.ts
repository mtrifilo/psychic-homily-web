import type { Page } from '@playwright/test'
import { test, expect } from '../fixtures'
import { lookupWorkerUserId } from '../fixtures/test-fixtures-reset'
import { workerAuthFile } from '../fixtures/auth'
import { runE2ESql } from '../e2e-db'

// The Settings card's favorite cities against the real API: a pick and a
// removal both have to survive a reload.

const PHONE_VIEWPORT = { width: 390, height: 844 }

async function clearFavoriteCities(userId: number) {
  runE2ESql(
    `UPDATE user_preferences SET favorite_cities = '[]' WHERE user_id = ${userId}`
  )
}

const pickedCities = (page: Page) =>
  page.getByRole('group', { name: 'Your favorite cities' })

async function openCard(page: Page) {
  await page.goto('/profile?tab=settings')
  await expect(page.getByRole('searchbox', { name: 'Search cities' })).toBeVisible({
    timeout: 15_000,
  })
}

test.describe('Settings: favorite cities', () => {
  test.describe.configure({ mode: 'serial' })
  test.use({ viewport: PHONE_VIEWPORT })

  let workerUserId: number

  test.beforeEach(async ({}, testInfo) => {
    workerUserId = await lookupWorkerUserId(workerAuthFile(testInfo.workerIndex))
    await clearFavoriteCities(workerUserId)
  })

  test.afterEach(async () => {
    await clearFavoriteCities(workerUserId)
  })

  test('picks a city from its letter and removes it from its chip', async ({
    authenticatedPage: page,
  }) => {
    await openCard(page)

    // Closed, the card fits one phone screen and the page is no wider than it.
    const card = page
      .locator('[data-slot="card"]')
      .filter({ has: pickedCities(page) })
    expect((await card.boundingBox())!.height).toBeLessThan(PHONE_VIEWPORT.height)
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth)
    ).toBeLessThanOrEqual(PHONE_VIEWPORT.width)

    await page.getByRole('button', { name: 'P', exact: true }).click()
    await page
      .getByRole('region', { name: 'Cities starting with P' })
      .getByRole('button', { name: /^Phoenix, AZ/ })
      .click()
    await expect(pickedCities(page).getByText('Saved')).toBeVisible()

    await openCard(page)
    const remove = pickedCities(page).getByRole('button', {
      name: 'Remove Phoenix, AZ',
    })
    await expect(remove).toBeVisible()
    await remove.click()
    await expect(pickedCities(page).getByText('Saved')).toBeVisible()

    await openCard(page)
    await expect(
      pickedCities(page).getByText(/^No favorite cities yet/)
    ).toBeVisible()
  })

  test('finds a city by search', async ({ authenticatedPage: page }) => {
    await openCard(page)

    await page.getByRole('searchbox', { name: 'Search cities' }).fill('PHOÉN')
    await page
      .getByRole('region', { name: 'Cities matching "PHOÉN"' })
      .getByRole('button', { name: /^Phoenix, AZ/ })
      .click()
    await expect(
      pickedCities(page).getByRole('button', { name: 'Remove Phoenix, AZ' })
    ).toBeVisible()
    await expect(pickedCities(page).getByText('Saved')).toBeVisible()
  })
})
