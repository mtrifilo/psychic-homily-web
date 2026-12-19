import { NextRequest, NextResponse } from 'next/server'
import * as Sentry from '@sentry/nextjs'
import {
  BANDCAMP_UNREACHABLE_HEADER,
  resolveBandcampEmbed,
  isAllowedBandcampUrl,
  type BandcampEmbedResponse,
} from '@/lib/bandcamp'

// A dead link's 404 is kept for a day by Vercel's CDN (`s-maxage`, the
// directive its cache reads from a function response, and 404 is a status it
// caches: https://vercel.com/docs/caching/cdn-cache) and by the browser
// (`max-age`), so repeat views of a dead link do not fetch Bandcamp again.
const DEAD_LINK_CACHE_CONTROL = 'public, max-age=86400, s-maxage=86400'

// A challenged answer's 404 is kept for 5 minutes by the same two caches, so
// while Bandcamp is challenging this server, repeat views do not ask again.
const CHALLENGE_CACHE_CONTROL = 'public, max-age=300, s-maxage=300'

// At most one Sentry report of a challenge per interval per server instance.
// The timestamp lives in this module, so a new instance (a cold start) starts
// with none and reports its first challenge at once. A clock that steps back
// past the last report does not silence reports.
const CHALLENGE_REPORT_INTERVAL_MS = 60 * 60 * 1000
let lastChallengeReportAt = -Infinity

// Sent from production only; stage and preview log the challenge and send
// nothing. The message is constant, with the URL in `extra`, so every report
// groups into one Sentry issue.
function reportChallenge(url: string) {
  // VERCEL_ENV, not NODE_ENV: NODE_ENV is 'production' on every Vercel
  // deployment, stage and preview included, so it cannot tell them apart.
  if (process.env.VERCEL_ENV !== 'production') return
  const now = Date.now()
  const sinceLastReport = now - lastChallengeReportAt
  if (sinceLastReport >= 0 && sinceLastReport < CHALLENGE_REPORT_INTERVAL_MS) {
    return
  }
  lastChallengeReportAt = now
  Sentry.captureMessage('Bandcamp embed resolve challenged', {
    level: 'warning',
    tags: { service: 'bandcamp-scraper', cause: 'challenge' },
    extra: { url },
  })
}

// Resolves a Bandcamp album OR track URL to an embeddable { kind, id }. The
// route name predates standalone-track support; it now handles /track/ URLs and
// auto-corrects an /album/ <-> /track/ path mismatch (see lib/bandcamp).
export async function GET(request: NextRequest) {
  const { searchParams } = new URL(request.url)
  const url = searchParams.get('url')

  if (!url) {
    return NextResponse.json({ error: 'Missing url parameter' }, { status: 400 })
  }

  // This route is PUBLIC and fetches the URL server-side, so the host must be
  // verified — a substring check would allow SSRF (e.g. an internal IP with
  // "bandcamp.com" in the query string). See isAllowedBandcampUrl.
  if (!isAllowedBandcampUrl(url)) {
    return NextResponse.json(
      { error: 'Not a Bandcamp URL' },
      { status: 400 }
    )
  }

  const result = await resolveBandcampEmbed(url)

  if (!result.ok) {
    // Dead link (see `deadLink` in lib/bandcamp): an expected state of
    // contributed data, not a defect, so it is logged rather than reported,
    // and cached so it is not fetched again.
    if (result.status !== null && result.deadLink) {
      console.info('bandcamp_embed_dead_link', { url })
      return NextResponse.json(
        { error: result.error },
        { status: 404, headers: { 'Cache-Control': DEAD_LINK_CACHE_CONTROL } }
      )
    }

    // Bandcamp's challenge page (see `challenged` in lib/bandcamp).
    if (result.status !== null && result.challenged) {
      console.info('bandcamp_embed_challenged', { url })
      reportChallenge(url)
      return NextResponse.json(
        { error: result.error },
        { status: 404, headers: { 'Cache-Control': CHALLENGE_CACHE_CONTROL } }
      )
    }

    // No HTTP answer at all. Reported once, here, with its cause; the header
    // tells the browser it need not report it again. A 502 is never cached.
    if (result.status === null) {
      Sentry.captureMessage(`Bandcamp embed resolve failed: ${result.error}`, {
        level: 'warning',
        tags: { service: 'bandcamp-scraper', cause: result.cause },
        extra: { url, causeDetail: result.causeDetail },
      })
      return NextResponse.json(
        { error: result.error },
        { status: 502, headers: { [BANDCAMP_UNREACHABLE_HEADER]: result.cause } }
      )
    }

    // Page loaded with no embed id and not a challenge page (status 200) -> an
    // uncached 404, reported on every view, because a change to Bandcamp's
    // markup shows up here first. Any other upstream status, a 404 not shown
    // to be dead included, is surfaced as it came, uncached and reported.
    const status = result.status === 200 ? 404 : result.status
    Sentry.captureMessage(`Bandcamp embed resolve failed: ${result.error}`, {
      level: status >= 500 ? 'error' : 'warning',
      tags: { service: 'bandcamp-scraper' },
      extra: { url, status: result.status },
    })
    return NextResponse.json({ error: result.error }, { status })
  }

  const body: BandcampEmbedResponse = {
    kind: result.embed.kind,
    id: result.embed.id,
  }
  return NextResponse.json(body, {
    headers: {
      'Cache-Control': 'public, max-age=86400, stale-while-revalidate=604800',
    },
  })
}
