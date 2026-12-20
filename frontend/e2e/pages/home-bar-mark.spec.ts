import { test, expect } from '../fixtures'
import type { Locator, Page } from '@playwright/test'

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
 * strokes the rig draws). Launch options can only be set for a whole file.
 */
test.use({
  launchOptions: { args: ['--enable-unsafe-swiftshader', '--use-angle=swiftshader'] },
  viewport: { width: 390, height: 844 },
})

const NAMEPLATE_PREFERENCES_API = '/api/auth/preferences/nameplate'
const INTRO_PLAYED_KEY = 'ph-wordmark-intro-played'

// About half a second at 60 frames a second, counted in frames so that a
// starved runner, whose frames come slowly, watches for longer.
const REST_WATCH_FRAMES = 30

type CanvasCounts = {
  webgl2DrawCalls: WeakMap<object, number>
  strokes: WeakMap<object, number>
  clears: WeakMap<object, number>
}

function barMark(page: Page): Locator {
  return page
    .getByRole('banner')
    .getByRole('link', { name: 'Psychic Homily, home' })
    .getByRole('img', { name: 'Psychic Homily' })
}

/** Counts, per canvas and from the page's first script on, WebGL2 draw calls
 *  and Canvas 2D strokes and clears. */
async function countCanvasCalls(page: Page) {
  await page.addInitScript(() => {
    const host = window as unknown as CanvasCounts
    host.webgl2DrawCalls = new WeakMap()
    host.strokes = new WeakMap()
    host.clears = new WeakMap()
    type Method = (this: { canvas: object }, ...args: unknown[]) => unknown
    const wrap = (proto: object, names: string[], counts: WeakMap<object, number>) => {
      const methods = proto as Record<string, Method>
      for (const name of names) {
        const original = methods[name]
        methods[name] = function (...args) {
          counts.set(this.canvas, (counts.get(this.canvas) ?? 0) + 1)
          return original.apply(this, args)
        }
      }
    }
    wrap(
      WebGL2RenderingContext.prototype,
      ['drawArrays', 'drawArraysInstanced', 'drawElements', 'drawElementsInstanced', 'drawRangeElements'],
      host.webgl2DrawCalls
    )
    wrap(CanvasRenderingContext2D.prototype, ['stroke'], host.strokes)
    wrap(CanvasRenderingContext2D.prototype, ['clearRect'], host.clears)
  })
}

/** The browser offers no WebGL2, so the rig draws with Canvas 2D. */
async function pinCanvas2D(page: Page) {
  await page.addInitScript(() => {
    const getContext = HTMLCanvasElement.prototype.getContext
    HTMLCanvasElement.prototype.getContext = function (
      this: HTMLCanvasElement,
      type: string,
      ...rest: unknown[]
    ) {
      return type === 'webgl2' ? null : getContext.call(this, type, ...(rest as []))
    } as HTMLCanvasElement['getContext']
  })
}

/** The mark's Canvas 2D strikes and clears so far. */
function readFlatCanvas(mark: Locator) {
  return mark.evaluate(el => {
    const host = window as unknown as CanvasCounts
    const canvas = el.querySelector(':scope > canvas')
    return {
      strokes: (canvas && host.strokes.get(canvas)) ?? 0,
      clears: (canvas && host.clears.get(canvas)) ?? 0,
    }
  })
}

/** Waits until the rig has taken the mark's Canvas 2D canvas over: it places
 *  it past the box, above it, where the loading frame sits at the box. */
async function expectCanvas2DRig(mark: Locator) {
  await expect(async () => {
    const drawn = await mark.evaluate(el => {
      const flat = el.querySelector<HTMLCanvasElement>(':scope > canvas')
      const gl = el.querySelector<HTMLCanvasElement>('span[aria-hidden] > canvas')
      return {
        webgl2: !!gl,
        flatTop: flat ? parseFloat(flat.style.top) || 0 : 0,
        fallback: getComputedStyle(el.querySelector('[data-hero-fallback]')!).opacity,
      }
    })
    expect(drawn.webgl2, 'the rig drew with WebGL2').toBe(false)
    expect(drawn.fallback, 'the text fallback is still showing').toBe('0')
    expect(drawn.flatTop, 'the rig never took the Canvas 2D canvas over').toBeLessThan(0)
  }).toPass({ timeout: 20_000 })
}

/** Strokes that arrive over `ms` of wall-clock time. */
async function strokesOver(mark: Locator, ms: number) {
  const before = (await readFlatCanvas(mark)).strokes
  await mark.page().waitForTimeout(ms)
  return (await readFlatCanvas(mark)).strokes - before
}

/** Taps the mark left of centre, where a strike lands in the letters. */
async function tapMark(mark: Locator) {
  await mark.click({ position: { x: 100, y: 15 } })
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
    await countCanvasCalls(page)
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
    const box = await mark.boundingBox()
    expect(box?.width).toBe(306)
    await expect(async () => {
      const gl = await mark.evaluate(el => {
        const canvas = el.querySelector<HTMLCanvasElement>('span[aria-hidden] > canvas')
        const context = canvas?.getContext('webgl2')
        return !!context && !context.isContextLost() && canvas!.width > 0
      })
      expect(gl, 'the rig did not draw with WebGL2').toBe(true)
    }).toPass({ timeout: 25_000 })

    const watch = () =>
      mark.evaluate(async (el, frames) => {
        const counts = (window as unknown as CanvasCounts).webgl2DrawCalls
        const read = () => {
          const canvas = el.querySelector('span[aria-hidden] > canvas')
          return (canvas && counts.get(canvas)) ?? 0
        }
        const before = read()
        for (let i = 0; i < frames; i++) await new Promise(requestAnimationFrame)
        return { before, during: read() - before }
      }, REST_WATCH_FRAMES)
    await expect(async () => {
      const drawCalls = await watch()
      expect(drawCalls.before, 'the rig made no WebGL2 draw call').toBeGreaterThan(0)
      expect(drawCalls.during, 'the mark kept redrawing at rest').toBe(0)
    }).toPass({ timeout: 10_000 })

    // The bar holds no control of the mark's: only search.
    await expect(page.getByRole('banner').getByRole('button', { name: /animation/i })).toHaveCount(0)

    await tapMark(mark)
    await expect(page).toHaveURL(/\/$/)
    const afterTap = await watch()
    expect(afterTap.during, 'a tap redrew the mark under reduced motion').toBe(0)
  })

  test('plays the arrival once per tab, then only breathes; a tap strikes in full and the link follows', async ({
    authenticatedPage: page,
  }) => {
    await pinCanvas2D(page)
    await countCanvasCalls(page)
    await page.goto('/')
    const mark = barMark(page)
    await expectCanvas2DRig(mark)

    // The arrival: the chase is recorded for the tab and ends in a strike.
    await expect
      .poll(() => page.evaluate(key => sessionStorage.getItem(key), INTRO_PLAYED_KEY))
      .not.toBeNull()
    await expect.poll(async () => (await readFlatCanvas(mark)).strokes, { timeout: 10_000 }).toBeGreaterThan(0)

    // Then only the breath: it keeps redrawing, and no strike comes in the
    // 11 s after the closing one has died away (a timed strike would fire
    // within 10 s at the approved interval).
    await page.waitForTimeout(1500)
    const clearsBefore = (await readFlatCanvas(mark)).clears
    expect(await strokesOver(mark, 11_000), 'a strike fired by itself').toBe(0)
    expect((await readFlatCanvas(mark)).clears, 'the breath stopped redrawing').toBeGreaterThan(clearsBefore + 30)

    // A tap strikes where it lands and the home link follows, on the same
    // mark: the same-page hop neither remounts it nor cuts the strike short.
    await mark.evaluate(el => (el.dataset.probe = 'kept'))
    const strokesBeforeTap = (await readFlatCanvas(mark)).strokes
    await tapMark(mark)
    await expect(page).toHaveURL(/\/$/)
    await expect.poll(async () => (await readFlatCanvas(mark)).strokes).toBeGreaterThan(strokesBeforeTap)
    await page.waitForTimeout(150)
    expect(await strokesOver(mark, 250), 'the strike was cut short').toBeGreaterThan(0)
    await expect(mark).toHaveAttribute('data-probe', 'kept')

    // Leaving home and coming back plays no second arrival.
    await page.getByRole('navigation', { name: 'Mobile navigation' }).getByRole('link', { name: 'Shows' }).click()
    await expect(page).toHaveURL(/\/shows/)
    await expect(mark).toHaveCount(0)
    await page.getByRole('banner').getByRole('link', { name: 'Psychic Homily, home' }).click()
    await expect(page).toHaveURL(/\/$/)
    await expectCanvas2DRig(mark)
    expect(await strokesOver(mark, 3000), 'the arrival played again on coming back').toBe(0)

    // Nor does a fresh load in the same tab.
    await page.reload()
    await expectCanvas2DRig(mark)
    expect(await strokesOver(mark, 3000), 'the arrival played again on a fresh load').toBe(0)
  })

  test('with motion off on the account, is still, and a tap still strikes and follows the link', async ({
    authenticatedPage: page,
  }) => {
    await pinCanvas2D(page)
    await countCanvasCalls(page)
    await setMotion(page, false)
    try {
      await page.goto('/')
      const mark = barMark(page)
      await expectCanvas2DRig(mark)
      await page.waitForTimeout(500)
      const still = await readFlatCanvas(mark)
      await page.waitForTimeout(2000)
      const later = await readFlatCanvas(mark)
      expect(later.clears, 'the mark kept redrawing with motion off').toBe(still.clears)
      expect(later.strokes, 'a strike fired by itself with motion off').toBe(0)
      expect(await page.evaluate(key => sessionStorage.getItem(key), INTRO_PLAYED_KEY)).toBeNull()

      await tapMark(mark)
      await expect(page).toHaveURL(/\/$/)
      await expect.poll(async () => (await readFlatCanvas(mark)).strokes).toBeGreaterThan(0)
    } finally {
      await setMotion(page, true)
    }
  })

  test('under reduced motion, is still, and a tap only follows the link', async ({
    authenticatedPage: page,
  }) => {
    await pinCanvas2D(page)
    await countCanvasCalls(page)
    await page.emulateMedia({ reducedMotion: 'reduce' })
    await page.goto('/')
    const mark = barMark(page)
    await expectCanvas2DRig(mark)
    await tapMark(mark)
    await expect(page).toHaveURL(/\/$/)
    expect(await strokesOver(mark, 1500), 'a tap struck under reduced motion').toBe(0)
  })

  test('from sm the bar is as shipped: the eye, no mark', async ({ authenticatedPage: page }) => {
    await page.setViewportSize({ width: 640, height: 900 })
    await page.goto('/')
    const brand = page.getByRole('banner').getByRole('link', { name: 'Psychic Homily, home' })
    await expect(brand.locator('img')).toBeVisible()
    await expect(barMark(page)).toBeHidden()
  })
})
