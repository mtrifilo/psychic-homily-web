import { describe, it, expect, vi, afterEach } from 'vitest'
import {
  labelDeployment,
  serverSentryEnvironment,
  browserSentryEnvironment,
} from './sentry-environment'

describe('labelDeployment', () => {
  it.each([
    ['production', 'production', 'production'],
    ['production', undefined, 'production'],
    ['preview', 'main', 'stage'],
    ['preview', 'PSY-2725/sentry-deployment-label', 'preview'],
    ['preview', undefined, 'preview'],
    ['preview', '', 'preview'],
    ['development', undefined, 'development'],
    ['development', 'main', 'development'],
    [undefined, undefined, 'development'],
    [undefined, 'main', 'development'],
    ['', undefined, 'development'],
    ['staging', 'main', 'development'],
    ['Production', undefined, 'development'],
  ] as const)(
    'environment %s on branch %s is labelled %s',
    (vercelEnv, gitBranch, expected) => {
      expect(labelDeployment(vercelEnv, gitBranch)).toBe(expected)
    }
  )
})

describe('runtime readers', () => {
  afterEach(() => {
    vi.unstubAllEnvs()
  })

  it('serverSentryEnvironment reads VERCEL_ENV and VERCEL_GIT_COMMIT_REF', () => {
    vi.stubEnv('VERCEL_ENV', 'preview')
    vi.stubEnv('VERCEL_GIT_COMMIT_REF', 'main')
    vi.stubEnv('NEXT_PUBLIC_VERCEL_ENV', 'production')
    vi.stubEnv('NEXT_PUBLIC_VERCEL_GIT_COMMIT_REF', 'other')

    expect(serverSentryEnvironment()).toBe('stage')
  })

  it('browserSentryEnvironment reads the NEXT_PUBLIC_ copies', () => {
    vi.stubEnv('NEXT_PUBLIC_VERCEL_ENV', 'preview')
    vi.stubEnv('NEXT_PUBLIC_VERCEL_GIT_COMMIT_REF', 'main')
    vi.stubEnv('VERCEL_ENV', 'production')
    vi.stubEnv('VERCEL_GIT_COMMIT_REF', 'other')

    expect(browserSentryEnvironment()).toBe('stage')
  })

  it('both readers say development when no Vercel variable is set', () => {
    vi.stubEnv('VERCEL_ENV', undefined)
    vi.stubEnv('VERCEL_GIT_COMMIT_REF', undefined)
    vi.stubEnv('NEXT_PUBLIC_VERCEL_ENV', undefined)
    vi.stubEnv('NEXT_PUBLIC_VERCEL_GIT_COMMIT_REF', undefined)

    expect(serverSentryEnvironment()).toBe('development')
    expect(browserSentryEnvironment()).toBe('development')
  })
})
