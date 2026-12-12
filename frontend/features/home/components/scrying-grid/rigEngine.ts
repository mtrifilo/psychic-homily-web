/**
 * Everything `motion="rig"` runs, as one object: the simulation (rigField.ts)
 * and its drawing (rigRender.ts). It is the unit ScryingGridWordmark loads on
 * demand through loadRigEngine.ts. A static import of it, of rigField.ts or of
 * rigRender.ts from a module that pages with no rig load puts the rig in their
 * scripts. app/atlas/atlasEagerSetGuard.test.ts fails if one is reachable from
 * the root layout or from a wordmark mount it lists as showing no rig.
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
