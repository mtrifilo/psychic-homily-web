import { describe, expect, it } from 'vitest'
import { Refusal } from './refusal'
import { isProductionHost, localTarget, parseDotEnv, resolvePath, resolveTarget, STAGE_ORIGIN } from './targets'

const stage = resolveTarget('stage', '/unused')

describe('resolveTarget', () => {
  it('knows stage', () => {
    expect(stage).toMatchObject({ name: 'stage', origin: STAGE_ORIGIN, apiBase: 'https://stage.api.psychichomily.com' })
  })

  it.each([
    'production',
    'prod',
    'https://psychichomily.com',
    'https://www.psychichomily.com',
    'https://api.psychichomily.com',
    'www.psychichomily.com',
    'Stage',
    '',
  ])('refuses %j', name => {
    expect(() => resolveTarget(name, '/unused')).toThrow(Refusal)
  })
})

describe('isProductionHost', () => {
  it.each(['psychichomily.com', 'www.psychichomily.com', 'api.psychichomily.com', 'WWW.PsychicHomily.com', 'www.psychichomily.com.', 'cdn.psychichomily.com'])(
    'blocks %s',
    host => expect(isProductionHost(host)).toBe(true)
  )

  it.each(['stage.psychichomily.com', 'stage.api.psychichomily.com', 'localhost', 'fonts.googleapis.com', 'notpsychichomily.com'])(
    'allows %s',
    host => expect(isProductionHost(host)).toBe(false)
  )
})

describe('resolvePath', () => {
  it('resolves a site path on the target origin', () => {
    expect(resolvePath(stage, '/venues/x?y=1#z')).toBe(`${STAGE_ORIGIN}/venues/x?y=1#z`)
  })

  it.each(['//www.psychichomily.com/', '/\\www.psychichomily.com/', 'https://www.psychichomily.com/', 'venues', '/\\/psychichomily.com'])(
    'refuses %j, which leaves the target',
    path => expect(() => resolvePath(stage, path)).toThrow(Refusal)
  )
})

const isolatedEnv = [
  'STACK_MODE=isolated',
  'STACK_FRONTEND_URL=http://localhost:56203',
  'STACK_BACKEND_URL=http://localhost:56202',
  'STACK_POSTGRES_URL=postgres://dispatchuser:dispatchpassword@localhost:56201/dispatchdb?sslmode=disable',
  'STACK_WEBAUTHN_RP_NAME="Psychic Homily (dispatch stack)"',
].join('\n')

describe('localTarget', () => {
  it('reads an isolated dispatch stack and can sign in', () => {
    const t = localTarget('/wt', () => isolatedEnv)
    expect(t).toMatchObject({ name: 'local', origin: 'http://localhost:56203', apiBase: 'http://localhost:56203/api', signInAvailable: true })
  })

  it('reads a shared stack for visitors only', () => {
    const t = localTarget('/wt', () => 'STACK_MODE=shared\nSTACK_FRONTEND_URL=http://localhost:56210\nSTACK_BACKEND_URL=http://localhost:8080')
    expect(t.signInAvailable).toBe(false)
  })

  it('refuses a stack whose frontend is not on localhost', () => {
    const env = isolatedEnv.replace('http://localhost:56203', 'https://www.psychichomily.com')
    expect(() => localTarget('/wt', () => env)).toThrow(Refusal)
  })

  it('refuses a stack whose database is not on localhost', () => {
    const env = isolatedEnv.replace('@localhost:56201', '@shuttle.proxy.rlwy.net:24983')
    expect(() => localTarget('/wt', () => env)).toThrow(Refusal)
  })

  it('refuses a backend-only stack, a missing stack and a relative worktree', () => {
    expect(() => localTarget('/wt', () => 'STACK_MODE=none')).toThrow(Refusal)
    expect(() =>
      localTarget('/wt', () => {
        throw new Error('ENOENT')
      })
    ).toThrow(/no dispatch stack/)
    expect(() => localTarget('wt', () => isolatedEnv)).toThrow(Refusal)
  })

  it('parses quoted values', () => {
    expect(parseDotEnv('A="x y"\nB=z\n# c\n')).toEqual({ A: 'x y', B: 'z' })
  })
})
