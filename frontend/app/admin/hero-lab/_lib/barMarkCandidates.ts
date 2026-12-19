/**
 * Hero Lab: the candidate behaviours for the phone bar mark (306x30, the
 * `bar` preset) that the bar-mark study sketches. A sketch, not a choice: the
 * owner picks from these, and none of them is mounted outside the lab.
 *
 * Plain data and rig tuning only: no engine code, so the lab page loads the
 * rig the way a page does, through the wordmark.
 */

import type { RigTuning } from '@/features/home/components/scrying-grid/rigTuning'

/** Where the captions' "research record, section N" points: the nameplate
 *  motion research, its sources linked there. Agent docs, kept out of git. */
export const BAR_MARK_RESEARCH_RECORD = 'docs/research/signed-in-nameplate-motion-2026-12/README.md'

/** The phone bar is 56px tall (TopBar's `--topbar-height`) with a 1px bottom
 *  border, and centres the 30px mark in the 55px above it: its top edge is
 *  12.5px above the mark, which a down strike's origin rounds to 13. */
export const BAR_TOP_ABOVE_MARK = 13

/** A rig's canvas reaches 0.75 of the box's height below it (the wordmark's
 *  RIG_VERTICAL_ROOM: 22.5px for the 30px mark), and the bar's bottom edge
 *  is 13.5px below the mark (12.5px of centring and the border), so the
 *  canvas spills 9px below the bar; measured so in Chromium at 390. Nothing
 *  clips it. */
export const RIG_CANVAS_BELOW_BAR_PX = 9

/** The tuning has no "off" for timed strikes; an interval longer than any
 *  visit stands in for it (the field schedules nothing sooner). */
const NO_TIMED_STRIKES: readonly [number, number] = [1e12, 1e12]

/**
 * `arrival-only` is stopped (the rig's still frame, the loop ended) once it
 * has run this long since the later of its arrival and the last tap. From
 * stepping the rig simulation at this width, 200 seeds at 60 Hz, with an
 * 800-point grid at the bar's pitch standing in for the 466 letter cells: the
 * last visible change (a cell above 0.05 heat, moved half a CSS px, the chase
 * still fading, or a bolt) is at 3.62 to 3.72 s, the same for a chase from
 * faint cells and one over lit cells; the hottest cell at 4.8 s holds 0.011 to
 * 0.012 heat, about a 1% change in its brightness when it snaps to the still
 * frame. Under five seconds, WCAG 2.2.2's limit. Not measured on the letters
 * themselves.
 */
export const ARRIVAL_ONLY_STOP_MS = 4800

/** How every candidate's `cost` was measured; the study shows it once. */
export const BAR_MARK_COST_METHOD =
  'Costs: measured on 2026-12-19 in headless Chromium on an Apple M5 Mac (WebGL2 through ANGLE on Metal, confirmed by each mark\'s "drawn by" line), at a 390x844 phone viewport, every mark at 306 px, with the mock\'s bar 200 px down the screen, clear of the page\'s own top bar. Three runs (dark twice, light once); ranges are across the runs. Not on a phone. Nothing else on the page moved: no CSS or web animations, and the page\'s own logo, which runs an endless animated filter, had that filter switched off, as the signed-in home on phones shows the wordmark there instead; the filter\'s two SMIL animations still ticked, applied to nothing drawn. With the filter on, the floor was 7.5 to 11.1% of the main thread and about 35 points of browser CPU, too noisy to tell the candidates apart. Arrival: the 5 s after "Replay arrival". Steady: a 20 s window starting 9 s after it. Main thread: the share of time the page\'s main thread was busy at 4x CPU slowdown. Browser CPU: all of Chromium\'s processes, no slowdown, in points of one core above the same run\'s page with nothing of the study moving (2.6 to 3.4 points there). Draw: the rig\'s running average time per frame, read once at the end of a window, at 4x slowdown. requestAnimationFrame ran at 120 per second. Under a rig candidate the lab\'s stats line changes at most twice a second.'

export type BarMarkCandidateId = 'as-is' | 'arrival-only' | 'rig' | 'breath'

export interface BarMarkCandidate {
  id: BarMarkCandidateId
  /** Sentence case, as the lab labels things. */
  name: string
  motion: 'settle' | 'rig'
  /** `rig` only: overrides of the approved tuning. */
  rigTuning?: Partial<RigTuning>
  /** Stopped ARRIVAL_ONLY_STOP_MS after its arrival or the last tap. */
  stopsAfterArrival: boolean
  /** Shows the sketched pause control in the bar, which narrows the mark. */
  pauseControl: boolean
  does: string
  /** What this study shows that the product would not, and why. */
  labLimits: string
  basis: string
  wcag: string
  cost: string
}

export const BAR_MARK_CANDIDATES: readonly BarMarkCandidate[] = [
  {
    id: 'as-is',
    name: 'As it is',
    motion: 'settle',
    stopsAfterArrival: false,
    pauseControl: false,
    does:
      'What phones show today. Opening the app, or a reload, shows the still frame with no rise. Arriving at home from another page in the app, the dots rise from faint over 1.2 s, once per tab, then the loop stops on the still frame. A touch lights the dots under the finger; they settle within a second of letting go.',
    labLimits:
      'This study always plays the in-app arrival, the rise out of a blank box, because it mounts the mark in the browser each time; it never shows the cold load, which has no rise.',
    basis:
      'Shipped today: TopBar runs motion "settle", from the signed-in home\'s written motion budget, one intro of at most 1.5 s on arrival, then static (research record, section 1). The owner reversed that budget for the nameplate on 2026-12-06 (section 8) and sent phones to this study (section 10); no ruling yet covers the bar mark.',
    wcag:
      'No pause control needed. The arrival ends in 1.2 s, inside the five seconds; a touch is the person acting on the mark.',
    cost:
      'Not on a phone (method above). Once still, no frames at all: main thread 1.1 to 1.8% busy, the page floor. Arrival (the in-app rise): 5.1 to 7.3%, the remount included: about 1.2 s of frames at 120 a second (145 to 146 frames), then none; browser CPU 6 to 7 points. Drawn with Canvas 2D.',
  },
  {
    id: 'arrival-only',
    name: 'Arrival only',
    motion: 'rig',
    rigTuning: { breathAmplitude: 0, strikeIntervalMs: NO_TIMED_STRIKES, strikeOriginAbove: BAR_TOP_ABOVE_MARK },
    stopsAfterArrival: true,
    pauseControl: false,
    does:
      'The rig once per tab: the chase runs left to right, one strike runs along the letters, the light decays, then the mark is still and its loop ends. No breath, no timed strikes. A tap strikes down there.',
    labLimits:
      'Here the arrival is the in-app one, the engine already loaded: the chase rises from faint cells. Opening the app, the product would show the still frame first, then, once the engine has loaded, the chase over the lit cells (research record, sections 13 and 14); it lasts as long. In the product the chase plays once per tab; Replay arrival plays it again. Once still, this study ends the loop with the wordmark\'s paused setting, which also makes taps do nothing: a limit of the lab, not part of the candidate. The owner\'s ruling for the nameplate is that paused stops what starts by itself while hover light and click strikes still respond (research record, section 10).',
    basis:
      'WCAG 2.2.2 leaves out motion that ends within five seconds. Andi Watson, lighting designer and the wordmark\'s art direction: "transform the stage for a moment and then return to stillness" (research record, section 4). The rig\'s arrival is the approved one; using it alone in the bar is speculative.',
    wcag:
      'No pause control needed: it starts by itself but ends within five seconds. Visible change ends by 3.7 s in a simulation of the rig at this width (200 seeds, the same for the in-app chase and the cold-load one), with an 800-point grid standing in for the 466 letter cells, so not on the letters themselves; this sketch ends the loop at 4.8 s.',
    cost:
      'Not on a phone (method above). Arrival: main thread 6.1 to 11.1% busy with WebGL2, 9.7 to 18.2% with Canvas 2D; browser CPU 15 to 25 points (WebGL2), 18 to 36 (Canvas 2D); 579 frames, the loop\'s 4.8 s at 120 a second. Then no frames: main thread 0.8 to 1.9%, the page floor. Draw 0.03 to 0.15 ms a frame (WebGL2), 0.28 to 0.73 ms (Canvas 2D), read after the loop had stopped, so the average of its last frames. 466 cells.',
  },
  {
    id: 'rig',
    name: 'The nameplate rig, whole',
    motion: 'rig',
    rigTuning: { strikeOriginAbove: BAR_TOP_ABOVE_MARK },
    stopsAfterArrival: false,
    pauseControl: true,
    does:
      'The approved nameplate rig at 306x30: the arrival chase, a slow breath at rest, and a strike every 5 to 10 s that lights and knocks the cells it passes. Down strikes start at the bar\'s top edge, about 13 px above the mark. A tap strikes down there.',
    labLimits:
      'Here the arrival is the in-app one, the engine already loaded: the chase rises from faint cells. Opening the app, the product would show the still frame first, then, once the engine has loaded, the chase over the lit cells, with the glow and the breath rising over 1.2 s (research record, sections 13 and 14). In the product the chase plays once per tab; Replay arrival plays it again. Paused here, a tap does nothing, because the study pauses with the wordmark\'s paused setting, which also stops taps: a limit of the lab. The owner\'s ruling for the nameplate is that paused stops what starts by itself while hover light and click strikes still respond (research record, section 10).',
    basis:
      'The owner-approved nameplate configuration (2026-12-06, research record, section 8), unchanged. Running it in a sticky bar is speculative: motion distracts most during a reading task (Bartram, Ware and Calvert 2003, research record, section 4).',
    wcag:
      'Pause control needed: it starts by itself, runs for as long as the page is open (a sticky bar never scrolls away, so the loop never stops on its own) and sits beside the page. Sketched as a 24 px icon button after the mark ("Pause control: in the bar" above), which narrows the mark from 306 to 270 px at 390. Other places it could sit: beside search (the same narrowing), a row under the bar that scrolls away, or Settings only.',
    cost:
      'Not on a phone (method above). Steady, over the 20 s window (in a sticky bar it runs like this for as long as the page is open): main thread 3.4 to 5.5% busy with WebGL2, 13.3 to 16.7% with Canvas 2D (floor 1.1 to 1.8%); browser CPU 13 to 29 points (WebGL2), 18 to 34 (Canvas 2D). Draw 0.05 to 0.16 ms a frame (WebGL2), 1.24 to 1.35 ms (Canvas 2D); the slowest frame at 4x took 2.2 to 5.5 ms (WebGL2), 11.9 to 16.1 ms (Canvas 2D). Arrival: main thread 5.1 to 8.7% (WebGL2), 17.2 to 28.0% (Canvas 2D). 466 cells.',
  },
  {
    id: 'breath',
    name: 'Arrival, then breath only',
    motion: 'rig',
    rigTuning: { strikeIntervalMs: NO_TIMED_STRIKES, strikeOriginAbove: BAR_TOP_ABOVE_MARK },
    stopsAfterArrival: false,
    pauseControl: true,
    does:
      'The arrival chase and its strike, then only the slow breath, in place, for as long as the page is open. No timed strikes. A tap strikes down there.',
    labLimits:
      'Here the arrival is the in-app one, the engine already loaded: the chase rises from faint cells. Opening the app, the product would show the still frame first, then, once the engine has loaded, the chase over the lit cells, with the glow and the breath rising over 1.2 s (research record, sections 13 and 14). In the product the chase plays once per tab; Replay arrival plays it again. Paused here, a tap does nothing, because the study pauses with the wordmark\'s paused setting, which also stops taps: a limit of the lab. The owner\'s ruling for the nameplate is that paused stops what starts by itself while hover light and click strikes still respond (research record, section 10).',
    basis:
      'Bartram, Ware and Calvert 2003: change in place distracts least, motion that travels away distracts most (research record, section 4). The breath is the approved value; using it without strikes is speculative.',
    wcag:
      'Pause control needed under the safe reading: the breath starts by itself and never ends (research record, section 7). It could sit where the whole rig\'s could.',
    cost:
      'Not on a phone (method above). Steady, over the 20 s window (in a sticky bar it runs like this for as long as the page is open): main thread 2.2 to 4.0% busy with WebGL2, 5.8 to 9.0% with Canvas 2D (floor 1.1 to 1.8%); browser CPU 5 to 11 points (WebGL2), 7 to 14 (Canvas 2D). Draw 0.04 to 0.14 ms a frame (WebGL2), 0.85 to 1.25 ms (Canvas 2D). Arrival: main thread 4.7 to 9.2% (WebGL2), 17.5 to 26.6% (Canvas 2D), as the whole rig\'s. 466 cells.',
  },
]
