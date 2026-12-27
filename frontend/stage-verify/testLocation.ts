import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import type { BrowserContext, BrowserContextOptions, Page } from '@playwright/test'
import { GEO_CACHE_KEY } from '../lib/geo-client'

/**
 * Evidence is published, so no page of the driver may learn where the computer
 * running it is. The app has one source for that, GET /api/geo (Vercel's
 * network lookup, echoed to the page), and the browser has two, its time zone
 * and its language. All are fixed here for every context, so whatever the app derives from them
 * (the city chip, headings, the shows listed, links, saved state) follows the
 * test location. The page never holds the real place, so nothing has to be
 * found and masked.
 *
 * The place is the city of stage-seed's test venue: the standing seed keeps
 * shows listed there, so the pages that open on the visitor's city have one
 * to show. It is a constant and says nothing about any computer.
 *
 * Should the app gain another source, isStrayPage is the backstop: it reads
 * the app's "from your location" lines and the location answer the app holds.
 * A page that shows another place gets no screenshot, its run fails, and
 * nothing of it is published. A new source that neither says so nor uses the
 * held answer would pass, so it must be pinned here when it is added.
 */
export const TEST_PLACE = { city: 'Tucson', state: 'AZ' } as const
export const TEST_PLACE_LABEL = `${TEST_PLACE.city}, ${TEST_PLACE.state}`

/** Options every browser context of the driver is created with. */
export const TEST_LOCATION_OPTIONS: BrowserContextOptions = { timezoneId: 'America/Phoenix', locale: 'en-US' }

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
// The two wordings the app has: the city filters' (GeoDefaultAffordance), which
// a facts file may hold cut just before its closing bracket, and the venue
// directory's (VenueList).
const TEST_LINE = new RegExp(`Showing ${TEST_PLACE_LABEL} (?:\\(from your location(?:\\)|\\.\\.\\.)|from your location)`, 'gi')

/**
 * Whether text says the visitor was placed anywhere but the test location. The
 * phrase in any other wording counts too: it fails closed.
 */
export function hasStrayPlace(text: string): boolean {
  return LOCATION_PHRASE.test(text.replace(/\s+/g, ' ').replace(TEST_LINE, ''))
}

/** What a page shows and holds about the visitor's place. */
export interface PageLocation {
  /** Everything the page renders as text. */
  text: string
  /** The location answer the app keeps for the session (GEO_CACHE_KEY), or null. */
  held: string | null
}

/** Runs in the page, so it may use nothing outside its body. */
export function readPageLocation(key: string): PageLocation {
  let held: string | null = null
  try {
    held = sessionStorage.getItem(key)
  } catch {}
  return { text: document.body?.innerText ?? '', held }
}

/**
 * Whether the page is anywhere but the test location. The held answer covers
 * the surfaces that use the place without saying where it came from ("Near
 * <city>", "Venues near you", the graph's opening scene).
 */
export function isStrayPage({ text, held }: PageLocation): boolean {
  if (hasStrayPlace(text)) return true
  if (held === null) return false
  try {
    const geo = (JSON.parse(held) as { geo?: { city?: unknown; state?: unknown } | null } | null)?.geo
    return geo != null && (geo.city !== TEST_PLACE.city || geo.state !== TEST_PLACE.state)
  } catch {
    return true
  }
}

/** Reads page and says whether it is anywhere but the test location. */
export async function pageIsStray(page: Pick<Page, 'evaluate'>): Promise<boolean> {
  return isStrayPage(await page.evaluate(readPageLocation, GEO_CACHE_KEY))
}

/**
 * Every string of a facts file that came from a page. A step's description is
 * what the step's author wrote, and may quote the line it looks for.
 */
function* observedStrings(value: unknown): Generator<string> {
  if (typeof value === 'string') yield value
  else if (Array.isArray(value)) for (const v of value) yield* observedStrings(v)
  else if (value && typeof value === 'object') {
    for (const [key, v] of Object.entries(value)) if (key !== 'description') yield* observedStrings(v)
  }
}

interface RecordedFacts {
  testLocation?: unknown
  runs?: { strayPlace?: unknown; screenshots?: string[]; video?: string | null }[]
}

function factsProblem(facts: RecordedFacts): string | null {
  // Evidence of a driver without the fixed location may show the real place
  // in a heading, a link or a picture and never say so in the line.
  if (facts.testLocation !== TEST_PLACE_LABEL) return `it was not made at the test location (${TEST_PLACE_LABEL})`
  if (!Array.isArray(facts.runs) || !facts.runs.length) return 'it records no run'
  if (facts.runs.some(r => r.strayPlace !== false) || [...observedStrings(facts)].some(hasStrayPlace)) {
    return `a page named a place other than the test location (${TEST_PLACE_LABEL}) as the visitor's`
  }
  return null
}

const FACTS_FILE = 'facts.json'

/**
 * Why the evidence in dir must not be published, one line per problem; the
 * place itself is never repeated. Every file must be a facts file of the
 * driver or a picture or video that a run in one of them recorded: anything
 * else was checked by nobody. A facts file named `<prefix>facts.json` records
 * files of the same prefix.
 */
export function publishProblems(dir: string): string[] {
  const files = existsSync(dir) ? readdirSync(dir) : []
  const factsFiles = files.filter(f => f.endsWith(FACTS_FILE))
  if (!factsFiles.length) return ['no facts file, so nothing says which location its screenshots show']
  const recorded = new Set(factsFiles)
  const problems: string[] = []
  for (const f of factsFiles) {
    let facts: RecordedFacts | null
    try {
      facts = JSON.parse(readFileSync(join(dir, f), 'utf8'))
    } catch {
      facts = null
    }
    if (!facts) {
      problems.push(`${f}: it cannot be read`)
      continue
    }
    const problem = factsProblem(facts)
    if (problem) {
      problems.push(`${f}: ${problem}`)
      continue
    }
    const prefix = f.slice(0, -FACTS_FILE.length)
    for (const run of facts.runs!) for (const name of [...(run.screenshots ?? []), run.video]) if (name) recorded.add(prefix + name)
  }
  // With a refused facts file, its pictures are unrecorded for that reason.
  if (!problems.length) problems.push(...files.filter(f => !recorded.has(f)).map(f => `${f}: no run in the facts recorded it`))
  return problems
}
