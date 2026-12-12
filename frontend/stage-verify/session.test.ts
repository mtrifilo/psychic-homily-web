import { describe, expect, it } from 'vitest'
import {
  buildInvariants,
  emptyFacts,
  isClientNavigationError,
  PRODUCTION_RESOLVER_RULES,
  roleProblem,
  type Observations,
} from './session'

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
  clientNavigationErrors: 0,
  bypassHeaderRequests: 0,
  productionNavigation: false,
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
    ['a missing end screenshot', { endShotProblem: 'mask missing' }, 'the end screenshot was taken'],
  ])('fails on %s', (_, observed, name) => {
    expect(failing(observed as Partial<Observations>)).toEqual([name])
  })

  it('names the signal that never appeared', () => {
    const settled = buildInvariants({ ...healthy, unsettled: 'the "User menu" button never appeared' })[1]
    expect(settled.detail).toContain('"User menu"')
  })
})

describe('roleProblem', () => {
  it('accepts the admin flag that matches the role', () => {
    expect(roleProblem('user', { status: 200, admin: false })).toBeNull()
    expect(roleProblem('admin', { status: 200, admin: true })).toBeNull()
  })

  it('refuses the wrong admin flag, a missing flag and a failed read', () => {
    expect(roleProblem('user', { status: 200, admin: true })).toMatch(/is_admin=true/)
    expect(roleProblem('admin', { status: 200, admin: false })).toMatch(/is_admin=false/)
    expect(roleProblem('user', { status: 200, admin: null })).toMatch(/without an admin flag/)
    expect(roleProblem('admin', { status: 401, admin: true })).toMatch(/answered 401/)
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
