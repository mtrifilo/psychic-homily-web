import { type APIResponse, type Page } from '@playwright/test'
import { test, expect } from '../fixtures'
import { bottomTabBar, primaryNav } from '../helpers/nav-layout'
import { CLIENT_NAVIGATION_TIMEOUT_MS, warmRoutes } from '../helpers/navigation'

/**
 * The two bars show the tabs and links a signed-in person saved.
 *
 * What only a browser can check: that the server's own HTML carries the
 * chosen bars when the server could read the viewer's profile, as it can
 * here (nothing is remembered in the browser, so there is no second source
 * to fall back on), that a long tab name wraps inside the fixed bottom bar
 * instead of widening it, that a saved top bar gives up search width before
 * it gives up a link and then drops whole links off the end, that the
 * default top bar never drops one, and that the Browse menu lists Shows,
 * Radio, Graph or Atlas while the bar is not showing it.
 *
 * The stored lists belong to the worker's seeded user and the fixture reset
 * leaves preferences alone, so every test clears them when it ends.
 */
const NAV_SHORTCUTS_API = '/api/auth/preferences/nav-shortcuts'

/** The search field's floor: what it narrows to before a link is dropped. */
const SEARCH_MIN_WIDTH = 160

/**
 * Room for sub-pixel layout: a measured width or edge can land a fraction
 * either side of where it is laid out.
 */
const SUBPIXEL = 0.5

async function expectOk(response: APIResponse, what: string) {
  expect(response.status(), `${what}: ${await response.text()}`).toBe(200)
}

async function saveNavShortcuts(
  page: Page,
  lists: { bottom_bar?: string[]; top_bar?: string[] }
) {
  await expectOk(
    await page.request.put(NAV_SHORTCUTS_API, { data: { version: 1, ...lists } }),
    'saving nav shortcuts'
  )
}

/**
 * The hrefs of the anchors inside one nav of the server's HTML, in document
 * order. Read from the response body, not the DOM: this is what the server
 * sent, before any script ran.
 */
async function serverNavHrefs(page: Page, path: string, navLabel: string) {
  const response = await page.request.get(path)
  await expectOk(response, `GET ${path}`)
  const html = await response.text()
  const start = html.indexOf(`aria-label="${navLabel}"`)
  expect(start, `no "${navLabel}" nav in the server HTML`).toBeGreaterThan(-1)
  const nav = html.slice(start, html.indexOf('</nav>', start))
  return [...nav.matchAll(/<a\b[^>]*\shref="([^"]+)"/g)].map(match => match[1])
}

/**
 * The bottom bar's box and each of its five cells, as laid out. A cell's
 * label is its own last child: the Account cell's icon wrapper ends in a
 * span too (the unread badge), so the label is not looked up by descent.
 */
async function measureBottomBar(page: Page) {
  return bottomTabBar(page).evaluate(nav => {
    // One box for each run of the label's text on a line.
    const textRects = (el: Element) => {
      const range = document.createRange()
      range.selectNodeContents(el)
      return [...range.getClientRects()]
    }
    const lineCount = (el: Element) =>
      new Set(textRects(el).map(rect => Math.round(rect.top))).size
    // How many of the label's words are set on more than one line. A word
    // the label clips still has its whole box here, on its one line. A label
    // that is not one run of text cannot be measured this way, and that is an
    // error, not zero split words.
    const splitWords = (el: Element) => {
      const text = el.firstChild
      if (!text || text.nodeType !== Node.TEXT_NODE || el.childNodes.length !== 1) {
        throw new Error(`a tab label is not one text node: ${el.outerHTML.slice(0, 160)}`)
      }
      let split = 0
      for (const word of (text.textContent ?? '').matchAll(/\S+/g)) {
        const start = word.index ?? 0
        const range = document.createRange()
        range.setStart(text, start)
        range.setEnd(text, start + word[0].length)
        const tops = new Set([...range.getClientRects()].map(rect => Math.round(rect.top)))
        if (tops.size > 1) split++
      }
      return split
    }
    const barRect = nav.getBoundingClientRect()
    const cells = [...nav.querySelectorAll(':scope > div > *')]
    return {
      barLeft: barRect.left,
      barRight: barRect.right,
      barBottom: barRect.bottom,
      barHeight: barRect.height,
      viewportWidth: document.documentElement.clientWidth,
      viewportHeight: window.innerHeight,
      pageOverflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
      cells: cells.map(cell => {
        const rect = cell.getBoundingClientRect()
        const label = cell.querySelector(':scope > span:last-child')!
        const labelRect = label.getBoundingClientRect()
        const labelStyle = getComputedStyle(label)
        return {
          name: label.textContent,
          width: rect.width,
          lines: lineCount(label),
          splitWords: splitWords(label),
          letterSpacing: labelStyle.letterSpacing,
          textOverflow: labelStyle.textOverflow,
          overflowX: labelStyle.overflowX,
          labelInsideCell:
            labelRect.left >= rect.left - 0.5 &&
            labelRect.right <= rect.right + 0.5 &&
            labelRect.bottom <= rect.bottom + 0.5,
          // The label is never wider than its tab, so a word running past
          // the tab leaves the label's box inside it and labelInsideCell
          // still passes. The text's own boxes show such a word: how far
          // the furthest of them reaches past the label, left or right.
          textSidewaysOverflow: Math.max(
            0,
            ...textRects(label).map(rect =>
              Math.max(labelRect.left - rect.left, rect.right - labelRect.right)
            )
          ),
          // What the label crops sideways, words or not. Besides a word
          // running past the tab, this counts the ellipsis of a name cut at
          // two lines: Chromium adds it without centring the line again, so
          // the label can crop a pixel or two off it at the tab's edge.
          labelScrollOverflow: label.scrollWidth - label.clientWidth,
          contentOverflow: cell.scrollHeight - cell.clientHeight,
        }
      }),
    }
  })
}

test.describe('bars from saved nav shortcuts', () => {
  // Every test opens /shows. The Browse list's Festivals row and the Browse
  // menu's Radio row reach their pages by client navigation, whose URL wait
  // would otherwise take the route's first compile.
  test.beforeAll(async ({ browser }, testInfo) => {
    await warmRoutes(browser, testInfo, ['/shows', '/festivals', '/radio'])
  })

  test.afterEach(async ({ authenticatedPage: page }) => {
    await expectOk(await page.request.delete(NAV_SHORTCUTS_API), 'clearing nav shortcuts')
  })

  test('the bottom bar shows the saved tabs, and a long name wraps inside it', async ({
    authenticatedPage: page,
  }) => {
    // Browse is off this bar, and "Show Submissions" is wider than a tab.
    await saveNavShortcuts(page, { bottom_bar: ['atlas', 'show_submissions', 'radio'] })
    await page.setViewportSize({ width: 390, height: 844 })

    expect(await serverNavHrefs(page, '/shows', 'Mobile navigation')).toEqual([
      '/',
      '/atlas',
      '/contribute/submissions',
      '/radio',
    ])

    await page.goto('/shows')
    const bar = bottomTabBar(page)
    await expect(bar).toBeVisible({ timeout: 15_000 })
    await expect(bar.getByRole('link')).toHaveText(['Home', 'Atlas', 'Show Submissions', 'Radio'])
    await expect(bar.getByRole('button', { name: 'Browse' })).toHaveCount(0)

    const measured = await measureBottomBar(page)

    // The bar is where it always is: pinned to the bottom edge, 56px of tabs
    // under a 1px border, on a page no wider than the phone.
    expect(measured.barBottom).toBe(measured.viewportHeight)
    expect(measured.barHeight).toBe(57)
    expect(measured.pageOverflow).toBeLessThanOrEqual(0)

    // Five equal tabs; no name leaves its own tab, and no name is cut at
    // this width, so nothing of one is cropped sideways either.
    expect(measured.cells.map(cell => cell.name)).toEqual([
      'Home', 'Atlas', 'Show Submissions', 'Radio', 'Account',
    ])
    for (const cell of measured.cells) {
      expect(cell.width, cell.name ?? '').toBe(78)
      expect(cell.labelInsideCell, `${cell.name} runs out of its tab`).toBe(true)
      expect(cell.textSidewaysOverflow, `a word of ${cell.name} runs past its tab`).toBeLessThanOrEqual(SUBPIXEL)
      expect(cell.labelScrollOverflow, `${cell.name} is cropped sideways`).toBeLessThanOrEqual(0)
      expect(cell.contentOverflow, `${cell.name} overflows its tab`).toBeLessThanOrEqual(0)
    }
    // Every word of these names fits a 78px tab in macOS Chromium and in
    // Linux Chromium ("Submissions", the widest, by about 2px in Linux), so
    // each name breaks only between its words.
    const lines = Object.fromEntries(measured.cells.map(cell => [cell.name, cell.lines]))
    expect(lines).toEqual({ Home: 1, Atlas: 1, 'Show Submissions': 2, Radio: 1, Account: 1 })
    // The tighter setting of long names starts below this width.
    for (const cell of measured.cells) {
      expect(cell.letterSpacing, `${cell.name} is set tighter at 390px`).toBe('normal')
    }
  })

  // A narrower phone has narrower tabs, down to where one word of a name is
  // wider than its tab. Under 390px a name with a word of ten letters or
  // more is set tighter, no word is split across lines, and a word still
  // too wide is clipped by its label, which ends it in an ellipsis. Held
  // here: the bar's box (it spans the phone, keeps its height and its five
  // equal tabs), no name leaves its own tab or is set on more than two lines,
  // no word is split, and which names are set tighter. Not held at these
  // widths: which words are cut (text is set a few percent wider in Linux
  // Chromium than in macOS Chromium, so a word that fits a tab in one is cut
  // in the other), the ellipsis glyph itself (what is held is the rule that
  // draws it), and the page above the bar (/shows has content of its own
  // wider than a 320px phone).
  //
  // The two bars hold the five names that have a word of ten letters or more
  // and "Submit a Show", the one name of three words.
  const NARROW_BARS = [
    {
      ids: ['leaderboard', 'show_submissions', 'submit_show'],
      names: ['Leaderboard', 'Show Submissions', 'Submit a Show'],
      tighter: ['Leaderboard', 'Show Submissions'],
      // "Show" and "Submissions" each keep a line of their own.
      twoLines: 'Show Submissions',
    },
    {
      ids: ['collections', 'my_submissions', 'contribute'],
      names: ['Collections', 'My Submissions', 'Contribute hub'],
      tighter: ['Collections', 'My Submissions', 'Contribute hub'],
      twoLines: 'My Submissions',
    },
  ]
  for (const width of [360, 320]) {
    for (const narrowBar of NARROW_BARS) {
      test(`the bottom bar keeps its shape and whole words at ${width}px with ${narrowBar.names.join(', ')}`, async ({
        authenticatedPage: page,
      }) => {
        await saveNavShortcuts(page, { bottom_bar: narrowBar.ids })
        await page.setViewportSize({ width, height: 740 })
        await page.goto('/shows')
        await expect(bottomTabBar(page)).toBeVisible({ timeout: 15_000 })
        await page.evaluate(() => document.fonts.ready.then(() => undefined))

        const measured = await measureBottomBar(page)
        expect(measured.viewportWidth).toBe(width)
        expect(measured.barLeft).toBe(0)
        expect(measured.barRight).toBe(width)
        expect(measured.barBottom).toBe(measured.viewportHeight)
        expect(measured.barHeight).toBe(57)
        expect(measured.cells.map(cell => cell.name)).toEqual(['Home', ...narrowBar.names, 'Account'])
        for (const cell of measured.cells) {
          expect(cell.width, cell.name ?? '').toBe(width / 5)
          expect(cell.labelInsideCell, `${cell.name} runs out of its tab`).toBe(true)
          expect(cell.splitWords, `a word of ${cell.name} is split across lines`).toBe(0)
          // Counted from the text's own boxes, which a clipped line still
          // has: a third line would be cropped by the label with no ellipsis.
          expect(cell.lines, `${cell.name} is set on more than two lines`).toBeLessThanOrEqual(2)
          // A word wider than the label is clipped by it and ends in an
          // ellipsis; it does not paint over the next tab.
          expect(cell.overflowX, `${cell.name} does not clip a wide word`).toBe('hidden')
          expect(cell.textOverflow, `${cell.name} has no ellipsis rule`).toBe('ellipsis')
          expect(cell.contentOverflow, `${cell.name} overflows its tab`).toBeLessThanOrEqual(0)
        }
        // -0.04em of the 12px label. Only the names with a long word.
        const spacing = Object.fromEntries(measured.cells.map(cell => [cell.name, cell.letterSpacing]))
        expect(spacing).toEqual(
          Object.fromEntries(
            ['Home', ...narrowBar.names, 'Account'].map(name => [
              name,
              narrowBar.tighter.includes(name) ? '-0.48px' : 'normal',
            ])
          )
        )
        expect(measured.cells.find(cell => cell.name === narrowBar.twoLines)?.lines).toBe(2)
      })
    }
  }

  test('with Browse off the bar, the Account sheet opens the Browse list', async ({
    authenticatedPage: page,
  }) => {
    await saveNavShortcuts(page, { bottom_bar: ['shows', 'atlas', 'radio'] })
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto('/shows')

    const bar = bottomTabBar(page)
    await expect(bar).toBeVisible({ timeout: 15_000 })
    await bar.getByRole('button', { name: /^Account/ }).click()

    const account = page.getByRole('dialog', { name: 'Account' })
    await expect(account.getByRole('link', { name: 'Notifications' })).toBeVisible()
    await account.getByRole('button', { name: 'Browse' }).click()

    // The same sheet, now the Browse list: renamed, the account rows gone,
    // with focus still inside it. (Dialogs are matched by name throughout:
    // the cookie banner is a dialog too.)
    const browse = page.getByRole('dialog', { name: 'Browse' })
    await expect(browse.getByRole('link', { name: 'Festivals' })).toBeVisible()
    await expect(account).toHaveCount(0)
    await expect(browse.getByRole('link', { name: 'Notifications' })).toHaveCount(0)
    expect(
      await page.evaluate(() => document.activeElement?.closest('[role="dialog"]') !== null)
    ).toBe(true)
    // Library and Graph have no tab on this bar and no menu of their own.
    await expect(browse.getByRole('link', { name: 'Library' })).toBeVisible()
    await expect(browse.getByRole('link', { name: 'Graph' })).toBeVisible()

    await browse.getByRole('link', { name: 'Festivals' }).click()
    await expect(page).toHaveURL(/\/festivals$/, { timeout: CLIENT_NAVIGATION_TIMEOUT_MS })
    await expect(browse).toHaveCount(0)
    await expect(account).toHaveCount(0)
  })

  test('the top bar shows the saved links before the two menus', async ({
    authenticatedPage: page,
  }) => {
    await saveNavShortcuts(page, { top_bar: ['atlas', 'shows', 'show_submissions'] })
    await page.setViewportSize({ width: 1440, height: 900 })

    expect(await serverNavHrefs(page, '/shows', 'Primary')).toEqual([
      '/atlas',
      '/shows',
      '/contribute/submissions',
    ])

    await page.goto('/shows')
    const nav = primaryNav(page)
    await expect(nav).toBeVisible({ timeout: 15_000 })
    await expect(nav.getByRole('link')).toHaveText(['Atlas', 'Shows', 'Show Submissions'])
    await expect(nav.getByRole('link', { name: 'Shows' })).toHaveAttribute('aria-current', 'page')
    await expect(nav.getByRole('button', { name: 'Browse the catalog' })).toBeVisible()
    await expect(nav.getByRole('button', { name: 'Contribute' })).toBeVisible()
  })

  /** The pages only a bar links to, in the order the Discover column lists them. */
  const DISCOVER_PAGES = ['Shows', 'Radio', 'Graph', 'Atlas']

  /** Opens the Browse menu and reads its columns: each heading and its rows. */
  async function openBrowseMenu(page: Page) {
    await primaryNav(page).getByRole('button', { name: 'Browse the catalog' }).click()
    const menu = page.getByRole('menu')
    await expect(menu.getByRole('menuitem', { name: 'Artists' })).toBeVisible()
    return menu.evaluate(el =>
      [...el.querySelectorAll('[role="group"]')].map(column => ({
        heading: column.firstElementChild?.textContent ?? '',
        rows: [...column.querySelectorAll('[role="menuitem"]')].map(row => row.textContent ?? ''),
      }))
    )
  }

  // Neither menu's own tables hold Shows, Radio, Graph or Atlas, so the Browse
  // menu gains a Discover column for whichever of them the bar is not showing
  // (Product Designs XakQQ0nYGqnt77PrHKO9IE, boards 2447:1170 and 2448:1184).
  test('the Browse menu lists the pages a saved top bar leaves off', async ({
    authenticatedPage: page,
  }) => {
    await saveNavShortcuts(page, { top_bar: ['atlas', 'shows', 'show_submissions'] })
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto('/shows')
    await expect(primaryNav(page)).toBeVisible({ timeout: 15_000 })

    const columns = await openBrowseMenu(page)
    expect(columns.map(column => column.heading)).toEqual([
      'Discover', 'Catalog', 'Curation', 'Scenes',
    ])
    expect(columns[0].rows).toEqual(['Radio', 'Graph'])

    // A Discover row is a link like any other row, and on its page the menu
    // that lists it is the one lit.
    await page.getByRole('menuitem', { name: 'Radio' }).click()
    await expect(page).toHaveURL(/\/radio$/, { timeout: CLIENT_NAVIGATION_TIMEOUT_MS })
    await expect(
      primaryNav(page).getByRole('button', { name: 'Browse the catalog' })
    ).toHaveCSS('font-weight', '600')
  })

  test('the Browse menu has no Discover column for the default links', async ({
    authenticatedPage: page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto('/shows')
    await expect(primaryNav(page)).toBeVisible({ timeout: 15_000 })

    const columns = await openBrowseMenu(page)
    expect(columns.map(column => column.heading)).toEqual(['Catalog', 'Curation', 'Scenes'])
    await expect(primaryNav(page).getByRole('button', { name: 'Browse the catalog' })).toHaveCSS(
      'font-weight',
      '500'
    )
  })

  /** The top bar's links, its search field and its last control, as laid out. */
  async function measureTopBar(page: Page) {
    return page.evaluate(() => {
      const header = document.querySelector('header')!
      const nav = header.querySelector('nav[aria-label="Primary"]')!
      const hittable = (el: Element) => {
        const rect = el.getBoundingClientRect()
        const hit = document.elementFromPoint(
          rect.left + rect.width / 2,
          rect.top + rect.height / 2
        )
        return hit !== null && el.contains(hit)
      }
      const firstLink = nav.querySelector('a')
      const firstLineTop = firstLink?.getBoundingClientRect().top ?? 0
      const menus = [...nav.querySelectorAll('button')]
      const userMenu = header.querySelector('button[aria-label="User menu"]')!
      return {
        links: [...nav.querySelectorAll('a')].map(link => {
          const rect = link.getBoundingClientRect()
          return {
            label: link.textContent,
            inert: link.inert,
            onTheBar: Math.abs(rect.top - firstLineTop) < 1,
            hittable: hittable(link),
            right: rect.right,
          }
        }),
        firstMenuLeft: menus[0].getBoundingClientRect().left,
        menusHittable: menus.every(hittable),
        searchWidth: header.querySelector('[role="search"]')!.getBoundingClientRect().width,
        userMenuRight: userMenu.getBoundingClientRect().right,
        userMenuHittable: hittable(userMenu),
        headerOverflow: header.scrollWidth - header.clientWidth,
      }
    })
  }

  /**
   * The top bar of a list too long for the window, read once its dropped
   * links are marked.
   */
  async function measureSettledTopBar(page: Page) {
    // Where the line breaks depends on the web font, and the dropped links
    // go inert once the browser has measured the row.
    await page.evaluate(() => document.fonts.ready.then(() => undefined))
    await expect(
      primaryNav(page).locator('a[inert]').first(),
      'no link dropped off the bar; the list is too short for this window'
    ).toBeAttached()

    // A re-wrap reaches the layout one render before it reaches the links,
    // so the row is read again until the two agree.
    let bar!: Awaited<ReturnType<typeof measureTopBar>>
    await expect(async () => {
      bar = await measureTopBar(page)
      for (const link of bar.links) {
        expect(link.inert, `${link.label} is mid re-wrap`).toBe(!link.onTheBar)
      }
    }).toPass({ timeout: 5_000 })
    return bar
  }

  // 1280 is where the links first appear and the row is tightest. The default
  // six must all fit there, with search above its floor: the rule that lets a
  // long list drop a link must not cost the default bar one.
  test('the default links all fit at 1280', async ({ authenticatedPage: page }) => {
    await page.setViewportSize({ width: 1280, height: 800 })
    await page.goto('/shows')
    await expect(primaryNav(page)).toBeVisible({ timeout: 15_000 })

    const bar = await measureTopBar(page)
    expect(bar.links.map(link => link.label)).toEqual([
      'Home', 'Shows', 'Radio', 'Artists', 'Graph', 'Atlas',
    ])
    for (const link of bar.links) {
      expect(link.onTheBar && link.hittable && !link.inert, `${link.label} is not on the bar`).toBe(
        true
      )
    }
    expect(bar.searchWidth).toBeGreaterThan(SEARCH_MIN_WIDTH)
    expect(bar.headerOverflow).toBeLessThanOrEqual(0)
  })

  // Text made larger without the window (a browser's text-only zoom) asks
  // more of the row than its width was planned for. The default links are
  // never the part that gives: the search field goes below the floor a saved
  // list would stop it at, and all six links stay. Chromium has no text-only
  // zoom, so the nav's own type is enlarged in its place.
  test('the default links all stay when their text is enlarged', async ({
    authenticatedPage: page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 })
    await page.goto('/shows')
    await expect(primaryNav(page)).toBeVisible({ timeout: 15_000 })
    await page.addStyleTag({
      content:
        'nav[aria-label="Primary"], nav[aria-label="Primary"] :is(div, a, button) { font-size: 19px !important; }',
    })
    await page.evaluate(() => document.fonts.ready.then(() => undefined))

    const bar = await measureTopBar(page)
    expect(bar.links.map(link => link.label)).toEqual([
      'Home', 'Shows', 'Radio', 'Artists', 'Graph', 'Atlas',
    ])
    for (const link of bar.links) {
      expect(link.onTheBar && link.hittable && !link.inert, `${link.label} is not on the bar`).toBe(
        true
      )
    }
    expect(bar.searchWidth, 'the text was not enlarged enough to test the rule').toBeLessThan(
      SEARCH_MIN_WIDTH
    )
    expect(bar.menusHittable).toBe(true)
    expect(bar.userMenuHittable).toBe(true)
    expect(bar.headerOverflow).toBeLessThanOrEqual(0)
  })

  // A link is semibold on its own page and medium everywhere else, and its
  // box is the semibold width either way. Opening a page therefore cannot
  // move the links after it, or push the last one off a full bar.
  test('a top bar link is as wide on its own page as off it', async ({
    authenticatedPage: page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 })
    const showsLinkOn = async (path: string) => {
      await page.goto(path)
      const link = primaryNav(page).getByRole('link', { name: 'Shows' })
      await expect(link).toBeVisible({ timeout: 15_000 })
      await page.evaluate(() => document.fonts.ready.then(() => undefined))
      return link.evaluate(el => ({
        width: el.getBoundingClientRect().width,
        weight: getComputedStyle(el).fontWeight,
      }))
    }

    const onItsPage = await showsLinkOn('/shows')
    const offItsPage = await showsLinkOn('/radio')
    expect([onItsPage.weight, offItsPage.weight]).toEqual(['600', '500'])
    expect(onItsPage.width).toBeCloseTo(offItsPage.width, 1)
  })

  for (const width of [1280, 1440]) {
    test(`six long links at ${width}: search narrows to its floor, then links drop off the end`, async ({
      authenticatedPage: page,
    }) => {
      await saveNavShortcuts(page, {
        top_bar: [
          'show_submissions', 'my_submissions', 'submit_show',
          'leaderboard', 'collections', 'festivals',
        ],
      })
      await page.setViewportSize({ width, height: 800 })
      await page.goto('/shows')
      await expect(primaryNav(page)).toBeVisible({ timeout: 15_000 })
      const bar = await measureSettledTopBar(page)

      // Whole links, off the end: the bar shows a leading run, and each link
      // is either fully there or fully gone (not shown, not clickable, not in
      // the tab order).
      const shown = bar.links.filter(link => link.onTheBar)
      const dropped = bar.links.filter(link => !link.onTheBar)
      expect(shown.length, 'no link fits').toBeGreaterThan(0)
      expect(dropped.length, 'nothing was dropped; pick longer names').toBeGreaterThan(0)
      expect(bar.links.slice(0, shown.length)).toEqual(shown)
      for (const link of shown) {
        expect(link.hittable && !link.inert, `${link.label} is shown but unusable`).toBe(true)
      }
      for (const link of dropped) {
        expect(!link.hittable && link.inert, `${link.label} is dropped but still reachable`).toBe(
          true
        )
      }

      // The search field gave way first, and stopped at its floor.
      expect(bar.searchWidth).toBeGreaterThanOrEqual(SEARCH_MIN_WIDTH - SUBPIXEL)
      expect(bar.searchWidth).toBeLessThanOrEqual(SEARCH_MIN_WIDTH + SUBPIXEL)

      // Nothing runs into anything else or off the window.
      expect(bar.firstMenuLeft).toBeGreaterThanOrEqual(shown[shown.length - 1].right)
      expect(bar.menusHittable).toBe(true)
      expect(bar.userMenuHittable).toBe(true)
      expect(bar.userMenuRight).toBeLessThanOrEqual(width)
      expect(bar.headerOverflow).toBeLessThanOrEqual(0)

      // The clip is not a scroll container, so nothing (a focus, a find in
      // page) can bring the dropped line into view in place of the first.
      expect(
        await primaryNav(page).evaluate(nav => {
          const list = nav.firstElementChild!
          list.scrollTop = 100
          return list.scrollTop
        })
      ).toBe(0)

      // Festivals is a Browse menu page, so dropped from the bar it is still
      // one click away there.
      await primaryNav(page).getByRole('button', { name: 'Browse the catalog' }).click()
      await expect(page.getByRole('menuitem', { name: 'Festivals' })).toBeVisible()
    })
  }

  // A link on the saved list that the window has no room for is not on the
  // bar either, so the Browse menu lists it for as long as it is dropped.
  test('the Browse menu lists a page whose link dropped off the end of the bar', async ({
    authenticatedPage: page,
  }) => {
    await saveNavShortcuts(page, {
      top_bar: [
        'shows', 'show_submissions', 'my_submissions',
        'submit_show', 'graph', 'radio',
      ],
    })
    await page.setViewportSize({ width: 1280, height: 800 })
    await page.goto('/shows')
    await expect(primaryNav(page)).toBeVisible({ timeout: 15_000 })

    const bar = await measureSettledTopBar(page)
    const shown = bar.links.filter(link => link.onTheBar).map(link => link.label)
    const dropped = bar.links.filter(link => !link.onTheBar).map(link => link.label)
    // The list is built so that the window decides something: Shows leads it
    // and stays, Graph and Radio end it and drop.
    expect(shown, 'Shows was dropped; shorten the list').toContain('Shows')
    expect(dropped, 'Graph and Radio both fit; pick longer names').toEqual(
      expect.arrayContaining(['Graph', 'Radio'])
    )

    const columns = await openBrowseMenu(page)
    expect(columns[0]).toEqual({
      heading: 'Discover',
      // Radio and Graph are dropped, Atlas was never on the list.
      rows: DISCOVER_PAGES.filter(name => !shown.includes(name)),
    })
    expect(columns[0].rows).toEqual(['Radio', 'Graph', 'Atlas'])

    // On the page of a dropped link the bar has no link to light: Browse,
    // which lists the page while its link is dropped, is the one lit.
    await page.keyboard.press('Escape')
    await page.goto('/radio')
    const nav = primaryNav(page)
    const browse = nav.getByRole('button', { name: 'Browse the catalog' })
    await expect(browse).toHaveCSS('font-weight', '600', { timeout: 15_000 })
    await expect(nav.locator('a[aria-current="page"]')).toHaveCount(0)

    // With room for every link the two come back to the bar and leave the
    // column, which keeps the page the list never had. The Radio link is lit
    // again and Browse is not.
    await page.setViewportSize({ width: 1920, height: 800 })
    await expect(nav.locator('a[inert]')).toHaveCount(0)
    await expect(nav.getByRole('link', { name: 'Radio' })).toHaveAttribute('aria-current', 'page')
    await expect(browse).toHaveCSS('font-weight', '500')
    expect((await openBrowseMenu(page))[0]).toEqual({ heading: 'Discover', rows: ['Atlas'] })
  })
})
