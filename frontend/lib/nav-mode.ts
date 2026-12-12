// The navigation layout a visitor chose: the top bar (the default) or the side
// rail.
//
// The server sends the same markup whichever layout was chosen, holding both.
// The choice is the `data-nav-mode` attribute on <html>, which CSS reads
// through the `nav-top` and `nav-side` variants in app/globals.css.
// NAV_MODE_PRE_PAINT sets it from the `nav_mode` cookie before first paint.
//
// The choice holds at every width, but the chosen layout is on screen only
// from `xl`: below that the bottom tab bar is the nav in both.
//
// This module is the only place that touches the attribute or the cookie.
//
// Safe to import from server code: nothing here runs at module load. The
// functions that touch `document` are for event handlers and effects only.

const NAV_MODE_COOKIE = 'nav_mode'

/** On <html>. `side` selects the side layout; absent means the top bar. */
export const NAV_MODE_ATTRIBUTE = 'data-nav-mode'

export type NavMode = 'top' | 'side'

const DEFAULT_NAV_MODE: NavMode = 'top'

/**
 * Coerce an arbitrary stored value to a NavMode. Only the exact value `side`
 * opts in; anything else (missing, malformed, stale) is the top bar. Mirrors
 * the backend's users.nav_mode CHECK.
 */
export function parseNavMode(value: string | undefined | null): NavMode {
  return value === 'side' ? 'side' : DEFAULT_NAV_MODE
}

/**
 * Whether a value is a choice somebody made. Use this, not parseNavMode, where
 * "no answer" must not be read as a choice of the top bar.
 */
export function isNavMode(value: unknown): value is NavMode {
  return value === 'top' || value === 'side'
}

// One year: the cookie decides first paint for a returning visitor, signed in
// or not, so it must outlive the browser session.
const NAV_MODE_MAX_AGE_SECONDS = 60 * 60 * 24 * 365

/**
 * The layout chosen for this document: what the `nav-top` / `nav-side`
 * variants read. Not what is on screen, which is the bottom tab bar below
 * `xl` whatever was chosen.
 */
export function chosenNavMode(): NavMode {
  return parseNavMode(
    document.documentElement.getAttribute(NAV_MODE_ATTRIBUTE)
  )
}

/**
 * Show `mode` now and remember it on this browser. Showing and remembering are
 * one operation so the layout on screen and the layout the next page load
 * paints cannot drift apart.
 */
export function setNavMode(mode: NavMode): void {
  const root = document.documentElement
  if (mode === 'side') {
    root.setAttribute(NAV_MODE_ATTRIBUTE, mode)
  } else {
    root.removeAttribute(NAV_MODE_ATTRIBUTE)
  }
  writeNavModeCookie(mode)
}

// `path=/` so every route reads it. `SameSite=Lax`: a first-party preference
// that should still ride top-level navigations. `Secure` only over HTTPS: a
// Secure cookie written by script over plain-HTTP dev (a LAN address, not
// localhost) is silently dropped. Not `HttpOnly`: the pre-paint script reads
// it.
function writeNavModeCookie(mode: NavMode): void {
  const secure = location.protocol === 'https:' ? '; Secure' : ''
  document.cookie = `${NAV_MODE_COOKIE}=${mode}; path=/; max-age=${NAV_MODE_MAX_AGE_SECONDS}; SameSite=Lax${secure}`
}

const SIDE: NavMode = 'side'

// Regex source for the value of the first `nav_mode` pair in a cookie string,
// the pair a server's cookie parser returns. The pre-paint script and
// restoreRememberedNavMode are both built from it, so the two cannot read one
// cookie differently.
const REMEMBERED_VALUE = `(?:^|;\\s*)${NAV_MODE_COOKIE}=([^;]*)`

/**
 * Source of the statements that set the attribute from the cookie.
 * lib/hydration/prePaint.ts runs them inline in <head>, before first paint,
 * in their own function scope and inside a try/catch.
 *
 * Must agree with parseNavMode: only the exact value `side` opts in. It never
 * removes the attribute, because the server HTML never carries it.
 */
export const NAV_MODE_PRE_PAINT = `var m=/${REMEMBERED_VALUE}/.exec(document.cookie);if(m&&m[1]==="${SIDE}")document.documentElement.setAttribute("${NAV_MODE_ATTRIBUTE}","${SIDE}");`

/**
 * Does again what the pre-paint script did, for a document that lost it.
 *
 * React removes every attribute it did not render from <html> when it mounts
 * that element afresh instead of hydrating it, which is how it recovers from
 * a hydration error outside any Suspense boundary. The attribute the
 * pre-paint script set goes with them, and nothing else would put it back
 * for a visitor with no account.
 *
 * Like the script it only ever adds the attribute, and it never writes the
 * cookie.
 */
export function restoreRememberedNavMode(): void {
  let remembered: string | undefined
  try {
    remembered = new RegExp(REMEMBERED_VALUE).exec(document.cookie)?.[1]
  } catch {
    // A document that may not read its cookies remembers nothing.
    return
  }
  if (remembered === SIDE) {
    document.documentElement.setAttribute(NAV_MODE_ATTRIBUTE, SIDE)
  }
}
