/**
 * Every string the driver writes to stdout, stderr, the facts file or a file
 * name passes through one Redactor. It removes three kinds of secret:
 *
 *  - literal values registered at run time (the Vercel bypass, a sign-in link
 *    and its token), replaced first and longest first so a link is never left
 *    half-scrubbed by a shorter secret inside it;
 *  - the values of URL query parameters whose names look like credentials;
 *  - anything shaped like a JWT or an email address, whether or not it was
 *    registered, so an address the page renders or a token a console message
 *    repeats is scrubbed too.
 *
 * Redaction fails closed: it may remove text that was harmless, never the
 * other way round.
 */

export const ADDRESS_PATTERN = /[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}/g

// A JWT is three base64url segments; the first always starts with "eyJ"
// because it is a JSON object. A truncated token (two segments) is caught too.
const JWT_PATTERN = /eyJ[A-Za-z0-9_-]{4,}(?:\.[A-Za-z0-9_-]*){1,2}/g

const SENSITIVE_PARAM = /token|code|secret|key|password|bypass|signature|sig|auth|session|jwt/i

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
    out = out.replace(/https?:\/\/[^\s"'<>)]+/g, url => this.scrubQuery(url))
    out = out.replace(JWT_PATTERN, '<token>')
    out = out.replace(ADDRESS_PATTERN, '<address>')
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
