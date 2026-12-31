import { test, expect } from '../fixtures'
import { workerStorageState } from '../fixtures/auth'
import {
  CLIENT_NAVIGATION_TIMEOUT_MS,
  SEEDED_DETAIL_PATHS,
  warmRoutes,
} from '../helpers/navigation'

// The backend's own address for the site. In production it is not the origin
// that serves the page (www against the bare domain), so it differs here too.
const BACKEND_SITE_ORIGIN = 'http://www.site.test'

const ALERT_ID = 987_001

const alertRow = {
  id: ALERT_ID,
  entity_type: 'artist_show_alert',
  entity_id: 1,
  channel: 'in_app',
  sent_at: '2026-12-30T12:00:00Z',
  read_at: null,
  alert_artist_name: 'Stubbed Alert Artist',
  alert_show_title: 'Stubbed Alert Show',
  alert_show_url: `${BACKEND_SITE_ORIGIN}${SEEDED_DETAIL_PATHS.show}`,
}

test.describe('Notifications inbox', () => {
  test.beforeAll(async ({ browser }, testInfo) => {
    await warmRoutes(
      browser,
      testInfo,
      ['/notifications', SEEDED_DETAIL_PATHS.show],
      { storageState: workerStorageState(testInfo.workerIndex) }
    )
  })

  test('opening an alert goes to its show and still marks it read', async ({
    authenticatedPage: page,
  }) => {
    const markReadBodies: unknown[] = []
    let answerMarkRead = () => {}
    const pageHasMoved = new Promise<void>(resolve => {
      answerMarkRead = resolve
    })

    await page.route(`${BACKEND_SITE_ORIGIN}/**`, route => route.abort())
    await page.route(/\/me\/notifications(\?|$)/, route =>
      route.fulfill({
        json: { notifications: [alertRow], unread_count: 1, has_more: false },
      })
    )
    // Answered only once the show page is open: a full page load on the way
    // there would have cancelled the request by then.
    await page.route('**/me/notifications/mark-read', async route => {
      markReadBodies.push(route.request().postDataJSON())
      await pageHasMoved
      await route.fulfill({ json: { updated_count: 1, unread_count: 0 } })
    })

    await page.goto('/notifications')
    const row = page
      .getByRole('main')
      .getByRole('link', { name: /Stubbed Alert Artist/ })
    await expect(row).toBeVisible({ timeout: 10_000 })

    const markReadFinished = page.waitForEvent('requestfinished', {
      predicate: request => request.url().endsWith('/mark-read'),
      timeout: CLIENT_NAVIGATION_TIMEOUT_MS * 2,
    })
    await row.click()
    await expect(page).toHaveURL(new RegExp(`${SEEDED_DETAIL_PATHS.show}$`), {
      timeout: CLIENT_NAVIGATION_TIMEOUT_MS,
    })
    answerMarkRead()

    await markReadFinished
    expect(markReadBodies).toEqual([{ ids: [ALERT_ID] }])
  })
})
