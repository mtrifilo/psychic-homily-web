/**
 * Loads the rig engine (rigEngine.ts) on demand, once per page. Its only
 * reference to the engine is the `import()` below (and a type), so the
 * engine is a separate chunk that pages with no rig never request.
 */

import type { RigEngine } from './rigEngine'

let loaded: RigEngine | null = null
let loading: Promise<RigEngine> | null = null

/** The engine if it has loaded in this page, else null. */
export function loadedRigEngine(): RigEngine | null {
  return loaded
}

/** Resolves with the engine, loading it the first time. A failed load
 *  rejects, and the next call tries again. */
export function loadRigEngine(): Promise<RigEngine> {
  loading ??= import('./rigEngine').then(
    module => (loaded = module.rigEngine),
    error => {
      loading = null
      throw error
    },
  )
  return loading
}
