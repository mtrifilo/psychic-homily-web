import { describe, it, expect, vi } from 'vitest'
import * as Sentry from '@sentry/nextjs'
import { scrubSecretHeaders } from './lib/sentry-scrub'
import './sentry.server.config'

// @sentry/nextjs is mocked globally in test/setup.ts, and the setup clears
// mocks after each test, so the options are read once at module load.
const options = vi.mocked(Sentry.init).mock.calls[0]?.[0]

type Options = NonNullable<typeof options>
type ErrorEvent = Parameters<NonNullable<Options['beforeSend']>>[0]
type TransactionEvent = Parameters<NonNullable<Options['beforeSendTransaction']>>[0]

const BYPASS_VALUE = 'made-up-bypass-value'

describe('sentry.server.config', () => {
  it('scrubs errors and transactions with the shared scrubber', () => {
    expect(options?.beforeSend).toBe(scrubSecretHeaders)
    expect(options?.beforeSendTransaction).toBe(scrubSecretHeaders)
  })

  it('leaves no copy of the bypass value in an error event', () => {
    const event = {
      type: undefined,
      request: { headers: { 'x-vercel-protection-bypass': BYPASS_VALUE } },
    } as ErrorEvent

    expect(JSON.stringify(options?.beforeSend?.(event, {}))).not.toContain(BYPASS_VALUE)
  })

  it('leaves no copy of the bypass value in a transaction event', () => {
    const event = {
      type: 'transaction',
      request: { headers: { 'x-vercel-protection-bypass': BYPASS_VALUE } },
      contexts: {
        trace: {
          trace_id: 'made-up-trace',
          span_id: 'made-up-span',
          data: { 'http.request.header.x_vercel_protection_bypass': BYPASS_VALUE },
        },
      },
    } as TransactionEvent

    expect(JSON.stringify(options?.beforeSendTransaction?.(event, {}))).not.toContain(BYPASS_VALUE)
  })
})
