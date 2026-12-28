import { test, expect } from '../fixtures/signed-in-only'
import type { Locator, Page } from '@playwright/test'
import { lookupWorkerUserId } from '../fixtures/test-fixtures-reset'
import { workerAuthFile } from '../fixtures/auth'

// `isMobile` is required: only a phone widens its layout viewport to fit wide
// content, which is what pushes fixed elements off the screen. A desktop
// context at the same width lays the sheet out correctly over a wide page.
test.use({
  isMobile: true,
  hasTouch: true,
  viewport: { width: 390, height: 844 },
})

const PHONE_WIDTHS = [320, 360, 390] as const

/** The laid-out width of the page. Equals the screen width when it fits. */
function pageWidth(page: Page) {
  return page.evaluate(() =>
    Math.max(document.documentElement.scrollWidth, window.innerWidth)
  )
}

/**
 * The add-items tab row holds its tabs. Padding around the row can absorb a
 * spill, so the row is measured itself, not only the form around it.
 */
async function expectPickerTabsFit(container: Locator) {
  const tabs = container.getByTestId('add-items-picker').getByRole('tablist')
  await expect(tabs).toBeVisible({ timeout: 15_000 })
  expect(
    await tabs.evaluate(el => el.scrollWidth - el.clientWidth),
    'the add-items tabs spill out of their row'
  ).toBeLessThanOrEqual(0)
}

test('the page and the whole Create form fit a phone', async ({
  authenticatedPage: page,
}) => {
  // Three page loads, the first of them a cold compile on the dev server.
  test.setTimeout(60_000)

  for (const width of PHONE_WIDTHS) {
    await test.step(`${width}px`, async () => {
      await page.setViewportSize({ width, height: 844 })
      await page.goto('/collections')
      // Yours shows only to a signed-in viewer, and it makes the row its widest.
      await expect(page.getByRole('tab', { name: 'Yours' })).toBeAttached({
        timeout: 15_000,
      })
      expect(await pageWidth(page), 'the page is wider than the phone').toBe(width)

      const sheet = page.getByRole('dialog', { name: 'Create Collection' })
      // Retried: the button is in the server HTML, and a tap before React
      // attaches its handler is lost.
      await expect(async () => {
        if (!(await sheet.isVisible())) {
          await page
            .getByRole('button', { name: 'Create Collection' })
            .first()
            .tap({ timeout: 1_000 })
        }
        await expect(sheet).toBeVisible({ timeout: 1_000 })
      }).toPass({ timeout: 15_000 })
      const create = sheet.getByRole('button', { name: 'Create', exact: true })
      await expect(create).toBeVisible({ timeout: 15_000 })

      // Polled: the sheet slides in from the right edge.
      await expect
        .poll(async () => {
          const box = await sheet.boundingBox()
          return box && [Math.round(box.x), Math.round(box.width)]
        })
        .toEqual([0, width])
      expect(await pageWidth(page), 'the open form widens the page').toBe(width)
      expect(
        await sheet.evaluate(el => el.scrollWidth - el.clientWidth),
        'the form scrolls sideways'
      ).toBeLessThanOrEqual(0)

      await expectPickerTabsFit(sheet)

      await sheet.getByLabel('Title', { exact: true }).fill('Phone width check')
      // A trial tap runs every hit test of a real one and creates nothing.
      await create.tap({ trial: true })
    })
  }
})

test('a link to the last collections tab shows that tab', async ({
  authenticatedPage: page,
}) => {
  await page.goto('/collections?tab=yours')
  const yours = page.getByRole('tab', { name: 'Yours' })
  await expect(yours).toHaveAttribute('data-state', 'active', {
    timeout: 15_000,
  })
  // Not a ratio of 1: fractional tab widths leave a sliver past the edge.
  await expect(yours).toBeInViewport({ ratio: 0.9 })
})

// The panel on a collection page is narrower than the Create sheet.
test('the add-items tabs fit the panel on a collection page', async ({
  authenticatedPage: page,
}, testInfo) => {
  const userId = await lookupWorkerUserId(workerAuthFile(testInfo.workerIndex))
  await page.setViewportSize({ width: 320, height: 844 })
  await page.goto(`/collections/e2e-worker-collection-${userId}`)
  // Open from the start on an empty collection, closed on one with items.
  const toggle = page.getByTestId('add-items-toggle')
  await expect(toggle).toBeVisible({ timeout: 15_000 })
  if ((await toggle.getAttribute('aria-expanded')) === 'false') {
    await toggle.tap()
  }
  await expectPickerTabsFit(page.getByRole('main'))
})
