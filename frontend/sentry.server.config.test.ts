import { describe, it, expect, vi } from 'vitest'
import * as Sentry from '@sentry/nextjs'
import { scrubSecretHeaders } from './lib/sentry-scrub'
import './sentry.server.config'

// @sentry/nextjs is mocked globally in test/setup.ts, and the setup clears
// mocks after each test, so the options are read once at module load.
const options = vi.mocked(Sentry.init).mock.calls[0]?.[0]

describe('sentry.server.config', () => {
  it('scrubs errors and transactions with the shared scrubber', () => {
    expect(options?.beforeSend).toBe(scrubSecretHeaders)
    expect(options?.beforeSendTransaction).toBe(scrubSecretHeaders)
  })
})
