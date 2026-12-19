import { test, expect } from '../fixtures'
import type { Page } from '@playwright/test'

/**
 * The signed-in nameplate rig, drawn by a real browser. The unit fake cannot
 * compile GLSL: the WebGL2 canvas joins the mark only once every program has
 * compiled and linked, and a failure is logged with console.error outside
 * production, which the error fixture fails on.
 *
 * Each case pins whether the browser offers WebGL2 and fails if the other
 * renderer drew, so a fallback can never pass for the renderer under test.
 * Headless Chromium offers WebGL2 only through SwiftShader (as in
 * atlas.spec.ts), and launch options can only be set for a whole file.
 */
test.use({
  launchOptions: { args: ['--enable-unsafe-swiftshader', '--use-angle=swiftshader'] },
  viewport: { width: 1440, height: 900 },
})

async function expectNameplateRigDrawnWith(page: Page, renderer: 'webgl2' | 'canvas2d') {
  await page.goto('/')
  const offered = await page.evaluate(
    () => !!document.createElement('canvas').getContext('webgl2')
  )
  expect(offered, 'the browser does not offer the WebGL2 support this case pins').toBe(
    renderer === 'webgl2'
  )
  const mark = page.getByRole('main').getByRole('img', { name: 'Psychic Homily' })
  await expect(page.getByRole('button', { name: 'Pause animation', exact: true })).toBeVisible({
    timeout: 15_000,
  })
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
  }).toPass({ timeout: 15_000 })
  if (renderer === 'webgl2') {
    // GL pixels cannot be read back (the drawing buffer is not preserved),
    // so compare the mark with its GL layer shown and hidden. The 2D canvas
    // is emptied once WebGL2 takes over: a GL layer that drew nothing
    // changes nothing.
    const glLayer = mark.locator('span[aria-hidden]:has(> canvas)')
    await expect(async () => {
      const shown = await mark.screenshot()
      await glLayer.evaluate(el => (el.style.visibility = 'hidden'))
      const hidden = await mark.screenshot()
      await glLayer.evaluate(el => (el.style.visibility = ''))
      expect(shown.equals(hidden), 'the WebGL2 rig drew nothing').toBe(false)
    }).toPass({ timeout: 10_000 })
  }
}

test.describe('Homepage nameplate rig (signed in)', () => {
  // In the PR smoke suite: nothing else compiles the rig's shaders in a real
  // browser before a change merges (the unit fake cannot).
  test(
    'draws with WebGL2 where the browser offers it, with its pause button',
    { tag: '@smoke' },
    async ({ authenticatedPage: page }) => {
      await expectNameplateRigDrawnWith(page, 'webgl2')
    }
  )

  test('draws with Canvas 2D where the browser offers no WebGL2, with its pause button', async ({
    authenticatedPage: page,
  }) => {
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
    await expectNameplateRigDrawnWith(page, 'canvas2d')
  })
})
