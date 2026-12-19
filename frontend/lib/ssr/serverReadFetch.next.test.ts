import { describe, expect, it } from 'vitest'
import { createPatchedFetcher } from 'next/dist/server/lib/patch-fetch'
import { fetchFailed } from '@/test/fetchFailed'
import { serverReadFetch } from './serverReadFetch'

/**
 * The retry run through Next's REAL patched fetch rather than a mock, because
 * the behaviour it must survive lives inside Next: during static generation the
 * patched fetch deletes `next` from the options object it is handed, and under
 * `cacheComponents` a prerender fetch with no cache config never reaches the
 * network. A Next upgrade that changes either shows up here.
 *
 * The stores are the minimum `createPatchedFetcher` reads on this path; the
 * Data Cache is absent, so every call goes to the origin.
 */
function patchedFetchFor(workUnitType: 'prerender' | 'request') {
  const origin = { calls: 0 }
  const originFetch = async (): Promise<Response> => {
    origin.calls += 1
    if (origin.calls === 1) throw fetchFailed('ECONNRESET')
    return new Response('{}', { status: 200 })
  }
  const renderController = new AbortController()
  const workStore = {
    isStaticGeneration: true,
    route: '/venues',
    forceStatic: false,
    forceDynamic: false,
    isDraftMode: false,
  }
  const workUnitStore = {
    type: workUnitType,
    renderSignal: renderController.signal,
    revalidate: 3600,
    tags: [],
  }
  const patched = createPatchedFetcher(originFetch as typeof fetch, {
    workAsyncStorage: { getStore: () => workStore },
    workUnitAsyncStorage: { getStore: () => workUnitStore },
  } as unknown as Parameters<typeof createPatchedFetcher>[1])
  return { patched: patched as typeof fetch, origin, endRender: () => renderController.abort() }
}

describe("serverReadFetch through Next's patched fetch", () => {
  it.each(['prerender', 'request'] as const)(
    'reaches the origin a second time and resolves in a %s render',
    async workUnitType => {
      const { patched, origin, endRender } = patchedFetchFor(workUnitType)
      const init = { headers: {}, next: { revalidate: 3600 } }
      try {
        const response = await Promise.race([
          serverReadFetch('https://api.example.test/venues/cities', init, patched),
          new Promise<never>((_, reject) =>
            setTimeout(() => reject(new Error('the retry never settled')), 1_000),
          ),
        ])
        expect(response.status).toBe(200)
        expect(origin.calls).toBe(2)
        expect(init.next).toEqual({ revalidate: 3600 })
      } finally {
        endRender()
      }
    },
  )
})
