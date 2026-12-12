import { Refusal } from './refusal'
import { STAGE_ORIGIN, type Target } from './targets'

/**
 * Stage's frontend is behind Vercel deployment protection. The bypass secret
 * is exchanged ONCE for a cookie: one request, to one fixed stage URL, made
 * outside the browser with redirects never followed, so no hop can carry the
 * secret anywhere else. The cookie is then added to the browser context for
 * the stage origin only. The secret is never a browser header: Playwright's
 * extraHTTPHeaders, and the headers of a routed request, also go to every
 * redirect and (for extraHTTPHeaders) every host a page calls.
 */

export const BYPASS_ENV = 'VERCEL_PROTECTION_BYPASS'

/**
 * The Vercel firewall answers a request it challenges with 429 and
 * `x-vercel-mitigated: challenge`. A challenged document fails the run with
 * this reason and stops the command: retrying cannot help, and the remedy is
 * a report to the owner, never a different user agent.
 */
export const FIREWALL_CHALLENGE = 'challenged by the Vercel firewall'

export function isFirewallChallenge(status: number, headers: Record<string, string>): boolean {
  return status === 429 && (headers['x-vercel-mitigated'] ?? '').toLowerCase() === 'challenge'
}

/** Thrown when a document the driver loads was challenged. */
export class FirewallChallenge extends Error {
  constructor(where: string) {
    super(`${FIREWALL_CHALLENGE} (${where}); report it to the owner, do not change the user agent or the firewall`)
    this.name = 'FirewallChallenge'
  }
}

export const EXCHANGE_URL = `${STAGE_ORIGIN}/robots.txt`
const STAGE_HOST = new URL(STAGE_ORIGIN).hostname
const EXCHANGE_TIMEOUT_MS = 20_000

/** The slice of fetch the exchange uses; the runtime's own fetch in production. */
export type ExchangeFetch = (
  url: string,
  init: { headers: Record<string, string>; redirect: 'manual'; signal: AbortSignal }
) => Promise<{ status: number; headers: { get(name: string): string | null; getSetCookie(): string[] } }>

export interface StageCookie {
  name: string
  value: string
  /** Always the stage origin: a cookie added by URL is host-only. */
  url: string
  expires?: number
  httpOnly: boolean
  secure: boolean
  sameSite: 'Strict' | 'Lax' | 'None'
}

/** The slice of a BrowserContext that takes cookies. */
export interface CookieSink {
  addCookies(cookies: StageCookie[]): Promise<void>
}

/**
 * Parses one Set-Cookie header into a cookie for the stage origin. A Domain
 * attribute naming anything but the stage host is refused: a parent-domain
 * cookie would ride along to production.
 */
export function stageCookie(header: string, now: number = Date.now()): StageCookie {
  const [pair, ...attributes] = header.split(';')
  const eq = pair.indexOf('=')
  const cookie: StageCookie = {
    name: pair.slice(0, eq).trim(),
    value: pair.slice(eq + 1).trim(),
    url: STAGE_ORIGIN,
    httpOnly: false,
    secure: false,
    sameSite: 'Lax',
  }
  for (const attribute of attributes) {
    const [rawKey, ...rest] = attribute.split('=')
    const key = rawKey.trim().toLowerCase()
    const value = rest.join('=').trim()
    if (key === 'domain' && value.replace(/^\./, '').toLowerCase() !== STAGE_HOST) {
      throw new Refusal(`the bypass exchange set a cookie for ${value}, not only ${STAGE_HOST}`)
    }
    if (key === 'httponly') cookie.httpOnly = true
    if (key === 'secure') cookie.secure = true
    if (key === 'max-age' && Number.isFinite(Number(value))) cookie.expires = Math.floor(now / 1000) + Number(value)
    if (key === 'samesite') {
      const v = value.toLowerCase()
      cookie.sameSite = v === 'strict' ? 'Strict' : v === 'none' ? 'None' : 'Lax'
    }
  }
  if (eq <= 0 || !cookie.name) throw new Refusal('the bypass exchange set a malformed cookie')
  return cookie
}

export async function exchangeBypassCookie(
  fetchFn: ExchangeFetch,
  sink: CookieSink,
  target: Target,
  secret: string | undefined
): Promise<void> {
  if (target.name !== 'stage') return
  if (!secret) {
    throw new Refusal(`${BYPASS_ENV} is not set in the driver's environment; see the skill's "Before the first run"`)
  }
  let response: Awaited<ReturnType<ExchangeFetch>>
  try {
    response = await fetchFn(EXCHANGE_URL, {
      headers: { 'x-vercel-protection-bypass': secret, 'x-vercel-set-bypass-cookie': 'true' },
      redirect: 'manual',
      signal: AbortSignal.timeout(EXCHANGE_TIMEOUT_MS),
    })
  } catch {
    // The underlying error may quote the request; it is not repeated.
    throw new Refusal(`the bypass exchange with ${STAGE_HOST} failed (network error or no answer within ${EXCHANGE_TIMEOUT_MS} ms)`)
  }
  if (isFirewallChallenge(response.status, { 'x-vercel-mitigated': response.headers.get('x-vercel-mitigated') ?? '' })) {
    throw new FirewallChallenge('the bypass exchange')
  }
  if (response.status < 200 || response.status >= 400) {
    throw new Refusal(`the bypass exchange answered ${response.status}; the secret may be wrong or rotated`)
  }
  const cookies = response.headers.getSetCookie().map(header => stageCookie(header))
  if (!cookies.length) throw new Refusal('the bypass exchange set no cookie; stage would still ask for Vercel sign-in')
  await sink.addCookies(cookies)
}
