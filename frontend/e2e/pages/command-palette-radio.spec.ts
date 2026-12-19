import { test } from '../fixtures/error-detection'
import { expect } from '@playwright/test'
import {
  groupHeaded,
  openCommandPalette,
  PALETTE_SEARCH_PLACEHOLDER,
} from '../helpers/command-palette'
import { warmRoutes } from '../helpers/navigation'

/**
 * Radio in the search palette, against the seeded stations and shows
 * (backend/internal/seeddata/radio.go). The rows come from the radio search
 * endpoint and then pass through cmdk's own matching in the browser, so only
 * the two together say which rows a search leaves on screen.
 */

// A WFMU channel and a WFMU show share the word "drummer". The show's host,
// Doug Schulkind, is in no other station name, show name or host, which are
// the three fields the radio search matches.
const CHANNEL_ROW = /^Give the Drummer Radio\s*Channel · WFMU$/
const SHOW_ROW = /^Give The Drummer Some\s+w\/ Doug Schulkind\s*WFMU$/
const SHOW_NAME = 'Give The Drummer Some'
const SHOW_PATH = '/radio/wfmu/give-the-drummer-some-wfmu'

test.describe('Search palette: radio', () => {
  test.beforeAll(async ({ browser }, testInfo) => {
    await warmRoutes(browser, testInfo, ['/radio', SHOW_PATH])
  })

  test('finds stations and shows, and opens a show found by its host', async ({ page }) => {
    await page.goto('/radio')
    const palette = await openCommandPalette(page)
    const search = palette.getByPlaceholder(PALETTE_SEARCH_PLACEHOLDER)

    // The station row comes first, then the show with its host and station.
    await search.fill('drummer')
    await expect(groupHeaded(palette, 'Radio').getByRole('option')).toHaveText([
      CHANNEL_ROW,
      SHOW_ROW,
    ])

    // The host's name is not in the show's name, so the row survives the
    // browser's matching only because the host is part of what it matches.
    await search.fill('schulkind')
    const hostMatch = groupHeaded(palette, 'Radio').getByRole('option')
    await expect(hostMatch).toHaveText([SHOW_ROW])
    await hostMatch.click()
    await expect(page).toHaveURL(SHOW_PATH)
    await expect(
      page.getByRole('main').getByRole('heading', { name: SHOW_NAME, level: 1 })
    ).toBeVisible()

    // The show is now a recent, and the recent opens the same page.
    await page.goto('/radio')
    const reopened = await openCommandPalette(page)
    await groupHeaded(reopened, 'Recent')
      .getByRole('option', { name: SHOW_NAME, exact: true })
      .click()
    await expect(page).toHaveURL(SHOW_PATH)
  })
})
