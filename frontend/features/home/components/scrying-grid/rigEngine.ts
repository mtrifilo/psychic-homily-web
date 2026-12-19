/**
 * Everything `motion="rig"` runs, as one object: the driver (rigDriver.ts),
 * which owns the simulation (rigField.ts) and both drawing layers
 * (rigWebGL2Renderer.ts, and rigRender.ts as the fallback). It is the unit
 * ScryingGridWordmark loads on demand through loadRigEngine.ts. A static
 * import of it, or of a module only it should reach, from a module that pages
 * with no rig load puts the rig in their scripts.
 * app/atlas/atlasEagerSetGuard.test.ts fails if one is reachable from the
 * root layout or from any wordmark mount it lists.
 */

import { createRigDriver } from './rigDriver'

export const rigEngine = { createRigDriver }

export type RigEngine = typeof rigEngine
