/**
 * The wordmark rig's tuning: the approved values and how overrides apply.
 * Plain data with no engine code, so a caller can read and pass tuning
 * without loading the rig (rigEngine.ts, loaded on demand).
 */

/** The box height the tuned distances are for. */
export const RIG_TUNED_BOX_HEIGHT = 100

export interface RigTuning {
  /** Peak swing of the resting breath around REST_BRIGHTNESS. 0 is still. */
  breathAmplitude: number
  /** Strikes fire by themselves, on the timer below. False: the only strikes
   *  are the arrival chase's closing one and those a click or tap asks for. */
  timedStrikes: boolean
  /** With `timedStrikes`, a strike fires after a uniformly random wait in
   *  [min, max] ms. */
  strikeIntervalMs: readonly [number, number]
  /** How far from an along strike's main path a cell is lit and knocked, in
   *  tuned px. A down strike reaches DOWN_REACH_RATIO times as far. */
  couplingReach: number
  /** A knocked cell's impulse per unit of heat, in tuned px per frame. */
  knockStrength: number
  /** How far above the box's top edge a down strike starts, in CSS px: the
   *  distance to the edge a bolt comes from (the bottom edge of a bar above
   *  the mark, or the top edge of the bar the mark sits in). A real layout
   *  distance, so it is not scaled with the box. */
  strikeOriginAbove: number
  /** Frames per second the loop draws while the field is quiet (only the
   *  breath moving). A strike, the chase, the pointer and a takeover rise
   *  draw at the display's rate. Read as at least MIN_REST_FRAME_RATE;
   *  DISPLAY_FRAME_RATE draws every display frame. */
  restFrameRate: number
  /** How long the resting glow and the breath take to rise from nothing when
   *  the rig takes over from a frame already on screen (the loading frame or
   *  the server's text), ms of wall-clock time. */
  takeoverRiseMs: number
}

/** The field advances at most 50 ms per step (rigField's MAX_STEP_MS), so a
 *  slower rest rate would lose time from the breath and the strike timer. */
export const MIN_REST_FRAME_RATE = 20

/** A `restFrameRate` that never skips a frame: the loop draws at the
 *  display's own rate, whatever that is. */
export const DISPLAY_FRAME_RATE = Number.POSITIVE_INFINITY

/** The approved defaults (breath on, strikes every 5 to 10 s). Hero Lab's
 *  "Approved values" resets to these. `strikeOriginAbove` is a placeholder
 *  for a mount that measures the distance to the edge its bolts come from. */
export const RIG_TUNING: RigTuning = {
  breathAmplitude: 0.085,
  timedStrikes: true,
  strikeIntervalMs: [5000, 10000],
  couplingReach: 46,
  knockStrength: 1.1,
  strikeOriginAbove: 40,
  restFrameRate: 30,
  takeoverRiseMs: 1200,
}

/** RIG_TUNING with the given overrides; an override left undefined keeps the
 *  approved value. */
export function resolveRigTuning(overrides?: Partial<RigTuning>): RigTuning {
  return {
    breathAmplitude: overrides?.breathAmplitude ?? RIG_TUNING.breathAmplitude,
    timedStrikes: overrides?.timedStrikes ?? RIG_TUNING.timedStrikes,
    strikeIntervalMs: overrides?.strikeIntervalMs ?? RIG_TUNING.strikeIntervalMs,
    couplingReach: overrides?.couplingReach ?? RIG_TUNING.couplingReach,
    knockStrength: overrides?.knockStrength ?? RIG_TUNING.knockStrength,
    strikeOriginAbove: overrides?.strikeOriginAbove ?? RIG_TUNING.strikeOriginAbove,
    restFrameRate: overrides?.restFrameRate ?? RIG_TUNING.restFrameRate,
    takeoverRiseMs: overrides?.takeoverRiseMs ?? RIG_TUNING.takeoverRiseMs,
  }
}
