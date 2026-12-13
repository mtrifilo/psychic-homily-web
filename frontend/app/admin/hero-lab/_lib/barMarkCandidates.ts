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

/** The phone bar is 56px tall (TopBar's `--topbar-height`) and centres the
 *  30px mark, so its top edge is 13px above the mark: where a down strike
 *  starts. */
export const BAR_TOP_ABOVE_MARK = 13

/** The tuning has no "off" for timed strikes; an interval longer than any
 *  visit stands in for it (the field schedules nothing sooner). */
const NO_TIMED_STRIKES: readonly [number, number] = [1e12, 1e12]

/**
 * `arrival-only` is stopped (the rig's still frame, the loop ended) this long
 * after the later of its arrival and the last tap. Measured by stepping the
 * rig simulation at this size (a grid of cells at the bar's pitch standing in
 * for the letters), 200 seeds at 60 Hz: the last visible change (a cell above
 * 0.05 heat, moved half a CSS px, the chase still fading, or a bolt) is at
 * 3.62 to 3.72 s; the hottest cell at 4.8 s holds 0.011 to 0.012 heat, about
 * a 1% change in its brightness when it snaps to the still frame. Under five
 * seconds, WCAG 2.2.2's limit.
 */
export const ARRIVAL_ONLY_STOP_MS = 4800

/** How every candidate's `cost` was measured; the study shows it once. */
export const BAR_MARK_COST_METHOD =
  'Costs: measured on 2026-12-12 in headless Chromium on an Apple M5 Mac (WebGL2 through ANGLE on Metal, confirmed by each mark\'s "drawn by" line), at a 390x844 phone viewport, every mark at 306 px, three runs (dark twice, light once); ranges are across the runs. Not on a phone. Arrival: the 5 s after "Replay arrival". Whole visit: the 20 s after that. Main thread: the share of time the page\'s main thread was busy at 4x CPU slowdown. Browser CPU: all of Chromium\'s processes, no slowdown, in points of one core above the same run\'s page with nothing moving (39 to 46 points there, so a few points either way are noise). Draw: the rig\'s own time per frame, from its stats line. requestAnimationFrame ran at 120 per second.'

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
      'What phones show today: the dots rise from faint over 1.2 s once per tab, then the loop stops on the still frame. A touch lights the dots under the finger; they settle within a second of letting go.',
    basis:
      'Shipped (TopBar, motion "settle"): the signed-in home\'s written motion budget, one intro of at most 1.5 s on arrival, then static (research record, section 1).',
    wcag:
      'No pause control needed. The arrival ends in 1.2 s, inside the five seconds; a touch is the person acting on the mark.',
    cost:
      'Once still, no frames at all: main thread 2.0 to 2.3% busy, the page floor. Arrival: 6.7 to 6.9% (the remount included), frames at 30 per second; browser CPU 0 to 7 points. Drawn with Canvas 2D.',
  },
  {
    id: 'arrival-only',
    name: 'Arrival only',
    motion: 'rig',
    rigTuning: { breathAmplitude: 0, strikeIntervalMs: NO_TIMED_STRIKES, strikeOriginAbove: BAR_TOP_ABOVE_MARK },
    stopsAfterArrival: true,
    pauseControl: false,
    does:
      'The rig once per tab: the chase runs left to right, one strike runs along the letters, the light decays, then the mark is still and its loop ends. No breath, no timed strikes. A tap during the arrival strikes down there; once still, a tap does nothing.',
    basis:
      'WCAG 2.2.2 leaves out motion that ends within five seconds. Andi Watson, lighting designer and the wordmark\'s art direction: "transform the stage for a moment and then return to stillness" (research record, section 4). The rig\'s arrival is the approved one; using it alone in the bar is speculative.',
    wcag:
      'No pause control needed: it starts by itself but ends within five seconds. Visible change ends by 3.7 s (rig simulation at this size, 200 seeds); this sketch ends the loop at 4.8 s.',
    cost:
      'Once still, no frames: main thread 1.9 to 2.5%, the page floor. Arrival: main thread 5.1 to 5.5% busy with WebGL2, 8.9 to 13.6% with Canvas 2D; browser CPU 10 to 14 points (WebGL2), 25 to 29 (Canvas 2D). Draw 0.01 to 0.02 ms a frame (WebGL2), 0.21 to 0.39 ms (Canvas 2D). 466 cells.',
  },
  {
    id: 'rig',
    name: 'The nameplate rig, whole',
    motion: 'rig',
    rigTuning: { strikeOriginAbove: BAR_TOP_ABOVE_MARK },
    stopsAfterArrival: false,
    pauseControl: true,
    does:
      'The approved nameplate rig at 306x30: the arrival chase, a slow breath at rest, and a strike every 5 to 10 s that lights and knocks the cells it passes. Down strikes start at the bar\'s top edge, 13 px above the mark. A tap strikes down there.',
    basis:
      'The owner-approved nameplate configuration (2026-12-06, research record, section 8), unchanged. Running it in a sticky bar is speculative: motion distracts most during a reading task (Bartram, Ware and Calvert 2003, research record, section 4).',
    wcag:
      'Pause control needed: it starts by itself, runs for as long as the page is open (a sticky bar never scrolls away, so the loop never stops on its own) and sits beside the page. Sketched as a 24 px icon button after the mark ("Pause control: in the bar" above), which narrows the mark from 306 to 270 px at 390. Other places it could sit: beside search (the same narrowing), a row under the bar that scrolls away, or Settings only.',
    cost:
      'Whole visit: main thread 3.3 to 3.7% busy with WebGL2, 10.8 to 13.6% with Canvas 2D (floor 2.0 to 2.3%); browser CPU 17 to 21 points (WebGL2), 26 to 33 (Canvas 2D). Draw 0.04 to 0.17 ms a frame (WebGL2), 0.71 to 1.02 ms (Canvas 2D); the slowest frame at 4x took 4.8 to 8.1 ms (WebGL2), 10.4 to 12.8 ms (Canvas 2D). 466 cells.',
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
    basis:
      'Bartram, Ware and Calvert 2003: change in place distracts least, motion that travels away distracts most (research record, section 4). The breath is the approved value; using it without strikes is speculative.',
    wcag:
      'Pause control needed under the safe reading: the breath starts by itself and never ends (research record, section 7). It could sit where the whole rig\'s could.',
    cost:
      'Whole visit: main thread 2.4 to 2.9% busy with WebGL2, 5.5 to 6.3% with Canvas 2D (floor 2.0 to 2.3%); browser CPU 10 to 17 points (WebGL2), 13 to 20 (Canvas 2D). Draw 0.05 to 0.09 ms a frame (WebGL2), 0.89 to 1.05 ms (Canvas 2D). Its arrival costs what the whole rig\'s does. 466 cells.',
  },
]
