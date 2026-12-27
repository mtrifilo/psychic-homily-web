import { describe, it, expect, vi, afterEach } from 'vitest'
import * as Sentry from '@sentry/nextjs'
import { scrubSensitiveHeaders } from './lib/sentry-scrub'
import './sentry.server.config'

// @sentry/nextjs is mocked globally in test/setup.ts, and the setup clears
// mocks after each test, so the options are read once at module load.
const options = vi.mocked(Sentry.init).mock.calls[0]?.[0]

describe('sentry.server.config', () => {
  it('scrubs errors and transactions with the shared scrubber', () => {
    expect(options?.beforeSend).toBe(scrubSensitiveHeaders)
    expect(options?.beforeSendTransaction).toBe(scrubSensitiveHeaders)
  })

  describe('environment', () => {
    afterEach(() => {
      vi.unstubAllEnvs()
    })

    // NODE_ENV is production in every Vercel build, so the label must come
    // from the deployment variables, not from the build mode. The browser's
    // NEXT_PUBLIC_ names are set to values that map to `production`, a
    // label no row expects, to show this runtime never reads them. The full
    // mapping is covered in lib/sentry-environment.test.ts.
    it.each([
      ['preview', 'main', 'stage'],
      [undefined, undefined, 'development'],
    ] as const)(
      'labels VERCEL_ENV=%s on branch %s as %s',
      async (vercelEnv, gitBranch, expected) => {
        vi.stubEnv('NODE_ENV', 'production')
        vi.stubEnv('VERCEL_ENV', vercelEnv)
        vi.stubEnv('VERCEL_GIT_COMMIT_REF', gitBranch)
        vi.stubEnv('NEXT_PUBLIC_VERCEL_ENV', 'production')
        vi.stubEnv('NEXT_PUBLIC_VERCEL_GIT_COMMIT_REF', 'unrelated-branch')

        vi.resetModules()
        await import('./sentry.server.config')

        const reloaded = vi.mocked(Sentry.init).mock.calls.at(-1)?.[0]
        expect(reloaded?.environment).toBe(expected)
      }
    )
  })
})
