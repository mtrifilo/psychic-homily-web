import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { revalidatePath } from 'next/cache'
import * as Sentry from '@sentry/nextjs'
import {
  MAX_BODY_BYTES,
  MAX_ENTITIES_PER_REQUEST,
  isAuthorized,
  parseRevalidateBody,
  resetUnconfiguredReportForTest,
  revalidateEntities,
} from './internal-revalidate'

vi.mock('next/cache', () => ({
  revalidatePath: vi.fn(),
}))

const mockRevalidatePath = vi.mocked(revalidatePath)
const mockCaptureMessage = vi.mocked(Sentry.captureMessage)

// Realistic shape: the backend refuses to boot with a secret under 32 chars.
const SECRET = 'a'.repeat(40)
const REFRESH_SECRET = 'r'.repeat(40)

beforeEach(() => {
  vi.resetAllMocks()
  // The unconfigured-secret warning is latched at module scope, so it has to
  // be unlatched per test or only the first one would observe it.
  resetUnconfiguredReportForTest()
  // Start every test with neither secret set, whatever the shell exports.
  vi.stubEnv('INTERNAL_API_SECRET', '')
  vi.stubEnv('PAGE_REFRESH_SECRET', '')
})

afterEach(() => {
  vi.unstubAllEnvs()
})

/** Every path revalidated during the current test. */
function revalidated(): string[] {
  return mockRevalidatePath.mock.calls.map(([path]) => path as string)
}

describe('isAuthorized', () => {
  it('accepts the configured secret', () => {
    vi.stubEnv('INTERNAL_API_SECRET', SECRET)
    expect(isAuthorized(SECRET)).toBe(true)
  })

  it('rejects a wrong secret of the same length', () => {
    vi.stubEnv('INTERNAL_API_SECRET', SECRET)
    expect(isAuthorized('b'.repeat(40))).toBe(false)
  })

  it('rejects a secret of a different length without throwing', () => {
    vi.stubEnv('INTERNAL_API_SECRET', SECRET)
    // timingSafeEqual throws on length mismatch; hashing both sides first is
    // what keeps this a plain false rather than a 500 (and a length oracle).
    expect(isAuthorized('short')).toBe(false)
    expect(isAuthorized('a'.repeat(400))).toBe(false)
  })

  it('rejects a missing or empty header', () => {
    vi.stubEnv('INTERNAL_API_SECRET', SECRET)
    expect(isAuthorized(null)).toBe(false)
    expect(isAuthorized(undefined)).toBe(false)
    expect(isAuthorized('')).toBe(false)
  })

  it('rejects everything when neither secret is configured, and reports it', () => {
    expect(isAuthorized(SECRET)).toBe(false)
    expect(isAuthorized(REFRESH_SECRET)).toBe(false)
    expect(isAuthorized('')).toBe(false)
    expect(isAuthorized(null)).toBe(false)
    expect(mockCaptureMessage).toHaveBeenCalledWith(
      expect.stringContaining('INTERNAL_API_SECRET and PAGE_REFRESH_SECRET unset'),
      expect.objectContaining({ level: 'warning' })
    )
  })

  it('treats a truly unset variable like an empty one', () => {
    vi.stubEnv('INTERNAL_API_SECRET', undefined)
    vi.stubEnv('PAGE_REFRESH_SECRET', undefined)
    expect(isAuthorized(SECRET)).toBe(false)
    expect(isAuthorized('')).toBe(false)
    expect(mockCaptureMessage).toHaveBeenCalledTimes(1)
  })

  it('reports an unconfigured secret only once, however many requests come', () => {
    // Otherwise anyone who finds the URL turns a request loop into unbounded
    // Sentry volume against a deployment that merely forgot the env var.
    for (let i = 0; i < 50; i++) isAuthorized(SECRET)
    expect(mockCaptureMessage).toHaveBeenCalledTimes(1)
  })

  it('does not report when either secret is configured', () => {
    vi.stubEnv('INTERNAL_API_SECRET', SECRET)
    isAuthorized('wrong')
    isAuthorized(null)
    vi.stubEnv('INTERNAL_API_SECRET', '')
    vi.stubEnv('PAGE_REFRESH_SECRET', REFRESH_SECRET)
    isAuthorized('wrong')
    isAuthorized(null)
    expect(mockCaptureMessage).not.toHaveBeenCalled()
  })
})

describe('isAuthorized with PAGE_REFRESH_SECRET', () => {
  it('accepts the refresh secret when it is the only one set', () => {
    vi.stubEnv('PAGE_REFRESH_SECRET', REFRESH_SECRET)
    expect(isAuthorized(REFRESH_SECRET)).toBe(true)
  })

  it('accepts the internal secret when it is the only one set', () => {
    vi.stubEnv('INTERNAL_API_SECRET', SECRET)
    expect(isAuthorized(SECRET)).toBe(true)
    expect(isAuthorized(REFRESH_SECRET)).toBe(false)
  })

  it('rejects the internal secret when only the refresh secret is set', () => {
    vi.stubEnv('PAGE_REFRESH_SECRET', REFRESH_SECRET)
    expect(isAuthorized(SECRET)).toBe(false)
  })

  it('accepts either secret when both are set', () => {
    vi.stubEnv('INTERNAL_API_SECRET', SECRET)
    vi.stubEnv('PAGE_REFRESH_SECRET', REFRESH_SECRET)
    expect(isAuthorized(SECRET)).toBe(true)
    expect(isAuthorized(REFRESH_SECRET)).toBe(true)
  })

  it('accepts both secrets when they hold the same value', () => {
    vi.stubEnv('INTERNAL_API_SECRET', SECRET)
    vi.stubEnv('PAGE_REFRESH_SECRET', SECRET)
    expect(isAuthorized(SECRET)).toBe(true)
  })

  it('rejects a wrong value, of the same or a different length', () => {
    vi.stubEnv('INTERNAL_API_SECRET', SECRET)
    vi.stubEnv('PAGE_REFRESH_SECRET', REFRESH_SECRET)
    expect(isAuthorized('b'.repeat(40))).toBe(false)
    expect(isAuthorized('short')).toBe(false)
    expect(isAuthorized(SECRET + REFRESH_SECRET)).toBe(false)
  })

  it('never lets an empty refresh secret authorize an empty or missing header', () => {
    vi.stubEnv('INTERNAL_API_SECRET', SECRET)
    vi.stubEnv('PAGE_REFRESH_SECRET', '')
    expect(isAuthorized('')).toBe(false)
    expect(isAuthorized(null)).toBe(false)
    expect(isAuthorized(undefined)).toBe(false)
  })

  it('never lets an empty internal secret authorize an empty or missing header', () => {
    vi.stubEnv('INTERNAL_API_SECRET', '')
    vi.stubEnv('PAGE_REFRESH_SECRET', REFRESH_SECRET)
    expect(isAuthorized('')).toBe(false)
    expect(isAuthorized(null)).toBe(false)
    expect(isAuthorized(undefined)).toBe(false)
  })
})

describe('parseRevalidateBody', () => {
  it('accepts a well-formed envelope', () => {
    const parsed = parseRevalidateBody(
      JSON.stringify({ entities: [{ type: 'show', slug: 'a-show' }] })
    )
    expect(parsed).toEqual({ entities: [{ type: 'show', slug: 'a-show' }] })
  })

  it('accepts an empty batch', () => {
    expect(parseRevalidateBody('{"entities":[]}')).toEqual({ entities: [] })
  })

  it('rejects non-JSON', () => {
    expect(parseRevalidateBody('not json')).toEqual({
      error: 'Invalid JSON body',
    })
  })

  it('rejects a JSON scalar or array envelope', () => {
    expect(parseRevalidateBody('"hi"')).toHaveProperty('error')
    expect(parseRevalidateBody('[]')).toHaveProperty('error')
    expect(parseRevalidateBody('null')).toHaveProperty('error')
  })

  it('rejects a missing or non-array entities field', () => {
    expect(parseRevalidateBody('{}')).toEqual({
      error: 'Expected an "entities" array',
    })
    expect(parseRevalidateBody('{"entities":"show"}')).toEqual({
      error: 'Expected an "entities" array',
    })
  })

  it('rejects a batch over the cap', () => {
    const entities = Array.from({ length: MAX_ENTITIES_PER_REQUEST + 1 }, () => ({
      type: 'show',
      slug: 'a-show',
    }))
    expect(parseRevalidateBody(JSON.stringify({ entities }))).toEqual({
      error: `Too many entities (max ${MAX_ENTITIES_PER_REQUEST} per request)`,
    })
  })

  it('accepts a batch exactly at the cap', () => {
    const entities = Array.from({ length: MAX_ENTITIES_PER_REQUEST }, () => ({
      type: 'show',
      slug: 'a-show',
    }))
    expect(parseRevalidateBody(JSON.stringify({ entities }))).not.toHaveProperty(
      'error'
    )
  })

  it('rejects an oversized body before parsing it', () => {
    const oversized = `{"entities":[],"pad":"${'x'.repeat(MAX_BODY_BYTES)}"}`
    expect(parseRevalidateBody(oversized)).toEqual({
      error: `Body exceeds ${MAX_BODY_BYTES} bytes`,
    })
  })
})

describe('revalidateEntities', () => {
  it('revalidates a show detail page and the surfaces its data feeds', () => {
    const result = revalidateEntities([{ type: 'show', slug: 'a-big-gig' }])

    expect(revalidated()).toEqual(
      expect.arrayContaining([
        '/shows/a-big-gig',
        '/shows',
        '/artists',
        '/venues',
        '/scenes',
        '/scenes/[slug]',
      ])
    )
    expect(result).toEqual({
      accepted: 1,
      skipped: 0,
      paths: revalidated().length,
    })
  })

  it('revalidates an artist page without touching the rename cascade', () => {
    // The cascade wipes whole route caches. A plain ingest edit did not change
    // any name another page embedded, so it must not pay that cost.
    revalidateEntities([{ type: 'artist', slug: 'bright-eyes' }])

    const paths = revalidated()
    expect(paths).toEqual(
      expect.arrayContaining(['/artists/bright-eyes', '/artists'])
    )
    expect(paths).not.toContain('/shows/[slug]')
    expect(paths).not.toContain('/releases/[slug]')
    expect(paths).not.toContain('/labels/[slug]')
    expect(paths).not.toContain('/collections/[slug]')
  })

  it('adds the rename cascade when the caller reports a rename', () => {
    revalidateEntities([
      { type: 'artist', slug: 'bright-eyes', renamed: true },
    ])

    expect(revalidated()).toEqual(
      expect.arrayContaining([
        '/artists/bright-eyes',
        '/artists',
        '/shows',
        '/shows/[slug]',
        '/releases/[slug]',
        '/labels/[slug]',
        '/collections/[slug]',
      ])
    )
  })

  it('adds the label pages to a release rename cascade', () => {
    revalidateEntities([
      { type: 'release', slug: 'fevers-and-mirrors', renamed: true },
    ])

    expect(revalidated()).toEqual(
      expect.arrayContaining([
        '/releases/fevers-and-mirrors',
        '/labels/[slug]',
        '/collections/[slug]',
      ])
    )
  })

  it('treats a non-boolean renamed as not renamed', () => {
    // Dropping the entry over a bad flag would lose a revalidation the entity
    // genuinely needs; the cheaper reading wins.
    const result = revalidateEntities([
      { type: 'artist', slug: 'bright-eyes', renamed: 'yes' },
    ])

    expect(result.accepted).toBe(1)
    expect(revalidated()).not.toContain('/shows/[slug]')
  })

  it('revalidates the scene list for a venue (per-city venue counts)', () => {
    revalidateEntities([{ type: 'venue', slug: 'the-rebel-lounge' }])

    expect(revalidated()).toEqual(
      expect.arrayContaining(['/venues/the-rebel-lounge', '/venues', '/scenes'])
    )
  })

  it('revalidates each shared path only once across a batch', () => {
    revalidateEntities([
      { type: 'show', slug: 'gig-one' },
      { type: 'show', slug: 'gig-two' },
      { type: 'show', slug: 'gig-three' },
    ])

    const paths = revalidated()
    expect(new Set(paths).size).toBe(paths.length)
    expect(paths).toEqual(
      expect.arrayContaining(['/shows/gig-one', '/shows/gig-two', '/shows/gig-three'])
    )
    expect(paths.filter((path) => path === '/shows')).toHaveLength(1)
  })

  it('does nothing for an empty batch', () => {
    expect(revalidateEntities([])).toEqual({
      accepted: 0,
      skipped: 0,
      paths: 0,
    })
    expect(mockRevalidatePath).not.toHaveBeenCalled()
  })

  it('skips unknown entity types', () => {
    const result = revalidateEntities([
      { type: 'user', slug: 'mtrifilo' },
      { type: 'constructor', slug: 'nope' },
      { type: '__proto__', slug: 'nope' },
    ])

    expect(result.accepted).toBe(0)
    expect(result.skipped).toBe(3)
    expect(mockRevalidatePath).not.toHaveBeenCalled()
  })

  it('skips slugs that are not backend slug shape', () => {
    const result = revalidateEntities([
      { type: 'show', slug: '../../../etc/passwd' },
      { type: 'show', slug: 'a/b' },
      { type: 'show', slug: '[slug]' },
      { type: 'show', slug: 'Trailing-Caps' },
      { type: 'show', slug: '-leading-hyphen' },
      { type: 'show', slug: 'trailing-hyphen-' },
      { type: 'show', slug: 'double--hyphen' },
      { type: 'show', slug: '' },
      { type: 'show', slug: `${'a'.repeat(201)}` },
      { type: 'show', slug: 'ok\nnewline' },
      { type: 'show', slug: 42 },
      { type: 'show' },
      null,
      'a-show',
    ])

    expect(result.accepted).toBe(0)
    expect(result.skipped).toBe(14)
    expect(mockRevalidatePath).not.toHaveBeenCalled()
  })

  it('revalidates the good entries in a batch that also has bad ones', () => {
    const result = revalidateEntities([
      { type: 'show', slug: 'a-real-show' },
      { type: 'nonsense', slug: 'whatever' },
    ])

    expect(result).toMatchObject({ accepted: 1, skipped: 1 })
    expect(revalidated()).toContain('/shows/a-real-show')
    expect(mockCaptureMessage).toHaveBeenCalledWith(
      expect.stringContaining('skipped unusable entities'),
      expect.objectContaining({ level: 'warning' })
    )
  })

  it('passes dynamic route patterns through as patterns, not literal paths', () => {
    revalidateEntities([{ type: 'show', slug: 'a-big-gig' }])

    // safeRevalidatePath must call revalidatePath(pattern, 'page') for
    // bracketed routes and revalidatePath(path) for concrete ones.
    expect(mockRevalidatePath).toHaveBeenCalledWith('/scenes/[slug]', 'page')
    expect(mockRevalidatePath).toHaveBeenCalledWith('/shows/a-big-gig')
    expect(mockRevalidatePath).toHaveBeenCalledWith('/shows')
  })
})
