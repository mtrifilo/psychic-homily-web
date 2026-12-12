import { describe, expect, it } from 'vitest'
import {
  EXCHANGE_URL,
  exchangeBypassCookie,
  FirewallChallenge,
  isFirewallChallenge,
  stageCookie,
  type ExchangeFetch,
  type StageCookie,
} from './bypass'
import { Refusal } from './refusal'
import { localTarget, resolveTarget } from './targets'

const SECRET = 'bypass-secret-value-32-characters'
const stage = resolveTarget('stage', '/unused')
const COOKIE = '_vercel_jwt=cookie-value; Max-Age=3600; Path=/; Secure; HttpOnly; SameSite=Lax'

function fakeFetch(status = 307, setCookies: string[] = [COOKIE], headers: Record<string, string> = {}) {
  const calls: { url: string; init: Parameters<ExchangeFetch>[1] }[] = []
  const fetchFn: ExchangeFetch = async (url, init) => {
    calls.push({ url, init })
    return { status, headers: { get: (name: string) => headers[name] ?? null, getSetCookie: () => setCookies } }
  }
  return { calls, fetchFn }
}

function sink() {
  const added: StageCookie[] = []
  return { added, addCookies: async (cookies: StageCookie[]) => void added.push(...cookies) }
}

describe('exchangeBypassCookie', () => {
  it('sends the secret in exactly one request, to the stage URL, never following a redirect', async () => {
    const { calls, fetchFn } = fakeFetch()
    const jar = sink()
    await exchangeBypassCookie(fetchFn, jar, stage, SECRET)
    expect(calls).toHaveLength(1)
    expect(calls[0].url).toBe(EXCHANGE_URL)
    expect(new URL(calls[0].url).host).toBe('stage.psychichomily.com')
    expect(calls[0].init.redirect).toBe('manual')
    expect(calls[0].init.headers).toEqual({ 'x-vercel-protection-bypass': SECRET, 'x-vercel-set-bypass-cookie': 'true' })
  })

  it('adds the cookie for the stage origin only, so it is host-only', async () => {
    const jar = sink()
    await exchangeBypassCookie(fakeFetch().fetchFn, jar, stage, SECRET)
    expect(jar.added).toHaveLength(1)
    expect(jar.added[0]).toMatchObject({ name: '_vercel_jwt', url: 'https://stage.psychichomily.com', httpOnly: true, secure: true, sameSite: 'Lax' })
    expect(jar.added[0]).not.toHaveProperty('domain')
  })

  it('never sends the secret to a local target', async () => {
    const { calls, fetchFn } = fakeFetch()
    const local = localTarget('/wt', () => 'STACK_MODE=shared\nSTACK_FRONTEND_URL=http://localhost:56210')
    await exchangeBypassCookie(fetchFn, sink(), local, SECRET)
    expect(calls).toHaveLength(0)
  })

  it('refuses without a secret and sends nothing', async () => {
    const { calls, fetchFn } = fakeFetch()
    await expect(exchangeBypassCookie(fetchFn, sink(), stage, undefined)).rejects.toThrow(Refusal)
    await expect(exchangeBypassCookie(fetchFn, sink(), stage, '')).rejects.toThrow(Refusal)
    expect(calls).toHaveLength(0)
  })

  it('refuses a cookie scoped beyond the stage host, which would reach production, and adds nothing', async () => {
    const jar = sink()
    const parent = fakeFetch(307, ['_vercel_jwt=v; Domain=.psychichomily.com; Path=/']).fetchFn
    await expect(exchangeBypassCookie(parent, jar, stage, SECRET)).rejects.toThrow(/psychichomily\.com/)
    expect(jar.added).toEqual([])
  })

  it('refuses no cookie, a refused exchange and a network failure, never echoing the secret', async () => {
    await expect(exchangeBypassCookie(fakeFetch(307, []).fetchFn, sink(), stage, SECRET)).rejects.toThrow(/no cookie/)
    const refused = await exchangeBypassCookie(fakeFetch(401).fetchFn, sink(), stage, SECRET).catch(e => e)
    expect(refused).toBeInstanceOf(Refusal)
    expect(String(refused.message)).not.toContain(SECRET)
    const failing: ExchangeFetch = async () => {
      throw new Error(`fetch failed for ${EXCHANGE_URL} with header ${SECRET}`)
    }
    const network = await exchangeBypassCookie(failing, sink(), stage, SECRET).catch(e => e)
    expect(network).toBeInstanceOf(Refusal)
    expect(String(network.message)).not.toContain(SECRET)
  })

  it('reports a firewall challenge on the exchange by name', async () => {
    const challenged = fakeFetch(429, [], { 'x-vercel-mitigated': 'challenge' }).fetchFn
    await expect(exchangeBypassCookie(challenged, sink(), stage, SECRET)).rejects.toBeInstanceOf(FirewallChallenge)
  })
})

describe('stageCookie', () => {
  it('reads the attributes and turns Max-Age into an expiry', () => {
    expect(stageCookie(COOKIE, 1_000_000)).toEqual({
      name: '_vercel_jwt',
      value: 'cookie-value',
      url: 'https://stage.psychichomily.com',
      expires: 1_000 + 3_600,
      httpOnly: true,
      secure: true,
      sameSite: 'Lax',
    })
  })

  it('accepts a Domain naming the stage host and refuses any other', () => {
    expect(stageCookie('a=b; Domain=stage.psychichomily.com').name).toBe('a')
    expect(() => stageCookie('a=b; Domain=psychichomily.com')).toThrow(Refusal)
    expect(() => stageCookie('a=b; Domain=www.psychichomily.com')).toThrow(Refusal)
    expect(() => stageCookie('novalue')).toThrow(Refusal)
  })
})

describe('isFirewallChallenge', () => {
  it('recognises a 429 with x-vercel-mitigated: challenge, and nothing else', () => {
    expect(isFirewallChallenge(429, { 'x-vercel-mitigated': 'challenge' })).toBe(true)
    expect(isFirewallChallenge(429, { 'x-vercel-mitigated': 'Challenge' })).toBe(true)
    expect(isFirewallChallenge(429, {})).toBe(false)
    expect(isFirewallChallenge(429, { 'x-vercel-mitigated': 'deny' })).toBe(false)
    expect(isFirewallChallenge(200, { 'x-vercel-mitigated': 'challenge' })).toBe(false)
  })

  it('names the reason and the remedy', () => {
    const message = new FirewallChallenge('loading a checks page').message
    expect(message).toMatch(/^challenged by the Vercel firewall/)
    expect(message).toMatch(/do not change the user agent/)
  })
})
