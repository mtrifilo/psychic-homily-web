/**
 * Every string the driver writes to stdout, stderr or the facts file passes
 * through one Redactor. (File names do not: they are built only from step
 * names and path slugs, which allow nothing but [a-z0-9-], and that
 * restriction must stay.) It removes six kinds of secret, in this order:
 *
 *  - literal values registered at run time (the Vercel bypass, a sign-in link
 *    and its token, a local database URL), longest first so a link is never
 *    left half-scrubbed by a shorter secret inside it;
 *  - anything shaped like an email address, written plainly, percent-encoded
 *    (%40) or as an HTML entity, before any URL is re-serialised;
 *  - the values of URL query parameters whose names look like credentials;
 *  - the key of a private calendar feed, a credential while the feed is on:
 *    the backend's `phcal_` + hex token in any encoding (the app also puts it
 *    percent-encoded into subscribe links), and any path segment after
 *    /feeds/ or the older /calendar/;
 *  - anything shaped like a JWT, registered or not;
 *  - a Vercel request id, which starts with the edge region nearest to the
 *    computer and is printed on Vercel's own error pages.
 *
 * Redaction fails closed: it may remove text that was harmless, never the
 * other way round.
 */

export const ADDRESS_PATTERN = /[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}/g

// The same shape with the "@" in any of the forms a URL or HTML may carry it.
const ENCODED_ADDRESS_PATTERN = /[A-Za-z0-9._%+-]+(?:@|%40|&#64;|&#x40;|&commat;)[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}/gi

// A JWT is three base64url segments; the first always starts with "eyJ"
// because it is a JSON object. A truncated token (two segments) is caught too.
const JWT_PATTERN = /eyJ[A-Za-z0-9_-]{4,}(?:\.[A-Za-z0-9_-]*){1,2}/g

// "abc1::xyz9::k2x7p-1700000000000-0123456789ab": regions, joined by one colon
// or two, then the request.
const EDGE_ID_PATTERN = /\b[a-z]{3}\d(?::[a-z]{3}\d)*(?:::[a-z0-9-]+)+/gi

const SENSITIVE_PARAM = /token|code|secret|key|password|bypass|signature|sig|auth|session|jwt/i

// The backend's feed routes put the key in the path. "/calendar/token" is the
// signed-in management endpoint, not a key, and is left as it is.
const FEED_KEY_PATTERN = /\/(feeds|calendar)\/(?!token\b)([A-Za-z0-9_-]{8,})/g
// The token's own shape (backend: CalendarTokenPrefix + 64 hex characters).
const FEED_TOKEN_PATTERN = /phcal_[0-9a-fA-F]{8,}/g

// Shorter values are refused so that registering a short value by mistake
// cannot turn every occurrence of a common string into "<redacted>".
const MIN_SECRET_LENGTH = 8

export class Redactor {
  private secrets: string[] = []

  /** Registers a value that must never appear in any output. */
  addSecret(value: string | undefined | null): void {
    if (!value || value.length < MIN_SECRET_LENGTH) return
    for (const form of new Set([value, encodeURIComponent(value)])) {
      if (!this.secrets.includes(form)) this.secrets.push(form)
    }
    this.secrets.sort((a, b) => b.length - a.length)
  }

  text(input: unknown): string {
    let out = String(input ?? '')
    for (const secret of this.secrets) out = out.split(secret).join('<redacted>')
    out = out.replace(ENCODED_ADDRESS_PATTERN, '<address>')
    out = out.replace(/https?:\/\/[^\s"'<>)]+/g, url => this.scrubQuery(url))
    out = out.replace(FEED_TOKEN_PATTERN, '<key>')
    out = out.replace(FEED_KEY_PATTERN, '/$1/<key>')
    out = out.replace(JWT_PATTERN, '<token>')
    out = out.replace(EDGE_ID_PATTERN, '<edge id>')
    return out
  }

  /**
   * Redacts, then shortens to max characters with whitespace collapsed. The
   * order matters: a secret or address cut in half no longer matches a
   * pattern, so text is never cut before it is redacted.
   */
  clip(input: unknown, max: number): string {
    const flat = this.text(input).replace(/\s+/g, ' ').trim()
    return flat.length > max ? flat.slice(0, max) + '...' : flat
  }

  private scrubQuery(raw: string): string {
    let parsed: URL
    try {
      parsed = new URL(raw)
    } catch {
      return raw
    }
    let changed = false
    for (const name of [...parsed.searchParams.keys()]) {
      if (SENSITIVE_PARAM.test(name)) {
        parsed.searchParams.set(name, 'redacted')
        changed = true
      }
    }
    return changed ? parsed.toString() : raw
  }
}
