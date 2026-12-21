import { createRequire } from 'node:module'
import { describe, expect, it } from 'vitest'
import { fetchFailed } from '@/test/fetchFailed'
import { serverReadFetch } from './serverReadFetch'

/**
 * The retry run through Next's REAL fetch layers rather than a mock, composed
 * the way Next composes them (`createPatchedFetcher(createDedupeFetch(fetch))`),
 * because the behaviour it must survive lives inside Next:
 * - during static generation the patched fetch deletes `next` from the options
 *   object it is handed, and under `cacheComponents` a prerender fetch with no
 *   cache config never reaches the network;
 * - the per-render memo stores rejections, and only `keepalive` keeps the retry
 *   out of it on every path (the signal is stripped on a stale Data Cache
 *   refresh).
 * A Next upgrade that changes any of these fails here.
 *
 * Outside a server render React's `cache` does not memoize, so the memo would
 * be inert. `cache` is therefore swapped for a memoizing one both while the
 * Next modules load and while `createDedupeFetch` builds its memo (it reads
 * React when called, not at load), and each case proves the memo is live
 * before trusting its result.
 */
const requireFromHere = createRequire(import.meta.url)
const DEDUPE_FETCH = 'next/dist/server/lib/dedupe-fetch'
const PATCH_FETCH = 'next/dist/server/lib/patch-fetch'

type Fetch = (input: string, init?: RequestInit) => Promise<Response>

function withMemoizingReactCache<T>(run: () => T): T {
  const react = requireFromHere('react') as { cache: unknown }
  const passthroughCache = react.cache
  react.cache = <A, R>(fn: (key: A) => R) => {
    const memo = new Map<A, R>()
    return (key: A) => {
      if (!memo.has(key)) memo.set(key, fn(key))
      return memo.get(key) as R
    }
  }
  try {
    return run()
  } finally {
    react.cache = passthroughCache
  }
}

function loadNextFetchLayers() {
  return withMemoizingReactCache(() => {
    for (const id of [DEDUPE_FETCH, PATCH_FETCH]) {
      delete requireFromHere.cache[requireFromHere.resolve(id)]
    }
    const { createDedupeFetch } = requireFromHere(DEDUPE_FETCH) as {
      createDedupeFetch: (origin: Fetch) => Fetch
    }
    const { createPatchedFetcher } = requireFromHere(PATCH_FETCH) as {
      createPatchedFetcher: (origin: Fetch, stores: unknown) => Fetch
    }
    const { IncrementalCache } = requireFromHere(
      'next/dist/server/lib/incremental-cache',
    ) as { IncrementalCache: { prototype: Record<string, unknown> } }
    const { CachedRouteKind } = requireFromHere('next/dist/server/response-cache') as {
      CachedRouteKind: { FETCH: string }
    }
    return { createDedupeFetch, createPatchedFetcher, IncrementalCache, CachedRouteKind }
  })
}

const next = loadNextFetchLayers()
const URL_ = 'https://api.example.test/artists/the-rebel-lounge'

/** A Data Cache holding a stale entry for every key: the ISR refresh path. */
function staleDataCache() {
  return {
    locks: new Map(),
    fetchCacheKeyPrefix: '',
    lock: next.IncrementalCache.prototype.lock,
    generateCacheKey: next.IncrementalCache.prototype.generateCacheKey,
    async get() {
      return {
        isStale: true,
        value: {
          kind: next.CachedRouteKind.FETCH,
          data: { body: Buffer.from('{}').toString('base64'), headers: {}, status: 200, url: '' },
        },
      }
    },
    async set() {},
  }
}

/**
 * One render's fetch: the origin resets the first request it receives and
 * answers every later one.
 */
function renderFetch({
  workUnitType,
  isStaticGeneration,
  incrementalCache,
}: {
  workUnitType: 'prerender' | 'request'
  isStaticGeneration: boolean
  incrementalCache?: ReturnType<typeof staleDataCache>
}) {
  const origin = { calls: 0, firstError: fetchFailed('ECONNRESET') }
  const originFetch: Fetch = async () => {
    origin.calls += 1
    if (origin.calls === 1) throw origin.firstError
    return new Response('{}', { status: 200 })
  }
  const renderController = new AbortController()
  const workStore = {
    isStaticGeneration,
    route: '/artists/[slug]',
    forceStatic: false,
    forceDynamic: false,
    isDraftMode: false,
    incrementalCache,
  }
  const workUnitStore = {
    type: workUnitType,
    renderSignal: renderController.signal,
    revalidate: 3600,
    tags: [],
  }
  const dedupeFetch = withMemoizingReactCache(() => next.createDedupeFetch(originFetch))
  const patched = next.createPatchedFetcher(dedupeFetch, {
    workAsyncStorage: { getStore: () => workStore },
    workUnitAsyncStorage: { getStore: () => workUnitStore },
  })
  return {
    patched: patched as unknown as typeof fetch,
    origin,
    endRender: () => renderController.abort(),
  }
}

function settleWithin<T>(promise: Promise<T>): Promise<T> {
  return Promise.race([
    promise,
    new Promise<never>((_, reject) =>
      setTimeout(() => reject(new Error('the retry never settled')), 1_000),
    ),
  ])
}

describe("serverReadFetch through Next's fetch layers", () => {
  it('reaches the origin a second time in a request render, past the per-render memo', async () => {
    const { patched, origin, endRender } = renderFetch({
      workUnitType: 'request',
      isStaticGeneration: false,
    })
    const init = { headers: {}, next: { revalidate: 3600 } }
    try {
      const response = await settleWithin(serverReadFetch(URL_, init, patched))
      expect(response.status).toBe(200)
      expect(origin.calls).toBe(2)

      // The memo is live: a plain repeat of the first request is handed the
      // first attempt's stored rejection without reaching the origin.
      await expect(patched(URL_, { ...init })).rejects.toBe(origin.firstError)
      expect(origin.calls).toBe(2)
    } finally {
      endRender()
    }
  })

  it('reaches the origin a second time in a prerender and leaves the caller options intact', async () => {
    const { patched, origin, endRender } = renderFetch({
      workUnitType: 'prerender',
      isStaticGeneration: true,
    })
    const init = { headers: {}, next: { revalidate: 3600 } }
    try {
      const response = await settleWithin(serverReadFetch(URL_, init, patched))
      expect(response.status).toBe(200)
      expect(origin.calls).toBe(2)
      expect(init.next).toEqual({ revalidate: 3600 })
    } finally {
      endRender()
    }
  })

  it('reaches the origin a second time on a stale Data Cache refresh, where the signal is stripped', async () => {
    const { patched, origin, endRender } = renderFetch({
      workUnitType: 'prerender',
      isStaticGeneration: true,
      incrementalCache: staleDataCache(),
    })
    const init = {
      headers: {},
      next: { revalidate: 3600 },
      signal: AbortSignal.timeout(5_000),
    }
    try {
      const response = await settleWithin(serverReadFetch(URL_, init, patched))
      expect(response.status).toBe(200)
      expect(origin.calls).toBe(2)
    } finally {
      endRender()
    }
  })
})
