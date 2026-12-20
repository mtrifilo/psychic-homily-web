import { expect, type Locator, type Page } from '@playwright/test'

export const PALETTE_SEARCH_PLACEHOLDER = 'Search entities or go to page...'

/**
 * Opens the search palette from the top bar and returns its dialog.
 *
 * The dialog is matched by name: the cookie banner is a dialog too, and it
 * would pass for the palette while the palette is still closed. The trigger's
 * click handler exists only once the page has hydrated, so a click before that
 * is dropped, and the click is retried until the palette shows. An open
 * palette covers the trigger, hence no second click once it does.
 */
export async function openCommandPalette(page: Page): Promise<Locator> {
  const palette = page.getByRole('dialog', { name: 'Command palette' })
  const trigger = page.getByRole('button', { name: 'Search shows, artists, labels' })
  await expect(async () => {
    if (!(await palette.isVisible())) await trigger.click({ timeout: 1_000 })
    await expect(palette).toBeVisible({ timeout: 1_000 })
  }).toPass({ timeout: 15_000 })
  return palette
}

/** The palette group under exactly this heading. */
export function groupHeaded(palette: Locator, heading: string): Locator {
  return palette.locator('[cmdk-group]').filter({
    has: palette
      .page()
      .locator(`[cmdk-group-heading]:text-is(${JSON.stringify(heading)})`),
  })
}
