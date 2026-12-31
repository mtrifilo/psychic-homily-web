import { test } from '../fixtures/error-detection'
import { expect, type Page } from '@playwright/test'
import { BACKEND_BASE_URL } from '../backend-url'

/**
 * PSY-722: end-to-end coverage for the public radio browse flow.
 *
 * Phase 2d shipped a full provider integration (KEXP / WFMU / NTS) with no
 * E2E signal. This spec walks the read-only navigation chain a visitor
 * follows from the radio hub down into a single show:
 *
 *   /radio  →  /radio/{station-slug}  →  /radio/{station-slug}/{show-slug}
 *
 * Selectors prefer `getByRole`/`getByText` over class selectors (PSY-859
 * anti-false-coverage guidance). Card titles are single outer `<Link>`s via
 * `EntityCardTitle`, so `getByRole('link', { name })` resolves cleanly under
 * Playwright strict mode.
 *
 * SCOPING NOTE: chrome outside `<main>` renders its own `Radio` links — the
 * top-bar primary nav links straight to /radio (PSY-1057) and the Footer
 * carries one too. To keep the page-content assertions unambiguous under
 * strict mode, link/heading queries are scoped to the page's `<main>`
 * (`page.getByRole('main')`), which excludes the TopBar and Footer.
 *
 * EXACTNESS NOTE (PSY-1957): Playwright's `name:` option matches by SUBSTRING
 * with a string argument. The dial's outbound `[listen]` bracket announces
 * "Listen to {channel} (opens in a new tab)", which CONTAINS the channel name,
 * so it collided with the channel's own strip link under strict mode.
 *
 * Two tools, two different collisions:
 *
 *  - `exact: true` defeats a LONGER name that contains the target's. It does
 *    nothing about a second element whose name is identical.
 *  - A region SCOPE defeats an IDENTICAL name elsewhere on the page. `exact`
 *    cannot help there.
 *
 * Apply exactness to LINK locators whose name is a substring of some other
 * control's name: entity names and short chrome copy alike (the station
 * breadcrumb "Radio" is a suffix of three seeded station names, and is the
 * sharpest case in the file because it clicks). The exception is the HEADING
 * locators below, which deliberately match a section-title prefix:
 * `SectionHeader` renders "Shows: active first, sorted by latest playlist",
 * so `heading { name: 'Shows' }` with `exact` would match nothing. Do not
 * sweep `exact: true` across this file mechanically.
 *
 * Where the target's name legitimately carries decoration, match the WHOLE
 * decorated name exactly ("← KEXP") rather than a substring plus `.first()`,
 * which can pass while asserting nothing.
 *
 * What is load-bearing TODAY: only the dial's channel row. Everything else
 * here is hardening against collisions the code already contains but the seed
 * does not reach. Worth keeping, but not the same as "required".
 *
 * `exact: true` is case-SENSITIVE where substring matching is not. Most of
 * these literals come from backend/internal/seeddata/radio.go, so a casing
 * edit to a seeded name now fails loudly. Two do NOT: the show-page back-link
 * ("← KEXP") is seed data plus a hard-coded glyph, and the station breadcrumb
 * ("Radio") is UI copy from StationDetail. Those two are pinned to component
 * text, not to the seed.
 *
 * No lint rule enforces any of this, deliberately. A rule that flagged every
 * name-matched locator lacking `exact` would fire on the heading cases above,
 * where substring matching is correct, and the two are not distinguishable
 * without knowing what the page renders. The guard is this note plus the
 * BracketLink prop docs, which is weaker than a rule and is the honest state.
 *
 * SEED SCOPE (verified against backend/internal/seeddata/radio.go, rendered
 * by cmd/gen-e2e-seed into frontend/e2e/setup-db.sh):
 *   - radio_networks: 1 (wfmu)
 *   - radio_stations: 6 (kexp, wfmu + 3 wfmu sub-channels, nts-radio)
 *   - radio_shows:   13 (6 KEXP, 4 WFMU, 3 NTS)
 *   - radio_episodes: 1 (the-morning-show, air date 2025-01-15)  [PSY-899]
 *   - radio_plays:    2 (Calexico "Crystal Frontier" matched +
 *                        Beach House "Space Song" unmatched)     [PSY-899]
 *
 * PSY-899 seeds one KEXP episode + two plays so the deep radio browse chain
 * is E2E-reachable. The show-detail test below therefore asserts the
 * populated "Recent Episodes" state (a row linking into the dated episode
 * route), not an empty state.
 *
 * Out of scope here (deliberate — see the PR scope note): the deeper chain
 * the seed now also enables — episode-detail navigation, tracklist render,
 * and the artist "As Heard On" → station cross-link — is left to a follow-up
 * so this spec stays focused on the radio → station → show browse path.
 *
 * Stable seeded slugs used below:
 *   - station "KEXP"             -> /radio/kexp        (network-less, 1-segment URL)
 *   - show    "The Morning Show" -> slug the-morning-show, host John Richards
 */

const KEXP_STATION_NAME = 'KEXP'
const KEXP_SLUG = 'kexp'
const KEXP_SHOW_NAME = 'The Morning Show'
const KEXP_SHOW_SLUG = 'the-morning-show'
// PSY-899 seeds exactly one episode for the-morning-show, keyed by air date.
// Episodes are addressed by air date, so this is also the deep-chain route.
const KEXP_EPISODE_AIR_DATE = '2025-01-15'
// A non-flagship station in the seeded WFMU network, and the channel URL it
// is served at.
const WFMU_SUB_STREAM_SLUG = 'wfmu-drummer'
const WFMU_SUB_STREAM_CHANNEL_PATH = '/radio/wfmu/channel/drummer'

// Landmark names this spec scopes to. Hoisted like the seed literals above so
// a rename is one edit here rather than a hunt through the file. Both are
// `aria-label`s on production components, so they are a real coupling, and
// both components carry a reciprocal note: DIAL_REGION is owned by
// RadioHub.tsx, SHOWS_REGION by features/radio/StationShowsDirectory.tsx.
const DIAL_REGION = 'The dial'
const SHOWS_REGION = 'Shows'

test.describe('Radio browse flow', () => {
  test('/radio loads and lists seeded stations', async ({ page }) => {
    await page.goto('/radio')
    const main = page.getByRole('main')

    // Page-level identity heading.
    await expect(
      main.getByRole('heading', { name: 'Radio', level: 1 })
    ).toBeVisible({ timeout: 10_000 })

    // PSY-1049: the /radio index is The Dial — every index-visible station
    // renders as a full-width strip whose underlined station name is a link
    // to the station page (no clicks needed to see the whole dial). KEXP /
    // WFMU / NTS are the three index-visible stations (the 3 WFMU
    // sub-channels are hidden by isStationVisibleOnIndex per PSY-673; they
    // appear as channel sub-rows under the WFMU strip instead).
    //
    // Scoped to the dial landmark because `RadioGuide` renders its own station
    // link whose accessible name is EXACTLY the station name
    // (`<Link>{row.station.name}</Link>`, app/radio/_components/RadioGuide.tsx)
    // inside the same <main>. `exact` cannot separate two identical names, so
    // the scope is the only tool that works on that one.
    //
    // That collision is latent, not live: the guide renders nothing on the E2E
    // seed because `gen-e2e-seed` writes `schedule_display` but never
    // `radio_shows.schedule`, while the guide query filters
    // `schedule IS NOT NULL`.
    //
    // Precisely what it would take, since the loose version of this claim is
    // easy to over-trust: the guide emits an ON NOW row per live slot plus one
    // UP NEXT row per station, each linking that show's OWN station. So seeding
    // a schedule slot duplicates ONE station's link, and only while the slot is
    // on-air or next-up. The CHANNEL rows need more than that: every seeded
    // WFMU show hangs off station `wfmu`, none off the sub-channels, so
    // "Give the Drummer Radio" needs a new show row before it can collide.
    const dial = main.getByRole('region', { name: DIAL_REGION, exact: true })
    await expect(
      dial.getByRole('link', { name: KEXP_STATION_NAME, exact: true })
    ).toBeVisible({ timeout: 10_000 })
    await expect(
      dial.getByRole('link', { name: 'WFMU', exact: true })
    ).toBeVisible()
    await expect(
      dial.getByRole('link', { name: 'NTS Radio', exact: true })
    ).toBeVisible()

    // WFMU's channels surface as underlined sub-row links on the flagship
    // strip (seed has 3 wfmu sub-channels; assert one stable example).
    //
    // This is the one LIVE collision on the current seed, and the reason this
    // branch exists: the same row's outbound bracket announces "Listen to Give
    // the Drummer Radio (opens in a new tab)", which a substring match also
    // selects. `exact: true` is load-bearing here, not hardening.
    await expect(
      dial.getByRole('link', { name: 'Give the Drummer Radio', exact: true })
    ).toBeVisible()
  })

  test('clicking a station opens station detail and lists its shows', async ({
    page,
  }) => {
    await page.goto('/radio')

    // Click into KEXP (network-less → 1-segment /radio/kexp URL). Scoped and
    // exact per the note in the test above. This one is a CLICK, so ambiguity
    // is a hard failure rather than a failed assertion.
    const stationLink = page
      .getByRole('main')
      .getByRole('region', { name: DIAL_REGION, exact: true })
      .getByRole('link', { name: KEXP_STATION_NAME, exact: true })
    await expect(stationLink).toBeVisible({ timeout: 10_000 })
    await stationLink.click()

    await page.waitForURL(new RegExp(`/radio/${KEXP_SLUG}(\\?|$)`), {
      timeout: 10_000,
    })

    const main = page.getByRole('main')

    // Station H1 carries the station name (network-less stations render the
    // station name as the page H1; networked stations render the network
    // name there instead — KEXP has no network so this holds).
    await expect(
      main.getByRole('heading', { name: KEXP_STATION_NAME, level: 1 })
    ).toBeVisible({ timeout: 10_000 })

    // "Shows" section heading is rendered unconditionally on station detail.
    await expect(main.getByRole('heading', { name: 'Shows' })).toBeVisible()

    // At least one seeded show card link is present (KEXP seeds 6 shows).
    // PSY-1072: scope to the shows directory's landmark — the PSY-1050
    // station-page rebuild also links the show name from the on-air box and
    // the playlists feed (client-fetched, so the un-scoped match count varies
    // 2–3 and trips strict mode). StationShowsDirectory renders
    // `<section aria-label="Shows">` → role=region.
    //
    // `exact: true` per the exactness note above (hardening, not a live
    // collision): the card title is a bare `<Link>{show.name}</Link>`, so a
    // seeded "The Morning Show Weekend Edition" would go ambiguous INSIDE the
    // region.
    await expect(
      main
        .getByRole('region', { name: SHOWS_REGION, exact: true })
        .getByRole('link', { name: KEXP_SHOW_NAME, exact: true })
    ).toBeVisible({ timeout: 10_000 })
  })

  test('clicking a show opens show detail with its episodes section', async ({
    page,
  }) => {
    // Start at the station so the click target is the real rendered show
    // card link (not a hand-built URL). PSY-1072: scoped to the shows
    // directory region — the on-air box + playlists feed (PSY-1050) also
    // link the show name, tripping strict mode un-scoped. For `exact: true`,
    // see the EXACTNESS NOTE above.
    await page.goto(`/radio/${KEXP_SLUG}`)

    const showLink = page
      .getByRole('main')
      .getByRole('region', { name: SHOWS_REGION, exact: true })
      .getByRole('link', { name: KEXP_SHOW_NAME, exact: true })
    await expect(showLink).toBeVisible({ timeout: 10_000 })
    await showLink.click()

    await page.waitForURL(
      new RegExp(`/radio/${KEXP_SLUG}/${KEXP_SHOW_SLUG}(\\?|$)`),
      { timeout: 10_000 }
    )

    const main = page.getByRole('main')

    // Show H1 is the show name.
    await expect(
      main.getByRole('heading', { name: KEXP_SHOW_NAME, level: 1 })
    ).toBeVisible({ timeout: 10_000 })

    // PSY-1072: the PSY-1051 show-page rebuild replaced the Radio + station
    // breadcrumb chain with a single "← {station}" back-link (the hub stays
    // reachable via the top-bar Radio link, which lives outside <main>).
    // PSY-1957: this used to be a substring match on the bare station name
    // plus `.first()`, which was the one construct in this file that could
    // pass while asserting NOTHING. If the back-link were renamed or removed
    // and any earlier-in-DOM link in <main> carried "KEXP" in its name,
    // `.first()` would silently retarget and stay green. The show meta line
    // already prints `station_name` as plain text, so linking it is an
    // obvious next edit.
    //
    // The decoration here is a hard-coded literal, not variable data
    // (`← {show.station_name}` in RadioShowDetail.tsx), so the whole
    // accessible name is knowable and can be matched exactly. Naming it in
    // full is both unambiguous and self-describing: the assertion now fails
    // loudly if the back-link changes, instead of quietly matching something
    // else.
    await expect(
      main.getByRole('link', {
        name: `← ${KEXP_STATION_NAME}`,
        exact: true,
      })
    ).toBeVisible()

    // Episode archive renders. PSY-899 seeds one KEXP episode for this show
    // (air date 2025-01-15), so this asserts the populated path: the section
    // heading shows + the archive-table row links into the dated episode
    // route. PSY-1072: the PSY-1051 rebuild renamed the section from
    // "Recent Episodes" to "Playlists — N episode(s)" and renders it as the
    // archive table. The row link is CLIENT-fetched, so allow up to 10s.
    // Target the row by its href to the dated episode route
    // (`/radio/kexp/the-morning-show/2025-01-15`): that URL is the exact
    // deep-chain link the seed makes reachable and is immune to date-format /
    // play-count text variation.
    await expect(
      main.getByRole('heading', { name: /playlists/i })
    ).toBeVisible({ timeout: 10_000 })
    // `.first()`: the archive table links the dated route from several cells
    // (date, episode title, "Open latest playlist", playlist row) — the
    // assertion's intent is "the dated episode route is linked", not "exactly
    // once".
    await expect(
      main
        .locator(
          `a[href="/radio/${KEXP_SLUG}/${KEXP_SHOW_SLUG}/${KEXP_EPISODE_AIR_DATE}"]`
        )
        .first()
    ).toBeVisible({ timeout: 10_000 })
  })

  test('station detail breadcrumb returns to the radio hub', async ({
    page,
  }) => {
    await page.goto(`/radio/${KEXP_SLUG}`)

    // The in-page breadcrumb "Radio" link (scoped to <main> to avoid the
    // sidebar's own /radio nav link).
    //
    // `exact: true` per the EXACTNESS NOTE, and this is the site where the
    // rule pays for itself most: "Radio" is a SUFFIX of three seeded station
    // names ("NTS Radio", "Give the Drummer Radio", "Rock'n'Soul Radio"), so a
    // substring match here is one seed or routing change from ambiguity, on a
    // locator that CLICKS. It survives today only because KEXP is
    // network-less, so NetworkTabBar renders no sibling channel links.
    // StationDetail renders the breadcrumb as a lucide <ArrowLeft/> plus the
    // text "Radio"; lucide stamps aria-hidden on icons with no a11y prop, so
    // the accessible name is exactly "Radio" (unlike the SHOW page's
    // back-link, whose arrow is a literal character and part of the name).
    const breadcrumb = page
      .getByRole('main')
      .getByRole('link', { name: 'Radio', exact: true })
    await expect(breadcrumb).toBeVisible({ timeout: 10_000 })
    await breadcrumb.click()

    await page.waitForURL(/\/radio(\?|$)/, { timeout: 10_000 })
    await expect(
      page.getByRole('main').getByRole('heading', { name: 'Radio', level: 1 })
    ).toBeVisible({ timeout: 10_000 })
  })
})

// Station URLs that are not a station's canonical address. Station ids are
// assigned by the seed's insert order, so each test reads the id it needs
// from the API instead of hard-coding one.
test.describe('Radio station URLs', () => {
  test('an unknown station slug renders the not-found page, unindexed', async ({
    page,
  }) => {
    // The status line is not asserted. The page decides after the root
    // layout has begun streaming, which commits a 200; a 404 status needs a
    // proxy.ts existence check that answers before the page renders.
    await page.goto('/radio/does-not-exist')

    await expect(
      page.getByRole('main').getByRole('heading', { name: '404', level: 1 })
    ).toBeVisible({ timeout: 10_000 })
    // Presence, not a count: the dev server and a production build emit the
    // tag a different number of times.
    await expect(
      page.locator('meta[name="robots"][content="noindex"]').first()
    ).toBeAttached()
  })

  for (const { slug, canonicalPath } of [
    { slug: WFMU_SUB_STREAM_SLUG, canonicalPath: WFMU_SUB_STREAM_CHANNEL_PATH },
    { slug: KEXP_SLUG, canonicalPath: `/radio/${KEXP_SLUG}` },
  ]) {
    test(`a numeric station id lands on ${canonicalPath}`, async ({
      page,
      request,
    }) => {
      const station = await request.get(
        `${BACKEND_BASE_URL}/radio-stations/${slug}`
      )
      expect(station.ok()).toBe(true)
      const { id } = (await station.json()) as { id: number }

      await page.goto(`/radio/${id}`)

      await expect(page).toHaveURL(new RegExp(`${canonicalPath}$`), {
        timeout: 10_000,
      })
    })
  }
})

// The show page's episode archive stacks each row below `sm`. At phone width
// the Played names must read in full: no element between a name and its cell
// may clip it, and the page itself must not scroll sideways. The seeded
// episode carries one matched artist (Calexico) and one unmatched (Beach
// House), so both hop kinds are exercised.
test.describe('Radio show archive at phone width', () => {
  test.use({ viewport: { width: 390, height: 844 } })

  test('the Played column shows each artist in full without widening the page', async ({
    page,
  }) => {
    await page.goto(`/radio/${KEXP_SLUG}/${KEXP_SHOW_SLUG}`)

    const archive = page
      .getByRole('main')
      .getByRole('table')
      .filter({
        has: page.getByRole('columnheader', { name: 'Played', exact: true }),
      })
    const matched = archive.getByRole('link', { name: 'Calexico', exact: true })
    const unmatched = archive.getByText('Beach House', { exact: true })

    await expect(matched).toBeVisible({ timeout: 10_000 })
    await expect(matched).toHaveAttribute('href', '/artists/calexico')
    await expect(unmatched).toBeVisible()
    await expect(unmatched.locator('xpath=ancestor-or-self::a')).toHaveCount(0)

    for (const name of [matched, unmatched]) {
      const clippedBy = await name.evaluate(el => {
        const clipping: string[] = []
        for (let node: Element | null = el; node; node = node.parentElement) {
          if (node.scrollWidth > node.clientWidth + 1) clipping.push(node.tagName)
          if (node.tagName === 'TD') break
        }
        return clipping
      })
      expect(clippedBy).toEqual([])
      const box = await name.boundingBox()
      expect(box).not.toBeNull()
      expect(box!.x).toBeGreaterThanOrEqual(0)
      expect(box!.x + box!.width).toBeLessThanOrEqual(390)
    }

    const pageOverflow = await page.evaluate(
      () => document.documentElement.scrollWidth - window.innerWidth
    )
    expect(pageOverflow).toBeLessThanOrEqual(0)
  })
})

/**
 * Runs a layout check at this machine's letter widths and again with wider
 * text. The same font is a little wider on some systems, so a layout may not
 * depend on how wide a text happens to be.
 */
async function atBothTextWidths(page: Page, check: () => Promise<void>) {
  await check()
  // The buttons have a `transition`: with it their letters would widen, and
  // narrow again, only after a while, and move the page under a later check.
  await page.addStyleTag({ content: '* { transition: none !important }' })
  const wider = await page.addStyleTag({
    content: '* { letter-spacing: 0.05em !important }',
  })
  await check()
  await wider.evaluate(style => (style as Element).remove())
}

/** Names what reaches past the window's right edge, if the page is too wide. */
async function expectNoSidewaysScroll(page: Page) {
  const pastTheEdge = await page.evaluate(() => {
    const tooWide = document.documentElement.scrollWidth - window.innerWidth
    if (tooWide <= 0) return []
    return [...document.querySelectorAll('main *')]
      .filter(el => el.getBoundingClientRect().right > window.innerWidth)
      .map(el => `${el.tagName} ${el.textContent?.slice(0, 40)}`)
      .concat(`page ${tooWide}px too wide`)
  })
  expect(pastTheEdge).toEqual([])
}

// The station page's two tables stack below `sm`. Both requests are answered
// here because the widths that matter come from names longer than any the seed
// carries: one unbroken artist name, and a long show, host and schedule.
test.describe('Radio station tables at phone width', () => {
  const LONG_WORD = 'Llanfairpwllgwyngyllgogerychwyrndrobwllllantysiliogogogoch'
  const LONG_SHOW =
    'The Slow Boat Shortwave Listening Hour, with Field Recordings and Friends'

  for (const width of [414, 390, 360, 320]) {
    test(`neither table widens a ${width}px page`, async ({ page }) => {
      await page.setViewportSize({ width, height: 844 })
      await page.route(/\/radio-stations\/kexp\/episodes/, async route => {
        const response = await route.fetch()
        const body = await response.json()
        const [row] = body.episodes
        row.show_name = LONG_SHOW
        row.play_count = 41
        row.artist_preview = [
          { artist_name: 'Calexico', artist_id: 1, artist_slug: 'calexico' },
          { artist_name: LONG_WORD, artist_id: null, artist_slug: null },
        ]
        body.total = 1624
        await route.fulfill({ response, json: body })
      })
      await page.route(/\/radio-shows\?/, async route => {
        const response = await route.fetch()
        const body = await response.json()
        Object.assign(body.shows[0], {
          name: LONG_SHOW,
          host_name: `Ines Roca and ${LONG_WORD}`,
          schedule_display: 'Saturdays 9-11 PM ET',
          genre_tags: ['field recordings', 'musique concrète', 'radio art'],
          episode_count: 12345,
        })
        await route.fulfill({ response, json: body })
      })
      await page.goto(`/radio/${KEXP_SLUG}`)

      const main = page.getByRole('main')
      const playlists = main.getByRole('region', { name: 'Latest playlists', exact: true })
      const shows = main.getByRole('region', { name: SHOWS_REGION, exact: true })

      await expect(playlists.getByText(LONG_WORD)).toBeVisible({ timeout: 10_000 })
      await expect(playlists.getByText('41 tracks')).toBeVisible()
      await expect(playlists.getByText('Showing 1 of 1,624 playlists')).toBeVisible()
      await expect(shows.getByText('12345 episodes')).toBeVisible({ timeout: 10_000 })

      // Assistive tech still gets a table with its column heads.
      for (const [region, heads] of [
        [playlists, ['Date', 'Show', 'Played', 'Tracks']],
        [shows, ['Show', 'Host', 'Schedule', 'Genres', 'Last', 'Eps']],
      ] as const) {
        for (const name of heads) {
          await expect(
            region.getByRole('table').getByRole('columnheader', { name, exact: true })
          ).toBeAttached()
        }
      }

      if (width === 414) {
        // The header's buttons share a line where there is room for them.
        const listen = await main.getByRole('link', { name: 'Listen Live' }).boundingBox()
        const website = await main.getByRole('link', { name: 'Website', exact: true }).boundingBox()
        expect(website!.y).toBe(listen!.y)
      }

      const row = shows.getByRole('row').nth(1)
      const countCell = shows.getByText('12345 episodes')
      await atBothTextWidths(page, async () => {
        await expectNoSidewaysScroll(page)
        // The left text may not run under the date and count at the right.
        const host = await row.getByText(/^Ines Roca/).evaluate(cell => {
          const range = document.createRange()
          range.selectNodeContents(cell)
          return Math.max(...[...range.getClientRects()].map(rect => rect.right))
        })
        expect(host).toBeLessThanOrEqual((await countCell.boundingBox())!.x)
      })

      const tap = await playlists
        .getByRole('button', { name: 'More playlists' })
        .boundingBox()
      expect(tap!.height).toBeGreaterThanOrEqual(44)

      // The whole row opens the show, the count at its right edge included.
      const count = await countCell.boundingBox()
      const box = (await row.boundingBox())!
      await row.click({
        position: {
          x: count!.x + count!.width / 2 - box.x,
          y: count!.y + count!.height / 2 - box.y,
        },
      })
      await page.waitForURL(new RegExp(`/radio/${KEXP_SLUG}/[^/]+$`), {
        timeout: 10_000,
      })
    })
  }
})

// A station with more than 12 shows has a search field over its directory. The
// seed's stations are smaller, so the list is answered here.
test.describe('Radio station show search', () => {
  for (const { width, height } of [
    { width: 1280, height: 800 },
    { width: 390, height: 844 },
    { width: 320, height: 568 },
  ]) {
    test(`finds a show outside the open rows and returns at ${width}px`, async ({
      page,
    }) => {
      await page.setViewportSize({ width, height })
      await page.route(/\/radio-shows\?/, async route => {
        const response = await route.fetch()
        const [seeded] = (await response.json()).shows
        const shows = Array.from({ length: 100 }, (_, i) => ({
          ...seeded,
          id: 1000 + i,
          name: i === 99 ? 'Overnight Freight' : `Signal ${i + 1}`,
          slug: `signal-${i + 1}`,
          host_name: i === 98 ? 'Dee Knight' : null,
        }))
        await route.fulfill({ response, json: { shows, count: shows.length } })
      })
      await page.goto(`/radio/${KEXP_SLUG}`)

      const shows = page
        .getByRole('main')
        .getByRole('region', { name: SHOWS_REGION, exact: true })
      const field = shows.getByRole('textbox', { name: 'Find a show or host' })
      const rows = shows.getByRole('link')
      await expect(rows).toHaveCount(10, { timeout: 10_000 })
      if (width < 640) {
        // iOS Safari zooms the page into a focused field with smaller text.
        await expect(field).toHaveCSS('font-size', '16px')
        const box = await field.locator('..').boundingBox()
        expect(box!.height).toBeGreaterThanOrEqual(44)
      }
      await shows.getByRole('button', { name: 'Show next 50 →' }).click()
      await expect(rows).toHaveCount(60)

      await field.fill('NIGHT')
      await expect(rows).toHaveText(['Signal 99', 'Overnight Freight'])
      await expect(shows.getByRole('status')).toHaveText('2 shows match “NIGHT”')

      // The message repeats the query, which may be one long word.
      await field.fill('z'.repeat(120))
      await expect(rows).toHaveCount(0)
      await atBothTextWidths(page, () => expectNoSidewaysScroll(page))

      // One in the field, one under the message.
      await expect(shows.getByRole('button', { name: 'Clear search' })).toHaveCount(2)
      await shows.getByRole('button', { name: 'Clear search' }).last().click()
      await expect(rows).toHaveCount(60)
      await expect(field).toBeFocused()

      // The sticky top bar covers the field: clearing brings it out again.
      await field.fill('signal 9')
      await expect(rows).toHaveCount(11)
      await field.evaluate(input =>
        window.scrollBy({ top: input.getBoundingClientRect().top - 10, behavior: 'instant' })
      )
      await shows.getByRole('button', { name: 'Clear search' }).last().click()
      await expect(field).toBeFocused()
      const bar = await page.getByRole('banner').first().boundingBox()
      const box = await field.boundingBox()
      expect(box!.y).toBeGreaterThanOrEqual(bar!.y + bar!.height)
      expect(box!.y + box!.height).toBeLessThanOrEqual(height)
    })
  }
})
