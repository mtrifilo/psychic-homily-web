import { test } from '../fixtures/error-detection'
import { expect, type Locator, type Page } from '@playwright/test'
import { SEEDED_DETAIL_PATHS, warmRoutes } from '../helpers/navigation'

/**
 * The search palette draws a rule above every group that has a visible group
 * before it. Which group is first on screen depends on cmdk hiding the groups
 * a search empties, so the rule is placed by a CSS sibling selector, and only
 * a browser can say where it lands.
 */

/** The colour a design token resolves to, in the browser's own notation. */
function tokenColour(page: Page, token: string): Promise<string> {
  return page.evaluate(name => {
    const probe = document.createElement('span')
    probe.style.color = `var(${name})`
    document.body.appendChild(probe)
    const colour = getComputedStyle(probe).color
    probe.remove()
    return colour
  }, token)
}

/** The group, the element that carries the rule, under exactly this heading. */
function groupHeaded(palette: Locator, heading: string): Locator {
  return palette.locator('[cmdk-group]').filter({
    has: palette
      .page()
      .locator(`[cmdk-group-heading]:text-is(${JSON.stringify(heading)})`),
  })
}

function ruleWidth(group: Locator): Promise<string> {
  return group.evaluate(el => getComputedStyle(el).borderTopWidth)
}

test.describe('Search palette groups', () => {
  test.beforeAll(async ({ browser }, testInfo) => {
    await warmRoutes(browser, testInfo, [SEEDED_DETAIL_PATHS.artist])
  })

  test('a rule sits above every visible group but the first', async ({ page }) => {
    // On an artist page the palette opens with two groups: Explore, then Pages.
    await page.goto(SEEDED_DETAIL_PATHS.artist)
    // Matched by name: the cookie banner is a dialog too, and it would pass
    // for the palette while the palette is still closed.
    const palette = page.getByRole('dialog', { name: 'Command palette' })
    // The trigger's click handler exists only once the page has hydrated, so a
    // click before that is dropped. An open palette covers the trigger, hence
    // no second click once it shows.
    const trigger = page.getByRole('button', { name: 'Search shows, artists, labels' })
    await expect(async () => {
      if (!(await palette.isVisible())) await trigger.click({ timeout: 1_000 })
      await expect(palette).toBeVisible({ timeout: 1_000 })
    }).toPass({ timeout: 15_000 })

    const explore = groupHeaded(palette, 'Explore')
    const pages = groupHeaded(palette, 'Pages')
    await expect(explore).toBeVisible()
    await expect(pages).toBeVisible()

    expect(await ruleWidth(explore)).toBe('0px')
    expect(await ruleWidth(pages)).toBe('1px')
    expect(await pages.evaluate(el => getComputedStyle(el).borderTopColor)).toBe(
      await tokenColour(page, '--separator')
    )
    expect(
      await pages
        .locator('[cmdk-group-heading]')
        .evaluate(el => getComputedStyle(el).color)
    ).toBe(await tokenColour(page, '--foreground'))

    // A search that matches a page and nothing on the Explore row: cmdk hides
    // the Explore group, and Pages, now first on screen, has no rule.
    await palette.getByPlaceholder('Search entities or go to page...').fill('leaderboard')
    await expect(explore).toBeHidden()
    await expect(pages).toBeVisible()
    await expect.poll(() => ruleWidth(pages)).toBe('0px')
  })
})
