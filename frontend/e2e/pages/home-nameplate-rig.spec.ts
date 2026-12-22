import { test, expect } from '../fixtures/signed-in-only'
import type { Page } from '@playwright/test'
import {
  countWebGL2DrawCalls,
  pinCanvas2D,
  REST_WATCH_FRAMES,
  watchMarkDrawCalls,
} from '../helpers/rigCanvas'

/**
 * The signed-in nameplate rig, drawn by a real browser. The unit fake cannot
 * compile GLSL: the WebGL2 canvas joins the mark only once every program has
 * compiled and linked, so a shader that does not build leaves the rig on
 * Canvas 2D and fails the WebGL2 case.
 *
 * Each case pins whether the browser offers WebGL2 and fails if the other
 * renderer drew, so a fallback can never pass for the renderer under test.
 * Headless Chromium offers WebGL2 only through SwiftShader (as in
 * atlas.spec.ts), and launch options can only be set for a whole file.
 *
 * The WebGL2 case must not leave the nameplate redrawing: SwiftShader renders
 * every frame on the CPU, and a nameplate that redraws without end starves
 * a CI runner (this browser and the workers beside it) until waits and the
 * test's own limit run out. So that case runs under reduced motion, where
 * the rig still compiles and links every program and draws its resting
 * frame with no loop, and it fails if another draw call follows. Only the
 * cell draw runs there: bolts need motion, and the halo, its blur and the
 * glow need the dark theme (the glow a hot cell too). No case here draws
 * them.
 */
test.use({
  launchOptions: { args: ['--enable-unsafe-swiftshader', '--use-angle=swiftshader'] },
  viewport: { width: 1440, height: 900 },
})

// The project sets fullyParallel, which spreads one file's tests across
// workers. These run in order in one worker instead (a retry rejoins that
// queue): both cases draw on the CPU (WebGL2 through SwiftShader, or Canvas
// 2D), so only one of them at a time loads the shard.
test.describe.configure({ mode: 'default' })

/** How long the rig, and the pause button that waits on the same account
 *  preferences, may take to show: on a loaded CI shard the dev server can
 *  serve the rig's code late, and one read of the mark can take seconds. */
const RIG_DRAWN_TIMEOUT_MS = 25_000

/** How long the WebGL2 case's first GPU readback of the page, once the rig is
 *  at rest, may take: about twice the slowest seen under SwiftShader on a
 *  loaded CI shard (15 s). Once it is paid, each of the comparison's
 *  screenshots took under 4 s. */
const FIRST_READBACK_TIMEOUT_MS = 30_000

async function expectNameplateRigDrawnWith(page: Page, renderer: 'webgl2' | 'canvas2d') {
  // Only the WebGL2 case is drawn at rest: see the note above.
  const atRest = renderer === 'webgl2'
  if (atRest) {
    await countWebGL2DrawCalls(page)
    await page.emulateMedia({ reducedMotion: 'reduce' })
  }
  await page.goto('/')
  const pinned = await page.evaluate(() => ({
    webgl2: !!document.createElement('canvas').getContext('webgl2'),
    reducedMotion: matchMedia('(prefers-reduced-motion: reduce)').matches,
  }))
  expect(pinned.webgl2, 'the browser does not offer the WebGL2 support this case pins').toBe(
    renderer === 'webgl2'
  )
  expect(pinned.reducedMotion, 'the page does not see the motion setting this case pins').toBe(
    atRest
  )
  const mark = page.getByRole('main').getByRole('img', { name: 'Psychic Homily' })
  const pauseButton = page.getByRole('button', { name: 'Pause animation', exact: true })
  // The button and the rig both wait for the account's preferences. Reduced
  // motion draws no button, so at rest the wait below covers that one too.
  if (!atRest) await expect(pauseButton).toBeVisible({ timeout: RIG_DRAWN_TIMEOUT_MS })
  await expect(async () => {
    const drawn = await mark.evaluate((el, readFlatPixels) => {
      const opacity = (node: Element | null | undefined) =>
        node ? getComputedStyle(node).opacity : 'missing'
      const gl = el.querySelector<HTMLCanvasElement>('span[aria-hidden] > canvas')
      const context = gl?.getContext('webgl2')
      const flat = el.querySelector<HTMLCanvasElement>(':scope > canvas')
      let inkedPixels = 0
      if (readFlatPixels && flat && flat.width > 0 && flat.height > 0) {
        const pixels = flat.getContext('2d')!.getImageData(0, 0, flat.width, flat.height).data
        for (let i = 3; i < pixels.length; i += 4) if (pixels[i] > 0) inkedPixels++
      }
      return {
        // The text hides at the first frame drawn, the loading frame's
        // included, so this alone proves nothing about the rig.
        fallback: opacity(el.querySelector('[data-hero-fallback]')),
        webgl2: !!context && !context.isContextLost() && gl!.width > 0,
        glLayer: opacity(gl?.parentElement),
        // The rig places its canvas past the box, above it; the loading
        // frame sits at the box with no offset.
        flatTop: flat ? parseFloat(flat.style.top) || 0 : 0,
        flatLayer: opacity(flat),
        inkedPixels,
      }
    }, renderer === 'canvas2d')
    expect(drawn.fallback, 'the text fallback is still showing').toBe('0')
    if (renderer === 'webgl2') {
      expect(drawn.webgl2, 'the rig did not draw with WebGL2').toBe(true)
      expect(drawn.glLayer).toBe('1')
    } else {
      expect(drawn.webgl2, 'the rig drew with WebGL2').toBe(false)
      expect(drawn.flatTop, 'the rig never took the Canvas 2D canvas over').toBeLessThan(0)
      expect(drawn.flatLayer).toBe('1')
      expect(drawn.inkedPixels, 'the Canvas 2D rig drew nothing').toBeGreaterThan(0)
    }
  }).toPass({ timeout: RIG_DRAWN_TIMEOUT_MS })
  if (!atRest) return
  // A redraw costs the runner whether or not the picture changes, so this
  // counts draw calls: two equal screenshots would pass a loop that repaints
  // the same frame, and a hidden pause button only says the page saw reduced
  // motion. A late one-off redraw (a resize) passes on the retry; a loop draws
  // inside every watch.
  await expect(async () => {
    const drawCalls = await watchMarkDrawCalls(mark, REST_WATCH_FRAMES)
    expect(drawCalls.before, 'the rig made no WebGL2 draw call').toBeGreaterThan(0)
    expect(drawCalls.during, 'the nameplate kept redrawing at rest').toBe(0)
  }).toPass({ timeout: 10_000 })
  // The first GPU readback here (a screenshot or a canvas read) is the slow
  // one: a throwaway screenshot pays it, under its own limit, so the 10 s
  // below covers only the comparison's own screenshots. The Canvas 2D case
  // reads its pixels inside its RIG_DRAWN_TIMEOUT_MS wait instead.
  await test.step("pay the page's first GPU readback", async () => {
    await page.screenshot({
      clip: { x: 0, y: 0, width: 10, height: 10 },
      timeout: FIRST_READBACK_TIMEOUT_MS,
    })
  })
  // GL pixels cannot be read back (the drawing buffer is not preserved),
  // so compare the mark with its GL layer shown and hidden. The 2D canvas
  // is emptied once WebGL2 takes over: a GL layer that drew nothing
  // changes nothing.
  const glLayer = mark.locator('span[aria-hidden]:has(> canvas)')
  await expect(async () => {
    const shown = await mark.screenshot()
    await glLayer.evaluate(el => (el.style.visibility = 'hidden'))
    try {
      const hidden = await mark.screenshot()
      expect(shown.equals(hidden), 'the WebGL2 rig drew nothing').toBe(false)
    } finally {
      // Every attempt starts with the GL layer shown.
      await glLayer.evaluate(el => (el.style.visibility = ''))
    }
  }).toPass({ timeout: 10_000 })
  // Reduced motion draws no button.
  await expect(pauseButton).toBeHidden()
}

test.describe('Homepage nameplate rig (signed in)', () => {
  // In the PR smoke suite: nothing else compiles the rig's shaders in a real
  // browser before a change merges (the unit fake cannot).
  test(
    'draws its still frame with WebGL2 where the browser offers it',
    { tag: '@smoke' },
    async ({ authenticatedPage: page }) => {
      // Its bounded waits sum to 80 s (RIG_DRAWN_TIMEOUT_MS, the 10 s rest
      // watch, FIRST_READBACK_TIMEOUT_MS, the 10 s comparison and the 5 s
      // button check) of the 90 s test.slow() gives; the sign-in and the page
      // load have no limit of their own and share the other 10 s. Raising any
      // wait means raising this limit too.
      test.slow()
      await expectNameplateRigDrawnWith(page, 'webgl2')
    }
  )

  test('draws with Canvas 2D where the browser offers no WebGL2, with its pause button', async ({
    authenticatedPage: page,
  }) => {
    // Full motion on the CPU: this case, and its teardown, gets the budget
    // test.slow() gives.
    test.slow()
    await pinCanvas2D(page)
    await expectNameplateRigDrawnWith(page, 'canvas2d')
  })
})
