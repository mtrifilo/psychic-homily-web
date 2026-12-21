import { afterEach, describe, expect, it, vi } from 'vitest'
import { PHASE_DEVELOPMENT_SERVER, PHASE_PRODUCTION_SERVER } from 'next/constants'
import nextConfigForPhase from './next.config'

/**
 * The policy every deployed page is served with. Any edit to it is a security
 * change and must show up here.
 */
const PRODUCTION_POLICY =
  "default-src 'self'; " +
  "script-src 'self' 'unsafe-inline' https://vercel.live https://va.vercel-scripts.com https://us-assets.i.posthog.com; " +
  "style-src 'self' 'unsafe-inline'; " +
  "img-src 'self' data: blob: https:; " +
  "font-src 'self'; " +
  "worker-src 'self' blob:; " +
  "connect-src 'self' https://api.psychichomily.com https://stage.api.psychichomily.com https://app.posthog.com https://us.i.posthog.com https://us-assets.i.posthog.com https://gibs.earthdata.nasa.gov https://tiles.openfreemap.org; " +
  "frame-src https://open.spotify.com https://bandcamp.com https://w.soundcloud.com https://vercel.live https://maps.google.com https://www.google.com; " +
  "frame-ancestors 'none'; " +
  "base-uri 'self'; " +
  "form-action 'self'"

/** The header Next sends on every path, read the way Next reads the config. */
async function servedPolicy(phase: string): Promise<string> {
  const rules = await nextConfigForPhase(phase).headers!()
  const catchAll = rules.find(rule => rule.source === '/(.*)')
  const header = catchAll?.headers.find(h => h.key === 'Content-Security-Policy')
  if (!header) throw new Error('no Content-Security-Policy header on /(.*)')
  return header.value
}

describe('the Content-Security-Policy header', () => {
  afterEach(() => {
    vi.unstubAllEnvs()
  })

  it('is the production policy, byte for byte, outside the dev server', async () => {
    vi.stubEnv('NODE_ENV', 'production')
    expect(await servedPolicy(PHASE_PRODUCTION_SERVER)).toBe(PRODUCTION_POLICY)
  })

  it.each(['test', undefined])('leaves out unsafe-eval when NODE_ENV is %s', async nodeEnv => {
    vi.stubEnv('NODE_ENV', nodeEnv)
    expect(await servedPolicy(PHASE_PRODUCTION_SERVER)).toBe(PRODUCTION_POLICY)
  })

  it("adds 'unsafe-eval' to script-src on the dev server and changes nothing else", async () => {
    vi.stubEnv('NODE_ENV', 'development')
    expect(await servedPolicy(PHASE_DEVELOPMENT_SERVER)).toBe(
      PRODUCTION_POLICY.replace(
        "script-src 'self' 'unsafe-inline' ",
        "script-src 'self' 'unsafe-inline' 'unsafe-eval' ",
      ),
    )
  })
})
