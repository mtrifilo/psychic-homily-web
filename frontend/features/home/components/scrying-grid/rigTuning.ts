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
  /** A strike fires after a uniformly random wait in [min, max] ms. */
  strikeIntervalMs: readonly [number, number]
  /** How far from an along strike's main path a cell is lit and knocked, in
   *  tuned px. A down strike reaches DOWN_REACH_RATIO times as far. */
  couplingReach: number
  /** A knocked cell's impulse per unit of heat, in tuned px per frame. */
  knockStrength: number
  /** How far above the box's top edge a down strike starts, in CSS px: the
   *  distance to the bottom edge of the bar above it. A real layout
   *  distance, so it is not scaled with the box. */
  strikeOriginAbove: number
}

/** The approved defaults (breath on, strikes every 5 to 10 s). Hero Lab's
 *  "Approved values" resets to these. `strikeOriginAbove` is a placeholder
 *  for a mount that measures the distance to the bar above it. */
export const RIG_TUNING: RigTuning = {
  breathAmplitude: 0.085,
  strikeIntervalMs: [5000, 10000],
  couplingReach: 46,
  knockStrength: 1.1,
  strikeOriginAbove: 40,
}

/** RIG_TUNING with the given overrides; an override left undefined keeps the
 *  approved value. */
export function resolveRigTuning(overrides?: Partial<RigTuning>): RigTuning {
  return {
    breathAmplitude: overrides?.breathAmplitude ?? RIG_TUNING.breathAmplitude,
    strikeIntervalMs: overrides?.strikeIntervalMs ?? RIG_TUNING.strikeIntervalMs,
    couplingReach: overrides?.couplingReach ?? RIG_TUNING.couplingReach,
    knockStrength: overrides?.knockStrength ?? RIG_TUNING.knockStrength,
    strikeOriginAbove: overrides?.strikeOriginAbove ?? RIG_TUNING.strikeOriginAbove,
  }
}
