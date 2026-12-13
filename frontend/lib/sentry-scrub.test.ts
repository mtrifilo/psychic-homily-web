import { describe, it, expect } from 'vitest'
import { scrubSecretHeaders } from './sentry-scrub'

const BYPASS_VALUE = 'made-up-bypass-value'

function requestHeaders(): Record<string, string> {
  return {
    host: 'localhost:3000',
    'user-agent': 'curl/8',
    'x-vercel-protection-bypass': BYPASS_VALUE,
    'x-internal-secret': 'made-up-internal-secret',
    authorization: 'Bearer made-up-token',
  }
}

const SCRUBBED_REQUEST_HEADERS = {
  host: 'localhost:3000',
  'user-agent': 'curl/8',
  'x-vercel-protection-bypass': '[Filtered]',
  'x-internal-secret': '[Filtered]',
  authorization: '[Filtered]',
}

// Trimmed from a Node-runtime transaction the SDK built for a GET with these
// headers: the root span's header attributes sit in contexts.trace.data, and
// the SDK has already redacted the two names its own fragments match.
function nodeTransaction() {
  return {
    type: 'transaction' as const,
    transaction: 'GET /api/geo',
    request: { headers: requestHeaders() },
    contexts: {
      trace: {
        op: 'http.server',
        data: {
          'http.method': 'GET',
          'http.target': '/api/geo',
          'http.request.header.host': 'localhost:3000',
          'http.request.header.user_agent': 'curl/8',
          'http.request.header.x_vercel_protection_bypass': BYPASS_VALUE,
          'http.request.header.x_internal_secret': '[Filtered]',
          'http.request.header.authorization': '[Filtered]',
          'sentry.op': 'http.server',
        } as Record<string, unknown>,
      },
    },
  }
}

describe('scrubSecretHeaders', () => {
  it('filters every listed header in an error event', () => {
    const event = { request: { headers: requestHeaders() } }

    expect(scrubSecretHeaders(event).request.headers).toEqual(SCRUBBED_REQUEST_HEADERS)
  })

  it('filters every listed header in a transaction event', () => {
    const event = nodeTransaction()

    expect(scrubSecretHeaders(event).request.headers).toEqual(SCRUBBED_REQUEST_HEADERS)
  })

  it('filters the listed headers among the root span attributes in contexts.trace.data', () => {
    const event = nodeTransaction()

    expect(scrubSecretHeaders(event).contexts.trace.data).toEqual({
      'http.method': 'GET',
      'http.target': '/api/geo',
      'http.request.header.host': 'localhost:3000',
      'http.request.header.user_agent': 'curl/8',
      'http.request.header.x_vercel_protection_bypass': '[Filtered]',
      'http.request.header.x_internal_secret': '[Filtered]',
      'http.request.header.authorization': '[Filtered]',
      'sentry.op': 'http.server',
    })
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
