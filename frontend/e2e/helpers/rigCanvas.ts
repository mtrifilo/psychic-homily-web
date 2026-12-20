import type { Locator, Page } from '@playwright/test'

/**
 * Probes for the wordmark rig's canvases in a real browser, shared by the
 * specs that draw it (the nameplate, the phone bar mark).
 *
 * Headless Chromium renders WebGL2 on the CPU (SwiftShader), so a rig left
 * redrawing starves a CI runner: a spec draws WebGL2 only at rest and proves
 * with these counts that no draw call follows, and it watches motion only on
 * Canvas 2D (pinCanvas2D).
 */

type WebGL2DrawCalls = { webgl2DrawCalls: WeakMap<object, number> }

/** About half a second at 60 frames a second. Counted in frames, not time,
 *  so that a starved runner, whose frames come slowly, watches for longer. */
export const REST_WATCH_FRAMES = 30

/**
 * Counts the WebGL2 draw calls made on each canvas, from the page's first
 * script on. Per canvas, because a mark is not the only WebGL2 canvas a page
 * can hold: the home page's venue map draws with WebGL2 too.
 */
export async function countWebGL2DrawCalls(page: Page) {
  await page.addInitScript(() => {
    const counts = new WeakMap<object, number>()
    const host = window as unknown as WebGL2DrawCalls
    host.webgl2DrawCalls = counts
    const gl = WebGL2RenderingContext.prototype as unknown as Record<
      string,
      (this: { canvas: object }, ...args: unknown[]) => unknown
    >
    for (const name of [
      'drawArrays',
      'drawArraysInstanced',
      'drawElements',
      'drawElementsInstanced',
      'drawRangeElements',
    ]) {
      const draw = gl[name]
      gl[name] = function (...args) {
        counts.set(this.canvas, (counts.get(this.canvas) ?? 0) + 1)
        return draw.apply(this, args)
      }
    }
  })
}

/**
 * The draw calls made on the mark's own GL canvas so far, and how many more
 * come over the next frames. Needs countWebGL2DrawCalls first.
 */
export function watchMarkDrawCalls(mark: Locator, frames: number) {
  return mark.evaluate(async (el, frameCount) => {
    const counts = (window as unknown as WebGL2DrawCalls).webgl2DrawCalls
    // Found again at each read: the rig may have replaced its canvas.
    const read = () => {
      const canvas = el.querySelector('span[aria-hidden] > canvas')
      return (canvas && counts.get(canvas)) ?? 0
    }
    const before = read()
    for (let i = 0; i < frameCount; i++) await new Promise(requestAnimationFrame)
    return { before, during: read() - before }
  }, frames)
}

/** The browser offers no WebGL2, so the rig draws with Canvas 2D. */
export async function pinCanvas2D(page: Page) {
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
