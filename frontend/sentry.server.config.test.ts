import { describe, it, expect, vi } from 'vitest'
import * as Sentry from '@sentry/nextjs'
import './sentry.server.config'

// @sentry/nextjs is mocked globally in test/setup.ts, and the setup clears
// mocks after each test, so the options are read once at module load.
const options = vi.mocked(Sentry.init).mock.calls[0]?.[0]

type Options = NonNullable<typeof options>
type ErrorEvent = Parameters<NonNullable<Options['beforeSend']>>[0]
type TransactionEvent = Parameters<NonNullable<Options['beforeSendTransaction']>>[0]

function headers(): Record<string, string> {
  return {
    'x-internal-secret': 'the-secret',
    'X-Internal-Secret': 'the-secret',
    authorization: 'Bearer the-token',
    'user-agent': 'curl/8',
  }
}

const SCRUBBED = {
  'x-internal-secret': '[Filtered]',
  'X-Internal-Secret': '[Filtered]',
  authorization: '[Filtered]',
  'user-agent': 'curl/8',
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

  it('passes an event without request headers through unchanged', () => {
    const event = { type: 'transaction' } as TransactionEvent

    expect(options?.beforeSendTransaction?.(event, {})).toBe(event)
  })
})
