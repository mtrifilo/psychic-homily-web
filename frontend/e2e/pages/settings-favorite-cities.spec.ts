import type { Page } from '@playwright/test'
import { test, expect } from '../fixtures'
import { lookupWorkerUserId } from '../fixtures/test-fixtures-reset'
import { workerAuthFile } from '../fixtures/auth'
import { runE2ESql } from '../e2e-db'

// The Settings card's favorite cities against the real API: a pick and a
// removal both have to survive a reload.

const PHONE_VIEWPORT = { width: 390, height: 844 }

/** Room for the card on the phone screen: its top bar and tab bar are 56 each. */
const PHONE_CARD_ROOM = PHONE_VIEWPORT.height - 2 * 56

/** More picked cities than the card shows at once; only Phoenix has shows. */
const MANY_CITIES = [
  'Phoenix',
  'Bisbee',
  'Flagstaff',
  'Yuma',
  'Prescott',
  'Sedona',
  'Kingman',
  'Page',
  'Globe',
  'Ajo',
  'Lake Havasu City',
  'Sierra Vista',
  'Show Low',
  'Winslow',
]

async function setFavoriteCities(userId: number, cities: string[]) {
  const stored = JSON.stringify(cities.map(city => ({ city, state: 'AZ' })))
  runE2ESql(
    `UPDATE user_preferences SET favorite_cities = '${stored}' WHERE user_id = ${userId}`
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
    await setFavoriteCities(workerUserId, [])
  })

  test.afterEach(async () => {
    await setFavoriteCities(workerUserId, [])
  })

  test('picks a city from its letter and removes it from its chip', async ({
    authenticatedPage: page,
  }) => {
    await openCard(page)

    await page.getByRole('button', { name: 'P', exact: true }).click()
    await page
      .getByRole('region', { name: 'Cities starting with P' })
      .getByRole('button', { name: /^Phoenix, AZ/ })
      .click()
    await expect(pickedCities(page).getByText('Saved', { exact: true })).toBeVisible()

    await openCard(page)
    const remove = pickedCities(page).getByRole('button', {
      name: 'Remove Phoenix, AZ',
    })
    await expect(remove).toBeVisible()
    await remove.click()
    await expect(pickedCities(page).getByText('Saved', { exact: true })).toBeVisible()

    await openCard(page)
    await expect(
      pickedCities(page).getByText(/^No favorite cities yet/)
    ).toBeVisible()
  })

  test('fits one phone screen until a letter or a search opens', async ({
    authenticatedPage: page,
  }) => {
    for (const cities of [[], MANY_CITIES]) {
      await setFavoriteCities(workerUserId, cities)
      await openCard(page)

      const card = page
        .locator('[data-slot="card"]')
        .filter({ has: pickedCities(page) })
      await expect(
        pickedCities(page).getByRole('button', { name: /^Remove / })
      ).toHaveCount(Math.min(cities.length, 10))
      expect((await card.boundingBox())!.height).toBeLessThan(PHONE_CARD_ROOM)
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth)
      ).toBeLessThanOrEqual(PHONE_VIEWPORT.width)
    }
  })

  // Not every browser keeps the view still by itself, so the card has to.
  for (const anchoring of ['auto', 'none']) {
    test(`keeps the results in place on a pick, scroll anchoring ${anchoring}`, async ({
      authenticatedPage: page,
    }) => {
      await setFavoriteCities(workerUserId, MANY_CITIES.slice(1, 3))
      await openCard(page)
      await page.addStyleTag({
        content: `html { overflow-anchor: ${anchoring}; }`,
      })
      await page.getByRole('button', { name: 'P', exact: true }).click()
      const result = page
        .getByRole('region', { name: 'Cities starting with P' })
        .getByRole('button', { name: /^Phoenix, AZ/ })
      await result.scrollIntoViewIfNeeded()
      const before = (await result.boundingBox())!.y
      const rows = (await pickedCities(page).boundingBox())!.height

      await result.click()
      await expect(pickedCities(page).getByText('Saved', { exact: true })).toBeVisible()

      // Without a new row of chips the check would prove nothing.
      expect((await pickedCities(page).boundingBox())!.height).toBeGreaterThan(rows)
      expect(Math.abs((await result.boundingBox())!.y - before)).toBeLessThan(2)
    })
  }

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
    await expect(pickedCities(page).getByText('Saved', { exact: true })).toBeVisible()
  })
})
