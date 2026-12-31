import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import * as Sentry from '@sentry/nextjs'
import { reportNetworkFailure } from './network-failure-telemetry'

vi.mock('@sentry/nextjs', () => ({ captureException: vi.fn() }))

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
  ])('sends %s as %s', (path, route) => {
    report('POST', path)
    expect(sent()[0][1]).toMatchObject({ extra: { endpoint: route } })
    expect(JSON.stringify(sent()[0][1])).not.toContain('oneida')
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
