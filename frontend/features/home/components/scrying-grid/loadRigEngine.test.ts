import { describe, it, expect, vi } from 'vitest'

// The engine module fails to load until `failing` is cleared.
const chunk = vi.hoisted(() => ({ failing: true, loads: 0 }))
vi.mock('./rigEngine', () => {
  chunk.loads++
  if (chunk.failing) throw new Error('chunk failed')
  return { rigEngine: { marker: 'engine' } }
})

describe('loadRigEngine', () => {
  it('keeps no failed load, shares one load between callers, and caches the engine once loaded', async () => {
    vi.resetModules()
    const { loadRigEngine, loadedRigEngine } = await import('./loadRigEngine')

    await expect(loadRigEngine()).rejects.toThrow()
    expect(loadedRigEngine()).toBeNull()

    chunk.failing = false
    vi.resetModules()
    const first = loadRigEngine()
    const second = loadRigEngine()
    expect(second).toBe(first)
    expect(loadedRigEngine()).toBeNull()

    const engine = await first
    expect(engine).toEqual({ marker: 'engine' })
    expect(loadedRigEngine()).toBe(engine)
    expect(loadRigEngine()).toBe(first)
  })
})
