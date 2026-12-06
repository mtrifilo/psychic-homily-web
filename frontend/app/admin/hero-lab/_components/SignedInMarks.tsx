'use client'

/**
 * Hero Lab: the production wordmark at the signed-in home's two fixed sizes,
 * each in the box the boards draw: the bar mark 306x30 in a 390px
 * phone bar, and the nameplate 1084x100 in the 1088px content column. Both run
 * `motion="settle"`; "Replay intro" forgets this tab's played intro (it plays
 * once per tab session) and remounts them. The presets' values are
 * recorded on WORDMARK_PRESETS. The control bar's reduced-motion toggle does
 * not reach these (the component reads the OS setting only). Below them, the
 * nameplate in `motion="rig"` with its tuning knobs (NameplateRig).
 */

import { useEffect, useRef, useState } from 'react'
import { Search } from 'lucide-react'
import {
  RIG_TUNING,
  type RigTuning,
} from '@/features/home/components/scrying-grid/rigField'
import {
  forgetSettleIntroPlayed,
  ScryingGridWordmark,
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

/** How far above each rig box the mock bar's bottom edge sits, CSS px: where a
 *  down strike starts. The production mount passes the measured distance. */
const LAB_STRIKE_ORIGIN = 40

const KNOBS: {
  key: 'breathAmplitude' | 'couplingReach' | 'knockStrength'
  label: string
  min: number
  max: number
  step: number
}[] = [
  { key: 'breathAmplitude', label: 'Breath amplitude', min: 0, max: 0.2, step: 0.005 },
  { key: 'couplingReach', label: 'Coupling reach (px at 100 tall)', min: 0, max: 120, step: 1 },
  { key: 'knockStrength', label: 'Knock strength', min: 0, max: 4, step: 0.1 },
]

const LAB_BUTTON_CLASS =
  'rounded-md border border-border bg-card px-3 py-1.5 font-data text-xs text-foreground transition-colors hover:border-primary hover:text-link'

/**
 * The nameplate in `motion="rig"` at its largest (1084x100) and smallest
 * (608x56: a 640px viewport's column) production sizes, each under a mock bar
 * whose bottom edge is where a down strike starts. Not mounted anywhere a
 * visitor sees. No overflow wrapper: the rig's canvas reaches past its box.
 */
function NameplateRig() {
  const [run, setRun] = useState(0)
  const [paused, setPaused] = useState(false)
  const [tuning, setTuning] = useState<RigTuning>(RIG_TUNING)
  const large = useRef<WordmarkRigHandle>(null)
  const small = useRef<WordmarkRigHandle>(null)
  const [stats, setStats] = useState<{ cells: number; drawMs: number }[]>([])

  useEffect(() => {
    const timer = window.setInterval(() => {
      setStats(
        [large.current, small.current].map(
          handle => handle?.readStats() ?? { cells: 0, drawMs: 0 },
        ),
      )
    }, 500)
    return () => window.clearInterval(timer)
  }, [])

  const rigTuning = { ...tuning, strikeOriginAbove: LAB_STRIKE_ORIGIN }
  const [minInterval, maxInterval] = tuning.strikeIntervalMs
  const setStrikeInterval = (index: 0 | 1, seconds: number) =>
    setTuning(current => {
      const next: [number, number] = [...current.strikeIntervalMs]
      next[index] = seconds * 1000
      return { ...current, strikeIntervalMs: next }
    })

  const boxes = [
    { label: 'Rig · 1084x100', className: 'mx-auto max-w-full', ref: large },
    {
      label: 'Rig · 608x56, the smallest production size',
      className: 'mx-auto h-[56px] w-[608px] max-w-full',
      ref: small,
    },
  ]

  return (
    <div className="mt-4 border-t border-border/60 pt-8 pb-24">
      <h3 className="font-data text-xs uppercase text-muted-foreground">
        Nameplate rig (study, not shipped)
      </h3>
      <p className="mt-2 max-w-3xl font-data text-xs leading-relaxed text-muted-foreground">
        A slow breath at rest, a chase on arrival, and a strike every few seconds that lights and
        knocks the cells it passes. Click the wordmark to strike down at that point. Defaults are
        the approved values. Replay arrival also forgets the bar mark and nameplate intro above.
      </p>

      <div className="mt-4 flex flex-wrap items-center gap-2">
        <button
          type="button"
          className={LAB_BUTTON_CLASS}
          onClick={() => {
            forgetSettleIntroPlayed()
            setRun(count => count + 1)
          }}
        >
          Replay arrival
        </button>
        <button
          type="button"
          className={LAB_BUTTON_CLASS}
          onClick={() => {
            large.current?.strikeNow()
            small.current?.strikeNow()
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
        <label className="flex items-center justify-between gap-3">
          <span>Strike interval from: {minInterval / 1000} s</span>
          <input
            type="range"
            min={1}
            max={30}
            step={0.5}
            value={minInterval / 1000}
            onChange={event => setStrikeInterval(0, Number(event.target.value))}
            className="w-40 accent-primary"
          />
        </label>
        <label className="flex items-center justify-between gap-3">
          <span>Strike interval to: {maxInterval / 1000} s</span>
          <input
            type="range"
            min={1}
            max={30}
            step={0.5}
            value={maxInterval / 1000}
            onChange={event => setStrikeInterval(1, Number(event.target.value))}
            className="w-40 accent-primary"
          />
        </label>
      </div>

      {boxes.map((box, index) => (
        <div key={box.label} className="mt-8">
          <h4 className="font-data text-xs uppercase text-muted-foreground">
            {box.label}
            {stats[index] && stats[index].cells > 0
              ? ` · ${stats[index].cells.toLocaleString()} cells · draw ${stats[index].drawMs.toFixed(2)} ms`
              : ''}
          </h4>
          {/* The mock bar: its bottom edge is LAB_STRIKE_ORIGIN above the box. */}
          <div
            aria-hidden
            className="mt-2 h-14 w-full border-b border-border bg-background/95"
            style={{ marginBottom: LAB_STRIKE_ORIGIN }}
          />
          <ScryingGridWordmark
            key={`rig-${box.label}-${run}`}
            rigRef={box.ref}
            preset="nameplate"
            lines={WORDMARK_ONE_LINE}
            heading={false}
            motion="rig"
            paused={paused}
            rigTuning={rigTuning}
            className={box.className}
          />
        </div>
      ))}
    </div>
  )
}
