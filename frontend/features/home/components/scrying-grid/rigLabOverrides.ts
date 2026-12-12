/**
 * Hero Lab's handle on how a `motion="rig"` wordmark is drawn and loaded, as
 * context rather than props: no production caller passes either, and the
 * wordmark's own props stay what a page needs. Types only from the engine, so
 * the wordmark can read this without loading the rig.
 */

import { createContext } from 'react'
import type { RigEngine } from './rigEngine'
import type { RigRendererKind } from './rigRenderer'

export interface RigLabOverrides {
  /** The drawing layer to try. Unset: WebGL2 first, as production draws.
   *  `webgl2` still falls back to Canvas 2D where WebGL2 cannot run. */
  renderer?: RigRendererKind
  /** Loads the engine in place of loadRigEngine, and a mount does not take
   *  an engine the page has already loaded: it shows the loading frame until
   *  this resolves (a simulated fresh load) and keeps it if this rejects (a
   *  failed load). */
  loadEngine?: () => Promise<RigEngine>
}

export const RigLabOverridesContext = createContext<RigLabOverrides>({})
