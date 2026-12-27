import { describe, it, expect } from 'vitest'
import { SECRET_HEADER } from './internal-revalidate'
import { scrubSecretHeaders } from './sentry-scrub'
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

describe('scrubSecretHeaders', () => {
  it('filters every listed header and every cookie value in an error event', () => {
    const event = scrubSecretHeaders(nodeError())

    expect(event.request.headers).toEqual(SCRUBBED_REQUEST_HEADERS)
    expect(event.request.cookies).toEqual(SCRUBBED_REQUEST_COOKIES)
  })

  it('filters every listed header and every cookie value in a transaction event', () => {
    const event = scrubSecretHeaders(nodeTransaction())

    expect(event.request.headers).toEqual(SCRUBBED_REQUEST_HEADERS)
    expect(event.request.cookies).toEqual(SCRUBBED_REQUEST_COOKIES)
  })

  it('filters the listed headers and every cookie among the root span attributes', () => {
    const event = nodeTransaction()

    expect(scrubSecretHeaders(event).contexts.trace.data).toEqual({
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
      JSON.stringify(scrubSecretHeaders(event))
    )

    for (const text of serialized) {
      for (const value of SECRET_VALUES) {
        expect(text).not.toContain(value)
      }
    }
  })

  it('filters the header the revalidate route reads its secret from', () => {
    const event = { request: { headers: { [SECRET_HEADER]: 'made-up-internal-secret' } } }

    expect(scrubSecretHeaders(event).request.headers).toEqual({ [SECRET_HEADER]: '[Filtered]' })
  })

  it('filters the header server-side backend reads send their secret in', () => {
    const value = 'made-up-server-read-secret'
    const attribute = `http.request.header.${SERVER_READ_SECRET_HEADER.toLowerCase().replace(/-/g, '_')}`
    const event = {
      request: { headers: { [SERVER_READ_SECRET_HEADER]: value } },
      contexts: { trace: { data: { [attribute]: value } as Record<string, unknown> } },
    }

    const scrubbed = scrubSecretHeaders(event)
    expect(scrubbed.request.headers).toEqual({ [SERVER_READ_SECRET_HEADER]: '[Filtered]' })
    expect(scrubbed.contexts.trace.data).toEqual({ [attribute]: '[Filtered]' })
  })

  it('filters the header the sitemap monitor sends its firewall key in', () => {
    const event = { request: { headers: { [FIREWALL_KEY_HEADER]: MONITOR_KEY_VALUE } } }

    expect(scrubSecretHeaders(event).request.headers).toEqual({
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

    scrubSecretHeaders(event)

    expect(event.request.headers).toEqual({
      'X-Sitemap-Monitor-Key': '[Filtered]',
      x_sitemap_monitor_key: '[Filtered]',
    })
    expect(event.contexts.trace.data).toEqual({
      'http.request.header.x_sitemap_monitor_key': '[Filtered]',
      'HTTP.Request.Header.X-Sitemap-Monitor-Key': '[Filtered]',
    })
  })

  it('passes an event with request headers but no request.cookies through', () => {
    const event = { request: { headers: { 'user-agent': 'curl/8' } } }

    expect(scrubSecretHeaders(event)).toEqual({ request: { headers: { 'user-agent': 'curl/8' } } })
  })

  it('filters a differently-cased key in both places', () => {
    const event = {
      request: { headers: { 'X-Vercel-Protection-Bypass': BYPASS_VALUE } },
      contexts: {
        trace: { data: { 'HTTP.Request.Header.X_Vercel_Protection_Bypass': BYPASS_VALUE } },
      },
    }

    scrubSecretHeaders(event)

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

    scrubSecretHeaders(event)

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

    scrubSecretHeaders(event)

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

    scrubSecretHeaders(event)

    expect(event.request.headers).toEqual(headers)
    expect(event.contexts.trace.data).toEqual(data)
  })

  it('returns the same event, and handles one with no request or trace data', () => {
    const bare = { type: 'transaction' as const, contexts: {} }
    const traceWithoutData = { contexts: { trace: { op: 'http.server', data: undefined } } }

    expect(scrubSecretHeaders(bare)).toBe(bare)
    expect(scrubSecretHeaders(traceWithoutData)).toEqual({
      contexts: { trace: { op: 'http.server', data: undefined } },
    })
  })
})
