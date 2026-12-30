import { afterEach, describe, expect, it, vi } from 'vitest'
import { PHASE_PRODUCTION_BUILD } from 'next/constants'
import loadConfig from 'next/dist/server/config'

/**
 * Read through Next's own loader, because the value that matters is the resolved
 * one: Next turns `cachedNavigations` on by itself when `cacheComponents` is on
 * and the option is unset, and says nothing about it.
 */
describe('link prefetching and the browser router cache', () => {
  afterEach(() => vi.unstubAllEnvs())

  it('keeps every switch that changes them off after Next resolves the config', async () => {
    vi.stubEnv('NEXT_PUBLIC_API_URL', 'http://localhost:8080')
    const config = await loadConfig(PHASE_PRODUCTION_BUILD, import.meta.dirname)
    expect(config.cacheComponents).toBe(true)
    expect(config.partialPrefetching).toBe(false)
    expect(config.experimental).toMatchObject({
      cachedNavigations: false,
      optimisticRouting: false,
      prefetchInlining: false,
      varyParams: false,
    })
  })
})
