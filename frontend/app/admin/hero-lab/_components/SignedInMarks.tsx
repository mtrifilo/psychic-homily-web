'use client'

/**
 * Hero Lab: the production wordmark at the signed-in home's two fixed sizes,
 * each in the box the boards draw: the bar mark 306x30 in a 390px
 * phone bar, and the nameplate 1084x100 in the 1088px content column. Both run
 * `motion="settle"`; "Replay intro" forgets this tab's played intro (it plays
 * once per tab session) and remounts them. The presets' values are
 * recorded on WORDMARK_PRESETS. The control bar's reduced-motion toggle does
 * not reach these (the component reads the OS setting only). Below them, the
 * nameplate in `motion="rig"` in both renderers, with its tuning knobs and a
 * fresh-load simulation (NameplateRig).
 */

import { createRef, useEffect, useMemo, useState } from 'react'
import { Search } from 'lucide-react'
import { cn } from '@/lib/utils'
import { loadRigEngine } from '@/features/home/components/scrying-grid/loadRigEngine'
import type { RigEngine } from '@/features/home/components/scrying-grid/rigEngine'
import { RigLabOverridesContext } from '@/features/home/components/scrying-grid/rigLabOverrides'
import type { RigRendererKind } from '@/features/home/components/scrying-grid/rigRenderer'
import {
  DISPLAY_FRAME_RATE,
  RIG_TUNING,
  type RigTuning,
} from '@/features/home/components/scrying-grid/rigTuning'
import {
  forgetSettleIntroPlayed,
  ScryingGridWordmark,
  SETTLE_INTRO_PLAYED_KEY,
  type WordmarkRigHandle,
} from '@/features/home/components/scrying-grid/ScryingGridWordmark'
import {
  WORDMARK_ONE_LINE,
  WORDMARK_PRESETS,
} from '@/features/home/components/scrying-grid/wordmarkPresets'

function presetCaption(name: keyof typeof WORDMARK_PRESETS): string {
  const preset = WORDMARK_PRESETS[name]
  return `gapFactor ${preset.gapFactor} · bloom ${preset.bloom ? 'on (dark)' : 'off'}`
}

export function SignedInMarks() {
  const [run, setRun] = useState(0)

  return (
    <section id="signed-in-marks" className="scroll-mt-28 border-t border-border/60">
      <div className="mx-auto max-w-6xl px-4 pt-8">
        <div className="flex items-baseline justify-between gap-4">
          <div className="flex items-baseline gap-3">
            <span className="font-data text-sm font-bold text-link">A2</span>
            <h2 className="font-display text-xl font-bold text-foreground sm:text-2xl">
              Signed-in home: bar mark and nameplate
            </h2>
          </div>
          <button
            type="button"
            onClick={() => {
              forgetSettleIntroPlayed()
              setRun(count => count + 1)
            }}
            className="rounded-md border border-border bg-card px-3 py-1.5 font-data text-xs text-foreground transition-colors hover:border-primary hover:text-link"
          >
            Replay intro
          </button>
        </div>
        <p className="mt-2 max-w-3xl font-data text-xs leading-relaxed text-muted-foreground">
          One intro then static; hover or tap ignites and settles within a second of leaving.
        </p>

        <h3 className="mt-6 font-data text-xs uppercase text-muted-foreground">
          Bar mark · 306x30 · {presetCaption('bar')}
        </h3>
        <div className="mt-2 flex h-14 w-[390px] max-w-full items-center justify-between border border-border/50 bg-background/95 px-4">
          <ScryingGridWordmark
            key={`bar-${run}`}
            preset="bar"
            lines={WORDMARK_ONE_LINE}
            heading={false}
            motion="settle"
            className="shrink-0"
          />
          <Search className="size-5 text-foreground" aria-hidden />
        </div>

        <h3 className="mt-8 font-data text-xs uppercase text-muted-foreground">
          Nameplate · 1084x100 · {presetCaption('nameplate')}
        </h3>
        <div className="mt-2 overflow-x-auto pb-12">
          <div className="w-[1088px] border border-border/50 py-8">
            <ScryingGridWordmark
              key={`nameplate-${run}`}
              preset="nameplate"
              lines={WORDMARK_ONE_LINE}
              heading={false}
              motion="settle"
              className="mx-auto"
            />
          </div>
        </div>

        <NameplateRig />
      </div>
    </section>
  )
}

const KNOBS: {
  key: 'breathAmplitude' | 'couplingReach' | 'knockStrength' | 'takeoverRiseMs'
  label: string
  min: number
  max: number
  step: number
}[] = [
  { key: 'breathAmplitude', label: 'Breath amplitude', min: 0, max: 0.2, step: 0.005 },
  { key: 'couplingReach', label: 'Coupling reach (px at 100 tall)', min: 0, max: 120, step: 1 },
  { key: 'knockStrength', label: 'Knock strength', min: 0, max: 4, step: 0.1 },
  { key: 'takeoverRiseMs', label: 'Takeover glow rise (ms, 0 is instant)', min: 0, max: 4000, step: 100 },
]

const REST_FRAME_RATES = [
  { rate: 30, label: '30' },
  { rate: 60, label: '60' },
  { rate: DISPLAY_FRAME_RATE, label: 'Display rate' },
] as const

const INTERVAL_SLIDERS = [
  { index: 0, label: 'Strike interval from' },
  { index: 1, label: 'Strike interval to' },
] as const

const LAB_BUTTON_CLASS =
  'rounded-md border border-border bg-card px-3 py-1.5 font-data text-xs text-foreground transition-colors hover:border-primary hover:text-link'

const RIG_SIZES = [
  { label: '1084x100', className: 'mx-auto max-w-full' },
  { label: '608x56, the smallest production size', className: 'mx-auto h-[56px] w-[608px] max-w-full' },
]

const RIG_RENDERERS: { kind: RigRendererKind; label: string }[] = [
  { kind: 'webgl2', label: 'WebGL2' },
  { kind: 'canvas2d', label: 'Canvas 2D' },
]

const RIG_BOXES = RIG_SIZES.flatMap(size =>
  RIG_RENDERERS.map(renderer => ({ ...size, renderer })),
)

function rendererLabel(kind: RigRendererKind): string {
  return RIG_RENDERERS.find(renderer => renderer.kind === kind)?.label ?? kind
}

/** How long a simulated fresh load keeps the loading frame before the engine
 *  lands: a fast connection, a slow one, and slow enough to watch. */
const FRESH_LOAD_DELAYS_MS = [150, 600, 2000, 5000]

interface FreshLoad {
  delayMs: number
  fails: boolean
}

/** The engine after `delayMs`, as a first rig mount in a page waits for it;
 *  or, with `fails`, a load that fails then. One load shared by every rig, so
 *  all of them land in the same task, as they do on a real page; with a load
 *  each, the first to land would take the tab's one chase. */
function delayedEngineLoad({ delayMs, fails }: FreshLoad): () => Promise<RigEngine> {
  let load: Promise<RigEngine> | null = null
  return () => {
    load ??= new Promise<RigEngine>((resolve, reject) => {
      window.setTimeout(() => {
        if (fails) reject(new Error('Hero Lab: simulated engine load failure'))
        else loadRigEngine().then(resolve, reject)
      }, delayMs)
    })
    return load
  }
}

/**
 * The nameplate in `motion="rig"` at its largest (1084x100) and smallest
 * (608x56: a 640px viewport's column) production sizes, each drawn by both
 * renderers (WebGL2, which falls back to Canvas 2D where it cannot run, and
 * Canvas 2D), each under a mock bar whose bottom edge is where a down strike
 * starts (the tuning's `strikeOriginAbove` above the box). The renderer is
 * forced through RigLabOverridesContext, not a prop. "Simulate fresh load"
 * remounts them with the loading frame first and the engine after a chosen
 * delay. Not mounted anywhere a visitor sees. No overflow wrapper: the rig's
 * canvas reaches past its box.
 */
function NameplateRig() {
  const [run, setRun] = useState(0)
  const [paused, setPaused] = useState(false)
  const [tuning, setTuning] = useState<RigTuning>(RIG_TUNING)
  const [handles] = useState(() => RIG_BOXES.map(() => createRef<WordmarkRigHandle>()))
  const [stats, setStats] = useState<ReturnType<WordmarkRigHandle['readStats']>[]>([])
  const [freshLoad, setFreshLoad] = useState<FreshLoad | null>(null)
  const [delayMs, setDelayMs] = useState(FRESH_LOAD_DELAYS_MS[1])
  const [loadFails, setLoadFails] = useState(false)
  const [chaseDue, setChaseDue] = useState(true)
  const loadEngine = useMemo(() => (freshLoad ? delayedEngineLoad(freshLoad) : undefined), [freshLoad])

  useEffect(() => {
    const timer = window.setInterval(() => {
      setStats(
        handles.map(handle => handle.current?.readStats() ?? { cells: 0, drawMs: 0, renderer: null }),
      )
    }, 500)
    return () => window.clearInterval(timer)
  }, [handles])

  const setStrikeInterval = (index: 0 | 1, seconds: number) =>
    setTuning(current => {
      const next: [number, number] = [...current.strikeIntervalMs]
      next[index] = seconds * 1000
      return { ...current, strikeIntervalMs: next }
    })

  const simulateFreshLoad = () => {
    if (chaseDue) forgetSettleIntroPlayed()
    else window.sessionStorage.setItem(SETTLE_INTRO_PLAYED_KEY, '1')
    setFreshLoad({ delayMs, fails: loadFails })
    setRun(count => count + 1)
  }

  return (
    <div className="mt-4 border-t border-border/60 pt-8 pb-24">
      <h3 className="font-data text-xs uppercase text-muted-foreground">
        Nameplate rig (study, not shipped)
      </h3>
      <p className="mt-2 max-w-3xl font-data text-xs leading-relaxed text-muted-foreground">
        A slow breath at rest, a chase on arrival, and a strike every few seconds that lights and
        knocks the cells it passes. Click the wordmark to strike down at that point. Defaults are
        the approved values; the rest rate and the takeover rise are proposals. Replay arrival also
        forgets the bar mark and nameplate intro above.
      </p>

      <div className="mt-4 flex flex-wrap items-center gap-2">
        <button
          type="button"
          className={LAB_BUTTON_CLASS}
          onClick={() => {
            forgetSettleIntroPlayed()
            setFreshLoad(null)
            setRun(count => count + 1)
          }}
        >
          Replay arrival
        </button>
        <button
          type="button"
          className={LAB_BUTTON_CLASS}
          onClick={() => {
            for (const handle of handles) handle.current?.strikeNow()
          }}
        >
          Strike now
        </button>
        <button
          type="button"
          aria-pressed={!paused}
          className={LAB_BUTTON_CLASS}
          onClick={() => setPaused(value => !value)}
        >
          Lights: {paused ? 'still' : 'on'}
        </button>
        <button type="button" className={LAB_BUTTON_CLASS} onClick={() => setTuning(RIG_TUNING)}>
          Approved values
        </button>
      </div>

      <div className="mt-4 flex flex-wrap items-center gap-x-4 gap-y-2 font-data text-xs text-foreground">
        <button type="button" className={LAB_BUTTON_CLASS} onClick={simulateFreshLoad}>
          Simulate fresh load
        </button>
        <label className="flex items-center gap-2">
          <span>Engine lands after</span>
          <select
            value={delayMs}
            onChange={event => setDelayMs(Number(event.target.value))}
            className="rounded-md border border-border bg-card px-2 py-1 text-xs"
          >
            {FRESH_LOAD_DELAYS_MS.map(ms => (
              <option key={ms} value={ms}>
                {ms} ms
              </option>
            ))}
          </select>
        </label>
        <label className="flex items-center gap-2">
          <input
            type="checkbox"
            checked={chaseDue}
            onChange={event => setChaseDue(event.target.checked)}
            className="accent-primary"
          />
          <span>Chase due (this tab has not played it)</span>
        </label>
        <label className="flex items-center gap-2">
          <input
            type="checkbox"
            checked={loadFails}
            onChange={event => setLoadFails(event.target.checked)}
            className="accent-primary"
          />
          <span>Load fails</span>
        </label>
      </div>
      <p className="mt-2 max-w-3xl font-data text-xs leading-relaxed text-muted-foreground">
        Fresh load: each rig shows the loading frame, then takes over when the engine lands. With
        Lights still, or reduced motion on in the OS, no chase is due and only the dark halo rises.
      </p>

      <div
        role="group"
        aria-label="Frames per second at rest"
        className="mt-4 flex flex-wrap items-center gap-2 font-data text-xs text-foreground"
      >
        <span>Frames per second at rest:</span>
        {REST_FRAME_RATES.map(({ rate, label }) => (
          <button
            key={label}
            type="button"
            aria-pressed={tuning.restFrameRate === rate}
            className={cn(LAB_BUTTON_CLASS, tuning.restFrameRate === rate && 'border-primary text-link')}
            onClick={() => setTuning(current => ({ ...current, restFrameRate: rate }))}
          >
            {label}
          </button>
        ))}
      </div>

      <div className="mt-4 grid max-w-3xl gap-x-8 gap-y-2 font-data text-xs text-foreground sm:grid-cols-2">
        {KNOBS.map(knob => (
          <label key={knob.key} className="flex items-center justify-between gap-3">
            <span>
              {knob.label}: {tuning[knob.key]}
            </span>
            <input
              type="range"
              min={knob.min}
              max={knob.max}
              step={knob.step}
              value={tuning[knob.key]}
              onChange={event =>
                setTuning(current => ({ ...current, [knob.key]: Number(event.target.value) }))
              }
              className="w-40 accent-primary"
            />
          </label>
        ))}
        {INTERVAL_SLIDERS.map(({ index, label }) => (
          <label key={label} className="flex items-center justify-between gap-3">
            <span>
              {label}: {tuning.strikeIntervalMs[index] / 1000} s
            </span>
            <input
              type="range"
              min={1}
              max={30}
              step={0.5}
              value={tuning.strikeIntervalMs[index] / 1000}
              onChange={event => setStrikeInterval(index, Number(event.target.value))}
              className="w-40 accent-primary"
            />
          </label>
        ))}
      </div>

      {RIG_BOXES.map((box, index) => {
        const stat = stats[index]
        const label = `Rig · ${box.label} · ${box.renderer.label}`
        return (
          <div key={label} className="mt-8" data-rig-box={`${box.label.split(',')[0]}-${box.renderer.kind}`}>
            <h4 className="font-data text-xs uppercase text-muted-foreground">
              {label}
              {stat && stat.cells > 0 && stat.renderer
                ? ` · ${stat.cells.toLocaleString()} cells · draw ${stat.drawMs.toFixed(2)} ms · drawn by ${rendererLabel(stat.renderer)}`
                : ''}
            </h4>
            {/* The mock bar: its bottom edge is where a down strike starts. */}
            <div
              aria-hidden
              className="mt-2 h-14 w-full border-b border-border bg-background/95"
              style={{ marginBottom: tuning.strikeOriginAbove }}
            />
            <RigLabOverridesContext.Provider value={{ renderer: box.renderer.kind, loadEngine }}>
              <ScryingGridWordmark
                key={`rig-${label}-${run}`}
                rigRef={handles[index]}
                preset="nameplate"
                lines={WORDMARK_ONE_LINE}
                heading={false}
                motion="rig"
                paused={paused}
                rigTuning={tuning}
                className={box.className}
              />
            </RigLabOverridesContext.Provider>
          </div>
        )
      })}
    </div>
  )
}
