import { describe, expect, it } from 'vitest'
import { EXCHANGE_URL, exchangeBypassCookie, type HeaderFetch } from './bypass'
import { Refusal } from './refusal'
import { localTarget, resolveTarget } from './targets'

const SECRET = 'bypass-secret-value-32-characters'
const stage = resolveTarget('stage', '/unused')

function recorder(status = 307) {
  const calls: { url: string; headers: Record<string, string> }[] = []
  const fetch: HeaderFetch = async (url, headers) => {
    calls.push({ url, headers })
    return status
  }
  return { calls, fetch }
}

const jar = (domains: string[]) => ({ cookies: async () => domains.map(domain => ({ name: '_vercel_jwt', domain })) })

describe('exchangeBypassCookie', () => {
  it('sends the secret once, to the stage host only, asking for a cookie', async () => {
    const { calls, fetch } = recorder()
    await exchangeBypassCookie(fetch, jar(['stage.psychichomily.com']), stage, SECRET)
    expect(calls).toHaveLength(1)
    expect(new URL(calls[0].url).host).toBe('stage.psychichomily.com')
    expect(calls[0].url).toBe(EXCHANGE_URL)
    expect(calls[0].headers).toEqual({ 'x-vercel-protection-bypass': SECRET, 'x-vercel-set-bypass-cookie': 'true' })
  })

  it('never sends the secret to a local target', async () => {
    const { calls, fetch } = recorder()
    const local = localTarget('/wt', () => 'STACK_MODE=shared\nSTACK_FRONTEND_URL=http://localhost:56210')
    await exchangeBypassCookie(fetch, jar([]), local, SECRET)
    expect(calls).toHaveLength(0)
  })

  it('refuses without a secret and sends nothing', async () => {
    const { calls, fetch } = recorder()
    await expect(exchangeBypassCookie(fetch, jar([]), stage, undefined)).rejects.toThrow(Refusal)
    await expect(exchangeBypassCookie(fetch, jar([]), stage, '')).rejects.toThrow(Refusal)
    expect(calls).toHaveLength(0)
  })

  it('refuses a cookie scoped beyond the stage host, which would reach production', async () => {
    const { fetch } = recorder()
    await expect(exchangeBypassCookie(fetch, jar(['.psychichomily.com']), stage, SECRET)).rejects.toThrow(/psychichomily\.com/)
  })

  it('refuses when no cookie came back or the exchange was refused, without echoing the secret', async () => {
    await expect(exchangeBypassCookie(recorder().fetch, jar([]), stage, SECRET)).rejects.toThrow(/no cookie/)
    const err = await exchangeBypassCookie(recorder(401).fetch, jar(['stage.psychichomily.com']), stage, SECRET).catch(e => e)
    expect(err).toBeInstanceOf(Refusal)
    expect(String(err.message)).not.toContain(SECRET)
  })
})
