/**
 * The `rig` half of ScryingGridWordmark: the field, its drawing layer, the
 * canvas's room past the box, the loop's rig frames and the takeover from a
 * frame the rig did not draw. It lives in the engine chunk (rigEngine.ts), so
 * a page that shows no rig never downloads it.
 *
 * The wordmark keeps what every mode shares and drives this through RigHost:
 * the loop and its gates (on screen, visible tab), the font and the handover
 * from the text, pointer listeners, theme changes and teardown. One driver
 * lives for one run of the wordmark's effect.
 */

import {
  carryRigClock,
  createRigField,
  requestRigStrike,
  restRigField,
  RIG_SIDE_ROOM,
  rigFieldIsQuiet,
  scheduleNextStrike,
  startChase,
  stepRigField,
  type RigField,
  type RigPointer as RigFieldPointer,
} from './rigField'
import { createCanvas2DRigRenderer } from './rigRender'
import type { RigFrame, RigPalette, RigRenderer, RigRendererKind } from './rigRenderer'
import {
  MIN_REST_FRAME_RATE,
  resolveRigTuning,
  RIG_TUNED_BOX_HEIGHT,
  RIG_TUNING,
  type RigTuning,
} from './rigTuning'
import { createWebGL2RigRenderer } from './rigWebGL2Renderer'
import { recordSettleIntroPlayed, settleIntroPlayed } from './wordmarkIntroRecord'
import { smoothstep } from './wordmarkLook'

/** The canvas reaches this share of the box height above and below it, room
 *  for a strike's jitter and forks; above, at least to the origin of a down
 *  strike. */
const RIG_VERTICAL_ROOM = 0.75

/** A frame at the rest rate is drawn this much early rather than a display
 *  frame late, so timestamp jitter does not halve the rate. */
const REST_FRAME_SLACK_MS = 2

/** What the mark's canvas last showed, across runs of the wordmark's effect:
 *  nothing yet, a frame the rig did not draw (the loading frame, or another
 *  motion's), or the rig's own. */
export type RigShown = 'nothing' | 'other-frame' | 'rig'

/** The pointer as the wordmark tracks it; the driver adds the reach. */
export type RigPointer = Omit<RigFieldPointer, 'reach'>

/** What the wordmark gives a driver. Fixed for the driver's life unless a
 *  method says otherwise. */
export interface RigHost {
  container: HTMLElement
  /** The Canvas 2D layer's canvas (the wordmark's own) and its context. */
  canvas2d: { canvas: HTMLCanvasElement; ctx: CanvasRenderingContext2D }
  /** Where a WebGL2 renderer's canvas goes; null draws with Canvas 2D. */
  glSlot: HTMLElement | null
  preferredRenderer: RigRendererKind
  /** Canvas px per CSS px. */
  dpr: number
  /** A resting cell's base radius before brightness and heat scaling. */
  baseDot: number
  /** Reduced motion: the resting frame, no loop. */
  reduced: boolean
  /** Nothing starts by itself (see RigControl.setPaused). */
  paused: boolean
  palette: RigPalette
  /** Overrides of RIG_TUNING. */
  tuning: Partial<RigTuning> | undefined
  /** The box's ink as points, device px. */
  sampleInk(width: number, height: number): readonly { x: number; y: number }[]
  /** Whether the wordmark's loop is running. */
  isRunning(): boolean
  /** Starts the loop if it may run (on screen, in a visible tab) and the
   *  driver needs frames. */
  resume(): void
  stopLoop(): void
  /** Re-measures as a resize would, on the next animation frame. */
  requestResize(): void
  /** Measures the box now and rebuilds through `RigDriver.rebuild` if it
   *  has one; the wordmark owns what counts as a box. */
  remeasure(): 'ready' | 'unchanged' | 'no-box' | 'empty'
  /** Called after every frame the rig draws. */
  onDrawn(): void
}

/** Hero Lab's handle, and the wordmark's prop changes, reach the field
 *  through these. */
export interface RigControl {
  /** Paused: at once every cell home and cold, no bolt, the loop stopped;
   *  then nothing starts by itself until release, when the strike timer
   *  starts over from now. */
  setPaused(paused: boolean): void
  /** Fires one strike now, as the timer would. Does nothing while paused,
   *  under reduced motion or within the strike gap. */
  strikeNow(): void
  readStats(): { cells: number; drawMs: number; renderer: RigRendererKind | null }
  retune(overrides: Partial<RigTuning> | undefined): void
}

export interface RigDriver extends RigControl {
  /** A field exists to draw. */
  hasField(): boolean
  /** Sizes the canvas to the box (`rect`, `width` x `height` device px) plus
   *  its room, and builds the field. `unchanged` (unless `resample`): the
   *  field and canvas already fit. */
  rebuild(rect: DOMRect, width: number, height: number, resample: boolean): 'ready' | 'unchanged' | 'empty'
  /** The field has just taken the mark over `shown`. `firstPaint`: drawn
   *  before the arrival's first paint. Starts a due chase, and the takeover
   *  rise over a frame the rig did not draw. */
  arrive(shown: RigShown, firstPaint: boolean): void
  /** Draws a frame. `isStatic`: the resting frame. */
  draw(isStatic: boolean): void
  /** A still rig runs no loop, so a takeover rise in progress draws on frames
   *  of its own until it ends. */
  continueRise(): void
  /** Whether the loop has work to do. */
  needsFrames(pointerActive: boolean): boolean
  /** The loop (re)started: its first frame advances nothing. */
  loopStarted(): void
  /** One loop frame. May stop the loop (a paused field gone quiet, left on
   *  the resting frame). */
  frame(now: number, pointer: RigPointer, reach: number): void
  /** A click or tap at `x` (device px from the box's left edge): a strike
   *  down there, paused or not, within the strike gap. */
  strikeAt(x: number): void
  setPalette(palette: RigPalette): void
  dispose(): void
}

export function createRigDriver(host: RigHost): RigDriver {
  const { container, canvas2d, glSlot, dpr, baseDot, reduced } = host
  let paused = host.paused
  let palette = host.palette
  let tuning = resolveRigTuning(host.tuning)
  let disposed = false

  let field: RigField | null = null
  // The drawing layer: WebGL2 on a canvas of its own in the slot when it can
  // run, else Canvas 2D on the wordmark's canvas. A lost WebGL2 context hands
  // over to Canvas 2D (fallBackToCanvas2D: the loss arrives as an event,
  // after setup).
  const createRenderer = (preferred: RigRendererKind, onContextLost: () => void): RigRenderer =>
    (preferred === 'webgl2' ? createWebGL2RigRenderer(onContextLost) : null) ??
    createCanvas2DRigRenderer(canvas2d.canvas, canvas2d.ctx)
  let renderer: RigRenderer = createRenderer(glSlot ? host.preferredRenderer : 'canvas2d', () =>
    fallBackToCanvas2D(),
  )
  let canvasWidth = 0
  let canvasHeight = 0
  let offsetX = 0
  let offsetY = 0
  let drawMs = 0
  let lastFrameAt: number | null = null
  // The last stepped frame found the field quiet: only the breath moves.
  let restQuiet = false
  // Takeover from a frame on screen that the rig did not draw: its glow and
  // breath rise from nothing over `takeoverRiseMs` of wall-clock time from
  // here (null once risen). Wall-clock, so a still rig rises too.
  let riseStart: number | null = null
  let riseRaf = 0
  const rigFrame: RigFrame = { offsetX: 0, offsetY: 0, tuning: RIG_TUNING, still: true, glowLevel: 1 }
  // The chase was started and the first frame has not recorded it yet.
  let chaseUnrecorded = false
  // The next frame must draw even if the field is quiet (a theme flip or a
  // tuning change with the breath off).
  let dirty = false
  // The box's viewport position and the viewport width the room was sized
  // for; the box can move without resizing (a sidebar opening).
  let roomFor = { left: NaN, right: NaN, viewportWidth: NaN }

  // Nothing starts by itself: no breath, no timed strike, no chase. Paused,
  // the pointer still lights cells and a click still strikes; reduced motion
  // has no loop and no listeners at all.
  const selfStill = () => reduced || paused
  // The breath is the one motion drawn from the tuning, so a paused field
  // draws and steps with it at zero. Rebuilt only when the tuning changes.
  let breathless: RigTuning = { ...tuning, breathAmplitude: 0 }
  const activeTuning = () => (paused ? breathless : tuning)

  const prepare = () => {
    if (field) renderer.prepare({ field, dpr, baseDot, palette })
  }

  const takeoverRise = (now: number) => {
    if (riseStart === null) return 1
    const progress = (now - riseStart) / Math.max(1, tuning.takeoverRiseMs)
    if (progress < 1) return smoothstep(0, 1, progress)
    riseStart = null
    return 1
  }

  const draw = (isStatic: boolean) => {
    if (!field) return
    const started = performance.now()
    const rise = takeoverRise(started)
    const active = activeTuning()
    rigFrame.offsetX = offsetX
    rigFrame.offsetY = offsetY
    rigFrame.tuning =
      rise < 1 ? { ...active, breathAmplitude: active.breathAmplitude * rise } : active
    rigFrame.still = isStatic || reduced
    rigFrame.glowLevel = rise
    renderer.draw(rigFrame)
    host.onDrawn()
    drawMs = drawMs * 0.9 + (performance.now() - started) * 0.1
  }

  const riseTick = () => {
    riseRaf = 0
    if (disposed || host.isRunning() || riseStart === null) return
    draw(true)
    if (takeoverRise(performance.now()) < 1) riseRaf = requestAnimationFrame(riseTick)
  }
  const continueRise = () => {
    if (riseStart !== null && selfStill() && !host.isRunning() && riseRaf === 0) {
      riseRaf = requestAnimationFrame(riseTick)
    }
  }

  // Sizes and places the renderer's canvas (which clears it). A WebGL2 canvas
  // goes in the slot, and the Canvas 2D canvas, which may hold the loading
  // frame, empties: the caller draws before the browser paints.
  const placeCanvas = () => {
    const target = renderer.canvas
    const { canvas } = canvas2d
    if (target !== canvas) {
      if (glSlot && target.parentNode !== glSlot) glSlot.append(target)
      canvas.width = 0
      canvas.height = 0
      canvas.style.width = ''
      canvas.style.height = ''
      canvas.style.left = ''
      canvas.style.top = ''
    }
    target.width = canvasWidth
    target.height = canvasHeight
    target.style.left = `${-offsetX / dpr}px`
    target.style.top = `${-offsetY / dpr}px`
    target.style.width = `${canvasWidth / dpr}px`
    target.style.height = `${canvasHeight / dpr}px`
  }

  // A lost WebGL2 context: Canvas 2D draws the same field from now on, at
  // once, so the canvas is never left blank.
  function fallBackToCanvas2D() {
    if (disposed || renderer.kind === 'canvas2d') return
    renderer.dispose()
    renderer = createRenderer('canvas2d', () => {})
    if (canvasWidth === 0) return
    placeCanvas()
    prepare()
    draw(!host.isRunning())
  }

  // The canvas is the box plus room on every side for bolts. Sideways the
  // room stops at the viewport edge: past it, the canvas would widen the page
  // (no ancestor clips horizontal overflow).
  const rebuild = (
    rect: DOMRect,
    w: number,
    h: number,
    resample: boolean,
  ): 'ready' | 'unchanged' | 'empty' => {
    const side = Math.round((RIG_SIDE_ROOM * h) / RIG_TUNED_BOX_HEIGHT)
    const viewportWidth = document.documentElement.clientWidth
    roomFor = { left: rect.left, right: rect.right, viewportWidth }
    const left = Math.min(side, Math.max(0, Math.floor(rect.left * dpr)))
    const right = Math.min(side, Math.max(0, Math.floor((viewportWidth - rect.right) * dpr)))
    const top = Math.round(Math.max(h * RIG_VERTICAL_ROOM, tuning.strikeOriginAbove * dpr))
    const bottom = Math.round(h * RIG_VERTICAL_ROOM)
    const nextWidth = w + left + right
    const nextHeight = h + top + bottom
    const boxUnchanged = !!field && field.width === w && field.height === h
    if (
      !resample &&
      boxUnchanged &&
      canvasWidth === nextWidth &&
      canvasHeight === nextHeight &&
      offsetX === left &&
      offsetY === top
    ) {
      return 'unchanged'
    }
    canvasWidth = nextWidth
    canvasHeight = nextHeight
    offsetX = left
    offsetY = top
    placeCanvas()
    // Only the room changed (the box moved in the viewport): the field
    // carries on in the resized canvas.
    if (!resample && boxUnchanged) return 'ready'
    const points = host.sampleInk(w, h)
    if (points.length === 0) return 'empty'
    const previous = field
    field = createRigField({ points, width: w, height: h, pxPerCss: dpr, tuning })
    if (previous) carryRigClock(previous, field)
    prepare()
    return 'ready'
  }

  // The box moved in the viewport, or the viewport changed width, since the
  // room was sized.
  const rebuildIfRoomStale = () => {
    const rect = container.getBoundingClientRect()
    const stale =
      rect.left !== roomFor.left ||
      rect.right !== roomFor.right ||
      document.documentElement.clientWidth !== roomFor.viewportWidth
    if (stale && host.remeasure() === 'ready') dirty = true
  }

  // Every cell home and cold, the loop stopped, the resting frame drawn.
  const settleAtRest = (atRest: RigField) => {
    host.stopLoop()
    restRigField(atRest)
    draw(true)
    // After the stop: a still rig's rise draws on frames of its own.
    continueRise()
  }

  return {
    hasField: () => field !== null,
    rebuild,
    arrive(shown, firstPaint) {
      // The chase plays once per tab, fresh loads included: over a frame
      // already on screen that the rig did not draw (the loading frame, the
      // server's text), it runs over the lit cells instead of rising from
      // faint ones. A re-run over its own frame plays none.
      if (!field || shown === 'rig') return
      const fresh = firstPaint && shown === 'nothing'
      if (!selfStill() && !settleIntroPlayed()) {
        startChase(field, fresh ? 'faint' : 'lit')
        chaseUnrecorded = true
      }
      // That frame has no halo and no breath: they rise instead of appearing
      // at once. Light and still, the two frames are the same.
      if (!fresh && (palette.isDark || !selfStill())) riseStart = performance.now()
    },
    draw,
    continueRise,
    needsFrames(pointerActive) {
      if (reduced) return false
      if (!paused) return true
      return pointerActive || (field !== null && !rigFieldIsQuiet(field))
    },
    loopStarted() {
      lastFrameAt = null
    },
    frame(now, pointer, reach) {
      if (!field) return
      // Recorded by the chase's first frame, as settle's intro is.
      if (chaseUnrecorded) {
        chaseUnrecorded = false
        recordSettleIntroPlayed()
      }
      // Only the breath moving: frames at the rest rate. A strike, the
      // pointer, a change to draw or a takeover rise take the display's.
      if (
        restQuiet &&
        lastFrameAt !== null &&
        riseStart === null &&
        !dirty &&
        !pointer.active &&
        field.bolts.length === 0 &&
        now - lastFrameAt <
          1000 / Math.max(MIN_REST_FRAME_RATE, tuning.restFrameRate) - REST_FRAME_SLACK_MS
      ) {
        return
      }
      // The first frame after a (re)start advances nothing, so a pause is
      // never billed to a strike or the chase.
      const elapsed = lastFrameAt === null ? 0 : now - lastFrameAt
      lastFrameAt = now
      // Resizing the canvas clears it.
      rebuildIfRoomStale()
      const active = activeTuning()
      stepRigField(field, elapsed, active, { ...pointer, reach }, { timedStrikes: !paused })
      restQuiet = rigFieldIsQuiet(field)
      // Paused, the loop runs only while the pointer or a strike moves
      // something; once the field is quiet it stops on the resting frame.
      if (paused && restQuiet && !pointer.active) {
        settleAtRest(field)
        return
      }
      // With the breath off, a quiet field would redraw the same frame.
      if (dirty || active.breathAmplitude !== 0 || !restQuiet || riseStart !== null) {
        dirty = false
        draw(false)
      }
    },
    strikeAt(x) {
      if (!field || reduced) return
      requestRigStrike(field, tuning, x)
      // A paused field's loop is stopped until something moves.
      host.resume()
    },
    setPalette(next) {
      palette = next
      prepare()
      dirty = true
    },
    setPaused(nowPaused) {
      paused = nowPaused
      if (!field) return
      if (nowPaused) {
        settleAtRest(field)
      } else {
        scheduleNextStrike(field, tuning)
        host.resume()
      }
    },
    strikeNow() {
      if (field && !selfStill()) requestRigStrike(field, tuning)
    },
    readStats: () => ({ cells: field?.cells.length ?? 0, drawMs, renderer: renderer.kind }),
    retune(overrides) {
      const previous = tuning
      tuning = resolveRigTuning(overrides)
      breathless = { ...tuning, breathAmplitude: 0 }
      dirty = true
      // The canvas's top room is sized from the strike origin.
      if (tuning.strikeOriginAbove !== previous.strikeOriginAbove) host.requestResize()
      const [a, b] = tuning.strikeIntervalMs
      const [c, d] = previous.strikeIntervalMs
      const scheduleChanged = tuning.timedStrikes !== previous.timedStrikes || a !== c || b !== d
      if (field && scheduleChanged) scheduleNextStrike(field, tuning)
    },
    dispose() {
      disposed = true
      cancelAnimationFrame(riseRaf)
      renderer.dispose()
    },
  }
}
