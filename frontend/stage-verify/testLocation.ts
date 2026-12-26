import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import type { BrowserContext, BrowserContextOptions } from '@playwright/test'

/**
 * Evidence is published, so no page of the driver may learn where the computer
 * running it is. The app has one source for that, GET /api/geo (Vercel's
 * network lookup, echoed to the page), and the browser has one, its time zone.
 * Both are fixed here for every context, so whatever the app derives from them
 * (the city chip, headings, the shows listed, links, saved state) follows the
 * test location. The page never holds the real place, so nothing has to be
 * found and masked.
 *
 * The place is the city of stage-seed's test venue: the standing seed keeps
 * shows listed there, so the pages that open on the visitor's city have one
 * to show. It is a constant and says nothing about any computer.
 *
 * Should the app gain another source, the page would say so in its "from your
 * location" line; hasStrayPlace reads that line, a run that shows another
 * place takes no screenshot and fails, and nothing of it is published.
 */
export const TEST_PLACE = { city: 'Tucson', state: 'AZ' } as const
export const TEST_PLACE_LABEL = `${TEST_PLACE.city}, ${TEST_PLACE.state}`

/** Options every browser context of the driver is created with. */
export const TEST_LOCATION_OPTIONS: BrowserContextOptions = { timezoneId: 'America/Phoenix' }

/**
 * No coordinates on purpose: with them the app falls back to the nearest city
 * that has shows when the test city has none, and would name a third place.
 */
const GEO_ANSWER = JSON.stringify({ geo: TEST_PLACE })

export function isGeoRequest(url: URL): boolean {
  return url.pathname.replace(/\/+$/, '') === '/api/geo'
}

/** Answers the location read inside the browser; the request never leaves it. */
export async function pinLocation(context: Pick<BrowserContext, 'route'>): Promise<void> {
  await context.route(isGeoRequest, route =>
    route.fulfill({ status: 200, contentType: 'application/json', headers: { 'cache-control': 'no-store' }, body: GEO_ANSWER })
  )
}

const LOCATION_PHRASE = /from your location/i
const TEST_LINE = new RegExp(`Showing ${TEST_PLACE_LABEL} \\(from your location\\)`, 'gi')

/**
 * Whether text says the visitor was placed anywhere but the test location. The
 * phrase in any other wording counts too: it fails closed.
 */
export function hasStrayPlace(text: string): boolean {
  return LOCATION_PHRASE.test(text.replace(/\s+/g, ' ').replace(TEST_LINE, ''))
}

/** Runs in the page: everything it renders as text. */
export function readRenderedText(): string {
  return document.body?.innerText ?? ''
}

// Written by session.ts for a run whose page showed another place.
const STRAY_FLAG = /"strayPlace":\s*true/

/**
 * Why the evidence in dir must not be published, one line per facts file; the
 * place itself is never repeated. A folder without a facts file is refused:
 * its screenshots cannot be vouched for.
 */
export function publishProblems(dir: string): string[] {
  const files = existsSync(dir) ? readdirSync(dir).filter(f => f.endsWith('facts.json')) : []
  if (!files.length) return ['no facts file, so nothing says which location its screenshots show']
  return files
    .filter(f => {
      const text = readFileSync(join(dir, f), 'utf8')
      return STRAY_FLAG.test(text) || hasStrayPlace(text)
    })
    .map(f => `${f}: a page named a place other than the test location (${TEST_PLACE_LABEL}) as the visitor's`)
}
