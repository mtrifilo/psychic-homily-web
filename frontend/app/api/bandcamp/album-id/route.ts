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

    // Page loaded but no embed id (status 200) -> an uncached 404, reported,
    // because a change to Bandcamp's markup shows up here first. Any other
    // upstream status, a 404 not shown to be dead included, is surfaced as it
    // came, uncached and reported.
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
