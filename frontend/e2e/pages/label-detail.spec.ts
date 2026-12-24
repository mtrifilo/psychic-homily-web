import { test } from '../fixtures/error-detection'
import { expect } from '@playwright/test'

/**
 * The assembled label page on the seeded "Run For Cover Records": one roster
 * artist (Jimmy Eat World), who is billed on future seeded shows, and one
 * release (Futures).
 *
 * The roster read is answered with a player pick added, and the album-id lookup
 * with a fixed id, so the run exercises the player without a request to
 * Bandcamp.
 */
test('label detail: shows first, one player lookup, roster and catalog', async ({ page }) => {
  const lookups: string[] = []
  await page.route('**/api/bandcamp/album-id**', async route => {
    lookups.push(new URL(route.request().url()).searchParams.get('url') ?? '')
    await route.fulfill({ json: { kind: 'album', id: '1' } })
  })
  await page.route('https://bandcamp.com/**', route => route.fulfill({ body: '' }))
  await page.route('**/labels/run-for-cover-records/artists**', async route => {
    const response = await route.fetch()
    const body = await response.json()
    await route.fulfill({
      response,
      json: {
        ...body,
        player_artist: {
          id: body.artists[0].id,
          slug: 'jimmy-eat-world',
          name: 'Jimmy Eat World',
          bandcamp_embed_url: 'https://example.bandcamp.com/album/futures',
        },
      },
    })
  })

  await page.goto('/labels/run-for-cover-records')
  const main = page.getByRole('main')

  await expect(main.getByRole('heading', { name: 'Run For Cover Records', level: 1 })).toBeVisible()
  await expect(main.getByText('Alert me to shows').first()).toBeVisible()

  const upcoming = main.getByRole('table', { name: 'Upcoming shows' })
  await expect(upcoming.getByRole('link', { name: 'Jimmy Eat World' }).first()).toBeVisible()
  const roster = main.getByRole('table', { name: 'Roster' })
  await expect(roster.getByRole('link', { name: 'Jimmy Eat World' })).toHaveAttribute(
    'href',
    '/artists/jimmy-eat-world'
  )
  await expect(main.getByRole('link', { name: 'Futures' })).toBeVisible()

  await expect(main.getByTitle('Jimmy Eat World on Bandcamp')).toHaveAttribute('src', /album=1\//)
  expect(lookups).toEqual(['https://example.bandcamp.com/album/futures'])
})
