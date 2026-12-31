import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as Sentry from '@sentry/nextjs'
import {
  reportNetworkFailure,
  scrubNetworkFailurePage,
} from './network-failure-telemetry'

let release: string | undefined = 'release-1'
vi.mock('@sentry/nextjs', () => ({
  captureException: vi.fn(),
  getClient: () => ({ getOptions: () => ({ release }) }),
}))

const error = new TypeError('Load failed')
const report = (method: string, endpointPath: string) =>
  reportNetworkFailure({
    method,
    endpointPath,
    isAuthEndpoint: endpointPath.startsWith('/auth/'),
    error,
  })
const sent = () => vi.mocked(Sentry.captureException).mock.calls
const fingerprints = () =>
  sent().map(call => (call[1] as { fingerprint?: string[] }).fingerprint)

describe('reportNetworkFailure', () => {
  beforeEach(() => vi.mocked(Sentry.captureException).mockClear())
  afterEach(() => vi.restoreAllMocks())

  it.each(['POST', 'PUT', 'PATCH', 'DELETE', 'post'])(
    'reports a failed %s once',
    method => {
      report(method, '/me/notifications/mark-read')
      expect(sent()).toHaveLength(1)
      expect(sent()[0]).toEqual([
        error,
        {
          level: 'error',
          tags: {
            service: 'api',
            error_type: 'network_failure',
            method: method.toUpperCase(),
          },
          extra: { endpoint: '/me/notifications/mark-read' },
          fingerprint: [
            'network-failure',
            'release-1',
            method.toUpperCase(),
            '/me/notifications/mark-read',
          ],
        },
      ])
    }
  )

  it('leaves reads alone, except auth reads', () => {
    report('GET', '/shows')
    report('HEAD', '/shows')
    report('POST', '/shows/saves/batch')
    report('POST', '/releases/saves/batch')
    report('POST', '/follows/batch')
    expect(sent()).toHaveLength(0)

    report('GET', '/auth/profile')
    expect(sent()).toHaveLength(1)
    expect(sent()[0][1]).toMatchObject({ tags: { service: 'auth' } })
  })

  it('reports nothing while the browser is offline', () => {
    vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false)
    report('POST', '/me/notifications/mark-read')
    report('GET', '/auth/profile')
    expect(sent()).toHaveLength(0)
  })

  it('makes one issue per method and route', () => {
    report('POST', '/shows/12/report')
    report('POST', '/shows/34/report')
    report('DELETE', '/shows/12/report')
    report('POST', '/shows/12/cancelled')
    const [first, second, otherMethod, otherRoute] = fingerprints()
    expect(second).toEqual(first)
    expect(otherMethod).not.toEqual(first)
    expect(otherRoute).not.toEqual(first)
  })

  it.each([
    ['/collections/oneida-live/items', '/collections/:slug/items'],
    ['/scenes/phoenix-az/follow', '/scenes/:slug/follow'],
    ['/users/oneida/follow', '/users/:slug/follow'],
    ['/admin/scenes/oneida/tagline', '/admin/scenes/:slug/tagline'],
    [`/collections/oneida-${'x'.repeat(130)}/like`, '/collections/:slug/like'],
    ['/collections/oneida?q=oneida', '/collections/:slug'],
    [
      '/festivals/3/cancelled-days/2026-07-04',
      '/festivals/:id/cancelled-days/:date',
    ],
  ])('sends %s as %s', (path, route) => {
    report('POST', path)
    expect(sent()[0][1]).toMatchObject({ extra: { endpoint: route } })
    expect(JSON.stringify(sent()[0][1])).not.toContain('oneida')
  })

  it('makes a new issue for a new release', () => {
    report('POST', '/shows/12/report')
    release = 'release-2'
    report('POST', '/shows/12/report')
    release = 'release-1'
    const [before, after] = fingerprints()
    expect(after).not.toEqual(before)
  })

  it('keeps a route that only looks like a slug', () => {
    report('POST', '/collections/resolve-items')
    report('GET', '/auth/collections/contains')
    expect(sent().map(call => call[1])).toMatchObject([
      { extra: { endpoint: '/collections/resolve-items' } },
      { extra: { endpoint: '/auth/collections/contains' } },
    ])
  })

  it('never throws into the request that failed', () => {
    vi.mocked(Sentry.captureException).mockImplementationOnce(() => {
      throw new Error('Sentry is broken')
    })
    expect(() => report('POST', '/shows/12/report')).not.toThrow()
  })

  it('sends no query string', () => {
    report('POST', '/auth/verify-email/confirm?token=secret')
    expect(JSON.stringify(sent()[0][1])).not.toContain('secret')
  })
})

describe('scrubNetworkFailurePage', () => {
  const event = (error_type: string) =>
    ({
      type: undefined,
      tags: { error_type },
      request: {
        url: 'https://site.test/collections/oneida-live?search=oneida#x',
        headers: { Referer: 'https://site.test/users/oneida', 'User-Agent': 'UA' },
      },
    }) as const

  it('leaves the page as a route, without its referrer', () => {
    expect(scrubNetworkFailurePage(event('network_failure')).request).toEqual({
      url: '/collections/:slug',
      headers: { 'User-Agent': 'UA' },
    })
  })

  it('leaves other events alone', () => {
    const other = event('rate_limited')
    expect(scrubNetworkFailurePage(other)).toBe(other)
  })
})
