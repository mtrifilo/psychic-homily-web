import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import {
  buildInvariants,
  emptyFacts,
  isClientNavigationError,
  PRODUCTION_RESOLVER_RULES,
  roleProblem,
  type Observations,
} from './session'
import { LOCAL_ACCOUNTS, ROLE_ACCOUNTS } from './signin'
import { ROLES } from './steps'

describe('isClientNavigationError', () => {
  it('counts a failed navigation payload and nothing the steps did not ask for', () => {
    expect(isClientNavigationError({ rsc: '1' }, 404)).toBe(true)
    expect(isClientNavigationError({ rsc: '1' }, 500)).toBe(true)
    expect(isClientNavigationError({ rsc: '1', 'next-router-prefetch': '1' }, 404)).toBe(false)
    expect(isClientNavigationError({ rsc: '1' }, 429)).toBe(false)
    expect(isClientNavigationError({ rsc: '1' }, 200)).toBe(false)
    expect(isClientNavigationError({}, 404)).toBe(false)
  })
})

const healthy: Observations = {
  role: 'user',
  firewallChallenged: false,
  unsettled: null,
  lastDocumentStatus: 200,
  expectedDocumentStatus: undefined,
  clientNavigationErrors: 0,
  bypassHeaderRequests: 0,
  productionNavigation: false,
  strayPlace: false,
  endShotProblem: null,
}

const failing = (o: Partial<Observations>) =>
  buildInvariants({ ...healthy, ...o })
    .filter(i => !i.pass)
    .map(i => i.name)

describe('buildInvariants', () => {
  it('passes a healthy run', () => {
    expect(failing({})).toEqual([])
  })

  it.each([
    ['a firewall challenge', { firewallChallenged: true }, 'not challenged by the Vercel firewall'],
    ['a session signal that never appeared', { unsettled: 'the "User menu" button never appeared' }, 'the page settled as user'],
    ['no page load at all', { unsettled: undefined }, 'the page settled as user'],
    ['a 404 document', { lastDocumentStatus: 404 }, 'the last full page load answered 2xx'],
    ['no document', { lastDocumentStatus: undefined }, 'the last full page load answered 2xx'],
    ['a client-side navigation error', { clientNavigationErrors: 1 }, 'no client-side navigation answered an error'],
    ['the bypass header on a page request', { bypassHeaderRequests: 1 }, 'no page request carried the bypass header'],
    ['a navigation to production', { productionNavigation: true }, 'the page never navigated to production'],
    ['a page that places the visitor elsewhere', { strayPlace: true }, 'the page placed the visitor nowhere but the test location'],
    ['a missing end screenshot', { endShotProblem: 'mask missing' }, 'the end screenshot was taken'],
  ])('fails on %s', (_, observed, name) => {
    expect(failing(observed as Partial<Observations>)).toEqual([name])
  })

  it('accepts a 404 only for a document whose goto expected it', () => {
    expect(failing({ lastDocumentStatus: 404, expectedDocumentStatus: 404 })).toEqual([])
    expect(failing({ lastDocumentStatus: 200, expectedDocumentStatus: 404 })).toEqual(['the last full page load answered 404'])
  })

  it('names the signal that never appeared', () => {
    const settled = buildInvariants({ ...healthy, unsettled: 'the "User menu" button never appeared' })[1]
    expect(settled.detail).toContain('"User menu"')
  })
})

describe('roleProblem', () => {
  const verified = { status: 200, emailVerified: true }

  it('accepts the flags that match each role', () => {
    expect(roleProblem('user', { ...verified, admin: false })).toBeNull()
    expect(roleProblem('admin', { ...verified, admin: true })).toBeNull()
    expect(roleProblem('user2', { ...verified, admin: false })).toBeNull()
    expect(roleProblem('unverified', { status: 200, admin: false, emailVerified: false })).toBeNull()
  })

  it('refuses the wrong admin flag, a missing flag and a failed read', () => {
    expect(roleProblem('user', { ...verified, admin: true })).toMatch(/is_admin=true/)
    expect(roleProblem('user2', { ...verified, admin: true })).toMatch(/is_admin=true/)
    expect(roleProblem('unverified', { status: 200, admin: true, emailVerified: false })).toMatch(/is_admin=true/)
    expect(roleProblem('admin', { ...verified, admin: false })).toMatch(/is_admin=false/)
    expect(roleProblem('user', { ...verified, admin: null })).toMatch(/without its admin and email_verified flags/)
    expect(roleProblem('admin', { status: 401, admin: true, emailVerified: true })).toMatch(/answered 401/)
    expect(roleProblem('user', { status: 200, admin: false, emailVerified: null })).toMatch(/without its admin and email_verified flags/)
  })

  it('refuses the unverified role when the profile reports a verified address, naming the restore', () => {
    const problem = roleProblem('unverified', { ...verified, admin: false })
    expect(problem).toMatch(/email_verified=true, but the role requires email_verified=false/)
    expect(problem).toContain('create --role unverified --confirm')
  })

  it('refuses a verified role whose address is unverified', () => {
    const user2 = roleProblem('user2', { status: 200, admin: false, emailVerified: false })
    expect(user2).toMatch(/email_verified=false/)
    expect(user2).toContain('only if create registered it in front of you')
    for (const [role, admin] of [['user', false], ['admin', true]] as const) {
      const problem = roleProblem(role, { status: 200, admin, emailVerified: false })
      expect(problem).toMatch(/email_verified=false/)
      expect(problem).toContain('tell the owner')
      expect(problem).not.toContain('verification email')
    }
  })
})

describe('the signed-in roles', () => {
  it('has an expected account state and a local account for every signed-in role', () => {
    const signedIn = ROLES.filter(r => r !== 'visitor')
    expect(Object.keys(ROLE_ACCOUNTS).sort()).toEqual([...signedIn].sort())
    expect(Object.keys(LOCAL_ACCOUNTS).sort()).toEqual([...signedIn].sort())
    expect(new Set(Object.values(LOCAL_ACCOUNTS)).size).toBe(signedIn.length)
    expect(ROLE_ACCOUNTS.unverified).toEqual({ admin: false, emailVerified: false, creatable: true })
  })

  // The driver's role table must say what the backend's says
  // (backend/internal/stageguard/accounts.go, testAccounts), or the driver
  // would refuse an account the backend minted for, or accept one it should
  // refuse.
  it('matches the backend role table', () => {
    const source = readFileSync(resolve(__dirname, '../../backend/internal/stageguard/accounts.go'), 'utf8')
    const names = new Map([...source.matchAll(/^\s*(Role\w+)\s*=\s*"([a-z0-9]+)"/gm)].map(m => [m[1], m[2]]))
    names.set('anchorRole', names.get(source.match(/^const anchorRole = (Role\w+)/m)?.[1] ?? '') ?? '')
    const backend = new Map(
      [...source.matchAll(/^\s*(\w+):\s*\{Tag: "[^"]+", Admin: (true|false), Verified: (true|false)(?:, Creatable: (true|false))?\}/gm)].map(m => [
        names.get(m[1]),
        { admin: m[2] === 'true', emailVerified: m[3] === 'true', creatable: m[4] === 'true' },
      ])
    )
    expect(backend.size).toBe(Object.keys(ROLE_ACCOUNTS).length)
    for (const [role, want] of Object.entries(ROLE_ACCOUNTS)) expect(backend.get(role), role).toEqual(want)
  })
})

describe('the production block in the browser', () => {
  it('makes production hosts unresolvable and keeps the stage hosts', () => {
    expect(PRODUCTION_RESOLVER_RULES).toMatch(/^--host-resolver-rules=/)
    expect(PRODUCTION_RESOLVER_RULES).toContain('MAP psychichomily.com ~NOTFOUND')
    expect(PRODUCTION_RESOLVER_RULES).toContain('MAP *.psychichomily.com ~NOTFOUND')
    const rules = PRODUCTION_RESOLVER_RULES.split('=')[1]
    expect(rules.indexOf('EXCLUDE stage.psychichomily.com')).toBeLessThan(rules.indexOf('MAP'))
    expect(rules).toContain('EXCLUDE stage.api.psychichomily.com')
  })
})

describe('emptyFacts', () => {
  it('records a run that never ran as failed, with its reason', () => {
    const facts = emptyFacts({ role: 'visitor', phase: 'checks', theme: 'light', width: 1440, steps: [] }, 'the run deadline passed')
    expect(facts).toMatchObject({ pass: false, error: 'the run deadline passed', steps: [], invariants: [], firewallChallenged: false })
  })
})
