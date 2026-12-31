import { test, expect } from '../fixtures'
import { workerAuthFile, workerStorageState } from '../fixtures/auth'
import { lookupWorkerUserId } from '../fixtures/test-fixtures-reset'
import { runE2ESql } from '../e2e-db'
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

  // Nothing stubbed: the link is the backend's own, whose site address is not
  // the page's (../site-address.ts), and the database shows the row read.
  test('a real alert opens its show without a page load', async ({
    authenticatedPage: page,
  }, testInfo) => {
    const userId = await lookupWorkerUserId(workerAuthFile(testInfo.workerIndex))
    const slug = SEEDED_DETAIL_PATHS.show.split('/').pop()
    const alertId = Number(
      runE2ESql(
        `INSERT INTO notification_log
           (user_id, entity_type, entity_id, subject_entity_id, channel, sent_at)
         SELECT ${userId}, 'artist_show_alert', s.id, a.id, 'in_app', NOW()
         FROM shows s, artists a
         WHERE s.slug = '${slug}' AND a.slug = 'calexico'
         RETURNING id`
      ).split('\n')[0]
    )
    expect(alertId, 'the seeded show and artist exist').toBeGreaterThan(0)
    try {
      await page.goto('/notifications')
      const row = page.getByRole('main').getByRole('link', { name: /Calexico/ })
      await expect(row).toBeVisible({ timeout: 10_000 })

      const pageLoads: string[] = []
      page.on('request', request => {
        if (request.isNavigationRequest() && request.frame() === page.mainFrame()) {
          pageLoads.push(request.url())
        }
      })
      await row.click()
      await expect(page).toHaveURL(new RegExp(`${SEEDED_DETAIL_PATHS.show}$`), {
        timeout: CLIENT_NAVIGATION_TIMEOUT_MS,
      })
      expect(pageLoads).toEqual([])
      await expect
        .poll(() =>
          runE2ESql(
            `SELECT read_at IS NOT NULL FROM notification_log WHERE id = ${alertId}`
          )
        )
        .toBe('t')
    } finally {
      runE2ESql(`DELETE FROM notification_log WHERE id = ${alertId}`)
    }
  })
})
