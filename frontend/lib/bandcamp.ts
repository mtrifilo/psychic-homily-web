// Shared resolver for Bandcamp album/track pages.
//
// Bandcamp serves the same slug under EITHER /album/<slug> OR /track/<slug>,
// depending on whether the release is a full album or a standalone single.
// The two namespaces don't overlap, so a caller (the LLM "Discover Music"
// suggester especially) routinely produces an /album/ URL for what is actually
// a /track/ single — which 404s. This module fetches the page, auto-corrects
// the path type on a 404, and reads the canonical embed descriptor so both
// albums and standalone tracks can be embedded.

import { isTimeoutError } from '@/lib/errors/abortErrors'

const BANDCAMP_FETCH_HEADERS = {
  'User-Agent': 'Mozilla/5.0 (compatible; MusicEmbed/1.0)',
}

// Cap on how long a single Bandcamp page fetch may run. These run server-side
// on a route handler; without a bound, a slow/hung Bandcamp connection ties up
// the function until the platform timeout and turns a valid save into a failure.
const BANDCAMP_FETCH_TIMEOUT_MS = 8000

// SSRF guard. These URLs are fetched SERVER-SIDE, and one fetch site is a
// PUBLIC route, so the host must be verified — not merely "contains the string
// bandcamp.com". A substring check passes attacker-controlled targets like
// `http://169.254.169.254/?x=bandcamp.com` or `https://bandcamp.com.evil.test/`.
// Parse the URL and require https + an exact bandcamp.com (sub)domain.
export function isAllowedBandcampUrl(url: string): boolean {
  let parsed: URL
  try {
    parsed = new URL(url)
  } catch {
    return false
  }
  if (parsed.protocol !== 'https:') return false
  const host = parsed.hostname.toLowerCase()
  return host === 'bandcamp.com' || host.endsWith('.bandcamp.com')
}

/**
 * Is this a Bandcamp URL that names one release, i.e. a page that sells
 * something?
 *
 * Stricter than {@link isAllowedBandcampUrl}, and the extra strictness is for a
 * different threat. The host anchor above protects a SERVER-side fetch; this
 * protects an outbound link we put in front of a reader under a "buy" verb, or
 * under a "Listen on Bandcamp" label. `artists.bandcamp_embed_url` is a
 * contributor-writable column, so "the column says Bandcamp" is not evidence
 * that the value is a Bandcamp release page. Anything rendered as a link has to
 * prove it here first.
 *
 * This is the READ half of a mirrored pair whose contract is stated in full on
 * the write half, utils.IsValidBandcampEmbedURL in the Go backend. In short:
 * what can be STORED must stay a subset of what can be RENDERED, so this side
 * may be the more lenient one and never the stricter. Read that doc before
 * changing either.
 *
 * The segment test reads `pathname`, never the whole URL: a `/track/` page with
 * the literal `/album/` in its query string is a track, and a substring test
 * over the href would also accept an arbitrary host carrying `/album/` in a
 * path it controls.
 */
export function isBandcampReleaseUrl(url: string): boolean {
  if (!isAllowedBandcampUrl(url)) return false
  const { pathname } = new URL(url)
  return pathname.startsWith('/album/') || pathname.startsWith('/track/')
}

export type BandcampEmbedKind = 'album' | 'track'

export interface BandcampEmbed {
  kind: BandcampEmbedKind
  id: string
  // The URL that actually resolved. Differs from the input when the
  // album/track path segment was auto-corrected — callers persist this so the
  // stored URL points at the page that really exists.
  resolvedUrl: string
}

// The shape the /api/bandcamp/album-id route returns and MusicEmbed consumes.
// Shared so a field rename is a compile error at both ends.
export type BandcampEmbedResponse = Pick<BandcampEmbed, 'kind' | 'id'>

/** The page theme an embedded player is coloured for. */
export type EmbedTheme = 'light' | 'dark'

/**
 * The Bandcamp player's `bgcol` / `linkcol` per page theme: the page's own
 * `--background` and `--link` (app/globals.css; dark `--link` is `--primary`),
 * which `bandcamp.test.ts` holds to the stylesheet's values. `linkcol` colours
 * the player's small link text, so it takes the link token, not primary.
 * Bandcamp honours `linkcol` exactly; the small player paints its background
 * in its own light or dark shade, and `bgcol` picks which.
 */
export const BANDCAMP_THEME_COLORS: Record<
  EmbedTheme,
  { bgcol: string; linkcol: string }
> = {
  light: { bgcol: 'f4f1ea', linkcol: 'a84015' },
  dark: { bgcol: '0d0805', linkcol: 'e89960' },
}

// Builds a Bandcamp EmbeddedPlayer iframe `src` from a kind + id. The single
// source of truth for that URL shape, used by both MusicEmbed and the blog
// <Bandcamp> component (its own colors + a fallback link). The player parses
// the `key=value` path segments order-independently.
//
// The default bgcol/linkcol are a fixed dark pair that ignores the page theme.
// A themed caller passes `BANDCAMP_THEME_COLORS[theme]`, and because the colours
// are baked into the src, the iframe must be re-keyed on the src for a theme
// change to reach the player.
//
// The small player takes no `artwork` segment by default: `artwork=small` there
// drops the cover and lays the title under the play button, while with no
// segment it shows its 42px cover. The large player defaults to `small`.
export function bandcampEmbedSrc(opts: {
  kind: BandcampEmbedKind
  id: string
  size?: 'large' | 'small'
  bgcol?: string
  linkcol?: string
  artwork?: 'small' | 'big'
  tracklist?: boolean
  transparent?: boolean
}): string {
  const size = opts.size ?? 'large'
  const artwork = opts.artwork ?? (size === 'large' ? 'small' : null)
  const parts = [
    `${opts.kind}=${opts.id}`,
    `size=${size}`,
    `bgcol=${opts.bgcol ?? '1a1a1a'}`,
    `linkcol=${opts.linkcol ?? 'f59e0b'}`,
    `tracklist=${opts.tracklist ?? false}`,
  ]
  if (artwork) parts.push(`artwork=${artwork}`)
  if (opts.transparent) parts.push('transparent=true')
  return `https://bandcamp.com/EmbeddedPlayer/${parts.join('/')}/`
}

/**
 * Why a Bandcamp page fetch ended with no HTTP status to report.
 *
 * - `url-refused`: the host allow-list refused the URL, so no request was made.
 * - `redirect-refused`: Bandcamp answered with a redirect, which is never
 *   followed.
 * - `timeout`: no complete answer inside the fetch timeout.
 * - `network`: the connection itself failed (DNS, reset, TLS and the like).
 * - `unknown`: the fetch threw something none of the above describes.
 */
export type BandcampFetchFailureCause =
  | 'url-refused'
  | 'redirect-refused'
  | 'timeout'
  | 'network'
  | 'unknown'

/**
 * Response header the album-id route sets, carrying a
 * {@link BandcampFetchFailureCause}, on the 502 it answers when Bandcamp could
 * not be reached. The route has already reported that failure, so its presence
 * tells the browser not to report the same failure a second time, and it tells
 * this 502 apart from one the hosting platform produced on its own.
 */
export const BANDCAMP_UNREACHABLE_HEADER = 'X-Bandcamp-Unreachable'

export type ResolveBandcampResult =
  | { ok: true; embed: BandcampEmbed }
  | {
      ok: false
      status: number
      // True only when Bandcamp answered 404 for the URL and for its
      // album/track sibling, or the URL has no sibling to try. Any other
      // failure, a 404 whose sibling failed some other way included, has not
      // shown the URL to be dead.
      deadLink: boolean
      // True only when the page loaded with no embed id and is Bandcamp's
      // bot-challenge page (see isChallengePage), served in place of the real
      // page. Says nothing about whether the URL itself is live.
      challenged: boolean
      error: string
    }
  | (BandcampFetchFailure & { error: string })

// Swap /album/<slug> <-> /track/<slug>. Returns null when the URL has neither
// segment (e.g. a bare profile URL), so callers don't retry meaninglessly.
export function swapAlbumTrackPath(url: string): string | null {
  if (url.includes('/album/')) return url.replace('/album/', '/track/')
  if (url.includes('/track/')) return url.replace('/track/', '/album/')
  return null
}

// The page embeds its canonical player descriptor in a `data-embed` attribute,
// HTML-entity-encoded, e.g.
//   data-embed="{&quot;tralbum_param&quot;:{&quot;name&quot;:&quot;track&quot;,&quot;value&quot;:2445352951},...}"
// This is the authoritative source for BOTH the kind and the numeric id, and
// is present for albums and standalone tracks alike. Quotes may be encoded
// (&quot;) in the attribute or bare (") in inline JSON, so accept either.
const Q = '(?:&quot;|")'
const TRALBUM_PARAM_RE = new RegExp(
  `tralbum_param${Q}\\s*:\\s*\\{\\s*${Q}name${Q}\\s*:\\s*${Q}(album|track)${Q}\\s*,\\s*${Q}value${Q}\\s*:\\s*(\\d+)`
)

export function parseBandcampEmbedId(
  html: string
): { kind: BandcampEmbedKind; id: string } | null {
  const tralbum = html.match(TRALBUM_PARAM_RE)
  if (tralbum) return { kind: tralbum[1] as BandcampEmbedKind, id: tralbum[2] }

  // Fallback for pages where the descriptor isn't found: a bare album=/track=
  // identifier from an EmbeddedPlayer reference. Prefer album (a full release)
  // to preserve prior behavior; standalone-track pages carry only track=.
  const album = html.match(/album=(\d+)/)
  if (album) return { kind: 'album', id: album[1] }
  const track = html.match(/track=(\d+)/)
  if (track) return { kind: 'track', id: track[1] }

  return null
}

// Bandcamp answers some callers with a bot-challenge page, status 200, in place
// of the real page. It is recognised by its trimmed `<title>` text matching
// exactly, so a page whose title differs in any way is an ordinary page with no
// embed id.
const CHALLENGE_PAGE_TITLE = 'Client Challenge'
const TITLE_RE = /<title(?:\s[^>]*)?>([\s\S]*?)<\/title>/i

function isChallengePage(html: string): boolean {
  const title = html.match(TITLE_RE)
  return title !== null && title[1].trim() === CHALLENGE_PAGE_TITLE
}

// The message undici gives the `cause` of a fetch refused by
// `redirect: 'error'`. Internal wording, not an API: it only labels the cause
// in reports, and if it changes, a refused redirect is labelled `network`
// while the refusal itself is unaffected.
const UNDICI_REDIRECT_REFUSED_MESSAGE = 'unexpected redirect'

type BandcampFetchFailure = {
  ok: false
  status: null
  cause: BandcampFetchFailureCause
  // For `network`, the code (for example `ENOTFOUND`) or else the message of
  // the error's `cause`; for `unknown`, the thrown error's name. Lets a report
  // say more than the cause class.
  causeDetail?: string
}

type BandcampPage =
  | { ok: true; html: string }
  | { ok: false; status: number }
  | BandcampFetchFailure

/**
 * Names what a page fetch threw. Matches the shapes Node's fetch (undici)
 * throws: the timeout signal rejects with a `TimeoutError`, and every
 * transport failure is a `TypeError('fetch failed')` whose `cause` holds the
 * real error, with `redirect: 'error'` reporting itself there as the message
 * `unexpected redirect`.
 */
function classifyFetchFailure(error: unknown): BandcampFetchFailure {
  const failure = (
    cause: BandcampFetchFailureCause,
    causeDetail?: string
  ): BandcampFetchFailure => ({ ok: false, status: null, cause, causeDetail })

  if (isTimeoutError(error)) return failure('timeout')

  const thrown = (error ?? {}) as { name?: unknown; cause?: unknown }
  if (thrown.cause instanceof Error) {
    const inner = thrown.cause as Error & { code?: unknown }
    if (inner.message === UNDICI_REDIRECT_REFUSED_MESSAGE) {
      return failure('redirect-refused')
    }
    return failure(
      'network',
      typeof inner.code === 'string' ? inner.code : inner.message
    )
  }

  return failure(
    'unknown',
    typeof thrown.name === 'string' ? thrown.name : undefined
  )
}

async function fetchBandcampPage(url: string): Promise<BandcampPage> {
  // Defensive chokepoint: every fetch (input URL and the swapped sibling) goes
  // through here, so the SSRF host check can't be bypassed by a caller.
  if (!isAllowedBandcampUrl(url)) {
    return { ok: false, status: null, cause: 'url-refused' }
  }
  try {
    const response = await fetch(url, {
      headers: BANDCAMP_FETCH_HEADERS,
      // Any *.bandcamp.com subdomain is third-party-controlled (Bandcamp hands
      // them out on signup), so an allowlisted page could still 30x to an
      // internal host. `redirect: 'error'` refuses to follow it — undici never
      // issues the second request — instead of catching it after the fact (by
      // which point the internal request has already gone out). Legit
      // album/track pages return 200 directly, so this doesn't cost us anything.
      redirect: 'error',
      signal: AbortSignal.timeout(BANDCAMP_FETCH_TIMEOUT_MS),
    })
    if (!response.ok) return { ok: false, status: response.status }
    return { ok: true, html: await response.text() }
  } catch (error) {
    return classifyFetchFailure(error)
  }
}

// Fetch a Bandcamp album/track URL and resolve it to an embeddable descriptor.
// On a 404 for an /album/ or /track/ URL, retries the sibling path type once
// before giving up; a sibling that does not resolve leaves the input's 404 as
// the answer.
export async function resolveBandcampEmbed(
  inputUrl: string
): Promise<ResolveBandcampResult> {
  let resolvedUrl = inputUrl
  let page = await fetchBandcampPage(inputUrl)
  // Stays true when there is no sibling to try.
  let siblingConfirmsDead = true

  if (!page.ok && page.status === 404) {
    const sibling = swapAlbumTrackPath(inputUrl)
    if (sibling) {
      const siblingPage = await fetchBandcampPage(sibling)
      if (siblingPage.ok) {
        resolvedUrl = sibling
        page = siblingPage
      } else {
        siblingConfirmsDead = siblingPage.status === 404
      }
    }
  }

  if (!page.ok) {
    if (page.status === null) {
      return { ...page, error: 'Failed to fetch Bandcamp page' }
    }
    return {
      ok: false,
      status: page.status,
      deadLink: page.status === 404 && siblingConfirmsDead,
      challenged: false,
      error: `Failed to fetch Bandcamp page: ${page.status}`,
    }
  }

  // The id parse runs first, so a page carrying an embed id is never classed
  // as a challenge page whatever its title.
  const parsed = parseBandcampEmbedId(page.html)
  if (!parsed) {
    return {
      ok: false,
      status: 200,
      deadLink: false,
      challenged: isChallengePage(page.html),
      error: 'Could not extract embed ID from Bandcamp page',
    }
  }

  return { ok: true, embed: { kind: parsed.kind, id: parsed.id, resolvedUrl } }
}
