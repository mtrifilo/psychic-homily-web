'use client'

/**
 * Hero Lab: what the wordmark rig could be on the phone bar mark (306x30, the
 * `bar` preset), as candidates the owner runs and chooses from. Each candidate
 * sits in a mock of the phone top bar (TopBar below `sm`: 56px tall, the mark
 * on the left, the 36px search target on the right) that sticks above text
 * scrolling beneath it, because the mark is read that way: sticky, above
 * something being read. Nothing here is mounted outside the lab.
 *
 * A candidate mounts when its bar first comes into view (a rig candidate once
 * the rig engine has loaded too), and forgets the tab's played arrival in the
 * same commit, just before its mark begins. Every settle and rig mark shares
 * that record, so each candidate shows its own arrival however the page was
 * reached and whichever candidates mount together.
 */

import { useEffect, useLayoutEffect, useMemo, useRef, useState, type RefObject } from 'react'
import Link from 'next/link'
import { Pause, Play, Search } from 'lucide-react'
import { useThemeToggle } from '@/components/layout/mode-toggle'
import { useHydrated } from '@/lib/hooks/common/useHydrated'
import { useReducedMotion } from '@/lib/hooks/common/useReducedMotion'
import { cn } from '@/lib/utils'
import { loadRigEngine } from '@/features/home/components/scrying-grid/loadRigEngine'
import { RigLabOverridesContext } from '@/features/home/components/scrying-grid/rigLabOverrides'
import type { RigRendererKind } from '@/features/home/components/scrying-grid/rigRenderer'
import {
  forgetSettleIntroPlayed,
  ScryingGridWordmark,
  type WordmarkRigHandle,
} from '@/features/home/components/scrying-grid/ScryingGridWordmark'
import { WORDMARK_ONE_LINE, WORDMARK_PRESETS } from '@/features/home/components/scrying-grid/wordmarkPresets'
import {
  ARRIVAL_ONLY_STOP_MS,
  BAR_MARK_CANDIDATES,
  BAR_MARK_COST_METHOD,
  BAR_MARK_RESEARCH_RECORD,
  RIG_CANVAS_BELOW_BAR_PX,
  type BarMarkCandidate,
  type BarMarkCandidateId,
} from '../_lib/barMarkCandidates'
import { LAB_BUTTON_CLASS } from '../_lib/constants'
import { presetCaption, RIG_RENDERER_KINDS, RIG_RENDERER_LABELS, rigStatsCaption } from '../_lib/markCaptions'

/** TopBar's phone rule for the mark: the bar's width less its two 16px
 *  paddings (the bar's `px-4`), the 36px search target (`size-9`) and a 16px
 *  gap, 84px in all. Against the mock's width (a container), not the
 *  viewport's, so it holds in a 390px mock at any viewport; the mock has no
 *  side border and no scrollbar so that container is the full 390. With the
 *  pause control in the bar, its 24px button (`size-6`) and the cluster's
 *  12px gap (`gap-3`) come out of the mark too: 120px. */
const MARK_MAX_WIDTH = 'max-w-[calc(100cqw-5.25rem)]'
const MARK_MAX_WIDTH_WITH_PAUSE = 'max-w-[calc(100cqw-7.5rem)]'

/** The wordmark's own loop runs only while its box is within this of the
 *  viewport; arrival-only's stop clock counts the same time. */
const MARK_RUNS_WITHIN = '120px'

const READING_TEXT = [
  'Scroll this text while the mark runs above it. The bar is sticky on the phone home, so the mark stays in view the whole time something below it is being read.',
  'The research behind the nameplate found that motion costs attention most during a reading task, and that motion which travels away from its place distracts more than change that stays in place.',
  'Judge each candidate here, in the hand, at arm\'s length: whether the eye is pulled up from the line being read, how often, and whether it would be welcome on the hundredth visit as well as the first.',
  'The mark in this mock is not a link. On the real bar it is the home link, so a tap on it also goes home.',
  'Reduced motion comes from the device setting. With it on every candidate is still, a tap does not strike, and the pause control is hidden.',
  'Below the bar on the real home page sit the greeting, the library and the shows. This text stands in for them.',
  'Keep scrolling to the end of this block; the bar should stay put above it.',
]

/** The study, as a Hero Lab section or alone on its page. `only` shows one
 *  candidate; `initialRenderer` picks the rig candidates' drawing layer. */
export function BarMarkStudy({
  only,
  initialRenderer = 'webgl2',
  standalone = false,
}: {
  only?: BarMarkCandidateId
  initialRenderer?: RigRendererKind
  standalone?: boolean
}) {
  const [renderer, setRenderer] = useState<RigRendererKind>(initialRenderer)
  // Off by default so every candidate runs at the bar's 306 px; on, the
  // candidates that need a pause control draw it in the bar, at 270 px.
  const [pauseInBar, setPauseInBar] = useState(false)
  const { isDark, toggle: toggleTheme } = useThemeToggle()
  const hydrated = useHydrated()
  // One value for every candidate; only `motion="rig"` marks read it.
  const labOverrides = useMemo(() => ({ renderer }), [renderer])
  const candidates = only
    ? BAR_MARK_CANDIDATES.filter(candidate => candidate.id === only)
    : BAR_MARK_CANDIDATES

  return (
    <section id="bar-mark-study" className="scroll-mt-28 border-t border-border/60">
      <div className="mx-auto max-w-6xl px-4 pt-8 pb-16">
        <div className="flex items-baseline gap-3">
          <span className="font-data text-sm font-bold text-link">A3</span>
          <h2 className="font-display text-xl font-bold text-foreground sm:text-2xl">
            Bar mark on phones (study, not shipped)
          </h2>
        </div>
        <p className="mt-2 max-w-3xl font-data text-xs leading-relaxed text-muted-foreground">
          Candidates for the 306x30 mark in the phone top bar (bar preset, {presetCaption('bar')}), each in a mock
          of the bar at phone width with text to scroll beneath it. Scroll the text while each one
          runs. WCAG 2.2.2 asks for a way to pause, stop or hide moving content that starts
          automatically, lasts more than five seconds and is shown beside other content; content
          that ends within five seconds is outside it. &quot;Research record&quot; below is{' '}
          {BAR_MARK_RESEARCH_RECORD}. Reduced motion here follows the device setting only; the lab&apos;s
          reduced-motion toggle does not reach this study. Nothing clips a rig&apos;s canvas, here or on
          the real bar: it reaches about {RIG_CANVAS_BELOW_BAR_PX} px below the bar, so light near the
          bar&apos;s lower edge draws over the text beneath it. What shows there in these mocks is that
          spill.
        </p>
        <p className="mt-2 max-w-3xl font-data text-xs leading-relaxed text-muted-foreground">
          {BAR_MARK_COST_METHOD} Each rig candidate also shows its live draw time under its mock, so
          on a phone it reads that phone.
        </p>
        <div className="mt-4 flex flex-wrap items-center gap-2 font-data text-xs text-foreground">
          {standalone ? (
            <button type="button" className={LAB_BUTTON_CLASS} onClick={toggleTheme}>
              {/* The server cannot know the stored theme: the hydration render
                  says light, as the server did. */}
              Theme: {hydrated && isDark ? 'dark' : 'light'}
            </button>
          ) : (
            <Link href="/admin/hero-lab/bar-mark" className={LAB_BUTTON_CLASS}>
              Open the study on its own page
            </Link>
          )}
          <ToggleGroup
            label="Rig drawn by"
            options={RIG_RENDERER_KINDS.map(kind => ({
              value: kind,
              // WebGL2 falls back to Canvas 2D where it cannot run.
              label: kind === 'webgl2' ? `${RIG_RENDERER_LABELS[kind]} first` : RIG_RENDERER_LABELS[kind],
            }))}
            value={renderer}
            onChange={setRenderer}
          />
          <ToggleGroup
            label="Pause control"
            options={[
              { value: false, label: 'Not drawn (mark 306)' },
              { value: true, label: 'In the bar (mark 270)' },
            ]}
            value={pauseInBar}
            onChange={setPauseInBar}
          />
        </div>

        <RigLabOverridesContext.Provider value={labOverrides}>
          {candidates.map((candidate, index) => (
            <CandidateMock
              key={candidate.id}
              candidate={candidate}
              label={`A3.${BAR_MARK_CANDIDATES.indexOf(candidate) + 1}`}
              pauseInBar={pauseInBar}
              first={index === 0}
            />
          ))}
        </RigLabOverridesContext.Provider>
      </div>
    </section>
  )
}

function ToggleGroup<T extends string | boolean>({
  label,
  options,
  value,
  onChange,
}: {
  label: string
  options: { value: T; label: string }[]
  value: T
  onChange: (value: T) => void
}) {
  return (
    <div role="group" aria-label={label} className="flex flex-wrap items-center gap-2">
      <span>{label}:</span>
      {options.map(option => (
        <button
          key={String(option.value)}
          type="button"
          aria-pressed={value === option.value}
          className={cn(LAB_BUTTON_CLASS, value === option.value && 'border-primary text-link')}
          onClick={() => onChange(option.value)}
        >
          {option.label}
        </button>
      ))}
    </div>
  )
}

function CandidateMock({
  candidate,
  label,
  pauseInBar,
  first,
}: {
  candidate: BarMarkCandidate
  label: string
  pauseInBar: boolean
  first: boolean
}) {
  const barRef = useRef<HTMLDivElement>(null)
  const markRef = useRef<HTMLDivElement>(null)
  const armed = useArmedOnFirstView(barRef, candidate.motion === 'rig')
  const [run, setRun] = useState(0)
  const [paused, setPaused] = useState(false)
  // arrival-only: a tap while it runs restarts the time to the stop.
  const [taps, setTaps] = useState(0)
  const reducedMotion = useReducedMotion()
  const rigHandle = useRef<WordmarkRigHandle>(null)
  // Under reduced motion nothing moves, so there is nothing to pause.
  const canPause = candidate.pauseControl && !reducedMotion
  const pauseDrawnInBar = canPause && pauseInBar
  const markWidthClass = pauseDrawnInBar ? MARK_MAX_WIDTH_WITH_PAUSE : MARK_MAX_WIDTH

  const stopsAfterArrival = candidate.stopsAfterArrival
  useEffect(() => {
    if (!armed || !stopsAfterArrival || paused) return
    const mark = markRef.current
    if (!mark) return
    return stopAfterRunningFor(mark, ARRIVAL_ONLY_STOP_MS, () => setPaused(true))
  }, [armed, run, taps, stopsAfterArrival, paused])

  const replay = () => {
    setPaused(false)
    setRun(count => count + 1)
  }
  const togglePaused = () => setPaused(value => !value)

  return (
    <div className={cn('pt-10', !first && 'mt-6 border-t border-border/60')} data-bar-candidate={candidate.id}>
      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-2">
        <h3 className="font-display text-lg font-bold text-foreground">
          <span className="mr-2 font-data text-sm text-link">{label}</span>
          {candidate.name}
        </h3>
        <div className="flex flex-wrap gap-2">
          {canPause && !pauseInBar && (
            // The lab's own pause while the sketched control is not drawn. Its
            // label names the action, so it carries no pressed state.
            <button type="button" className={LAB_BUTTON_CLASS} onClick={togglePaused}>
              {paused ? 'Play' : 'Pause'}
            </button>
          )}
          <button type="button" className={LAB_BUTTON_CLASS} onClick={replay}>
            Replay arrival
          </button>
        </div>
      </div>

      <div className="mt-4 grid gap-6 lg:grid-cols-[390px_minmax(0,1fr)]">
        {/* Full bleed below `sm`, so on a phone the mock is the screen's width,
            as the real bar is. From `sm` the frame is outlined, not bordered,
            and its scrollbar hidden, so its inner width stays 390. */}
        <div className="-mx-4 sm:mx-0">
          <div className="relative h-[420px] w-full overflow-x-hidden overflow-y-auto overscroll-contain border-y border-border bg-background [container-type:inline-size] [scrollbar-width:none] sm:w-[390px] sm:border-y-0 sm:outline sm:outline-border [&::-webkit-scrollbar]:hidden">
            <div
              ref={barRef}
              className="sticky top-0 z-10 flex h-[var(--topbar-height)] w-full items-center justify-between border-b border-border/50 bg-background/95 px-4 backdrop-blur-sm supports-[backdrop-filter]:bg-background/60"
            >
              <div className="flex shrink-0 items-center gap-3">
                {armed ? (
                  <div
                    ref={markRef}
                    // A click is what strikes; a touch that becomes a scroll is not a tap.
                    onClick={() => {
                      if (stopsAfterArrival && !paused) setTaps(count => count + 1)
                    }}
                  >
                    <ForgetPlayedArrival key={`forget-${run}`} />
                    <ScryingGridWordmark
                      key={`${candidate.id}-${run}`}
                      preset="bar"
                      lines={WORDMARK_ONE_LINE}
                      heading={false}
                      motion={candidate.motion}
                      paused={paused}
                      rigTuning={candidate.rigTuning}
                      rigRef={rigHandle}
                      className={markWidthClass}
                    />
                  </div>
                ) : (
                  <div aria-hidden className={cn(WORDMARK_PRESETS.bar.boxClassName, markWidthClass)} />
                )}
                {pauseDrawnInBar && (
                  <button
                    type="button"
                    aria-label={paused ? 'Play animation' : 'Pause animation'}
                    className="flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                    onClick={togglePaused}
                  >
                    {paused ? <Play className="size-4" aria-hidden /> : <Pause className="size-4" aria-hidden />}
                  </button>
                )}
              </div>
              <div className="flex size-9 shrink-0 items-center justify-center text-muted-foreground">
                <Search className="size-5" aria-hidden />
              </div>
            </div>
            <div className="space-y-4 px-4 py-5 font-data text-sm leading-relaxed text-foreground">
              {READING_TEXT.map(paragraph => (
                <p key={paragraph}>{paragraph}</p>
              ))}
              {READING_TEXT.map(paragraph => (
                <p key={`again-${paragraph}`} className="text-muted-foreground">
                  {paragraph}
                </p>
              ))}
            </div>
          </div>
          {candidate.motion === 'rig' && <RigStatsLine handle={rigHandle} />}
        </div>

        <dl className="max-w-xl space-y-3 font-data text-xs leading-relaxed">
          <CaptionRow term="What it does">{candidate.does}</CaptionRow>
          <CaptionRow term="In this study">{candidate.labLimits}</CaptionRow>
          <CaptionRow term="Basis">{candidate.basis}</CaptionRow>
          <CaptionRow term="Pause control">{candidate.wcag}</CaptionRow>
          <CaptionRow term="Measured cost">{candidate.cost}</CaptionRow>
        </dl>
      </div>
    </div>
  )
}

/** Forgets the tab's played arrival in its layout effect. Rendered just before
 *  a wordmark in the same parent, it runs just before that mark's own layout
 *  effect decides whether to play its arrival: no frame of another mark can
 *  record the arrival in between. */
function ForgetPlayedArrival() {
  useLayoutEffect(() => {
    forgetSettleIntroPlayed()
  }, [])
  return null
}

/** The rig's live stats under its mock. Polled into a string held here, so a
 *  tick re-renders only this line, and an unchanged reading (a still mark)
 *  renders nothing: the mock above, whose cost the study measures, never
 *  re-renders for it. The line keeps its height before the first reading, so
 *  the captions below it do not jump. */
function RigStatsLine({ handle }: { handle: RefObject<WordmarkRigHandle | null> }) {
  const [caption, setCaption] = useState<string | null>(null)
  useEffect(() => {
    const timer = window.setInterval(() => setCaption(rigStatsCaption(handle.current?.readStats())), 500)
    return () => window.clearInterval(timer)
  }, [handle])
  return (
    <p className="mt-2 px-4 font-data text-xs text-muted-foreground sm:px-0" data-bar-candidate-stats>
      {caption ?? ' '}
    </p>
  )
}

function CaptionRow({ term, children }: { term: string; children: string }) {
  return (
    <div>
      <dt className="text-muted-foreground">{term}</dt>
      <dd className="mt-0.5 text-foreground">{children}</dd>
    </div>
  )
}

/** True from the first time the element is in the viewport, and kept: a mark
 *  that has arrived stays mounted when its mock scrolls away (its own
 *  observer stops its loop off screen). With `needsEngine`, true only once the
 *  rig engine has loaded (or failed to), so a rig mark mounts able to begin at
 *  once, in the same commit as its ForgetPlayedArrival. */
function useArmedOnFirstView(ref: RefObject<HTMLElement | null>, needsEngine: boolean): boolean {
  const [armed, setArmed] = useState(false)
  useEffect(() => {
    const element = ref.current
    if (!element) return
    let live = true
    const arm = () => {
      if (live) setArmed(true)
    }
    const observer = new IntersectionObserver(([entry]) => {
      if (!entry.isIntersecting) return
      observer.disconnect()
      if (needsEngine) loadRigEngine().then(arm, arm)
      else arm()
    })
    observer.observe(element)
    return () => {
      live = false
      observer.disconnect()
    }
  }, [ref, needsEngine])
  return armed
}

/**
 * Calls `stop` once `element` has been able to run for `ms`: time counted
 * only while it is within MARK_RUNS_WITHIN of the viewport in a visible tab,
 * the wordmark's own conditions for running its loop, so a mark that arrived
 * off screen or in a hidden tab is not stopped before its arrival is seen.
 * Returns the cleanup.
 */
function stopAfterRunningFor(element: Element, ms: number, stop: () => void): () => void {
  let ranMs = 0
  let runningSince: number | null = null
  let inView = false
  let timer = 0
  const update = () => {
    if (runningSince !== null) ranMs += Date.now() - runningSince
    runningSince = null
    window.clearTimeout(timer)
    if (!inView || document.hidden) return
    runningSince = Date.now()
    timer = window.setTimeout(stop, Math.max(0, ms - ranMs))
  }
  const observer = new IntersectionObserver(
    entries => {
      inView = entries[entries.length - 1].isIntersecting
      update()
    },
    { rootMargin: MARK_RUNS_WITHIN },
  )
  observer.observe(element)
  document.addEventListener('visibilitychange', update)
  return () => {
    observer.disconnect()
    document.removeEventListener('visibilitychange', update)
    window.clearTimeout(timer)
  }
}
