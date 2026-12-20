'use client'

/**
 * Scrying Grid hero wordmark (PSY-1137).
 *
 * Renders "PSYCHIC HOMILY" as a field of light-cells that shimmer at rest and
 * ignite + lean toward the cursor — the Andi Watson "fill in the gaps" model
 * (see docs/features/hero-wordmark-animation.md). This is the Canvas2D
 * implementation reviewed + approved on /admin/hero-lab, promoted to production:
 * same sampling, physics, and draw, wrapped with the production concerns below.
 *
 * Progressive enhancement + a11y: the text "Psychic Homily" is always in the
 * DOM. With `heading` (the default) it is a real <h1>: the SSR paint (the LCP
 * element), the no-JS fallback, and in the a11y tree + DOM (SEO) after the
 * canvas takes over. Without it the container is an image named "Psychic
 * Homily", for a page whose h1 is elsewhere. On prefers-reduced-motion the
 * field is drawn once, static, with no animation or pointer reaction.
 */

import {
  Fragment,
  useContext,
  useEffect,
  useImperativeHandle,
  useLayoutEffect,
  useRef,
  useState,
  type Ref,
} from 'react'
import { useHydrated } from '@/lib/hooks/common/useHydrated'
import { useReducedMotion } from '@/lib/hooks/common/useReducedMotion'
import { cn } from '@/lib/utils'
import { loadedRigEngine, loadRigEngine } from './loadRigEngine'
import type { RigControl, RigDriver, RigShown } from './rigDriver'
import type { RigEngine } from './rigEngine'
import { RigLabOverridesContext } from './rigLabOverrides'
import type { RigRendererKind } from './rigRenderer'
import type { RigTuning } from './rigTuning'
import {
  isWordmarkFontReady,
  loadWordmarkFont,
  readWordmarkColors,
  resolveFontFamily,
  rgba,
  sampleWordmark,
} from './sampleWordmark'
import { recordSettleIntroPlayed, settleIntroPlayed } from './wordmarkIntroRecord'
import { HOT, REST_BRIGHTNESS, smoothstep } from './wordmarkLook'
import { WORDMARK_PRESETS, type WordmarkPresetName } from './wordmarkPresets'

export {
  forgetSettleIntroPlayed,
  recordSettleIntroPlayed,
  SETTLE_INTRO_PLAYED_KEY,
} from './wordmarkIntroRecord'

const DEFAULT_LINES: readonly string[] = ['PSYCHIC', 'HOMILY']
const REDUCED_MOTION_QUERY = '(prefers-reduced-motion: reduce)'
const ACCESSIBLE_NAME = 'Psychic Homily'

/** Below this many CSS px either way the container has no box to draw in
 *  (display:none at this breakpoint). */
const MIN_BOX_PX = 8

/** What Hero Lab drives on a `rig` field. */
export interface WordmarkRigHandle {
  /** Fires one strike now, as the timer would. Does nothing while still or
   *  within the strike gap (rigField's MIN_STRIKE_GAP_MS). */
  strikeNow(): void
  /** Cells in the field, a smoothed draw time per frame (ms, CPU time of
   *  the draw call) and the drawing layer in use. */
  readStats(): { cells: number; drawMs: number; renderer: RigRendererKind | null }
}

/** `settle`: length of the arrival intro. At most 1.5 s by design, and far
 *  under WCAG 2.2.2's five seconds, so it needs no pause control. */
export const SETTLE_INTRO_MS = 1200
/** `settle`: the longest the loop runs after the pointer leaves before it
 *  snaps to the resting frame and stops. */
export const SETTLE_RELEASE_MS = 1000
/** `settle`: the intro's opening opacity. The field rises from faint cells and
 *  only ever brightens: a fade, never a flash (WCAG 2.3.1; the nameplate is
 *  over the flash-area threshold). */
const INTRO_FLOOR = 0.12

/**
 * How the canvas took over from the text fallback:
 * - `pending`: it has not; the fallback rules.
 * - `instant`: in the mount's layout effect, with no transition. On a
 *   client-side mount the fallback is never painted; at hydration the server
 *   HTML's text is replaced in one frame (no cross-fade over a drawn canvas).
 * - `fade`: after the field waited for the font, by cross-fading the two.
 */
type HandoverMode = 'instant' | 'fade'
type Handover = 'pending' | HandoverMode

// Shared by every preset. The boards set Hanken Grotesk Black; a resting dot
// is about 0.6 x the pitch across (radius = pitch / 4 before the shimmer and
// ignite scaling); the pointer reaches 1.2 x the container height.
const PRESET_FONT_WEIGHT = 900
const PRESET_DOT_PER_PITCH = 0.25
const PRESET_IGNITE_REACH = 1.2
// A preset's container is a size container, and its text fallback is sized
// the way `fillInk` sizes the sampled ink: Hanken Grotesk Black's
// "PSYCHIC HOMILY" ink is 7.944 em wide and 0.733 em tall (measured), and it
// fills 0.98 of the box, so font-size = min(0.98 x W / 7.944, 0.98 x H / 0.733).
// The fallback then reads at the mark's cap height in whatever box it gets.
// Size before leading: tailwind-merge drops a leading-* that precedes a text
// size.
const PRESET_CONTAINER_CLASS = '[container-type:size]'
const PRESET_FALLBACK_CLASS =
  'text-[length:min(12.34cqw,133.7cqh)] whitespace-nowrap font-black leading-none'

const HERO_FALLBACK_CLASS =
  'text-[clamp(3.25rem,12vw,10rem)] font-bold leading-[0.9] tracking-tight'

interface Particle {
  hx: number
  hy: number
  x: number
  y: number
  vx: number
  vy: number
  phase: number
}

export function ScryingGridWordmark({
  className,
  headingId,
  lines = DEFAULT_LINES,
  heading = true,
  motion = 'rest',
  preset,
  gapFactor = preset ? WORDMARK_PRESETS[preset].gapFactor : 6,
  spotlight = 'cells',
  paused = false,
  rigHeld = false,
  rigTuning,
  rigRef,
}: {
  className?: string
  /** id for the rendered <h1> — the owning page sets this when a section labels itself by it. */
  headingId?: string
  /** One entry per line of the wordmark. */
  lines?: readonly string[]
  /** When false no <h1> renders: the container is an image named "Psychic
   *  Homily", for a page whose h1 is elsewhere. */
  heading?: boolean
  /**
   * - `rest` (default): shimmers continuously while on screen.
   * - `settle`: one intro of SETTLE_INTRO_MS per tab session across every
   *   settle mark (SETTLE_INTRO_PLAYED_KEY), played only by a mark without
   *   a heading whose canvas is the first thing its cell shows (a
   *   client-side mount, or a re-show after being hidden); a field that
   *   replaces painted text, and every later field, starts on the resting
   *   frame. Then the loop STOPS on the resting frame. The pointer (hover,
   *   touch) ignites the cells while it is over the field; within
   *   SETTLE_RELEASE_MS of leaving,
   *   the field is back at rest and the loop stops again. Paused off-screen
   *   and in a hidden tab. Nothing restarts on its own.
   * - `rig`: the cells as a lighting rig (rigField.ts): a slow in-place
   *   breath at rest, a left-to-right chase on arrival (gated as `settle`'s
   *   intro is, and sharing its once-per-tab record), and strikes on a timer
   *   that light and knock the cells they pass, then decay (a tuning with
   *   `timedStrikes: false` has no timer). A click or tap
   *   strikes down at that x. The canvas reaches past the box (not past the
   *   viewport) so bolts are not cut off. Runs while on screen in a visible
   *   tab, at a lower rate (RigTuning's `restFrameRate`) while only the
   *   breath moves. `paused` stops what starts by itself (see the prop);
   *   reduced motion gives the static resting frame and ignores the
   *   pointer. Drawn with WebGL2, or Canvas 2D where WebGL2 cannot run or its
   *   context is lost. Its engine (rigEngine.ts) loads on demand, once the
   *   mark has a box (a mark hidden at this breakpoint loads none). Until it
   *   has loaded in the page, or if it fails to, the mark shows `rest`'s
   *   static frame at the box (the same cells, without the rig's dark-mode
   *   halo). The rig takes over from a frame already on screen (that loading
   *   frame, or the server's text) without a jump: a chase that is due plays
   *   over the lit cells, and the halo and the breath rise from nothing over
   *   `takeoverRiseMs`.
   */
  motion?: 'rest' | 'settle' | 'rig'
  /** `rig` only: nothing moves by itself (no breath, no timed strike, no
   *  arrival chase); the resting frame, with the loop stopped. The pointer
   *  still lights the cells it passes and a click still strikes, and once
   *  they have died down the field is still again. */
  paused?: boolean
  /** `rig` only: show the still loading frame, with no loop and no pointer
   *  listeners, and do not let the rig take over until this is false, for a
   *  caller that does not yet know whether the rig may move. The engine
   *  still loads meanwhile. The takeover is then the one from the loading
   *  frame: a due chase plays over the lit cells, or the glow fades in. */
  rigHeld?: boolean
  /** `rig` only: overrides of the approved RIG_TUNING. A change applies
   *  without rebuilding the field; a new strike interval reschedules the
   *  next strike. */
  rigTuning?: Partial<RigTuning>
  /** `rig` only: Hero Lab's handle on the field. */
  rigRef?: Ref<WordmarkRigHandle>
  /** A fixed-size layout (see WORDMARK_PRESETS). The container takes the
   *  preset's box; `className` may cap it (`max-w-*`), and the ink re-fits
   *  the smaller box. */
  preset?: WordmarkPresetName
  /** Sampling pitch in CSS px (× dpr) — smaller = denser dot field, cleaner letterforms. */
  gapFactor?: number
  /**
   * Cursor-glow treatment (dark mode). Production (`HomeHero`) uses `cells`;
   * `pool`/`oversized` exist for the /admin/hero-lab comparison:
   * - `cells`     — no pool; only the dots ignite/lean (the chosen production mode).
   * - `pool`      — radial pool drawn on the wordmark canvas (clips at canvas edges).
   * - `oversized` — same pool, but the wordmark is inset so the pool fits over the letters.
   */
  spotlight?: 'pool' | 'oversized' | 'cells'
}) {
  const containerRef = useRef<HTMLDivElement>(null)
  const canvasRef = useRef<HTMLCanvasElement>(null)
  const [handover, setHandover] = useState<Handover>('pending')
  const enhanced = handover !== 'pending'
  // Enhancement failed: the text fallback is shown whatever `heading` says.
  const [failed, setFailed] = useState(false)
  // Without a heading the text fallback is the server HTML's paint (see the
  // fallback below); with one it is hidden until needed.
  const fallbackIsFirstPaint = !heading
  // Whether a field built now may start the intro: only while the canvas
  // would be the first thing the cell shows.
  // - False from a hydration mount (useHydrated answers false only in the
  //   hydration render): the server HTML has painted the text.
  // - False once a field has taken the cell.
  // - True again when the instance comes back after being away (an
  //   <Activity> re-show), a fresh arrival.
  // Both changes land in microtasks, after the commit, so an immediate
  // re-run in the same commit (StrictMode's double effect, a dependency
  // change) decides with the answer the cell had, and cancels the away
  // change: a re-run in place never dims a painted field. Limitation: a
  // hydration that React abandons for a client render (a recoverable
  // mismatch) reads as a client mount.
  const hydrated = useHydrated()
  const introMayStart = useRef(hydrated)
  const away = useRef(false)
  const reducedMotion = useReducedMotion()
  // A string, so a caller's inline array literal does not rebuild the field
  // on every render.
  const linesKey = lines.join('\n')
  // A module constant per preset, so its identity is stable across renders.
  const layout = preset ? WORDMARK_PRESETS[preset] : null

  // `rig`: the running loop reads these each frame, so a change reaches it
  // without rebuilding the field. Declared before the field's effect, so its
  // first run reads the current values.
  const pausedRef = useRef(paused)
  // Hero Lab may force a drawing layer, or load the engine its own way.
  const labOverrides = useContext(RigLabOverridesContext)
  const labLoadEngine = labOverrides.loadEngine
  const preferredRenderer = labOverrides.renderer ?? 'webgl2'
  // `rig`: the engine once it has loaded in this page, null until then and in
  // other modes. Read from the loader at render too, so a mount that missed
  // the load (unmounted or hidden while it ran) has the engine when it renders
  // again; the state only makes this mount render when its own load lands.
  const [engineLoaded, setEngineLoaded] = useState<RigEngine | null>(null)
  const rigEngine =
    motion === 'rig' ? (engineLoaded ?? (labLoadEngine ? null : loadedRigEngine())) : null
  const wantsRigEngine = motion === 'rig' && rigEngine === null
  // What the field effect runs as the rig: the engine once loaded and not
  // held. Derived here so the effect re-runs once, when the rig can take
  // over, not again for whichever of the two arrived first.
  const activeRigEngine = rigHeld ? null : rigEngine
  // Requested once the mark has a box: a mark hidden at this breakpoint (the
  // nameplate on a phone) shows no rig, so it loads none.
  useEffect(() => {
    const container = containerRef.current
    if (!wantsRigEngine || !container) return
    let live = true
    const load = () =>
      (labLoadEngine ?? loadRigEngine)().then(
        engine => {
          if (live) setEngineLoaded(engine)
        },
        // A failed load leaves the frame drawn while it loaded; nothing
        // reaches the page.
        error => {
          if (process.env.NODE_ENV !== 'production') console.error(error)
        },
      )
    const hasBox = () => {
      const { width, height } = container.getBoundingClientRect()
      return width >= MIN_BOX_PX && height >= MIN_BOX_PX
    }
    let boxWatch: ResizeObserver | null = null
    if (hasBox()) load()
    else {
      boxWatch = new ResizeObserver(() => {
        if (!hasBox()) return
        boxWatch?.disconnect()
        load()
      })
      boxWatch.observe(container)
    }
    return () => {
      live = false
      boxWatch?.disconnect()
    }
  }, [wantsRigEngine, labLoadEngine])
  // `rig`: what this mark's canvas last showed, across runs of the field's
  // effect. The rig takes over from a frame it did not draw without a jump
  // (RigDriver.arrive, in rigDriver.ts).
  const rigShown = useRef<RigShown>('nothing')
  // `rig`: where a WebGL2 renderer's canvas goes. React renders it empty.
  const glSlotRef = useRef<HTMLSpanElement>(null)
  const rigTuningRef = useRef(rigTuning)
  const rigControl = useRef<RigControl | null>(null)
  useLayoutEffect(() => {
    rigTuningRef.current = rigTuning
    rigControl.current?.retune(rigTuning)
  }, [rigTuning])
  useLayoutEffect(() => {
    pausedRef.current = paused
    rigControl.current?.setPaused(paused)
  }, [paused])
  useImperativeHandle(
    rigRef,
    () => ({
      strikeNow: () => rigControl.current?.strikeNow(),
      readStats: () =>
        rigControl.current?.readStats() ?? { cells: 0, drawMs: 0, renderer: null },
    }),
    [],
  )

  // A layout effect, so a field that can draw at mount draws before the
  // browser paints the mount (see begin below).
  useLayoutEffect(() => {
    away.current = false
    const container = containerRef.current
    const canvas = canvasRef.current
    if (!container || !canvas) return
    const ctx = canvas.getContext('2d')
    if (!ctx) return

    const dpr = Math.min(window.devicePixelRatio || 1, 2)
    // The live query as well as the hook: during hydration the hook still
    // answers its server value (false), and this effect runs once with it.
    const reduced =
      reducedMotion || window.matchMedia(REDUCED_MOTION_QUERY).matches
    const settle = motion === 'settle'
    const rig = activeRigEngine
    // `rig` before its engine has loaded, or while held, draws `rest`'s
    // static frame through the shared path below. The effect runs again as
    // the rig once the engine arrives and the hold ends.
    const rigPending = motion === 'rig' && rig === null
    // Fixed for this run: no loop and no pointer listeners. `paused` is not
    // here: it changes without a re-run, and reaches the rig's driver live.
    const still = reduced || rigPending
    // Frames only on screen and in a visible tab; `rest` is gated by the
    // IntersectionObserver alone.
    const gated = settle || rig !== null
    // The rig draws its own glow (rigRender).
    const bloomOn = !rig && (layout ? layout.bloom : true)
    // The pitch actually sampled, so a gapFactor override keeps the ratio.
    const baseDot = layout
      ? gapFactor * PRESET_DOT_PER_PITCH * dpr
      : Math.max(1.1, 1.35 * dpr)
    const pointer = { x: 0, y: 0, active: false }
    // settle state. The intro's clock advances by frame timestamps, so a
    // pause (off-screen, hidden tab) resumes it where it stopped. It starts
    // finished: only begin() starts an intro (see there).
    let introElapsed = SETTLE_INTRO_MS
    let lastFrameAt: number | null = null
    let releasing = false
    let releaseStart: number | null = null
    let inView = true
    let particles: Particle[] = []
    let { foreground: fg, primary, isDark } = readWordmarkColors()
    let radius = 1
    let running = false
    let raf = 0
    let resizeRaf = 0
    let disposed = false
    const lines = linesKey.split('\n')
    const fontFamily = resolveFontFamily()
    const fontWeight = layout ? PRESET_FONT_WEIGHT : undefined
    // A handover never changes once made: the first one is the one painted.
    const handOver = (mode: HandoverMode) =>
      setHandover(current => (current === 'pending' ? mode : current))
    // A field has taken the cell (see introMayStart).
    const fieldTookCell = () =>
      queueMicrotask(() => {
        introMayStart.current = false
      })
    // Lands in a microtask, as introMayStart's changes do, and only from a run
    // still mounted: a re-run in the same task (StrictMode's double effect
    // when React runs it with the commit) decides with what the cell had
    // shown before it, not with a frame drawn by a run torn down before any
    // paint. A re-run React schedules as a later task sees this run's record.
    let shownQueued: 'other-frame' | 'rig' | null = null
    const recordRigShown = (shown: 'other-frame' | 'rig') => {
      if (shownQueued === shown) return
      shownQueued = shown
      queueMicrotask(() => {
        if (!disposed) rigShown.current = shown
      })
    }
    // Pre-rendered grain tile to break gradient banding + add organic texture
    // (the trick behind the Vercel-style glow — noise composited over the pool).
    // Only the pool modes read it.
    const noiseTile = document.createElement('canvas')
    noiseTile.width = 96
    noiseTile.height = 96
    const noiseCtx = spotlight === 'cells' ? null : noiseTile.getContext('2d')
    if (noiseCtx) {
      const grain = noiseCtx.createImageData(96, 96)
      for (let i = 0; i < grain.data.length; i += 4) {
        const v = 110 + Math.floor(Math.random() * 145)
        grain.data[i] = v
        grain.data[i + 1] = v
        grain.data[i + 2] = v
        grain.data[i + 3] = 255
      }
      noiseCtx.putImageData(grain, 0, 0)
    }
    // Offscreen for the HDR-style bloom pass (downscale → bright-pass → additive
    // blurred upscale). Sized to a fraction of the scene in rebuild().
    const bloomCanvas = bloomOn ? document.createElement('canvas') : null
    const bloomCtx = bloomCanvas?.getContext('2d') ?? null
    const supportsFilter = !!bloomCtx && 'filter' in bloomCtx

    // rig: the driver owns the field, its drawing layer and the canvas's room
    // past the box (rigDriver.ts, in the engine chunk); this run drives it.
    // The host's methods run only after setup, so they may name what is
    // declared below.
    const rigDriver: RigDriver | null = rig
      ? rig.createRigDriver({
          container,
          canvas2d: { canvas, ctx },
          glSlot: glSlotRef.current,
          preferredRenderer,
          dpr,
          baseDot,
          reduced,
          paused: pausedRef.current,
          palette: { foreground: fg, primary, isDark },
          tuning: rigTuningRef.current,
          sampleInk: (w, h) => sampleInk(w, h),
          isRunning: () => running,
          resume: () => resume(),
          stopLoop: () => stopLoop(),
          requestResize: () => onResize(),
          remeasure: () => rebuild(),
          onDrawn: () => recordRigShown('rig'),
        })
      : null
    const hasCells = () => (rigDriver ? rigDriver.hasField() : particles.length > 0)

    const draw = (time: number, isStatic: boolean) => {
      if (rigDriver) {
        rigDriver.draw(isStatic)
        return
      }
      recordRigShown('other-frame')
      const w = canvas.width
      const h = canvas.height
      ctx.clearRect(0, 0, w, h)
      const pt = pointer
      // Dark-mode hover: a layered, grain-textured spotlight over the bulging
      // dots — warm-white hot core → terracotta → soft tail, additive, with a
      // grain pass that kills banding. Tracks the cursor directly (no lag).
      if (isDark && !isStatic && pt.active && spotlight !== 'cells') {
        const sx = pt.x
        const sy = pt.y
        // Pool radius is capped so it stays contained on the large wordmark.
        const sr = Math.min(radius * 1.2, 150 * dpr)
        // Edge feather: the pool is a circle, the canvas is a rectangle, so a
        // pool that overruns an edge gets sliced into a hard straight line. Fade
        // the whole pool to nothing as the cursor approaches any boundary so the
        // cutoff is always soft. (Distance to nearest edge, normalized by sr.)
        const edgeFade = Math.max(0, Math.min(1, Math.min(sx, sy, w - sx, h - sy) / sr))
        if (edgeFade > 0.002) {
          ctx.globalCompositeOperation = 'lighter'
          const halo = ctx.createRadialGradient(sx, sy, 0, sx, sy, sr)
          halo.addColorStop(0, rgba(primary, 0.13 * edgeFade))
          halo.addColorStop(0.3, rgba(primary, 0.06 * edgeFade))
          halo.addColorStop(0.65, rgba(primary, 0.02 * edgeFade))
          halo.addColorStop(1, rgba(primary, 0))
          ctx.fillStyle = halo
          ctx.beginPath()
          ctx.arc(sx, sy, sr, 0, Math.PI * 2)
          ctx.fill()
          const cr = sr * 0.42
          const core = ctx.createRadialGradient(sx, sy, 0, sx, sy, cr)
          core.addColorStop(0, rgba(HOT, 0.24 * edgeFade))
          core.addColorStop(0.4, rgba(primary, 0.12 * edgeFade))
          core.addColorStop(1, rgba(primary, 0))
          ctx.fillStyle = core
          ctx.beginPath()
          ctx.arc(sx, sy, cr, 0, Math.PI * 2)
          ctx.fill()
          // Grain pass — source-atop textures only the lit pool (not the empty
          // background), breaking the radial-gradient banding.
          if (noiseCtx) {
            const pattern = ctx.createPattern(noiseTile, 'repeat')
            if (pattern) {
              ctx.globalCompositeOperation = 'source-atop'
              ctx.globalAlpha = 0.07
              ctx.fillStyle = pattern
              ctx.fillRect(sx - sr, sy - sr, sr * 2, sr * 2)
              ctx.globalAlpha = 1
            }
          }
          ctx.globalCompositeOperation = 'source-over'
        }
      }
      // settle: the intro rises from INTRO_FLOOR to full opacity over its
      // first 60% while the shimmer converges on the resting value, so its
      // last frame IS the resting frame and stopping changes no pixel.
      const introT = introElapsed / SETTLE_INTRO_MS
      const reveal = settle ? INTRO_FLOOR + (1 - INTRO_FLOOR) * smoothstep(0, 0.6, introT) : 1
      const settleMix = settle ? smoothstep(0.35, 1, introT) : 0
      for (let i = 0; i < particles.length; i++) {
        const p = particles[i]
        let shimmer = REST_BRIGHTNESS
        if (!isStatic && settleMix < 1) {
          const live = 0.45 + 0.4 * Math.sin(time * 0.0016 + p.phase)
          shimmer = live + (REST_BRIGHTNESS - live) * settleMix
        }
        let ignite = 0
        if (!isStatic && pt.active) {
          const dx = pt.x - p.hx
          const dy = pt.y - p.hy
          const d = Math.hypot(dx, dy)
          if (d < radius) {
            ignite = 1 - d / radius
            p.vx += dx * ignite * 0.0012
            p.vy += dy * ignite * 0.0012
          }
        }
        if (!isStatic) {
          p.vx += (p.hx - p.x) * 0.02
          p.vy += (p.hy - p.y) * 0.02
          p.vx *= 0.86
          p.vy *= 0.86
          p.x += p.vx
          p.y += p.vy
        } else {
          p.x = p.hx
          p.y = p.hy
        }
        const bright = Math.max(0, Math.min(1, shimmer + ignite * 0.8))
        // Inline the fg→primary lerp + rgba — avoids a per-particle array
        // allocation (and helper call) in this hot loop (~N particles × 60fps).
        const cr = Math.round(fg[0] + (primary[0] - fg[0]) * ignite)
        const cg = Math.round(fg[1] + (primary[1] - fg[1]) * ignite)
        const cb = Math.round(fg[2] + (primary[2] - fg[2]) * ignite)
        const alpha = (isDark ? 0.32 + 0.68 * bright : 0.5 + 0.5 * bright) * reveal
        const r = baseDot * (0.7 + 0.7 * bright) * (1 + ignite * 0.6)
        ctx.fillStyle = `rgba(${cr}, ${cg}, ${cb}, ${alpha})`
        ctx.beginPath()
        ctx.arc(p.x, p.y, r, 0, Math.PI * 2)
        ctx.fill()
      }

      // Subtle halo: downscale the scene, square it for a cheap bright-pass, then
      // additively draw it back blurred — each lit dot gets a soft glow without
      // the heavy bloom washing out the letterforms. Dark mode only (light mode
      // would wash out). Tuned restrained per the chosen "subtle halo" direction.
      // In settle mode the resting frame is the designed frame, halo included.
      if (isDark && (settle || !isStatic) && supportsFilter && bloomCanvas && bloomCtx && bloomCanvas.width > 1) {
        const bw = bloomCanvas.width
        const bh = bloomCanvas.height
        bloomCtx.globalCompositeOperation = 'source-over'
        bloomCtx.clearRect(0, 0, bw, bh)
        bloomCtx.drawImage(canvas, 0, 0, bw, bh)
        bloomCtx.globalCompositeOperation = 'multiply'
        bloomCtx.drawImage(bloomCanvas, 0, 0)
        bloomCtx.globalCompositeOperation = 'source-over'
        ctx.save()
        ctx.globalCompositeOperation = 'lighter'
        ctx.globalAlpha = 0.32
        ctx.filter = `blur(${Math.round(4 * dpr)}px)`
        ctx.drawImage(bloomCanvas, 0, 0, bw, bh, 0, 0, canvas.width, canvas.height)
        ctx.restore()
      }
    }

    // The box's ink as points, device px; sets the pointer's reach to match.
    const sampleInk = (w: number, h: number) => {
      radius = layout ? h * PRESET_IGNITE_REACH : Math.min(w, h) * 0.3
      return sampleWordmark(w, h, {
        lines,
        fontFamily,
        gapDev: Math.round(gapFactor * dpr),
        // Oversized: inset the wordmark so the pool has room to fully fade
        // inside the canvas instead of getting sliced at the edge.
        padScale: spotlight === 'oversized' ? 0.6 : 1,
        fillInk: !!layout,
        fontWeight,
      })
    }

    // 'no-box': the container has no size yet (display:none at this
    // breakpoint); the ResizeObserver builds the field once it has one.
    // 'empty': it has a size and the text sampled to nothing.
    // 'unchanged' (unless `resample`): the field is already built at this size.
    const rebuild = (resample = false): 'ready' | 'unchanged' | 'no-box' | 'empty' => {
      const rect = container.getBoundingClientRect()
      if (rect.width < MIN_BOX_PX || rect.height < MIN_BOX_PX) return 'no-box'
      const w = Math.round(rect.width * dpr)
      const h = Math.round(rect.height * dpr)
      if (rigDriver) return rigDriver.rebuild(rect, w, h, resample)
      // Assigning a canvas's size clears its bitmap even when the size is the
      // same, which would blank a running field until its next frame.
      if (!resample && particles.length > 0 && canvas.width === w && canvas.height === h) {
        return 'unchanged'
      }
      canvas.width = w
      canvas.height = h
      canvas.style.width = `${rect.width}px`
      canvas.style.height = `${rect.height}px`
      if (bloomCanvas) {
        bloomCanvas.width = Math.max(1, Math.round(w / 3))
        bloomCanvas.height = Math.max(1, Math.round(h / 3))
      }
      const points = sampleInk(w, h)
      if (points.length === 0) return 'empty'
      particles = points.map((p) => ({
        hx: p.x,
        hy: p.y,
        x: p.x,
        y: p.y,
        vx: 0,
        vy: 0,
        phase: Math.random() * Math.PI * 2,
      }))
      return 'ready'
    }

    // settle: every particle home and still, so the static frame is the one
    // the next animated frame would have drawn.
    const isAtRest = () => {
      for (let i = 0; i < particles.length; i++) {
        const p = particles[i]
        if (Math.abs(p.x - p.hx) > 0.1 || Math.abs(p.y - p.hy) > 0.1) return false
        if (Math.abs(p.vx) > 0.05 || Math.abs(p.vy) > 0.05) return false
      }
      return true
    }
    const needsFrames = () =>
      rigDriver
        ? rigDriver.needsFrames(pointer.active)
        : !settle || introElapsed < SETTLE_INTRO_MS || pointer.active || releasing

    const frame = (now: number) => {
      if (disposed || !running) return
      if (rigDriver) {
        rigDriver.frame(now, pointer, radius)
        // The driver may have stopped the loop (a paused field gone quiet).
        if (running) raf = requestAnimationFrame(frame)
        return
      }
      if (settle) {
        // Recorded by the intro's first frame, not when the loop starts: a
        // mount torn down before its first frame (StrictMode's double mount)
        // showed no intro.
        if (introElapsed === 0 && lastFrameAt === null) recordSettleIntroPlayed()
        // The first frame after a (re)start adds no time, so a pause is never
        // billed to the intro.
        introElapsed = Math.min(
          SETTLE_INTRO_MS,
          introElapsed + (lastFrameAt === null ? 0 : now - lastFrameAt),
        )
        lastFrameAt = now
        if (releasing && !pointer.active) {
          releaseStart ??= now
          if (now - releaseStart >= SETTLE_RELEASE_MS || isAtRest()) releasing = false
        }
        if (!needsFrames()) {
          stopLoop()
          for (const p of particles) {
            p.vx = 0
            p.vy = 0
          }
          draw(now, true)
          return
        }
      }
      draw(now, false)
      raf = requestAnimationFrame(frame)
    }
    const startLoop = () => {
      if (running || disposed || still || !hasCells() || !needsFrames()) return
      running = true
      lastFrameAt = null
      rigDriver?.loopStarted()
      raf = requestAnimationFrame(frame)
    }
    const stopLoop = () => {
      running = false
      cancelAnimationFrame(raf)
    }
    const resume = () => {
      if (!gated || (inView && !document.hidden)) startLoop()
    }

    // Without a heading the observer starts in begin(), so the text stays
    // until a field sampled in the loaded face replaces it. The hero's
    // starts at mount: its fallback is hidden, so an early field in a
    // fallback face (resampled by begin) beats an empty cell.
    const onResize = () => {
      cancelAnimationFrame(resizeRaf)
      resizeRaf = requestAnimationFrame(() => {
        if (disposed) return
        const built = rebuild()
        // A field that mounted with no box gets its first build here, so an
        // empty sample reveals the text as it would in begin(). A field that
        // already drew keeps its last frame.
        if (built === 'empty' && !hasCells()) setFailed(true)
        if (built !== 'ready') return
        handOver('fade')
        fieldTookCell()
        if (!running) {
          draw(0, true)
          if (gated) resume()
        } else if (rigDriver) {
          // Resizing cleared the canvas; the loop's next frame may be after
          // this paint.
          draw(0, false)
        }
      })
    }
    const ro = new ResizeObserver(onResize)
    // rig: the canvas's room depends on where the box sits in the viewport,
    // which a window resize can change without resizing the box. Listened to
    // from begin(), once a field sampled in the loaded face exists.
    let windowResizeListened = false

    const begin = (mode: HandoverMode) => {
      if (disposed) return
      ro.observe(container)
      if (rigDriver && !windowResizeListened) {
        windowResizeListened = true
        window.addEventListener('resize', onResize)
      }
      // Resamples a field the hero's observer built before the font loaded.
      const built = rebuild(true)
      if (built === 'no-box') return
      if (built === 'empty') {
        // Canvas couldn't sample: reveal the text.
        setFailed(true)
        return
      }
      handOver(mode)
      // The intro plays only when the canvas is the first thing the cell
      // shows: drawn before the first paint of an arrival. Over text already
      // painted (hydration, a cross-fade after the font, a box that appears
      // later) or a field already shown, a rise from faint cells would read
      // as bright, then dim, then bright; that field starts on the resting
      // frame and leaves the session's intro unplayed.
      const firstPaint = mode === 'instant' && introMayStart.current
      if (settle && firstPaint && !reduced && !settleIntroPlayed()) introElapsed = 0
      // The rig shares the record (see RigDriver.arrive).
      rigDriver?.arrive(rigShown.current, firstPaint)
      fieldTookCell()
      resume()
      // The first frame now, running or not, so the canvas is never blank
      // when it is shown.
      draw(running ? performance.now() : 0, !running)
      rigDriver?.continueRise()
    }
    // Without a heading, a mount whose face is already loaded samples and
    // draws here, before the browser paints, and hands over at once: on a
    // client-side mount the fallback is never painted, and at hydration the
    // server HTML's text is replaced in one frame. Otherwise sampling waits
    // for the face, then cross-fades. The hero's fallback is never shown, so
    // it keeps its fade-in.
    const face = { lines, fontFamily, fontWeight }
    const fadeIn = () => begin('fade')
    if (fallbackIsFirstPaint) {
      if (isWordmarkFontReady(face)) begin('instant')
      // The face itself, which loading other fonts does not settle.
      else loadWordmarkFont(face).then(fadeIn, fadeIn)
    } else {
      ro.observe(container)
      if (document.fonts?.ready) document.fonts.ready.then(fadeIn).catch(fadeIn)
      else fadeIn()
    }

    const onMove = (e: PointerEvent) => {
      const rect = container.getBoundingClientRect()
      pointer.x = (e.clientX - rect.left) * dpr
      pointer.y = (e.clientY - rect.top) * dpr
      pointer.active = true
      if (settle) {
        releasing = false
        releaseStart = null
      }
      // A settle field, or a paused rig, has stopped its loop at rest.
      if (settle || rigDriver) resume()
    }
    const onLeave = () => {
      pointer.active = false
      if (settle) {
        releasing = true
        releaseStart = null
      }
    }
    // rig: a click or tap strikes down into the letters at that x.
    const onStrike = (e: MouseEvent) => {
      if (!rigDriver) return
      const rect = container.getBoundingClientRect()
      rigDriver.strikeAt((e.clientX - rect.left) * dpr)
    }
    if (!still) {
      container.addEventListener('pointermove', onMove)
      container.addEventListener('pointerleave', onLeave)
      // A tap ignites without a move; a scroll that takes the touch over
      // cancels it.
      if (settle || rigDriver) {
        container.addEventListener('pointerdown', onMove)
        container.addEventListener('pointercancel', onLeave)
      }
      if (rigDriver) container.addEventListener('click', onStrike)
    }

    // Recolor on theme flip; the running loop picks it up next frame, otherwise redraw.
    const applyColors = () => {
      ;({ foreground: fg, primary, isDark } = readWordmarkColors())
      rigDriver?.setPalette({ foreground: fg, primary, isDark })
      if (!running && hasCells()) draw(0, true)
    }
    const themeObs = new MutationObserver(applyColors)
    themeObs.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] })


    // Pause the loop when the wordmark scrolls out of view.
    const io = new IntersectionObserver(
      ([entry]) => {
        inView = entry.isIntersecting
        if (inView) resume()
        else stopLoop()
      },
      { rootMargin: '120px' },
    )
    io.observe(container)

    const onVisibility = () => (document.hidden ? stopLoop() : resume())
    if (gated) document.addEventListener('visibilitychange', onVisibility)

    rigControl.current = rigDriver

    return () => {
      disposed = true
      // Away until the next run; only a run in a later commit (a re-show)
      // finds the cell newly appearing.
      away.current = true
      queueMicrotask(() => {
        if (!away.current) return
        introMayStart.current = true
        rigShown.current = 'nothing'
      })
      stopLoop()
      cancelAnimationFrame(resizeRaf)
      rigDriver?.dispose()
      container.removeEventListener('pointermove', onMove)
      container.removeEventListener('pointerleave', onLeave)
      container.removeEventListener('pointerdown', onMove)
      container.removeEventListener('pointercancel', onLeave)
      container.removeEventListener('click', onStrike)
      window.removeEventListener('resize', onResize)
      document.removeEventListener('visibilitychange', onVisibility)
      rigControl.current = null
      // rig places the canvas with inline offsets; another mode on the same
      // canvas is positioned by its classes.
      canvas.style.left = ''
      canvas.style.top = ''
      themeObs.disconnect()
      ro.disconnect()
      io.disconnect()
    }
  }, [
    gapFactor,
    spotlight,
    reducedMotion,
    linesKey,
    motion,
    layout,
    fallbackIsFirstPaint,
    activeRigEngine,
    preferredRenderer,
  ])

  // The text fallback. With `heading` (the hero) it is hidden until needed,
  // so the solid-font wordmark never flashes before the canvas. Without it
  // (the bar mark, the nameplate) it is the server HTML's paint, so the brand
  // is never a blank cell before hydration, and it stays until the canvas
  // takes over: at once when the font is ready at mount (hydration on a
  // loaded font, every client-side mount), by a cross-fade when the field
  // waited for the font (a cold load). Revealed on enhancement failure, and
  // for no-JS by the noscript rule below.
  const fallbackVisible = failed || (fallbackIsFirstPaint && !enhanced)
  // No transition on an instant handover: it lands before the first paint,
  // and a transition would animate it from the style forced at mount.
  const fade = handover !== 'instant' && 'transition-opacity duration-700'
  const fallback = (
    <span
      aria-hidden
      data-hero-fallback
      className={cn(
        'block font-display text-foreground',
        fade,
        layout ? PRESET_FALLBACK_CLASS : HERO_FALLBACK_CLASS,
        fallbackVisible ? 'opacity-100' : 'opacity-0'
      )}
    >
      {lines.map((line, index) => (
        <Fragment key={index}>
          {index > 0 && <br />}
          {line}
        </Fragment>
      ))}
    </span>
  )

  return (
    <div
      ref={containerRef}
      role={heading ? undefined : 'img'}
      aria-label={heading ? undefined : ACCESSIBLE_NAME}
      className={cn(
        'relative isolate flex w-full items-center justify-center select-none',
        layout && [PRESET_CONTAINER_CLASS, layout.boxClassName],
        className
      )}
      style={{ touchAction: 'pan-y' }}
    >
      {heading ? (
        <h1 id={headingId} className="m-0 text-center">
          <span className="sr-only">{ACCESSIBLE_NAME}</span>
          {fallback}
        </h1>
      ) : (
        <span className="text-center">{fallback}</span>
      )}
      <canvas
        ref={canvasRef}
        aria-hidden
        className={cn(
          'pointer-events-none absolute',
          // rig: placed and sized past the box by RigDriver.rebuild (at the box
          // while its engine loads); the base styles' `max-width: 100%`
          // would squeeze it back into the box. Zero-sized until built, so
          // an unbuilt canvas takes no room.
          motion === 'rig' ? 'left-0 top-0 h-0 w-0 max-w-none' : 'inset-0 h-full w-full',
          fade,
          enhanced ? 'opacity-100' : 'opacity-0'
        )}
      />
      {/* rig: the WebGL2 renderer's canvas, placed here by the field's
          effect; React renders no children in it. */}
      {motion === 'rig' && (
        <span
          ref={glSlotRef}
          aria-hidden
          className={cn(
            'pointer-events-none absolute left-0 top-0',
            fade,
            enhanced ? 'opacity-100' : 'opacity-0'
          )}
        />
      )}
      {/* No-JS: the canvas never enhances, so reveal the text fallback. */}
      <noscript>
        <style>{`[data-hero-fallback]{opacity:1!important}`}</style>
      </noscript>
    </div>
  )
}
