import { test, expect } from '../fixtures/signed-in-only'
import type { Locator, Page } from '@playwright/test'
import { CLIENT_NAVIGATION_TIMEOUT_MS, warmRoutes } from '../helpers/navigation'
import {
  countWebGL2DrawCalls,
  pinCanvas2D,
  REST_WATCH_FRAMES,
  watchMarkDrawCalls,
} from '../helpers/rigCanvas'

/**
 * The signed-in home's mark in the phone top bar, drawn by a real browser at
 * 390: the arrival chase once per tab, then only the breath; a tap strikes
 * and the home link still follows; motion off and reduced motion.
 *
 * The WebGL2 case must not leave the mark redrawing: headless Chromium offers
 * WebGL2 only through SwiftShader, which renders every frame on the CPU, and
 * a mark that redraws without end starves a CI runner. So that case runs
 * under reduced motion, where the rig compiles and links every program and
 * draws its resting frame with no loop, and it fails if another draw call
 * follows. Every case that watches the mark move pins Canvas 2D, and reads
 * its strikes as stroke calls on the mark's own canvas (bolts are the only
 * strokes the rig draws) and its redraws as clears. Launch options can only
 * be set for a whole file.
 *
 * Taps are touches, as on a phone: the home link takes its coarse-pointer
 * path. Every tap is on `/`, where the link also points, so the URL cannot
 * show that the link followed; the history writes the router makes can.
 */
test.use({
  launchOptions: { args: ['--enable-unsafe-swiftshader', '--use-angle=swiftshader'] },
  viewport: { width: 390, height: 844 },
  hasTouch: true,
  isMobile: true,
})

// The project sets fullyParallel, which spreads one file's tests across
// workers. These run in order in one worker instead (a retry rejoins that
// queue): the cases that draw the mark draw it on the CPU (Canvas 2D, or
// WebGL2 through SwiftShader), so only one of them at a time loads the shard.
// Each case, and its teardown, gets the budget test.slow() would give: the
// arrival case watches for about 17 s on top of two page loads and three
// client hops, and adds its hop home's own budget (see that case).
test.describe.configure({ mode: 'default', timeout: 90_000 })

const NAMEPLATE_PREFERENCES_API = '/api/auth/preferences/nameplate'
const INTRO_PLAYED_KEY = 'ph-wordmark-intro-played'

/** Long enough for an arrival chase (1150 ms) and its closing strike. */
const ARRIVAL_WATCH_MS = 2000

type Canvas2DCalls = { strokes: WeakMap<object, number>; clears: WeakMap<object, number> }
type HistoryWrites = { historyWrites: number }
type StrokeFrames = { strokeFrames: number[] }

function homeLink(page: Page): Locator {
  return page.getByRole('banner').getByRole('link', { name: 'Psychic Homily, home' })
}

function barMark(page: Page): Locator {
  return homeLink(page).getByRole('img', { name: 'Psychic Homily' })
}

/** Counts Canvas 2D strokes and clears per canvas, from the page's first
 *  script on. */
async function countCanvas2DCalls(page: Page) {
  await page.addInitScript(() => {
    const host = window as unknown as Canvas2DCalls
    host.strokes = new WeakMap()
    host.clears = new WeakMap()
    const context = CanvasRenderingContext2D.prototype as unknown as Record<
      string,
      (this: { canvas: object }, ...args: unknown[]) => unknown
    >
    for (const [name, counts] of [
      ['stroke', host.strokes],
      ['clearRect', host.clears],
    ] as const) {
      const original = context[name]
      context[name] = function (...args) {
        counts.set(this.canvas, (counts.get(this.canvas) ?? 0) + 1)
        return original.apply(this, args)
      }
    }
  })
}

/** The mark's Canvas 2D strikes and clears so far. */
function readFlatCanvas(mark: Locator) {
  return mark.evaluate(el => {
    const host = window as unknown as Canvas2DCalls
    const canvas = el.querySelector(':scope > canvas')
    return {
      strokes: (canvas && host.strokes.get(canvas)) ?? 0,
      clears: (canvas && host.clears.get(canvas)) ?? 0,
    }
  })
}

/** The strikes and clears that arrive over `ms` of wall-clock time. */
async function canvasCallsOver(mark: Locator, ms: number) {
  const before = await readFlatCanvas(mark)
  await mark.page().waitForTimeout(ms)
  const after = await readFlatCanvas(mark)
  return { strokes: after.strokes - before.strokes, clears: after.clears - before.clears }
}

/** How long a stroke record runs on after its first stroke frame: longer
 *  than the longest bolt (rigField.ts gives a bolt 520 to 780 ms). */
const STROKE_RECORD_MS = 2000
/** How long a stroke record waits for its first stroke frame before it
 *  stops: longer than a tap has taken to land on a loaded CI shard (5.5 s). */
const STROKE_RECORD_WAIT_MS = 20_000
/** How long a poll waits on a strike's frames: they come slowly on a loaded
 *  CI shard. */
const STRIKE_POLL_TIMEOUT_MS = 10_000
/** How long the client hop from /shows back to the signed-in home may take,
 *  read from the mark (it mounts in the commit that writes the URL): about
 *  twice the slowest passing hop seen on a loaded CI shard's dev server
 *  (13.7 s; failed attempts passed 15 s). Why that hop is so much slower
 *  there than a full load of home is not known. */
const HOME_HOP_TIMEOUT_MS = 30_000

/** From now, records the time of each frame in which the mark's current
 *  Canvas 2D canvas drew a stroke, until STROKE_RECORD_MS after the first.
 *  Timed from the strike, not from this call, so a tap that is slow to land
 *  still falls inside it. A remount would leave this canvas, so its record
 *  would stop. */
async function recordStrokeFrames(mark: Locator) {
  await mark.evaluate(
    (el, { recordMs, waitMs }) => {
      const host = window as unknown as Canvas2DCalls & StrokeFrames
      const canvas = el.querySelector(':scope > canvas')!
      const frames: number[] = []
      host.strokeFrames = frames
      let seen = host.strokes.get(canvas) ?? 0
      const start = performance.now()
      const tick = () => {
        const now = performance.now()
        const count = host.strokes.get(canvas) ?? 0
        if (count > seen) frames.push(now)
        seen = count
        const until = frames.length === 0 ? start + waitMs : frames[0] + recordMs
        if (now < until) requestAnimationFrame(tick)
      }
      requestAnimationFrame(tick)
    },
    { recordMs: STROKE_RECORD_MS, waitMs: STROKE_RECORD_WAIT_MS },
  )
}

/** How long the recorded strokes went on, from the first stroke frame to
 *  the last. */
function strokeSpanMs(page: Page) {
  return page.evaluate(() => {
    const frames = (window as unknown as StrokeFrames).strokeFrames
    return frames.length === 0 ? 0 : frames[frames.length - 1] - frames[0]
  })
}

/** Waits until the rig has taken the mark's Canvas 2D canvas over: it places
 *  it past the box, above it, where the loading frame sits at the box. */
async function expectCanvas2DRig(mark: Locator) {
  await expect(async () => {
    const drawn = await mark.evaluate(el => {
      const flat = el.querySelector<HTMLCanvasElement>(':scope > canvas')
      return {
        webgl2: !!el.querySelector('span[aria-hidden] > canvas'),
        flatTop: flat ? parseFloat(flat.style.top) || 0 : 0,
        fallback: getComputedStyle(el.querySelector('[data-hero-fallback]')!).opacity,
      }
    })
    expect(drawn.webgl2, 'the rig drew with WebGL2').toBe(false)
    expect(drawn.fallback, 'the text fallback is still showing').toBe('0')
    expect(drawn.flatTop, 'the rig never took the Canvas 2D canvas over').toBeLessThan(0)
  }).toPass({ timeout: 20_000 })
}

/** Opens home with the rig on Canvas 2D and counted, and waits for it. */
async function openCanvas2DMark(page: Page) {
  await pinCanvas2D(page)
  await countCanvas2DCalls(page)
  await countHistoryWrites(page)
  await page.goto('/')
  const mark = barMark(page)
  await expectCanvas2DRig(mark)
  return mark
}

/** Counts the router's history writes (a link it follows to the URL already
 *  shown replaces the entry), from the page's first script on. */
async function countHistoryWrites(page: Page) {
  await page.addInitScript(() => {
    const host = window as unknown as HistoryWrites
    host.historyWrites = 0
    for (const name of ['pushState', 'replaceState'] as const) {
      const original = history[name]
      history[name] = function (this: History, ...args: Parameters<History['pushState']>) {
        host.historyWrites++
        return original.apply(this, args)
      }
    }
  })
}

/** Taps the mark left of centre, where a strike lands in the letters, and
 *  waits for the home link to have been followed. Needs countHistoryWrites. */
async function tapMarkAndFollow(mark: Locator) {
  const page = mark.page()
  const writes = () => page.evaluate(() => (window as unknown as HistoryWrites).historyWrites)
  const before = await writes()
  await mark.tap({ position: { x: 100, y: 15 } })
  await expect
    .poll(writes, { message: 'the home link did not follow the tap', timeout: CLIENT_NAVIGATION_TIMEOUT_MS })
    .toBeGreaterThan(before)
  await expect(page).toHaveURL(/\/$/)
}

async function setMotion(page: Page, motion: boolean) {
  const response = await page.request.patch(NAMEPLATE_PREFERENCES_API, {
    data: { nameplate_motion: motion },
  })
  expect(response.ok(), `setting nameplate motion to ${motion}: ${response.status()}`).toBe(true)
}

test.describe('Phone bar mark (signed in, 390)', () => {
  test('draws its still frame with WebGL2 at rest, with no control in the bar, and a tap does not strike', async ({
    authenticatedPage: page,
  }) => {
    await countWebGL2DrawCalls(page)
    await countHistoryWrites(page)
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.goto('/')
    const pinned = await page.evaluate(() => ({
      webgl2: !!document.createElement('canvas').getContext('webgl2'),
      reducedMotion: matchMedia('(prefers-reduced-motion: reduce)').matches,
    }))
    expect(pinned, 'the browser does not offer what this case pins').toEqual({
      webgl2: true,
      reducedMotion: true,
    })
    const mark = barMark(page)
    await expect(mark).toBeVisible({ timeout: 15_000 })
    expect((await mark.boundingBox())?.width).toBe(306)
    await expect(async () => {
      const gl = await mark.evaluate(el => {
        const canvas = el.querySelector<HTMLCanvasElement>('span[aria-hidden] > canvas')
        const context = canvas?.getContext('webgl2')
        return !!context && !context.isContextLost() && canvas!.width > 0
      })
      expect(gl, 'the rig did not draw with WebGL2').toBe(true)
    }).toPass({ timeout: 25_000 })
    await expect(async () => {
      const drawCalls = await watchMarkDrawCalls(mark, REST_WATCH_FRAMES)
      expect(drawCalls.before, 'the rig made no WebGL2 draw call').toBeGreaterThan(0)
      expect(drawCalls.during, 'the mark kept redrawing at rest').toBe(0)
    }).toPass({ timeout: 10_000 })

    // The bar holds no control of the mark's: only search.
    await expect(page.getByRole('banner').getByRole('button', { name: /animation/i })).toHaveCount(0)

    // Counted from before the tap: a strike would draw in the first frames
    // after it, before the link has been seen to follow.
    const beforeTap = (await watchMarkDrawCalls(mark, 0)).before
    await tapMarkAndFollow(mark)
    const afterTap = await watchMarkDrawCalls(mark, REST_WATCH_FRAMES)
    expect(afterTap.before + afterTap.during - beforeTap, 'a tap redrew the mark under reduced motion').toBe(0)
  })

  test('plays the arrival once per tab, then only breathes; a tap strikes in full and the link follows', async ({
    authenticatedPage: page,
    browser,
  }, testInfo) => {
    // The file's budget, plus what the hop home may take.
    testInfo.setTimeout(testInfo.timeout + HOME_HOP_TIMEOUT_MS)
    // This case leaves home for /shows: compiled first, not inside that hop's
    // URL wait.
    await warmRoutes(browser, testInfo, ['/shows'])
    const mark = await openCanvas2DMark(page)

    // The arrival: the chase is recorded for the tab and ends in a strike.
    await expect
      .poll(() => page.evaluate(key => sessionStorage.getItem(key), INTRO_PLAYED_KEY))
      .not.toBeNull()
    await expect
      .poll(async () => (await readFlatCanvas(mark)).strokes, { timeout: STRIKE_POLL_TIMEOUT_MS })
      .toBeGreaterThan(0)

    // Then only the breath: it keeps redrawing, and no strike comes in the
    // 11 s after the closing one has died away (a timed strike would fire
    // within 10 s at the approved interval).
    await expect(async () => {
      expect((await canvasCallsOver(mark, 500)).strokes, 'the closing strike is still drawing').toBe(0)
    }).toPass({ timeout: STRIKE_POLL_TIMEOUT_MS })
    const resting = await canvasCallsOver(mark, 11_000)
    expect(resting.strokes, 'a strike fired by itself').toBe(0)
    expect(resting.clears, 'the breath stopped redrawing').toBeGreaterThan(30)

    // A tap strikes where it lands and the home link follows, on the same
    // mark: the same-page hop neither remounts it nor cuts the strike short.
    // A bolt lives 520 to 780 ms, timed from the tap, not from when the
    // link is seen to follow.
    await mark.evaluate(el => (el.dataset.probe = 'kept'))
    await recordStrokeFrames(mark)
    await tapMarkAndFollow(mark)
    await expect
      .poll(() => strokeSpanMs(page), {
        message: 'the strike was cut short, or never drawn',
        timeout: STRIKE_POLL_TIMEOUT_MS,
      })
      .toBeGreaterThanOrEqual(400)
    await expect(mark).toHaveAttribute('data-probe', 'kept')

    // Leaving home and coming back plays no second arrival.
    await page.getByRole('navigation', { name: 'Mobile navigation' }).getByRole('link', { name: 'Shows' }).click()
    await expect(page).toHaveURL(/\/shows/, { timeout: CLIENT_NAVIGATION_TIMEOUT_MS })
    await expect(mark).toHaveCount(0)
    await homeLink(page).click()
    // The bar draws the mark only where the router's pathname is "/", so the
    // mark proves the hop.
    await expect(mark).toBeVisible({ timeout: HOME_HOP_TIMEOUT_MS })
    // The mark is new, so its canvas's count is every stroke since it mounted.
    await expectCanvas2DRig(mark)
    await page.waitForTimeout(ARRIVAL_WATCH_MS)
    expect((await readFlatCanvas(mark)).strokes, 'the arrival played again on coming back').toBe(0)

    // Nor does a fresh load of home in the same tab (a load by path, so this
    // step does not depend on where the hop above left the URL).
    await page.goto('/')
    await expectCanvas2DRig(mark)
    await page.waitForTimeout(ARRIVAL_WATCH_MS)
    expect((await readFlatCanvas(mark)).strokes, 'the arrival played again on a fresh load').toBe(0)
  })

  test.describe('with motion off on the account', () => {
    // In a hook, not a finally: a hook still runs after a timeout, while the
    // page's request context is alive, and the worker's account is shared
    // with the specs after this one.
    test.afterEach(async ({ authenticatedPage: page }) => {
      await setMotion(page, true)
    })

    test('is still, and a tap still strikes and follows the link', async ({ authenticatedPage: page }) => {
      await setMotion(page, false)
      const mark = await openCanvas2DMark(page)
      await page.waitForTimeout(300)
      const still = await canvasCallsOver(mark, 1500)
      expect(still.clears, 'the mark kept redrawing with motion off').toBe(0)
      expect((await readFlatCanvas(mark)).strokes, 'a strike fired by itself with motion off').toBe(0)
      expect(await page.evaluate(key => sessionStorage.getItem(key), INTRO_PLAYED_KEY)).toBeNull()

      await tapMarkAndFollow(mark)
      await expect
        .poll(async () => (await readFlatCanvas(mark)).strokes, { timeout: STRIKE_POLL_TIMEOUT_MS })
        .toBeGreaterThan(0)
    })
  })

  test('from sm the bar is as shipped: the eye, no mark', async ({ authenticatedPage: page }) => {
    await page.setViewportSize({ width: 640, height: 900 })
    await page.goto('/')
    await expect(homeLink(page).locator('img')).toBeVisible()
    // Rendered, and hidden by the breakpoint: not merely absent.
    const hiddenMark = homeLink(page).getByRole('img', { name: 'Psychic Homily', includeHidden: true })
    await expect(hiddenMark).toHaveCount(1)
    await expect(hiddenMark).toBeHidden()
  })
})
