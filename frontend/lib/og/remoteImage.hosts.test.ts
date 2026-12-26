import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { URL as PlatformURL } from 'node:url'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { BLOCKED_HOST_NAMES, BLOCKED_HOST_SUFFIXES, loadRemoteImage } from './remoteImage'

/**
 * The backend's write-time check reads the same table
 * (backend/internal/utils/urlguard/host_spellings_test.go), so a host gets one
 * class on both sides. The columns are described there, on `hostSpelling`.
 */
const table = JSON.parse(
  readFileSync(
    join(__dirname, '../../../backend/internal/utils/urlguard/testdata/host_spellings.json'),
    'utf8'
  )
) as {
  blockedNames: string[]
  blockedSuffixes: string[]
  cases: { group: string; host: string; parsed: string | null; public: boolean }[]
}

function parsedHost(parser: typeof URL | typeof PlatformURL, host: string): string | null {
  try {
    return new parser(`https://${host}/`).hostname
  } catch {
    return null
  }
}

/** Answers every request itself, so no test here reaches the network. */
function stubFetch(answer: (url: URL) => Response) {
  const spy = vi.fn(async (input: string | URL | Request) => answer(new URL(String(input))))
  vi.stubGlobal('fetch', spy)
  return spy
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('the blocked names', () => {
  it('are the backend lists', () => {
    expect([...BLOCKED_HOST_NAMES].sort()).toEqual([...table.blockedNames].sort())
    expect([...BLOCKED_HOST_SUFFIXES].sort()).toEqual([...table.blockedSuffixes].sort())
  })
})

describe('the shared host spellings', () => {
  it('has cases', () => {
    expect(table.cases.length).toBeGreaterThan(0)
  })

  for (const { group, host, parsed, public: isPublic } of table.cases) {
    const label = `${group}: ${encodeURI(host)}`

    it(`${label} parses as the table says`, () => {
      // The test environment brings its own parser, so the platform's is read too.
      expect(parsedHost(PlatformURL, host)).toBe(parsed)
      expect(parsedHost(URL, host)).toBe(parsed)
    })

    it(`${label} is ${isPublic ? 'requested' : 'not requested'}`, async () => {
      const spy = stubFetch(() => new Response(null, { status: 404 }))
      await loadRemoteImage(`https://${host}/flyer.png`)
      expect(spy).toHaveBeenCalledTimes(isPublic ? 1 : 0)
    })
  }

  it('get the same class as a redirect target', async () => {
    for (const { host, parsed, public: isPublic } of table.cases) {
      // A Location the parser refuses is not a hop at all.
      if (parsed === null) continue
      // A header holds ASCII only, so the rest travels percent-encoded.
      const location = `https://${host.replace(/[^\x00-\x7f]+/g, encodeURIComponent)}/flyer.png`
      const spy = stubFetch(url =>
        url.hostname === 'start.example.com'
          ? new Response(null, { status: 302, headers: { location } })
          : new Response(null, { status: 404 })
      )
      await loadRemoteImage('https://start.example.com/flyer.png')
      expect({ host, requests: spy.mock.calls.length }).toEqual({
        host,
        requests: isPublic ? 2 : 1,
      })
    }
  })
})
