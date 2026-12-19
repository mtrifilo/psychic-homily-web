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
    ['preview', 'some-feature-branch', 'preview'],
    ['preview', undefined, 'preview'],
    ['preview', '', 'preview'],
    ['development', undefined, 'development'],
    [undefined, undefined, 'development'],
    ['staging', 'main', 'development'],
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
})
