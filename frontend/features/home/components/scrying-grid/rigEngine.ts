/**
 * Everything `motion="rig"` runs, as one object: the simulation (rigField.ts)
 * and both drawing layers (rigWebGL2Renderer.ts, and rigRender.ts as the
 * fallback). It is the unit ScryingGridWordmark loads on demand through
 * loadRigEngine.ts. A static import of it, or of a module only it should
 * reach, from a module that pages with no rig load puts the rig in their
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
import { createCanvas2DRigRenderer } from './rigRender'
import type { RigRenderer, RigRendererKind } from './rigRenderer'
import { createWebGL2RigRenderer } from './rigWebGL2Renderer'

/**
 * A renderer for the rig. WebGL2 first unless `preferred` is `canvas2d`; the
 * Canvas 2D layer on `canvas2d` (through `ctx`, its 2D context) wherever
 * WebGL2 cannot run, silently. `onContextLost` is called if a WebGL2 renderer
 * loses its context later.
 */
function createRigRenderer(
  preferred: RigRendererKind,
  canvas2d: { canvas: HTMLCanvasElement; ctx: CanvasRenderingContext2D },
  onContextLost: () => void,
): RigRenderer {
  const webgl = preferred === 'webgl2' ? createWebGL2RigRenderer(onContextLost) : null
  return webgl ?? createCanvas2DRigRenderer(canvas2d.canvas, canvas2d.ctx)
}

export const rigEngine = {
  carryRigClock,
  createRigField,
  createRigRenderer,
  requestRigStrike,
  restRigField,
  RIG_SIDE_ROOM,
  rigFieldIsQuiet,
  scheduleNextStrike,
  startChase,
  stepRigField,
}

export type RigEngine = typeof rigEngine
