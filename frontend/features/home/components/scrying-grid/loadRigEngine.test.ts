import { describe, it, expect, vi, beforeEach } from 'vitest'

// A fresh loader per test, over an engine module that loads or fails as the
// test says. `evaluations` counts how often the engine module was loaded.
let evaluations = 0
async function freshLoader(engineLoads: boolean) {
  vi.resetModules()
  vi.doMock('./rigEngine', () => {
    evaluations++
    if (!engineLoads) throw new Error('chunk failed')
    return { rigEngine: { marker: 'engine' } }
  })
  return import('./loadRigEngine')
}

describe('loadRigEngine', () => {
  beforeEach(() => {
    evaluations = 0
  })

  it('shares one load between callers and caches the engine once loaded', async () => {
    const { loadRigEngine, loadedRigEngine } = await freshLoader(true)
    const first = loadRigEngine()
    expect(loadRigEngine()).toBe(first)
    expect(loadedRigEngine()).toBeNull()

    const engine = await first
    expect(engine).toEqual({ marker: 'engine' })
    expect(loadedRigEngine()).toBe(engine)
    expect(loadRigEngine()).toBe(first)
    expect(evaluations).toBe(1)
  })

  it('keeps a failed load failed for the page', async () => {
    const { loadRigEngine, loadedRigEngine } = await freshLoader(false)
    const failed = loadRigEngine()
    await expect(failed).rejects.toThrow()

    expect(loadRigEngine()).toBe(failed)
    expect(loadedRigEngine()).toBeNull()
    expect(evaluations).toBe(1)
  })
})
