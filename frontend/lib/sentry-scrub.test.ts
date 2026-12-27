import { describe, it, expect } from 'vitest'
import { SECRET_HEADER } from './internal-revalidate'
import { scrubSensitiveHeaders } from './sentry-scrub'
import { FIREWALL_KEY_HEADER } from './sitemap-monitor/fetch'
import { SERVER_READ_SECRET_HEADER } from './ssr/serverReadHeaders'

const BYPASS_VALUE = 'made-up-bypass-value'
const MONITOR_KEY_VALUE = 'made-up-monitor-key'
const SESSION_VALUE = 'made-up-session-token'
const VERCEL_JWT_VALUE = 'made-up-vercel-jwt'
const SECRET_VALUES = [BYPASS_VALUE, MONITOR_KEY_VALUE, SESSION_VALUE, VERCEL_JWT_VALUE]

function requestHeaders(): Record<string, string> {
  return {
    host: 'localhost:3000',
    'user-agent': 'curl/8',
    'x-vercel-protection-bypass': BYPASS_VALUE,
    'x-sitemap-monitor-key': MONITOR_KEY_VALUE,
    'x-internal-secret': 'made-up-internal-secret',
    authorization: 'Bearer made-up-token',
    cookie: `auth_token=${SESSION_VALUE}; _vercel_jwt=${VERCEL_JWT_VALUE}; theme=dark`,
  }
}

function requestCookies(): Record<string, string> {
  return { auth_token: SESSION_VALUE, _vercel_jwt: VERCEL_JWT_VALUE, theme: 'dark' }
}

const SCRUBBED_REQUEST_HEADERS = {
  host: 'localhost:3000',
  'user-agent': 'curl/8',
  'x-vercel-protection-bypass': '[Filtered]',
  'x-sitemap-monitor-key': '[Filtered]',
  'x-internal-secret': '[Filtered]',
  authorization: '[Filtered]',
  cookie: '[Filtered]',
}

const SCRUBBED_REQUEST_COOKIES = {
  auth_token: '[Filtered]',
  _vercel_jwt: '[Filtered]',
  theme: '[Filtered]',
}

// The shape of a captured Node-runtime error event: requestDataIntegration's
// request data, with no span attributes.
function nodeError() {
  return {
    request: { method: 'GET', headers: requestHeaders(), cookies: requestCookies() },
  }
}

// Trimmed from a captured Node-runtime transaction for a GET with these
// headers: the root span's header attributes sit in contexts.trace.data, one
// per cookie for the cookie header, and the SDK has already redacted the names
// its own fragments match. A cookie whose name carries no fragment (`theme`)
// keeps its value there.
function nodeTransaction() {
  return {
    type: 'transaction' as const,
    transaction: 'GET /api/geo',
    request: { method: 'GET', headers: requestHeaders(), cookies: requestCookies() },
    contexts: {
      trace: {
        op: 'http.server',
        data: {
          'http.method': 'GET',
          'http.target': '/api/geo',
          'http.request.header.host': 'localhost:3000',
          'http.request.header.user_agent': 'curl/8',
          'http.request.header.x_vercel_protection_bypass': BYPASS_VALUE,
          'http.request.header.x_sitemap_monitor_key': '[Filtered]',
          'http.request.header.x_internal_secret': '[Filtered]',
          'http.request.header.authorization': '[Filtered]',
          'http.request.header.cookie.auth_token': '[Filtered]',
          'http.request.header.cookie._vercel_jwt': '[Filtered]',
          'http.request.header.cookie.theme': 'dark',
          'sentry.op': 'http.server',
        } as Record<string, unknown>,
      },
    },
  }
}

// The attribute spelling the SDK gives header names.
function keyedAttributes(headers: Record<string, string>): Record<string, unknown> {
  return Object.fromEntries(
    Object.entries(headers).map(([name, value]) => [
      `http.request.header.${name.replace(/-/g, '_')}`,
      value,
    ])
  )
}

describe('scrubSensitiveHeaders', () => {
  it('filters every listed header and every cookie value in an error event', () => {
    const event = scrubSensitiveHeaders(nodeError())

    expect(event.request.headers).toEqual(SCRUBBED_REQUEST_HEADERS)
    expect(event.request.cookies).toEqual(SCRUBBED_REQUEST_COOKIES)
  })

  it('filters every listed header and every cookie value in a transaction event', () => {
    const event = scrubSensitiveHeaders(nodeTransaction())

    expect(event.request.headers).toEqual(SCRUBBED_REQUEST_HEADERS)
    expect(event.request.cookies).toEqual(SCRUBBED_REQUEST_COOKIES)
  })

  it('filters the listed headers and every cookie among the root span attributes', () => {
    const event = nodeTransaction()

    expect(scrubSensitiveHeaders(event).contexts.trace.data).toEqual({
      'http.method': 'GET',
      'http.target': '/api/geo',
      'http.request.header.host': 'localhost:3000',
      'http.request.header.user_agent': 'curl/8',
      'http.request.header.x_vercel_protection_bypass': '[Filtered]',
      'http.request.header.x_sitemap_monitor_key': '[Filtered]',
      'http.request.header.x_internal_secret': '[Filtered]',
      'http.request.header.authorization': '[Filtered]',
      'http.request.header.cookie.auth_token': '[Filtered]',
      'http.request.header.cookie._vercel_jwt': '[Filtered]',
      'http.request.header.cookie.theme': '[Filtered]',
      'sentry.op': 'http.server',
    })
  })

  it('leaves no made-up secret value anywhere in an error or a transaction event', () => {
    const serialized = [nodeError(), nodeTransaction()].map((event) =>
      JSON.stringify(scrubSensitiveHeaders(event))
    )

    for (const text of serialized) {
      for (const value of SECRET_VALUES) {
        expect(text).not.toContain(value)
      }
    }
  })

  it('filters the header the revalidate route reads its secret from', () => {
    const event = { request: { headers: { [SECRET_HEADER]: 'made-up-internal-secret' } } }

    expect(scrubSensitiveHeaders(event).request.headers).toEqual({ [SECRET_HEADER]: '[Filtered]' })
  })

  it('filters the header server-side backend reads send their secret in', () => {
    const value = 'made-up-server-read-secret'
    const attribute = `http.request.header.${SERVER_READ_SECRET_HEADER.toLowerCase().replace(/-/g, '_')}`
    const event = {
      request: { headers: { [SERVER_READ_SECRET_HEADER]: value } },
      contexts: { trace: { data: { [attribute]: value } as Record<string, unknown> } },
    }

    const scrubbed = scrubSensitiveHeaders(event)
    expect(scrubbed.request.headers).toEqual({ [SERVER_READ_SECRET_HEADER]: '[Filtered]' })
    expect(scrubbed.contexts.trace.data).toEqual({ [attribute]: '[Filtered]' })
  })

  it('filters the header the sitemap monitor sends its firewall key in', () => {
    const event = { request: { headers: { [FIREWALL_KEY_HEADER]: MONITOR_KEY_VALUE } } }

    expect(scrubSensitiveHeaders(event).request.headers).toEqual({
      [FIREWALL_KEY_HEADER]: '[Filtered]',
    })
  })

  // The span attributes here carry the raw value, unlike the SDK-redacted
  // fixture above, so the filtering asserted is this module's own.
  it('filters the sitemap monitor key header in any case or dash spelling, in both places', () => {
    const event = {
      request: {
        headers: {
          'X-Sitemap-Monitor-Key': MONITOR_KEY_VALUE,
          x_sitemap_monitor_key: MONITOR_KEY_VALUE,
        },
      },
      contexts: {
        trace: {
          data: {
            'http.request.header.x_sitemap_monitor_key': MONITOR_KEY_VALUE,
            'HTTP.Request.Header.X-Sitemap-Monitor-Key': MONITOR_KEY_VALUE,
          } as Record<string, unknown>,
        },
      },
    }

    scrubSensitiveHeaders(event)

    expect(event.request.headers).toEqual({
      'X-Sitemap-Monitor-Key': '[Filtered]',
      x_sitemap_monitor_key: '[Filtered]',
    })
    expect(event.contexts.trace.data).toEqual({
      'http.request.header.x_sitemap_monitor_key': '[Filtered]',
      'HTTP.Request.Header.X-Sitemap-Monitor-Key': '[Filtered]',
    })
  })

  describe('visitor address and location headers', () => {
    const ADDRESS = '203.0.113.7'
    const LOCATION = 'Madeupville'
    const HEADERS: Record<string, string> = {
      ...Object.fromEntries(
        [
          'x-real-ip',
          'x-forwarded-for',
          'x-vercel-forwarded-for',
          'x-vercel-proxied-for',
          'x-client-ip',
          'x-cluster-client-ip',
          'x-forwarded',
          'forwarded-for',
          'cf-connecting-ip',
          'fastly-client-ip',
          'fly-client-ip',
          'true-client-ip',
          'x-originating-ip',
          'x-remote-addr',
        ].map((name) => [name, ADDRESS])
      ),
      forwarded: `for=${ADDRESS};host=example.test;proto=https`,
      ...Object.fromEntries(
        [
          'city',
          'country',
          'country-region',
          'continent',
          'latitude',
          'longitude',
          'postal-code',
          'timezone',
          'as-number',
          // Not a header Vercel sends today: the prefix covers it.
          'not-yet-invented',
        ].map((suffix) => [`x-vercel-ip-${suffix}`, LOCATION])
      ),
    }

    const upperCase = (name: string) => name.toUpperCase()
    const titleCase = (name: string) => name.replace(/(^|-)[a-z]/g, (m) => m.toUpperCase())
    const underscored = (name: string) => name.replace(/-/g, '_')
    const asIs = (name: string) => name

    const keyed = (prefix: string, spell: (name: string) => string) =>
      Object.fromEntries(
        Object.entries(HEADERS).map(([name, value]) => [prefix + spell(name), value])
      )

    it.each([
      ['lowercase', asIs],
      ['title case', titleCase],
      ['upper case', upperCase],
      ['underscored', underscored],
      ['upper case and underscored', (name: string) => upperCase(underscored(name))],
    ])('leaves no value in any place, for %s names', (_label, spell) => {
      const error = { request: { headers: keyed('', spell) } }
      const transaction = {
        type: 'transaction' as const,
        request: { headers: keyed('', spell) },
        contexts: {
          trace: { data: keyed('http.request.header.', spell) as Record<string, unknown> },
        },
      }

      scrubSensitiveHeaders(error)
      scrubSensitiveHeaders(transaction)

      const places = [
        error.request.headers,
        transaction.request.headers,
        transaction.contexts.trace.data,
      ]
      for (const place of places) {
        expect(Object.keys(place)).toHaveLength(Object.keys(HEADERS).length)
        expect(new Set(Object.values(place))).toEqual(new Set(['[Filtered]']))
      }
    })

    it('passes headers whose names only resemble a listed one through', () => {
      const headers = {
        'x-forwarded-host': 'example.test',
        'x-forwarded-proto': 'https',
        'x-vercel-id': 'made-up-request-id',
        'x-vercel-ipsum': 'not-a-location',
      }
      const data = keyedAttributes(headers)
      const event = {
        request: { headers: { ...headers } },
        contexts: { trace: { data: { ...data } } },
      }

      scrubSensitiveHeaders(event)

      expect(event.request.headers).toEqual(headers)
      expect(event.contexts.trace.data).toEqual(data)
    })
  })

  it('passes an event with request headers but no request.cookies through', () => {
    const event = { request: { headers: { 'user-agent': 'curl/8' } } }

    expect(scrubSensitiveHeaders(event)).toEqual({ request: { headers: { 'user-agent': 'curl/8' } } })
  })

  it('filters a differently-cased key in both places', () => {
    const event = {
      request: { headers: { 'X-Vercel-Protection-Bypass': BYPASS_VALUE } },
      contexts: {
        trace: { data: { 'HTTP.Request.Header.X_Vercel_Protection_Bypass': BYPASS_VALUE } },
      },
    }

    scrubSensitiveHeaders(event)

    expect(event.request.headers).toEqual({ 'X-Vercel-Protection-Bypass': '[Filtered]' })
    expect(event.contexts.trace.data).toEqual({
      'HTTP.Request.Header.X_Vercel_Protection_Bypass': '[Filtered]',
    })
  })

  it('filters an attribute spelled with the header name dashes kept', () => {
    const event = {
      contexts: {
        trace: { data: { 'http.request.header.x-vercel-protection-bypass': BYPASS_VALUE } },
      },
    }

    scrubSensitiveHeaders(event)

    expect(event.contexts.trace.data).toEqual({
      'http.request.header.x-vercel-protection-bypass': '[Filtered]',
    })
  })

  it('filters an attribute whose value is an array', () => {
    const event = {
      contexts: {
        trace: { data: { 'http.request.header.x_vercel_protection_bypass': [BYPASS_VALUE] } },
      },
    }

    scrubSensitiveHeaders(event)

    expect(event.contexts.trace.data).toEqual({
      'http.request.header.x_vercel_protection_bypass': '[Filtered]',
    })
  })

  it('passes headers and attributes that are not listed through unchanged', () => {
    const headers = {
      'user-agent': 'curl/8',
      accept: 'text/html',
      // Unlisted, and shares a prefix with the bypass header.
      'x-vercel-set-bypass-cookie': 'true',
    }
    const data = {
      'http.request.header.user_agent': 'curl/8',
      'http.request.header.x_vercel_set_bypass_cookie': 'true',
      // An unlisted header whose name starts with a listed one.
      'http.request.header.cookie_consent': 'yes',
      // A listed header's name outside the header-attribute namespace.
      'x_vercel_protection_bypass': 'not-a-header-attribute',
      'http.target': '/api/geo',
    }
    const event = {
      request: { headers: { ...headers } },
      contexts: { trace: { data: { ...data } } },
    }

    scrubSensitiveHeaders(event)

    expect(event.request.headers).toEqual(headers)
    expect(event.contexts.trace.data).toEqual(data)
  })

  it('returns the same event, and handles one with no request or trace data', () => {
    const bare = { type: 'transaction' as const, contexts: {} }
    const traceWithoutData = { contexts: { trace: { op: 'http.server', data: undefined } } }

    expect(scrubSensitiveHeaders(bare)).toBe(bare)
    expect(scrubSensitiveHeaders(traceWithoutData)).toEqual({
      contexts: { trace: { op: 'http.server', data: undefined } },
    })
  })
})
