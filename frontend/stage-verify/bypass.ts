import { Refusal } from './refusal'
import { STAGE_ORIGIN, type Target } from './targets'

/**
 * Stage's frontend is behind Vercel deployment protection. The bypass secret
 * is exchanged ONCE for a cookie on the stage host: one request to one fixed
 * stage URL carries it, and nothing else ever does. It is never set as a
 * context header: Playwright's extraHTTPHeaders sends a header to every host a
 * page calls.
 */

export const BYPASS_ENV = 'VERCEL_PROTECTION_BYPASS'

export const EXCHANGE_URL = `${STAGE_ORIGIN}/robots.txt`
const STAGE_HOST = new URL(STAGE_ORIGIN).hostname

/**
 * Loads exactly `url` in the browser with `headers` added to that one request
 * and to no other, and returns the final status.
 */
export type HeaderFetch = (url: string, headers: Record<string, string>) => Promise<number>

/** The slice of a BrowserContext that lists its cookies. */
export interface CookieJar {
  cookies(): Promise<{ name: string; domain: string }[]>
}

export async function exchangeBypassCookie(
  fetchWithHeaders: HeaderFetch,
  jar: CookieJar,
  target: Target,
  secret: string | undefined
): Promise<void> {
  if (target.name !== 'stage') return
  if (!secret) {
    throw new Refusal(`${BYPASS_ENV} is not set; run the driver from a shell that has sourced ~/.zshrc`)
  }
  const status = await fetchWithHeaders(EXCHANGE_URL, {
    'x-vercel-protection-bypass': secret,
    'x-vercel-set-bypass-cookie': 'true',
  })
  if (status < 200 || status >= 400) {
    throw new Refusal(`the bypass exchange answered ${status}; the secret may be wrong or rotated`)
  }
  // The context is new, so every cookie came from the exchange. A cookie for
  // a parent domain would ride along to production; only host-only stage
  // cookies are acceptable.
  const cookies = await jar.cookies()
  const foreign = cookies.filter(c => c.domain !== STAGE_HOST)
  if (foreign.length) {
    throw new Refusal(`the bypass exchange set a cookie for ${foreign.map(c => c.domain).join(', ')}, not only ${STAGE_HOST}`)
  }
  if (!cookies.length) throw new Refusal('the bypass exchange set no cookie; stage would still ask for Vercel sign-in')
}
