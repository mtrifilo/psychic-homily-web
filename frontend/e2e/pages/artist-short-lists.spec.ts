import { test } from '../fixtures/error-detection'
import { expect } from '@playwright/test'
import type { Locator, Page } from '@playwright/test'
import { SEEDED_DETAIL_PATHS, warmRoutes } from '../helpers/navigation'

/**
 * The artist page's two short lists, at the widths where their caps differ.
 * Which rows a phone leaves out is decided by CSS alone, so only a real
 * browser can tell. The seed has no artist with a long list; both reads are
 * answered here.
 */
const SIMILAR = 24
const RADIO_SHOWS = 143

const range = (from: number, to: number) =>
  Array.from({ length: Math.max(to - from + 1, 0) }, (_, i) => from + i)

async function serveLongLists(page: Page) {
  await page.route(/\/artists\/\d+\/graph(\?|$)/, async route => {
    const center = { id: 1, name: 'Calexico', slug: 'calexico', upcoming_show_count: 0 }
    await route.fulfill({
      json: {
        center,
        nodes: range(1, SIMILAR).map(n => ({
          id: 9000 + n,
          name: `Neighbour ${n}`,
          slug: `neighbour-${n}`,
          upcoming_show_count: 0,
        })),
        links: range(1, SIMILAR).map(n => ({
          source_id: center.id,
          target_id: 9000 + n,
          type: 'similar',
          score: 1 - n / 100,
          votes_up: 0,
          votes_down: 0,
        })),
      },
    })
  })
  await page.route(/\/artists\/[^/]+\/radio-plays/, async route => {
    const search = new URL(route.request().url()).searchParams
    const offset = Number(search.get('offset') ?? 0)
    const last = Math.min(offset + Number(search.get('limit') ?? RADIO_SHOWS), RADIO_SHOWS)
    const stations = range(offset + 1, last).map(n => ({
      station_id: 1,
      station_name: 'Harbor Radio',
      station_slug: 'harbor-radio',
      show_id: n,
      show_name: `Program ${n}`,
      show_slug: `program-${n}`,
      play_count: 1,
      last_played: '2026-05-01',
      latest_play_id: 0,
      latest_play_position: 0,
      episodes: [],
    }))
    await route.fulfill({ json: { stations, count: stations.length, total: RADIO_SHOWS } })
  })
}

/** On a phone a control under a list is a 44px tall tap target. */
async function expectTapTarget(control: Locator, width: number) {
  if (width >= 640) return
  expect((await control.boundingBox())?.height).toBeGreaterThanOrEqual(44)
}

test.describe('Artist page short lists', () => {
  test.beforeAll(async ({ browser }, testInfo) => {
    await warmRoutes(browser, testInfo, [SEEDED_DETAIL_PATHS.artist])
  })

  for (const { width, height, rows } of [
    { width: 390, height: 844, rows: 5 },
    { width: 1440, height: 900, rows: 10 },
  ]) {
    test(`caps, opens and closes at ${width}px`, async ({ page }) => {
      await page.setViewportSize({ width, height })
      await serveLongLists(page)
      await page.goto(SEEDED_DETAIL_PATHS.artist)

      const similar = page.locator('#similar-artists')
      const neighbours = similar.getByRole('link', { name: /^Neighbour/ })
      const showAll = similar.getByRole('button', { name: `Show all ${SIMILAR} artists` })
      await expect(showAll).toBeVisible({ timeout: 15_000 })
      // By role, so a row that is only out of sight would still be counted.
      await expect(neighbours).toHaveCount(rows)

      // Mid-screen, so on a phone the section under the list is on screen too
      // and the browser could hold that one in place instead of the list.
      await showAll.evaluate(el => el.scrollIntoView({ block: 'center' }))
      await expectTapTarget(showAll, width)
      await showAll.click()
      await expect(neighbours).toHaveCount(SIMILAR)
      await expect(neighbours.nth(rows)).toBeFocused()
      await expect(neighbours.nth(rows)).toBeInViewport()

      const showFewer = similar.getByRole('button', { name: 'Show fewer' })
      await showFewer.scrollIntoViewIfNeeded()
      await expectTapTarget(showFewer, width)
      await showFewer.click()
      await expect(neighbours).toHaveCount(rows)
      await expect(showAll).toBeFocused()
      await expect(showAll).toBeInViewport()

      const programs = page.getByRole('link', { name: /^Program \d+/ })
      await expect(page.getByRole('heading', { name: `As heard on ${RADIO_SHOWS}` })).toBeVisible()
      await expect(programs).toHaveCount(10)
      const allPrograms = page.getByRole('button', { name: `Show all ${RADIO_SHOWS} radio shows` })
      await expectTapTarget(allPrograms, width)
      await allPrograms.click()
      await expect(programs).toHaveCount(100)
      await expect(programs.nth(10)).toBeFocused()
      await expect(page.getByText(`Showing 100 of ${RADIO_SHOWS} radio shows`)).toBeVisible()
      const nextPrograms = page.getByRole('button', { name: 'Show next 43' })
      await expectTapTarget(nextPrograms, width)
      await nextPrograms.click()
      await expect(programs).toHaveCount(RADIO_SHOWS)
      await expect(page.getByRole('button', { name: /Show next/ })).toHaveCount(0)

      expect(
        await page.evaluate(() => document.documentElement.scrollWidth),
        'the page is wider than the screen'
      ).toBeLessThanOrEqual(width)
    })
  }
})
