import { describe, it, expect, vi } from 'vitest'
import * as Sentry from '@sentry/nextjs'
import './sentry.server.config'

// @sentry/nextjs is mocked globally in test/setup.ts, and the setup clears
// mocks after each test, so the options are read once at module load.
const options = vi.mocked(Sentry.init).mock.calls[0]?.[0]

type Options = NonNullable<typeof options>
type ErrorEvent = Parameters<NonNullable<Options['beforeSend']>>[0]
type TransactionEvent = Parameters<NonNullable<Options['beforeSendTransaction']>>[0]

const BYPASS_VALUE = 'made-up-bypass-value'

function headers(): Record<string, string> {
  return {
    'x-internal-secret': 'the-secret',
    'X-Internal-Secret': 'the-secret',
    authorization: 'Bearer the-token',
    'x-vercel-protection-bypass': BYPASS_VALUE,
    'X-Vercel-Protection-Bypass': BYPASS_VALUE,
    'user-agent': 'curl/8',
    // Unlisted, and shares a prefix with the bypass header.
    'x-vercel-set-bypass-cookie': 'true',
  }
}

const SCRUBBED = {
  'x-internal-secret': '[Filtered]',
  'X-Internal-Secret': '[Filtered]',
  authorization: '[Filtered]',
  'x-vercel-protection-bypass': '[Filtered]',
  'X-Vercel-Protection-Bypass': '[Filtered]',
  'user-agent': 'curl/8',
  'x-vercel-set-bypass-cookie': 'true',
}

describe('sentry.server.config', () => {
  it('scrubs secret headers from error events', () => {
    const event = { request: { headers: headers() } } as ErrorEvent
    const result = options?.beforeSend?.(event, {}) as ErrorEvent

    expect(result.request?.headers).toEqual(SCRUBBED)
  })

  it('scrubs secret headers from transaction events', () => {
    const event = {
      type: 'transaction',
      request: { headers: headers() },
    } as TransactionEvent
    const result = options?.beforeSendTransaction?.(event, {}) as TransactionEvent

    expect(result.request?.headers).toEqual(SCRUBBED)
  })

  it('leaves no copy of the Vercel bypass value in either kind of event', () => {
    const error = options?.beforeSend?.({ request: { headers: headers() } } as ErrorEvent, {})
    const transaction = options?.beforeSendTransaction?.(
      { type: 'transaction', request: { headers: headers() } } as TransactionEvent,
      {}
    )

    expect(JSON.stringify(error)).not.toContain(BYPASS_VALUE)
    expect(JSON.stringify(transaction)).not.toContain(BYPASS_VALUE)
  })

  it('passes headers that are not listed through unchanged', () => {
    const unlisted = {
      'user-agent': 'curl/8',
      accept: 'text/html',
      'x-vercel-set-bypass-cookie': 'true',
    }
    const event = { request: { headers: { ...unlisted } } } as ErrorEvent
    const result = options?.beforeSend?.(event, {}) as ErrorEvent

    expect(result.request?.headers).toEqual(unlisted)
  })

  it('passes an event without request headers through unchanged', () => {
    const event = { type: 'transaction' } as TransactionEvent

    expect(options?.beforeSendTransaction?.(event, {})).toBe(event)
  })
})
