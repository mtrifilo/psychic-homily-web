import { test } from '../fixtures/error-detection'
import { expect, type Locator, type Page } from '@playwright/test'
import { SEEDED_DETAIL_PATHS, warmRoutes } from '../helpers/navigation'

/**
 * The search palette draws a rule above every group that has a visible group
 * before it. Which group is first on screen depends on cmdk hiding the groups
 * a search empties, so the rule is placed by a CSS variant that reads cmdk's
 * `hidden` attribute, and only a browser can say where it lands.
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

/** What a group's top edge is drawn with: the rule and the space around it. */
function topEdge(group: Locator) {
  return group.evaluate(el => {
    const style = getComputedStyle(el)
    return {
      rule: style.borderTopWidth,
      spaceAbove: style.marginTop,
      spaceBelow: style.paddingTop,
    }
  })
}

const NO_RULE = { rule: '0px', spaceAbove: '0px', spaceBelow: '4px' }
// 8px on each side of the rule: 4px of margin under the previous group's 4px
// of bottom padding, then 8px of padding before the heading.
const RULE = { rule: '1px', spaceAbove: '4px', spaceBelow: '8px' }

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

    expect(await topEdge(explore)).toEqual(NO_RULE)
    expect(await topEdge(pages)).toEqual(RULE)
    expect(await explore.evaluate(el => getComputedStyle(el).paddingBottom)).toBe('4px')
    expect(await pages.evaluate(el => getComputedStyle(el).borderTopColor)).toBe(
      await tokenColour(page, '--separator')
    )
    expect(
      await pages
        .locator('[cmdk-group-heading]')
        .evaluate(el => getComputedStyle(el).color)
    ).toBe(await tokenColour(page, '--foreground'))

    // "ca" matches the seeded artist and some pages (Charts among them), and
    // nothing on the Explore row: the hidden Explore group sits between two
    // visible groups, and the rule above Pages looks past it.
    const search = palette.getByPlaceholder('Search entities or go to page...')
    const artists = groupHeaded(palette, 'Artists')
    await search.fill('ca')
    await expect(artists).toBeVisible()
    await expect(explore).toBeHidden()
    await expect(pages).toBeVisible()
    await expect.poll(() => topEdge(artists)).toEqual(NO_RULE)
    await expect.poll(() => topEdge(pages)).toEqual(RULE)

    // "leaderboard" matches pages only (Leaderboard, and Charts by keyword):
    // Pages is the only group on screen, so it is the first, and has no rule.
    await search.fill('leaderboard')
    await expect(artists).toBeHidden()
    await expect(explore).toBeHidden()
    await expect(pages).toBeVisible()
    await expect.poll(() => topEdge(pages)).toEqual(NO_RULE)
  })
})
