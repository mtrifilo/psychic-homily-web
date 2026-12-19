import { describe, expect, it, vi } from 'vitest'
import { fetchFailed } from '@/test/fetchFailed'
import { serverReadFetch } from './serverReadFetch'

const URL_ = 'https://api.example.test/artists/the-rebel-lounge'

const ok = () => new Response('{}', { status: 200 })

describe('serverReadFetch', () => {
  it('returns the first response and makes one request when it succeeds', async () => {
    const response = ok()
    const fetchImpl = vi.fn().mockResolvedValue(response)

    await expect(serverReadFetch(URL_, {}, fetchImpl)).resolves.toBe(response)
    expect(fetchImpl).toHaveBeenCalledTimes(1)
  })

  it('never retries an HTTP status, a 429 included', async () => {
    for (const status of [404, 429, 500, 503]) {
      const response = new Response(null, { status })
      const fetchImpl = vi.fn().mockResolvedValue(response)

      await expect(serverReadFetch(URL_, {}, fetchImpl)).resolves.toBe(response)
      expect(fetchImpl).toHaveBeenCalledTimes(1)
    }
  })

  it.each(['ECONNRESET', 'EPIPE', 'UND_ERR_SOCKET'])(
    'retries once after a %s on a reused connection and returns the second response',
    async code => {
      const response = ok()
      const fetchImpl = vi
        .fn()
        .mockRejectedValueOnce(fetchFailed(code))
        .mockResolvedValueOnce(response)

      await expect(serverReadFetch(URL_, {}, fetchImpl)).resolves.toBe(response)
      expect(fetchImpl).toHaveBeenCalledTimes(2)
      expect(fetchImpl.mock.calls[1][0]).toBe(URL_)
    },
  )

  it('returns the retry response as is when the retry answers with an error status', async () => {
    const response = new Response(null, { status: 429 })
    const fetchImpl = vi
      .fn()
      .mockRejectedValueOnce(fetchFailed('ECONNRESET'))
      .mockResolvedValueOnce(response)

    await expect(serverReadFetch(URL_, {}, fetchImpl)).resolves.toBe(response)
    expect(fetchImpl).toHaveBeenCalledTimes(2)
  })

  it('rejects with the second error, after exactly two requests, when both attempts fail', async () => {
    const first = fetchFailed('ECONNRESET')
    const second = fetchFailed('ECONNRESET')
    const fetchImpl = vi
      .fn()
      .mockRejectedValueOnce(first)
      .mockRejectedValueOnce(second)
      .mockResolvedValue(ok())

    await expect(serverReadFetch(URL_, {}, fetchImpl)).rejects.toBe(second)
    expect(fetchImpl).toHaveBeenCalledTimes(2)
  })

  it.each([
    ['a refused connect', fetchFailed('ECONNREFUSED')],
    ['a connect timeout', fetchFailed('UND_ERR_CONNECT_TIMEOUT')],
    ['a DNS failure', fetchFailed('ENOTFOUND')],
    ['a fetch failure with no cause', new TypeError('fetch failed')],
    ['a plain Error carrying a reset code', Object.assign(new Error('read ECONNRESET'), { code: 'ECONNRESET' })],
    ['a timeout', new DOMException('The operation was aborted due to timeout', 'TimeoutError')],
    ['an abort', new DOMException('This operation was aborted', 'AbortError')],
  ])('does not retry %s', async (_label, error) => {
    const fetchImpl = vi.fn().mockRejectedValueOnce(error).mockResolvedValue(ok())

    await expect(serverReadFetch(URL_, {}, fetchImpl)).rejects.toBe(error)
    expect(fetchImpl).toHaveBeenCalledTimes(1)
  })

  it('does not retry when the caller signal has already aborted', async () => {
    const controller = new AbortController()
    const error = fetchFailed('ECONNRESET')
    const fetchImpl = vi.fn().mockImplementationOnce(async () => {
      controller.abort()
      throw error
    })

    await expect(
      serverReadFetch(URL_, { signal: controller.signal }, fetchImpl),
    ).rejects.toBe(error)
    expect(fetchImpl).toHaveBeenCalledTimes(1)
  })

  it('sends the retry with the same options and the caller signal, so one budget covers both', async () => {
    const signal = new AbortController().signal
    const init = {
      headers: { 'X-Test': '1' },
      next: { revalidate: 60 },
      signal,
    }
    const fetchImpl = vi
      .fn()
      .mockRejectedValueOnce(fetchFailed('ECONNRESET'))
      .mockResolvedValueOnce(ok())

    await serverReadFetch(URL_, init, fetchImpl)

    expect(fetchImpl.mock.calls[0][1]).toEqual(init)
    expect(fetchImpl.mock.calls[1][1]).toEqual({ ...init, keepalive: true })
    expect(fetchImpl.mock.calls[1][1].signal).toBe(signal)
  })

  // Next's patched fetch runs `delete init.next` on the object it is handed
  // during static generation.
  it('keeps the cache config on the retry when the first attempt mutated its options', async () => {
    const init = { headers: { 'X-Test': '1' }, next: { revalidate: 60 } }
    const fetchImpl = vi
      .fn()
      .mockImplementationOnce(async (_url: string, firstInit: RequestInit & { next?: unknown }) => {
        delete firstInit.next
        throw fetchFailed('ECONNRESET')
      })
      .mockResolvedValueOnce(ok())

    await serverReadFetch(URL_, init, fetchImpl)

    expect(init.next).toEqual({ revalidate: 60 })
    expect(fetchImpl.mock.calls[1][1].next).toEqual({ revalidate: 60 })
  })

  it("marks only the retry keepalive, so Next's per-render fetch memo cannot replay the first attempt's rejection", async () => {
    const init = { headers: { 'X-Test': '1' }, next: { revalidate: 60 } }
    const fetchImpl = vi
      .fn()
      .mockRejectedValueOnce(fetchFailed('ECONNRESET'))
      .mockResolvedValueOnce(ok())

    await serverReadFetch(URL_, init, fetchImpl)

    expect(fetchImpl.mock.calls[0][1]).not.toHaveProperty('keepalive')
    expect(fetchImpl.mock.calls[1][1].keepalive).toBe(true)
  })

  it('uses the global fetch when no implementation is passed', async () => {
    const response = ok()
    const globalFetch = vi.fn().mockResolvedValue(response)
    vi.stubGlobal('fetch', globalFetch)
    try {
      await expect(serverReadFetch(URL_)).resolves.toBe(response)
      expect(globalFetch).toHaveBeenCalledWith(URL_, {})
    } finally {
      vi.unstubAllGlobals()
    }
  })
})
