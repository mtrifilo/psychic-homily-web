import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, renderHook, waitFor } from '@testing-library/react'
import { onlineManager } from '@tanstack/react-query'
import { renderToString } from 'react-dom/server'
import { createTestQueryClient, createWrapperWithClient } from '@/test/utils'
import { GEO_CACHE_KEY } from '@/lib/geo-client'
import { useVisitorGeo } from './useVisitorGeo'

const PLACE = { city: 'Testville', state: 'ZZ' }

function answer(geo: unknown): Response {
  return new Response(JSON.stringify({ geo }), { status: 200 })
}

/** One page load: every surface mounted through it shares a query cache. */
function pageLoad() {
  const wrapper = createWrapperWithClient(createTestQueryClient())
  return {
    wrapper,
    mount: (enabled = true) =>
      renderHook((on: boolean) => useVisitorGeo(on), {
        wrapper,
        initialProps: enabled,
      }),
  }
}

describe('useVisitorGeo', () => {
  beforeEach(() => window.sessionStorage.clear())

  afterEach(() => {
    vi.restoreAllMocks()
    onlineManager.setOnline(true)
    window.sessionStorage.clear()
  })

  it('makes one request for several surfaces on one page', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValue(answer(PLACE))
    const page = pageLoad()
    const first = page.mount()
    const second = page.mount()

    await waitFor(() => expect(first.result.current).toEqual(PLACE))
    await waitFor(() => expect(second.result.current).toEqual(PLACE))
    expect(fetchSpy).toHaveBeenCalledTimes(1)
  })

  it('asks nothing and says nothing while not enabled, even with a cached answer', () => {
    window.sessionStorage.setItem(GEO_CACHE_KEY, JSON.stringify({ geo: PLACE }))
    const fetchSpy = vi.spyOn(globalThis, 'fetch')
    const { result, rerender } = pageLoad().mount(false)
    expect(result.current).toBeUndefined()

    rerender(true)
    expect(result.current).toEqual(PLACE)
    expect(fetchSpy).not.toHaveBeenCalled()
  })

  it('keeps a refusal for the session as "no city"', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('no', { status: 500 }))
    const { result } = pageLoad().mount()

    await waitFor(() => expect(result.current).toBeNull())
    expect(window.sessionStorage.getItem(GEO_CACHE_KEY)).toBe('{"geo":null}')
  })

  it('asks again for a surface mounted after a failure, without moving the one that settled', async () => {
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockRejectedValueOnce(new TypeError('Failed to fetch'))
      .mockResolvedValueOnce(answer(PLACE))
    const page = pageLoad()
    const settled = page.mount()
    await waitFor(() => expect(settled.result.current).toBeNull())
    expect(window.sessionStorage.getItem(GEO_CACHE_KEY)).toBeNull()

    const later = page.mount()
    expect(later.result.current).toBeUndefined()
    await waitFor(() => expect(later.result.current).toEqual(PLACE))
    expect(settled.result.current).toBeNull()
    expect(fetchSpy).toHaveBeenCalledTimes(2)
  })

  it('settles while the browser reports itself offline', async () => {
    onlineManager.setOnline(false)
    vi.spyOn(globalThis, 'fetch').mockRejectedValue(new TypeError('Failed to fetch'))
    const { result } = pageLoad().mount()
    await waitFor(() => expect(result.current).toBeNull())
  })

  it('gives the request a deadline', async () => {
    const deadline = new AbortController()
    vi.spyOn(AbortSignal, 'timeout').mockReturnValue(deadline.signal)
    vi.spyOn(globalThis, 'fetch').mockImplementation(
      (_url, init) =>
        new Promise((_resolve, reject) => {
          init?.signal?.addEventListener('abort', () => reject(init.signal?.reason))
        }),
    )
    const { result } = pageLoad().mount()
    expect(result.current).toBeUndefined()

    act(() => deadline.abort(new DOMException('timed out', 'TimeoutError')))
    await waitFor(() => expect(result.current).toBeNull())
  })

  it('makes no request during a server render', () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch')
    const { wrapper: Wrapper } = pageLoad()
    function Probe() {
      return <p>{String(useVisitorGeo(true))}</p>
    }
    const html = renderToString(
      <Wrapper>
        <Probe />
      </Wrapper>,
    )
    expect(html).toContain('undefined')
    expect(fetchSpy).not.toHaveBeenCalled()
  })
})
