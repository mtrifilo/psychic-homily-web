/**
 * Everything `motion="rig"` runs, as one object: the simulation (rigField.ts)
 * and its drawing (rigRender.ts). It is the unit ScryingGridWordmark loads on
 * demand through loadRigEngine.ts; nothing else may import this file
 * statically, or the rig joins the scripts of pages that show no rig
 * (app/atlas/atlasEagerSetGuard.test.ts asserts it).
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
} from './rigField'
import { buildRigSprites, drawRig } from './rigRender'

export const rigEngine = {
  buildRigSprites,
  carryRigClock,
  createRigField,
  drawRig,
  requestRigStrike,
  restRigField,
  RIG_SIDE_ROOM,
  rigFieldIsQuiet,
  scheduleNextStrike,
  startChase,
  stepRigField,
}

export type RigEngine = typeof rigEngine
