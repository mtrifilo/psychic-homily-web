import { describe, it, expect, vi, afterEach } from 'vitest'
import { NextRequest } from 'next/server'
import * as Sentry from '@sentry/nextjs'
import { BANDCAMP_UNREACHABLE_HEADER } from '@/lib/bandcamp'
import { GET } from './route'

// Sentry is a no-op in tests; mock so the failure paths don't reach the SDK.
vi.mock('@sentry/nextjs', () => ({
  captureMessage: vi.fn(),
  captureException: vi.fn(),
}))

let fetchSpy: ReturnType<typeof vi.spyOn> | undefined

afterEach(() => {
  fetchSpy?.mockRestore()
  fetchSpy = undefined
  vi.clearAllMocks()
})

function getRequest(url?: string) {
  const target = url
    ? `http://localhost:3000/api/bandcamp/album-id?url=${encodeURIComponent(url)}`
    : 'http://localhost:3000/api/bandcamp/album-id'
  return new NextRequest(target)
}

describe('GET /api/bandcamp/album-id', () => {
  it('returns { kind, id } for a resolvable track URL', async () => {
    const trackPage =
      '<div data-embed="{&quot;tralbum_param&quot;:{&quot;name&quot;:&quot;track&quot;,&quot;value&quot;:777}}"></div>'
    fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValue(new Response(trackPage, { status: 200 }))

    const res = await GET(getRequest('https://x.bandcamp.com/track/song'))

    expect(res.status).toBe(200)
    expect(await res.json()).toEqual({ kind: 'track', id: '777' })
  })

  it('returns 400 when the url param is missing', async () => {
    const res = await GET(getRequest())
    expect(res.status).toBe(400)
  })

  it('returns 400 for a non-Bandcamp URL', async () => {
    const res = await GET(getRequest('https://example.com/album/x'))
    expect(res.status).toBe(400)
  })

  it('blocks an SSRF substring-bypass URL with 400 and no outbound fetch', async () => {
    fetchSpy = vi.spyOn(globalThis, 'fetch')
    const res = await GET(
      getRequest('http://169.254.169.254/latest/meta-data/?x=bandcamp.com')
    )
    expect(res.status).toBe(400)
    expect(fetchSpy).not.toHaveBeenCalled()
  })

  it('keeps the success answer and its browser-only cache header', async () => {
    const albumPage =
      '<div data-embed="{&quot;tralbum_param&quot;:{&quot;name&quot;:&quot;album&quot;,&quot;value&quot;:42}}"></div>'
    fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValue(new Response(albumPage, { status: 200 }))

    const res = await GET(getRequest('https://x.bandcamp.com/album/live'))

    expect(res.status).toBe(200)
    expect(await res.json()).toEqual({ kind: 'album', id: '42' })
    expect(res.headers.get('Cache-Control')).toBe(
      'public, max-age=86400, stale-while-revalidate=604800'
    )
    expect(Sentry.captureMessage).not.toHaveBeenCalled()
  })

  describe('a dead link (both path types 404)', () => {
    it('answers 404 with a one-day cache header the CDN reads', async () => {
      fetchSpy = vi
        .spyOn(globalThis, 'fetch')
        .mockResolvedValue(new Response('nope', { status: 404 }))

      const res = await GET(getRequest('https://x.bandcamp.com/album/ghost'))

      expect(res.status).toBe(404)
      expect(res.headers.get('Cache-Control')).toBe(
        'public, max-age=86400, s-maxage=86400'
      )
      expect(res.headers.has(BANDCAMP_UNREACHABLE_HEADER)).toBe(false)
      // The input and its /track/ sibling, nothing more.
      expect(fetchSpy).toHaveBeenCalledTimes(2)
    })

    it('sends nothing to Sentry and logs one line naming the URL', async () => {
      fetchSpy = vi
        .spyOn(globalThis, 'fetch')
        .mockResolvedValue(new Response('nope', { status: 404 }))
      const info = vi.spyOn(console, 'info').mockImplementation(() => {})

      await GET(getRequest('https://x.bandcamp.com/album/ghost'))

      expect(Sentry.captureMessage).not.toHaveBeenCalled()
      expect(Sentry.captureException).not.toHaveBeenCalled()
      expect(info).toHaveBeenCalledTimes(1)
      expect(info).toHaveBeenCalledWith('bandcamp_embed_dead_link', {
        url: 'https://x.bandcamp.com/album/ghost',
      })
      info.mockRestore()
    })

    it.each([
      ['could not be reached', () => Promise.reject(timeoutError())],
      ['answered 503', () => Promise.resolve(new Response('down', { status: 503 }))],
    ])(
      'is an uncached, reported 404 when the sibling %s',
      async (_label, siblingAnswer) => {
        fetchSpy = vi
          .spyOn(globalThis, 'fetch')
          .mockResolvedValueOnce(new Response('nope', { status: 404 }))
          .mockImplementationOnce(siblingAnswer)
        const info = vi.spyOn(console, 'info').mockImplementation(() => {})

        const res = await GET(getRequest('https://x.bandcamp.com/album/maybe'))

        expect(res.status).toBe(404)
        expect(res.headers.get('Cache-Control')).toBeNull()
        expect(info).not.toHaveBeenCalled()
        expect(Sentry.captureMessage).toHaveBeenCalledTimes(1)
        expect(Sentry.captureMessage).toHaveBeenCalledWith(
          'Bandcamp embed resolve failed: Failed to fetch Bandcamp page: 404',
          expect.objectContaining({ level: 'warning' })
        )
        info.mockRestore()
      }
    )
  })

  it('reports a page with no embed id once, as an uncached 404', async () => {
    fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValue(new Response('<html>nothing</html>', { status: 200 }))

    const res = await GET(getRequest('https://x.bandcamp.com/album/empty'))

    expect(res.status).toBe(404)
    expect(res.headers.get('Cache-Control')).toBeNull()
    expect(Sentry.captureMessage).toHaveBeenCalledTimes(1)
    expect(Sentry.captureMessage).toHaveBeenCalledWith(
      'Bandcamp embed resolve failed: Could not extract embed ID from Bandcamp page',
      expect.objectContaining({ level: 'warning' })
    )
  })

  describe('a fetch that throws', () => {
    it.each([
      ['timeout', timeoutError(), undefined],
      [
        'redirect-refused',
        new TypeError('fetch failed', { cause: new Error('unexpected redirect') }),
        undefined,
      ],
      [
        'network',
        new TypeError('fetch failed', {
          cause: Object.assign(new Error('getaddrinfo ENOTFOUND x.bandcamp.com'), {
            code: 'ENOTFOUND',
          }),
        }),
        'ENOTFOUND',
      ],
    ] as const)(
      'answers an uncached 502 and sends one warning carrying the cause (%s)',
      async (cause, error, causeDetail) => {
        fetchSpy = vi.spyOn(globalThis, 'fetch').mockRejectedValue(error)

        const res = await GET(getRequest('https://x.bandcamp.com/album/far'))

        expect(res.status).toBe(502)
        expect(await res.json()).toEqual({ error: 'Failed to fetch Bandcamp page' })
        expect(res.headers.get('Cache-Control')).toBeNull()
        expect(res.headers.get(BANDCAMP_UNREACHABLE_HEADER)).toBe(cause)
        expect(Sentry.captureMessage).toHaveBeenCalledTimes(1)
        expect(Sentry.captureMessage).toHaveBeenCalledWith(
          'Bandcamp embed resolve failed: Failed to fetch Bandcamp page',
          {
            level: 'warning',
            tags: { service: 'bandcamp-scraper', cause },
            extra: { url: 'https://x.bandcamp.com/album/far', causeDetail },
          }
        )
      }
    )
  })

  it('surfaces any other upstream status uncached, reported as before', async () => {
    fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValue(new Response('down', { status: 503 }))

    const res = await GET(getRequest('https://x.bandcamp.com/album/down'))

    expect(res.status).toBe(503)
    expect(res.headers.get('Cache-Control')).toBeNull()
    expect(res.headers.has(BANDCAMP_UNREACHABLE_HEADER)).toBe(false)
    expect(Sentry.captureMessage).toHaveBeenCalledTimes(1)
    expect(Sentry.captureMessage).toHaveBeenCalledWith(
      'Bandcamp embed resolve failed: Failed to fetch Bandcamp page: 503',
      expect.objectContaining({ level: 'error' })
    )
  })

  it('caches no refusal of the allow-list', async () => {
    fetchSpy = vi.spyOn(globalThis, 'fetch')
    const res = await GET(getRequest('https://bandcamp.com.evil.test/album/x'))
    expect(res.status).toBe(400)
    expect(res.headers.get('Cache-Control')).toBeNull()
    expect(fetchSpy).not.toHaveBeenCalled()
  })
})

// The shape Node's fetch rejects with when its AbortSignal.timeout fires.
function timeoutError(): Error {
  return Object.assign(new Error('The operation was aborted due to timeout'), {
    name: 'TimeoutError',
  })
}
