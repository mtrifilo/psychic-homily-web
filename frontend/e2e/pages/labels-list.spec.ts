import { test } from '../fixtures/error-detection'
import { expect } from '@playwright/test'

/**
 * The labels list on the seeded labels. "Run For Cover Records" has one roster
 * artist, Jimmy Eat World, who is billed on future seeded shows.
 *
 * `isMobile` is required: only a phone widens its layout viewport to fit wide
 * content, which is what pushes fixed elements such as the tab bar off the
 * screen.
 */
test.use({ isMobile: true, hasTouch: true, viewport: { width: 390, height: 844 } })

test('labels list: near counts fill in without moving a row, and the whole row opens the label', async ({ page }) => {
  await page.route('**/api/geo', route =>
    route.fulfill({ json: { geo: { city: 'Phoenix', state: 'AZ' } } })
  )
  let release = () => {}
  const held = new Promise<void>(resolve => (release = resolve))
  await page.route('**/labels/near-show-counts**', async route => {
    const ids = new URL(route.request().url()).searchParams.get('label_ids')!.split(',')
    await held
    await route.fulfill({
      json: { counts: ids.map(id => ({ label_id: Number(id), show_count: 2 })) },
    })
  })

  await page.goto('/labels')
  const row = page.getByRole('row', { name: /Run For Cover Records/ })
  await expect(row).toContainText('Jimmy Eat World')
  await expect(row).toContainText(/\d+ shows?/)

  const rows = page.getByRole('table', { name: 'Labels' }).getByRole('row')
  const heights = () => rows.evaluateAll(els => els.map(el => el.getBoundingClientRect().height))
  await page.evaluate(() => document.fonts.ready)
  const before = await heights()
  release()
  await expect(row).toContainText('2 near Phoenix')
  expect(await heights()).toEqual(before)

  for (const width of [320, 360, 390]) {
    await page.setViewportSize({ width, height: 844 })
    await expect
      .poll(() =>
        page.evaluate(() => Math.max(document.documentElement.scrollWidth, window.innerWidth))
      )
      .toBe(width)
  }

  // The bottom right corner of the row, far from the name.
  const box = (await row.boundingBox())!
  await row.click({ position: { x: box.width - 8, y: box.height - 8 } })
  await expect(page).toHaveURL('/labels/run-for-cover-records')
})

test('labels list: A to Z is an address of its own', async ({ page }) => {
  await page.goto('/labels')
  await page.getByRole('link', { name: 'A to Z' }).click()
  await expect(page).toHaveURL('/labels?sort=name')
  await expect(page.getByRole('link', { name: 'A to Z' })).toHaveAttribute('aria-current', 'true')

  const names = page.getByRole('table', { name: 'Labels' }).getByRole('link')
  // Polled: the other order's rows stay on screen until the new ones arrive.
  await expect
    .poll(async () => {
      const shown = await names.allTextContents()
      return shown.length > 1 && shown.join() === [...shown].sort((a, b) => a.localeCompare(b, 'en')).join()
    })
    .toBe(true)
})

test('labels list: search offers the label, or says that none matches', async ({ page }) => {
  await page.goto('/labels')
  const box = page.getByLabel('Search labels')
  await box.fill('slumberland')
  await expect(page.getByText('No label matches "slumberland".')).toBeVisible()
  await box.fill('run for')
  await page.getByRole('button', { name: 'Run For Cover Records' }).click()
  await expect(page).toHaveURL('/labels/run-for-cover-records')
})
