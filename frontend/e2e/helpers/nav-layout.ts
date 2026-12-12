import type { Page } from '@playwright/test'

/** The top bar's primary nav: the desktop nav in the top layout. */
export const primaryNav = (page: Page) =>
  page.locator('nav[aria-label="Primary"]')

/**
 * The global side nav rail: the one <aside> that holds the collapse control.
 * Not for /admin, which has a rail of its own in place of this one.
 */
export const sideNavRail = (page: Page) =>
  page.locator('aside:has(button[aria-label$=" sidebar"])')

/** The bottom tab bar: the nav below 1280px in both layouts. */
export const bottomTabBar = (page: Page) =>
  page.locator('nav[aria-label="Mobile navigation"]')

export type NavLayout = 'top' | 'side'

/** Makes this browser one that chose `layout` on an earlier visit. */
export async function rememberNavLayout(
  page: Page,
  baseURL: string | undefined,
  layout: NavLayout
) {
  await page
    .context()
    .addCookies([{ name: 'nav_mode', value: layout, url: baseURL! }])
}

/** The layout this browser remembers; undefined when it never chose. */
export async function rememberedNavLayout(page: Page) {
  const cookies = await page.context().cookies()
  return cookies.find(cookie => cookie.name === 'nav_mode')?.value
}
