import { test, expect } from '../fixtures'
import type { Page } from '@playwright/test'

// `isMobile` is required: only a phone widens its layout viewport to fit wide
// content, which is what pushes fixed elements such as the bottom tab bar off
// the screen.
test.use({
  isMobile: true,
  hasTouch: true,
  viewport: { width: 390, height: 844 },
})

const PHONE_WIDTHS = [320, 360, 390] as const

async function expectToolbarFitsPhones(page: Page, path: string) {
  await page.goto(path)
  const toggle = page.getByRole('radiogroup', { name: 'Display density' })
  await expect(toggle).toBeVisible({ timeout: 15_000 })

  for (const width of PHONE_WIDTHS) {
    await page.setViewportSize({ width, height: 844 })
    // Polled: the layout viewport settles after the resize.
    await expect
      .poll(
        () =>
          page.evaluate(() =>
            Math.max(document.documentElement.scrollWidth, window.innerWidth)
          ),
        { message: `${path} is wider than a ${width}px screen`, timeout: 5_000 }
      )
      .toBe(width)
    const box = (await toggle.boundingBox())!
    expect(
      box.x + box.width,
      `the density switch runs past a ${width}px screen on ${path}`
    ).toBeLessThanOrEqual(width)
  }
}

for (const path of ['/releases', '/shows', '/artists', '/labels', '/festivals']) {
  test(`the toolbar on ${path} fits a phone`, async ({ page }) => {
    await expectToolbarFitsPhones(page, path)
  })
}

test('the toolbar on a collection page fits a phone', async ({
  authenticatedPage: page,
}) => {
  // Only a collection with items has the switches. The worker's teardown
  // resets its collections.
  const show = await page.request.get('/api/shows/e2e-collection-saved-show')
  const created = await page.request.post('/api/collections', {
    data: { title: `Phone toolbar ${Date.now()}`, is_public: false, collaborative: false },
  })
  expect(created.status()).toBeLessThan(400)
  const { slug } = (await created.json()) as { slug: string }
  const added = await page.request.post(`/api/collections/${slug}/items/bulk`, {
    data: {
      items: [
        {
          entity_type: 'show',
          entity_id: ((await show.json()) as { id: number }).id,
        },
      ],
    },
  })
  expect(added.status()).toBeLessThan(400)

  await expectToolbarFitsPhones(page, `/collections/${slug}`)
})
